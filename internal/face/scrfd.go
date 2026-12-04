package face

import (
	"errors"
	"fmt"
	"math"
	"sync"

	ort "github.com/yalue/onnxruntime_go"
)

// SCRFD is the InsightFace detector (det_10g). It is noticeably better than
// YuNet on small faces, which is the whole reason this project needed it: the
// recordings hold 2560x1440 frames where a face is 40-110 px, but the old
// detector was fed 960 px frames where the same face is 8 px.
//
// Unlike YuNet, SCRFD has no named outputs. The nine tensors are ordered
// [score_8, score_16, score_32, bbox_8, bbox_16, bbox_32, kps_8, kps_16, kps_32]
// in the reference implementation, but that order is not part of the file
// format. We therefore identify each tensor by its last dimension (1/4/10 for
// score/bbox/kps) and its anchor count (which fixes the stride), so a
// re-exported model with a different output order still decodes correctly.
type SCRFD struct {
	opt  Options
	sess *ort.AdvancedSession
	in   *ort.Tensor[float32]
	out  []*ort.Tensor[float32]

	// slots[si] holds the tensor indices for stride 8, 16 and 32.
	slots [3]scrfdSlot
	size  int

	mu sync.Mutex
}

type scrfdSlot struct {
	score, bbox, kps int
	stride           int
	cols             int // feature map edge (size/stride)
	anchors          int // anchors per cell (2 for SCRFD)
}

var scrfdStrides = [3]int{8, 16, 32}

// NewSCRFD opens the det_10g model.
func NewSCRFD(opt Options) (*SCRFD, error) {
	opt.fill()
	if err := ensureEnv(); err != nil {
		return nil, err
	}
	if opt.DetModel == "" {
		return nil, errors.New("face: empty detector model path")
	}
	inputs, outputs, err := ort.GetInputOutputInfo(opt.DetModel)
	if err != nil {
		return nil, fmt.Errorf("face: inspect scrfd: %w", err)
	}
	if len(inputs) != 1 {
		return nil, fmt.Errorf("face: scrfd expects 1 input, got %d", len(inputs))
	}
	if len(outputs) != 9 {
		return nil, fmt.Errorf("face: scrfd expects 9 outputs, got %d", len(outputs))
	}
	size := opt.Size
	if size <= 0 {
		size = 640
	}
	d := &SCRFD{opt: opt, size: size}
	for i := range d.slots {
		d.slots[i] = scrfdSlot{score: -1, bbox: -1, kps: -1, stride: scrfdStrides[i], cols: size / scrfdStrides[i]}
	}

	d.out = make([]*ort.Tensor[float32], len(outputs))
	for i, o := range outputs {
		shape := make([]int64, len(o.Dimensions))
		copy(shape, o.Dimensions)
		if len(shape) == 0 {
			d.Close()
			return nil, fmt.Errorf("face: scrfd output %q has no shape", o.Name)
		}
		t, err := ort.NewEmptyTensor[float32](ort.NewShape(shape...))
		if err != nil {
			d.Close()
			return nil, fmt.Errorf("face: scrfd output %q: %w", o.Name, err)
		}
		d.out[i] = t
		if err := d.classify(i, shape); err != nil {
			d.Close()
			return nil, err
		}
	}
	for si, s := range d.slots {
		if s.score < 0 || s.bbox < 0 || s.kps < 0 {
			d.Close()
			return nil, fmt.Errorf("face: scrfd outputs for stride %d not resolved", scrfdStrides[si])
		}
	}

	in, err := ort.NewTensor(ort.NewShape(1, 3, int64(size), int64(size)), make([]float32, 3*size*size))
	if err != nil {
		d.Close()
		return nil, fmt.Errorf("face: scrfd input: %w", err)
	}
	d.in = in

	names := make([]string, 0, len(outputs))
	for _, o := range outputs {
		names = append(names, o.Name)
	}
	vals := make([]ort.Value, len(d.out))
	for i, t := range d.out {
		vals[i] = t
	}
	so, err := ort.NewSessionOptions()
	if err != nil {
		d.Close()
		return nil, fmt.Errorf("face: session options: %w", err)
	}
	defer so.Destroy()
	for k, v := range map[string]string{
		"session.intra_op.thread_num":     "2",
		"session.inter_op.thread_num":     "1",
		"session.intra_op.allow_spinning": "0",
		"session.inter_op.allow_spinning": "0",
	} {
		if err := so.AddSessionConfigEntry(k, v); err != nil {
			d.Close()
			return nil, fmt.Errorf("face: session option %s: %w", k, err)
		}
	}
	sess, err := ort.NewAdvancedSession(opt.DetModel, []string{inputs[0].Name}, names, []ort.Value{in}, vals, so)
	if err != nil {
		d.Close()
		return nil, fmt.Errorf("face: scrfd session: %w", err)
	}
	d.sess = sess
	opt.Logger.Info("face: scrfd loaded", "model", opt.DetModel, "size", size, "min_score", opt.MinScore)
	return d, nil
}

