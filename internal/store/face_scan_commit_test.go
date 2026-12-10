package store

import (
	"context"
	"errors"
	"testing"
)

// The two tests here are the Round-03 answer to a specific question: does the
// claim token protect the *business* writes, or only the queue row?
//
// Round 02 guarded FinishFaceScanTask/FinishFaceScanFailure. The pass itself —
// candidate rows, the crops it replaces, events.face_status — was written
// before that guard, so an executor whose lease had expired could still leave
// a fully valid-looking result behind. These tests fail on that code and pass
// on the single-transaction commit.

// scanLeaseForTest is the lease the runtime uses (10 minutes), spelled out here
// because the store package does not own that constant.
const scanLeaseForTest = int64(10 * 60 * 1000)

// claimFor enqueues one event and returns the task its first claim produced.
func claimFor(t *testing.T, s *Store, eventID, atMS int64) FaceScanTask {	t.Helper()
	ctx := context.Background()
	if _, err := s.EnqueueFaceScanTasks(ctx, atMS-1000, "", atMS); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	task, ok, err := s.ClaimFaceScanTask(ctx, atMS, "executor-a")
	if err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	if task.EventID != eventID {
		t.Fatalf("claimed event %d, want %d", task.EventID, eventID)
	}
	return task
}

// A stale executor must not be able to insert a candidate, drop an older crop
// or rewrite the event verdict once another executor owns the event.
func TestStaleExecutorCannotCommitBusinessWrites(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	now := int64(1700000000000)
	ev := personEvent(t, s, now-60000, now-1000)
	// An older, weaker crop of the same event that a stale pass would "replace".
	old, err := s.InsertFaceCandidate(ctx, candidateFor(ev, "e1-0-old.jpg", 0.2, 0))
	if err != nil || old == 0 {
		t.Fatalf("seed candidate: id=%d err=%v", old, err)
	}

	first := claimFor(t, s, ev, now)
	// The lease expires and a second executor takes the event over.
	if _, err := s.RecoverFaceScanTasks(ctx, now+scanLeaseForTest, scanLeaseForTest); err != nil {
		t.Fatalf("recover: %v", err)
	}
	second, ok, err := s.ClaimFaceScanTask(ctx, now+scanLeaseForTest, "executor-b")
	if err != nil || !ok {
		t.Fatalf("reclaim: ok=%v err=%v", ok, err)
	}
	if second.ClaimToken == first.ClaimToken {
		t.Fatal("reclaim reused the old claim token")
	}

	// Executor A wakes up and tries to commit its pass with the dead token.
	res, err := s.CommitFaceScan(ctx, FaceScanCommit{
		EventID:    ev,
		ClaimToken: first.ClaimToken,
		Insert:     []FaceCandidate{candidateFor(ev, "e1-0-new.jpg", 0.9, 0)},
		KeepBelow:  0.5,
		KeepPaths:  []string{"e1-0-new.jpg"},
		Status:     "named",
		AtMS:       now + scanLeaseForTest,
	})
	if !errors.Is(err, ErrFaceScanClaimLost) {
		t.Fatalf("stale commit err = %v, want ErrFaceScanClaimLost", err)
	}
	if res.Inserted != 0 || res.Dropped != 0 {
		t.Fatalf("stale commit reported work: %+v", res)
	}
	if n := countCandidates(t, s, ev); n != 1 {
		t.Fatalf("candidate rows = %d, want the seeded row only", n)
	}
	if _, err := s.GetFaceCandidate(ctx, old); err != nil {
		t.Fatalf("the stale pass deleted the older crop: %v", err)
	}
	ev2, err := s.GetEvent(ctx, ev)
	if err != nil {
		t.Fatalf("get event: %v", err)
	}
	if ev2.FaceStatus != "" {
		t.Fatalf("face_status = %q, want empty: a stale pass wrote a verdict", ev2.FaceStatus)
	}

	// The live executor can commit the same pass.
	res, err = s.CommitFaceScan(ctx, FaceScanCommit{
		EventID:    ev,
		ClaimToken: second.ClaimToken,
		Insert:     []FaceCandidate{candidateFor(ev, "e1-0-new.jpg", 0.9, 0)},
		KeepBelow:  0.5,
		KeepPaths:  []string{"e1-0-new.jpg"},
		Status:     "named",
		AtMS:       now + scanLeaseForTest,
	})
	if err != nil {
		t.Fatalf("live commit: %v", err)
	}
	if res.Inserted != 1 || res.Dropped != 1 {
		t.Fatalf("live commit = %+v, want inserted=1 dropped=1", res)
	}
	if n := countCandidates(t, s, ev); n != 1 {
		t.Fatalf("candidate rows = %d, want 1 after the replacement", n)
	}
}

