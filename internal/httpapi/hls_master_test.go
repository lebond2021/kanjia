package httpapi

import (
	"net/http"
	"strings"
	"testing"

	"kanjia/internal/runtime"
)

// The master playlist is the only place a player learns which rungs exist, so
// its shape is a contract: one STREAM-INF per ladder entry, relative variant
// URIs, and no audio codec it cannot promise.
func TestHLSMasterListsEveryRung(t *testing.T) {
	h := newHarness(t)
	token := h.login(t)
	res, body := h.rawGet(t, "/hls/cam%231/master.m3u8?t="+token)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status %d", res.StatusCode)
	}
	if ct := res.Header.Get("Content-Type"); !strings.Contains(ct, "mpegurl") {
		t.Fatalf("content-type %q", ct)
	}
	text := string(body)
	if !strings.HasPrefix(text, "#EXTM3U") {
		t.Fatalf("missing header: %q", text)
	}
	if got := strings.Count(text, "#EXT-X-STREAM-INF:"); got != len(runtime.HLSVariants) {
		t.Fatalf("stream-inf count %d, want %d", got, len(runtime.HLSVariants))
	}
	for _, v := range runtime.HLSVariants {
		want := "h264-" + itoa(int64(v.Height)) + "/index.m3u8"
		if !strings.Contains(text, want) {
			t.Errorf("missing variant %s in\n%s", want, text)
		}
	}
	// A master that names mp4a for a lens with no microphone is a lie the
	// player acts on; the variant playlist is where the truth lives.
	if strings.Contains(text, "mp4a") {
		t.Errorf("master should not promise an audio codec:\n%s", text)
	}
}

func TestHLSMasterNeedsAuth(t *testing.T) {
	h := newHarness(t)
	res, _ := h.rawGet(t, "/hls/cam1/master.m3u8")
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401", res.StatusCode)
	}
}

// BANDWIDTH has to be a peak a player can trust, so it must exceed the encoder
// budget it describes.
func TestHLSMasterBandwidthCoversTheEncoder(t *testing.T) {
	h := newHarness(t)
	token := h.login(t)
	_, body := h.rawGet(t, "/hls/cam1/master.m3u8?t="+token)
	text := string(body)
	for _, v := range runtime.HLSVariants {
		bw := (v.Kbps + 64) * 1150
		if !strings.Contains(text, "BANDWIDTH="+itoa(int64(bw))) {
			t.Errorf("rung %d: missing BANDWIDTH=%d in\n%s", v.Height, bw, text)
		}
	}
}
