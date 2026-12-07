package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"kanjia/internal/ai"
	"kanjia/internal/decode"
	"kanjia/internal/face"
	"kanjia/internal/motion"
	"kanjia/internal/rules"
	"kanjia/internal/store"
	"kanjia/internal/track"
)

// aiInputSize is the detector's fixed input edge. The decoder can hand us larger
// frames (960 when face recognition is on), so every frame is trimmed and
// rescaled into this square before inference.
const aiInputSize = 640

// aiTransform records how a frame was fitted into the model square, so boxes
// can be mapped back afterwards.
type aiTransform struct {
	x0, y0 int     // content origin in the frame
	scale  float64 // content → model scale
	padX   int     // left padding inside the model square
	padY   int
}

// aiSquare trims the letterbox bars off a decoded frame and fits the content
// into a 640×640 grey square.
func aiSquare(rgb []byte, w, h int) ([]byte, aiTransform, error) {
	if w <= 0 || h <= 0 || len(rgb) < w*h*3 {
		return nil, aiTransform{}, errors.New("ai: bad frame")
	}
	x0, y0, cw, ch := contentRect(rgb, w, h)
	content, ccw, cch := face.CropRGB(rgb, w, h, face.Box{
		X: float64(x0), Y: float64(y0), W: float64(cw), H: float64(ch),
	})
	if len(content) == 0 || ccw < 1 || cch < 1 {
		return nil, aiTransform{}, errors.New("ai: empty content")
	}

	scale := math.Min(float64(aiInputSize)/float64(ccw), float64(aiInputSize)/float64(cch))
	dw := int(math.Round(float64(ccw) * scale))
	dh := int(math.Round(float64(cch) * scale))
	if dw < 1 || dh < 1 {
		return nil, aiTransform{}, errors.New("ai: degenerate content")
	}
	scaled := face.ResizeRGB(content, ccw, cch, dw, dh)
	if len(scaled) < dw*dh*3 {
		return nil, aiTransform{}, errors.New("ai: resize failed")
	}

	square := make([]byte, aiInputSize*aiInputSize*3)
	for i := range square {
		square[i] = 114 // grey, same as the 640 letterbox the decoder used to emit
	}
	tf := aiTransform{x0: x0, y0: y0, scale: scale, padX: (aiInputSize - dw) / 2, padY: (aiInputSize - dh) / 2}
	for y := 0; y < dh; y++ {
		src := scaled[y*dw*3 : (y+1)*dw*3]
		off := ((y+tf.padY)*aiInputSize + tf.padX) * 3
		copy(square[off:off+dw*3], src)
	}
	return square, tf, nil
}

// mapBox converts a model-space box back into frame-normalized coordinates.
func (tf aiTransform) mapBox(b ai.Box, w, h int) ai.Box {
	fx := (b.X*float64(aiInputSize) - float64(tf.padX)) / tf.scale
	fy := (b.Y*float64(aiInputSize) - float64(tf.padY)) / tf.scale
	fw := b.W * float64(aiInputSize) / tf.scale
	fh := b.H * float64(aiInputSize) / tf.scale
	return ai.Box{
		X: clamp01f((fx + float64(tf.x0)) / float64(w)),
		Y: clamp01f((fy + float64(tf.y0)) / float64(h)),
		W: clamp01f(fw / float64(w)),
		H: clamp01f(fh / float64(h)),
	}
}

