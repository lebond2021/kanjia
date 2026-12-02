package runtime

import "errors"

// ErrStorageBusy says another maintenance job already owns the disks. Both the
// reconcile sweep and the clip backfill walk the same recordings tree with
// ffprobe/ffmpeg children; letting them run together starves the recorders and
// was what made a 12-second copy-cut hit a 45-second timeout (ffmpeg killed by
// the request context). Callers get a "try again" instead of a half-done job.
var ErrStorageBusy = errors.New("runtime: another storage job is running")

// lockDisk takes the maintenance lock without waiting. The returned func
// releases it; a nil func means the caller must not use the lock.
func (r *Runtime) lockDisk() (func(), error) {
	if !r.diskMu.TryLock() {
		return nil, ErrStorageBusy
	}
	return r.diskMu.Unlock, nil
}
