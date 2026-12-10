package runtime

import (
	"context"
	"sync"
	"time"

	"kanjia/internal/face"
	"kanjia/internal/store"
)

// scanEngine resolves the recogniser with the test override in front. Production
// leaves the override nil.
func (r *Runtime) scanEngine() (*face.Engine, error) {
	if r.scanTestEngine != nil {
		return r.scanTestEngine()
	}
	return r.faceEngine()
}

// The backfill used to be a pure HTTP consumer: the queue only moved while
// somebody held a request open, so closing the tab stopped it, and a retry that
// came due at 03:00 waited until the next click. This worker is the missing
// consumer.
//
// It is deliberately small: one goroutine, one event at a time, a fixed gap
// between events, and a pause while somebody is watching live. It is not a task
// platform, and it does not decide what to work on — the SQLite queue does. The
// worker only answers "when".
const (
	// scanWorkerBatch bounds one tick. Three events at ~2 s of seek each is a
	// short burst; the gap then hands the disk back to the recorder.
	scanWorkerBatch = 3
	// scanGap is the pause between two events of the same tick.
	scanGap = 2 * time.Second
	// scanIdleWake is the longest the worker sleeps with an empty queue. It is a
	// safety net for rows requeued by something other than this process (a manual
	// retry through another API call), not a polling loop.
	scanIdleWake = 5 * time.Minute
	// scanMaxDefer bounds "live viewers first": a camera that is watched all day
	// must not starve its own history forever.
	scanMaxDefer = 10 * time.Minute
	// scanMinWait keeps a due-but-unclaimable row (scanMu held by an HTTP pass)
	// from turning the loop into a spin.
	scanMinWait = 2 * time.Second
	// scanRecoverEvery is how often stale claims are taken back outside of a
	// manual pass.
	scanRecoverEvery = 5 * time.Minute
)

// FaceWorkerStatus is the operator view of the consumer. It is merged into
// /api/faces/status so the settings panel can show "it is running / paused /
// waiting for the disk" without a second endpoint.
type FaceWorkerStatus struct {
	// Loop says the consumer goroutine is alive. Running says a tick is
	// executing right now. "Idle" and "dead" look the same through Running
	// alone, and that is exactly the doubt this round exists to remove.
	Loop      bool  `json:"loop"`
	Running   bool  `json:"running"`
	Paused    bool  `json:"paused"`
	LastRunMS int64 `json:"last_run_ms"`
	LastTasks int   `json:"last_tasks"`
	Processed int64 `json:"processed"`
	Deferred  int64 `json:"deferred_live"`
	// Deferring says the worker is currently standing aside for a live viewer,
	// and DeferredSinceMS says since when. "deferred_live" alone cannot tell a
	// pause that just started from one that has been running for an hour.
	Deferring       bool  `json:"deferring"`
	DeferredSinceMS int64 `json:"deferred_since_ms,omitempty"`
	// LastError is the last reason a tick did nothing. It is the field that
	// answers "why is the queue not moving".
	LastError string `json:"last_error,omitempty"`
}

type faceWorkerState struct {
	mu        sync.Mutex
	loop      bool
	running   bool
	paused    bool
	lastRunMS int64
	lastTasks int
	lastErr   string
	processed int64
	deferred  int64
	// deferredSince is when the worker first yielded to a live viewer. It is
	// what makes the yield temporary instead of permanent.
	deferredSince time.Time
	lastRecover   time.Time
}

// startFaceWorker launches the consumer. It is called from Start, after the
// store is open and before any camera starts, so a queue left over from the
// previous run begins to drain even when nobody opens the web UI.
func (r *Runtime) startFaceWorker() {
	if r.scanKick == nil {
		r.scanKick = make(chan struct{}, 1)
	}
	// Say it once at startup. Without this line "the queue is not moving" and
	// "nobody started the consumer" look identical in a log-only investigation,
	// because the status endpoint needs a login.
	r.log.Info("face scan: worker started", "batch", scanWorkerBatch, "idle_wake", scanIdleWake.String(), "worker", scanWorkerName())
	r.wg.Add(1)
	go r.faceWorkerLoop(r.ctx)
}

// kickFaceWorker asks the worker to look at the queue now. It never blocks: a
// pending kick is as good as ten.
func (r *Runtime) kickFaceWorker() {
	if r.scanKick == nil {
		return
	}
	select {
	case r.scanKick <- struct{}{}:
	default:
	}
}

