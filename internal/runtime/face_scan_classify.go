package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"kanjia/internal/store"
)

// scanFailure is what one failed event means. The old code answered a single
// question ("is this permanent?") from substrings of ffmpeg's stderr, which made
// an unmounted volume look exactly like a deleted recording: one was abandoned
// forever, the other retried into the same wall.
//
// Three answers instead: which class, whether it is worth retrying at all, and
// whether it needs a human (a mount, a permission) rather than time.
type scanFailure struct {
	Reason    string
	Permanent bool
	Blocked   bool
	Err       error
}

func (f scanFailure) Error() string {
	if f.Err == nil {
		return f.Reason
	}
	return f.Err.Error()
}

func (f scanFailure) Unwrap() error { return f.Err }

// scanEnv is what the classifier needs to know about the machine, not the file:
// if the recordings root cannot be stat'ed, "no such file" is a storage problem
// and must not be read as "the retention policy deleted this recording".
//
// Moved is the second half of that question. A mountpoint directory survives the
// unmount, so the path still stats — but it is now a different filesystem, and
// every recording the index lists is "missing" for a reason that has nothing to
// do with the recordings.
type scanEnv struct {
	RootOK bool
	Moved  bool
}

// scanFailureEnv inspects the recordings root once per attempt. A missing mount
// is the one failure that looks identical to a deleted file from inside ffmpeg.
func (r *Runtime) scanFailureEnv() scanEnv {
	root := r.cfg.Storage.RecordingsDir
	if root == "" {
		return scanEnv{RootOK: true}
	}
	if _, err := os.Stat(root); err != nil {
		return scanEnv{RootOK: false}
	}
	return scanEnv{RootOK: true, Moved: r.storageRootMoved()}
}

// classifyScanFailure maps an error to one of the seven classes the audit asked
// for. The default is "unknown, retry": an unrecognised error is not evidence
// that a recording is gone, and the attempt cap bounds the cost of being wrong.
func classifyScanFailure(err error, env scanEnv) scanFailure {
	if err == nil {
		return scanFailure{Reason: "", Err: nil}
	}
	if errors.Is(err, context.Canceled) {
		// The caller's request went away; that says nothing about the media.
		return scanFailure{Reason: store.ReasonCancelled, Err: err}
	}
	if errors.Is(err, store.ErrNotFound) {
		return scanFailure{Reason: store.ReasonEventDeleted, Permanent: true, Err: err}
	}
	if !env.RootOK {
		// Nothing under the recordings root can be read: this is the mount, not
		// the file. Blocked, so the queue waits for the operator instead of
		// burning all four attempts in the first hour.
		return scanFailure{Reason: store.ReasonMountMissing, Blocked: true, Err: err}
	}
	if env.Moved {
		// The path exists, the volume behind it does not. Treating the files as
		// deleted would be wrong and terminal; the operator may plug it back in.
		return scanFailure{Reason: store.ReasonMountMissing, Blocked: true, Err: err}
	}

	msg := strings.ToLower(err.Error())

	// 2. The segment the index points at has not been committed yet: the event is
	// newer than the last flushed segment, or the recorder is mid-rotation. The
	// frame reader tags a still-open MP4 with errSegmentOpen, because ffmpeg
	// reports the same "moov atom not found" for an unfinished file and for a
	// broken one.
	if errors.Is(err, errSegmentOpen) {
		return scanFailure{Reason: store.ReasonSegmentPending, Err: err}
	}
	if strings.Contains(msg, "no segment covers") {
		return scanFailure{Reason: store.ReasonSegmentPending, Err: err}
	}
	// 3. Permission / dependency problems: a human has to change something.
	if errors.Is(err, os.ErrPermission) || strings.Contains(msg, "permission denied") ||
		strings.Contains(msg, "operation not permitted") {
		return scanFailure{Reason: store.ReasonPermission, Blocked: true, Err: err}
	}
	// 6. Confirmed container/codec damage. These do not heal. "moov atom not
	// found" reaches here only when the file is no longer being written, so the
	// segment really is damaged rather than merely unfinished.
	for _, s := range []string{
		"invalid data found",
		"moov atom not found",
		"could not find codec parameters",
		"error while decoding",
		"error opening input",
		"unsupported codec",
		"is a directory",
	} {
		if strings.Contains(msg, s) {
			return scanFailure{Reason: store.ReasonCorrupt, Permanent: true, Err: err}
		}
	}
	// 4. Short read, timeout, or a file that vanished while the index still lists
	// it. Retryable: a rotation or a retention sweep may be halfway done.
	if errors.Is(err, os.ErrNotExist) || strings.Contains(msg, "no such file") ||
		strings.Contains(msg, "does not exist") || strings.Contains(msg, "i/o timeout") ||
		strings.Contains(msg, "input/output error") || strings.Contains(msg, "connection reset") ||
		strings.Contains(msg, "timeout") || strings.Contains(msg, "no picture at") ||
		strings.Contains(msg, "broken pipe") || errors.Is(err, context.DeadlineExceeded) {
		return scanFailure{Reason: store.ReasonIOTimeout, Err: err}
	}
	// 5. The retention policy removed the recording. The queue cannot tell that
	// apart from a mid-sweep missing file without the index, so it is retried and
	// becomes terminal when the attempts run out.
	return scanFailure{Reason: store.ReasonUnknown, Err: err}
}

// scanFailurePermanent is kept for the call sites and tests that only need the
// binary answer. It is the classifier with a healthy root.
func scanFailurePermanent(err error) bool {
	return classifyScanFailure(err, scanEnv{RootOK: true}).Permanent
}

// scanFailureError builds the wrapped error the queue stores: the class is in
// the reason column, the detail keeps ffmpeg's text.
func scanFailureError(reason string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", reason, err)
}

// scanErrorText is the ffmpeg text with the storage roots removed. The queue is
// readable through the status endpoint, and the operator does not need the local
// absolute path of a recording in order to understand a failure — but anyone who
// reads the endpoint would learn the host layout from it.
func (r *Runtime) scanErrorText(err error) string {
	if err == nil {
		return ""
	}
	s := err.Error()
	for _, root := range []string{r.cfg.Storage.RecordingsDir, r.cfg.DataDir} {
		if root == "" {
			continue
		}
		s = strings.ReplaceAll(s, root, "<data>")
		if slash := filepath.ToSlash(root); slash != root {
			s = strings.ReplaceAll(s, slash, "<data>")
		}
	}
	return s
}
