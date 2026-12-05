package store

import (
	"context"
	"testing"
)

func TestListFaceCandidatesSorted(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()

	// Newest has the worst quality, oldest the best: the three orders must
	// disagree, otherwise the test proves nothing.
	mk := func(event int64, score, quality float64) {
		if _, err := st.InsertFaceCandidate(ctx, FaceCandidate{
			EventID: event, LensID: "cam#1", ThumbPath: "/tmp/x.jpg",
			Vec: candidateVec(0.3), Score: score, Quality: quality,
		}); err != nil {
			t.Fatalf("insert: %v", err)
		}
	}
	mk(1, 0.70, 0.90)
	mk(2, 0.95, 0.40)
	mk(3, 0.60, 0.55)

	order := func(sort string) []int64 {
		rows, err := st.ListFaceCandidatesSorted(ctx, 10, false, sort)
		if err != nil {
			t.Fatalf("list %q: %v", sort, err)
		}
		out := make([]int64, 0, len(rows))
		for _, r := range rows {
			out = append(out, r.EventID)
		}
		return out
	}

	if got := order(""); len(got) != 3 || got[0] != 3 {
		t.Fatalf("default order should be newest first, got %v", got)
	}
	if got := order("recent"); got[0] != 3 {
		t.Fatalf("recent: %v", got)
	}
	if got := order("quality"); got[0] != 1 {
		t.Fatalf("quality should put the sharpest first, got %v", got)
	}
	if got := order("score"); got[0] != 2 {
		t.Fatalf("score should put the highest detection score first, got %v", got)
	}
	// An unknown sort name must fall back to the default instead of leaking
	// into SQL.
	if got := order("id; DROP TABLE face_candidates"); got[0] != 3 {
		t.Fatalf("unknown sort should fall back, got %v", got)
	}
}
