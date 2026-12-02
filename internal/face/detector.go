package face

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"sync"

	ort "github.com/yalue/onnxruntime_go"
)

// Detector owns one YuNet session. Detect is safe for concurrent use.
type Detector struct {
	opt  Options
	sess *ort.AdvancedSession
	in   *ort.Tensor[float32]
	out  []*ort.Tensor[float32]
	// outIdx maps a logical tensor (cls/obj/bbox/kps 脳 stride) to its slot in
	// the model's output list. Resolved by name at load time so a re-exported
	// model with a different output order still works.
	cls, obj, bbox, kps [3]int
	strides            [3]int

	mu sync.Mutex
}

// strides are fixed by the architecture: 640/8, 640/16, 640/32.
var yunetStrides = [3]int{8, 16, 32}

// NewDetector opens the YuNet model.
func NewDetector(opt Options) (*Detector, error) {
	opt.fill()
	if err := ensureEnv(); err != nil {
		return nil, err
	}
	if opt.DetModel == "" {
		return nil, errors.New("face: empty detector model path")
	}
	inputs, outputs, err := ort.GetInputOutputInfo(opt.DetModel)
	if err != nil {
		return nil, fmt.Errorf("face: inspect detector: %w", err)
	}
	if len(inputs) != 1 {
		return nil, fmt.Errorf("face: detector expects 1 input, got %d", len(inputs))
	}
	if len(outputs) != 12 {
		return nil, fmt.Errorf("face: detector expects 12 outputs, got %d", len(outputs))
	}
	n := opt.Size
	in, err := ort.NewTensor(ort.NewShape(1, 3, int64(n), int64(n)), make([]float32, 3*n*n))
	if err != nil {
		return nil, fmt.Errorf("face: detector input: %w", err)
	}

	d := &Detector{opt: opt, in: in}
	names := make([]string, 0, len(outputs))
	for _, o := range outputs {
		names = append(names, o.Name)
	}
	for i := range d.cls {
		d.cls[i], d.obj[i], d.bbox[i], d.kps[i] = -1, -1, -1, -1
	}

	// Allocate tensors in the model's own output order.
	d.out = make([]*ort.Tensor[float32], len(outputs))
	for i, o := range outputs {
		shape := make([]int64, len(o.Dimensions))
		copy(shape, o.Dimensions)
		if len(shape) == 0 {
			d.Close()
			return nil, fmt.Errorf("face: output %q has no shape", o.Name)
		}
		t, err := ort.NewEmptyTensor[float32](ort.NewShape(shape...))
		if err != nil {
			d.Close()
			return nil, fmt.Errorf("face: detector output %q: %w", o.Name, err)
		}
		d.out[i] = t
		if kind, st, ok := parseOutputName(o.Name); ok {
			si := strideIndex(st)
			if si < 0 {
				continue
			}
			switch kind {
			case "cls":
				d.cls[si] = i
			case "obj":
				d.obj[si] = i
			case "bbox":
				d.bbox[si] = i
			case "kps":
				d.kps[si] = i
			}
		}
	}
	// Every stride must have resolved all four tensor kinds by name; a missing
	// one means the export changed and the decode would read garbage.
	for si, st := range yunetStrides {
		for _, idx := range []int{d.cls[si], d.obj[si], d.bbox[si], d.kps[si]} {
			if idx < 0 {
				d.Close()
				return nil, fmt.Errorf("face: detector outputs for stride %d not resolved (have %v)", st, names)
			}
		}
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
		return nil, fmt.Errorf("face: detector session: %w", err)
	}
	d.sess = sess
	opt.Logger.Info("face: detector loaded", "model", opt.DetModel, "size", n, "min_score", opt.MinScore)
	return d, nil
}

// parseOutputName splits "cls_8" into ("cls", 8, true).
func parseOutputName(name string) (string, int, bool) {
	for i := len(name) - 1; i >= 0; i-- {
		if name[i] == '_' {
			var st int
			if _, err := fmt.Sscanf(name[i+1:], "%d", &st); err != nil {
				return "", 0, false
			}
			return name[:i], st, true
		}
	}
	return "", 0, false
}

func strideIndex(st int) int {
	for i, v := range yunetStrides {
		if v == st {
			return i
		}
	}
	return -1
}

