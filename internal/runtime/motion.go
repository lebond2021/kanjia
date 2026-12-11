package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"kanjia/internal/ai"
	"kanjia/internal/decode"
	"kanjia/internal/motion"
	"kanjia/internal/store"
)

// lensMotion couples one decoder with one detector and the event row that is
// currently open for that lens.
type lensMotion struct {
	lens string
	ext  *decode.Extractor
	det  *motion.Detector
	ai   *lensAI
	// motionOn is false when the lens (or its camera) opted out of motion
	// detection but still needs the decoder for AI sampling.
	motionOn atomic.Bool
	// aiOn mirrors withAI; planMotion/planAI carry the weekly schedule verdict
	// (-1 = no plan, 0 = outside the window, 1 = inside).
	aiOn       atomic.Bool
	planMotion atomic.Int32
	planAI     atomic.Int32

	eventID     atomic.Int64
	lastFire    atomic.Int64 // unix ms
	frames      atomic.Int64
	events      atomic.Int64
	lastScore   atomic.Uint64 // math.Float64bits
	lastChanged atomic.Int64  // popcount of the last moved mask
	lastFrame   atomic.Pointer[frameSnap]
	closed      atomic.Bool
}

// frameSnap keeps the most recent frame for previews and debugging.
type frameSnap struct {
	RGB  []byte
	W, H int
	At   time.Time
}

// MotionStat is a snapshot of one lens detector.
type MotionStat struct {
	Lens       string  `json:"lens"`
	Frames     int64   `json:"frames"`
	Events     int64   `json:"events"`
	LastScore  float64 `json:"last_score"`
	LastFireMS int64   `json:"last_fire_ms"`
	// LastChanged is how many unmasked cells moved on the last sample. A score
	// of 0 with a live frame count means "nothing is moving", not "detector is
	// dead"; the two look identical in the UI otherwise.
	LastChanged int `json:"last_changed"`
}

// motionConfig converts the user configuration into a detector config.
func (r *Runtime) motionConfig() motion.Config {
	c := motion.Default()
	c.Threshold = r.cfg.Motion.Threshold
	c.ConfirmFrames = r.cfg.Motion.ConfirmFrames
	if r.cfg.Motion.CooldownSec > 0 {
		c.Cooldown = time.Duration(r.cfg.Motion.CooldownSec) * time.Second
	}
	return c
}

// LensOverrides is the per-lens block stored in lenses.settings_json. Pointer
// fields distinguish "not set" (inherit the global value) from an explicit
// false/zero.
type LensOverrides struct {
	Exclude [][4]float64 `json:"exclude"`
	Motion  struct {
		Enabled     *bool    `json:"enabled"`
		Threshold   *float64 `json:"threshold"`
		CooldownSec *int     `json:"cooldown_sec"`
	} `json:"motion"`
	AI struct {
		Enabled *bool `json:"enabled"`
	} `json:"ai"`
}

// ParseLensOverrides decodes a lens settings blob, tolerating empty/garbage.
func ParseLensOverrides(settings string) LensOverrides {
	var ov LensOverrides
	if strings.TrimSpace(settings) == "" {
		return ov
	}
	_ = json.Unmarshal([]byte(settings), &ov)
	if len(ov.Exclude) > 8 {
		ov.Exclude = ov.Exclude[:8]
	}
	return ov
}

func (o LensOverrides) MotionEnabled() bool {
	return o.Motion.Enabled == nil || *o.Motion.Enabled
}

func (o LensOverrides) AIEnabled() bool {
	return o.AI.Enabled == nil || *o.AI.Enabled
}

// DetectionSwitch is a tri-state override: nil means "inherit".
type DetectionSwitch struct {
	Motion *bool `json:"motion"`
	AI     *bool `json:"ai"`
}

// CameraDetection is the camera-level block stored in cameras.settings_json.
type CameraDetection struct {
	Detect DetectionSwitch `json:"detect"`
}

