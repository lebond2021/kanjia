package httpapi

import (
	"log/slog"
	"net/http"
	"testing"
)

// KJ-R16-004: "this lens has no frame yet" is a normal answer, not a server
// fault. It must not be logged as an error, or a healthy install with idle
// lenses reports ERRORs on every restart and the ERROR counter stops meaning
// anything.
func TestStatusLevelKeepsPreviewNotReadyQuiet(t *testing.T) {
	cases := []struct {
		status int
		path   string
		want   slog.Level
	}{
		{http.StatusServiceUnavailable, "/api/preview", slog.LevelInfo},
		{http.StatusServiceUnavailable, "/api/cameras", slog.LevelError},
		{http.StatusInternalServerError, "/api/preview", slog.LevelError},
		{http.StatusNotFound, "/api/preview", slog.LevelWarn},
		{http.StatusOK, "/api/preview", slog.LevelDebug},
		{statusClientClosed, "/api/live", slog.LevelDebug},
	}
	for _, tc := range cases {
		if got := statusLevel(tc.status, tc.path); got != tc.want {
			t.Errorf("statusLevel(%d, %q) = %v, want %v", tc.status, tc.path, got, tc.want)
		}
	}
}
