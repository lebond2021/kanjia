// Package recorder writes fragmented MP4 segments straight from the camera
// bitstream.
//
// Nothing is re-encoded: every frame goes into the file as it arrives, and a
// segment is only cut at a keyframe, so each file starts decodable. The layout
// is fragmented MP4 (ftyp+moov, then one moof+mdat per frame), which survives a
// power cut: everything written before the crash still plays up to the last
// complete fragment.
package recorder

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/AlexxIT/go2rtc/pkg/h264"
	"github.com/AlexxIT/go2rtc/pkg/h265"
	"github.com/AlexxIT/go2rtc/pkg/iso"

	"kanjia/internal/media"
)

// Timescale is the media timescale used for the video track (90 kHz, the RTP
// clock for video, so durations computed from microsecond arrival times stay
// exact enough). Audio gets its own timescale: the sample rate.
const Timescale = 90000

// defaultAudioRate is the sample rate written into a new audio track. The
// Xiaomi cameras send Opus at 48 kHz; an RTSP camera with another rate would
// need the track opened with that rate, which is a change for when RTSP audio
// is wired up.
const defaultAudioRate = 48000

// Recording modes. Continuous writes every frame that arrives; motion keeps
// only the stretches around detected movement, taking its pre-roll from a
// buffer that never touches the disk.
const (
	ModeContinuous = "continuous"
	ModeMotion     = "motion"
)

// ValidMode reports whether mode names a known recording mode. The empty
// string is valid and means "inherit".
func ValidMode(mode string) bool {
	switch mode {
	case "", ModeContinuous, ModeMotion:
		return true
	}
	return false
}

// NormalizeMode maps anything unknown onto continuous recording.
func NormalizeMode(mode string) string {
	if mode == ModeMotion {
		return ModeMotion
	}
	return ModeContinuous
}

// SegmentInfo describes a finished segment.
type SegmentInfo struct {
	Lens      string  `json:"lens"`
	Path      string  `json:"path"`
	StartMS   int64   `json:"start_ms"`
	EndMS     int64   `json:"end_ms"`
	Frames    int     `json:"frames"`
	Bytes     int64   `json:"bytes"`      // file size on disk
	DataBytes int64   `json:"data_bytes"` // sum of sample sizes
	Codec     string  `json:"codec"`
	Width     int     `json:"width"`
	Height    int     `json:"height"`
	Keyframes []int64 `json:"keyframes"` // byte offset of every keyframe sample
	KeyTimes  []int64 `json:"key_times"` // keyframe position in ms from segment start
	Closed    bool    `json:"closed"`
	Reason    string  `json:"reason,omitempty"`

	// Error is set when the file could not be flushed or closed. The segment is
	// still reported, because the bytes that did reach the disk are playable up
	// to that point, but a caller that only looks at Reason would record a disk
	// write failure as a normal segment.
	Error string `json:"error,omitempty"`

	// Audio track, when one was written.
	AudioCodec  string `json:"audio_codec,omitempty"`
	AudioRate   int    `json:"audio_rate,omitempty"`
	AudioFrames int    `json:"audio_frames,omitempty"`
	AudioBytes  int64  `json:"audio_bytes,omitempty"`
}

// Options configures the manager.
type Options struct {
	Root      string        // recordings root
	Target    time.Duration // target segment length, cut at the next keyframe
	GapLimit  time.Duration // close the segment when no frame arrives for this long
	Logger    *slog.Logger
	Now       func() time.Time
	OnSegment func(SegmentInfo)

	// Motion mode: how long the picture must stay quiet before the segment is
	// closed, how much video is kept for pre-roll, and how many bytes that
	// pre-roll buffer may hold. The keyframe that starts the buffer is always
	// kept, so the pre-roll can be longer than Preroll.
	MotionIdle time.Duration
	Preroll    time.Duration
	PrerollMax int64

	// Audio asks for a second track in every segment. The track is written
	// even before the first audio packet arrives: an empty audio track is
	// valid, and deciding at open time keeps the header simple.
	Audio bool

	// AudioFor decides per lens whether a segment declares an audio track. It
	// exists because Audio is a global switch while the capability is per
	// camera: an RTSP camera is pulled with -an and never sends audio, so a
	// global "on" wrote an Opus track with zero packets into every one of its
	// segments (KJ-R12-003). Nil means "use Audio for every lens".
	AudioFor func(lens string) bool

	// MaxSegmentBytes is a hard ceiling on one file. Target is only checked at
	// a keyframe, so a camera that stops emitting IDRs never rotates and one
	// file grows until the disk is full; when the bytes pass this ceiling the
	// segment is closed anyway and the next keyframe starts a new one.
	MaxSegmentBytes int64

	// RootCheck runs before a new segment directory is created. The runtime
	// uses it to refuse writing when the recordings volume is no longer the
	// filesystem it was: without it, an unmounted volume turns every segment
	// into a file on the host's system disk, and the recording that was
	// supposed to be protected is what fills it.
	RootCheck func(root string) error
}

