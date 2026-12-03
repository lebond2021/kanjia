// Package ai runs a YOLOv8/v11 ONNX detector through ONNX Runtime. The model is
// exported with a dynamic batch/shape, so the detector resizes nothing itself:
// the decode pipeline already produces a letterboxed square frame.
package ai

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"

	ort "github.com/yalue/onnxruntime_go"
)

// Box is a normalized rectangle (0..1) relative to the model input.
type Box struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// Detection is one detected object.
type Detection struct {
	Class int     `json:"class"`
	Label string  `json:"label"`
	Score float64 `json:"score"`
	Box   Box     `json:"box"`
	// TrackID is filled in by the runtime's tracker, not by the detector. It is
	// the identity of this object across frames; 0 means "not tracked".
	TrackID int64 `json:"track_id,omitempty"`
}

// Options configures a Detector.
type Options struct {
	LibPath   string
	ModelPath string
	Size      int     // model input size, default 640
	MinScore  float64 // default 0.45, used when PerKind has no entry
	MaxItems  int     // default 64
	Classes   []int   // optional class allowlist (COCO indices)
	// PerKind overrides MinScore for a whole event kind ("person", "vehicle",
	// "pet"). A cat fills far fewer pixels than a car, so the same threshold
	// that keeps cars quiet silently drops every pet.
	PerKind map[string]float64
	Logger  *slog.Logger
	// Provider picks where inference runs: "cpu" (default) or "openvino".
	// OpenVINO only works when the libonnxruntime on disk was built with the
	// OpenVINO execution provider; New falls back to CPU and says so loudly
	// rather than leaving detection dead.
	Provider string
	// OpenVINODevice is the device_type handed to that provider ("CPU",
	// "GPU", "AUTO"). Empty means "CPU".
	OpenVINODevice string
	// Threads is the intra-op thread count. 0 keeps the conservative default
	// of 2, which suits a NAS shared with the recorder and the UI.
	Threads int
}

// minFor returns the score threshold that applies to one COCO class.
func (o *Options) minFor(class int) float64 {
	if v, ok := o.PerKind[Kind(class)]; ok && v > 0 {
		return v
	}
	return o.MinScore
}

