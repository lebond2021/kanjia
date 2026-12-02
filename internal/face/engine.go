package face

import (
	"errors"
	"fmt"
	"log/slog"
	"sync"

	ort "github.com/yalue/onnxruntime_go"
)

// Options configures the detector, the recognizer and the matching policy.
type Options struct {
	LibPath   string // onnxruntime shared library
	DetModel  string // YuNet ONNX
	RecModel  string // SFace ONNX
	Size      int    // detector input edge, default 640
	MinScore  float64
	MaxFaces  int
	MinFacePx float64 // ignore faces smaller than this many pixels
	Threads   int     // ORT intra-op threads (advisory)
	// MatchThreshold is the cosine similarity needed to name a face, and
	// MatchMargin the lead the winner must have over the runner-up.
	MatchThresh float64
	MatchMargin float64
	// Detector preprocessing; zero values mean the OpenCV reference behaviour
	// (raw 0..255, BGR).
	UnitScale bool
	RGBOrder  bool
	Logger    *slog.Logger
}

func (o *Options) fill() {
	if o.Size <= 0 {
		o.Size = 640
	}
	if o.MinScore <= 0 {
		o.MinScore = 0.6
	}
	if o.MaxFaces <= 0 {
		o.MaxFaces = 8
	}
	if o.MinFacePx <= 0 {
		o.MinFacePx = 40
	}
	if o.Threads <= 0 {
		o.Threads = 2
	}
	if o.MatchThresh <= 0 {
		o.MatchThresh = 0.5
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
}

// Candidate is one detected face plus its embedding.
type Candidate struct {
	Face Face
	Vec  []float32
}

// Engine owns both ONNX sessions. DetectAndEmbed is safe for concurrent use.
type Engine struct {
	opt Options
	det *Detector
	rec *recognizer
}

// New opens both models.
func New(opt Options) (*Engine, error) {
	opt.fill()
	if err := Init(opt.LibPath); err != nil {
		return nil, err
	}
	det, err := NewDetector(opt)
	if err != nil {
		return nil, err
	}
	rec, err := newRecognizer(opt.RecModel, opt.Logger)
	if err != nil {
		det.Close()
		return nil, err
	}
	return &Engine{opt: opt, det: det, rec: rec}, nil
}

// Close releases both sessions.
func (e *Engine) Close() {
	if e.det != nil {
		e.det.Close()
	}
	if e.rec != nil {
		e.rec.Close()
	}
}

// DetectAndEmbed finds every face above the thresholds and computes its
// embedding. Faces smaller than MinFacePx are dropped before the recognizer
// runs, because a 20px crop produces a useless vector.
func (e *Engine) DetectAndEmbed(rgb []byte, w, h int) ([]Candidate, error) {
	out, err := e.detectOnce(rgb, w, h)
	if err != nil || len(out) > 0 {
		return out, err
	}
	// Nothing found on the original: distant faces in a wide shot are only a
	// few pixels wide, so retry once at 2x before giving up. The cap keeps a
	// 4K frame from doubling into a 100 MB buffer.
	if w*h > 0 && w*h <= 1600*1600 {
		up := resizeRGB(rgb, w, h, w*2, h*2)
		if up != nil {
			if got, err2 := e.detectOnce(up, w*2, h*2); err2 == nil && len(got) > 0 {
				for i := range got {
					got[i].Face.Box.X /= 2
					got[i].Face.Box.Y /= 2
					got[i].Face.Box.W /= 2
					got[i].Face.Box.H /= 2
					for k := range got[i].Face.Landmarks {
						got[i].Face.Landmarks[k][0] /= 2
						got[i].Face.Landmarks[k][1] /= 2
					}
				}
				return got, nil
			}
		}
	}
	return out, err
}

func (e *Engine) detectOnce(rgb []byte, w, h int) ([]Candidate, error) {
	faces, err := e.det.Detect(rgb, w, h)
	if err != nil {
		return nil, err
	}
	out := make([]Candidate, 0, len(faces))
	for _, f := range faces {
		if e.opt.MinFacePx > 0 && (f.Box.W < e.opt.MinFacePx || f.Box.H < e.opt.MinFacePx) {
			continue
		}
		vec, err := e.rec.EmbedFace(rgb, w, h, f)
		if err != nil {
			continue
		}
		out = append(out, Candidate{Face: f, Vec: vec})
	}
	return out, nil
}

// recognizer runs SFace to turn an aligned 112×112 face into a 128-d embedding.
type recognizer struct {
	path string
	sess *ort.AdvancedSession
	in   *ort.Tensor[float32]
	out  *ort.Tensor[float32]

	// unit scales pixels to 0..1 and bgr swaps red/blue. Measured on this
	// export: raw 0..255 keeps different people at cosine ≈0.18 while the same
	// face rescaled stays ≈0.94; feeding 0..1 collapses everything to ≈0.90.
	unit bool
	bgr  bool

	mu sync.Mutex
}

func newRecognizer(modelPath string, logger *slog.Logger) (*recognizer, error) {
	if err := ensureEnv(); err != nil {
		return nil, err
	}
	if modelPath == "" {
		return nil, errors.New("face: 未配置识别模型路径")
	}
	inputs, outputs, err := ort.GetInputOutputInfo(modelPath)
	if err != nil {
		return nil, fmt.Errorf("face: 读取识别模型：%w", err)
	}
	if len(inputs) != 1 || len(outputs) != 1 {
		return nil, fmt.Errorf("face: 识别模型需要 1 进 1 出，实际 %d/%d", len(inputs), len(outputs))
	}
	in, err := ort.NewTensor(ort.NewShape(1, 3, 112, 112), make([]float32, 3*112*112))
	if err != nil {
		return nil, fmt.Errorf("face: 识别输入张量：%w", err)
	}
	out, err := ort.NewEmptyTensor[float32](ort.NewShape(1, 128))
	if err != nil {
		in.Destroy()
		return nil, fmt.Errorf("face: 识别输出张量：%w", err)
	}
	so, err := ort.NewSessionOptions()
	if err != nil {
		in.Destroy()
		out.Destroy()
		return nil, fmt.Errorf("face: session options: %w", err)
	}
	defer so.Destroy()
	for k, v := range map[string]string{
		"session.intra_op.thread_num":     "1",
		"session.inter_op.thread_num":     "1",
		"session.intra_op.allow_spinning": "0",
		"session.inter_op.allow_spinning": "0",
	} {
		if err := so.AddSessionConfigEntry(k, v); err != nil {
			in.Destroy()
			out.Destroy()
			return nil, fmt.Errorf("face: session option %s: %w", k, err)
		}
	}
	sess, err := ort.NewAdvancedSession(modelPath,
		[]string{inputs[0].Name}, []string{outputs[0].Name},
		[]ort.Value{in}, []ort.Value{out}, so)
	if err != nil {
		in.Destroy()
		out.Destroy()
		return nil, fmt.Errorf("face: 识别会话：%w", err)
	}
	if logger == nil {
		logger = slog.Default()
	}
	logger.Info("face: recognizer loaded", "model", modelPath, "dim", 128)
	return &recognizer{path: modelPath, sess: sess, in: in, out: out}, nil
}

func (r *recognizer) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sess != nil {
		r.sess.Destroy()
		r.sess = nil
	}
	if r.in != nil {
		r.in.Destroy()
		r.in = nil
	}
	if r.out != nil {
		r.out.Destroy()
		r.out = nil
	}
}