func (o *Options) apply() {
	if o.Target <= 0 {
		o.Target = 10 * time.Minute
	}
	if o.GapLimit <= 0 {
		o.GapLimit = 15 * time.Second
	}
	if o.MotionIdle <= 0 {
		o.MotionIdle = 20 * time.Second
	}
	if o.Preroll <= 0 {
		o.Preroll = 6 * time.Second
	}
	if o.PrerollMax <= 0 {
		o.PrerollMax = 16 << 20
	}
	if o.MaxSegmentBytes <= 0 {
		o.MaxSegmentBytes = 1 << 30
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
}

// Manager owns one recorder per lens and routes frames to them.
type Manager struct {
	opt Options

	mu      sync.Mutex
	recs    map[string]*Recorder
	enabled map[string]bool
	modes   map[string]string
	closed  bool
}

// NewManager creates a manager. Recording is on for every lens unless a lens is
// explicitly disabled.
func NewManager(opt Options) *Manager {
	opt.apply()
	return &Manager{
		opt:     opt,
		recs:    make(map[string]*Recorder),
		enabled: make(map[string]bool),
		modes:   make(map[string]string),
	}
}

// SetLensMode switches a lens between continuous and motion recording. The open
// segment is closed so the new mode starts on a clean boundary.
func (m *Manager) SetLensMode(lens, mode string) {
	mode = NormalizeMode(mode)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.modes[lens] == mode {
		return
	}
	m.modes[lens] = mode
	if r := m.recs[lens]; r != nil {
		r.SetMode(mode)
	}
}

// OpenSegment reports the segment a lens is writing right now. Face work uses
// it to pull a full-resolution frame out of a file the recorder is still
// appending to: the 960 px decode has already thrown away the pixels a face
// needs, while the segment keeps the stream as the camera sent it.
func (m *Manager) OpenSegment(lens string) (path string, startMS int64, ok bool) {
	m.mu.Lock()
	r := m.recs[lens]
	m.mu.Unlock()
	if r == nil {
		return "", 0, false
	}
	// The segment pointer belongs to the recorder, so read it under its own
	// lock: the pump may be rotating it right now.
	return r.Segment()
}

// Segment reports the open segment of this lens.
func (r *Recorder) Segment() (path string, startMS int64, ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.seg == nil || r.seg.path == "" {
		return "", 0, false
	}
	return r.seg.path, r.seg.startMS, true
}

// LensMode reports the configured mode of a lens.
func (m *Manager) LensMode(lens string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return NormalizeMode(m.modes[lens])
}

// NoteMotion tells the recorder of a lens that something moved. Motion mode
// uses it to decide when a segment starts and when it may be closed.
func (m *Manager) NoteMotion(lens string, at time.Time) {
	m.mu.Lock()
	r := m.recs[lens]
	if r == nil && NormalizeMode(m.modes[lens]) == ModeMotion {
		cam, idx := splitLens(lens)
		r = NewRecorder(m.opt, lens, cam, idx)
		r.mode = ModeMotion
		m.recs[lens] = r
	}
	m.mu.Unlock()
	if r != nil {
		r.NoteMotion(at)
	}
}

// SetLens enables or disables recording for a lens.
func (m *Manager) SetLens(lens string, on bool) {
	m.mu.Lock()
	if on {
		delete(m.enabled, lens)
		m.mu.Unlock()
		return
	}
	m.enabled[lens] = true
	r := m.recs[lens]
	delete(m.recs, lens)
	m.mu.Unlock()
	// Close outside the manager lock: the recorder takes its own lock and the
	// pump may be inside Write right now.
	if r != nil {
		r.Close("disabled")
	}
}

// LensEnabled reports whether a lens is recorded.
func (m *Manager) LensEnabled(lens string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.enabled[lens]
}

// Write feeds one frame. Frames of disabled lenses are dropped here.
func (m *Manager) Write(f media.Frame) {
	m.mu.Lock()
	if m.closed || m.enabled[f.Lens] {
		m.mu.Unlock()
		return
	}
	r := m.recs[f.Lens]
	if r == nil {
		cam, idx := splitLens(f.Lens)
		r = NewRecorder(m.opt, f.Lens, cam, idx)
		r.mode = NormalizeMode(m.modes[f.Lens])
		m.recs[f.Lens] = r
	}
	m.mu.Unlock()

	if err := r.Write(f); err != nil {
		m.opt.Logger.Warn("recorder write failed", "lens", f.Lens, "err", err)
	}
}

// Reset tells every recorder that its upstream reconnected: the current
// segment is closed and the next keyframe opens a new one.
func (m *Manager) Reset() {
	m.mu.Lock()
	recs := make([]*Recorder, 0, len(m.recs))
	for _, r := range m.recs {
		recs = append(recs, r)
	}
	m.mu.Unlock()
	for _, r := range recs {
		r.Close("reset")
	}
}

// ResetLens closes the open segment of one lens after its own upstream
// reconnected.
//
// Reset() closes every lens in the manager, and the camera pump used to call it
// on any camera's reconnect: one flaky camera cut the segments of every other
// camera on the box, which shows up as a gap in recordings that had nothing
// wrong with them. A reconnect is per camera, so the close has to be too.
func (m *Manager) ResetLens(lens string) {
	m.mu.Lock()
	r := m.recs[lens]
	m.mu.Unlock()
	if r != nil {
		r.Close("reset")
	}
}

// Close finalises every open segment.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	recs := make([]*Recorder, 0, len(m.recs))
	for _, r := range m.recs {
		recs = append(recs, r)
	}
	m.recs = make(map[string]*Recorder)
	m.mu.Unlock()
	for _, r := range recs {
		r.Close("shutdown")
	}
}