// ParseCameraDetection decodes a camera settings blob, tolerating empty input.
func ParseCameraDetection(settings string) CameraDetection {
	var cd CameraDetection
	if strings.TrimSpace(settings) == "" {
		return cd
	}
	_ = json.Unmarshal([]byte(settings), &cd)
	return cd
}

// DetectionState is the resolved answer for one lens after walking the
// lens -> camera -> global chain. Sources are "lens", "camera" or "global".
type DetectionState struct {
	Motion       bool   `json:"motion"`
	AI           bool   `json:"ai"`
	MotionSource string `json:"motion_source"`
	AISource     string `json:"ai_source"`
}

// ResolveDetection walks the override chain. The nearest explicit value wins;
// absent values fall through to the camera, then to the global config.
func ResolveDetection(globalMotion, globalAI bool, cam CameraDetection, lens LensOverrides) DetectionState {
	st := DetectionState{Motion: globalMotion, AI: globalAI, MotionSource: "global", AISource: "global"}
	if cam.Detect.Motion != nil {
		st.Motion, st.MotionSource = *cam.Detect.Motion, "camera"
	}
	if cam.Detect.AI != nil {
		st.AI, st.AISource = *cam.Detect.AI, "camera"
	}
	if lens.Motion.Enabled != nil {
		st.Motion, st.MotionSource = *lens.Motion.Enabled, "lens"
	}
	if lens.AI.Enabled != nil {
		st.AI, st.AISource = *lens.AI.Enabled, "lens"
	}
	return st
}

// motionConfigFor applies the per-lens overrides on top of the global values.
func (r *Runtime) motionConfigFor(ov LensOverrides) motion.Config {
	c := r.motionConfig()
	if ov.Motion.Threshold != nil {
		v := *ov.Motion.Threshold
		if v < 0.002 {
			v = 0.002
		}
		if v > 0.5 {
			v = 0.5
		}
		c.Threshold = v
	}
	if ov.Motion.CooldownSec != nil {
		c.Cooldown = time.Duration(*ov.Motion.CooldownSec) * time.Second
	}
	return c
}

func (r *Runtime) decodeOptions() decode.Options {
	fps := 2
	if r.cfg.Motion.IntervalMs > 0 {
		if v := 1000 / r.cfg.Motion.IntervalMs; v > 0 {
			fps = v
		}
	}
	if r.cfg.AI.Enabled && r.aiDet != nil {
		if v := int(r.cfg.AI.FPS + 0.5); v > fps {
			fps = v
		}
	}
	if fps > 10 {
		fps = 10
	}
	// 640 is plenty for motion and YOLO, but a face in a wide shot is only a
	// dozen pixels there. Face mode decodes at 960 so a person at the gate
	// still leaves ~25 px on the face after cropping.
	size := 640
	if r.cfg.Face.Enabled {
		size = 960
	}
	return decode.Options{Width: size, Height: size, FPS: fps, Logger: r.log}
}

// startMotion builds a decoder + detector for one lens. The caller owns the
// returned value and must stop it through stopMotion.
func (r *Runtime) startMotion(lens string, withAI, enableMotion bool, mask uint64, ov LensOverrides, settings string) *lensMotion {
	m := &lensMotion{
		lens: lens,
		ext:  decode.New(r.decodeOptions()),
		det:  motion.New(r.motionConfigFor(ov)),
	}
	m.motionOn.Store(enableMotion)
	m.aiOn.Store(withAI)
	m.planMotion.Store(-1)
	m.planAI.Store(-1)
	if mask != 0 {
		m.det.SetMask(mask)
	}
	if withAI {
		m.ai = r.startAI(lens)
		// The AI gate needs the live exclusion mask, including zones saved
		// after this pipeline started.
		m.ai.maskFn = m.det.Mask
		// Region rules live in the same settings blob as the exclusion zones.
		m.ai.SetRules(settings)
	}
	m.ext.Start(r.ctx)
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		r.motionLoop(m)
	}()
	return m
}

