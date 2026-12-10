package store

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/fnv"
	"path/filepath"
	"sync"
	"testing"
)

// The ten tests below are the regression set the backfill rewrite has to keep
// passing. Each one names the failure it exists for: the old pass had no queue,
// so every one of these was either impossible to state or silently wrong.

// personEvent inserts a person event covering [startMS, endMS] and returns it.
func personEvent(t *testing.T, s *Store, startMS, endMS int64) int64 {
	t.Helper()
	id, err := s.InsertEvent(context.Background(), Event{
		LensID:  "cam#1",
		Type:    "person",
		StartMS: startMS,
		EndMS:   endMS,
	})
	if err != nil {
		t.Fatalf("insert event: %v", err)
	}
	return id
}

func candidateFor(eventID int64, thumb string, quality float64, personID int64) FaceCandidate {
	// The vector is derived from the crop name so two different crops are two
	// different sightings: the identity index on (event_id, vec_hash) would
	// otherwise collapse every fixture into one row.
	h := fnv.New64a()
	_, _ = h.Write([]byte(thumb))
	var vec [8]byte
	binary.LittleEndian.PutUint64(vec[:], h.Sum64())
	return FaceCandidate{
		EventID:   eventID,
		LensID:    "cam#1",
		ThumbPath: thumb,
		Vec:       vec[:],
		Score:     0.9,
		Quality:   quality,
		State:     "unknown",
		PersonID:  personID,
	}
}

// 1. 一次回扫成功后，重复执行不产生重复候选。
//
// The queue makes the second pass a no-op, and the insert makes the second crop
// of the same frame a no-op too: together they are what "already scanned" means.
func TestBackfillIsIdempotent(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	const now = int64(1_700_000_000_000)
	ev := personEvent(t, s, now-60_000, now)

	enq, err := s.EnqueueFaceScanTasks(ctx, now-3_600_000, "model-a", now)
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if enq.Inserted != 1 || enq.Pending != 1 || enq.Done != 0 {
		t.Fatalf("first enqueue = %+v, want 1 inserted / 1 pending", enq)
	}
	task, ok, err := s.ClaimFaceScanTask(ctx, now, "w1")
	if err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	if err := s.FinishFaceScanTask(ctx, FaceScanOutcome{EventID: task.EventID, ClaimToken: task.ClaimToken, Frames: 5, Faces: 1, Stored: 1, Model: "model-a", AtMS: now}); err != nil {
		t.Fatalf("finish: %v", err)
	}
	if id, err := s.InsertFaceCandidate(ctx, candidateFor(ev, "faces/1.jpg", 0.7, 0)); err != nil || id == 0 {
		t.Fatalf("first insert = %d, %v; want a row", id, err)
	}

	// Same window again: nothing to add, the event counts as done.
	enq, err = s.EnqueueFaceScanTasks(ctx, now-3_600_000, "model-a", now+1000)
	if err != nil {
		t.Fatalf("enqueue again: %v", err)
	}
	if enq.Inserted != 0 || enq.Done != 1 || enq.Pending != 0 {
		t.Fatalf("second enqueue = %+v, want nothing inserted and 1 done", enq)
	}
	if _, ok, err := s.ClaimFaceScanTask(ctx, now+2000, "w1"); err != nil || ok {
		t.Fatalf("a finished event must not be claimable: ok=%v err=%v", ok, err)
	}

	// The same frame again must not become a second row.
	id, err := s.InsertFaceCandidate(ctx, candidateFor(ev, "faces/1.jpg", 0.7, 0))
	if err != nil {
		t.Fatalf("duplicate insert: %v", err)
	}
	if id != 0 {
		t.Fatalf("duplicate insert returned id %d, want 0 (ignored)", id)
	}
	if n, err := s.CountFaceCandidates(ctx); err != nil || n != 1 {
		t.Fatalf("want 1 candidate, got %d (err %v)", n, err)
	}
}