// Stats reports the open segment of every lens.
func (m *Manager) Stats() []RecorderStats {
	m.mu.Lock()
	recs := make([]*Recorder, 0, len(m.recs))
	for _, r := range m.recs {
		recs = append(recs, r)
	}
	m.mu.Unlock()
	out := make([]RecorderStats, 0, len(recs))
	for _, r := range recs {
		out = append(out, r.Stats())
	}
	return out
}

// RecorderStats is a snapshot of one lens recorder.
type RecorderStats struct {
	Lens      string `json:"lens"`
	Path      string `json:"path,omitempty"`
	Open      bool   `json:"open"`
	StartMS   int64  `json:"start_ms"`
	Frames    int    `json:"frames"`
	Bytes     int64  `json:"bytes"`
	Segments  int64  `json:"segments"`
	SegErrors int64  `json:"segment_errors"`
	LastEndMS int64  `json:"last_end_ms"`
	// LastWriteMS is the wall clock of the last frame that reached the open
	// segment. The index only learns about a segment when it closes, so without
	// this field a lens that is writing perfectly looks silent for the whole
	// segment length, and a lens that stopped writing looks fine until the
	// segment closes (KJ-R07-009).
	LastWriteMS int64 `json:"last_write_ms"`
	// LastVideoMS is the same stamp for video frames only: a camera that keeps
	// sending audio while its picture is gone would otherwise look healthy.
	LastVideoMS int64  `json:"last_video_ms"`
	Dropped     int64  `json:"dropped"`
	LastError   string `json:"last_error,omitempty"`
	WaitingKey  bool   `json:"waiting_keyframe"`
	Mode        string `json:"mode"`
	Idle        int64  `json:"idle_frames"`
}

// Recorder writes the segments of a single lens.
//
// Frames arrive serially from one camera pump, but Reset, SetLens and
// OpenSegment are called from HTTP handlers and from the backfill worker, so
// the segment state is guarded. Without the lock a disabled lens could have
// its file closed while a frame was being written into it, and a status
// request could read a half-updated segment header.
type Recorder struct {
	mu          sync.Mutex
	opt         Options
	lens        string
	cam         string
	lensIdx     string
	seg         *segment
	segments    int64
	segErrs     int64
	lastEndMS   int64
	lastWriteMS int64
	// lastVideoMS is the last frame that carried video. Audio keeps arriving
	// when a camera loses its picture, and a segment full of sound is a frozen
	// image with a healthy size.
	lastVideoMS int64
	frames      int64
	dropped     int64
	lastErr     error
	lastPTS     int64

	// audio packets that arrived while no segment was open, or with sound
	// switched off; reported so a silent recording is explainable
	audioDropped int64

	// motion mode state
	mode      string
	armed     bool          // motion seen, waiting for the next frame to open
	motionUS  int64         // last motion, microseconds
	hold      []media.Frame // pre-roll: frames since the last keyframe
	holdBytes int64         //
	idle      int64         // frames skipped while nothing moved
}

// NewRecorder creates a recorder for one lens.
func NewRecorder(opt Options, lens, cam, lensIdx string) *Recorder {
	return &Recorder{opt: opt, lens: lens, cam: cam, lensIdx: lensIdx}
}

