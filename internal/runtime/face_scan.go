package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"

	"kanjia/internal/ai"
	"kanjia/internal/face"
	"kanjia/internal/store"
)

// NativeScanResult is what one backfill pass did. It is reported instead of
// logged because the operator clicks a button and wants the numbers.
//
// The counts are deliberately split: Scanned means "frames were decoded and
// looked at", Done means "the queue now holds a verdict for this event", and
// Failed/Permanent separate "try again later" from "this recording is gone".
// The old pass reported one number for all of them, which is how a failure
// looked like a success.
type NativeScanResult struct {
	Hours     int `json:"hours"`
	Queued    int `json:"queued"`
	Scanned   int `json:"scanned"`
	Frames    int `json:"frames"`
	Faces     int `json:"faces"`
	Stored    int `json:"stored"`
	Merged    int `json:"merged"`
	Rejected  int `json:"rejected"`
	Skipped   int `json:"skipped"`
	Failed    int `json:"failed"`
	Permanent int `json:"permanent"`
	Blocked   int `json:"blocked"`
	Cancelled int `json:"cancelled"`
	Done      int `json:"done"`
	Pending   int `json:"pending"`
	// QueueFailed is the number of events of the window the queue has already
	// given up on. It is reported apart from Failed: those were retried in this
	// pass, these need the operator to fix something and press 重试失败项.
	QueueFailed int `json:"queue_failed"`
	// Reququeued is how many terminally failed rows the retry entry point put
	// back. It is 0 for a normal pass.
	Requeued int64 `json:"requeued"`
}

// scanBounds keeps a backfill pass to something that finishes: each event costs
// one ffmpeg seek into a recording, so an unbounded window would hold the
// request open for hours.
//
// backfillKeepQuality is the bar a crop must clear before its event counts as
// done. Below it the event is scanned again: the first version of this pass
// measured faces on the event thumbnail, and a 31 px crop there can score 0.4
// while the recording holds a 62 px face worth keeping. It lives in the store
// package because the queue's enqueue statement decides "already done" from the
// same number.
const backfillKeepQuality = store.BackfillKeepQuality

const (
	// scanLeaseMS is how long a claim is honoured. A pass that dies without
	// saying anything (kill -9, container restart) leaves its claim behind;
	// after the lease the next pass takes it back instead of leaving the event
	// stuck in running forever.
	scanLeaseMS = int64(10 * time.Minute / time.Millisecond)
	// scanMaxAttempts counts executions, not retries: one first try plus three
	// retries. The old code used it as a retry count while indexing a
	// three-entry backoff from the attempt number, so the 1 h step could never
	// be reached — the row went terminal on the third claim, after 2 m and 15 m.
	scanMaxAttempts = 4
	// scanBlockedBackoff is the retry interval when the environment is the
	// problem (unmounted volume, permission). It is long because a human has to
	// act, and it never runs out: abandoning a recording because a mount was
	// down for an hour is exactly the failure this round is about.
	scanBlockedBackoff = 30 * time.Minute
)

// scanBackoff spreads retries out: an immediately retried event hits the same
// broken condition and burns its attempts in one pass. Indexed by the attempt
// number that just failed, so entry 0 is the wait after the first failure.
var scanBackoff = [scanMaxAttempts - 1]time.Duration{2 * time.Minute, 15 * time.Minute, time.Hour}

// ErrFaceScanBusy is returned when a pass is already running. Two passes would
// not corrupt anything (the queue makes claims exclusive) but they would put two
// decoders against the live recorder.
var ErrFaceScanBusy = errors.New("上一次回扫还没有结束")

func scanBounds(hours, limit int) (int, int) {
	if hours <= 0 {
		hours = 24
	}
	if hours > 24*14 {
		hours = 24 * 14
	}
	if limit <= 0 {
		limit = 40
	}
	if limit > 200 {
		limit = 200
	}
	return hours, limit
}

// scanBackoffFor is the wait after the attempt that just failed. attempts is the
// execution number (1 = first try), so the first failure waits 2 m and the third
// waits 1 h; the fourth failure is terminal and never asks.
func scanBackoffFor(attempts int) time.Duration {
	i := attempts - 1
	if i < 0 {
		i = 0
	}
	if i >= len(scanBackoff) {
		i = len(scanBackoff) - 1
	}
	return scanBackoff[i]
}

