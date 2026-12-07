package whep

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"

	"kanjia/internal/media"
)

func quietConfig(audio bool) Config {
	return Config{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		FFmpeg: "ffmpeg",
		Audio:  audio,
		TranscodeArgs: func(int) []string {
			return []string{"-an", "-c:v", "libx264", "-f", "h264"}
		},
	}
}

// offerFromBrowser builds the SDP a page sends: one recvonly video transceiver,
// plus a recvonly audio transceiver when the page asks for sound.
func offerFromBrowser(t *testing.T, withAudio bool) string {
	t.Helper()
	pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatalf("peer connection: %v", err)
	}
	defer pc.Close()
	if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo,
		webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}); err != nil {
		t.Fatalf("video transceiver: %v", err)
	}
	if withAudio {
		if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeAudio,
			webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}); err != nil {
			t.Fatalf("audio transceiver: %v", err)
		}
	}
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		t.Fatalf("create offer: %v", err)
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(offer); err != nil {
		t.Fatalf("set local: %v", err)
	}
	select {
	case <-gathered:
	case <-time.After(3 * time.Second):
		t.Fatal("ice gathering timed out")
	}
	return pc.LocalDescription().SDP
}

func TestAnswerCarriesOpusWhenAsked(t *testing.T) {
	s := New(quietConfig(true))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	src := stubSource{ch: make(chan media.Frame, 4)}
	answer, err := s.Answer(ctx, "cam#1", 720, src, offerFromBrowser(t, true))
	if err != nil {
		t.Fatalf("answer: %v", err)
	}
	if !strings.Contains(answer, "m=audio") {
		t.Fatalf("answer has no audio m-line:\n%s", answer)
	}
	if !strings.Contains(strings.ToLower(answer), "opus/48000") {
		t.Fatalf("answer does not offer opus:\n%s", answer)
	}
}

// audioSection returns the m=audio block of an SDP, or "" when there is none.
func audioSection(sdp string) string {
	i := strings.Index(sdp, "m=audio")
	if i < 0 {
		return ""
	}
	rest := sdp[i:]
	if j := strings.Index(rest[1:], "\nm="); j >= 0 {
		return rest[:j+1]
	}
	return rest
}

func TestAnswerStaysMuteWhenAudioIsOff(t *testing.T) {
	s := New(quietConfig(false))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	src := stubSource{ch: make(chan media.Frame, 4)}
	answer, err := s.Answer(ctx, "cam#1", 720, src, offerFromBrowser(t, true))
	if err != nil {
		t.Fatalf("answer: %v", err)
	}
	// The offer asked for audio; the answer must not carry it.
	sec := audioSection(answer)
	if sec != "" && !strings.Contains(sec, "a=inactive") && !strings.HasPrefix(sec, "m=audio 0") {
		t.Fatalf("audio was negotiated while disabled:\n%s", sec)
	}
}

func TestAudioGapFollowsArrivalTime(t *testing.T) {
	const ms = int64(time.Millisecond / time.Microsecond)
	cases := []struct {
		name             string
		last, pts        int64
		wantMilliseconds float64
	}{
		{"first packet", 0, 1_000_000, 20},
		{"clock went back", 2_000_000, 1_000_000, 20},
		{"same stamp", 1_000_000, 1_000_000, 20},
		{"normal packet", 1_000_000, 1_000_000 + 20*ms, 20},
		{"one packet dropped", 1_000_000, 1_000_000 + 40*ms, 40},
		{"too short", 1_000_000, 1_000_000 + 1*ms, 20},
		{"long pause", 1_000_000, 1_000_000 + 900*ms, 20},
	}
	for _, c := range cases {
		got := audioGap(c.last, c.pts).Seconds() * 1000
		if got < c.wantMilliseconds-0.01 || got > c.wantMilliseconds+0.01 {
			t.Errorf("%s: got %.1fms, want %.0fms", c.name, got, c.wantMilliseconds)
		}
	}
}
