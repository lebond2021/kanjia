package store

import (
	"context"
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"testing"
)

// The backfill asks "which events are already done?" and must get every one of
// them back. It used to read the candidate list, whose limit clamps to 200, so
// the set silently shrank and the pass redid the same newest events forever.
func TestFaceCandidateEventIDsReadsPastTheListClamp(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	const rows = 260
	for i := 1; i <= rows; i++ {
		c := FaceCandidate{
			EventID:   int64(i),
			LensID:    "cam#1",
			ThumbPath: "faces/x.jpg",
			Vec:       []byte{1, 2, 3, 4},
			Score:     0.9,
			Quality:   0.6,
			State:     "unknown",
		}
		// thumb_path has to differ: the unique index is (event_id, thumb_path).
		c.ThumbPath = fmt.Sprintf("faces/%d.jpg", i)
		if _, err := s.InsertFaceCandidate(ctx, c); err != nil {
			t.Fatalf("insert %d: %v", i, err)
		}
	}
	done, err := s.FaceCandidateEventIDs(ctx, 0.5)
	if err != nil {
		t.Fatalf("ids: %v", err)
	}
	if len(done) != rows {
		t.Fatalf("want %d events, got %d", rows, len(done))
	}
	// A weak crop is not "done": the event has to be scanned again.
	weak := FaceCandidate{
		EventID:   9001,
		LensID:    "cam#1",
		ThumbPath: "faces/weak.jpg",
		Vec:       []byte{1, 2, 3, 4},
		Score:     0.9,
		Quality:   0.31,
		State:     "unknown",
	}
	if _, err := s.InsertFaceCandidate(ctx, weak); err != nil {
		t.Fatalf("insert weak: %v", err)
	}
	done, err = s.FaceCandidateEventIDs(ctx, 0.5)
	if err != nil {
		t.Fatalf("ids again: %v", err)
	}
	if done[9001] {
		t.Fatalf("a 0.31 crop must not count as done")
	}
}

// Clearing the weak crops of one event must not touch another event, and must
// not touch a row an operator already named.
func TestDeleteFaceCandidatesForEventKeepsNamedRows(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	mk := func(eventID int64, thumb string, quality float64, personID int64) {
		t.Helper()
		// A distinct vector per crop: the identity index on (event_id, vec_hash)
		// would otherwise read these fixtures as one sighting.
		h := fnv.New64a()
		_, _ = h.Write([]byte(thumb))
		var vec [8]byte
		binary.LittleEndian.PutUint64(vec[:], h.Sum64())
		c := FaceCandidate{
			EventID:   eventID,
			LensID:    "cam#1",
			ThumbPath: thumb,
			Vec:       vec[:],
			Score:     0.9,
			Quality:   quality,
			State:     "unknown",
			PersonID:  personID,
		}
		if _, err := s.InsertFaceCandidate(ctx, c); err != nil {
			t.Fatalf("insert %s: %v", thumb, err)
		}
	}
	mk(7, "faces/7-weak.jpg", 0.3, 0)
	mk(7, "faces/7-named.jpg", 0.3, 5)
	mk(7, "faces/7-good.jpg", 0.7, 0)
	mk(8, "faces/8-weak.jpg", 0.3, 0)

	n, err := s.DeleteFaceCandidatesForEvent(ctx, 7, 0.5)
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if n != 1 {
		t.Fatalf("want 1 row dropped, got %d", n)
	}
	rows, err := s.ListFaceCandidatesSorted(ctx, 50, false, "quality")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	got := map[string]bool{}
	for _, c := range rows {
		got[c.ThumbPath] = true
	}
	if got["faces/7-weak.jpg"] {
		t.Fatalf("the weak unnamed crop should be gone")
	}
	if !got["faces/7-named.jpg"] {
		t.Fatalf("a named row must survive the cleanup")
	}
	if !got["faces/7-good.jpg"] || !got["faces/8-weak.jpg"] {
		t.Fatalf("unrelated rows must survive, got %v", got)
	}
}

func TestDeleteFaceCandidatesForEventIgnoresAnEmptyEvent(t *testing.T) {
	s := openTemp(t)
	if n, err := s.DeleteFaceCandidatesForEvent(context.Background(), 0, 0.5); err != nil || n != 0 {
		t.Fatalf("want a no-op, got n=%d err=%v", n, err)
	}
}