// SetLensDetection starts, stops or rebuilds the decode pipeline of one lens so
// a detect toggle takes effect without touching the camera session.
//
// It must not close the camera: tearing a MIoT session down and reopening it in
// the same process has crashed the library with SIGSEGV inside kj_call_start
// (see ApplyConfig). Everything here only subscribes or unsubscribes the lens
// extractor on the already running hub.
func (r *Runtime) SetLensDetection(ctx context.Context, lensID string, motion, ai bool, settings string) {
	_ = ctx
	ov := ParseLensOverrides(settings)
	withAI := ai && r.aiDet != nil

	r.mu.Lock()
	var run *cameraRun
	for _, c := range r.cams {
		for _, id := range c.lenses {
			if id == lensID {
				run = c
				break
			}
		}
		if run != nil {
			break
		}
	}
	if run == nil {
		r.mu.Unlock()
		return
	}
	old := run.motions[lensID]
	if old != nil && old.motionOn.Load() == motion && old.aiOn.Load() == withAI {
		r.mu.Unlock()
		return
	}
	if old != nil {
		delete(run.motions, lensID)
	}
	r.mu.Unlock()

	// Stop outside the lock: the extractor's goroutine may be inside a store
	// call and the close waits for it to drain.
	if old != nil {
		r.stopMotion(old)
	}
	if !motion && !withAI {
		r.log.Info("detection pipeline stopped", "lens", lensID)
		return
	}
	m := r.startMotion(lensID, withAI, motion, maskOf(ov.Exclude), ov, settings)

	r.mu.Lock()
	if run.motions == nil {
		run.motions = make(map[string]*lensMotion, 1)
	}
	if prev := run.motions[lensID]; prev != nil {
		// A concurrent toggle won the race; keep exactly one pipeline.
		r.mu.Unlock()
		r.stopMotion(m)
		return
	}
	run.motions[lensID] = m
	r.mu.Unlock()
	r.log.Info("detection pipeline rebuilt", "lens", lensID, "motion", motion, "ai", withAI)
}

func (r *Runtime) stopMotion(m *lensMotion) {
	if m == nil || m.ext == nil || !m.closed.CompareAndSwap(false, true) {
		return
	}
	if m.ai != nil {
		m.ai.stop()
	}
	m.ext.Close()
}

// zoneMaskOf turns the exclusion rectangles stored in a lens settings blob into
// the detector's 64-bit mask. Rectangles are [x, y, w, h] in 0..1 fractions.
func zoneMaskOf(settings string) uint64 {
	return maskOf(ParseLensOverrides(settings).Exclude)
}

// maskOf converts rectangles into the detector mask.
func maskOf(rects [][4]float64) uint64 {
	if len(rects) == 0 {
		return 0
	}
	bounds := make([][4]float64, 0, len(rects))
	for _, r := range rects {
		x0, y0 := clampF(r[0]), clampF(r[1])
		bounds = append(bounds, [4]float64{x0, y0, clampF(x0 + r[2]), clampF(y0 + r[3])})
	}
	return motion.ZoneMask(bounds)
}

// lensZones decodes the "exclude" array of a lens settings blob.
func lensZones(settings string) [][4]float64 {
	if strings.TrimSpace(settings) == "" {
		return nil
	}
	var v struct {
		Exclude [][4]float64 `json:"exclude"`
	}
	if err := json.Unmarshal([]byte(settings), &v); err != nil {
		return nil
	}
	if len(v.Exclude) > 8 {
		v.Exclude = v.Exclude[:8]
	}
	return v.Exclude
}