// detectFrame runs the detector on one decoded frame of any square size.
//
// The detector reads exactly 640×640×3 bytes out of the buffer it is given, so
// handing it a 960×960 frame used to feed it only the top-left corner — with
// letterbox bars at the top that meant mostly black pixels, and object detection
// quietly stopped finding people. Here the letterbox bars are trimmed, the
// content is scaled to fit 640×640 and centred on grey (what YOLO's own
// letterbox does at training time), and the boxes are mapped back into frame
// coordinates so every caller keeps working in 0..1 of the full frame.
func detectFrame(det *ai.Detector, rgb []byte, w, h int) ([]ai.Detection, error) {
	if det == nil {
		return nil, errors.New("ai: no detector")
	}
	square, tf, err := aiSquare(rgb, w, h)
	if err != nil {
		return nil, err
	}
	dets, err := det.Detect(square)
	if err != nil {
		return nil, err
	}
	for i := range dets {
		dets[i].Box = tf.mapBox(dets[i].Box, w, h)
	}
	return dets, nil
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

// lensAI runs the object detector on the newest decoded frame of one lens. The
// detector itself is shared across lenses and serialised by its own mutex, so
// this type only owns the sampling loop and the open event row.
type lensAI struct {
	lens string
	det  *ai.Detector
	r    *Runtime

	// static drops detections that keep reappearing in the same place.
	static *staticFilter

	// tracker gives each object an identity across frames. Two hits are required
	// before a detection may become an event, which is what removes the
	// single-frame false positives the score threshold cannot catch.
	tracker *track.Tracker

	// rules holds the region rules of this lens (interest area, line crossing,
	// dwell). It is replaced wholesale when the settings change.
	ruleMu sync.RWMutex
	eng    *rules.Engine
	// droppedOutside counts detections rejected by the interest area, so an
	// area drawn too small is visible instead of silently silencing the lens.
	droppedOutside atomic.Int64

	// maskFn returns the lens exclusion mask, so a detection sitting in an
	// excluded zone can be dropped even when the edge of its box moved.
	maskFn func() uint64

	latest    atomic.Pointer[aiFrame]
	frames    atomic.Int64
	events    atomic.Int64
	lastScore atomic.Uint64
	lastMS    atomic.Int64
	latMS     atomic.Int64
	eventID   atomic.Int64
	lastFire  atomic.Int64
	// eventStart and eventKind describe the open row, so a burst is only merged
	// into an event of the same kind and never for longer than aiEventMaxSpan.
	eventStart atomic.Int64
	eventKind  atomic.Value
	// lastFaceMS throttles the extra recognition pass on a merged event: a person
	// standing in frame keeps extending the row, and without it the name would
	// only ever come from the first frame - if that frame happened to catch him
	// turning away, the event stays nameless for the whole visit.
	lastFaceMS atomic.Int64
	closed     atomic.Bool
	// dropped counts frames whose detections were swallowed by the two gates, so
	// "no events" can be told apart from "no detection".
	droppedStatic atomic.Int64
	droppedStill  atomic.Int64
	skippedStill  atomic.Int64
	// droppedTransient counts detections that only ever appeared in one frame:
	// a real object is still there half a second later, a glitch is not.
	droppedTransient atomic.Int64
	wake             chan struct{}
}

// aiEventMaxSpan caps how long one row may be extended. Continuous presence is
// real, but it should read as "someone was here 20:31–20:33", not as a single
// event covering the whole evening.
const aiEventMaxSpan = 120 * time.Second

// shouldMergeAI decides whether the current burst extends the open event.
// Merging needs all three: the previous detection was recent, it was the same
// kind of object, and the open row has not been stretched past aiEventMaxSpan.
// faceExtendEveryMS is how often a merged event gets another recognition pass.
// Recognition costs 40-80 ms; ten seconds is well under one pass per person
// entering frame, and it is short enough that a lingering visitor is named
// while the event is still open.
const faceExtendEveryMS = 10_000

func shouldMergeAI(now, lastFire, eventStart int64, openKind, kind string, gap int64) bool {
	if openKind == "" || openKind != kind {
		return false
	}
	if now-lastFire >= gap {
		return false
	}
	return now-eventStart < aiEventMaxSpan.Milliseconds()
}

// aiFrame is the newest frame plus the motion cells that moved with it, so the
// detector can insist that a detection sits on something that actually changed.
type aiFrame struct {
	f     decode.Frame
	moved motion.Bits
	// gated is true when the motion detector is running for this lens. Without
	// it, an empty moved set means "motion is off", not "nothing moved", and
	// inference must still run.
	gated bool
}

// skipInference reports whether this frame can bypass the detector. A still
// frame under a running motion detector cannot contain a new object: anything
// standing there was already reported when it arrived, and the static filter
// would drop it anyway. Skipping the forward pass is what keeps an idle lens
// (an empty room at night) from burning a core.
func skipInference(f *aiFrame) bool {
	return f != nil && f.gated && !f.moved.Any()
}

// gateMoved drops detections that have no business being reported.
//
// Two rules, in order:
//  1. A box that sits mostly inside an exclusion zone is scenery the operator
//     told us to ignore — a car parked on the masked road — even when the edge
//     of the box spills into a cell that did move.
//  2. Otherwise the box must cover at least one cell that actually changed.
//     A lantern or a parked car produces a detection every frame but no change.
//
// moved being empty is only meaningful while the motion detector is running
// (gated): then it means "every changed cell was inside an exclusion zone", and
// nothing can be reported. Without the gate it means "motion is off", so the
// filter is skipped entirely.
func gateMoved(dets []ai.Detection, moved motion.Bits, mask uint64, gated bool) []ai.Detection {
	if len(dets) == 0 || !gated {
		return dets
	}
	if !moved.Any() {
		return nil
	}
	kept := dets[:0:0]
	for _, d := range dets {
		x0 := clampIdx(int(d.Box.X * motion.GridN))
		x1 := clampIdx(int((d.Box.X + d.Box.W) * motion.GridN))
		y0 := clampIdx(int(d.Box.Y * motion.GridN))
		y1 := clampIdx(int((d.Box.Y + d.Box.H) * motion.GridN))
		cells, masked := 0, 0
		hit := false
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				i := y*motion.GridN + x
				cells++
				if motion.Masked(mask, i) {
					masked++
				}
				if moved.Test(i) {
					hit = true
				}
			}
		}
		if cells > 0 && masked*2 >= cells {
			continue
		}
		if !hit {
			continue
		}
		kept = append(kept, d)
	}
	return kept
}