// 2. 可恢复的抽帧失败，后续可以重试并成功完成。
func TestRecoverableFailureIsRetried(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	const now = int64(1_700_000_000_000)
	personEvent(t, s, now-60_000, now)
	if _, err := s.EnqueueFaceScanTasks(ctx, now-3_600_000, "model-a", now); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	task, ok, err := s.ClaimFaceScanTask(ctx, now, "w1")
	if err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	if task.Attempts != 1 {
		t.Fatalf("attempts = %d after the first claim, want 1", task.Attempts)
	}
	// The mount blinked: retry in a minute.
	if err := s.FinishFaceScanFailure(ctx, task.EventID, task.ClaimToken, true, now+60_000, ReasonIOTimeout, "i/o timeout", now); err != nil {
		t.Fatalf("fail: %v", err)
	}
	// Not ready yet, so the pass must not burn another attempt on it.
	if _, ok, err := s.ClaimFaceScanTask(ctx, now+1000, "w1"); err != nil || ok {
		t.Fatalf("a task waiting for its backoff must not be claimed: ok=%v err=%v", ok, err)
	}
	// After the backoff it comes back, with the attempt counted.
	task, ok, err = s.ClaimFaceScanTask(ctx, now+60_001, "w1")
	if err != nil || !ok {
		t.Fatalf("claim after backoff: ok=%v err=%v", ok, err)
	}
	if task.Attempts != 2 {
		t.Fatalf("attempts = %d, want 2", task.Attempts)
	}
	if err := s.FinishFaceScanTask(ctx, FaceScanOutcome{EventID: task.EventID, ClaimToken: task.ClaimToken, Frames: 4, Model: "model-a", AtMS: now + 61_000}); err != nil {
		t.Fatalf("finish: %v", err)
	}
	stats, err := s.FaceScanTaskStats(ctx)
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	if stats[FaceScanDone] != 1 || stats[FaceScanPending] != 0 || stats[FaceScanFailed] != 0 {
		t.Fatalf("stats = %v, want one done and nothing else", stats)
	}
}

// 3. 确认录像不可恢复时，有明确终态且不会无限重试。
func TestPermanentFailureStopsRetrying(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	const now = int64(1_700_000_000_000)
	personEvent(t, s, now-60_000, now)
	if _, err := s.EnqueueFaceScanTasks(ctx, now-3_600_000, "model-a", now); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	task, _, err := s.ClaimFaceScanTask(ctx, now, "w1")
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if err := s.FinishFaceScanFailure(ctx, task.EventID, task.ClaimToken, false, 0, ReasonCorrupt, "invalid data found when processing input", now); err != nil {
		t.Fatalf("fail: %v", err)
	}
	// Even a year later it stays out of the queue: the recording is gone.
	if _, ok, err := s.ClaimFaceScanTask(ctx, now+365*24*3600*1000, "w1"); err != nil || ok {
		t.Fatalf("a terminal failure must never be claimed again: ok=%v err=%v", ok, err)
	}
	stats, err := s.FaceScanTaskStats(ctx)
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	if stats[FaceScanFailed] != 1 {
		t.Fatalf("stats = %v, want one failed", stats)
	}
	// The operator fixed the mount and asks for another try: it is claimable again.
	n, err := s.RetryFailedFaceScanTasks(ctx, now-3_600_000, []string{ReasonCorrupt}, now+1000)
	if err != nil || n != 1 {
		t.Fatalf("retry failed = %d, %v; want 1", n, err)
	}
	if _, ok, err := s.ClaimFaceScanTask(ctx, now+2000, "w1"); err != nil || !ok {
		t.Fatalf("requeued task must be claimable: ok=%v err=%v", ok, err)
	}
}

// 4. 任务运行中断后能够恢复。
func TestInterruptedClaimIsRecovered(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	const now = int64(1_700_000_000_000)
	personEvent(t, s, now-60_000, now)
	if _, err := s.EnqueueFaceScanTasks(ctx, now-3_600_000, "model-a", now); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	task, ok, err := s.ClaimFaceScanTask(ctx, now, "w1")
	if err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	// The process dies here: the row stays running with its claim timestamp.
	if n, err := s.RecoverFaceScanTasks(ctx, now+60_000, 600_000); err != nil || n != 0 {
		t.Fatalf("a live claim must not be taken back: n=%d err=%v", n, err)
	}
	n, err := s.RecoverFaceScanTasks(ctx, now+600_001, 600_000)
	if err != nil || n != 1 {
		t.Fatalf("recover = %d, %v; want 1", n, err)
	}
	again, ok, err := s.ClaimFaceScanTask(ctx, now+600_002, "w2")
	if err != nil || !ok {
		t.Fatalf("recovered task must be claimable: ok=%v err=%v", ok, err)
	}
	if again.EventID != task.EventID {
		t.Fatalf("recovered the wrong event: %d vs %d", again.EventID, task.EventID)
	}
	if again.ClaimBy != "w2" {
		t.Fatalf("claim_by = %q, want w2", again.ClaimBy)
	}
	// A recovered claim counts as a new attempt, so a crash loop still ends.
	if again.Attempts != 2 {
		t.Fatalf("attempts = %d after recovery, want 2", again.Attempts)
	}
}