// classify assigns one output tensor to its slot from its shape alone.
func (d *SCRFD) classify(idx int, shape []int64) error {
	last := shape[len(shape)-1]
	total := int64(1)
	for _, v := range shape {
		total *= v
	}
	// Score tensors may be [1,N,1] or [1,N]; both end up with N values.
	var kind int // 0 score, 1 bbox, 2 kps
	switch last {
	case 4:
		kind = 1
	case 10:
		kind = 2
	default:
		kind = 0
	}
	count := int(total)
	if kind == 1 {
		count /= 4
	}
	if kind == 2 {
		count /= 10
	}
	// Match the anchor count to a stride: (size/stride)^2 * anchors.
	for si, st := range scrfdStrides {
		cols := d.size / st
		if cols == 0 {
			continue
		}
		if count%(cols*cols) != 0 {
			continue
		}
		anchors := count / (cols * cols)
		if anchors < 1 || anchors > 4 {
			continue
		}
		if d.slots[si].anchors != 0 && d.slots[si].anchors != anchors {
			continue
		}
		switch kind {
		case 0:
			if d.slots[si].score >= 0 {
				continue
			}
			d.slots[si].score = idx
		case 1:
			if d.slots[si].bbox >= 0 {
				continue
			}
			d.slots[si].bbox = idx
		case 2:
			if d.slots[si].kps >= 0 {
				continue
			}
			d.slots[si].kps = idx
		}
		d.slots[si].anchors = anchors
		return nil
	}
	return fmt.Errorf("face: scrfd output %d has an unrecognised shape %v", idx, shape)
}

// Close releases the session and tensors.
func (d *SCRFD) Close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sess != nil {
		d.sess.Destroy()
		d.sess = nil
	}
	if d.in != nil {
		d.in.Destroy()
		d.in = nil
	}
	for i, t := range d.out {
		if t != nil {
			t.Destroy()
			d.out[i] = nil
		}
	}
}

// Detect finds faces in one RGB24 frame.
func (d *SCRFD) Detect(rgb []byte, w, h int) ([]Face, error) {
	if w <= 0 || h <= 0 || len(rgb) < w*h*3 {
		return nil, fmt.Errorf("face: bad frame %dx%d (%d bytes)", w, h, len(rgb))
	}
	n := d.size
	scale := math.Min(float64(n)/float64(w), float64(n)/float64(h))
	dw, dh := int(math.Round(float64(w)*scale)), int(math.Round(float64(h)*scale))
	if dw < 1 || dh < 1 {
		return nil, fmt.Errorf("face: frame %dx%d too small", w, h)
	}
	small := resizeRGB(rgb, w, h, dw, dh)
	canvas := make([]byte, n*n*3)
	padX, padY := (n-dw)/2, (n-dh)/2
	for y := 0; y < dh; y++ {
		copy(canvas[((y+padY)*n+padX)*3:((y+padY)*n+padX+dw)*3], small[y*dw*3:(y+1)*dw*3])
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sess == nil {
		return nil, errors.New("face: scrfd closed")
	}
	// The reference preprocessing is (x - 127.5) / 128 with RGB channels.
	data := d.in.GetData()
	plane := n * n
	for i := 0; i < plane; i++ {
		r, g, b := canvas[i*3], canvas[i*3+1], canvas[i*3+2]
		data[i] = (float32(r) - 127.5) / 128
		data[plane+i] = (float32(g) - 127.5) / 128
		data[2*plane+i] = (float32(b) - 127.5) / 128
	}
	if err := d.sess.Run(); err != nil {
		return nil, fmt.Errorf("face: scrfd run: %w", err)
	}
	faces := d.decode()
	out := faces[:0]
	for _, f := range faces {
		bx := (f.Box.X - float64(padX)) / scale
		by := (f.Box.Y - float64(padY)) / scale
		bw := f.Box.W / scale
		bh := f.Box.H / scale
		if bw < 1 || bh < 1 {
			continue
		}
		if bx+bw <= 0 || by+bh <= 0 || bx >= float64(w) || by >= float64(h) {
			continue
		}
		lm := f.Landmarks
		for i := range lm {
			lm[i][0] = (lm[i][0] - float64(padX)) / scale
			lm[i][1] = (lm[i][1] - float64(padY)) / scale
		}
		out = append(out, Face{Box: Box{X: bx, Y: by, W: bw, H: bh}, Score: f.Score, Landmarks: lm})
	}
	return out, nil
}

// decode turns the raw tensors into faces in model-input pixels. The maths
// follows insightface's scrfd.py: predictions are distances from the anchor
// centre, in stride units.
func (d *SCRFD) decode() []Face {
	faces := make([]Face, 0, 16)
	for _, slot := range d.slots {
		scores := d.out[slot.score].GetData()
		bbox := d.out[slot.bbox].GetData()
		kps := d.out[slot.kps].GetData()
		count := len(scores)
		if count == 0 || len(bbox) < count*4 || len(kps) < count*10 {
			continue
		}
		cols := slot.cols
		anchors := slot.anchors
		if anchors < 1 {
			anchors = 1
		}
		st := float64(slot.stride)
		for i := 0; i < count; i++ {
			score := float64(scores[i])
			if score < d.opt.MinScore {
				continue
			}
			cell := i / anchors
			cx := float64(cell%cols) * st
			cy := float64(cell/cols) * st
			x1 := cx - float64(bbox[i*4])*st
			y1 := cy - float64(bbox[i*4+1])*st
			x2 := cx + float64(bbox[i*4+2])*st
			y2 := cy + float64(bbox[i*4+3])*st
			if x2-x1 < 2 || y2-y1 < 2 {
				continue
			}
			f := Face{Box: Box{X: x1, Y: y1, W: x2 - x1, H: y2 - y1}, Score: score}
			for k := 0; k < 5; k++ {
				f.Landmarks[k][0] = cx + float64(kps[i*10+k*2])*st
				f.Landmarks[k][1] = cy + float64(kps[i*10+k*2+1])*st
			}
			faces = append(faces, f)
		}
	}
	faces = nmsFaces(faces, 0.4)
	if len(faces) > d.opt.MaxFaces {
		faces = faces[:d.opt.MaxFaces]
	}
	return faces
}