// PauseFaceScan stops the worker from starting new events. The event in flight
// is finished: killing it would spend a retry on a healthy recording.
func (r *Runtime) PauseFaceScan() {
	r.scanStat.mu.Lock()
	r.scanStat.paused = true
	r.scanStat.mu.Unlock()
}

// ResumeFaceScan lets the worker continue and wakes it immediately.
func (r *Runtime) ResumeFaceScan() {
	r.scanStat.mu.Lock()
	r.scanStat.paused = false
	r.scanStat.mu.Unlock()
	r.kickFaceWorker()
}

// FaceScanPaused reports the operator switch.
func (r *Runtime) FaceScanPaused() bool {
	r.scanStat.mu.Lock()
	defer r.scanStat.mu.Unlock()
	return r.scanStat.paused
}

// FaceWorkerStatus snapshots the consumer for the status endpoint.
func (r *Runtime) FaceWorkerStatus() FaceWorkerStatus {
	r.scanStat.mu.Lock()
	defer r.scanStat.mu.Unlock()
	st := FaceWorkerStatus{
		Loop:      r.scanStat.loop,
		Running:   r.scanStat.running,
		Paused:    r.scanStat.paused,
		LastRunMS: r.scanStat.lastRunMS,
		LastTasks: r.scanStat.lastTasks,
		Processed: r.scanStat.processed,
		Deferred:  r.scanStat.deferred,
		Deferring: !r.scanStat.deferredSince.IsZero(),
		LastError: r.scanStat.lastErr,
	}
	if !r.scanStat.deferredSince.IsZero() {
		st.DeferredSinceMS = r.scanStat.deferredSince.UnixMilli()
	}
	return st
}

func (r *Runtime) faceWorkerLoop(ctx context.Context) {
	defer r.wg.Done()
	r.scanStat.mu.Lock()
	r.scanStat.loop = true
	r.scanStat.mu.Unlock()
	defer func() {
		r.scanStat.mu.Lock()
		r.scanStat.loop = false
		r.scanStat.mu.Unlock()
	}()
	// Take back claims left by the previous process before waiting for anything:
	// after a crash the queue is the only place that knows work was in flight.
	r.faceWorkerRecover(ctx)
	for {
		if ctx.Err() != nil {
			return
		}
		wait := r.faceWorkerWait(ctx)
		select {
		case <-ctx.Done():
			return
		case <-r.scanKick:
		case <-time.After(wait):
		}
		if ctx.Err() != nil || r.Stopping() {
			return
		}
		r.faceWorkerTick(ctx)
	}
}

// faceWorkerWait is how long to sleep: until the next due row, or until somebody
// kicks the queue. It never returns 0, so a row that cannot be claimed right now
// (another pass holds scanMu) does not spin the loop.
func (r *Runtime) faceWorkerWait(ctx context.Context) time.Duration {
	if r.FaceScanPaused() {
		return scanIdleWake
	}
	next, ok, err := r.st.NextFaceScanDueMS(ctx)
	if err != nil || !ok {
		return scanIdleWake
	}
	d := time.Until(time.UnixMilli(next))
	if d < scanMinWait {
		d = scanMinWait
	}
	if d > scanIdleWake {
		d = scanIdleWake
	}
	return d
}

func (r *Runtime) faceWorkerTick(ctx context.Context) {
	if !r.cfg.Face.Enabled || r.FaceScanPaused() {
		return
	}
	// One pass at a time, shared with the HTTP entry point: two consumers would
	// put two decoders against the live recorder even though the queue itself is
	// safe.
	if !r.scanMu.TryLock() {
		return
	}
	defer r.scanMu.Unlock()

	eng, err := r.scanEngine()
	if err != nil {
		r.faceWorkerNote(0, err)
		return
	}
	if r.faceWorkerRecoverDue(ctx) {
		// A pass that died mid-event is a retry, not a lost event.
	}
	if r.liveBusy() && !r.deferExpired() {
		r.faceWorkerDefer()
		return
	}
	r.scanStat.mu.Lock()
	r.scanStat.deferredSince = time.Time{}
	r.scanStat.running = true
	r.scanStat.mu.Unlock()
	defer func() {
		r.scanStat.mu.Lock()
		r.scanStat.running = false
		r.scanStat.mu.Unlock()
	}()

	var res NativeScanResult
	n := 0
	for i := 0; i < scanWorkerBatch; i++ {
		if ctx.Err() != nil || r.Stopping() {
			break
		}
		task, ok, err := r.st.ClaimFaceScanTask(ctx, time.Now().UnixMilli(), scanWorkerName())
		if err != nil {
			r.faceWorkerNote(n, err)
			return
		}
		if !ok {
			break
		}
		r.runScanTask(ctx, eng, task, &res)
		n++
		r.faceWorkerCount()
		if i+1 < scanWorkerBatch {
			select {
			case <-ctx.Done():
				r.faceWorkerNote(n, nil)
				return
			case <-time.After(scanGap):
			}
		}
	}
	r.faceWorkerNote(n, nil)
	if n > 0 {
		r.log.Info("face scan: worker tick", "tasks", n, "frames", res.Frames,
			"stored", res.Stored, "merged", res.Merged, "failed", res.Failed,
			"permanent", res.Permanent, "cancelled", res.Cancelled)
	}
}