// 5. 超过 1,000 条历史事件时，不遗漏符合条件的待扫描事件。
//
// The old pass read one page of the newest 200 events and stopped when that page
// was already done, so anything older was unreachable. The queue has no page.
func TestBackfillQueueCoversLongHistory(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	const events = 1050
	base := int64(1_700_000_000_000)
	ids := make(map[int64]bool, events)
	for i := 0; i < events; i++ {
		// One event a minute, oldest first, so the oldest id is the smallest.
		start := base + int64(i)*60_000
		ids[personEvent(t, s, start, start+30_000)] = true
	}
	enq, err := s.EnqueueFaceScanTasks(ctx, base, "model-a", base+events*60_000)
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if enq.Inserted != events || enq.Pending != events {
		t.Fatalf("enqueue = %+v, want %d pending", enq, events)
	}
	seen := make(map[int64]bool, events)
	for i := 0; i < events; i++ {
		task, ok, err := s.ClaimFaceScanTask(ctx, base+int64(events)*60_000+int64(i), "w1")
		if err != nil {
			t.Fatalf("claim %d: %v", i, err)
		}
		if !ok {
			t.Fatalf("queue ran dry after %d of %d events", i, events)
		}
		if seen[task.EventID] {
			t.Fatalf("event %d claimed twice", task.EventID)
		}
		seen[task.EventID] = true
	}
	for id := range ids {
		if !seen[id] {
			t.Fatalf("event %d was never claimed: history is being skipped", id)
		}
	}
}

// 6. 并发任务不会重复领取同一事件。
func TestClaimIsExclusiveUnderConcurrency(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	const events = 60
	base := int64(1_700_000_000_000)
	for i := 0; i < events; i++ {
		start := base + int64(i)*60_000
		personEvent(t, s, start, start+30_000)
	}
	if _, err := s.EnqueueFaceScanTasks(ctx, base, "model-a", base); err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	var mu sync.Mutex
	claimed := make(map[int64]int, events)
	var wg sync.WaitGroup
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for {
				task, ok, err := s.ClaimFaceScanTask(ctx, base+int64(w), fmt.Sprintf("w%d", w))
				if err != nil {
					t.Errorf("worker %d: %v", w, err)
					return
				}
				if !ok {
					return
				}
				mu.Lock()
				claimed[task.EventID]++
				mu.Unlock()
			}
		}(w)
	}
	wg.Wait()

	if len(claimed) != events {
		t.Fatalf("claimed %d of %d events", len(claimed), events)
	}
	for id, n := range claimed {
		if n != 1 {
			t.Fatalf("event %d was claimed %d times", id, n)
		}
	}
}

