package recorder

import (
	"strings"
	"testing"
	"time"
)

// A full disk or a dead volume only shows up when the file is flushed. That
// failure used to be folded into Reason, so the index row looked exactly like a
// normally rotated segment and the missing tail was invisible afterwards.
func TestSegmentFlushFailureIsReported(t *testing.T) {
	var got SegmentInfo
	opt := Options{Root: t.TempDir()}
	opt.apply()
	opt.OnSegment = func(info SegmentInfo) { got = info }
	m := NewManager(opt)

	f := keyframeWithParams(time.Now().UnixMicro())
	f.Lens = "cam#1"
	m.Write(f)

	m.mu.Lock()
	r := m.recs["cam#1"]
	m.mu.Unlock()
	if r == nil {
		t.Fatal("no recorder for cam#1")
	}
	r.mu.Lock()
	if r.seg == nil {
		r.mu.Unlock()
		t.Fatal("the keyframe did not open a segment")
	}
	fh := r.seg.file
	r.mu.Unlock()

	// Kill the descriptor behind the recorder's back: the next Sync fails the
	// same way it would on a disk that went away.
	if err := fh.Close(); err != nil {
		t.Fatalf("close the file: %v", err)
	}

	r.Close("rotate")

	if got.Path == "" {
		t.Fatal("the segment was not reported at all")
	}
	if got.Error == "" {
		t.Fatal("a failed flush must be reported, not recorded as a clean segment")
	}
	if !strings.Contains(got.Error, "sync") {
		t.Fatalf("error = %q, want it to name the failed sync", got.Error)
	}
	if got.Reason != "rotate" {
		t.Fatalf("reason = %q, want the plain close reason", got.Reason)
	}
	if r.segErrs != 1 {
		t.Fatalf("segment error counter = %d, want 1", r.segErrs)
	}
	if st := r.Stats(); st.SegErrors != 1 {
		t.Fatalf("stats segment errors = %d, want 1", st.SegErrors)
	}
}