func clampF(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// SetLensZones applies a new exclusion mask to a running detector. The caller
// persists the rectangles; this only makes them take effect immediately.
func (r *Runtime) SetLensZones(lensID string, rects [][4]float64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	mask := maskOf(rects)
	for _, c := range r.cams {
		if m, ok := c.motions[lensID]; ok {
			m.det.SetMask(mask)
			return
		}
	}
}

// LensZoneMask reports the exclusion bits currently applied to a lens
// detector. The second result is false when the lens has no running pipeline.
func (r *Runtime) LensZoneMask(lensID string) (uint64, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range r.cams {
		if m, ok := c.motions[lensID]; ok {
			return m.det.Mask(), true
		}
	}
	return 0, false
}

// SetLensOverrides applies a full per-lens settings blob (exclusion zones,
// threshold, cooldown) to the running detector without a restart.
func (r *Runtime) SetLensOverrides(lensID, settings string) {
	ov := ParseLensOverrides(settings)
	cfg := r.motionConfigFor(ov)
	mask := maskOf(ov.Exclude)
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range r.cams {
		if m, ok := c.motions[lensID]; ok {
			m.det.SetMask(mask)
			m.det.SetThreshold(cfg.Threshold)
			m.det.SetCooldown(cfg.Cooldown)
			if m.ai != nil {
				m.ai.SetRules(settings)
			}
			return
		}
	}
}

// EffectiveLens reports what a lens is actually using: the per-lens override
// where present, otherwise the global setting.
func (r *Runtime) EffectiveLens(settings string) (threshold float64, cooldownSec int, source string) {
	ov := ParseLensOverrides(settings)
	cfg := r.motionConfigFor(ov)
	threshold = cfg.Threshold
	cooldownSec = int(cfg.Cooldown / time.Second)
	source = "global"
	if ov.Motion.Threshold != nil || ov.Motion.CooldownSec != nil {
		source = "lens"
	}
	return
}

// motionLoop feeds decoded frames through the detector.
func (r *Runtime) motionLoop(m *lensMotion) {
	for f := range m.ext.Frames() {
		m.frames.Add(1)
		m.lastFrame.Store(&frameSnap{RGB: f.RGB, W: f.W, H: f.H, At: f.At})

		// Compute the motion grid first: the AI path needs the moved cells to
		// reject detections that sit on scenery, and the exclusion zones are
		// already subtracted here, so an excluded area never counts as movement
		// for either detector.
		var moved motion.Bits
		gated := m.motionOn.Load() && planAllows(m.planMotion.Load())
		if gated {
			gray := decode.Gray(f.RGB, f.W, f.H, 160, 90)
			if len(gray) > 0 {
				cells := motion.Cells(gray, 160, 90)
				luma := motion.Luma(gray)
				fired, score := m.det.Update(cells, luma, f.At)
				m.lastScore.Store(math.Float64bits(score))
				moved = m.det.Changed()
				m.lastChanged.Store(int64(moved.Count()))
				if fired {
					m.events.Add(1)
					// Motion mode records around movement, so the recorder has
					// to hear about it before the segment decision is made.
					r.NoteMotion(m.lens, f.At)
					r.recordMotionEvent(m, f, score)
				}
			} else if n := m.frames.Load(); n%120 == 0 {
				r.log.Warn("motion: gray is empty", "lens", m.lens, "rgb", len(f.RGB), "w", f.W, "h", f.H)
			}
		}
		if m.ai != nil && planAllows(m.planAI.Load()) {
			m.ai.offer(f, moved, gated)
		}
	}
}

func (r *Runtime) recordMotionEvent(m *lensMotion, f decode.Frame, score float64) {
	now := time.Now().UnixMilli()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// A burst of detections belongs to the same event: extend the open row
	// instead of inserting one row per frame.
	if id := m.eventID.Load(); id != 0 && now-m.lastFire.Load() < 15_000 {
		m.lastFire.Store(now)
		if err := r.st.ExtendEvent(ctx, id, now+8000); err != nil {
			r.log.Warn("event extend failed", "lens", m.lens, "err", err)
		}
		return
	}

	thumb := r.writeThumb(m.lens, f, nil)
	ev := store.Event{
		LensID:    m.lens,
		Type:      "motion",
		StartMS:   now - 2000,
		EndMS:     now + 8000,
		Score:     score,
		ThumbPath: thumb,
	}
	id, err := r.st.InsertEvent(ctx, ev)
	if err != nil {
		r.log.Warn("event insert failed", "lens", m.lens, "err", err)
		return
	}
	ev.ID = id
	m.eventID.Store(id)
	m.lastFire.Store(now)
	r.log.Info("motion event", "lens", m.lens, "id", id, "score", score)
	r.publishEvent(ev)
	r.notifyEvent(ev)
	go r.cutClip(id, m.lens, now-2000, now+8000)
}

// cutClip extracts the event window out of the recording that contains it. The
// cut is stream-copied, so it costs a disk read rather than a transcode. When
// the covering segment is still open the cut is deferred to persistSegment.
func (r *Runtime) cutClip(eventID int64, lens string, startMS, endMS int64) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	seg, err := r.st.SegmentAt(ctx, lens, startMS)
	if err != nil {
		return // will be picked up when the segment closes
	}
	r.cutFromSegment(ctx, seg, eventID, startMS, endMS)
}