// Embed returns the embedding of one aligned 112×112 RGB face.
func (r *recognizer) Embed(aligned []byte) ([]float32, error) {
	if len(aligned) < 112*112*3 {
		return nil, fmt.Errorf("face: 对齐图太小：%d", len(aligned))
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sess == nil {
		return nil, errors.New("face: 识别器已关闭")
	}
	const plane = 112 * 112
	data := r.in.GetData()
	div := float32(1)
	if r.unit {
		div = 255
	}
	for i := 0; i < plane; i++ {
		rr, g, b := aligned[i*3], aligned[i*3+1], aligned[i*3+2]
		if r.bgr {
			rr, b = b, rr
		}
		data[i] = float32(rr) / div
		data[plane+i] = float32(g) / div
		data[2*plane+i] = float32(b) / div
	}
	if err := r.sess.Run(); err != nil {
		return nil, fmt.Errorf("face: 识别推理：%w", err)
	}
	src := r.out.GetData()
	vec := make([]float32, len(src))
	copy(vec, src)
	return vec, nil
}

// EmbedFace aligns one detected face and returns its embedding.
func (r *recognizer) EmbedFace(rgb []byte, w, h int, f Face) ([]float32, error) {
	aligned, err := alignFace(rgb, w, h, f.Landmarks)
	if err != nil {
		return nil, err
	}
	return r.Embed(aligned)
}
