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
}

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

	// -1 marks "no segment yet": using 0 as the sentinel would be rewritten by the
	// next segment whenever the oldest one legitimately starts at 0.
	oldest := int64(-1)
	for _, s := range segs {
		if s.Error != "" {
			rep.WriteErrors++
		}
		if oldest < 0 || s.StartMS < oldest {
			oldest = s.StartMS
		}
	}

	// Clamp to the window before merging: a segment that starts before the window
	// should not make the window look shorter.
	clamped := make([]Segment, 0, len(segs))
	for _, s := range segs {
		c := s
		if c.StartMS < fromMS {
			c.StartMS = fromMS
		}
		if c.EndMS > toMS {
			c.EndMS = toMS
		}
		clamped = append(clamped, c)
	}

	var covered int64
	var cursor = fromMS
	for _, iv := range Merge(clamped) {
		if iv.EndMS <= fromMS || iv.StartMS >= toMS {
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
	if cursor < toMS {
		rep.Gaps = append(rep.Gaps, classify(cursor, toMS, segs, events, oldest, opt))
	}

	rep.IndexedS = float64(covered) / 1000
	if rep.WindowS > 0 {
		rep.Coverage = rep.IndexedS / rep.WindowS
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