// Lens returns the lens id.
func (r *Recorder) Lens() string { return r.lens }

// Write appends a frame, opening or rotating the segment as needed. In motion
// mode frames that arrive while nothing moves only feed the pre-roll buffer.
func (r *Recorder) Write(f media.Frame) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if f.Audio {
		return r.writeAudio(f)
	}
	if r.seg != nil {
		if gap := f.PTS - r.lastPTS; gap > r.opt.GapLimit.Microseconds() {
			r.closeLocked("gap")
		}
	}
	if r.seg == nil && r.mode == ModeMotion {
		if !r.armed {
			r.buffer(f)
			r.idle++
			return nil
		}
		for _, held := range r.takeHold() {
			if err := r.writeFrame(held); err != nil {
				return err
			}
		}
	}
	if err := r.writeFrame(f); err != nil {
		return err
	}
	if r.seg != nil && r.mode == ModeMotion && r.motionExpired(f.PTS) {
		r.closeLocked("idle")
	}
	return nil
}

// audioWanted reports whether the next segment should declare an audio track.
func (r *Recorder) audioWanted() bool {
	if r.opt.AudioFor != nil {
		return r.opt.AudioFor(r.lens)
	}
	return r.opt.Audio
}

// writeAudio appends one audio packet to the open segment. Audio never opens,
// rotates or closes a segment: the video track decides where a file starts and
// ends, and a packet that arrives between two segments is simply dropped.
func (r *Recorder) writeAudio(f media.Frame) error {
	if r.seg == nil || !r.seg.audioOn {
		r.audioDropped++
		return nil
	}
	if err := r.seg.addAudio(f); err != nil {
		r.lastErr = err
		return err
	}
	return nil
}

// writeFrame is the continuous path: open on a keyframe, rotate on the target.
// stallHook lets a test build stop video from reaching the file while the rest
// of the pipeline keeps running. It is nil in every release binary: the only
// assignment lives behind the teststall build tag, so a shipped daemon has no
// code path that can stop recording on command (KJ-R07-009 acceptance).
var stallHook func(lens string, audio bool) bool

func (r *Recorder) writeFrame(f media.Frame) error {
	if stallHook != nil && stallHook(r.lens, f.Audio) {
		// Deliberately not counted as dropped: a dropped frame waits for an
		// IDR, a stalled one is a failure the alert path must see as silence.
		return nil
	}
	// No gap check here: Write closes a gap before calling writeFrame, and the
	// held-frame path of motion mode only runs while no segment is open. The
	// duplicate that used to live here called the public Close, which takes
	// r.mu again, so if it ever did become reachable it would deadlock the
	// camera's whole pipeline instead of closing the file.
	if r.seg == nil {
		if !f.Keyframe {
			r.dropped++
			return nil // wait for an IDR: a segment must start decodable
		}
		if err := r.open(f); err != nil {
			r.lastErr = err
			return err
		}
	} else if f.Keyframe && r.seg.elapsed(f.PTS) >= r.opt.Target.Microseconds() {
		r.closeLocked("rotate")
		if err := r.open(f); err != nil {
			r.lastErr = err
			return err
		}
	}

	r.lastPTS = f.PTS
	r.frames++
	if err := r.seg.add(f); err != nil {
		r.lastErr = err
		return err
	}
	// Recorded after the bytes are in the file: this is the only signal that
	// distinguishes "the index has not caught up" from "nothing is being
	// written", and the alert loop reads it (KJ-R07-009).
	r.lastWriteMS = time.Now().UnixMilli()
	if !f.Audio {
		// Video separately: a segment that keeps receiving only sound is a
		// frozen picture in a file that looks healthy, and "last write" alone
		// would call that recording.
		r.lastVideoMS = r.lastWriteMS
	}
	if r.seg.offset >= r.opt.MaxSegmentBytes {
		// Target is only checked at a keyframe. A camera that stops sending
		// IDRs would otherwise keep one file open forever, so the byte ceiling
		// closes it here; the next keyframe opens the next segment.
		r.closeLocked("cap")
	}
	return nil
}

// SetMode switches the recorder between continuous and motion recording. An
// open segment is closed so the next one starts under the new rules.
func (r *Recorder) SetMode(mode string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	mode = NormalizeMode(mode)
	if r.mode == mode {
		return
	}
	r.mode = mode
	r.hold = nil
	r.holdBytes = 0
	r.armed = false
	// The idle counter describes the current mode's waiting state; carrying a
	// motion-mode count into continuous mode reads as "still buffering".
	r.idle = 0
	if r.seg != nil {
		r.closeLocked("mode")
	}
}

