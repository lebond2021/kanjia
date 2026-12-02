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

// Timescale is the media timescale used for every track (90 kHz, the RTP
// convention, so durations computed from microsecond arrival times stay exact
// enough).
const Timescale = 90000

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
}

// Options configures the manager.
type Options struct {
	Root      string        // recordings root
	Target    time.Duration // target segment length, cut at the next keyframe
	GapLimit  time.Duration // close the segment when no frame arrives for this long
	Logger    *slog.Logger
	Now       func() time.Time
	OnSegment func(SegmentInfo)
}

func (o *Options) apply() {
	if o.Target <= 0 {
		o.Target = 10 * time.Minute
	}
	if o.GapLimit <= 0 {
		o.GapLimit = 15 * time.Second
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
	closed  bool
}

// NewManager creates a manager. Recording is on for every lens unless a lens is
// explicitly disabled.
func NewManager(opt Options) *Manager {
	opt.apply()
	return &Manager{opt: opt, recs: make(map[string]*Recorder), enabled: make(map[string]bool)}
}

// SetLens enables or disables recording for a lens.
func (m *Manager) SetLens(lens string, on bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if on {
		delete(m.enabled, lens)
		return
	}
	m.enabled[lens] = true
	if r := m.recs[lens]; r != nil {
		r.Close("disabled")
		delete(m.recs, lens)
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
	Lens       string `json:"lens"`
	Path       string `json:"path,omitempty"`
	Open       bool   `json:"open"`
	StartMS    int64  `json:"start_ms"`
	Frames     int    `json:"frames"`
	Bytes      int64  `json:"bytes"`
	Segments   int64  `json:"segments"`
	Dropped    int64  `json:"dropped"`
	LastError  string `json:"last_error,omitempty"`
	WaitingKey bool   `json:"waiting_keyframe"`
}

// Recorder writes the segments of a single lens. It is not safe for concurrent
// use by multiple producers: the hub delivers frames of one lens serially.
type Recorder struct {
	opt      Options
	lens     string
	cam      string
	lensIdx  string
	seg      *segment
	segments int64
	frames   int64
	dropped  int64
	lastErr  error
	lastPTS  int64
}

// NewRecorder creates a recorder for one lens.
func NewRecorder(opt Options, lens, cam, lensIdx string) *Recorder {
	return &Recorder{opt: opt, lens: lens, cam: cam, lensIdx: lensIdx}
}

// Lens returns the lens id.
func (r *Recorder) Lens() string { return r.lens }

// Write appends a frame, opening or rotating the segment as needed.
func (r *Recorder) Write(f media.Frame) error {
	if r.seg != nil {
		if gap := f.PTS - r.lastPTS; gap > r.opt.GapLimit.Microseconds() {
			r.Close("gap")
		}
	}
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
		r.Close("rotate")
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
	return nil
}

func (r *Recorder) open(f media.Frame) error {
	params := media.ParamSets(f.Codec, f.Data)
	width, height, conf, ok := buildConfig(f.Codec, params)
	if !ok {
		return fmt.Errorf("recorder: no parameter sets in keyframe (lens %s)", r.lens)
	}

	dir := filepath.Join(r.opt.Root, r.cam, r.lensIdx, time.UnixMicro(f.PTS).Format("20060102"))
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

	init := buildInit(f.Codec, width, height, conf)
	if _, err := file.Write(init); err != nil {
		file.Close()
		os.Remove(path)
		return fmt.Errorf("recorder: write init: %w", err)
	}

	r.seg = &segment{
		file:    file,
		path:    path,
		codec:   f.Codec,
		width:   width,
		height:  height,
		startUS: f.PTS,
		startMS: f.PTS / 1000,
		lastPTS: f.PTS,
		offset:  int64(len(init)),
	}
	return nil
}

// Close finalises the open segment, if any.
func (r *Recorder) Close(reason string) {
	if r.seg == nil {
		return
	}
	seg := r.seg
	r.seg = nil
	info := seg.finish(r.lens, reason)
	r.segments++
	if r.opt.OnSegment != nil {
		r.opt.OnSegment(info)
	}
}

// Stats snapshots the recorder state.
func (r *Recorder) Stats() RecorderStats {
	st := RecorderStats{
		Lens:       r.lens,
		Segments:   r.segments,
		Dropped:    r.dropped,
		WaitingKey: r.seg == nil,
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
	dur := uint32(6000) // 1/15 s at 90 kHz, the nominal camera frame rate
	if s.lastPTS > 0 {
		delta := f.PTS - s.lastPTS
		if delta > 0 {
			d := uint32(delta * int64(Timescale) / 1_000_000)
			if d >= 900 && d <= Timescale {
				dur = d
			}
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
	end := s.lastPTS
	if end == 0 {
		end = s.startMS * 1000
	}
	info.EndMS = end / 1000

	if err := s.file.Sync(); err != nil {
		info.Reason = reason + ":sync:" + err.Error()
	}
	if err := s.file.Close(); err != nil {
		info.Reason = reason + ":close:" + err.Error()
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

func buildInit(codec media.Codec, width, height int, conf []byte) []byte {
	name := "H265"
	if codec == media.CodecH264 {
		name = "H264"
	}
	mv := iso.NewMovie(1024)
	mv.WriteFileType()
	mv.StartAtom(iso.Moov)
	mv.WriteMovieHeader()
	mv.WriteVideoTrack(1, name, Timescale, uint16(width), uint16(height), conf)
	mv.StartAtom(iso.MoovMvex)
	mv.WriteTrackExtend(1)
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