// A retry writes a new crop file (new generation suffix), so the unique index on
// (event_id, thumb_path) cannot stop a duplicate. The vector can: the same frame
// decoded twice hashes the same, and the second insert must be refused.
func TestRetryWithANewGenerationIsIdempotent(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	now := int64(1700000000000)
	ev := personEvent(t, s, now-60000, now-1000)
	vec := []byte{9, 9, 9, 9, 9, 9, 9, 9}

	task := claimFor(t, s, ev, now)
	first := candidateFor(ev, "e1-0-gen1.jpg", 0.9, 0)
	first.Vec = vec
	res, err := s.CommitFaceScan(ctx, FaceScanCommit{
		EventID: ev, ClaimToken: task.ClaimToken,
		Insert: []FaceCandidate{first}, KeepBelow: 0.5, KeepPaths: []string{"e1-0-gen1.jpg"},
		Status: "unknown", AtMS: now,
	})
	if err != nil || res.Inserted != 1 {
		t.Fatalf("first commit = %+v err=%v", res, err)
	}
	// The process dies after the commit but before it can report back, so the
	// row is still 'running'. The lease expires, recovery returns it to the
	// queue, and the next pass writes the same face to a new file name.
	if _, err := s.RecoverFaceScanTasks(ctx, now+scanLeaseForTest, scanLeaseForTest); err != nil {
		t.Fatalf("recover: %v", err)
	}
	task2, ok, err := s.ClaimFaceScanTask(ctx, now+scanLeaseForTest, "executor-b")
	if err != nil || !ok {
		t.Fatalf("second claim: ok=%v err=%v", ok, err)
	}
	if task2.EventID != ev {
		t.Fatalf("second claim took event %d, want %d", task2.EventID, ev)
	}
	second := candidateFor(ev, "e1-0-gen2.jpg", 0.9, 0)
	second.Vec = vec
	res, err = s.CommitFaceScan(ctx, FaceScanCommit{
		EventID: ev, ClaimToken: task2.ClaimToken,
		Insert: []FaceCandidate{second}, KeepBelow: 0.5, KeepPaths: []string{"e1-0-gen2.jpg"},
		Status: "unknown", AtMS: now + 1000,
	})
	if err != nil {
		t.Fatalf("second commit: %v", err)
	}
	if res.Inserted != 0 {
		t.Fatalf("second commit inserted %d rows, want 0", res.Inserted)
	}
	if len(res.Orphans) != 1 || res.Orphans[0] != "e1-0-gen2.jpg" {
		t.Fatalf("orphans = %v, want the refused crop reported for cleanup", res.Orphans)
	}
	if n := countCandidates(t, s, ev); n != 1 {
		t.Fatalf("candidate rows = %d, want 1: the retry duplicated the sighting", n)
	}
}

// Automatic cleanup must never remove a row a human put a name on, nor one that
// carries a manual label, even when it is below the quality threshold.
func TestCommitKeepsNamedAndLabelledRows(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	now := int64(1700000000000)
	ev := personEvent(t, s, now-60000, now-1000)
	named, err := s.InsertFaceCandidate(ctx, candidateFor(ev, "e1-named.jpg", 0.1, 7))
	if err != nil || named == 0 {
		t.Fatalf("seed named: %v", err)
	}
	labelled, err := s.InsertFaceCandidate(ctx, candidateFor(ev, "e1-labelled.jpg", 0.1, 0))
	if err != nil || labelled == 0 {
		t.Fatalf("seed labelled: %v", err)
	}
	if _, err := s.ExecWrite(ctx,
		`INSERT INTO face_labels(candidate_id, person_id, ts_ms) VALUES (?,?,?)`,
		labelled, 0, now); err != nil {
		t.Fatalf("label: %v", err)
	}
	task := claimFor(t, s, ev, now)
	res, err := s.CommitFaceScan(ctx, FaceScanCommit{
		EventID: ev, ClaimToken: task.ClaimToken,
		Insert: []FaceCandidate{candidateFor(ev, "e1-new.jpg", 0.9, 0)},
		KeepBelow: 0.5, KeepPaths: []string{"e1-new.jpg"}, Status: "unknown", AtMS: now,
	})
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	if res.Dropped != 0 {
		t.Fatalf("dropped %d protected rows", res.Dropped)
	}
	if n := countCandidates(t, s, ev); n != 3 {
		t.Fatalf("candidate rows = %d, want 3", n)
	}
}

func countCandidates(t *testing.T, s *Store, eventID int64) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM face_candidates WHERE event_id = ?`, eventID).Scan(&n); err != nil {
		t.Fatalf("count candidates: %v", err)
	}
	return n
}