// NoteMotion records that something moved at the given instant.
func (r *Recorder) NoteMotion(at time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if us := at.UnixMicro(); us > r.motionUS {
		r.motionUS = us
	}
	r.armed = true
}

// motionExpired reports whether the picture has been quiet for too long.
func (r *Recorder) motionExpired(pts int64) bool {
	return pts-r.motionUS > r.opt.MotionIdle.Microseconds()
}

// buffer keeps the last frames since the most recent keyframe, so a segment
// that starts on motion still has a few seconds of lead-in. The leading
// keyframe is never dropped (a segment has to open decodable), which means the
// pre-roll can run longer than Preroll when the keyframe interval does.
func (r *Recorder) buffer(f media.Frame) {
	if f.Keyframe && f.HasParams {
		r.hold = append(r.hold[:0], f)
		r.holdBytes = int64(len(f.Data))
		return
	}
	if len(r.hold) == 0 {
		return // nothing to pre-roll with until a keyframe shows up
	}
	r.hold = append(r.hold, f)
	r.holdBytes += int64(len(f.Data))
	for len(r.hold) > 2 &&
		(f.PTS-r.hold[0].PTS > r.opt.Preroll.Microseconds() || r.holdBytes > r.opt.PrerollMax) {
		r.holdBytes -= int64(len(r.hold[1].Data))
		r.hold = append(r.hold[:1], r.hold[2:]...)
	}
}

// takeHold hands the pre-roll over to the segment and disarms the recorder.
func (r *Recorder) takeHold() []media.Frame {
	held := r.hold
	r.hold = nil
	r.holdBytes = 0
	r.armed = false
	return held
}

func (r *Recorder) open(f media.Frame) error {
	params := media.ParamSets(f.Codec, f.Data)
	width, height, conf, ok := buildConfig(f.Codec, params)
	if !ok {
		return fmt.Errorf("recorder: no parameter sets in keyframe (lens %s)", r.lens)
	}

	dir := filepath.Join(r.opt.Root, r.cam, r.lensIdx, time.UnixMicro(f.PTS).Format("20060102"))
	if r.opt.RootCheck != nil {
		if err := r.opt.RootCheck(r.opt.Root); err != nil {
			return fmt.Errorf("recorder: refusing to open a segment: %w", err)
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("recorder: create %s: %w", dir, err)
	}

	base := time.UnixMicro(f.PTS).Format("150405")
	path := filepath.Join(dir, base+".mp4")
	for i := 1; ; i++ {
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			break
		}
		path = filepath.Join(dir, fmt.Sprintf("%s-%d.mp4", base, i))
	}

	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("recorder: open %s: %w", path, err)
	}

	init := buildInit(f.Codec, width, height, conf, audioSpec{
		On:       r.audioWanted(),
		Codec:    media.AudioOpus,
		Rate:     defaultAudioRate,
		Channels: 1,
	})
	if _, err := file.Write(init); err != nil {
		file.Close()
		os.Remove(path)
		return fmt.Errorf("recorder: write init: %w", err)
	}

	r.seg = &segment{
		file:      file,
		path:      path,
		codec:     f.Codec,
		width:     width,
		height:    height,
		startUS:   f.PTS,
		startMS:   f.PTS / 1000,
		lastPTS:   f.PTS,
		offset:    int64(len(init)),
		audioOn:   r.audioWanted(),
		audioRate: defaultAudioRate,
		vStartPTS: f.PTS,
	}
	return nil
}

// clockWindowUS is how far apart the first audio and video timestamps of a
// segment may be and still count as one clock.
//
// media.Frame.PTS is arrival time on the host clock for both tracks, so a shared
// clock is the normal case and the window only has to reject a *foreign* origin
// (a source that numbers audio from zero). It used to be 5 s, which was a guess
// about pipeline delay rather than a statement about clock domains: a queue or a
// decoder that hands audio over more than 5 s late would have been misread as a
// different clock, and the whole track would silently restart at zero. The
// observed offset is now reported per segment instead of being hidden by the
// window (KJ-R16-001).
const clockWindowUS = int64(30 * time.Second / time.Microsecond)

// Close finalises the open segment, if any. Safe to call from any goroutine:
// the camera pump, a disable request and a reconnect all reach this.
func (r *Recorder) Close(reason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closeLocked(reason)
}

