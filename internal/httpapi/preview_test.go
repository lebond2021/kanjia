package httpapi

import (
	"net/http"
	"testing"

	"kanjia/internal/runtime"
	"kanjia/internal/store"
)

// previewLive answers the one method the preview handler uses.
type previewLive struct {
	Live
	buf []byte
	err error
}

func (p previewLive) PreviewJPEG(lens string) ([]byte, error) { return p.buf, p.err }

// KJ-R13-001: "no frame yet" is not "no such lens". The settings preview polls
// this endpoint, so a 404 during a normal restart turned into a permanently
// broken image and a console error.
//
// KJ-R16-004: the "not ready" answer is 503 with Retry-After, not 425 — 425
// means the client replayed TLS early data, which is a different thing and is
// cached and retried differently.
func TestPreviewDistinguishesNotReadyFromMissing(t *testing.T) {
	cases := []struct {
		name string
		live previewLive
		want int
	}{
		{"a frame", previewLive{buf: []byte{0xff, 0xd8, 0xff}}, http.StatusOK},
		{"no frame yet", previewLive{err: runtime.ErrPreviewNotReady}, http.StatusServiceUnavailable},
		{"no such lens", previewLive{err: store.ErrNotFound}, http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarnessWith(t, tc.live)
			token := h.login(t)
			resp, _ := h.do(t, http.MethodGet, "/api/preview?lens=cam%231", token, nil)
			defer resp.Body.Close()
			if resp.StatusCode != tc.want {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tc.want)
			}
			if tc.want == http.StatusServiceUnavailable {
				if got := resp.Header.Get("Retry-After"); got != "1" {
					t.Fatalf("Retry-After = %q, want 1", got)
				}
			}
			if tc.want == http.StatusOK && resp.Header.Get("Content-Type") != "image/jpeg" {
				t.Fatalf("content type = %q", resp.Header.Get("Content-Type"))
			}
		})
	}
}
