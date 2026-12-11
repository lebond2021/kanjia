package rtspsource

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// fakeFFprobe writes a shell script that prints the given JSON, so the parser
// can be tested without a camera. The parser bug this guards against was real:
// ffprobe's flat printer emits codec_name before codec_type, and the first
// version of Probe read the columns in the requested order — every camera was
// rejected with "no H.264/H.265 video stream".
func fakeFFprobe(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "ffprobe")
	script := "#!/bin/sh\ncat <<'JSON'\n" + body + "\nJSON\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake ffprobe: %v", err)
	}
	return path
}

func TestProbeReadsVideoAndAudioFromJSON(t *testing.T) {
	bin := fakeFFprobe(t, `{"streams":[
		{"codec_type":"video","codec_name":"h264","width":1280,"height":720,"avg_frame_rate":"25/1"},
		{"codec_type":"audio","codec_name":"aac"}]}`)

	info, err := Probe(context.Background(), bin, "rtsp://example/cam")
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if info.Codec != 1 { // media.CodecH264
		t.Fatalf("codec = %v, want H.264", info.Codec)
	}
	if info.Width != 1280 || info.Height != 720 || info.FPS != 25 {
		t.Fatalf("geometry = %dx%d @%v, want 1280x720 @25", info.Width, info.Height, info.FPS)
	}
	if !info.Audio || info.AudioCodec != "aac" {
		t.Fatalf("audio = %v/%q, want true/\"aac\"", info.Audio, info.AudioCodec)
	}
}

func TestProbeSaysSoWhenTheCameraHasNoSound(t *testing.T) {
	bin := fakeFFprobe(t, `{"streams":[
		{"codec_type":"video","codec_name":"hevc","width":640,"height":360,"avg_frame_rate":"20/1"}]}`)

	info, err := Probe(context.Background(), bin, "rtsp://example/cam")
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if info.Audio {
		t.Fatalf("audio = true for a video-only camera")
	}
}

func TestProbeRejectsAStreamWithNoVideo(t *testing.T) {
	bin := fakeFFprobe(t, `{"streams":[{"codec_type":"audio","codec_name":"aac"}]}`)

	if _, err := Probe(context.Background(), bin, "rtsp://example/cam"); err == nil {
		t.Fatalf("Probe accepted an audio-only stream")
	}
}