func clampIdx(v int) int {
	if v < 0 {
		return 0
	}
	if v > motion.GridN-1 {
		return motion.GridN - 1
	}
	return v
}

// AIStat is a snapshot of one lens detector.
type AIStat struct {
	Lens      string  `json:"lens"`
	Frames    int64   `json:"frames"`
	Events    int64   `json:"events"`
	LastScore float64 `json:"last_score"`
	LastMS    int64   `json:"last_ms"`
	LatencyMS int64   `json:"latency_ms"`
	// DroppedStill counts detections with no motion under them (a parked car, or
	// anything inside an excluded zone); DroppedStatic counts detections that
	// keep reappearing in the same place (a lantern, a lamp).
	DroppedStill  int64 `json:"dropped_still"`
	DroppedStatic int64 `json:"dropped_static"`
	// SkippedStill counts frames that never reached the detector because the
	// motion grid saw no change. It is the cheapest kind of saving: the frame is
	// dropped before the forward pass, not after.
	SkippedStill int64 `json:"skipped_still"`
	// DroppedTransient counts detections that only lasted one frame. A real
	// object is still there 500 ms later; a shadow or a compression artefact is
	// not, and no score threshold can tell the difference.
	DroppedTransient int64 `json:"dropped_transient"`
	// DroppedOutside counts detections whose centre fell outside every interest
	// area. A non-zero value with no events means the area is drawn too small.
	DroppedOutside int64 `json:"dropped_outside"`
}

// AIStatus describes the shared detector.
type AIStatus struct {
	Enabled     bool     `json:"enabled"`
	Ready       bool     `json:"ready"`
	LibReady    bool     `json:"lib_ready"`
	ModelReady  bool     `json:"model_ready"`
	Runtime     string   `json:"runtime"`
	ModelPath   string   `json:"model_path"`
	MinScore    float64  `json:"min_score"`
	FPS         float64  `json:"fps"`
	EventGapSec int      `json:"event_gap_sec"`
	Provider    string   `json:"provider"`
	Threads     int      `json:"threads"`
	Classes     []string `json:"classes"`
	Lenses      []AIStat `json:"lenses"`
	LastInferMS int64    `json:"last_infer_ms"`
	Error       string   `json:"error,omitempty"`
}

func (r *Runtime) aiConfig() ai.Options {
	classes := r.cfg.AI.Classes
	if len(classes) == 0 {
		classes = ai.DefaultClasses()
	}
	return ai.Options{
		LibPath:        r.cfg.AI.RuntimeLib,
		ModelPath:      r.cfg.AI.ModelPath,
		Size:           640,
		MinScore:       r.cfg.AI.MinScore,
		PerKind:        r.cfg.AI.ClassMinScore,
		MaxItems:       32,
		Classes:        classes,
		Logger:         r.log,
		Provider:       r.cfg.AI.Provider,
		OpenVINODevice: r.cfg.AI.OpenVINODevice,
		Threads:        r.cfg.AI.Threads,
	}
}

