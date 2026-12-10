package hub

import (
	"testing"
	"time"

	"kanjia/internal/media"
)

// A session can deliver frames while nothing is decodable: only a keyframe lets
// a consumer start, so "first frame" and "first keyframe" are different moments
// and the second one is what the operator actually waits for.
func TestFirstKeyframeLatencyIsMeasuredOncePerSession(t *testing.T) {
	h := New(Options{Logger: quiet})
	t.Cleanup(h.Close)

	s := &source{id: "cam", hub: h, gops: map[string]*gopState{}}
	s.genStart.Store(time.Now().Add(-50 * time.Millisecond).UnixNano())

	s.dispatch(media.Frame{Codec: media.CodecH265, Seq: 1})
	if got := s.firstKeyMS.Load(); got != 0 {
		t.Fatalf("first_key_ms = %d before any keyframe, want 0 (unmeasured)", got)
	}

	s.dispatch(media.Frame{Codec: media.CodecH265, Keyframe: true, Seq: 2})
	first := s.firstKeyMS.Load()
	if first < 40 || first > 2000 {
		t.Fatalf("first_key_ms = %d, want roughly the 50 ms the session had been open", first)
	}

	// A later keyframe must not overwrite the measurement: it describes the
	// start of this session, not the last IDR.
	time.Sleep(5 * time.Millisecond)
	s.dispatch(media.Frame{Codec: media.CodecH265, Keyframe: true, Seq: 3})
	if got := s.firstKeyMS.Load(); got != first {
		t.Fatalf("first_key_ms changed from %d to %d on a later keyframe", first, got)
	}
}

// Stats reports -1 for "no keyframe yet" so a caller can tell "zero" from
// "unknown" without a second field.
func TestStatsReportsAnUnmeasuredKeyframeAsMinusOne(t *testing.T) {
	h := New(Options{Logger: quiet})
	t.Cleanup(h.Close)

	s := &source{id: "cam", hub: h, gops: map[string]*gopState{}}
	h.mu.Lock()
	h.sources["cam"] = s
	h.mu.Unlock()

	st := h.Stats()
	if len(st) != 1 {
		t.Fatalf("stats = %d rows, want 1", len(st))
	}
	if st[0].FirstKeyMS != -1 {
		t.Fatalf("first_key_ms = %d with no keyframe, want -1", st[0].FirstKeyMS)
	}
}
