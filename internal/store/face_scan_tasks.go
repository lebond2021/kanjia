package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
)

// Face scan queue states.
//
// The pass used to keep its progress in events.face_scan_ms, written before the
// frames were even sampled: a failed seek still burned the event for good, and
// a killed process left no trace at all. A queue separates "claimed" from
// "finished", which is what makes a transient ffmpeg error retryable and a
// deleted recording terminal.
const (
	FaceScanPending = "pending" // waiting, or waiting for a retry
	FaceScanRunning = "running" // claimed by a pass
	FaceScanDone    = "done"    // looked at, verdict recorded
	FaceScanFailed  = "failed"  // gave up: the media is gone or unreadable
)

// BackfillKeepQuality is the crop quality an event needs before a rescan leaves
// it alone. The queue's enqueue statement decides "already done" from it and the
// runtime uses the same number to decide which old crops a rescan may replace,
// so the two cannot drift apart.
const BackfillKeepQuality = 0.5

// Failure reason codes. They are stored in face_scan_tasks.last_reason so the
// queue can answer "why are 40 events waiting" without parsing ffmpeg output,
// and so the retry policy can be decided from a code instead of a substring.
//
// The seven classes the audit asked for map onto these codes:
//
//	1 storage mount unavailable      -> ReasonMountMissing
//	2 segment not committed yet      -> ReasonSegmentPending
//	3 permission / runtime dependency-> ReasonPermission
//	4 short read / network hiccup    -> ReasonIOTimeout
//	5 deleted by the retention policy-> ReasonRetentionDeleted
//	6 confirmed file corruption      -> ReasonCorrupt
//	7 the operator cancelled it      -> ReasonCancelled (never stored as a failure)
const (
	ReasonMountMissing     = "mount_missing"
	ReasonSegmentPending   = "segment_pending"
	ReasonPermission       = "permission"
	ReasonIOTimeout        = "io_timeout"
	ReasonRetentionDeleted = "retention_deleted"
	ReasonCorrupt          = "corrupt"
	ReasonCancelled        = "cancelled"
	ReasonInterrupted      = "interrupted" // lease expired, process died mid-event
	ReasonNoFrame          = "no_frame"    // sampling produced nothing, cause unknown
	ReasonEventDeleted     = "event_deleted"
	ReasonStoreFailed      = "store_failed" // candidate insert / verdict write failed
	ReasonUnknown          = "unknown"
)

// ReasonBlocked reports whether a reason describes an environment problem the
// operator has to fix (a missing mount, a permission) rather than bad media.
// Blocked rows are counted apart in the queue stats: they are the ones that need
// a human, and retrying them on a timer only burns seeks.
func ReasonBlocked(reason string) bool {
	return reason == ReasonMountMissing || reason == ReasonPermission
}

// ErrNoFaceScanTask means the queue has nothing ready right now. It is not an
// error condition: an empty queue is how a pass knows it is finished.
var ErrNoFaceScanTask = errors.New("store: no face scan task ready")

// ErrFaceScanClaimLost means the row was taken over (lease expired, or another
// process recovered it) before this executor wrote its verdict. The caller must
// drop the result: writing it would overwrite newer work.
var ErrFaceScanClaimLost = errors.New("store: face scan claim lost")

// FaceScanTask is one queued event.
type FaceScanTask struct {
	EventID    int64
	LensID     string
	StartMS    int64
	State      string
	Attempts   int
	NextTryMS  int64
	ClaimedMS  int64
	ClaimBy    string
	ClaimToken string
	Model      string
	Reason     string
	LastError  string
	Frames     int
	Faces      int
	Stored     int
	CreatedAt  int64
}

// FaceScanEnqueue reports the state of the window after one enqueue pass.
// Inserted is what this pass added; the other three describe the window, which
// is what the settings panel shows: "12 done, 3 waiting, 1 given up".
type FaceScanEnqueue struct {
	Inserted int64
	Done     int64
	Pending  int64
	Failed   int64
}

// FaceScanOutcome is the verdict written back after a successful look.
type FaceScanOutcome struct {
	EventID    int64
	ClaimToken string
	Frames     int
	Faces      int
	Stored     int
	Model      string
	Note       string
	AtMS       int64
}

