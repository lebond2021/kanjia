package httpapi

import (
	"net/http"
	"strings"
	"testing"
)

func TestMetricsNeedsAuth(t *testing.T) {
	h := newHarness(t)
	res, err := h.srv.Client().Get(h.srv.URL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated scrape: status=%d, want 401", res.StatusCode)
	}
}

func TestMetricsRendersExposition(t *testing.T) {
	h := newHarness(t)
	token := h.login(t)

	req, err := http.NewRequest(http.MethodGet, h.srv.URL+"/metrics", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := h.srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status=%d, want 200", res.StatusCode)
	}
	if ct := res.Header.Get("Content-Type"); !strings.Contains(ct, "text/plain") {
		t.Fatalf("content type %q, want text/plain", ct)
	}

	var b strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := res.Body.Read(buf)
		b.Write(buf[:n])
		if err != nil {
			break
		}
	}
	body := b.String()

	// The harness has no runtime attached, so the process-level series are what
	// must be present; the per-lens series only exist on a live daemon.
	for _, want := range []string{
		"# TYPE kanjia_build_info gauge",
		"kanjia_build_info{version=",
		"# TYPE kanjia_uptime_seconds gauge",
		"kanjia_uptime_seconds ",
		"# TYPE kanjia_alerts_open gauge",
		"kanjia_alerts_open 0",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("exposition is missing %q\n%s", want, body)
		}
	}
	if strings.Contains(body, "kanjia_camera_status") {
		t.Fatal("camera series rendered without a runtime")
	}
	// Every sample line must be `name value` or `name{labels} value`.
	for _, line := range strings.Split(body, "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !strings.HasSuffix(line, " 0") && !strings.HasSuffix(line, " 1") &&
			!strings.ContainsAny(line, "0123456789") {
			t.Fatalf("sample line has no value: %q", line)
		}
	}
}

func TestLabelEsc(t *testing.T) {
	cases := map[string]string{
		"plain":            "plain",
		`back\slash`:       `back\\slash`,
		`say "hi"`:         `say \"hi\"`,
		"two\nlines":       `two\nlines`,
		"镜头 #1 中文":        "镜头 #1 中文",
		`mix \ " and \n`:   `mix \\ \" and \\n`,
	}
	for in, want := range cases {
		if got := labelEsc(in); got != want {
			t.Fatalf("labelEsc(%q)=%q, want %q", in, got, want)
		}
	}
}

func TestSortedKeys(t *testing.T) {
	got := sortedKeys(map[string]int{"c": 1, "a": 2, "b": 3})
	want := []string{"a", "b", "c"}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	if empty := sortedKeys(nil); len(empty) != 0 {
		t.Fatalf("nil map gave %v", empty)
	}
}
