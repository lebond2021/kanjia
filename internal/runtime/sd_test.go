package runtime

import (
	"testing"
	"time"

	"kanjia/internal/xiaomi/proto/miss"
)

func unixAt(y int, mo time.Month, d, h, mi, s int) int64 {
	return time.Date(y, mo, d, h, mi, s, 0, time.Local).Unix()
}

func TestSDKindNamesTheSegmentTypes(t *testing.T) {
	cases := map[uint8]string{0: "normal", 1: "motion", 2: "alarm", 7: "normal"}
	for in, want := range cases {
		if got := sdKind(in); got != want {
			t.Errorf("sdKind(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestSplitSDDayKeepsWhatOverlaps(t *testing.T) {
	day := time.Date(2026, 12, 8, 0, 0, 0, 0, time.Local)
	raw := []miss.SDRecordSegment{
		{Start: uint32(unixAt(2026, 12, 7, 22, 0, 0)), Duration: 60, Type: 0},   // yesterday, long gone
		{Start: uint32(unixAt(2026, 12, 7, 23, 59, 8)), Duration: 60, Type: 0},  // crosses midnight
		{Start: uint32(unixAt(2026, 12, 8, 0, 0, 8)), Duration: 60, Type: 1},    // first of the day
		{Start: uint32(unixAt(2026, 12, 8, 23, 59, 0)), Duration: 60, Type: 2},  // last of the day
		{Start: uint32(unixAt(2026, 12, 9, 0, 0, 0)), Duration: 60, Type: 0},    // tomorrow
	}
	segments, days := splitSDDay(raw, day)

	if len(segments) != 3 {
		t.Fatalf("kept %d segments, want 3: %+v", len(segments), segments)
	}
	if segments[0].Start != unixAt(2026, 12, 7, 23, 59, 8) {
		t.Errorf("first kept segment starts at %d", segments[0].Start)
	}
	if segments[1].Kind != "motion" || segments[2].Kind != "alarm" {
		t.Errorf("kinds = %q, %q", segments[1].Kind, segments[2].Kind)
	}

	want := []string{"2026-12-09", "2026-12-08", "2026-12-07"}
	if len(days) != len(want) {
		t.Fatalf("days = %v, want %v", days, want)
	}
	for i := range want {
		if days[i] != want[i] {
			t.Fatalf("days = %v, want %v", days, want)
		}
	}
}

func TestSplitSDDayDedupesTheDayList(t *testing.T) {
	day := time.Date(2026, 12, 8, 0, 0, 0, 0, time.Local)
	raw := []miss.SDRecordSegment{
		{Start: uint32(unixAt(2026, 12, 6, 10, 0, 0)), Duration: 60},
		{Start: uint32(unixAt(2026, 12, 6, 11, 0, 0)), Duration: 60},
		{Start: uint32(unixAt(2026, 12, 8, 9, 0, 0)), Duration: 60},
	}
	_, days := splitSDDay(raw, day)
	if len(days) != 2 || days[0] != "2026-12-08" || days[1] != "2026-12-06" {
		t.Fatalf("days = %v", days)
	}
}

func TestSplitSDDayOnAnEmptyCard(t *testing.T) {
	segments, days := splitSDDay(nil, time.Now())
	if len(segments) != 0 || len(days) != 0 {
		t.Fatalf("segments=%v days=%v", segments, days)
	}
}