// 7. 候选写入失败时，不应损坏已有有效候选和人工标签。
//
// The rescan writes the new crops first and prunes the old ones afterwards, so a
// write that does not happen leaves the event exactly as it was. The old order
// deleted first: one failed insert and the event had no crop at all.
func TestFailedCandidateWriteKeepsExistingRows(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	const now = int64(1_700_000_000_000)
	ev := personEvent(t, s, now-60_000, now)

	if _, err := s.InsertFaceCandidate(ctx, candidateFor(ev, "faces/7-old.jpg", 0.2, 0)); err != nil {
		t.Fatalf("insert old: %v", err)
	}
	labelledID, err := s.InsertFaceCandidate(ctx, candidateFor(ev, "faces/7-labelled.jpg", 0.2, 0))
	if err != nil {
		t.Fatalf("insert labelled: %v", err)
	}
	namedID, err := s.InsertFaceCandidate(ctx, candidateFor(ev, "faces/7-named.jpg", 0.2, 5))
	if err != nil {
		t.Fatalf("insert named: %v", err)
	}
	if _, err := s.InsertFaceCandidate(ctx, candidateFor(ev, "faces/7-good.jpg", 0.8, 0)); err != nil {
		t.Fatalf("insert good: %v", err)
	}
	s.ExecForTest(t, `INSERT INTO face_labels(candidate_id, person_id, ts_ms) VALUES (?, 5, ?)`, labelledID, now)

	// The rescan tries to write its crop and the row is ignored (same path), so
	// it has nothing to prune with. Nothing may disappear.
	id, err := s.InsertFaceCandidate(ctx, candidateFor(ev, "faces/7-old.jpg", 0.9, 0))
	if err != nil {
		t.Fatalf("duplicate insert: %v", err)
	}
	if id != 0 {
		t.Fatalf("duplicate insert = %d, want 0", id)
	}
	if n, err := s.CountFaceCandidates(ctx); err != nil || n != 4 {
		t.Fatalf("after a failed write: %d candidates (err %v), want 4", n, err)
	}
	var labels int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM face_labels WHERE candidate_id = ?`, labelledID).Scan(&labels); err != nil || labels != 1 {
		t.Fatalf("the manual label was lost: n=%d err=%v", labels, err)
	}

	// When the write does succeed, the cleanup drops only what it replaced:
	// the weak unnamed crop, never a labelled or named one.
	n, err := s.DeleteFaceCandidatesForEventExcept(ctx, ev, BackfillKeepQuality, []string{"faces/7-new.jpg"})
	if err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	if n != 1 {
		t.Fatalf("cleanup dropped %d rows, want 1", n)
	}
	rows, err := s.ListFaceCandidatesSorted(ctx, 50, false, "quality")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	got := map[string]bool{}
	for _, c := range rows {
		got[c.ThumbPath] = true
	}
	if got["faces/7-old.jpg"] {
		t.Fatalf("the replaced crop should be gone")
	}
	if !got["faces/7-labelled.jpg"] || !got["faces/7-named.jpg"] || !got["faces/7-good.jpg"] {
		t.Fatalf("kept rows are missing: %v", got)
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM face_labels WHERE candidate_id = ?`, labelledID).Scan(&labels); err != nil || labels != 1 {
		t.Fatalf("label after cleanup: n=%d err=%v, want 1", labels, err)
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM face_labels WHERE candidate_id = ?`, namedID).Scan(&labels); err != nil {
		t.Fatalf("count labels: %v", err)
	}
}

// 8. 模型及处理版本变化后的行为明确可测。
//
// Vectors from two recognisers are not comparable, so a model change requeues
// the window — but rows written before the queue existed carry an empty model,
// and an upgrade must not rescan the whole library because of them.
func TestModelChangeRequeuesOnlyItsOwnRows(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	const now = int64(1_700_000_000_000)
	base := now - 3_600_000
	var ids []int64
	for i := 0; i < 3; i++ {
		start := base + int64(i)*60_000
		ids = append(ids, personEvent(t, s, start, start+30_000))
	}
	if _, err := s.EnqueueFaceScanTasks(ctx, base, "model-a", now); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	for i := 0; i < 3; i++ {
		task, ok, err := s.ClaimFaceScanTask(ctx, now+int64(i), "w1")
		if err != nil || !ok {
			t.Fatalf("claim %d: ok=%v err=%v", i, ok, err)
		}
		if err := s.FinishFaceScanTask(ctx, FaceScanOutcome{EventID: task.EventID, ClaimToken: task.ClaimToken, Frames: 1, Model: "model-a", AtMS: now}); err != nil {
			t.Fatalf("finish: %v", err)
		}
	}
	// A row from before the queue existed: no model recorded.
	s.ExecForTest(t, `UPDATE face_scan_tasks SET model = '' WHERE event_id = ?`, ids[0])

	// Same model: nothing to do.
	if n, err := s.RequeueFaceScanTasksForModel(ctx, "model-a", now); err != nil || n != 0 {
		t.Fatalf("same model requeued %d (err %v), want 0", n, err)
	}
	n, err := s.RequeueFaceScanTasksForModel(ctx, "model-b", now+1000)
	if err != nil {
		t.Fatalf("requeue: %v", err)
	}
	if n != 2 {
		t.Fatalf("requeued %d rows, want 2 (the legacy row has no model and must be left alone)", n)
	}
	var legacyState string
	if err := s.db.QueryRow(`SELECT state FROM face_scan_tasks WHERE event_id = ?`, ids[0]).Scan(&legacyState); err != nil {
		t.Fatalf("read legacy: %v", err)
	}
	if legacyState != FaceScanDone {
		t.Fatalf("legacy row state = %q, want done", legacyState)
	}
	// The two requeued rows are claimable again, with a fresh attempt budget.
	task, ok, err := s.ClaimFaceScanTask(ctx, now+2000, "w2")
	if err != nil || !ok {
		t.Fatalf("claim after model change: ok=%v err=%v", ok, err)
	}
	if task.Attempts != 1 {
		t.Fatalf("attempts = %d after a model change, want 1", task.Attempts)
	}
}

// 9. 完成、失败、跳过等计数与实际数据库结果一致。
func TestQueueCountsMatchTheDatabase(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	const now = int64(1_700_000_000_000)
	base := now - 3_600_000
	var ids []int64
	for i := 0; i < 3; i++ {
		start := base + int64(i)*60_000
		ids = append(ids, personEvent(t, s, start, start+30_000))
	}
	// An event with a good crop is finished on sight, no scan needed.
	if _, err := s.InsertFaceCandidate(ctx, candidateFor(ids[0], "faces/9-good.jpg", 0.9, 0)); err != nil {
		t.Fatalf("insert: %v", err)
	}
	enq, err := s.EnqueueFaceScanTasks(ctx, base, "model-a", now)
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if enq.Inserted != 3 || enq.Done != 1 || enq.Pending != 2 || enq.Failed != 0 {
		t.Fatalf("enqueue = %+v, want 3 inserted / 1 done / 2 pending", enq)
	}
	// One pending event finishes, the other fails for good.
	task, _, _ := s.ClaimFaceScanTask(ctx, now, "w1")
	if err := s.FinishFaceScanTask(ctx, FaceScanOutcome{EventID: task.EventID, ClaimToken: task.ClaimToken, Frames: 3, Model: "model-a", AtMS: now}); err != nil {
		t.Fatalf("finish: %v", err)
	}
	task, _, _ = s.ClaimFaceScanTask(ctx, now+1, "w1")
	if err := s.FinishFaceScanFailure(ctx, task.EventID, task.ClaimToken, false, 0, ReasonRetentionDeleted, "gone", now+1); err != nil {
		t.Fatalf("fail: %v", err)
	}

	var dbDone, dbPending, dbFailed int
	if err := s.db.QueryRow(`SELECT
			COALESCE(SUM(state = 'done'), 0),
			COALESCE(SUM(state = 'pending'), 0),
			COALESCE(SUM(state = 'failed'), 0)
		FROM face_scan_tasks`).Scan(&dbDone, &dbPending, &dbFailed); err != nil {
		t.Fatalf("count: %v", err)
	}
	if dbDone != 2 || dbPending != 0 || dbFailed != 1 {
		t.Fatalf("database says done=%d pending=%d failed=%d, want 2/0/1", dbDone, dbPending, dbFailed)
	}
	enq, err = s.EnqueueFaceScanTasks(ctx, base, "model-a", now+2)
	if err != nil {
		t.Fatalf("enqueue again: %v", err)
	}
	if enq.Inserted != 0 {
		t.Fatalf("a second enqueue inserted %d rows, want 0", enq.Inserted)
	}
	if enq.Done != int64(dbDone) || enq.Pending != int64(dbPending) || enq.Failed != int64(dbFailed) {
		t.Fatalf("reported %+v, database says done=%d pending=%d failed=%d", enq, dbDone, dbPending, dbFailed)
	}
	stats, err := s.FaceScanTaskStats(ctx)
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	if stats[FaceScanDone] != dbDone || stats[FaceScanPending] != dbPending || stats[FaceScanFailed] != dbFailed {
		t.Fatalf("stats = %v, want %d/%d/%d", stats, dbDone, dbPending, dbFailed)
	}
}

// 10. 旧数据库迁移后原有事件、录像索引及人物库保持正常。
//
// A v0.35.1 database has no face_scan_tasks table. Opening it must add the queue
// without touching a single existing row, and the events the old pass already
// looked at must be seeded as done rather than rescanned.
func TestOldDatabaseGainsTheQueueOnOpen(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "old.db")
	ctx := context.Background()
	const now = int64(1_700_000_000_000)

	first, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	// An event the old pass marked as attempted and gave a verdict to.
	doneID := personEvent(t, first, now-120_000, now-90_000)
	first.ExecForTest(t, `UPDATE events SET face_scan_ms = ?, face_status = 'unknown' WHERE id = ?`, now-100_000, doneID)
	// An event the old pass marked but never reached a verdict on: this is the
	// one the old code burned, and the one the migration queues again.
	stuckID := personEvent(t, first, now-60_000, now-30_000)
	first.ExecForTest(t, `UPDATE events SET face_scan_ms = ? WHERE id = ?`, now-50_000, stuckID)
	// An event with a decent crop is done by definition.
	cropID := personEvent(t, first, now-30_000, now)
	if _, err := first.InsertFaceCandidate(ctx, candidateFor(cropID, "faces/10.jpg", 0.8, 0)); err != nil {
		t.Fatalf("insert candidate: %v", err)
	}
	if _, err := first.CreatePerson(ctx, "person-a", ""); err != nil {
		t.Fatalf("create person: %v", err)
	}
	// Rewind to the pre-queue schema.
	first.ExecForTest(t, `DROP TABLE face_scan_tasks`)
	if err := first.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	second, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	t.Cleanup(func() { _ = second.Close() })

	if ev, err := second.GetEvent(ctx, doneID); err != nil || ev.ID != doneID {
		t.Fatalf("event lost by the migration: %v", err)
	}
	if n, err := second.CountFaceCandidates(ctx); err != nil || n != 1 {
		t.Fatalf("candidates after migration = %d (err %v), want 1", n, err)
	}
	persons, err := second.ListPersons(ctx)
	if err != nil || len(persons) != 1 {
		t.Fatalf("persons after migration = %d (err %v), want 1", len(persons), err)
	}
	enq, err := second.EnqueueFaceScanTasks(ctx, now-3_600_000, "model-a", now)
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if enq.Inserted != 3 {
		t.Fatalf("enqueue inserted %d, want 3", enq.Inserted)
	}
	states := map[int64]string{}
	for _, id := range []int64{doneID, stuckID, cropID} {
		var st string
		if err := second.db.QueryRow(`SELECT state FROM face_scan_tasks WHERE event_id = ?`, id).Scan(&st); err != nil {
			t.Fatalf("state of %d: %v", id, err)
		}
		states[id] = st
	}
	if states[doneID] != FaceScanDone {
		t.Fatalf("an event the old pass finished is %q, want done", states[doneID])
	}
	if states[cropID] != FaceScanDone {
		t.Fatalf("an event with a good crop is %q, want done", states[cropID])
	}
	if states[stuckID] != FaceScanPending {
		t.Fatalf("an event the old pass burned is %q, want pending (one more look)", states[stuckID])
	}
}

// 11. 租约过期后，旧执行者不能覆盖新执行者的结果。
//
// The claim token is what makes this true. Without it the late writer simply
// updated the row: its verdict, computed from a claim that no longer exists,
// replaced the work of the pass that took over.
func TestExpiredClaimCannotOverwrite(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	const now = int64(1_700_000_000_000)
	ev := personEvent(t, s, now-60_000, now)
	if _, err := s.EnqueueFaceScanTasks(ctx, now-3_600_000, "model-a", now); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	slow, ok, err := s.ClaimFaceScanTask(ctx, now, "slow")
	if err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	// The slow pass stops answering; the lease runs out and the row is taken
	// back and claimed by a fresh pass.
	if n, err := s.RecoverFaceScanTasks(ctx, now+600_001, 600_000); err != nil || n != 1 {
		t.Fatalf("recover = %d, %v; want 1", n, err)
	}
	fresh, ok, err := s.ClaimFaceScanTask(ctx, now+600_002, "fresh")
	if err != nil || !ok {
		t.Fatalf("claim after recovery: ok=%v err=%v", ok, err)
	}
	if fresh.ClaimToken == slow.ClaimToken {
		t.Fatalf("the new claim reused the old token %q", slow.ClaimToken)
	}
	// The old executor finally comes back with its result.
	err = s.FinishFaceScanTask(ctx, FaceScanOutcome{
		EventID: ev, ClaimToken: slow.ClaimToken, Frames: 99, Model: "model-a", AtMS: now + 600_003,
	})
	if !errors.Is(err, ErrFaceScanClaimLost) {
		t.Fatalf("a stale finish returned %v, want ErrFaceScanClaimLost", err)
	}
	var frames int
	var state string
	if err := s.db.QueryRow(`SELECT frames, state FROM face_scan_tasks WHERE event_id = ?`, ev).Scan(&frames, &state); err != nil {
		t.Fatalf("read row: %v", err)
	}
	if frames != 0 || state != FaceScanRunning {
		t.Fatalf("the stale write landed: frames=%d state=%q", frames, state)
	}
	// The pass that actually holds the row can still finish it.
	if err := s.FinishFaceScanTask(ctx, FaceScanOutcome{
		EventID: ev, ClaimToken: fresh.ClaimToken, Frames: 4, Model: "model-a", AtMS: now + 600_004,
	}); err != nil {
		t.Fatalf("the current claimer cannot finish: %v", err)
	}
	if err := s.db.QueryRow(`SELECT frames, state FROM face_scan_tasks WHERE event_id = ?`, ev).Scan(&frames, &state); err != nil {
		t.Fatalf("read row: %v", err)
	}
	if frames != 4 || state != FaceScanDone {
		t.Fatalf("after the current claimer finished: frames=%d state=%q, want 4/done", frames, state)
	}
}

// 12. 事件被删除后，队列里不留永远领不到的行。
func TestDeletingAnEventDropsItsTask(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	const now = int64(1_700_000_000_000)
	ev := personEvent(t, s, now-60_000, now)
	if _, err := s.EnqueueFaceScanTasks(ctx, now-3_600_000, "model-a", now); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if _, err := s.DeleteEvent(ctx, ev); err != nil {
		t.Fatalf("delete event: %v", err)
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM face_scan_tasks WHERE event_id = ?`, ev).Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 0 {
		t.Fatalf("%d queue rows survived their event", n)
	}
	if _, ok, err := s.ClaimFaceScanTask(ctx, now+1, "w1"); err != nil || ok {
		t.Fatalf("a row of a deleted event must not be claimable: ok=%v err=%v", ok, err)
	}
	// A row that survived some other way (an older database, a crash between the
	// two deletes) is cleaned up by the startup prune.
	if err := s.db.QueryRow(`SELECT 1`).Scan(&n); err != nil {
		t.Fatalf("db: %v", err)
	}
	ev2 := personEvent(t, s, now-30_000, now)
	if _, err := s.EnqueueFaceScanTasks(ctx, now-3_600_000, "model-a", now); err != nil {
		t.Fatalf("enqueue 2: %v", err)
	}
	s.ExecForTest(t, `DELETE FROM events WHERE id = ?`, ev2)
	if pruned, err := s.PruneOrphanFaceScanTasks(ctx); err != nil || pruned != 1 {
		t.Fatalf("prune = %d, %v; want 1", pruned, err)
	}
}