// closeLocked finalises the segment. The caller holds r.mu.
//
// OnSegment runs under the lock. It writes one row to SQLite, so the pump
// waits a few milliseconds while the file is being closed anyway; keeping it
// here is what makes "file closed" and "row written" the same step for every
// caller instead of only for the pump.
func (r *Recorder) closeLocked(reason string) {
	if r.seg == nil {
		return
	}
	seg := r.seg
	r.seg = nil
	info := seg.finish(r.lens, reason)
	r.segments++
	if info.EndMS > 0 {
		r.lastEndMS = info.EndMS
	}
	if info.Error != "" {
		r.segErrs++
		// A failed flush means the tail of this file is missing. Say so at the
		// moment it happens: the index row alone cannot tell anyone later.
		r.opt.Logger.Warn("recorder segment closed with an error",
			"lens", r.lens, "path", info.Path, "reason", reason, "err", info.Error)
	}
	// KJ-R16-001: the residual A/V offset is a property of the pipeline, not of
	// one bad segment. Report it per segment when it is large enough to matter,
	// so "the sound starts late" becomes a number instead of a guess. Nothing is
	// corrected here: rewriting the anchor would hide the delay.
	if seg.audioOn && seg.aFrames > 0 {
		switch {
		case !seg.aAnchorKnown:
			r.opt.Logger.Warn("recorder audio has its own clock origin, A/V offset unknown",
				"lens", r.lens, "path", info.Path, "video_pts_us", seg.vStartPTS)
		case seg.aAnchorUS > 250_000 || seg.aAnchorUS < -250_000:
			r.opt.Logger.Info("recorder audio anchored off the video origin",
				"lens", r.lens, "path", info.Path,
				"offset_ms", seg.aAnchorUS/1000, "audio_packets", seg.aFrames)
		}
	}
	if r.opt.OnSegment != nil {
		r.opt.OnSegment(info)
	}
}

// Stats snapshots the recorder state.
func (r *Recorder) Stats() RecorderStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	st := RecorderStats{
		Lens:        r.lens,
		Segments:    r.segments,
		SegErrors:   r.segErrs,
		LastEndMS:   r.lastEndMS,
		LastWriteMS: r.lastWriteMS,
		LastVideoMS: r.lastVideoMS,
		Dropped:     r.dropped,
		WaitingKey:  r.seg == nil,
		Mode:        NormalizeMode(r.mode),
		Idle:        r.idle,
	}
	if r.seg != nil {
		st.Open = true
		st.Path = r.seg.path
		st.StartMS = r.seg.startMS
		st.Frames = r.seg.frames
		st.Bytes = r.seg.offset
	}
	if r.lastErr != nil {
		st.LastError = r.lastErr.Error()
	}
	return st
}

// ---- segment ----

type segment struct {
	file    *os.File
	path    string
	codec   media.Codec
	width   int
	height  int
	startUS int64
	startMS int64
	lastPTS int64
	lastDur uint32
	seq     uint32
	dts     uint64
	offset  int64
	frames  int
	data    int64
	keys    []int64
	keyMs   []int64
	broken  error

	// audio track (track 2), written only when the manager asked for sound
	audioOn    bool
	audioRate  int
	audioCodec media.AudioCodec
	aDTS       uint64
	aLastPTS   int64
	aFrames    int
	aBytes     int64

	// vStartPTS is the source PTS of the segment's first video frame. Audio is
	// placed on the video timeline relative to it; without that, each track was
	// rebased to zero independently and whatever the audio queue held at the
	// segment boundary became a permanent offset for the whole segment
	// (measured 1.3-2.5 s, different every segment, KJ-R16-001).
	vStartPTS int64
	// aSharesClock is decided by the segment's first audio packet: true when the
	// audio timestamps live on the same clock as the video ones. aPlaced records
	// that the track's origin has been set. aAnchorUS keeps the measured offset
	// between the first audio packet and the video origin (negative: audio
	// arrived before the first video frame), and aAnchorKnown says whether the
	// two tracks were on one clock at all.
	aSharesClock bool
	aPlaced      bool
	aAnchorUS    int64
	aAnchorKnown bool

	// temporary measurement fields (KJ-R14-002); removed before release
}

func (s *segment) elapsed(nowUS int64) int64 { return nowUS - s.startUS }

func (s *segment) add(f media.Frame) error {
	if err := s.appendFrame(f); err != nil {
		s.broken = err
		return err
	}
	return nil
}

