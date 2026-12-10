package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"kanjia/internal/runtime"
	"kanjia/internal/xiaomi/miotspec"
)

// ptzLive answers the capability query with whatever the test asked for.
type ptzLive struct {
	Live
	err  error
	caps runtime.PTZCapabilities
}

func (p *ptzLive) PTZCapabilities(ctx context.Context, lens string) (runtime.PTZCapabilities, error) {
	return p.caps, p.err
}

func (p *ptzLive) PTZ(ctx context.Context, lens string, req runtime.PTZRequest) error {
	return p.err
}

// A device that answers "no" is not a server bug, and the user has to be told
// what happened. Before this, every failure came back as 500 with the raw cloud
// text, which is where KJ-R07-004 came from: 6.2 s and then nothing usable.
func TestPTZDeviceCodeIsNotAServerError(t *testing.T) {
	live := &ptzLive{err: errors.New("miotspec: device error code: code -3: {\"result\":[]}")}
	h := newHarnessWith(t, live)
	token := h.login(t)

	resp, body := h.do(t, "GET", "/api/ptz/cam1%231", token, nil)
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502: %v", resp.StatusCode, body)
	}
	if body["code"] != "ptz_unavailable" {
		t.Fatalf("code = %v, want ptz_unavailable", body["code"])
	}
	msg, _ := body["error"].(string)
	if !strings.Contains(msg, "code -3") {
		t.Fatalf("the message should quote the device code: %q", msg)
	}
	if strings.Contains(msg, `"result"`) {
		t.Fatalf("the message should not carry the raw property dump: %q", msg)
	}
}

func TestPTZAuthStillSaysLogInAgain(t *testing.T) {
	live := &ptzLive{err: miotspec.ErrAuth}
	h := newHarnessWith(t, live)
	token := h.login(t)

	resp, body := h.do(t, "GET", "/api/ptz/cam1%231", token, nil)
	if resp.StatusCode != http.StatusBadRequest || body["code"] != "xiaomi_auth" {
		t.Fatalf("want 400 xiaomi_auth, got %d %v", resp.StatusCode, body)
	}
}

func TestPTZTimeoutIsReportedAsATimeout(t *testing.T) {
	live := &ptzLive{err: context.DeadlineExceeded}
	h := newHarnessWith(t, live)
	token := h.login(t)

	resp, body := h.do(t, "GET", "/api/ptz/cam1%231", token, nil)
	if resp.StatusCode != http.StatusGatewayTimeout || body["code"] != "ptz_timeout" {
		t.Fatalf("want 504 ptz_timeout, got %d %v", resp.StatusCode, body)
	}
	if !strings.Contains(body["error"].(string), ptzCapsTimeout.String()) {
		t.Fatalf("the message should state the bound: %v", body["error"])
	}
}

// The capability read is bounded, so a cloud call that hangs cannot hold a
// request open for as long as the network wants.
func TestPTZCapabilitiesAreBounded(t *testing.T) {
	if ptzCapsTimeout <= 0 || ptzCapsTimeout > 10*time.Second {
		t.Fatalf("ptzCapsTimeout = %s, want a bound that a panel can wait for", ptzCapsTimeout)
	}
}

// The bound reaches the SDK: miotspec builds every request with
// http.NewRequestWithContext, so an expired context comes back wrapped in a
// *url.Error. The handler has to recognise that shape, otherwise a cloud call
// that timed out is reported as a broken camera.
func TestPTZTimeoutIsRecognisedThroughAURLWrapping(t *testing.T) {
	wrapped := &url.Error{Op: "Post", URL: "https://api.example.com/app/x", Err: context.DeadlineExceeded}
	live := &ptzLive{err: wrapped}
	h := newHarnessWith(t, live)
	token := h.login(t)

	resp, body := h.do(t, "GET", "/api/ptz/cam1%231", token, nil)
	if resp.StatusCode != http.StatusGatewayTimeout || body["code"] != "ptz_timeout" {
		t.Fatalf("want 504 ptz_timeout through url.Error, got %d %v", resp.StatusCode, body)
	}
}
