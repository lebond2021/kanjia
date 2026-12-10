package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"kanjia/internal/runtime"
	"kanjia/internal/xiaomi/miotspec"
)

// ptzCapsTimeout bounds a capability read. The call goes to the Xiaomi cloud and
// then to the device; a query that has not answered in five seconds is not going
// to be useful in a panel the user is looking at, and the unbounded version held
// the request for 6.2 s and then answered 500 (KJ-R07-004).
const ptzCapsTimeout = 5 * time.Second

// handlePTZCaps reports which cloud controls a lens supports. Cameras without a
// PTZ service in their MIoT spec come back supported=false with a reason, which
// the UI uses to hide the panel instead of offering dead buttons.
func (s *Server) handlePTZCaps(w http.ResponseWriter, r *http.Request) {
	lens := r.PathValue("lens")
	ctx, cancel := context.WithTimeout(r.Context(), ptzCapsTimeout)
	defer cancel()
	caps, err := s.d.Live.PTZCapabilities(ctx, lens)
	if err != nil {
		writePTZErr(w, err, "读取云台能力")
		return
	}
	writeJSON(w, http.StatusOK, caps)
}

// handlePTZ applies one command (preset / calibrate / tracking).
func (s *Server) handlePTZ(w http.ResponseWriter, r *http.Request) {
	lens := r.PathValue("lens")
	var req runtime.PTZRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.d.Live.PTZ(r.Context(), lens, req); err != nil {
		writePTZErr(w, err, "云台操作")
		return
	}
	_ = s.d.Store.Audit(r.Context(), "admin", "ptz."+req.Op, lens, clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// writePTZErr turns the three failure modes into answers a user can act on.
// Everything used to collapse into 500 with the raw cloud text, which told the
// operator nothing about whether to retry, log in again, or give up.
func writePTZErr(w http.ResponseWriter, err error, what string) {
	switch {
	case errors.Is(err, miotspec.ErrAuth):
		writeErr(w, apiError{Status: http.StatusBadRequest, Code: "xiaomi_auth", Msg: "小米账号凭据缺失或已失效，先在系统页重新登录"})
	case errors.Is(err, miotspec.ErrDeviceCode) ||
		strings.Contains(err.Error(), "miotspec: device error code") ||
		strings.Contains(err.Error(), "miotspec: code "):
		// The device answered "no". Retrying immediately does not help, but it
		// does recover on its own, so 502 rather than 400. The string test is
		// there because an older build in the field produced the same text
		// without the sentinel, and a 500 would be the same dead end it was.
		writeErr(w, apiError{Status: http.StatusBadGateway, Code: "ptz_unavailable",
			Msg: fmt.Sprintf("%s失败：摄像头没有接受这次请求（云端返回 %s）。设备可能离线或暂不响应，稍后再试", what, shortDeviceCode(err))})
	case errors.Is(err, context.DeadlineExceeded):
		writeErr(w, apiError{Status: http.StatusGatewayTimeout, Code: "ptz_timeout",
			Msg: fmt.Sprintf("%s超时：摄像头在 %s 内没有响应", what, ptzCapsTimeout)})
	default:
		writeErr(w, err)
	}
}

// shortDeviceCode keeps the useful part of "miotspec: device error code: code -3:
// {...}" and drops the raw JSON body, which is kilobytes of property dump.
func shortDeviceCode(err error) string {
	msg := err.Error()
	i := strings.Index(msg, "code ")
	if i < 0 {
		i = 0
	}
	if len(msg) > i+12 {
		return msg[i : i+12]
	}
	return msg[i:]
}