func (o *Options) fill() {
	if o.Size <= 0 {
		o.Size = 640
	}
	if o.MinScore <= 0 {
		o.MinScore = 0.45
	}
	if o.MaxItems <= 0 {
		o.MaxItems = 64
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	o.Provider = NormalizeProvider(o.Provider)
	if o.OpenVINODevice == "" {
		o.OpenVINODevice = "CPU"
	}
	if o.Threads < 0 {
		o.Threads = 0
	}
	if o.Threads > 16 {
		o.Threads = 16
	}
}

// NormalizeProvider maps a configured name onto the two providers this build
// knows how to ask for. Unknown names mean CPU: a typo must not disable
// detection.
func NormalizeProvider(p string) string {
	if strings.EqualFold(strings.TrimSpace(p), ProviderOpenVINO) {
		return ProviderOpenVINO
	}
	return ProviderCPU
}

// Provider names accepted in the config.
const (
	ProviderCPU      = "cpu"
	ProviderOpenVINO = "openvino"
)

var (
	envOnce sync.Once
	envErr  error
)

// Init loads the ONNX Runtime shared library once per process.
func Init(libPath string) error {
	envOnce.Do(func() {
		if libPath == "" {
			envErr = errors.New("ai: empty onnxruntime library path")
			return
		}
		if _, err := os.Stat(libPath); err != nil {
			envErr = fmt.Errorf("ai: onnxruntime library: %w", err)
			return
		}
		ort.SetSharedLibraryPath(libPath)
		envErr = ort.InitializeEnvironment()
	})
	return envErr
}

// Version reports the ONNX Runtime version, or "" when not initialised.
func Version() string {
	if envErr != nil {
		return ""
	}
	return ort.GetVersion()
}

// Detector owns one ONNX session. Detect is safe for concurrent use.
type Detector struct {
	opt  Options
	sess *ort.AdvancedSession
	in   *ort.Tensor[float32]
	out  *ort.Tensor[float32]

	provider string
	threads  int

	mu sync.Mutex
}

// New opens the model and allocates the input/output tensors.
func New(opt Options) (*Detector, error) {
	opt.fill()
	if envErr != nil {
		return nil, envErr
	}
	inputs, outputs, err := ort.GetInputOutputInfo(opt.ModelPath)
	if err != nil {
		return nil, fmt.Errorf("ai: inspect model: %w", err)
	}
	if len(inputs) != 1 || len(outputs) != 1 {
		return nil, fmt.Errorf("ai: expected 1 input and 1 output, got %d/%d", len(inputs), len(outputs))
	}
	n := opt.Size
	in, err := ort.NewTensor(ort.NewShape(1, 3, int64(n), int64(n)), make([]float32, 3*n*n))
	if err != nil {
		return nil, fmt.Errorf("ai: input tensor: %w", err)
	}
	out, err := ort.NewEmptyTensor[float32](ort.NewShape(1, 84, 8400))
	if err != nil {
		in.Destroy()
		return nil, fmt.Errorf("ai: output tensor: %w", err)
	}
	// Keep inference cheap and predictable on a shared NAS CPU: the intra-op
	// thread count is configurable (default two), one inter-op thread, and no
	// spin-waiting between runs (the ORT default spins worker threads, which
	// shows up as several busy cores).
	provider := opt.Provider
	so, err := newSessionOptions(provider, opt)
	if err != nil && provider == ProviderOpenVINO {
		// The OpenVINO provider is a build-time option of libonnxruntime: a
		// stock build refuses to even attach it ("failed to load shared
		// library"). Dropping to CPU beats turning detection off because of a
		// settings value.
		opt.Logger.Warn("ai: openvino unavailable, falling back to cpu", "err", err)
		provider = ProviderCPU
		so, err = newSessionOptions(provider, opt)
	}
	if err != nil {
		in.Destroy()
		out.Destroy()
		return nil, err
	}
	sess, err := ort.NewAdvancedSession(opt.ModelPath,
		[]string{inputs[0].Name}, []string{outputs[0].Name},
		[]ort.Value{in}, []ort.Value{out}, so)
	so.Destroy()
	if err != nil && provider == ProviderOpenVINO {
		// The OpenVINO provider is a build-time option of libonnxruntime. A
		// stock build answers "no such provider", and dropping to CPU is far
		// better than turning detection off because of a settings value.
		opt.Logger.Warn("ai: openvino unavailable, falling back to cpu", "err", err)
		provider = ProviderCPU
		so, oerr := newSessionOptions(provider, opt)
		if oerr == nil {
			sess, err = ort.NewAdvancedSession(opt.ModelPath,
				[]string{inputs[0].Name}, []string{outputs[0].Name},
				[]ort.Value{in}, []ort.Value{out}, so)
			so.Destroy()
		}
	}
	if err != nil {
		in.Destroy()
		out.Destroy()
		return nil, fmt.Errorf("ai: session: %w", err)
	}
	threads := opt.Threads
	if threads <= 0 {
		threads = defaultThreads
	}
	opt.Logger.Info("ai: model loaded", "model", opt.ModelPath, "size", n, "min_score", opt.MinScore,
		"person_min", opt.minFor(0), "vehicle_min", opt.minFor(2), "pet_min", opt.minFor(16),
		"runtime", ort.GetVersion(), "provider", provider, "threads", threads)
	return &Detector{opt: opt, sess: sess, in: in, out: out, provider: provider, threads: threads}, nil
}

// defaultThreads matches the pre-config behaviour.
const defaultThreads = 2

// newSessionOptions builds one set of options for the given provider. The
// caller owns the result and must Destroy it.
func newSessionOptions(provider string, opt Options) (*ort.SessionOptions, error) {
	so, err := ort.NewSessionOptions()
	if err != nil {
		return nil, fmt.Errorf("ai: session options: %w", err)
	}
	threads := opt.Threads
	if threads <= 0 {
		threads = defaultThreads
	}
	for k, v := range map[string]string{
		"session.intra_op.thread_num":     strconv.Itoa(threads),
		"session.inter_op.thread_num":     "1",
		"session.intra_op.allow_spinning": "0",
		"session.inter_op.allow_spinning": "0",
	} {
		if err := so.AddSessionConfigEntry(k, v); err != nil {
			so.Destroy()
			return nil, fmt.Errorf("ai: session option %s: %w", k, err)
		}
	}
	if provider == ProviderOpenVINO {
		if err := so.AppendExecutionProviderOpenVINO(map[string]string{
			"device_type": opt.OpenVINODevice,
		}); err != nil {
			so.Destroy()
			return nil, fmt.Errorf("ai: openvino provider: %w", err)
		}
	}
	return so, nil
}

// Provider reports where inference actually runs ("cpu" or "openvino").
func (d *Detector) Provider() string { return d.provider }

// Threads reports the intra-op thread count the session was built with.
func (d *Detector) Threads() int { return d.threads }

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
	if d.out != nil {
		d.out.Destroy()
		d.out = nil
	}
}

