package runtime

import (
	"context"
	"time"

	"kanjia/internal/source/misssource"
	"kanjia/internal/xiaomi/proto/miss"
)

// SDSegment is one recording on the camera's own SD card.
//
// The camera reports a start and a length, not an end: segments are written in
// fixed slices, and the last one of a motion burst can be shorter than the
// slice length. Keeping the raw numbers lets the page draw a real timeline.
type SDSegment struct {
	Start    int64  `json:"start"`    // unix seconds
	Duration int    `json:"duration"` // seconds
	Kind     string `json:"kind"`     // normal | motion | alarm
}

// sdKind names the segment types the cameras use.
func sdKind(t uint8) string {
	switch t {
	case 1:
		return "motion"
	case 2:
		return "alarm"
	default:
		return "normal"
	}
}

// SDIndex returns one day of SD recordings plus the days that have any.
//
// Both answers come from the same index read: it is one request to the camera
// and a few thousand entries, so asking twice for a page that needs both would
// be two round trips for no reason.
func (r *Runtime) SDIndex(ctx context.Context, cameraID string, day time.Time) ([]SDSegment, []string, error) {
	raw, err := misssource.SDTimeline(ctx, cameraID)
	if err != nil {
		return nil, nil, err
	}
	segments, days := splitSDDay(raw, day)
	return segments, days, nil
}

// splitSDDay keeps the slices that overlap one calendar day, and lists the days
// that hold anything at all. It is pure so the boundaries can be tested without
// a camera on the other end.
func splitSDDay(raw []miss.SDRecordSegment, day time.Time) ([]SDSegment, []string) {
	loc := day.Location()
	from := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, loc)
	to := from.Add(24 * time.Hour)

	segments := make([]SDSegment, 0, 64)
	seen := make(map[string]bool, 32)
	days := make([]string, 0, 32)
	for _, s := range raw {
		start := time.Unix(int64(s.Start), 0).In(loc)
		if d := start.Format("2006-01-02"); !seen[d] {
			seen[d] = true
			days = append(days, d)
		}
		dur := time.Duration(s.Duration) * time.Second
		// Keep a slice that merely overlaps the day: one that starts at 23:59 and
		// runs past midnight is still part of the night being looked at.
		if start.Add(dur).Before(from) || !start.Before(to) {
			continue
		}
		segments = append(segments, SDSegment{Start: int64(s.Start), Duration: int(s.Duration), Kind: sdKind(s.Type)})
	}

	// The camera hands back the oldest slice first; a picker wants the newest.
	for i, j := 0, len(days)-1; i < j; i, j = i+1, j-1 {
		days[i], days[j] = days[j], days[i]
	}
	return segments, days
}
