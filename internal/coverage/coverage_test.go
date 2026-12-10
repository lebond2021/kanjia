package coverage

import (
	"testing"
	"time"
)

func seg(a, b int64) Segment { return Segment{StartMS: a, EndMS: b} }

func TestMergeJoinsOverlappingSegments(t *testing.T) {
	got := Merge([]Segment{seg(3000, 4000), seg(0, 1000), seg(500, 2000), seg(6000, 6000)})
	if len(got) != 2 {
		t.Fatalf("merged ranges = %+v, want 2 ranges", got)
	}
	if got[0].StartMS != 0 || got[0].EndMS != 2000 {
		t.Fatalf("first range = %+v, want 0..2000", got[0])
	}
	if got[1].StartMS != 3000 || got[1].EndMS != 4000 {
		t.Fatalf("second range = %+v, want 3000..4000", got[1])
	}
}

// Two segments that overlap must not push the coverage above the window: the
// index can contain both a closing segment and its replacement.
func TestAnalyzeCountsOverlapOnce(t *testing.T) {
	rep := Analyze("cam#1", 0, 10000, []Segment{seg(0, 6000), seg(5000, 8000)}, nil, Options{})
	if rep.IndexedS != 8 {
		t.Fatalf("indexed = %.1fs, want 8s", rep.IndexedS)
	}
	if rep.Coverage != 0.8 {
		t.Fatalf("coverage = %.2f, want 0.80", rep.Coverage)
	}
	if len(rep.Gaps) != 1 || rep.Gaps[0].StartMS != 8000 || rep.Gaps[0].EndMS != 10000 {
		t.Fatalf("gaps = %+v, want one 8000..10000", rep.Gaps)
	}
}

// A hole where motion was detected is the failure worth reporting: the footage
// was supposed to exist.
func TestGapWithMotionIsAnIncident(t *testing.T) {
	rep := Analyze("cam#1", 0, 10000, []Segment{seg(0, 4000), seg(8000, 10000)},
		[]Interval{{StartMS: 5000, EndMS: 7000}}, Options{})
	if len(rep.Gaps) != 1 {
		t.Fatalf("gaps = %+v, want 1", rep.Gaps)
	}
	if rep.Gaps[0].Reason != ReasonEventMissing {
		t.Fatalf("reason = %q, want %q", rep.Gaps[0].Reason, ReasonEventMissing)
	}
	if rep.GapS != 4 || rep.LongestS != 4 {
		t.Fatalf("gap seconds = %.1f longest = %.1f, want 4 and 4", rep.GapS, rep.LongestS)
	}
}

func TestGapAfterAWriteErrorBlamesTheFlush(t *testing.T) {
	segs := []Segment{{StartMS: 0, EndMS: 4000, Error: "sync: no space left on device"}}
	rep := Analyze("cam#1", 0, 10000, segs, nil, Options{})
	if len(rep.Gaps) != 1 || rep.Gaps[0].Reason != ReasonWriteError {
		t.Fatalf("gaps = %+v, want a single write_error gap", rep.Gaps)
	}
	if rep.WriteErrors != 1 {
		t.Fatalf("write errors = %d, want 1", rep.WriteErrors)
	}
}

// A hole older than the oldest segment is what retention looks like from here.
func TestGapBeforeRetention(t *testing.T) {
	rep := Analyze("cam#1", 0, 10000, []Segment{seg(6000, 10000)}, nil, Options{})
	if len(rep.Gaps) != 1 {
		t.Fatalf("gaps = %+v, want 1", rep.Gaps)
	}
	if rep.Gaps[0].Reason != ReasonBeforeRetention {
		t.Fatalf("reason = %q, want %q", rep.Gaps[0].Reason, ReasonBeforeRetention)
	}
}

func TestGapWithoutAnExplanationStaysUnexplained(t *testing.T) {
	rep := Analyze("cam#1", 0, 10000, []Segment{seg(0, 4000), seg(8000, 10000)}, nil, Options{})
	if len(rep.Gaps) != 1 || rep.Gaps[0].Reason != ReasonNoData {
		t.Fatalf("gaps = %+v, want one unexplained", rep.Gaps)
	}
}

func TestShortGapsAreMarkedShort(t *testing.T) {
	rep := Analyze("cam#1", 0, 10000, []Segment{seg(0, 4900), seg(5000, 10000)}, nil, Options{})
	if len(rep.Gaps) != 1 || rep.Gaps[0].Reason != "short" {
		t.Fatalf("gaps = %+v, want one short gap", rep.Gaps)
	}
}

func TestEmptyWindowIsNotAnError(t *testing.T) {
	rep := Analyze("cam#1", 5000, 5000, []Segment{seg(0, 10000)}, nil, Options{})
	if rep.WindowS != 0 || len(rep.Gaps) != 0 {
		t.Fatalf("report = %+v, want an empty one", rep)
	}
}

func TestParseWindow(t *testing.T) {
	ms, err := ParseWindow("2026-12-10T00:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC).UnixMilli()
	if ms != want {
		t.Fatalf("parsed = %d, want %d", ms, want)
	}
	if v, _ := ParseWindow("1765324800"); v != 1765324800000 {
		t.Fatalf("seconds parsed as %d", v)
	}
	if v, _ := ParseWindow("1765324800000"); v != 1765324800000 {
		t.Fatalf("milliseconds parsed as %d", v)
	}
	if _, err := ParseWindow("yesterday"); err == nil {
		t.Fatal("garbage was accepted")
	}
}
