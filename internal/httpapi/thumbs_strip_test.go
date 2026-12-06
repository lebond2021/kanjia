package httpapi

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"testing"

	"kanjia/internal/runtime"
)

// stripLive answers the one method this endpoint uses and records the spec it
// was asked for, so the test can prove the query string survives parsing.
type stripLive struct {
	Live

	got    runtime.StripSpec
	called bool
	fail   error
}

func (s *stripLive) ThumbStrip(_ context.Context, spec runtime.StripSpec) (runtime.Strip, error) {
	s.got = spec
	s.called = true
	if s.fail != nil {
		return runtime.Strip{}, s.fail
	}
	cols := spec.Cols
	if cols <= 0 {
		cols = 12
	}
	return runtime.Strip{
		JPEG:   []byte{0xff, 0xd8, 0xff, 0xd9},
		Cols:   cols,
		CellW:  160,
		CellH:  90,
		CellMS: (spec.ToMS - spec.FromMS) / int64(cols),
		Frames: 9,
		Cached: true,
	}, nil
}

// rawGet is h.do without the JSON decode, for endpoints that answer bytes.
func (h *harness) rawGet(t *testing.T, path string) (*http.Response, []byte) {
	t.Helper()
	res, err := h.srv.Client().Get(h.srv.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res, data
}

func TestThumbStripEndpoint(t *testing.T) {
	live := &stripLive{}
	h := newHarnessWith(t, live)
	token := h.login(t)

	q := url.Values{}
	q.Set("lens", "14e50f073c83a0d2#2")
	q.Set("from", "1000")
	q.Set("to", "86401000")
	q.Set("cols", "16")
	q.Set("t", token)

	res, data := h.rawGet(t, "/api/thumbs/strip?"+q.Encode())
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", res.StatusCode, data)
	}
	if got := res.Header.Get("Content-Type"); got != "image/jpeg" {
		t.Errorf("content type = %q, want image/jpeg", got)
	}
	if got := res.Header.Get("X-Strip-Cols"); got != "16" {
		t.Errorf("X-Strip-Cols = %q, want 16", got)
	}
	if got := res.Header.Get("X-Strip-Frames"); got != "9" {
		t.Errorf("X-Strip-Frames = %q, want 9", got)
	}
	if got := res.Header.Get("X-Strip-Cached"); got != "1" {
		t.Errorf("X-Strip-Cached = %q, want 1", got)
	}
	if len(data) != 4 || data[0] != 0xff || data[1] != 0xd8 {
		t.Errorf("body = %v, want the JPEG bytes", data)
	}
	if !live.called {
		t.Fatal("ThumbStrip was never called")
	}
	if live.got.Lens != "14e50f073c83a0d2#2" {
		t.Errorf("lens = %q, the '#' must survive decoding", live.got.Lens)
	}
	if live.got.FromMS != 1000 || live.got.ToMS != 86401000 || live.got.Cols != 16 {
		t.Errorf("spec = %+v, want from=1000 to=86401000 cols=16", live.got)
	}
}

func TestThumbStripRejectsBadQueries(t *testing.T) {
	live := &stripLive{}
	h := newHarnessWith(t, live)
	token := h.login(t)

	for _, tc := range []struct{ name, path string }{
		{"no lens", "/api/thumbs/strip?from=0&to=1000&t=" + token},
		{"bad from", "/api/thumbs/strip?lens=l&from=abc&to=1000&t=" + token},
		{"bad to", "/api/thumbs/strip?lens=l&from=0&to=xyz&t=" + token},
		{"backwards", "/api/thumbs/strip?lens=l&from=5000&to=1000&t=" + token},
		{"a week", "/api/thumbs/strip?lens=l&from=0&to=604800000&t=" + token},
	} {
		res, data := h.rawGet(t, tc.path)
		if res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400 (%s)", tc.name, res.StatusCode, data)
		}
	}
	if live.called {
		t.Error("a rejected query must not reach the runtime")
	}
}

// The page paints the strip as an <img>, which cannot set headers: the token
// has to work from the query string like the other media endpoints.
func TestThumbStripAcceptsQueryToken(t *testing.T) {
	h := newHarnessWith(t, &stripLive{})
	token := h.login(t)

	res, data := h.rawGet(t, "/api/thumbs/strip?lens=l&from=0&to=86400000&t="+url.QueryEscape(token))
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", res.StatusCode, data)
	}
	res, _ = h.rawGet(t, "/api/thumbs/strip?lens=l&from=0&to=86400000&t=not-a-token")
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 for a bad token", res.StatusCode)
	}
}

// Without a running side the endpoint must say so instead of returning an empty
// picture the page would cache.
func TestThumbStripWithoutRuntime(t *testing.T) {
	h := newHarness(t)
	token := h.login(t)

	res, data := h.rawGet(t, "/api/thumbs/strip?lens=l&from=0&to=86400000&t="+url.QueryEscape(token))
	if res.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (%s)", res.StatusCode, data)
	}
}
