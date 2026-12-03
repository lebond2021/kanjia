package whep

import (
	"context"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"kanjia/internal/media"
)

// stubSource satisfies FrameSource without touching a camera.
type stubSource struct{ ch chan media.Frame }

func (s stubSource) Frames(ctx context.Context) (<-chan media.Frame, func(), error) {
	return s.ch, func() { close(s.ch) }, nil
}

// TestAnswerWithCapturedOffer runs the real code path with the real browser
// offer, so a failure points at Answer rather than at our HTTP plumbing.
func TestAnswerWithCapturedOffer(t *testing.T) {
	raw, err := os.ReadFile("testdata/chrome-offer.sdp")
	if err != nil {
		t.Skip("no captured offer")
	}
	s := New(Config{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		FFmpeg: "ffmpeg",
		TranscodeArgs: func(int) []string {
			return []string{"-an", "-c:v", "libx264", "-f", "h264"}
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	src := stubSource{ch: make(chan media.Frame, 4)}
	answer, err := s.Answer(ctx, "cam#1", 720, src, string(raw))
	if err != nil {
		t.Fatalf("answer: %v", err)
	}
	if answer == "" {
		t.Fatal("empty answer")
	}
	if got := s.Active(); got["cam#1"] != 1 {
		t.Fatalf("active = %v", got)
	}
	// The HTTP handler cancels its request context as soon as it returns; the
	// session must survive that.
	cancel()
	time.Sleep(200 * time.Millisecond)
	if got := s.Active(); got["cam#1"] != 1 {
		t.Fatalf("session died with the request context: %v", got)
	}
}