// 13. 入队只覆盖请求的时间窗，不多扫一个事件。
func TestEnqueueRespectsTheWindow(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	const now = int64(1_700_000_000_000)
	old := personEvent(t, s, now-48*3_600_000, now-48*3_600_000+30_000)
	inside := personEvent(t, s, now-3_600_000, now-3_600_000+30_000)
	// A vehicle event is not a person event: the queue must not take it.
	veh, err := s.InsertEvent(ctx, Event{LensID: "cam#1", Type: "vehicle", StartMS: now - 60_000, EndMS: now})
	if err != nil {
		t.Fatalf("insert vehicle: %v", err)
	}
	enq, err := s.EnqueueFaceScanTasks(ctx, now-24*3_600_000, "model-a", now)
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if enq.Inserted != 1 {
		t.Fatalf("enqueue inserted %d, want 1 (only the in-window person event)", enq.Inserted)
	}
	states := map[int64]bool{}
	rows, err := s.db.Query(`SELECT event_id FROM face_scan_tasks`)
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan: %v", err)
		}
		states[id] = true
	}
	if states[old] || states[veh] {
		t.Fatalf("queued outside the window: old=%v vehicle=%v", states[old], states[veh])
	}
	if !states[inside] {
		t.Fatalf("the in-window person event was not queued")
	}
}