// scanWorkerName identifies who holds a claim, so a stuck row says which process
// forgot it.
func scanWorkerName() string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "kanjia"
	}
	return fmt.Sprintf("%s:%d", host, os.Getpid())
}

// RetryableScanReasons is what 重试失败项 puts back by default: everything the
// environment or a transient read can fix. Corrupt files and recordings the
// retention policy deleted are excluded — requeueing them spends seeks on media
// that will fail identically, which is the behaviour the audit objected to.
func RetryableScanReasons() []string {
	return []string{
		store.ReasonMountMissing,
		store.ReasonPermission,
		store.ReasonSegmentPending,
		store.ReasonIOTimeout,
		store.ReasonNoFrame,
		store.ReasonStoreFailed,
		store.ReasonInterrupted,
		store.ReasonUnknown,
	}
}

// The thumbnail scan can only find what the decode kept: on this camera a
// person is 59 px tall in that frame, so every face is eight pixels and the
// detector has nothing to work with. The recordings still hold the 2560x1440
// stream, which is why this pass finds faces the old one could not.
//
// The pass is a queue consumer: enqueue the window, then claim and finish one
// event at a time. That is what makes a failed seek retryable, a killed process
// recoverable, and a finished event skippable without re-reading the newest page
// of history on every click.
//
// It is not the only consumer any more: faceWorkerLoop drains the same queue in
// the background, so closing the browser no longer stops the work. This entry
// point stays because "scan now, tell me what happened" is a different question
// from "keep going".
func (r *Runtime) ScanNativeFaces(ctx context.Context, hours, limit int) (NativeScanResult, error) {
	res := NativeScanResult{Hours: hours}
	if !r.cfg.Face.Enabled {
		return res, fmt.Errorf("人脸识别在设置里是关闭的")
	}
	// Ask "is a pass already running" before loading the recogniser: the answer
	// is cheap and the caller gets a clear reason instead of a second decoder
	// against the live recorder.
	if !r.scanMu.TryLock() {
		return res, ErrFaceScanBusy
	}
	defer r.scanMu.Unlock()
	hours, limit = scanBounds(hours, limit)
	res.Hours = hours
	eng, err := r.scanEngine()
	if err != nil {
		return res, err
	}

	now := time.Now()
	fromMS := now.Add(-time.Duration(hours) * time.Hour).UnixMilli()
	model := eng.ModelName()

	// A pass that was killed mid-event left its claim behind. Taking it back is
	// what turns "the service restarted" into a retry instead of a lost event.
	if n, err := r.st.RecoverFaceScanTasks(ctx, now.UnixMilli(), scanLeaseMS); err != nil {
		r.log.Debug("face scan: cannot recover stale claims", "err", err)
	} else if n > 0 {
		r.log.Info("face scan: reclaimed interrupted events", "tasks", n)
	}
	// Vectors from two recognisers are not comparable, so a model change
	// invalidates the verdicts. Rows written before the queue existed carry an
	// empty model and are left alone: an upgrade must not rescan the library.
	if n, err := r.st.RequeueFaceScanTasksForModel(ctx, model, now.UnixMilli()); err != nil {
		r.log.Debug("face scan: cannot requeue for the model", "err", err)
	} else if n > 0 {
		r.log.Info("face scan: recogniser changed, window queued again", "model", model, "tasks", n)
	}
	enq, err := r.st.EnqueueFaceScanTasks(ctx, fromMS, model, now.UnixMilli())
	if err != nil {
		return res, err
	}
	res.Queued = int(enq.Inserted)
	res.Skipped = int(enq.Done)
	res.Pending = int(enq.Pending)
	res.QueueFailed = int(enq.Failed)

	worker := scanWorkerName()
	for attempts := 0; attempts < limit; attempts++ {
		if ctx.Err() != nil {
			break
		}
		task, ok, err := r.st.ClaimFaceScanTask(ctx, time.Now().UnixMilli(), worker)
		if err != nil {
			return res, err
		}
		if !ok {
			break
		}
		r.runScanTask(ctx, eng, task, &res)
	}

	if _, err := r.st.PruneFaceCandidates(ctx, 500); err != nil {
		r.log.Debug("face scan: prune failed", "err", err)
	}
	// Report the queue as it stands now, not as it stood before the pass: the
	// enqueue counts include the events this pass just finished, and an operator
	// reading "还剩 12 个" wants the ones still waiting.
	if stats, err := r.st.FaceScanTaskStats(ctx); err == nil {
		res.Pending = stats[store.FaceScanPending] + stats[store.FaceScanRunning]
		res.Done = stats[store.FaceScanDone]
		res.QueueFailed = stats[store.FaceScanFailed]
	}
	r.log.Info("face scan: done", "hours", res.Hours, "queued", res.Queued,
		"scanned", res.Scanned, "frames", res.Frames, "faces", res.Faces,
		"stored", res.Stored, "merged", res.Merged, "rejected", res.Rejected,
		"skipped", res.Skipped, "failed", res.Failed, "permanent", res.Permanent,
		"blocked", res.Blocked, "cancelled", res.Cancelled, "queue_pending", res.Pending,
		"queue_done", res.Done, "queue_failed", res.QueueFailed)
	// The queue may hold rows that were waiting for this pass to end; let the
	// background consumer pick them up instead of waiting for the next click.
	r.kickFaceWorker()
	return res, nil
}

