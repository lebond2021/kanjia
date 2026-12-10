package face

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	ort "github.com/yalue/onnxruntime_go"
)

// Detector kinds. "auto" picks SCRFD when the model has nine outputs (the
// insightface layout) and YuNet when it has twelve named ones.
const (
	KindAuto  = "auto"
	KindSCRFD = "scrfd"
	KindYuNet = "yunet"
	KindArc   = "arcface"
	KindSFace = "sface"
)

// Options configures the detector, the recognizer and the matching policy.
type Options struct {
	LibPath   string // onnxruntime shared library
	DetModel  string // YuNet or SCRFD ONNX
	RecModel  string // SFace or ArcFace ONNX
	Size      int    // detector input edge, default 640
	MinScore  float64
	MaxFaces  int
	MinFacePx float64 // ignore faces smaller than this many pixels
	Threads   int     // ORT intra-op threads (advisory)
	// DetKind and RecKind are auto|scrfd|yunet and auto|arcface|sface. Empty
	// means auto, which is what almost every install wants: the kind follows
	// from the model file.
	DetKind string
	RecKind string
	// MatchThreshold is the cosine similarity needed to name a face, and
	// MatchMargin the lead the winner must have over the runner-up.
	MatchThresh float64
	MatchMargin float64
	// Detector preprocessing for YuNet; zero values mean the OpenCV reference
	// behaviour (raw 0..255, BGR).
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
	if o.DetKind == "" {
		o.DetKind = KindAuto
	}
	if o.RecKind == "" {
		o.RecKind = KindAuto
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

// faceDetector is the surface both detectors implement.
type faceDetector interface {
	Detect(rgb []byte, w, h int) ([]Face, error)
	Close()
}

// Engine owns both ONNX sessions. DetectAndEmbed is safe for concurrent use.
type Engine struct {
	opt    Options
	det    faceDetector
	detKnd string
	rec    *recognizer

	// The identities are computed once, at load, from the files that were
	// actually opened. They are the only thing that can tell two same-named
	// models apart.
	detID ModelIdentity
	recID ModelIdentity
}

// New opens both models.
func New(opt Options) (*Engine, error) {
	opt.fill()
	if err := Init(opt.LibPath); err != nil {
		return nil, err
	}
	kind := strings.ToLower(strings.TrimSpace(opt.DetKind))
	if kind == "" || kind == KindAuto {
		kind = detectKind(opt.DetModel)
	}
	var det faceDetector
	var err error
	switch kind {
	case KindSCRFD:
		det, err = NewSCRFD(opt)
	case KindYuNet:
		det, err = NewDetector(opt)
	default:
		return nil, fmt.Errorf("face: unknown detector kind %q", opt.DetKind)
	}
	if err != nil {
		return nil, err
	}
	rec, err := newRecognizer(opt)
	if err != nil {
		det.Close()
		return nil, err
	}
	eng := &Engine{opt: opt, det: det, detKnd: kind, rec: rec}
	eng.recID = identityFor(opt.RecModel, eng.ModelName())
	if opt.DetModel != "" {
		eng.detID = identityFor(opt.DetModel, kind)
	}
	if eng.recID.Known() {
		opt.Logger.Info("face: recognizer identity", "model", eng.ModelName(),
			"sha256", eng.recID.Short, "bytes", eng.recID.Size)
	} else {
		opt.Logger.Warn("face: recognizer identity unknown", "model", eng.ModelName(),
			"error", eng.recID.Error)
	}
	return eng, nil
}

// RecognizerIdentity reports the content identity of the embedding model that is
// loaded right now.
func (e *Engine) RecognizerIdentity() ModelIdentity { return e.recID }

// DetectorIdentity reports the content identity of the detector model.
func (e *Engine) DetectorIdentity() ModelIdentity { return e.detID }

// detectKind reads the model and decides from the output count.
func detectKind(path string) string {
	if path == "" {
		return KindYuNet
	}
	_, outputs, err := ort.GetInputOutputInfo(path)
	if err != nil {
		return KindYuNet
	}
	if len(outputs) == 9 {
		return KindSCRFD
	}
	return KindYuNet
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

// DetectorName reports which detector is running, for the status endpoint.
func (e *Engine) DetectorName() string { return e.detKnd }

// Dim is the embedding size: 128 for SFace, 512 for ArcFace R50.
func (e *Engine) Dim() int { return e.rec.dim }

// ModelName identifies the embedding model. It is stored next to every vector,
// because a 128-d SFace vector and a 512-d ArcFace vector cannot be compared.
func (e *Engine) ModelName() string {
	if e.rec.kind == KindArc || e.rec.dim == 512 {
		return "arcface-r50"
	}
	return "sface-128"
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

// recognizer turns an aligned 112×112 face into an embedding: 128-d for SFace,
// 512-d for ArcFace R50.
type recognizer struct {
	path string
	kind string
	dim  int
	sess *ort.AdvancedSession
	in   *ort.Tensor[float32]
	out  *ort.Tensor[float32]

	// mean and inv implement (x-mean)/scale. SFace on this export wants raw
	// 0..255 (measured: different people sit at cosine ≈0.18, the same face
	// rescaled stays ≈0.94); ArcFace wants (x-127.5)/127.5.
	mean float32
	inv  float32
	bgr  bool

	mu sync.Mutex
}

func newRecognizer(opt Options) (*recognizer, error) {
	if err := ensureEnv(); err != nil {
		return nil, err
	}
	if opt.RecModel == "" {
		return nil, errors.New("face: 未配置识别模型路径")
	}
	inputs, outputs, err := ort.GetInputOutputInfo(opt.RecModel)
	if err != nil {
		return nil, fmt.Errorf("face: 读取识别模型：%w", err)
	}
	if len(inputs) != 1 || len(outputs) != 1 {
		return nil, fmt.Errorf("face: 识别模型需要 1 进 1 出，实际 %d/%d", len(inputs), len(outputs))
	}
	dim := 128
	if d := outputs[0].Dimensions; len(d) > 0 && d[len(d)-1] > 0 {
		dim = int(d[len(d)-1])
	}
	kind := strings.ToLower(strings.TrimSpace(opt.RecKind))
	if kind == "" || kind == KindAuto {
		if dim >= 512 {
			kind = KindArc
		} else {
			kind = KindSFace
		}
	}
	mean, inv := float32(0), float32(1)
	switch kind {
	case KindArc:
		mean, inv = 127.5, 1.0/127.5
	case KindSFace:
		mean, inv = 0, 1
	default:
		return nil, fmt.Errorf("face: unknown recognizer kind %q", opt.RecKind)
	}
	in, err := ort.NewTensor(ort.NewShape(1, 3, 112, 112), make([]float32, 3*112*112))
	if err != nil {
		return nil, fmt.Errorf("face: 识别输入张量：%w", err)
	}
	out, err := ort.NewEmptyTensor[float32](ort.NewShape(1, int64(dim)))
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
	sess, err := ort.NewAdvancedSession(opt.RecModel,
		[]string{inputs[0].Name}, []string{outputs[0].Name},
		[]ort.Value{in}, []ort.Value{out}, so)
	if err != nil {
		in.Destroy()
		out.Destroy()
		return nil, fmt.Errorf("face: 识别会话：%w", err)
	}
	opt.Logger.Info("face: recognizer loaded", "model", opt.RecModel, "dim", dim, "kind", kind)
	return &recognizer{path: opt.RecModel, kind: kind, dim: dim, sess: sess, in: in, out: out, mean: mean, inv: inv}, nil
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
	for i := 0; i < plane; i++ {
		rr, g, b := aligned[i*3], aligned[i*3+1], aligned[i*3+2]
		if r.bgr {
			rr, b = b, rr
		}
		data[i] = (float32(rr) - r.mean) * r.inv
		data[plane+i] = (float32(g) - r.mean) * r.inv
		data[2*plane+i] = (float32(b) - r.mean) * r.inv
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
