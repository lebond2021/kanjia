package whep

import (
	"os"
	"testing"

	"github.com/pion/webrtc/v4"
)

// TestChromeOfferParses guards the exact failure we saw in the field: the
// browser sends a valid offer, the server reports "failed to unmarshal SDP:
// EOF". Reading a captured offer here tells apart "pion cannot parse it" from
// "our own plumbing truncated it".
func TestChromeOfferParses(t *testing.T) {
	raw, err := os.ReadFile("testdata/chrome-offer.sdp")
	if err != nil {
		t.Skip("no captured offer")
	}
	m := &webrtc.MediaEngine{}
	if err := m.RegisterDefaultCodecs(); err != nil {
		t.Fatalf("register: %v", err)
	}
	api := webrtc.NewAPI(webrtc.WithMediaEngine(m))
	pc, err := api.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatalf("pc: %v", err)
	}
	defer pc.Close()
	if _, err := pc.AddTrack(newTestTrack(t)); err != nil {
		t.Fatalf("track: %v", err)
	}
	err = pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: string(raw)})
	if err != nil {
		t.Fatalf("set offer: %v", err)
	}
	if _, err := pc.CreateAnswer(nil); err != nil {
		t.Fatalf("answer: %v", err)
	}
}

func newTestTrack(t *testing.T) *webrtc.TrackLocalStaticSample {
	t.Helper()
	tr, err := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{
		MimeType: webrtc.MimeTypeH264, ClockRate: 90000,
	}, "video", "test")
	if err != nil {
		t.Fatalf("new track: %v", err)
	}
	return tr
}