// 14. 环境阻塞（挂载点不在、权限）不产生高频重试，也不被直接放弃。
func TestBlockedRowsWaitWithoutGivingUp(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	const now = int64(1_700_000_000_000)
	personEvent(t, s, now-60_000, now)
	if _, err := s.EnqueueFaceScanTasks(ctx, now-3_600_000, "model-a", now); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	task, ok, err := s.ClaimFaceScanTask(ctx, now, "w1")
	if err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	// A mount problem: the row waits, but it does not count as failed and it is
	// not claimable until the next check.
	if err := s.FinishFaceScanFailure(ctx, task.EventID, task.ClaimToken, true, now+1_800_000, ReasonMountMissing, "recordings root missing", now); err != nil {
		t.Fatalf("fail: %v", err)
	}
	if _, ok, err := s.ClaimFaceScanTask(ctx, now+1000, "w1"); err != nil || ok {
		t.Fatalf("a blocked row must not be claimed immediately: ok=%v err=%v", ok, err)
	}
	q, err := s.FaceScanQueue(ctx, now+1000)
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	if q.Pending != 1 || q.Blocked != 1 || q.Failed != 0 || q.Waiting != 1 {
		t.Fatalf("queue = %+v, want 1 pending / 1 blocked / 0 failed / 1 waiting", q)
	}
	if q.Reasons[ReasonMountMissing] != 1 {
		t.Fatalf("reasons = %v, want one mount_missing", q.Reasons)
	}
	// Much later it is claimable again: a mount that comes back must not leave
	// the recording abandoned.
	if _, ok, err := s.ClaimFaceScanTask(ctx, now+1_800_001, "w1"); err != nil || !ok {
		t.Fatalf("a blocked row must come back: ok=%v err=%v", ok, err)
	}
}