// FaceScanQueueStats is the operator view of the queue. Counts are cheap
// aggregates over one small table; nothing here is per-event or per-lens, so it
// is safe to expose as a metric or a panel without high-cardinality labels.
type FaceScanQueueStats struct {
	Pending  int            `json:"pending"`
	Running  int            `json:"running"`
	Done     int            `json:"done"`
	Failed   int            `json:"failed"`
	Due      int            `json:"due"`     // pending and ready now
	Waiting  int            `json:"waiting"` // pending and waiting for its backoff to expire
	Blocked  int            `json:"blocked"` // pending with an environment reason
	NextDue  int64          `json:"next_due_ms"`
	Reasons  map[string]int `json:"reasons,omitempty"`
	LastDone int64          `json:"last_done_ms"`
}

// EnqueueFaceScanTasks seeds the queue from events inside the window. One
// statement, idempotent, so a pass can run it every time without duplicating
// work.
//
// The state CASE is also the migration rule for databases that predate the
// queue:
//   - an event with a decent crop, or one that already carries a verdict, is
//     finished and never looked at again;
//   - an event that only carries the old "attempted" marker is queued once
//     more, because that marker is exactly the case the old pass got wrong.
//
// attempts is the number of executions started, so a freshly queued row is 0.
// The old version seeded 1 for previously-attempted events and then incremented
// on claim, which silently cost those events one retry.
func (s *Store) EnqueueFaceScanTasks(ctx context.Context, fromMS int64, model string, atMS int64) (FaceScanEnqueue, error) {
	var out FaceScanEnqueue
	if atMS <= 0 {
		atMS = nowMS()
	}
	res, err := s.exec(ctx, `
		INSERT OR IGNORE INTO face_scan_tasks(event_id, lens_id, start_ms, state, attempts, next_try_ms, model, created_at)
		SELECT e.id, e.lens_id, e.start_ms,
		       CASE WHEN EXISTS (SELECT 1 FROM face_candidates fc
		                          WHERE fc.event_id = e.id AND fc.quality >= ?) THEN ?
		            WHEN e.face_scan_ms > 0 AND e.face_status <> '' THEN ?
		            ELSE ? END,
		       0, ?, ?, ?
		  FROM events e
		 WHERE e.type = 'person'
		   AND e.end_ms >= ?
		   AND NOT EXISTS (SELECT 1 FROM face_scan_tasks t WHERE t.event_id = e.id)`,
		BackfillKeepQuality, FaceScanDone, FaceScanDone, FaceScanPending,
		atMS, model, atMS, fromMS)
	if err != nil {
		return out, fmt.Errorf("store: enqueue face scan: %w", err)
	}
	out.Inserted, _ = res.RowsAffected()

	// Report the window, not just this batch: the caller shows "N done, M
	// waiting" so the operator can tell "nothing to do" from "nothing left".
	// A failed row is neither: it is the one an operator may want to requeue.
	var done, pending, failed int64
	if err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(state = ?), 0),
		        COALESCE(SUM(state IN (?, ?)), 0),
		        COALESCE(SUM(state = ?), 0)
		   FROM face_scan_tasks WHERE start_ms >= ?`,
		FaceScanDone, FaceScanPending, FaceScanRunning, FaceScanFailed, fromMS).
		Scan(&done, &pending, &failed); err != nil {
		return out, fmt.Errorf("store: count face scan queue: %w", err)
	}
	out.Done = done
	out.Pending = pending
	out.Failed = failed
	return out, nil
}

// claimReadySQL is the claim query. Two things about it are deliberate:
//
//   - the ORDER BY matches idx_face_scan_tasks_state_due(state, next_try_ms,
//     event_id), so the index supplies both the equality and the order and the
//     LIMIT 1 stops after one row. The earlier shape (state equality + separate
//     order index) made SQLite read every pending row and sort it with a temp
//     B-tree: 14.6 ms per claim at 100k rows, which on a NAS is a stalled worker.
//   - state stays a bound parameter; the composite index does not depend on
//     proving a predicate, so there is no reason to inline the value.
var claimReadySQL = `SELECT event_id, lens_id, start_ms, state, attempts, next_try_ms, claimed_ms,
			        claim_by, claim_token, model, last_reason, last_error, frames, faces, stored, created_at
			   FROM face_scan_tasks
			  WHERE state = ? AND next_try_ms <= ?
			  ORDER BY next_try_ms ASC, event_id ASC
			  LIMIT 1`

// ClaimFaceScanTask atomically takes the oldest ready task and marks it running.
// Both statements run in one transaction, so two passes cannot claim the same
// event even when they start at the same moment.
//
// The order is by next_try_ms, not by start_ms: ordering by event time meant a
// queue that kept receiving new events never reached the older ones. A retry
// carries a future next_try_ms and therefore sorts behind everything that is
// ready now, which is what "wait your turn" should mean.
func (s *Store) ClaimFaceScanTask(ctx context.Context, atMS int64, by string) (FaceScanTask, bool, error) {
	if atMS <= 0 {
		atMS = nowMS()
	}
	var task FaceScanTask
	var found bool
	err := s.writeTx(ctx, "claim face scan", func(tx *sql.Tx) error {
		task, found = FaceScanTask{}, false
		row := tx.QueryRowContext(ctx, claimReadySQL, FaceScanPending, atMS)
		t, err := scanFaceScanTask(row)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNoFaceScanTask
		}
		if err != nil {
			return err
		}
		token := newClaimToken()
		res, err := tx.ExecContext(ctx,
			`UPDATE face_scan_tasks
			    SET state = ?, attempts = attempts + 1, claimed_ms = ?, claim_by = ?, claim_token = ?, next_try_ms = 0
			  WHERE event_id = ? AND state = ?`,
			FaceScanRunning, atMS, by, token, t.EventID, FaceScanPending)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			// Another pass won the race between our SELECT and UPDATE. Report
			// an empty hand; the caller simply asks again.
			return ErrNoFaceScanTask
		}
		t.State = FaceScanRunning
		t.Attempts++
		t.ClaimedMS = atMS
		t.ClaimBy = by
		t.ClaimToken = token
		t.NextTryMS = 0
		task = t
		found = true
		return nil
	})
	if errors.Is(err, ErrNoFaceScanTask) {
		return FaceScanTask{}, false, nil
	}
	if err != nil {
		return FaceScanTask{}, false, fmt.Errorf("store: claim face scan: %w", err)
	}
	return task, found, nil
}

// ReleaseFaceScanTask gives a claim back without spending a retry. A cancelled
// request is not a verdict about the media, so the attempt counter goes back
// down and the event is ready immediately.
//
// The token is checked: a pass whose lease expired must not release a row that
// another pass is now working on.
func (s *Store) ReleaseFaceScanTask(ctx context.Context, eventID int64, token string, atMS int64) error {
	if atMS <= 0 {
		atMS = nowMS()
	}
	res, err := s.exec(ctx,
		`UPDATE face_scan_tasks
		    SET state = ?, attempts = MAX(attempts - 1, 0), claimed_ms = 0, claim_by = '', claim_token = '', next_try_ms = ?
		  WHERE event_id = ? AND state = ? AND claim_token = ?`,
		FaceScanPending, atMS, eventID, FaceScanRunning, token)
	if err != nil {
		return fmt.Errorf("store: release face scan: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrFaceScanClaimLost
	}
	return nil
}

// FinishFaceScanTask records a completed look. A look that found no face is a
// finished result, not a failure: it must not be retried.
func (s *Store) FinishFaceScanTask(ctx context.Context, o FaceScanOutcome) error {
	at := o.AtMS
	if at <= 0 {
		at = nowMS()
	}
	res, err := s.exec(ctx,
		`UPDATE face_scan_tasks
		    SET state = ?, finished_ms = ?, frames = ?, faces = ?, stored = ?,
		        last_reason = '', last_error = ?, model = ?, next_try_ms = 0, claimed_ms = 0, claim_by = '', claim_token = ''
		  WHERE event_id = ? AND claim_token = ?`,
		FaceScanDone, at, o.Frames, o.Faces, o.Stored, clipNote(o.Note), o.Model, o.EventID, o.ClaimToken)
	if err != nil {
		return fmt.Errorf("store: finish face scan: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrFaceScanClaimLost
	}
	return nil
}

// FinishFaceScanFailure records a failure and decides whether it is worth
// retrying. retry=false is the terminal state for media that is gone.
//
// reason is one of the Reason* codes; detail is the ffmpeg text, clipped. Both
// are kept because they answer different questions: the code drives the retry
// policy and the stats, the text tells the operator what actually happened.
func (s *Store) FinishFaceScanFailure(ctx context.Context, eventID int64, token string, retry bool, nextTryMS int64, reason, detail string, atMS int64) error {
	if atMS <= 0 {
		atMS = nowMS()
	}
	state, finished := FaceScanFailed, atMS
	if retry {
		state, finished = FaceScanPending, 0
		if nextTryMS <= 0 {
			nextTryMS = atMS
		}
	}
	res, err := s.exec(ctx,
		`UPDATE face_scan_tasks
		    SET state = ?, next_try_ms = ?, last_reason = ?, last_error = ?, finished_ms = ?,
		        claimed_ms = 0, claim_by = '', claim_token = ''
		  WHERE event_id = ? AND claim_token = ?`,
		state, nextTryMS, reason, clipNote(detail), finished, eventID, token)
	if err != nil {
		return fmt.Errorf("store: fail face scan: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrFaceScanClaimLost
	}
	return nil
}

// RecoverFaceScanTasks returns claims older than the lease to the queue. This is
// what turns "the service restarted mid-event" into a retry instead of a lost
// event; without it a kill -9 leaves a row stuck in running forever.
//
// The claim token is cleared, which is the whole protection: whoever was holding
// the old token can no longer write a verdict, so a slow executor cannot
// overwrite the result of the pass that replaced it.
func (s *Store) RecoverFaceScanTasks(ctx context.Context, atMS, leaseMS int64) (int64, error) {
	if atMS <= 0 {
		atMS = nowMS()
	}
	if leaseMS <= 0 {
		leaseMS = 600000
	}
	res, err := s.exec(ctx,
		`UPDATE face_scan_tasks
		    SET state = ?, claimed_ms = 0, claim_by = '', claim_token = '', next_try_ms = ?,
		        last_reason = ?, last_error = ?
		  WHERE state = ? AND claimed_ms > 0 AND claimed_ms <= ?`,
		FaceScanPending, atMS, ReasonInterrupted, "回扫进程中断，重新排队", FaceScanRunning, atMS-leaseMS)
	if err != nil {
		return 0, fmt.Errorf("store: recover face scan: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// NextFaceScanDueMS reports when the next pending task becomes ready. ok=false
// means the queue is empty, which is the worker's signal to sleep until someone
// enqueues rather than poll.
func (s *Store) NextFaceScanDueMS(ctx context.Context) (int64, bool, error) {
	var next sql.NullInt64
	if err := s.db.QueryRowContext(ctx,
		`SELECT MIN(next_try_ms) FROM face_scan_tasks WHERE state = ?`, FaceScanPending).Scan(&next); err != nil {
		return 0, false, fmt.Errorf("store: next face scan due: %w", err)
	}
	if !next.Valid {
		return 0, false, nil
	}
	return next.Int64, true, nil
}

// RequeueFaceScanTasksForModel queues the window again after the recognizer
// changed, because vectors from two models are not comparable. Rows written
// before the queue existed carry an empty model and are left alone: a fresh
// upgrade must not rescan the whole library.
func (s *Store) RequeueFaceScanTasksForModel(ctx context.Context, model string, atMS int64) (int64, error) {
	if model == "" {
		return 0, nil
	}
	if atMS <= 0 {
		atMS = nowMS()
	}
	res, err := s.exec(ctx,
		`UPDATE face_scan_tasks
		    SET state = ?, attempts = 0, next_try_ms = ?, finished_ms = 0, last_reason = '', last_error = ''
		  WHERE state IN (?, ?) AND model <> '' AND model <> ?`,
		FaceScanPending, atMS, FaceScanDone, FaceScanFailed, model)
	if err != nil {
		return 0, fmt.Errorf("store: requeue face scan for model: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// RetryFailedFaceScanTasks puts terminally failed events back in the queue for
// the given window. It is the manual escape hatch for "I fixed the mount, try
// those again" without touching the database by hand.
//
// reasons narrows the scope: the operator who fixed a mount should requeue the
// mount failures, not the recordings the retention policy deleted. An empty list
// means every failed row, which is what the old button did.
func (s *Store) RetryFailedFaceScanTasks(ctx context.Context, fromMS int64, reasons []string, atMS int64) (int64, error) {
	if atMS <= 0 {
		atMS = nowMS()
	}
	q := `UPDATE face_scan_tasks
	         SET state = ?, attempts = 0, next_try_ms = ?, finished_ms = 0, last_reason = '', last_error = ''
	       WHERE state = ? AND start_ms >= ?`
	args := []any{FaceScanPending, atMS, FaceScanFailed, fromMS}
	if len(reasons) > 0 {
		q += ` AND last_reason IN (` + placeholders(len(reasons)) + `)`
		for _, r := range reasons {
			args = append(args, r)
		}
	} else {
		// A row the user cancelled must stay cancelled until they ask for it by
		// name. Otherwise "retry everything" silently undoes an explicit decision.
		q += ` AND last_reason <> ?`
		args = append(args, ReasonCancelled)
	}
	res, err := s.exec(ctx, q, args...)
	if err != nil {
		return 0, fmt.Errorf("store: retry failed face scan: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// CancelFaceScanTasks marks waiting work as cancelled, which is a decision, not
// a failure: the row keeps its reason so the operator can see what was skipped,
// it is never picked up by the claimer, and the recovery pass (which only looks
// at running rows with an expired lease) cannot revive it. Running work is left
// alone on purpose — the executor holds a claim token and its commit would be
// rejected mid-flight; pause first, then cancel.
func (s *Store) CancelFaceScanTasks(ctx context.Context, fromMS int64, atMS int64) (int64, error) {
	if atMS <= 0 {
		atMS = nowMS()
	}
	res, err := s.exec(ctx, `UPDATE face_scan_tasks
	         SET state = ?, claim_token = '', last_reason = ?, next_try_ms = 0, finished_ms = ?
	       WHERE state = ? AND start_ms >= ?`,
		FaceScanFailed, ReasonCancelled, atMS, FaceScanPending, fromMS)
	if err != nil {
		return 0, fmt.Errorf("store: cancel face scan: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// DeleteFaceScanTaskForEvent drops the queue row of a deleted event. Without it
// the queue keeps a row that can never be claimed (the event read fails) and the
// "waiting" counter lies to the operator.
func (s *Store) DeleteFaceScanTaskForEvent(ctx context.Context, eventID int64) error {
	if _, err := s.exec(ctx, `DELETE FROM face_scan_tasks WHERE event_id = ?`, eventID); err != nil {
		return fmt.Errorf("store: delete face scan task: %w", err)
	}
	return nil
}

// PruneOrphanFaceScanTasks removes queue rows whose event no longer exists. It
// runs at startup: retention deletes events in bulk, and the queue must not keep
// rows nobody can ever finish.
func (s *Store) PruneOrphanFaceScanTasks(ctx context.Context) (int64, error) {
	res, err := s.exec(ctx,
		`DELETE FROM face_scan_tasks
		  WHERE NOT EXISTS (SELECT 1 FROM events e WHERE e.id = face_scan_tasks.event_id)`)
	if err != nil {
		return 0, fmt.Errorf("store: prune face scan tasks: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// FaceScanTaskStats counts the queue by state, for the settings panel and the
// audit report.
func (s *Store) FaceScanTaskStats(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT state, COUNT(*) FROM face_scan_tasks GROUP BY state`)
	if err != nil {
		return nil, fmt.Errorf("store: face scan stats: %w", err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return nil, fmt.Errorf("store: scan face scan stats: %w", err)
		}
		out[k] = n
	}
	return out, rows.Err()
}

