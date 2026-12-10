package runtime

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// These tests drive the real frame reader against real files produced by ffmpeg.
// They are the only place in the suite where a real decoder is involved; the
// recogniser is not, because the ONNX models are not part of the repository. The
// evidence they give is therefore "the media path behaves like this on synthetic
// recordings", not "face recognition works on a real camera" — the report says so
// explicitly.
//
// When ffmpeg is absent the tests skip instead of passing: a skipped test is
// visible in the output, a silently green one is not.

func requireFFmpeg(t *testing.T) string {
	t.Helper()
	path, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed; media path tests did not run")
	}
	return path
}

// makeClip writes a short synthetic H.264 clip and returns its path.
func makeClip(t *testing.T, ffmpeg, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "seg.mp4")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpeg, "-y", "-loglevel", "error",
		"-f", "lavfi", "-i", "testsrc=size=320x240:rate=10", "-t", "3",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg could not make a clip: %v: %s", err, out)
	}
	return path
}

// TestFrameAtReadsARealRecording is the happy path: a frame comes out of a real
// MP4 at a real offset, with the dimensions the file actually has.
func TestFrameAtReadsARealRecording(t *testing.T) {
	ffmpeg := requireFFmpeg(t)
	r := newTestRuntime(t)
	r.cfg.FFmpeg = ffmpeg
	dir := t.TempDir()
	clip := makeClip(t, ffmpeg, dir)

	rgb, w, h, err := r.frameAt(context.Background(), clip, 1.0)
	if err != nil {
		t.Fatalf("frameAt: %v", err)
	}
	if w != 320 || h != 240 {
		t.Errorf("frame = %dx%d, want 320x240", w, h)
	}
	if len(rgb) != w*h*3 {
		t.Errorf("rgb buffer = %d bytes, want %d", len(rgb), w*h*3)
	}
}

// TestFrameAtPastTheEndIsNotAnError pins the "no picture" case: ffmpeg exits 0
// and writes nothing, and the reader has to turn that into a retryable failure
// rather than a zero-length frame.
func TestFrameAtPastTheEndIsNotAnError(t *testing.T) {
	ffmpeg := requireFFmpeg(t)
	r := newTestRuntime(t)
	r.cfg.FFmpeg = ffmpeg
	dir := t.TempDir()
	clip := makeClip(t, ffmpeg, dir)

	_, _, _, err := r.frameAt(context.Background(), clip, 30.0)
	if err == nil {
		t.Fatal("want an error when seeking past the end of the recording")
	}
	if got := classifyScanFailure(err, r.scanFailureEnv()); got.Reason != "io_timeout" || got.Permanent {
		t.Fatalf("classify = %+v, want retryable io_timeout", got)
	}
}

// TestFrameAtTellsAnOpenSegmentFromABrokenOne is the case that made the old
// classifier dangerous: ffmpeg says "moov atom not found" both for an MP4 the
// recorder has not finished writing and for one that is damaged. Only the file's
// age separates them, and getting it wrong either abandons a live recording or
// retries a broken one forever.
func TestFrameAtTellsAnOpenSegmentFromABrokenOne(t *testing.T) {
	ffmpeg := requireFFmpeg(t)
	r := newTestRuntime(t)
	r.cfg.FFmpeg = ffmpeg
	dir := t.TempDir()
	// A file with no moov atom at all, which is what an unfinished segment looks
	// like from the outside.
	broken := filepath.Join(dir, "e1-0.mp4")
	if err := os.WriteFile(broken, []byte("not an mp4 yet"), 0o600); err != nil {
		t.Fatalf("write broken segment: %v", err)
	}

	// Fresh: the recorder may still be appending. Not corruption.
	_, _, _, err := r.frameAt(context.Background(), broken, 0)
	if err == nil {
		t.Fatal("want an error for a segment without a moov atom")
	}
	if got := classifyScanFailure(err, r.scanFailureEnv()); got.Reason != "segment_pending" || got.Permanent {
		t.Fatalf("fresh file classify = %+v, want retryable segment_pending", got)
	}

	// Same bytes, an hour old: nothing is writing to it any more, so it is damage.
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(broken, old, old); err != nil {
		t.Fatalf("age the file: %v", err)
	}
	_, _, _, err = r.frameAt(context.Background(), broken, 0)
	if err == nil {
		t.Fatal("want an error for a damaged segment")
	}
	if got := classifyScanFailure(err, r.scanFailureEnv()); got.Reason != "corrupt" || !got.Permanent {
		t.Fatalf("aged file classify = %+v, want permanent corrupt", got)
	}
}

// TestFrameAtMissingAndEmptyFiles covers the two remaining shapes an operator
// actually hits: the file the index points at is gone, or it is zero bytes
// because the recorder died before the first write.
func TestFrameAtMissingAndEmptyFiles(t *testing.T) {
	ffmpeg := requireFFmpeg(t)
	r := newTestRuntime(t)
	r.cfg.FFmpeg = ffmpeg
	dir := t.TempDir()

	_, _, _, err := r.frameAt(context.Background(), filepath.Join(dir, "gone.mp4"), 0)
	if err == nil {
		t.Fatal("want an error for a missing file")
	}
	if got := classifyScanFailure(err, r.scanFailureEnv()); got.Reason != "io_timeout" || got.Permanent {
		t.Fatalf("missing file classify = %+v, want retryable io_timeout", got)
	}

	empty := filepath.Join(dir, "empty.mp4")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatalf("write empty file: %v", err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(empty, old, old); err != nil {
		t.Fatalf("age the file: %v", err)
	}
	_, _, _, err = r.frameAt(context.Background(), empty, 0)
	if err == nil {
		t.Fatal("want an error for an empty file")
	}
	if got := classifyScanFailure(err, r.scanFailureEnv()); got.Reason != "corrupt" || !got.Permanent {
		t.Fatalf("empty file classify = %+v, want permanent corrupt", got)
	}
}