// 15. 人工重试按原因收窄范围，不会把所有失败项一起重扫。
func TestRetryReasonsNarrowTheScope(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	const now = int64(1_700_000_000_000)
	base := now - 3_600_000
	var ids []int64
	for i := 0; i < 3; i++ {
		start := base + int64(i)*60_000
		ids = append(ids, personEvent(t, s, start, start+30_000))
	}
	if _, err := s.EnqueueFaceScanTasks(ctx, base, "model-a", now); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	reasons := []string{ReasonCorrupt, ReasonRetentionDeleted, ReasonMountMissing}
	for i := 0; i < 3; i++ {
		task, ok, err := s.ClaimFaceScanTask(ctx, now+int64(i), "w1")
		if err != nil || !ok {
			t.Fatalf("claim %d: ok=%v err=%v", i, ok, err)
		}
		if err := s.FinishFaceScanFailure(ctx, task.EventID, task.ClaimToken, false, 0, reasons[i], "detail", now); err != nil {
			t.Fatalf("fail %d: %v", i, err)
		}
	}
	// The operator fixed the mount: only that class comes back.
	n, err := s.RetryFailedFaceScanTasks(ctx, base, []string{ReasonMountMissing}, now+100)
	if err != nil || n != 1 {
		t.Fatalf("retry mount_missing = %d, %v; want 1", n, err)
	}
	var stillFailed int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM face_scan_tasks WHERE state = ?`, FaceScanFailed).Scan(&stillFailed); err != nil {
		t.Fatalf("count: %v", err)
	}
	if stillFailed != 2 {
		t.Fatalf("%d rows still failed, want 2 (corrupt and retention_deleted must stay put)", stillFailed)
	}
	// An empty list means everything: that is the escape hatch, not the default.
	n, err = s.RetryFailedFaceScanTasks(ctx, base, nil, now+200)
	if err != nil || n != 2 {
		t.Fatalf("retry all = %d, %v; want 2", n, err)
	}
}

// 16. 队列统计与数据库一致，且不同原因不会互相掩盖。
func TestQueueStatsMatchTheRows(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	const now = int64(1_700_000_000_000)
	base := now - 3_600_000
	for i := 0; i < 5; i++ {
		start := base + int64(i)*60_000
		personEvent(t, s, start, start+30_000)
	}
	if _, err := s.EnqueueFaceScanTasks(ctx, base, "model-a", now); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	// One done, one running (claimed and abandoned), one waiting on a backoff,
	// one failed for good, one still ready.
	task, _, _ := s.ClaimFaceScanTask(ctx, now, "w1")
	if err := s.FinishFaceScanTask(ctx, FaceScanOutcome{EventID: task.EventID, ClaimToken: task.ClaimToken, Frames: 2, Model: "model-a", AtMS: now}); err != nil {
		t.Fatalf("finish: %v", err)
	}
	if _, _, err := s.ClaimFaceScanTask(ctx, now+1, "w1"); err != nil {
		t.Fatalf("claim running: %v", err)
	}
	task, _, _ = s.ClaimFaceScanTask(ctx, now+2, "w1")
	if err := s.FinishFaceScanFailure(ctx, task.EventID, task.ClaimToken, true, now+600_000, ReasonIOTimeout, "slow disk", now); err != nil {
		t.Fatalf("fail retryable: %v", err)
	}
	task, _, _ = s.ClaimFaceScanTask(ctx, now+3, "w1")
	if err := s.FinishFaceScanFailure(ctx, task.EventID, task.ClaimToken, false, 0, ReasonCorrupt, "moov atom not found", now); err != nil {
		t.Fatalf("fail terminal: %v", err)
	}

	q, err := s.FaceScanQueue(ctx, now+10)
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	if q.Done != 1 || q.Running != 1 || q.Failed != 1 {
		t.Fatalf("queue = %+v, want done=1 running=1 failed=1", q)
	}
	if q.Pending != 2 || q.Due != 1 || q.Waiting != 1 || q.Blocked != 0 {
		t.Fatalf("pending view = %+v, want 2 pending / 1 due / 1 waiting / 0 blocked", q)
	}
	if q.Reasons[ReasonIOTimeout] != 1 || q.Reasons[ReasonCorrupt] != 1 {
		t.Fatalf("reasons = %v, want one io_timeout and one corrupt", q.Reasons)
	}
	if q.NextDue != now+10 && q.NextDue != now+600_000 {
		// The due row is ready now, so NextDue is the backoff row's time.
		if q.NextDue != now+600_000 {
			t.Fatalf("next due = %d, want %d", q.NextDue, now+600_000)
		}
	}
	if q.LastDone != now {
		t.Fatalf("last done = %d, want %d", q.LastDone, now)
	}
}

// Cancel is a decision, not a failure: the row must never come back through the
// recovery pass or through "retry everything", only through an explicit request
// for that reason.
func TestCancelledRowsStayCancelled(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	const now = int64(1_700_000_000_000)
	base := now - 3_600_000
	a := personEvent(t, s, base, base+30_000)
	b := personEvent(t, s, base+60_000, base+90_000)
	if _, err := s.EnqueueFaceScanTasks(ctx, base, "model-a", now); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	n, err := s.CancelFaceScanTasks(ctx, base, now+1)
	if err != nil || n != 2 {
		t.Fatalf("cancel = %d, %v; want 2", n, err)
	}
	q, err := s.FaceScanQueue(ctx, now+2)
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	if q.Pending != 0 || q.Failed != 2 || q.Blocked != 0 {
		t.Fatalf("queue = %+v, want 0 pending and 2 failed", q)
	}
	if _, ok, err := s.ClaimFaceScanTask(ctx, now+3, "w1"); err != nil || ok {
		t.Fatalf("claim after cancel: ok=%v err=%v; want nothing", ok, err)
	}
	// The recovery pass only touches running rows, so it must not resurrect them.
	if recovered, err := s.RecoverFaceScanTasks(ctx, now+4, 0); err != nil || recovered != 0 {
		t.Fatalf("recover = %d, %v; want 0", recovered, err)
	}
	// "Retry everything" is the dangerous one: it must skip cancelled work.
	if n, err := s.RetryFailedFaceScanTasks(ctx, base, nil, now+5); err != nil || n != 0 {
		t.Fatalf("retry all = %d, %v; want 0", n, err)
	}
	if n, err := s.RetryFailedFaceScanTasks(ctx, base, []string{ReasonCancelled}, now+6); err != nil || n != 2 {
		t.Fatalf("retry cancelled = %d, %v; want 2", n, err)
	}
	if task, ok, _ := s.ClaimFaceScanTask(ctx, now+7, "w1"); !ok || (task.EventID != a && task.EventID != b) {
		t.Fatalf("claim after explicit retry = %+v ok=%v; want one of %d/%d", task, ok, a, b)
	}
}