// FaceScanQueue is the operator view: what is waiting, what is blocked on the
// environment, why the failed rows failed, and when the next retry is due.
func (s *Store) FaceScanQueue(ctx context.Context, atMS int64) (FaceScanQueueStats, error) {
	var out FaceScanQueueStats
	if atMS <= 0 {
		atMS = nowMS()
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT state,
		        COALESCE(SUM(CASE WHEN state = ? AND next_try_ms <= ? THEN 1 ELSE 0 END), 0),
		        COALESCE(SUM(CASE WHEN state = ? AND next_try_ms > ? THEN 1 ELSE 0 END), 0),
		        COALESCE(SUM(CASE WHEN state = ? AND last_reason IN (?, ?) THEN 1 ELSE 0 END), 0),
		        COUNT(*)
		   FROM face_scan_tasks GROUP BY state`,
		FaceScanPending, atMS, FaceScanPending, atMS,
		FaceScanPending, ReasonMountMissing, ReasonPermission)
	if err != nil {
		return out, fmt.Errorf("store: face scan queue: %w", err)
	}
	for rows.Next() {
		var state string
		var due, waiting, blocked, n int
		if err := rows.Scan(&state, &due, &waiting, &blocked, &n); err != nil {
			rows.Close()
			return out, fmt.Errorf("store: scan face scan queue: %w", err)
		}
		switch state {
		case FaceScanPending:
			out.Pending = n
			out.Due = due
			out.Waiting = waiting
			out.Blocked = blocked
		case FaceScanRunning:
			out.Running = n
		case FaceScanDone:
			out.Done = n
		case FaceScanFailed:
			out.Failed = n
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return out, err
	}
	rows.Close()

	// NextDue is the earliest row that is still waiting, not the earliest row
	// overall: a row that is due right now is the worker's problem, and reporting
	// its timestamp as "next" would tell the operator the queue is stuck in the
	// past. Zero means nothing is waiting.
	if err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(MIN(CASE WHEN next_try_ms > ? THEN next_try_ms END), 0)
		   FROM face_scan_tasks WHERE state = ?`, atMS, FaceScanPending).Scan(&out.NextDue); err != nil {
		return out, fmt.Errorf("store: face scan next due: %w", err)
	}
	if err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(finished_ms), 0) FROM face_scan_tasks WHERE state = ?`, FaceScanDone).
		Scan(&out.LastDone); err != nil {
		return out, fmt.Errorf("store: face scan last done: %w", err)
	}
	// Reasons for the rows that are still open. Bounded by the number of distinct
	// codes, never by event id, so this stays a usable metric label set.
	out.Reasons = map[string]int{}
	rrows, err := s.db.QueryContext(ctx,
		`SELECT last_reason, COUNT(*) FROM face_scan_tasks
		  WHERE state IN (?, ?) AND last_reason <> '' GROUP BY last_reason`,
		FaceScanPending, FaceScanFailed)
	if err != nil {
		return out, fmt.Errorf("store: face scan reasons: %w", err)
	}
	defer rrows.Close()
	for rrows.Next() {
		var r string
		var n int
		if err := rrows.Scan(&r, &n); err != nil {
			return out, fmt.Errorf("store: scan face scan reasons: %w", err)
		}
		out.Reasons[r] = n
	}
	return out, rrows.Err()
}

func scanFaceScanTask(row *sql.Row) (FaceScanTask, error) {
	var t FaceScanTask
	err := row.Scan(&t.EventID, &t.LensID, &t.StartMS, &t.State, &t.Attempts, &t.NextTryMS,
		&t.ClaimedMS, &t.ClaimBy, &t.ClaimToken, &t.Model, &t.Reason, &t.LastError,
		&t.Frames, &t.Faces, &t.Stored, &t.CreatedAt)
	return t, err
}

// newClaimToken identifies one execution. It is compared on write, so a pass
// whose lease expired cannot finish a row that has since been re-claimed.
func newClaimToken() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand does not fail on any platform we ship; a timestamp keeps
		// the token unique enough to not block the queue if it somehow does.
		return fmt.Sprintf("t%d", nowMS())
	}
	return hex.EncodeToString(b[:])
}

// clipNote keeps last_error readable in the database and in the UI: ffmpeg can
// hand back a page of stderr and the column does not need to keep it.
func clipNote(s string) string {
	const max = 300
	if len(s) <= max {
		return s
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}