// faceWorkerCount records one finished event the moment it is finished. Counting
// at the end of the tick would report "0 processed" for the whole gap between two
// events, which reads as "the worker is doing nothing" on the status page.
func (r *Runtime) faceWorkerCount() {
	r.scanStat.mu.Lock()
	r.scanStat.processed++
	r.scanStat.lastRunMS = time.Now().UnixMilli()
	r.scanStat.mu.Unlock()
}

func (r *Runtime) faceWorkerNote(tasks int, err error) {
	r.scanStat.mu.Lock()
	defer r.scanStat.mu.Unlock()
	r.scanStat.lastRunMS = time.Now().UnixMilli()
	if tasks > 0 {
		r.scanStat.lastTasks = tasks
	}
	if err != nil {
		r.scanStat.lastErr = err.Error()
	} else {
		r.scanStat.lastErr = ""
	}
}

func (r *Runtime) faceWorkerDefer() {
	r.scanStat.mu.Lock()
	defer r.scanStat.mu.Unlock()
	r.scanStat.deferred++
	if r.scanStat.deferredSince.IsZero() {
		r.scanStat.deferredSince = time.Now()
	}
}

// deferExpired says "you have yielded long enough". Without it a camera with a
// permanent viewer would never get its history scanned, which is the mirror of
// the bug this round is about: a background job that never runs.
func (r *Runtime) deferExpired() bool {
	r.scanStat.mu.Lock()
	defer r.scanStat.mu.Unlock()
	if r.scanStat.deferredSince.IsZero() {
		return false
	}
	return time.Since(r.scanStat.deferredSince) > scanMaxDefer
}

// liveBusy reports whether somebody is watching a live stream. The recorder and
// the AI pipeline share the camera's first subscriber, so more than one means a
// human (or an RTSP client) is pulling frames right now.
func (r *Runtime) liveBusy() bool {
	if r.scanTestBusy != nil {
		return r.scanTestBusy()
	}
	if r.hub == nil {
		return false
	}
	for _, s := range r.hub.Stats() {
		if s.Subs > 1 {
			return true
		}
	}
	return false
}

func (r *Runtime) faceWorkerRecover(ctx context.Context) {
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if n, err := r.st.RecoverFaceScanTasks(rctx, time.Now().UnixMilli(), scanLeaseMS); err != nil {
		r.log.Debug("face scan: cannot recover stale claims", "err", err)
	} else if n > 0 {
		r.log.Info("face scan: reclaimed interrupted events", "tasks", n)
	}
	if n, err := r.st.PruneOrphanFaceScanTasks(rctx); err != nil {
		r.log.Debug("face scan: cannot prune orphan tasks", "err", err)
	} else if n > 0 {
		r.log.Info("face scan: dropped tasks of deleted events", "tasks", n)
	}
	r.scanStat.mu.Lock()
	r.scanStat.lastRecover = time.Now()
	r.scanStat.mu.Unlock()
}

func (r *Runtime) faceWorkerRecoverDue(ctx context.Context) bool {
	r.scanStat.mu.Lock()
	last := r.scanStat.lastRecover
	r.scanStat.mu.Unlock()
	if !last.IsZero() && time.Since(last) < scanRecoverEvery {
		return false
	}
	r.faceWorkerRecover(ctx)
	return true
}

// scanQueueSnapshot is the queue half of the status payload. A failure here is
// reported as "no queue data", never as zeros: zeros would read as "nothing to
// do" and hide a broken database.
func (r *Runtime) scanQueueSnapshot(ctx context.Context) *store.FaceScanQueueStats {
	q, err := r.st.FaceScanQueue(ctx, time.Now().UnixMilli())
	if err != nil {
		r.log.Debug("face scan: cannot read the queue", "err", err)
		return nil
	}
	return &q
}
