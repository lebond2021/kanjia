package whep

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"kanjia/internal/media"
)

// TestAnswerNormalizesA trimmed offer covers the field failure: the handler
// sends the body through strings.TrimSpace, which drops the trailing CRLF that
// pion's SDP parser needs.
func TestAnswerNormalizesA_TrimmedOffer(t *testing.T) {
	raw, err := os.ReadFile("testdata/chrome-offer.sdp")
	if err != nil {
		t.Skip("no captured offer")
	}
	offer := strings.TrimSpace(string(raw))
	if strings.HasSuffix(offer, "\n") {
		t.Fatal("fixture should be trimmed")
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
	answer, err := s.Answer(ctx, "cam#1", 720, src, offer)
	if err != nil {
		t.Fatalf("answer: %v", err)
	}
	if !strings.HasPrefix(answer, "v=0") {
		t.Fatalf("answer = %q", answer[:min(12, len(answer))])
	}
}
