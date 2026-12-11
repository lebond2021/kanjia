// Package coverage answers a question the recording index alone cannot: for a
// given window, how much of the time was actually covered by video, and where
// are the holes?
//
// The index says a segment exists. It does not say the file is readable, that it
// was written on the right volume, or that the camera was delivering frames at
// the time. So the report separates indexed coverage from probed coverage and
// gives every gap a reason that the data can actually support.
package coverage

import (
	"sort"
	"time"
)

// Segment is the part of a recording index row this analysis needs.
type Segment struct {
	StartMS int64
	EndMS   int64
	Path    string
	Error   string // flush or close failure reported when the segment ended
	// Closed is false while the segment is still being written. Its EndMS is
	// then only the last flush, not the end of the footage, so the analysis
	// reports it as provisional instead of counting it as a finished range.
	Closed bool
}

// Interval is a half-open time range, used for motion events.
type Interval struct {
	StartMS int64
	EndMS   int64
}

// Gap is a stretch of the window with no indexed recording.
type Gap struct {
	StartMS int64   `json:"start_ms"`
	EndMS   int64   `json:"end_ms"`
	Seconds float64 `json:"seconds"`
	Reason  string  `json:"reason"`
}

// Reasons a gap can be attributed to, in the order they are ruled out.
const (
	// ReasonEventMissing: motion was recorded but nothing was written. This is
	// the one that matters, because the footage was supposed to exist.
	ReasonEventMissing = "event_without_recording"
	// ReasonWriteError: a neighbouring segment reported a flush failure, so the
	// gap is probably the tail that never reached the disk.
	ReasonWriteError = "write_error"
	// ReasonBeforeRetention: the gap predates the oldest segment still indexed,
	// which is what normal retention looks like from here.
	ReasonBeforeRetention = "before_retention"
	// ReasonSnapshotTail: the gap is after the moment the database was copied,
	// so nothing can be said about it. Counting it as a stop would invent an
	// incident out of a copy boundary.
	ReasonSnapshotTail = "snapshot_tail"
	// ReasonIndexLag: the gap runs to the edge of what the index can see. The
	// recorder only inserts a row when a segment is finished, so the segment
	// being written right now is invisible for up to one segment length. A hole
	// there is missing evidence, not missing footage.
	ReasonIndexLag = "index_lag"
	// ReasonDeployRestart: the hole overlaps a service restart the caller knows
	// about. Recording cannot survive the process that writes it, so blaming the
	// camera would be wrong.
	ReasonDeployRestart = "deploy_restart"
	// ReasonNoData: nothing in the database explains the gap. A camera that was
	// offline, a restart, a clock jump and a deletion all look like this.
	ReasonNoData = "unexplained"
)

// Options tunes the analysis. Zero values pick the defaults.
type Options struct {
	// MinGapMS ignores holes shorter than this. Recording switches segments at
	// keyframes, so a sub-second hole between two segments is normal.
	MinGapMS int64
	// ErrorWindowMS looks this far before a gap for a segment with an error.
	ErrorWindowMS int64
	// SnapshotMS is when the database being analysed was copied. A window that
	// runs past it would otherwise blame the copy boundary on the camera, which
	// is how a snapshot looks exactly like a stopped recording. Zero means the
	// caller believes the database is current, so the whole window is judged.
	SnapshotMS int64
	// Restarts are the moments the service was restarted (unix ms). A gap that
	// touches one is attributed to the restart: the process that writes the
	// footage was not running.
	Restarts []int64
}

// restartSlack lets a gap that starts a little before or ends a little after a
// restart still be attributed to it: the last flush before shutdown and the
// first frame after startup are not instantaneous.
const restartSlack = 90 * 1000

func (o Options) minGap() int64 {
	if o.MinGapMS <= 0 {
		return 2000
	}
	return o.MinGapMS
}

func (o Options) errWindow() int64 {
	if o.ErrorWindowMS <= 0 {
		return 5 * 60 * 1000
	}
	return o.ErrorWindowMS
}