// Detect runs the model on one RGB24 frame of exactly Size×Size pixels.
// A larger buffer is rejected instead of being read from its top-left corner:
// that silent crop is how object detection stopped working when the decoder
// moved from 640 to 960 square frames.
func (d *Detector) Detect(rgb []byte) ([]Detection, error) {
	n := d.opt.Size
	if want := n * n * 3; len(rgb) != want {
		return nil, fmt.Errorf("ai: frame is %d bytes, want %d (%d×%d RGB)", len(rgb), want, n, n)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sess == nil {
		return nil, errors.New("ai: detector closed")
	}

	// NCHW float32, RGB, 0..1.
	data := d.in.GetData()
	plane := n * n
	for i := 0; i < plane; i++ {
		data[i] = float32(rgb[i*3]) / 255
		data[plane+i] = float32(rgb[i*3+1]) / 255
		data[2*plane+i] = float32(rgb[i*3+2]) / 255
	}
	if err := d.sess.Run(); err != nil {
		return nil, fmt.Errorf("ai: run: %w", err)
	}
	return d.decode(d.out.GetData(), n), nil
}

// decode turns the raw [1,84,8400] tensor into detections. It is separate from
// Detect so it can be tested without ONNX Runtime.
func (d *Detector) decode(raw []float32, size int) []Detection {
	const stride = 8400
	if len(raw) < 84*stride {
		return nil
	}
	allow := map[int]bool{}
	for _, c := range d.opt.Classes {
		allow[c] = true
	}
	out := make([]Detection, 0, 16)
	for i := 0; i < stride; i++ {
		best, bestScore := -1, float32(0)
		for c := 0; c < 80; c++ {
			s := raw[(4+c)*stride+i]
			if s > bestScore {
				bestScore, best = s, c
			}
		}
		if best < 0 {
			continue
		}
		if len(allow) > 0 && !allow[best] {
			continue
		}
		if float64(bestScore) < d.opt.minFor(best) {
			continue
		}
		cx := float64(raw[i])
		cy := float64(raw[stride+i])
		w := float64(raw[2*stride+i])
		h := float64(raw[3*stride+i])
		if w <= 0 || h <= 0 {
			continue
		}
		box := Box{
			X: clamp01((cx - w/2) / float64(size)),
			Y: clamp01((cy - h/2) / float64(size)),
			W: clamp01(w / float64(size)),
			H: clamp01(h / float64(size)),
		}
		if box.W <= 0 || box.H <= 0 {
			continue
		}
		out = append(out, Detection{Class: best, Label: Label(best), Score: float64(bestScore), Box: box})
	}
	out = NMS(out, 0.45)
	if len(out) > d.opt.MaxItems {
		out = out[:d.opt.MaxItems]
	}
	return out
}

// NMS removes overlapping boxes of the same class (greedy, score descending).
func NMS(dets []Detection, iouThreshold float64) []Detection {
	if len(dets) < 2 {
		return dets
	}
	sort.SliceStable(dets, func(i, j int) bool { return dets[i].Score > dets[j].Score })
	kept := make([]Detection, 0, len(dets))
	for _, d := range dets {
		drop := false
		for _, k := range kept {
			if k.Class == d.Class && IoU(k.Box, d.Box) > iouThreshold {
				drop = true
				break
			}
		}
		if !drop {
			kept = append(kept, d)
		}
	}
	return kept
}

// IoU returns the intersection over union of two normalized boxes.
func IoU(a, b Box) float64 {
	ax1, ay1 := a.X, a.Y
	ax2, ay2 := a.X+a.W, a.Y+a.H
	bx1, by1 := b.X, b.Y
	bx2, by2 := b.X+b.W, b.Y+b.H
	ix1, iy1 := maxF(ax1, bx1), maxF(ay1, by1)
	ix2, iy2 := minF(ax2, bx2), minF(ay2, by2)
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

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func maxF(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func minF(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}