func (r *Runtime) startAI(lens string) *lensAI {
	if r.aiDet == nil {
		return nil
	}
	a := &lensAI{lens: lens, det: r.aiDet, r: r, static: &staticFilter{}, tracker: track.New(), wake: make(chan struct{}, 1)}
	fps := r.cfg.AI.FPS
	if fps <= 0 || fps > 10 {
		fps = 2
	}
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		r.seedStatic(lens, a.static)
		r.aiLoop(a, time.Duration(float64(time.Second)/fps))
	}()
	return a
}

// offer hands the newest frame to the sampling loop together with the cells
// that moved in it. gated reports whether the motion detector is actually
// running for this lens: when it is, a frame where nothing moved cannot hold a
// new object, so the loop can skip inference entirely.
func (a *lensAI) offer(f decode.Frame, moved motion.Bits, gated bool) {
	if a.closed.Load() {
		return
	}
	frame := &aiFrame{f: f, moved: moved, gated: gated}
	a.latest.Store(frame)
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

// zoneMask returns the exclusion bits of the lens this loop belongs to. It is
// read through a callback because the mask lives in the motion detector, which
// is created before the AI loop starts.
func (a *lensAI) zoneMask() uint64 {
	if a.maskFn == nil {
		return 0
	}
	return a.maskFn()
}

func (a *lensAI) stop() {
	if !a.closed.CompareAndSwap(false, true) {
		return
	}
	close(a.wake)
}

func (r *Runtime) aiLoop(a *lensAI, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var last *aiFrame
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-a.wake:
		case <-ticker.C:
		}
		if a.closed.Load() {
			return
		}
		cur := a.latest.Load()
		if cur == nil || cur == last {
			continue
		}
		last = cur
		f := cur.f
		// Nothing moved under a running motion detector: skip the forward pass.
		if skipInference(cur) {
			// Age the tracks anyway, so an object that left the scene does not
			// keep its identity until the next movement.
			a.tracker.Update(nil, time.Now())
			a.skippedStill.Add(1)
			a.frames.Add(1)
			continue
		}
		started := time.Now()
		dets, err := detectFrame(a.det, f.RGB, f.W, f.H)
		a.latMS.Store(time.Since(started).Milliseconds())
		if err != nil {
			r.log.Warn("ai: detect failed", "lens", a.lens, "err", err)
			continue
		}
		// Two cheap gates before anything is stored: the box has to sit on
		// something that moved, and it must not be the same scenery the lens has
		// been reporting all day.
		raw := len(dets)
		dets = gateMoved(dets, cur.moved, a.zoneMask(), cur.gated)
		if n := raw - len(dets); n > 0 {
			a.droppedStill.Add(int64(n))
		}
		before := len(dets)
		dets = a.static.observe(dets, time.Now().UnixMilli())
		if n := before - len(dets); n > 0 {
			a.droppedStatic.Add(int64(n))
		}
		a.frames.Add(1)
		// Give every surviving box an identity, and let only tracks that have
		// been seen in at least two frames through. A single-frame hit is a
		// glitch far more often than it is an object: the detector fires on a
		// shadow, the next frame has nothing there.
		now := time.Now()
		dets = a.attachTracks(dets, now)
		// An interest area narrows the lens to what matters; without one every
		// box the gates let through stays.
		dets = a.applyInclude(dets)
		if len(dets) == 0 {
			continue
		}
		// Dwell and line rules run on the surviving tracks. They are separate
		// events: an object can trigger a line crossing while the ordinary
		// detection event is still being merged.
		if trig := a.evalRules(dets, now); len(trig) > 0 {
			r.recordRuleEvents(a, f, dets, trig)
		}
		best := dets[0].Score
		for _, d := range dets[1:] {
			if d.Score > best {
				best = d.Score
			}
		}
		a.lastScore.Store(math.Float64bits(best))
		a.lastMS.Store(time.Now().UnixMilli())
		a.events.Add(1)
		r.recordAIEvent(a, f, dets)
	}
}

// SetRules replaces the region rules of one lens. A blob that does not parse
// keeps the previous rules: silently dropping them would turn a typo into
// "everything passes", which is the opposite of what the user asked for.
func (a *lensAI) SetRules(settings string) {
	rs, err := rules.Parse(settings)
	if err != nil {
		if a.r != nil {
			a.r.log.Warn("ai: lens rules ignored", "lens", a.lens, "err", err)
		}
		return
	}
	a.ruleMu.Lock()
	a.eng = rules.New(rs)
	a.ruleMu.Unlock()
}

