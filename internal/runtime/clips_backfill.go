package runtime

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// BackfillReport summarises one clip backfill pass.
type BackfillReport struct {
	Candidates int      `json:"candidates"`
	Made       int      `json:"made"`
	Skipped    int      `json:"skipped"`
	Failed     int      `json:"failed"`
	Bytes      int64    `json:"bytes"`
	DryRun     bool     `json:"dry_run"`
	TookMS     int64    `json:"took_ms"`
	Errors     []string `json:"errors,omitempty"`
}

// clipSettle is how long an event must be over before its clip is cut: the
// covering segment has to be closed, otherwise ffmpeg reads a file that is
// still being written.
const clipSettle = 90 * time.Second

// clipCutTimeout is per clip, not per batch. A 12-second copy-cut takes well
// under a second on an idle box, but the NAS also feeds three recorders and the
// decoders; 45 seconds was tight enough that one pass lost a clip to SIGKILL.
const clipCutTimeout = 120 * time.Second

// BackfillClips cuts clips for events that never got one. Extraction is
// best-effort at event time (the process may restart, or the segment may not
// have been indexed yet), so a gap in coverage is normal after a busy hour.
func (r *Runtime) BackfillClips(ctx context.Context, limit int, dryRun bool) (BackfillReport, error) {
	started := time.Now()
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	rep := BackfillReport{DryRun: dryRun}
	defer func() { rep.TookMS = time.Since(started).Milliseconds() }()

	if !dryRun {
		unlock, err := r.lockDisk()
		if err != nil {
			return rep, err
		}
		defer unlock()
	}

	events, err := r.st.EventsMissingClips(ctx, time.Now().Add(-clipSettle).UnixMilli(), limit)
	if err != nil {
		return rep, err
	}
	rep.Candidates = len(events)
	for _, ev := range events {
		if err := ctx.Err(); err != nil {
			rep.Errors = append(rep.Errors, "stopped early: "+err.Error())
			return rep, nil
		}
		seg, err := r.st.SegmentAt(ctx, ev.LensID, ev.StartMS)
		if err != nil || seg.Path == "" {
			rep.Skipped++
			continue
		}
		if dryRun {
			rep.Made++
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, clipCutTimeout)
		size, err := r.cutFromSegmentSize(cctx, seg, ev.ID, ev.StartMS, ev.EndMS)
		cancel()
		if err != nil {
			rep.Failed++
			if len(rep.Errors) < 5 {
				rep.Errors = append(rep.Errors, fmt.Sprintf("event %d: %v", ev.ID, err))
			}
			r.log.Warn("clip backfill failed", "event", ev.ID, "lens", ev.LensID, "err", err)
			continue
		}
		rep.Made++
		rep.Bytes += size
	}
	if !dryRun && rep.Made > 0 {
		r.log.Info("clip backfill", "made", rep.Made, "failed", rep.Failed,
			"skipped", rep.Skipped, "bytes", rep.Bytes, "ms", rep.TookMS)
	}
	return rep, nil
}

// backfillRecent is the background variant: a small batch, errors only logged.
// It yields to the reconcile sweep instead of queueing behind it — both walk
// the same tree, and only one of them may do so at a time.
func (r *Runtime) backfillRecent(ctx context.Context) {
	if r.st == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if _, err := r.BackfillClips(ctx, 8, false); err != nil {
		if errors.Is(err, ErrStorageBusy) {
			r.log.Debug("clip backfill skipped, storage job running")
			return
		}
		r.log.Warn("clip backfill pass failed", "err", err)
	}
}
