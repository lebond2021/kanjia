package httpapi

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"kanjia/internal/onvif"
)

// handleONVIFDiscover probes the LAN for ONVIF cameras. It is deliberately
// short-lived: WS-Discovery answers in well under a second on a home network,
// and a request that hangs is worse than one that finds nothing.
func (s *Server) handleONVIFDiscover(w http.ResponseWriter, r *http.Request) {
	timeout := 3
	if v := r.URL.Query().Get("timeout"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 8 {
			timeout = n
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(timeout)*time.Second)
	defer cancel()
	devices, err := onvif.Discover(ctx, time.Duration(timeout)*time.Second)
	if err != nil {
		writeErr(w, errBadGateway("ONVIF 搜索失败："+err.Error()))
		return
	}
	if devices == nil {
		devices = []onvif.Device{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "devices": devices, "count": len(devices)})
}

type onvifStreamPayload struct {
	XAddr    string `json:"xaddr"`
	Username string `json:"username"`
	Password string `json:"password"`
}

// handleONVIFStream turns a device address plus credentials into a playable
// RTSP URL. The URL is what the add-camera dialog needs; nothing is stored here.
func (s *Server) handleONVIFStream(w http.ResponseWriter, r *http.Request) {
	var p onvifStreamPayload
	if err := decodeJSON(w, r, &p); err != nil {
		writeErr(w, err)
		return
	}
	p.XAddr = strings.TrimSpace(p.XAddr)
	if !strings.HasPrefix(p.XAddr, "http://") && !strings.HasPrefix(p.XAddr, "https://") {
		writeErr(w, errBadRequest("xaddr must be an http(s) device service URL"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	uri, err := onvif.StreamURI(ctx, p.XAddr, p.Username, p.Password)
	if err != nil {
		writeErr(w, errBadGateway(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "uri": uri})
}