func (s *segment) appendFrame(f media.Frame) error {
	// The duration of a sample is the time between this frame and the previous
	// one, measured on the source's arrival clock. It must be used as measured:
	// an earlier version replaced every delta below 10 ms with the 66.7 ms
	// nominal frame time, which turned a burst of frames (a TCP camera hands
	// over three or four at once) into 66.7 ms each and stretched a 61 s
	// segment to 107 s while the audio track stayed 52 s (KJ-R14-002).
	dur := uint32(6000) // only for the first frame, whose delta does not exist
	if s.lastPTS > 0 {
		delta := f.PTS - s.lastPTS
		if delta > 0 {
			d := uint32(delta * int64(Timescale) / 1_000_000)
			if d < 1 {
				d = 1
			}
			if d > Timescale {
				d = Timescale
			}
			dur = d
		} else {
			// Equal or backwards: one tick keeps the timeline monotonic without
			// inventing time. Backwards means the clock moved, not that the
			// camera produced a second of video.
			dur = 1
		}
	}

	s.seq++
	flags := uint32(iso.SampleVideoNonIFrame)
	if f.Keyframe {
		flags = iso.SampleVideoIFrame
		s.keys = append(s.keys, s.offset)
		s.keyMs = append(s.keyMs, int64(s.dts)*1000/Timescale)
	}

	payload := f.Data
	if media.IsAnnexB(payload) {
		payload = media.ToAVCC(payload)
	}

	mv := iso.NewMovie(1024 + len(payload))
	mv.WriteMovieFragment(s.seq, 1, dur, uint32(len(payload)), flags, s.dts, 0)
	mv.WriteData(payload)
	buf := mv.Bytes()

	if _, err := s.file.Write(buf); err != nil {
		return err
	}
	s.offset += int64(len(buf))
	s.dts += uint64(dur)
	s.lastDur = dur
	s.lastPTS = f.PTS
	s.frames++
	s.data += int64(len(payload))
	return nil
}

// addAudio writes one audio packet as its own moof+mdat on track 2.
//
// Duration: an RTSP pull reads it from the Opus TOC (f.Samples), which is
// exact. The Xiaomi path has no such field — those packets carry neither a
// timestamp nor a sample count — so the arrival gap is used with a 20 ms
// default, clamped so one late packet cannot claim a second of sound.
func (s *segment) addAudio(f media.Frame) error {
	if !s.audioOn {
		return nil
	}
	rate := s.audioRate
	if rate <= 0 {
		rate = defaultAudioRate
	}
	dur := uint32(rate / 50) // 20 ms
	switch {
	case f.Samples > 0:
		d := uint32(f.Samples)
		if d >= uint32(rate/200) && d <= uint32(rate) {
			dur = d
		}
	case s.aLastPTS > 0:
		if delta := f.PTS - s.aLastPTS; delta > 0 {
			d := uint32(delta * int64(rate) / 1_000_000)
			if d >= uint32(rate/200) && d <= uint32(rate) {
				dur = d
			}
		}
	}
	if s.audioCodec == media.AudioUnknown {
		s.audioCodec = f.ACodec
	}

	// Place the track on the video timeline once, then advance by packet
	// duration. Using the source PTS for every packet is not possible: the RTSP
	// puller hands several packets the same timestamp (measured: 3004 packets,
	// first three all at 0.553438 s), and mapping each one independently put
	// them on top of each other, which decodes as silence.
	//
	// The first packet decides whether the two tracks share a clock. Some
	// sources give audio its own origin (PTS from zero while video carries
	// wall-clock microseconds); comparing those would drop the whole track.
	lead := int64(dur) * 1_000_000 / int64(rate)
	if !s.aPlaced {
		s.aSharesClock = s.vStartPTS > 0 && f.PTS > 0 &&
			f.PTS > s.vStartPTS-clockWindowUS && f.PTS < s.vStartPTS+clockWindowUS
		if s.aSharesClock && f.PTS+lead <= s.vStartPTS {
			// Still the previous segment's sound: the audio queue can hold
			// seconds of it at a boundary.
			return nil
		}
		s.aPlaced = true
		s.aAnchorKnown = s.aSharesClock
		if s.aSharesClock {
			s.aAnchorUS = f.PTS - s.vStartPTS
		}
		if s.aSharesClock && f.PTS > s.vStartPTS {
			s.aDTS = uint64(f.PTS-s.vStartPTS) * uint64(rate) / 1_000_000
		}
	}
	dts := s.aDTS

	s.seq++
	mv := iso.NewMovie(1024 + len(f.Data))
	mv.WriteMovieFragment(s.seq, 2, dur, uint32(len(f.Data)), iso.SampleAudio, dts, 0)
	mv.WriteData(f.Data)
	buf := mv.Bytes()

	if _, err := s.file.Write(buf); err != nil {
		return err
	}
	s.offset += int64(len(buf))
	s.aDTS = dts + uint64(dur)
	s.aLastPTS = f.PTS
	s.aFrames++
	s.aBytes += int64(len(f.Data))
	return nil
}