// scanOutcome is the verdict of one event. permanent and cancelled are not
// failures of the media but different reasons to stop: the first says "this will
// never work", the second says "nobody is waiting for this any more".
type scanOutcome struct {
	frames    int
	faces     int
	stored    int
	merged    int
	rejected  int
	kept      int
	named     int
	note      string
	reason    string
	blocked   bool
	permanent bool
	cancelled bool
	err       error
}

// runScanTask finishes one claim: work, then write the verdict back. The verdict
// write uses a detached context because a cancelled request must still leave the
// queue in a consistent state.
//
// Every write is checked against the claim token. If the lease expired and
// another pass took the row over, the result is dropped: writing it would
// overwrite newer work with older.
func (r *Runtime) runScanTask(ctx context.Context, eng *face.Engine, task store.FaceScanTask, res *NativeScanResult) {
	out := r.scanEventOutcome(ctx, eng, task)

	actx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	switch {
	case out.cancelled:
		// A cancelled request says nothing about the media: give the claim back
		// without spending a retry so the next pass starts here again.
		if err := r.st.ReleaseFaceScanTask(actx, task.EventID, task.ClaimToken, time.Now().UnixMilli()); err != nil {
			r.log.Debug("face scan: cannot release the claim", "event", task.EventID, "err", err)
		}
		res.Cancelled++
	case out.err != nil:
		retry, next := scanRetryPlan(task, out)
		reason := out.reason
		if reason == "" {
			reason = store.ReasonUnknown
		}
		if err := r.st.FinishFaceScanFailure(actx, task.EventID, task.ClaimToken, retry, next, reason, r.scanErrorText(out.err), time.Now().UnixMilli()); err != nil {
			if errors.Is(err, store.ErrFaceScanClaimLost) {
				r.log.Info("face scan: dropped a result of an expired claim", "event", task.EventID)
			} else {
				r.log.Debug("face scan: cannot record the failure", "event", task.EventID, "err", err)
			}
		}
		switch {
		case out.blocked && retry:
			res.Blocked++
			r.log.Info("face scan: waiting for the environment", "event", task.EventID,
				"reason", reason, "in", scanBlockedBackoff, "err", out.err)
		case retry:
			res.Failed++
			r.log.Debug("face scan: will retry", "event", task.EventID,
				"attempt", task.Attempts, "reason", reason, "in", time.Duration(next-time.Now().UnixMilli())*time.Millisecond, "err", out.err)
		default:
			res.Permanent++
			r.log.Info("face scan: giving up on the event", "event", task.EventID,
				"attempts", task.Attempts, "reason", reason, "err", out.err)
		}
	default:
		// The model is recorded with the verdict so a later recogniser change can
		// tell "scanned by this model" from "scanned by something else". A test
		// seam can run this path without an engine, hence the nil check.
		model := ""
		if eng != nil {
			model = eng.ModelName()
		}
		if err := r.st.FinishFaceScanTask(actx, store.FaceScanOutcome{
			EventID:    task.EventID,
			ClaimToken: task.ClaimToken,
			Frames:     out.frames,
			Faces:      out.faces,
			Stored:     out.stored + out.merged,
			Model:      model,
			Note:       out.note,
		}); err != nil {
			if errors.Is(err, store.ErrFaceScanClaimLost) {
				r.log.Info("face scan: dropped a result of an expired claim", "event", task.EventID)
			} else {
				r.log.Debug("face scan: cannot record the verdict", "event", task.EventID, "err", err)
			}
		}
		res.Done++
		res.Frames += out.frames
		res.Faces += out.faces
		res.Stored += out.stored
		res.Merged += out.merged
		res.Rejected += out.rejected
		if out.frames > 0 {
			res.Scanned++
		}
	}
}