func (a *lensAI) engine() *rules.Engine {
	a.ruleMu.RLock()
	defer a.ruleMu.RUnlock()
	return a.eng
}

// applyInclude drops detections whose centre falls outside every interest area.
func (a *lensAI) applyInclude(dets []ai.Detection) []ai.Detection {
	eng := a.engine()
	if eng == nil || !eng.Include() {
		return dets
	}
	kept := dets[:0]
	for _, d := range dets {
		if eng.Allows(ai.Kind(d.Class), d.Box.X+d.Box.W/2, d.Box.Y+d.Box.H/2) {
			kept = append(kept, d)
			continue
		}
		a.droppedOutside.Add(1)
	}
	return kept
}

// evalRules feeds the confirmed tracks to the rule engine.
func (a *lensAI) evalRules(dets []ai.Detection, now time.Time) []rules.Trigger {
	eng := a.engine()
	if eng == nil || eng.Len() == 0 {
		return nil
	}
	views := make([]rules.Track, len(dets))
	for i, d := range dets {
		views[i] = rules.Track{
			ID:    d.TrackID,
			Class: ai.Kind(d.Class),
			Cx:    d.Box.X + d.Box.W/2,
			Cy:    d.Box.Y + d.Box.H/2,
		}
	}
	return eng.Eval(views, now)
}

// aiTrackConfirmHits is how many frames an object has to appear in before it may
// become an event. At 2 fps this delays an event by half a second, which is
// invisible to a human and fatal to single-frame noise.
const aiTrackConfirmHits = 2

// attachTracks gives every detection an identity and drops the ones the tracker
// has only seen once. The returned slice keeps the order of the input.
func (a *lensAI) attachTracks(dets []ai.Detection, now time.Time) []ai.Detection {
	if len(dets) == 0 {
		a.tracker.Update(nil, now)
		return nil
	}
	ins := make([]track.Det, len(dets))
	for i, d := range dets {
		ins[i] = track.Det{
			Class: d.Class,
			Score: d.Score,
			Box:   track.Box{X: d.Box.X, Y: d.Box.Y, W: d.Box.W, H: d.Box.H},
		}
	}
	tracks := a.tracker.Update(ins, now)
	kept := dets[:0]
	for i, d := range dets {
		t := tracks[i]
		if t == nil || !t.Confirmed(aiTrackConfirmHits) {
			a.droppedTransient.Add(1)
			continue
		}
		d.TrackID = t.ID
		kept = append(kept, d)
	}
	return kept
}

func (r *Runtime) recordAIEvent(a *lensAI, f decode.Frame, dets []ai.Detection) {
	now := time.Now().UnixMilli()
	// A detection is also a reason to keep recording in motion mode: a car can
	// sit still enough that the grid never fires.
	r.NoteMotion(a.lens, f.At)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	kind := "object"
	hasPerson := false
	for _, d := range dets {
		if ai.Kind(d.Class) == "person" {
			hasPerson = true
			kind = "person"
			break
		}
	}
	if kind == "object" {
		kind = ai.Kind(dets[0].Class)
	}
	score := 0.0
	for _, d := range dets {
		if d.Score > score {
			score = d.Score
		}
	}
	payload, _ := json.Marshal(dets)

	// Merge a burst into the open row: one event per sighting, not per frame.
	// Two rules keep the list readable and honest:
	//   - a different kind starts its own event, so a cat crossing the room is
	//     not swallowed by the person event that happens to be open;
	//   - a presence that never stops is cut every two minutes, otherwise an
	//     afternoon of people in the living room collapses into one giant row.
	gap := int64(r.cfg.AI.EventGapSec) * 1000
	if gap <= 0 {
		gap = 20_000
	}
	openKind, _ := a.eventKind.Load().(string)
	if openID := a.eventID.Load(); openID != 0 && shouldMergeAI(now, a.lastFire.Load(), a.eventStart.Load(), openKind, kind, gap) {
		a.lastFire.Store(now)
		if err := r.st.ExtendEvent(ctx, openID, now+8000); err != nil {
			r.log.Warn("ai: event extend failed", "lens", a.lens, "err", err)
		}
		if r.cfg.Face.Enabled && hasPerson && now-a.lastFaceMS.Load() >= faceExtendEveryMS {
			a.lastFaceMS.Store(now)
			fr := decode.Frame{RGB: append([]byte(nil), f.RGB...), W: f.W, H: f.H, At: f.At}
			go r.recognizeEvent(openID, a.lens, fr, dets)
		}
		return
	}

	thumb := r.writeThumb(a.lens, f, dets)
	ev := store.Event{
		LensID:     a.lens,
		Type:       kind,
		Level:      1,
		StartMS:    now - 1500,
		EndMS:      now + 8000,
		Score:      score,
		HasPerson:  hasPerson,
		Detections: string(payload),
		ThumbPath:  thumb,
	}
	id, err := r.st.InsertEvent(ctx, ev)
	if err != nil {
		r.log.Warn("ai: event insert failed", "lens", a.lens, "err", err)
		return
	}
	ev.ID = id
	a.eventID.Store(id)
	a.lastFire.Store(now)
	a.eventStart.Store(now)
	a.eventKind.Store(kind)
	r.log.Info("ai event", "lens", a.lens, "id", id, "kind", kind, "objects", len(dets), "score", score)
	r.publishEvent(ev)
	r.notifyEvent(ev)
	go r.cutClip(id, a.lens, now-1500, now+8000)
	if r.cfg.Face.Enabled && hasPerson {
		// The decoder reuses its frame buffer, so copy before leaving the loop.
		fr := decode.Frame{RGB: append([]byte(nil), f.RGB...), W: f.W, H: f.H, At: f.At}
		go r.recognizeEvent(id, a.lens, fr, dets)
	}
}

