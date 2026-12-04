package httpapi

import (
	"log/slog"
	"net/http"
	"strings"

	"kanjia/internal/logs"
)

// handleLogs answers "what has the daemon been complaining about" without a
// shell. It reads the ring buffer only: the files under <data_dir>/logs are
// there for grep, not for this endpoint.
func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	level := parseLogLevel(q.Get("level"))
	limit := int(queryInt64(q.Get("limit")))
	if limit <= 0 {
		limit = 200
	}
	if limit > 1000 {
		limit = 1000
	}
	resp := map[string]any{
		"ok":      true,
		"level":   strings.ToLower(level.String()),
		"limit":   limit,
		"count":   0,
		"entries": []logs.Entry{},
	}
	if s.d.Logs == nil {
		// A process built without the sink still gets a valid answer: an empty
		// list is a fact, a 500 is not.
		writeJSON(w, http.StatusOK, resp)
		return
	}
	entries := s.d.Logs.Snapshot(level, limit, q.Get("q"))
	if entries == nil {
		entries = []logs.Entry{}
	}
	resp["entries"] = entries
	resp["count"] = len(entries)
	resp["counts"] = s.d.Logs.Counts()
	resp["dir"] = s.d.Logs.Dir()
	writeJSON(w, http.StatusOK, resp)
}

func parseLogLevel(v string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "debug":
		return slog.LevelDebug
	case "info":
		return slog.LevelInfo
	case "error":
		return slog.LevelError
	default:
		// Warn is the useful default: it is the level that needs attention and
		// it fits on one screen.
		return slog.LevelWarn
	}
}