// scanRetryPlan answers "again or not, and when". Two rules override the attempt
// cap: an environment problem is never terminal (a mount can come back), and a
// confirmed bad file is never retried (it cannot).
func scanRetryPlan(task store.FaceScanTask, out scanOutcome) (bool, int64) {
	now := time.Now()
	if out.permanent {
		return false, 0
	}
	if out.blocked {
		// The operator has to fix something. Keep the row pending on a slow
		// timer: the alternative is abandoning recordings because a volume was
		// unmounted for an afternoon.
		return true, now.Add(scanBlockedBackoff).UnixMilli()
	}
	if task.Attempts >= scanMaxAttempts {
		return false, 0
	}
	return true, now.Add(scanBackoffFor(task.Attempts)).UnixMilli()
}

// scanEventOutcome runs the per-event work with the test override in front.
// Production leaves the override nil.
func (r *Runtime) scanEventOutcome(ctx context.Context, eng *face.Engine, task store.FaceScanTask) scanOutcome {
	if r.scanTestEvent != nil {
		return r.scanTestEvent(ctx, eng, task)
	}
	return r.scanEvent(ctx, eng, task)
}

// scanEvent does the actual work for one event and reports what happened. It
// never writes the queue; runScanTask owns that.
func (r *Runtime) scanEvent(ctx context.Context, eng *face.Engine, task store.FaceScanTask) scanOutcome {
	var out scanOutcome
	if err := ctx.Err(); err != nil {
		out.cancelled = true
		return out
	}
	ev, err := r.st.GetEvent(ctx, task.EventID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			out.err = fmt.Errorf("事件已经不存在: %w", err)
			out.reason = store.ReasonEventDeleted
			out.permanent = true
			return out
		}
		out.err = fmt.Errorf("读取事件失败: %w", err)
		out.reason = store.ReasonUnknown
		return out
	}
	// Sample across the event: the person may walk in after the trigger, and one
	// instant in the middle of a 20 s event is a coin flip.
	start := time.UnixMilli(ev.StartMS)
	end := time.UnixMilli(ev.EndMS)
	if ev.EndMS <= ev.StartMS {
		end = start.Add(time.Second)
	}
	cands, src, sampled, sampleErr := r.nativeCandidatesWindow(ctx, eng, ev.LensID, start, end)
	out.frames = sampled
	// A decoded frame is NOT proof that the volume is the right one: the wrong
	// disk can hold decodable recordings too. The guard is only reopened by an
	// administrator, never by a successful read.
	if sampled == 0 {
		if ctx.Err() != nil {
			out.cancelled = true
			return out
		}
		if sampleErr == nil {
			sampleErr = errors.New("没有取到画面")
		}
		// The classifier, not a substring list: a missing file under a healthy
		// mount is a retention problem, the same error under a missing mount is
		// a storage problem, and only one of them should ever be terminal.
		f := classifyScanFailure(sampleErr, r.scanFailureEnv())
		out.err = sampleErr
		out.reason = f.Reason
		out.permanent = f.Permanent
		out.blocked = f.Blocked
		if out.reason == "" {
			out.reason = store.ReasonNoFrame
		}
		return out
	}
	out.faces = len(cands)
	if len(cands) == 0 {
		// A scan that found no face is a finished result, not a failure. The
		// backfill writes the same verdict the live pass would, so the event
		// explains itself in the list too — but only while this executor still
		// owns the claim, otherwise a stale pass would rewrite a newer verdict.
		if err := r.commitVerdict(ctx, ev.ID, task.ClaimToken, "no_face"); err != nil {
			out.err = err
			out.reason = store.ReasonInterrupted
			return out
		}
		out.note = "no_face"
		return out
	}
	// The same gates as the live path: a face that is not attached to a person
	// the detector saw is usually a picture frame or a wall clock. Without this
	// the scan stored the framed 福 on this camera twice.
	var dets []ai.Detection
	if ev.Detections != "" {
		_ = json.Unmarshal([]byte(ev.Detections), &dets)
	}
	// Same coordinate problem as the single-event rescan: these boxes are in
	// thumbnail pixels, the frame is the full segment.
	if tw, th := imageSize(ev.ThumbPath); tw > 0 {
		dets = normalizeDets(dets, tw, th)
	}
	persons := personPixels(dets, src)
	known, err := r.st.KnownFaces(ctx, eng.ModelName())
	if err != nil {
		out.err = fmt.Errorf("读取人物库失败: %w", err)
		out.reason = store.ReasonStoreFailed
		return out
	}
	gates := r.faceGatesFor()
	// A fresh generation per pass keeps the new crops from colliding with the
	// ones they replace on the unique (event, thumb) index.
	gen := strconv.FormatInt(time.Now().UnixMilli(), 36)
	var inserts, merges []store.FaceCandidate
	var newPaths []string
	whyHere := ""
	for i, c := range cands {
		if i >= 3 {
			break
		}
		why, q := rejectReason(c, persons, src, gates)
		if why != "" && !backfillKeepsFace(c, why, gates) {
			out.rejected++
			r.faceStat.add("scan_rejected:" + why)
			if whyHere == "" {
				whyHere = why
			}
			continue
		}
		out.kept++
		vec := face.EncodeVec(c.Vec)
		m, ok := face.MatchBest(c.Vec, known, r.cfg.Face.MatchThreshold, r.cfg.Face.MatchMargin)
		cand := store.FaceCandidate{
			EventID: ev.ID,
			LensID:  ev.LensID,
			Vec:     vec,
			VecHash: store.VecHash(vec),
			Score:   round3(c.Face.Score),
			Quality: round3(q.Score),
			State:   m.State(r.cfg.Face.MatchThreshold, r.cfg.Face.MatchMargin),
			// The sighting happened when the event happened, not when the pass
			// ran. Without this a backfilled crop of last week's face merged
			// into today's candidate, because the merge window is on created_at.
			CreatedAt: ev.StartMS,
		}
		if ok && (!q.Night || r.cfg.Face.NightEnroll) {
			cand.PersonID = m.PersonID
			cand.Name = m.Name
			out.named++
		} else if q.Night && !r.cfg.Face.NightEnroll {
			cand.State = face.StateUnknown
		}
		if target, merged := r.candidateMergeTarget(ctx, cand, c.Vec, start); merged {
			merges = append(merges, target)
			continue
		}
		thumb := r.saveFaceThumbGen(ev.ID, i, gen, src, c.Face)
		if thumb == "" {
			// No crop, no row: an empty thumb_path would collide with every other
			// crop of this event, and a row pointing at nothing is worse.
			r.log.Debug("face scan: cannot write the crop", "event", ev.ID, "idx", i)
			continue
		}
		cand.ThumbPath = thumb
		inserts = append(inserts, cand)
		newPaths = append(newPaths, thumb)
	}
	if out.kept > 0 && len(inserts) == 0 && len(merges) == 0 {
		// Faces were kept but none reached the library: that is a storage
		// problem, not a verdict. Let the retry policy decide what to do.
		for _, p := range newPaths {
			_ = os.Remove(p)
		}
		out.err = errors.New("候选写入失败")
		out.reason = store.ReasonStoreFailed
		return out
	}
	status := "unknown"
	switch {
	case out.named > 0:
		status = "named"
	case out.kept == 0:
		status = "rejected:" + whyHere
		out.note = status
	}
	// One transaction for the whole pass, guarded by the claim token: rows,
	// replaced crops and the event verdict move together, or not at all.
	res, err := r.commitScanPass(ctx, ev.ID, task.ClaimToken, inserts, merges, newPaths, status)
	if err != nil {
		if errors.Is(err, store.ErrFaceScanClaimLost) {
			out.err = err
			out.reason = store.ReasonInterrupted
			return out
		}
		out.err = fmt.Errorf("写入候选失败: %w", err)
		out.reason = store.ReasonStoreFailed
		return out
	}
	out.stored = res.Inserted
	out.merged = res.Merged
	if res.Dropped > 0 {
		r.log.Info("face scan: replaced weak crops", "event", ev.ID, "dropped", res.Dropped)
	}
	return out
}