// cutPending cuts every finished event of a lens that falls inside a segment
// which just closed.
func (r *Runtime) cutPending(lens string, startMS, endMS int64) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	events, err := r.st.ListEvents(ctx, store.EventFilter{LensID: lens, FromMS: startMS, ToMS: endMS, Limit: 200})
	if err != nil {
		return
	}
	for _, ev := range events {
		if ev.ClipPath != "" {
			continue
		}
		seg, err := r.st.SegmentAt(ctx, lens, ev.StartMS)
		if err != nil {
			continue
		}
		r.cutFromSegment(ctx, seg, ev.ID, ev.StartMS, ev.EndMS)
	}
}

func (r *Runtime) cutFromSegment(ctx context.Context, seg store.Segment, eventID, startMS, endMS int64) {
	_, _ = r.cutFromSegmentSize(ctx, seg, eventID, startMS, endMS)
}

// cutFromSegmentSize is cutFromSegment with the output size and error handed
// back, so the clip backfill can report what it actually produced.
func (r *Runtime) cutFromSegmentSize(ctx context.Context, seg store.Segment, eventID, startMS, endMS int64) (int64, error) {
	if seg.Path == "" {
		return 0, errors.New("segment has no file")
	}
	offset := float64(startMS-seg.StartMS) / 1000
	if offset < 0 {
		offset = 0
	}
	dur := float64(endMS-startMS) / 1000
	if dur < 4 {
		dur = 4
	}
	if dur > 60 {
		dur = 60
	}

	dir := filepath.Join(r.cfg.ClipsDir(), sanitizeLens(seg.LensID))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, err
	}
	out := filepath.Join(dir, fmt.Sprintf("%d.mp4", eventID))
	cmd := exec.CommandContext(ctx, r.cfg.FFmpegPath(),
		"-hide_banner", "-loglevel", "error", "-nostdin",
		"-ss", fmt.Sprintf("%.3f", offset), "-t", fmt.Sprintf("%.3f", dur),
		"-i", seg.Path, "-c", "copy", "-movflags", "+faststart", "-y", out)
	if b, err := cmd.CombinedOutput(); err != nil {
		return 0, fmt.Errorf("%v: %s", err, strings.TrimSpace(string(b)))
	}
	size := int64(0)
	if fi, err := os.Stat(out); err == nil {
		size = fi.Size()
	}
	if err := r.st.UpdateEventClip(ctx, eventID, out); err != nil {
		return size, err
	}
	return size, nil
}