// Report is the coverage of one lens over one window.
type Report struct {
	LensID   string  `json:"lens_id"`
	FromMS   int64   `json:"from_ms"`
	ToMS     int64   `json:"to_ms"`
	WindowS  float64 `json:"window_seconds"`
	IndexedS float64 `json:"indexed_seconds"`
	Coverage float64 `json:"indexed_ratio"`
	Gaps     []Gap   `json:"gaps"`
	GapS     float64 `json:"gap_seconds"`
	LongestS float64 `json:"longest_gap_seconds"`
	Segments int     `json:"segments"`
	// WriteErrors counts segments that ended with a flush or close failure. They
	// are still indexed, so they are not gaps, but they are missing bytes.
	WriteErrors int     `json:"write_errors"`
	ProbedS     float64 `json:"probed_seconds,omitempty"`
	Unplayable  int     `json:"unplayable_segments,omitempty"`
	// JudgedS is the part of the window the database can speak for: the window
	// clipped to the snapshot time. Coverage is a ratio of this, not of the raw
	// window, so a copy boundary cannot drag it down.
	JudgedS float64 `json:"judged_seconds"`
	// UnknownS is the part of the window after the snapshot: not covered, not
	// missing, just not observable from this copy.
	UnknownS float64 `json:"unknown_seconds"`
	// OpenSegmentMS is the start of the newest segment that was still being
	// written when the copy was taken. Zero when every segment is closed.
	OpenSegmentMS int64 `json:"open_segment_ms,omitempty"`
	// OpenS is how much of that open segment is already indexed. It is
	// provisional: the segment can still grow.
	OpenS float64 `json:"open_seconds,omitempty"`
	// LagS is the tail hole explained by the index lag: the segment being written
	// has no row yet, so the last minutes of a live system cannot be judged.
	LagS float64 `json:"index_lag_seconds,omitempty"`
}

// Merge returns the union of the covered ranges, so overlapping segments are
// counted once. Zero-length and inverted rows are dropped.
func Merge(segs []Segment) []Interval {
	out := make([]Interval, 0, len(segs))
	for _, s := range segs {
		if s.EndMS <= s.StartMS {
			continue
		}
		out = append(out, Interval{StartMS: s.StartMS, EndMS: s.EndMS})
	}
	if len(out) == 0 {
		return nil
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartMS < out[j].StartMS })
	merged := out[:1]
	for _, cur := range out[1:] {
		last := &merged[len(merged)-1]
		if cur.StartMS <= last.EndMS {
			if cur.EndMS > last.EndMS {
				last.EndMS = cur.EndMS
			}
			continue
		}
		merged = append(merged, cur)
	}
	return merged
}