// commitScanPass is the only place a backfill writes business data. Keeping it
// separate makes the failure path explicit: if the transaction refuses (lost
// claim, busy disk), the crops this pass wrote reference nothing and are
// removed, so a stale executor leaves no trace on disk either.
func (r *Runtime) commitScanPass(ctx context.Context, eventID int64, token string,
	inserts, merges []store.FaceCandidate, newPaths []string, status string) (store.FaceScanCommitResult, error) {
	res, err := r.st.CommitFaceScan(ctx, store.FaceScanCommit{
		EventID:    eventID,
		ClaimToken: token,
		Insert:     inserts,
		Merge:      merges,
		KeepBelow:  backfillKeepQuality,
		KeepPaths:  newPaths,
		Status:     status,
		AtMS:       time.Now().UnixMilli(),
	})
	if err != nil {
		for _, p := range newPaths {
			_ = os.Remove(p)
		}
		return store.FaceScanCommitResult{}, err
	}
	// Rows the unique (event, vec_hash) index refused are the same sighting
	// already stored by an earlier attempt; their fresh crop is now garbage.
	for _, p := range res.Orphans {
		_ = os.Remove(p)
	}
	return res, nil
}

// commitVerdict writes an event's face_status through the claim guard. A pass
// that lost its claim must not overwrite the verdict of the executor that took
// the event over.
func (r *Runtime) commitVerdict(ctx context.Context, eventID int64, token, status string) error {
	_, err := r.st.CommitFaceScan(ctx, store.FaceScanCommit{
		EventID:    eventID,
		ClaimToken: token,
		Status:     status,
		AtMS:       time.Now().UnixMilli(),
	})
	return err
}