// recordRuleEvents stores one event per rule trigger. A dwell fires once per
// stay and a crossing once per crossing, so there is no burst to merge — unlike
// the per-frame detections, which share one open row.
func (r *Runtime) recordRuleEvents(a *lensAI, f decode.Frame, dets []ai.Detection, trig []rules.Trigger) {
	now := time.Now().UnixMilli()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, t := range trig {
		hit := make([]ai.Detection, 0, len(dets))
		for _, d := range dets {
			if d.TrackID == t.TrackID {
				hit = append(hit, d)
			}
		}
		if len(hit) == 0 {
			hit = dets
		}
		score := 0.0
		hasPerson := false
		for _, d := range hit {
			if d.Score > score {
				score = d.Score
			}
			if ai.Kind(d.Class) == "person" {
				hasPerson = true
			}
		}
		payload, _ := json.Marshal(hit)
		ruleJSON, _ := json.Marshal(map[string]any{
			"rule":     t.Rule,
			"track_id": t.TrackID,
			"detail":   t.Detail,
		})
		ev := store.Event{
			LensID:     a.lens,
			Type:       t.Rule.Kind,
			Level:      1,
			StartMS:    now - 1000,
			EndMS:      now + 6000,
			Score:      score,
			HasPerson:  hasPerson,
			Zones:      string(ruleJSON),
			Detections: string(payload),
			ThumbPath:  r.writeThumb(a.lens, f, hit),
		}
		id, err := r.st.InsertEvent(ctx, ev)
		if err != nil {
			r.log.Warn("rules: event insert failed", "lens", a.lens, "rule", t.Rule.ID, "err", err)
			continue
		}
		ev.ID = id
		r.log.Info("rule event", "lens", a.lens, "id", id, "rule", t.Rule.ID,
			"kind", t.Rule.Kind, "track", t.TrackID, "detail", t.Detail)
		r.publishEvent(ev)
		r.notifyEvent(ev)
		go r.cutClip(id, a.lens, now-1000, now+6000)
	}
}