// Close releases the session and tensors.
func (d *Detector) Close() {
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

// Detect finds faces in one RGB24 frame of w脳h pixels. The frame is resized
// (aspect kept, letterboxed) to the model input, then boxes and landmarks are
// mapped back to pixel coordinates of the original frame.
func (d *Detector) Detect(rgb []byte, w, h int) ([]Face, error) {
	if w <= 0 || h <= 0 || len(rgb) < w*h*3 {
		return nil, fmt.Errorf("face: bad frame %dx%d (%d bytes)", w, h, len(rgb))
	}
	n := d.opt.Size
	scale := math.Min(float64(n)/float64(w), float64(n)/float64(h))
	dw, dh := int(math.Round(float64(w)*scale)), int(math.Round(float64(h)*scale))
	if dw < 1 || dh < 1 {
		return nil, fmt.Errorf("face: frame %dx%d too small", w, h)
	}
	small := resizeRGB(rgb, w, h, dw, dh)

	// Letterbox into a square canvas: the model has no notion of padding, and
	// the reference implementation feeds the plain resized image, so pad with
	// black at the right/bottom edge.
	canvas := make([]byte, n*n*3)
	padX, padY := (n-dw)/2, (n-dh)/2
	for y := 0; y < dh; y++ {
		copy(canvas[((y+padY)*n+padX)*3:((y+padY)*n+padX+dw)*3], small[y*dw*3:(y+1)*dw*3])
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sess == nil {
		return nil, errors.New("face: detector closed")
	}
	data := d.in.GetData()
	plane := n * n
	div := float32(1)
	if d.opt.UnitScale {
		div = 255
	}
	for i := 0; i < plane; i++ {
		r, g, b := canvas[i*3], canvas[i*3+1], canvas[i*3+2]
		if !d.opt.RGBOrder {
			r, b = b, r
		}
		data[i] = float32(r) / div
		data[plane+i] = float32(g) / div
		data[2*plane+i] = float32(b) / div
	}
	if err := d.sess.Run(); err != nil {
		return nil, fmt.Errorf("face: run: %w", err)
	}

	faces := d.decode(n)
	out := faces[:0]
	for _, f := range faces {
		// Map from the letterboxed model space back to source pixels.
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

// decode turns the 12 raw tensors into faces in model-input pixel space.
func (d *Detector) decode(size int) []Face {
	faces := make([]Face, 0, 16)
	for si, st := range yunetStrides {
		cols := size / st
		cls := d.out[d.cls[si]].GetData()
		obj := d.out[d.obj[si]].GetData()
		bbox := d.out[d.bbox[si]].GetData()
		kps := d.out[d.kps[si]].GetData()
		count := cols * cols
		if len(cls) < count || len(obj) < count || len(bbox) < count*4 || len(kps) < count*10 {
			continue
		}
		for i := 0; i < count; i++ {
			score := math.Sqrt(clamp01f(float64(cls[i])) * clamp01f(float64(obj[i])))
			if score < d.opt.MinScore {
				continue
			}
			cx := (float64(i%cols) + float64(bbox[i*4])) * float64(st)
			cy := (float64(i/cols) + float64(bbox[i*4+1])) * float64(st)
			bw := math.Exp(float64(bbox[i*4+2])) * float64(st)
			bh := math.Exp(float64(bbox[i*4+3])) * float64(st)
			if bw < 2 || bh < 2 {
				continue
			}
			f := Face{
				Box:   Box{X: cx - bw/2, Y: cy - bh/2, W: bw, H: bh},
				Score: score,
			}
			for k := 0; k < 5; k++ {
				f.Landmarks[k][0] = (float64(i%cols) + float64(kps[i*10+k*2])) * float64(st)
				f.Landmarks[k][1] = (float64(i/cols) + float64(kps[i*10+k*2+1])) * float64(st)
			}
			faces = append(faces, f)
		}
	}
	faces = nmsFaces(faces, 0.3)
	if len(faces) > d.opt.MaxFaces {
		faces = faces[:d.opt.MaxFaces]
	}
	return faces
}

// nms is the face-level NMS used by decode (greedy, score descending).
func nms(in []Face, iouTh float64) []Face { return nmsFaces(in, iouTh) }

func nmsFaces(in []Face, iouTh float64) []Face {
	if len(in) < 2 {
		return in
	}
	sort.SliceStable(in, func(i, j int) bool { return in[i].Score > in[j].Score })
	kept := make([]Face, 0, len(in))
	for _, f := range in {
		drop := false
		for _, k := range kept {
			if iouBox(k.Box, f.Box) > iouTh {
				drop = true
				break
			}
		}
		if !drop {
			kept = append(kept, f)
		}
	}
	return kept
}

func iouBox(a, b Box) float64 {
	ix1, iy1 := math.Max(a.X, b.X), math.Max(a.Y, b.Y)
	ix2, iy2 := math.Min(a.X+a.W, b.X+b.W), math.Min(a.Y+a.H, b.Y+b.H)
	iw, ih := ix2-ix1, iy2-iy1
	if iw <= 0 || ih <= 0 {
		return 0
	}
	inter := iw * ih
	union := a.W*a.H + b.W*b.H - inter
	if union <= 0 {
		return 0
	}
	return inter / union
}

func clamp01f(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