func (s *segment) finish(lens, reason string) SegmentInfo {
	info := SegmentInfo{
		Lens:      lens,
		Path:      s.path,
		StartMS:   s.startMS,
		Frames:    s.frames,
		Bytes:     s.offset,
		DataBytes: s.data,
		Codec:     s.codec.String(),
		Width:     s.width,
		Height:    s.height,
		Keyframes: s.keys,
		KeyTimes:  s.keyMs,
		Closed:    true,
		Reason:    reason,
	}
	if s.aFrames > 0 {
		info.AudioCodec = s.audioCodec.String()
		info.AudioRate = s.audioRate
		info.AudioFrames = s.aFrames
		info.AudioBytes = s.aBytes
	}
	end := s.lastPTS
	if end == 0 {
		end = s.startMS * 1000
	}
	info.EndMS = end / 1000

	// Sync and Close are where a full disk or a dead volume finally surfaces.
	// Reason stays the plain close reason so callers can keep matching on it;
	// the failure travels in Error, where it cannot be mistaken for "rotated".
	if err := s.file.Sync(); err != nil {
		info.Error = "sync: " + err.Error()
	}
	if err := s.file.Close(); err != nil && info.Error == "" {
		info.Error = "close: " + err.Error()
	}
	return info
}

// ---- helpers ----

func buildConfig(codec media.Codec, params [][]byte) (width, height int, conf []byte, ok bool) {
	var vps, sps, pps []byte
	for _, p := range params {
		if len(p) == 0 {
			continue
		}
		switch codec {
		case media.CodecH265:
			switch media.NALType(codec, p[0]) {
			case 32:
				vps = p
			case 33:
				sps = p
			case 34:
				pps = p
			}
		case media.CodecH264:
			switch media.NALType(codec, p[0]) {
			case 7:
				sps = p
			case 8:
				pps = p
			}
		}
	}
	if len(sps) == 0 || len(pps) == 0 {
		return 0, 0, nil, false
	}

	switch codec {
	case media.CodecH265:
		if len(vps) == 0 {
			return 0, 0, nil, false
		}
		var w, h uint16
		if s := h265.DecodeSPS(sps); s != nil {
			w, h = s.Width(), s.Height()
		}
		if w == 0 || h == 0 {
			return 0, 0, nil, false
		}
		return int(w), int(h), h265.EncodeConfig(vps, sps, pps), true
	case media.CodecH264:
		var w, h uint16
		if s := h264.DecodeSPS(sps); s != nil {
			w, h = s.Width(), s.Height()
		}
		if w == 0 || h == 0 {
			return 0, 0, nil, false
		}
		return int(w), int(h), h264.EncodeConfig(sps, pps), true
	default:
		return 0, 0, nil, false
	}
}

// audioSpec says what the second track should be. On is false when the
// recorder was not asked for sound, in which case the segment stays video-only
// and looks exactly like the files v0.26 wrote.
type audioSpec struct {
	On       bool
	Codec    media.AudioCodec
	Rate     int
	Channels int
}

// isoOpus is the four-character code go2rtc's iso package expects for an Opus
// sample entry (it is core.CodecOpus, spelled out to keep this file free of
// the RTP packages).
const isoOpus = "OPUS"

func buildInit(codec media.Codec, width, height int, conf []byte, audio audioSpec) []byte {
	name := "H265"
	if codec == media.CodecH264 {
		name = "H264"
	}
	mv := iso.NewMovie(1024)
	mv.WriteFileType()
	mv.StartAtom(iso.Moov)
	mv.WriteMovieHeader()
	mv.WriteVideoTrack(1, name, Timescale, uint16(width), uint16(height), conf)
	audioOn := audio.On && audio.Rate > 0
	if audioOn {
		mv.WriteAudioTrack(2, isoOpus, uint32(audio.Rate), uint16(audio.Channels), nil)
	}
	mv.StartAtom(iso.MoovMvex)
	mv.WriteTrackExtend(1)
	if audioOn {
		mv.WriteTrackExtend(2)
	}
	mv.EndAtom()
	mv.EndAtom()
	out := mv.Bytes()

	// go2rtc writes the HEVC sample entry as hev1; iPhone and QuickTime only
	// accept hvc1. The two boxes are identical when hvcC is present, so the
	// four-character code is the whole difference.
	if codec == media.CodecH265 {
		out = bytes.Replace(out, []byte("hev1"), []byte("hvc1"), 1)
	}
	return out
}

func splitLens(lens string) (cam, idx string) {
	if i := strings.LastIndex(lens, "#"); i >= 0 {
		return lens[:i], lens[i+1:]
	}
	return lens, "0"
}