// AIStatus reports detector configuration and per-lens progress.
func (r *Runtime) AIStatus() AIStatus {
	libReady := fileExists(r.cfg.AI.RuntimeLib)
	modelReady := fileExists(r.cfg.AI.ModelPath)
	st := AIStatus{
		Enabled:     r.cfg.AI.Enabled,
		Ready:       r.cfg.AI.Enabled && r.aiDet != nil,
		LibReady:    libReady,
		ModelReady:  modelReady,
		Runtime:     ai.Version(),
		ModelPath:   r.cfg.AI.ModelPath,
		MinScore:    r.cfg.AI.MinScore,
		FPS:         r.cfg.AI.FPS,
		EventGapSec: r.cfg.AI.EventGapSec,
		Provider:    ai.NormalizeProvider(r.cfg.AI.Provider),
		Threads:     r.cfg.AI.Threads,
	}
	if r.aiDet != nil {
		// Report where inference really runs, not what the config asked for:
		// an unavailable OpenVINO provider silently lands on CPU.
		st.Provider = r.aiDet.Provider()
		st.Threads = r.aiDet.Threads()
	}
	switch {
	case !r.cfg.AI.Enabled:
		st.Error = "AI 检测在设置里是关闭的"
	case !libReady:
		st.Error = "找不到 ONNX Runtime 库：" + r.cfg.AI.RuntimeLib
	case !modelReady:
		st.Error = "找不到检测模型：" + r.cfg.AI.ModelPath
	case r.aiErr != "":
		st.Error = r.aiErr
	}
	for _, c := range r.aiConfig().Classes {
		st.Classes = append(st.Classes, ai.Label(c))
	}
	r.mu.Lock()
	runs := make([]*cameraRun, 0, len(r.cams))
	for _, c := range r.cams {
		runs = append(runs, c)
	}
	r.mu.Unlock()
	for _, c := range runs {
		for _, a := range c.ais {
			st.Lenses = append(st.Lenses, AIStat{
				Lens:             a.lens,
				Frames:           a.frames.Load(),
				Events:           a.events.Load(),
				LastScore:        math.Float64frombits(a.lastScore.Load()),
				LastMS:           a.lastMS.Load(),
				LatencyMS:        a.latMS.Load(),
				DroppedStill:     a.droppedStill.Load(),
				DroppedStatic:    a.droppedStatic.Load(),
				SkippedStill:     a.skippedStill.Load(),
				DroppedTransient: a.droppedTransient.Load(),
				DroppedOutside:   a.droppedOutside.Load(),
			})
		}
	}
	for _, l := range st.Lenses {
		if l.LatencyMS > st.LastInferMS {
			st.LastInferMS = l.LatencyMS
		}
	}
	return st
}

// ErrNoFrame means the lens has no decoded frame yet, so a one-shot detection
// has nothing to look at. It is a "wait a second" condition, not a failure.
var ErrNoFrame = errors.New("该镜头还没有解码帧，稍后再试")

// ErrAIUnavailable means the detector is configured off or failed to load.
var ErrAIUnavailable = errors.New("AI 检测未启用")

// DetectOnce runs the shared detector against the newest buffered frame of one
// lens. It is what the settings page's self-test button calls: a real inference
// with the current model and thresholds, not a simulation.
func (r *Runtime) DetectOnce(ctx context.Context, lens string) ([]ai.Detection, int64, error) {
	if r.aiDet == nil {
		if r.aiErr != "" {
			return nil, 0, errors.New(r.aiErr)
		}
		return nil, 0, ErrAIUnavailable
	}
	r.mu.Lock()
	var m *lensMotion
	for _, c := range r.cams {
		if mm, ok := c.motions[lens]; ok {
			m = mm
			break
		}
	}
	r.mu.Unlock()
	if m == nil {
		return nil, 0, store.ErrNotFound
	}
	snap := m.lastFrame.Load()
	if snap == nil || len(snap.RGB) == 0 {
		return nil, 0, ErrNoFrame
	}
	started := time.Now()
	dets, err := detectFrame(r.aiDet, snap.RGB, snap.W, snap.H)
	if err != nil {
		return nil, 0, err
	}
	return dets, time.Since(started).Milliseconds(), nil
}

// DetectPreview is DetectOnce plus a JPEG with the boxes burned in, which is
// what makes the self-test result verifiable at a glance.
func (r *Runtime) DetectPreview(ctx context.Context, lens string) ([]ai.Detection, []byte, int64, error) {
	dets, ms, err := r.DetectOnce(ctx, lens)
	if err != nil {
		return nil, nil, 0, err
	}
	r.mu.Lock()
	var m *lensMotion
	for _, c := range r.cams {
		if mm, ok := c.motions[lens]; ok {
			m = mm
			break
		}
	}
	r.mu.Unlock()
	if m == nil {
		return nil, nil, 0, store.ErrNotFound
	}
	snap := m.lastFrame.Load()
	if snap == nil {
		return nil, nil, 0, ErrNoFrame
	}
	jpg, err := encodeJPEG(decode.Frame{RGB: snap.RGB, W: snap.W, H: snap.H, At: snap.At}, dets, 82)
	if err != nil {
		return dets, nil, ms, nil
	}
	return dets, jpg, ms, nil
}