// writeThumb stores the triggering frame as a JPEG thumbnail, with detection
// boxes burned in when the caller has them. Failures are not fatal: the event
// row is still useful without a picture.
func (r *Runtime) writeThumb(lens string, f decode.Frame, dets []ai.Detection) string {
	if len(f.RGB) == 0 || f.W <= 0 || f.H <= 0 {
		return ""
	}
	// The decoder already drops these, but a grey rectangle is worse than no
	// picture at all: refuse it here too, so the card shows "no snapshot".
	if decode.IsConcealment(f.RGB) {
		return ""
	}
	data, err := encodeJPEG(f, dets, 80)
	if err != nil {
		return ""
	}
	dir := filepath.Join(r.cfg.ThumbsDir(), sanitizeLens(lens), time.Now().Format("20060102"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ""
	}
	path := filepath.Join(dir, fmt.Sprintf("%d.jpg", time.Now().UnixMilli()))
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return ""
	}
	return path
}

func sanitizeLens(lens string) string {
	out := make([]rune, 0, len(lens))
	for _, c := range lens {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_':
			out = append(out, c)
		default:
			out = append(out, '_')
		}
	}
	return string(out)
}

// ErrPreviewNotReady means the lens exists but no frame has been decoded yet.
// It is a transient state (a few hundred milliseconds after start, or while the
// upstream is reconnecting), not a missing resource — the HTTP layer answers it
// with 425 + Retry-After instead of 404 (KJ-R13-001).
var ErrPreviewNotReady = errors.New("preview: no frame yet")

// PreviewJPEG encodes the newest grayscale frame of one lens. It is used by the
// UI while a live stream is not yet available and by the diagnostics page.
func (r *Runtime) PreviewJPEG(lens string) ([]byte, error) {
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
		// Two different situations used to collapse into 404: a lens that does
		// not exist, and a lens that exists but has no motion decoder because it
		// is not recording or detecting. Production showed the second as four
		// 404s after every restart (KJ-R16-003).
		if _, err := r.st.CameraSourceOfLens(context.Background(), lens); err == nil {
			return nil, ErrPreviewNotReady
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, store.ErrNotFound
		}
		return nil, store.ErrNotFound
	}
	snap := m.lastFrame.Load()
	if snap == nil || len(snap.RGB) == 0 {
		return nil, ErrPreviewNotReady
	}
	return encodeJPEG(decode.Frame{RGB: snap.RGB, W: snap.W, H: snap.H, At: snap.At}, nil, 75)
}

// MotionStats reports detector progress for every running lens.
func (r *Runtime) MotionStats() []MotionStat {
	r.mu.Lock()
	runs := make([]*cameraRun, 0, len(r.cams))
	for _, c := range r.cams {
		runs = append(runs, c)
	}
	r.mu.Unlock()
	var out []MotionStat
	for _, c := range runs {
		for _, m := range c.motions {
			out = append(out, MotionStat{
				Lens:        m.lens,
				Frames:      m.frames.Load(),
				Events:      m.events.Load(),
				LastScore:   math.Float64frombits(m.lastScore.Load()),
				LastChanged: int(m.lastChanged.Load()),
				LastFireMS:  m.lastFire.Load(),
			})
		}
	}
	return out
}

// RestartCamera applies changes that only take effect when the upstream session
// is rebuilt (stream tier, lens enabled flag). It never closes and reopens the
// MIoT session in-process: the library's CS2 threads outlive miot_camera_free()
// and reopening right after closing has crashed the daemon with SIGSEGV inside
// kj_call_start. A clean exit + systemd restart costs a few seconds and cannot
// corrupt session state.
func (r *Runtime) RestartCamera(ctx context.Context, cameraID string) {
	_ = ctx
	r.log.Info("camera session needs a rebuild, restarting daemon", "camera", cameraID)
	r.restartSoon("camera session rebuild: " + cameraID)
}

// sigOf is a debug fingerprint of a frame buffer: it tells duplicated frames
// apart from slow-changing ones.
func sigOf(rgb []byte) uint32 {
	var h uint32 = 2166136261
	for i := 0; i < len(rgb); i += 4096 {
		h ^= uint32(rgb[i])
		h *= 16777619
	}
	return h
}
