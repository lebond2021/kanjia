package httpapi

import (
	"net/http"
	"strings"
)

// handleStorage reports disk usage for the recording, cache and data volumes,
// plus per-lens totals and the projected days of headroom.
func (s *Server) handleStorage(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.buildStorageSummary(r.Context()))
}

// storageCheckPayload asks whether a directory is usable before it is saved.
type storageCheckPayload struct {
	Path string `json:"path"`
}

// handleStorageCheck validates a candidate directory for the settings page: it
// creates it if needed, then proves writability by writing a temp file.
func (s *Server) handleStorageCheck(w http.ResponseWriter, r *http.Request) {
	var body storageCheckPayload
	if err := decodeJSON(w, r, &body); err != nil {
		writeErr(w, err)
		return
	}
	p := strings.TrimSpace(body.Path)
	if p == "" {
		writeErr(w, errBadRequest("path is required"))
		return
	}
	clean, ok := cleanPath(p)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      false,
			"path":    p,
			"message": "必须填绝对路径，并且不能是 /",
		})
		return
	}
	created := false
	if _, err := statDir(clean); err != nil {
		if err := ensureDir(clean); err != nil {
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":      false,
				"path":    clean,
				"message": "创建目录失败：" + err.Error(),
			})
			return
		}
		created = true
	}
	res := inspectStorage(clean)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          res.Exists && res.Writable,
		"path":        clean,
		"created":     created,
		"exists":      res.Exists,
		"writable":    res.Writable,
		"total_bytes": res.TotalByte,
		"free_bytes":  res.FreeByte,
		"used_bytes":  res.UsedByte,
		"message":     res.Message,
	})
}