// RetryFaceScanFailures puts terminally failed events of the window back in the
// queue. It is the operator's "I fixed the mount, try those again" button and
// keeps them out of the database by hand.
//
// reasons narrows the scope. The default is everything a fixed environment or a
// calmer disk could resolve; recordings the retention policy deleted and files
// confirmed corrupt are not requeued, because they will fail identically and
// only cost seeks.
// CancelFaceScan drops the waiting work in the window. It is a decision, not a
// failure: the rows keep the reason "cancelled", they are never claimed again,
// and neither the recovery pass nor "retry everything" brings them back. Pause
// stops the worker without touching the queue; cancel changes the queue itself.
func (r *Runtime) CancelFaceScan(ctx context.Context, hours int) (int64, error) {
	if hours <= 0 {
		hours = 24
	}
	if hours > 24*14 {
		hours = 24 * 14
	}
	fromMS := time.Now().Add(-time.Duration(hours) * time.Hour).UnixMilli()
	n, err := r.st.CancelFaceScanTasks(ctx, fromMS, time.Now().UnixMilli())
	if err != nil {
		return n, err
	}
	r.log.Info("face scan: cancelled", "hours", hours, "tasks", n)
	return n, nil
}

func (r *Runtime) RetryFaceScanFailures(ctx context.Context, hours int, reasons []string) (int64, error) {
	if hours <= 0 {
		hours = 24
	}
	if hours > 24*14 {
		hours = 24 * 14
	}
	if len(reasons) == 0 {
		reasons = RetryableScanReasons()
	}
	fromMS := time.Now().Add(-time.Duration(hours) * time.Hour).UnixMilli()
	n, err := r.st.RetryFailedFaceScanTasks(ctx, fromMS, reasons, time.Now().UnixMilli())
	if err == nil && n > 0 {
		r.kickFaceWorker()
	}
	return n, err
}
