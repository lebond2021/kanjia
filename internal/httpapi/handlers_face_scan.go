package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"kanjia/internal/runtime"
)

// handleScanNativeFaces backfills the picker from the recordings instead of the
// event thumbnails: a person 59 px tall in the decoded frame gives an 8 px face,
// while the 2560x1440 segment still has 40-110 px to work with. Slow by design
// (one ffmpeg seek per event), so the window and the event count are bounded and
// the caller gets the counts back.
//
// retry_failed puts the events the queue gave up on back in line first, which is
// what an operator wants after fixing a mount or a permission problem. reasons
// narrows which failures come back: the default is the set a fixed environment
// can resolve, so one button does not re-seek every corrupt file again.
func (s *Server) handleScanNativeFaces(w http.ResponseWriter, r *http.Request) {
	var p struct {
		Hours       int      `json:"hours"`
		Limit       int      `json:"limit"`
		RetryFailed bool     `json:"retry_failed"`
		Reasons     []string `json:"reasons"`
	}
	if err := decodeJSON(w, r, &p); err != nil {
		return
	}
	if s.d.Live == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "runtime_unavailable"})
		return
	}
	ctx := r.Context()
	requeued := int64(0)
	if p.RetryFailed {
		n, err := s.d.Live.RetryFaceScanFailures(ctx, p.Hours, p.Reasons)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error(), "code": "requeue_failed"})
			return
		}
		requeued = n
	}
	res, err := s.d.Live.ScanNativeFaces(ctx, p.Hours, p.Limit)
	if err != nil {
		// A pass that is already running is not a client error: the caller asked
		// for work that is happening, and a second decoder would hurt the live
		// recorder. 409 says "try again in a minute" without looking like a bug.
		code := http.StatusBadRequest
		if errors.Is(err, runtime.ErrFaceScanBusy) {
			code = http.StatusConflict
		}
		writeJSON(w, code, map[string]any{"error": err.Error(), "code": "scan_failed"})
		return
	}
	_ = s.d.Store.Audit(ctx, "admin", "faces.scan_native",
		fmt.Sprintf("hours=%d queued=%d scanned=%d stored=%d merged=%d failed=%d permanent=%d blocked=%d requeued=%d",
			res.Hours, res.Queued, res.Scanned, res.Stored, res.Merged, res.Failed, res.Permanent, res.Blocked, requeued), "")
	msg := ""
	switch {
	case res.Scanned == 0 && res.Blocked > 0:
		msg = fmt.Sprintf("%d 个事件的录像目录现在读不到（挂载点或权限），后台会一直等着，修好就自动继续", res.Blocked)
	case res.Scanned == 0 && res.Pending > 0:
		msg = fmt.Sprintf("队列里还有 %d 个事件等待重试（上次失败，退避中），后台会自己接着做", res.Pending)
	case res.Scanned == 0 && res.Failed+res.Permanent > 0:
		msg = fmt.Sprintf("%d 个事件的录像取不到画面；确认录像还在（归档/保留可能已经删掉），修好后可用“重试失败项”再试", res.Failed+res.Permanent)
	case res.Stored == 0 && res.Merged == 0:
		msg = "这段时间里没有找到能登记的人脸；确认录像还在（归档/保留可能已经删掉）"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "result": res, "message": msg, "requeued": requeued,
	})
}

// handleFaceScanPause stops the background consumer. The queue keeps its rows:
// pausing is a brake, not a cancel, and nothing already waiting is lost.
func (s *Server) handleFaceScanPause(w http.ResponseWriter, r *http.Request) {
	if s.d.Live == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "runtime_unavailable"})
		return
	}
	s.d.Live.PauseFaceScan()
	_ = s.d.Store.Audit(r.Context(), "admin", "faces.scan_pause", "paused", "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "paused": true})
}

// handleFaceScanResume lets it continue and wakes it immediately instead of
// waiting for the next due time.
func (s *Server) handleFaceScanResume(w http.ResponseWriter, r *http.Request) {
	if s.d.Live == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "runtime_unavailable"})
		return
	}
	s.d.Live.ResumeFaceScan()
	_ = s.d.Store.Audit(r.Context(), "admin", "faces.scan_resume", "resumed", "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "paused": false})
}

// handleFaceScanCancel drops the waiting work instead of pausing it. Pause is
// reversible and leaves the queue alone; cancel is the operator saying "do not
// spend anything on these", so the rows keep the reason and stay out of every
// automatic path, including the recovery pass and "retry everything".
func (s *Server) handleFaceScanCancel(w http.ResponseWriter, r *http.Request) {
	if s.d.Live == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "runtime_unavailable"})
		return
	}
	var body struct {
		Hours int `json:"hours"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body)
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	n, err := s.d.Live.CancelFaceScan(ctx, body.Hours)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error(), "code": "cancel_failed"})
		return
	}
	_ = s.d.Store.Audit(r.Context(), "admin", "faces.scan_cancel", fmt.Sprintf("hours=%d tasks=%d", body.Hours, n), "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "cancelled": n})
}

// handleReconcileFaceFiles surveys the faces directory against the rows that
// reference it. It is read-only by construction: there is no delete switch, and
// asking for one is refused rather than ignored, because deleting a face file
// by filename is how a person library loses its pictures.
func (s *Server) handleReconcileFaceFiles(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength != 0 {
		var body struct {
			DryRun *bool `json:"dry_run"`
		}
		if err := decodeJSON(w, r, &body); err != nil {
			writeErr(w, err)
			return
		}
		if body.DryRun != nil && !*body.DryRun {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"ok":    false,
				"error": "人脸文件对账只做只读扫描，不提供删除",
				"code":  "read_only",
			})
			return
		}
	}
	if s.d.Live == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "runtime_unavailable"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	rep, err := s.d.Live.ReconcileFaceFiles(ctx)
	if err != nil {
		writeErr(w, err)
		return
	}
	_ = s.d.Store.Audit(r.Context(), "admin", "faces.files_reconcile",
		fmt.Sprintf("scanned=%d referenced=%d orphans=%d missing=%d temp=%d escaped=%d",
			rep.Scanned, rep.Referenced, rep.Orphans, rep.Missing, rep.Temp, rep.Escaped),
		clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": rep})
}

// handleAdoptFaceModel records that the recognizer file on disk is the one that
// produced the vectors which predate fingerprints.
//
// Until this is called, those vectors keep matching but the system does not
// claim to know where they came from: the status reports the legacy state and
// this endpoint is the one explicit decision that ends it.
func (s *Server) handleAdoptFaceModel(w http.ResponseWriter, r *http.Request) {
	if s.d.Live == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "runtime_unavailable"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	n, err := s.d.Live.AdoptFaceModelIdentity(ctx)
	if err != nil {
		writeErr(w, err)
		return
	}
	_ = s.d.Store.Audit(r.Context(), "admin", "faces.model_adopt",
		fmt.Sprintf("vectors=%d", n), clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "adopted": n})
}
