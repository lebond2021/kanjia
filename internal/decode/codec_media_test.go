package decode

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// The decoder used to hardcode "-f hevc". ffmpeg's hevc demuxer does not
// reject an H.264 stream: it consumes the bytes and never produces a picture,
// so every H.264 camera decoded to nothing - no error, no frames, motion and
// AI silently dead while recording carried on. These two tests are the
// regression: both codecs must yield frames from the same code path.

func requireFFmpeg(t *testing.T) string {
	t.Helper()
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed: the codec choice cannot be exercised")
	}
	return ff
}

// elementaryStream encodes two seconds of test picture straight into an Annex-B
// elementary stream, with the parameter sets repeated in front of every
// keyframe.
//
// repeat-headers is required for the same reason the RTSP source needs
// dump_extra: the raw h264/hevc muxer writes no extradata, so a stream without
// in-band SPS/PPS is undecodable no matter which demuxer reads it.
func elementaryStream(t *testing.T, ffmpeg, encoder, muxer string, extra ...string) []byte {
	t.Helper()
	dir := t.TempDir()
	es := filepath.Join(dir, "out.es")

	args := []string{"-v", "error", "-y", "-f", "lavfi", "-i", "testsrc2=size=320x240:rate=25",
		"-t", "2", "-c:v", encoder, "-preset", "ultrafast", "-pix_fmt", "yuv420p"}
	args = append(args, extra...)
	args = append(args, "-f", muxer, es)
	if out, err := exec.Command(ffmpeg, args...).CombinedOutput(); err != nil {
		t.Skipf("cannot encode with %s: %v: %s", encoder, err, out)
	}
	data, err := os.ReadFile(es)
	if err != nil {
		t.Fatalf("read %s: %v", es, err)
	}
	if len(data) == 0 {
		t.Fatal("empty elementary stream")
	}
	return data
}

// decodeOnce starts an extractor, feeds the fixture the way a camera feeds the
// decoder, and returns the first frame.
//
// The feed has to be paced. The decoder runs ffmpeg with -fflags nobuffer,
// which skips the input buffering the stream probe relies on; handed the whole
// file in one write followed by silence, ffmpeg gives up with "cannot determine
// format of input stream after EOF" and emits nothing. A live source never
// behaves that way, so neither does the test.
func decodeOnce(t *testing.T, ffmpeg string, stream []byte) Frame {
	t.Helper()
	e := New(Options{FFmpeg: ffmpeg, Width: 320, Height: 240, FPS: 5,
		Logger: slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))})
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	e.Start(ctx)
	defer e.Close()

	go func() {
		const chunk = 32 * 1024
		// Keep the input flowing until the frame arrives. A camera streams
		// continuously; ffmpeg with -fflags nobuffer needs that, and a single
		// burst followed by silence produces no picture at all.
		for ctx.Err() == nil {
			for off := 0; off < len(stream); off += chunk {
				end := off + chunk
				if end > len(stream) {
					end = len(stream)
				}
				// The flag only decides whether a damaged GOP is skipped; the
				// decoder still sees the real stream, so marking every chunk
				// keeps the test from racing the extractor's own skip state.
				e.Write(stream[off:end], true)
				time.Sleep(20 * time.Millisecond)
			}
		}
	}()

	select {
	case f := <-e.Frames():
		return f
	case <-ctx.Done():
		t.Fatal("no frame decoded: the demuxer does not match the stream")
		return Frame{}
	}
}

func TestExtractorDecodesH264(t *testing.T) {
	ff := requireFFmpeg(t)
	stream := elementaryStream(t, ff, "libx264", "h264", "-g", "25", "-x264-params", "repeat-headers=1")
	if !bytes.Contains(stream, []byte{0, 0, 1, 0x67}) {
		t.Fatalf("the H.264 fixture carries no SPS: %d bytes", len(stream))
	}
	f := decodeOnce(t, ff, stream)
	if f.W != 320 || f.H != 240 || len(f.RGB) != 320*240*3 {
		t.Fatalf("frame = %dx%d with %d bytes, want 320x240x3", f.W, f.H, len(f.RGB))
	}
}

func TestExtractorDecodesHEVC(t *testing.T) {
	ff := requireFFmpeg(t)
	stream := elementaryStream(t, ff, "libx265", "hevc", "-x265-params", "repeat-headers=1:keyint=25")
	if !bytes.Contains(stream, []byte{0, 0, 1, 0x40}) {
		t.Fatalf("the HEVC fixture carries no VPS: %d bytes", len(stream))
	}
	f := decodeOnce(t, ff, stream)
	if f.W != 320 || f.H != 240 || len(f.RGB) != 320*240*3 {
		t.Fatalf("frame = %dx%d with %d bytes, want 320x240x3", f.W, f.H, len(f.RGB))
	}
}
