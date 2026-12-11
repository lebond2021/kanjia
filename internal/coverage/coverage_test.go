package coverage

import (
	"testing"
	"time"
)

func seg(a, b int64) Segment { return Segment{StartMS: a, EndMS: b} }

// A database copy stops at the moment it was taken. Reading it later with a
// window that runs to "now" must not turn the copy boundary into an outage.
func TestSnapshotTailIsUnknownNotAGap(t *testing.T) {
	segs := []Segment{{StartMS: 0, EndMS: 2_400_000, Closed: true}}
	rep := Analyze("cam#1", 0, 3_600_000, segs, nil, Options{SnapshotMS: 3_000_000})
	if rep.UnknownS != 600 {
		t.Fatalf("unknown = %.0fs, want 600s", rep.UnknownS)
	}
	if rep.JudgedS != 3000 {
		t.Fatalf("judged = %.0fs, want 3000s", rep.JudgedS)
	}
	if rep.Coverage != 0.8 {
		t.Fatalf("coverage = %.2f, want 0.80 of the judged window", rep.Coverage)
	}
	if len(rep.Gaps) != 1 || rep.Gaps[0].EndMS != 3_000_000 {
		t.Fatalf("gaps = %+v, want one gap that ends at the snapshot", rep.Gaps)
	}
	for _, g := range rep.Gaps {
		if g.Reason == ReasonSnapshotTail {
			t.Fatalf("the copy boundary was classified as %q", g.Reason)
		}
	}
}

// Without a snapshot time the caller is saying the database is current, so the
// whole window is judged and the old behaviour must not change.
func TestWithoutASnapshotTheWholeWindowIsJudged(t *testing.T) {
	rep := Analyze("cam#1", 0, 3_600_000, []Segment{{StartMS: 0, EndMS: 2_400_000, Closed: true}}, nil, Options{})
	if rep.UnknownS != 0 || rep.JudgedS != 3600 {
		t.Fatalf("unknown = %.0f judged = %.0f, want 0 and 3600", rep.UnknownS, rep.JudgedS)
	}
	if rep.Coverage != 2400.0/3600.0 {
		t.Fatalf("coverage = %.3f, want %.3f", rep.Coverage, 2400.0/3600.0)
	}
}

// The segment being written right now is real footage, but its end is only the
// last flush; the report says so instead of presenting it as finished.
func TestOpenSegmentIsReportedProvisional(t *testing.T) {
	rep := Analyze("cam#1", 0, 10_000, []Segment{{StartMS: 0, EndMS: 6000, Closed: false}}, nil, Options{})
	if rep.OpenSegmentMS != 0 || rep.OpenS != 6 {
		t.Fatalf("open segment = %d (%.0fs), want 0 (6s)", rep.OpenSegmentMS, rep.OpenS)
	}
}

// The recorder indexes a segment when it closes, so a live system always has a
// tail hole of up to one segment length. Calling that a stop would report an
// outage every five minutes.
func TestTailHoleWithinOneSegmentIsIndexLag(t *testing.T) {
	segs := []Segment{
		{StartMS: 0, EndMS: 300_000, Closed: true},
		{StartMS: 300_000, EndMS: 600_000, Closed: true},
	}
	// 82 s after the last closed segment: the one being written has no row yet.
	rep := Analyze("cam#1", 0, 682_000, segs, nil, Options{})
	last := rep.Gaps[len(rep.Gaps)-1]
	if last.Reason != ReasonIndexLag {
		t.Fatalf("tail reason = %q, want %q", last.Reason, ReasonIndexLag)
	}
	if rep.LagS != 82 {
		t.Fatalf("lag = %.0fs, want 82s", rep.LagS)
	}
}

// A tail hole within one segment is labelled "index lag" because that is the
// likeliest cause, but the label must never turn into coverage: if the recorder
// really did stop 82 s ago, the number has to stay lower. This is the property
// the Round 16 review asked for — the heuristic may explain a hole, it may not
// erase one.
func TestStoppedTailIsLabelledButNeverCountedAsCovered(t *testing.T) {
	segs := []Segment{
		{StartMS: 0, EndMS: 300_000, Closed: true},
		{StartMS: 300_000, EndMS: 600_000, Closed: true},
	}
	// A live recorder would have an open segment here. Nothing: it stopped.
	rep := Analyze("cam#1", 0, 682_000, segs, nil, Options{})
	if rep.IndexedS != 600 {
		t.Fatalf("indexed = %.0fs, want 600s: the 82s tail must not be counted", rep.IndexedS)
	}
	if rep.Coverage >= 1 {
		t.Fatalf("coverage = %.4f, a stopped tail cannot be full coverage", rep.Coverage)
	}
	var tail *Gap
	for i := range rep.Gaps {
		if rep.Gaps[i].EndMS >= 682_000 {
			tail = &rep.Gaps[i]
		}
	}
	if tail == nil {
		t.Fatal("the tail hole is missing from the report")
	}
	if tail.Reason != ReasonIndexLag {
		t.Fatalf("tail reason = %q, want %q (candidate cause)", tail.Reason, ReasonIndexLag)
	}
}

// The same hole with an open segment on disk is genuinely provisional, and the
// report says so instead of calling it a gap.
func TestOpenSegmentKeepsTheTailProvisional(t *testing.T) {
	segs := []Segment{
		{StartMS: 0, EndMS: 300_000, Closed: true},
		{StartMS: 300_000, EndMS: 382_000, Closed: false},
	}
	rep := Analyze("cam#1", 0, 682_000, segs, nil, Options{})
	if rep.OpenS < 80 || rep.OpenS > 84 {
		t.Fatalf("open = %.0fs, want about 82s", rep.OpenS)
	}
}

// A tail hole longer than a segment is a real stop and must keep its own reason.
func TestTailHoleLongerThanASegmentIsARealGap(t *testing.T) {
	segs := []Segment{
		{StartMS: 0, EndMS: 300_000, Closed: true},
		{StartMS: 300_000, EndMS: 600_000, Closed: true},
	}
	rep := Analyze("cam#1", 0, 1_800_000, segs, nil, Options{})
	last := rep.Gaps[len(rep.Gaps)-1]
	if last.Reason == ReasonIndexLag {
		t.Fatalf("a 20 minute hole was excused as index lag")
	}
	if rep.LagS != 0 {
		t.Fatalf("lag = %.0fs, want 0", rep.LagS)
	}
}

// The process that writes the footage cannot record while it is restarting, and
// a deploy is not a camera fault.
func TestGapAroundARestartIsAttributedToTheRestart(t *testing.T) {
	segs := []Segment{
		{StartMS: 0, EndMS: 300_000, Closed: true},
		{StartMS: 305_000, EndMS: 600_000, Closed: true},
	}
	events := []Interval{{StartMS: 299_000, EndMS: 306_000}}
	rep := Analyze("cam#1", 0, 600_000, segs, events, Options{Restarts: []int64{302_000}})
	if len(rep.Gaps) != 1 {
		t.Fatalf("gaps = %+v, want 1", rep.Gaps)
	}
	if rep.Gaps[0].Reason != ReasonDeployRestart {
		t.Fatalf("reason = %q, want %q", rep.Gaps[0].Reason, ReasonDeployRestart)
	}
}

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