// Analyze builds the report. events may be nil, in which case no gap is
// attributed to a missed motion recording.
func Analyze(lens string, fromMS, toMS int64, segs []Segment, events []Interval, opt Options) Report {
	rep := Report{LensID: lens, FromMS: fromMS, ToMS: toMS}
	if toMS <= fromMS {
		return rep
	}
	rep.WindowS = float64(toMS-fromMS) / 1000
	rep.Segments = len(segs)

	// A database copy can only describe the time before it was taken. Everything
	// after that is unknown, and calling it a gap would turn the copy boundary
	// into a fake outage.
	judgedTo := toMS
	if opt.SnapshotMS > fromMS && opt.SnapshotMS < toMS {
		judgedTo = opt.SnapshotMS
	}
	rep.JudgedS = float64(judgedTo-fromMS) / 1000
	rep.UnknownS = float64(toMS-judgedTo) / 1000

	// -1 marks "no segment yet": using 0 as the sentinel would be rewritten by the
	// next segment whenever the oldest one legitimately starts at 0.
	oldest := int64(-1)
	var maxDur int64
	for _, s := range segs {
		if s.Error != "" {
			rep.WriteErrors++
		}
		if oldest < 0 || s.StartMS < oldest {
			oldest = s.StartMS
		}
		if d := s.EndMS - s.StartMS; s.Closed && d > maxDur {
			maxDur = d
		}
	}

	// Clamp to the judged window before merging: a segment that starts before the
	// window should not make the window look shorter.
	clamped := make([]Segment, 0, len(segs))
	for _, s := range segs {
		c := s
		if c.StartMS < fromMS {
			c.StartMS = fromMS
		}
		if c.EndMS > judgedTo {
			c.EndMS = judgedTo
		}
		clamped = append(clamped, c)
	}

	var covered int64
	var cursor = fromMS
	for _, iv := range Merge(clamped) {
		if iv.EndMS <= fromMS || iv.StartMS >= judgedTo {
			continue
		}
		if iv.StartMS > cursor {
			rep.Gaps = append(rep.Gaps, classify(cursor, iv.StartMS, segs, events, oldest, opt))
		}
		covered += iv.EndMS - max64(iv.StartMS, fromMS)
		if iv.EndMS > cursor {
			cursor = iv.EndMS
		}
	}
	if cursor < judgedTo {
		rep.Gaps = append(rep.Gaps, classify(cursor, judgedTo, segs, events, oldest, opt))
	}

	// A hole that reaches the edge of the index is the segment in progress: the
	// recorder indexes a segment when it closes, so this range is unobservable
	// rather than unrecorded. Only a hole no longer than one segment can be that
	// lag; a longer one is a real stop and keeps its own reason.
	if n := len(rep.Gaps); n > 0 && rep.Gaps[n-1].EndMS == judgedTo {
		g := &rep.Gaps[n-1]
		if maxDur > 0 && g.EndMS-g.StartMS <= maxDur*12/10+opt.minGap() {
			g.Reason = ReasonIndexLag
			rep.LagS = g.Seconds
		}
	}

	// The newest unclosed segment is real footage, but its end is only the last
	// flush, so report how much of it is already on disk instead of pretending
	// the range is finished.
	for _, s := range segs {
		if s.Closed || s.EndMS <= s.StartMS {
			continue
		}
		if s.StartMS < fromMS || s.StartMS >= judgedTo {
			continue
		}
		if s.StartMS >= rep.OpenSegmentMS {
			rep.OpenSegmentMS = s.StartMS
			rep.OpenS = float64(min64(s.EndMS, judgedTo)-s.StartMS) / 1000
		}
	}

	rep.IndexedS = float64(covered) / 1000
	if rep.JudgedS > 0 {
		rep.Coverage = rep.IndexedS / rep.JudgedS
	}
	for _, g := range rep.Gaps {
		rep.GapS += g.Seconds
		if g.Seconds > rep.LongestS {
			rep.LongestS = g.Seconds
		}
	}
	return rep
}

func classify(startMS, endMS int64, segs []Segment, events []Interval, oldest int64, opt Options) Gap {
	g := Gap{StartMS: startMS, EndMS: endMS, Seconds: float64(endMS-startMS) / 1000, Reason: ReasonNoData}
	if endMS-startMS < opt.minGap() {
		g.Reason = "short"
		return g
	}
	// A restart is checked first: if the service was restarting, motion that the
	// camera reported never had a chance to be written, and the restart is the
	// honest cause.
	for _, at := range opt.Restarts {
		if at >= startMS-restartSlack && at <= endMS+restartSlack {
			g.Reason = ReasonDeployRestart
			return g
		}
	}
	for _, e := range events {
		if e.StartMS < endMS && e.EndMS > startMS {
			g.Reason = ReasonEventMissing
			return g
		}
	}
	for _, s := range segs {
		if s.Error == "" {
			continue
		}
		// An error on a segment that ended shortly before the gap, or that
		// overlaps its start, explains the missing bytes.
		if s.EndMS <= startMS && startMS-s.EndMS <= opt.errWindow() {
			g.Reason = ReasonWriteError
			return g
		}
	}
	if oldest > 0 && endMS <= oldest {
		g.Reason = ReasonBeforeRetention
		return g
	}
	return g
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

// ParseWindow accepts RFC3339 or a unix timestamp in seconds or milliseconds.
func ParseWindow(v string) (int64, error) {
	if v == "" {
		return 0, nil
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t.UnixMilli(), nil
	}
	var n int64
	neg := false
	for i, c := range v {
		if i == 0 && c == '-' {
			neg = true
			continue
		}
		if c < '0' || c > '9' {
			return 0, &parseError{v}
		}
		n = n*10 + int64(c-'0')
	}
	if neg {
		n = -n
	}
	if n < 1e12 { // seconds
		n *= 1000
	}
	return n, nil
}

type parseError struct{ s string }

func (e *parseError) Error() string { return "not a timestamp: " + e.s }