func fileExists(p string) bool {
	if p == "" {
		return false
	}
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// encodeJPEG renders an RGB frame, optionally with detection boxes burned in.
func encodeJPEG(f decode.Frame, dets []ai.Detection, quality int) ([]byte, error) {
	// The decoder pads every frame to a square canvas so the motion grid and
	// the detector see a fixed size. A thumbnail must not inherit that: written
	// as-is it carries black bars, and every 16:9 card either shows the bars or
	// crops the picture. Trim back to the content box and move the boxes with
	// it.
	x0, y0, cw, ch := contentRect(f.RGB, f.W, f.H)
	if cw <= 0 || ch <= 0 {
		x0, y0, cw, ch = 0, 0, f.W, f.H
	}
	img := image.NewRGBA(image.Rect(0, 0, cw, ch))
	for y := 0; y < ch; y++ {
		row := f.RGB[(y+y0)*f.W*3+x0*3:]
		for x := 0; x < cw; x++ {
			i := y*img.Stride + x*4
			img.Pix[i] = row[x*3]
			img.Pix[i+1] = row[x*3+1]
			img.Pix[i+2] = row[x*3+2]
			img.Pix[i+3] = 255
		}
	}
	for _, d := range dets {
		drawBox(img, cropBox(d.Box, f.W, f.H, x0, y0, cw, ch), boxColor(d.Class))
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// cropBox maps a box given in whole-frame normalised coordinates into the
// cropped thumbnail, clipping anything that fell inside the padding.
func cropBox(b ai.Box, fw, fh, x0, y0, cw, ch int) ai.Box {
	if cw <= 0 || ch <= 0 || fw <= 0 || fh <= 0 {
		return b
	}
	px0 := b.X * float64(fw)
	py0 := b.Y * float64(fh)
	px1 := px0 + b.W*float64(fw)
	py1 := py0 + b.H*float64(fh)

	nx0 := (px0 - float64(x0)) / float64(cw)
	ny0 := (py0 - float64(y0)) / float64(ch)
	nx1 := (px1 - float64(x0)) / float64(cw)
	ny1 := (py1 - float64(y0)) / float64(ch)

	clamp := func(v float64) float64 {
		if v < 0 {
			return 0
		}
		if v > 1 {
			return 1
		}
		return v
	}
	nx0, ny0, nx1, ny1 = clamp(nx0), clamp(ny0), clamp(nx1), clamp(ny1)
	if nx1 <= nx0 || ny1 <= ny0 {
		return ai.Box{X: 0, Y: 0, W: 0, H: 0}
	}
	return ai.Box{X: nx0, Y: ny0, W: nx1 - nx0, H: ny1 - ny0}
}

func boxColor(class int) color.RGBA {
	switch ai.Kind(class) {
	case "person":
		return color.RGBA{R: 255, G: 64, B: 64, A: 255}
	case "vehicle":
		return color.RGBA{R: 64, G: 160, B: 255, A: 255}
	case "pet":
		return color.RGBA{R: 255, G: 200, B: 64, A: 255}
	default:
		return color.RGBA{R: 200, G: 200, B: 200, A: 255}
	}
}

func drawBox(img *image.RGBA, b ai.Box, c color.RGBA) {
	x0 := int(b.X * float64(img.Bounds().Dx()))
	y0 := int(b.Y * float64(img.Bounds().Dy()))
	x1 := x0 + int(b.W*float64(img.Bounds().Dx()))
	y1 := y0 + int(b.H*float64(img.Bounds().Dy()))
	const thickness = 3
	for t := 0; t < thickness; t++ {
		for x := x0; x <= x1; x++ {
			setPix(img, x, y0+t, c)
			setPix(img, x, y1-t, c)
		}
		for y := y0; y <= y1; y++ {
			setPix(img, x0+t, y, c)
			setPix(img, x1-t, y, c)
		}
	}
}

func setPix(img *image.RGBA, x, y int, c color.RGBA) {
	if !(image.Point{X: x, Y: y}).In(img.Bounds()) {
		return
	}
	i := y*img.Stride + x*4
	img.Pix[i] = c.R
	img.Pix[i+1] = c.G
	img.Pix[i+2] = c.B
	img.Pix[i+3] = 255
}
