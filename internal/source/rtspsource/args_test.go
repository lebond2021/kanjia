package rtspsource

import (
	"slices"
	"strings"
	"testing"

	"kanjia/internal/media"
)

// An RTSP camera sends SPS/PPS in the SDP, not in the stream, and the raw
// h264/hevc muxer writes no extradata. Without dump_extra the recorder sees
// HasParams=false on every keyframe, refuses to open a segment, and the camera
// records nothing at all. This test exists because that failure is silent: the
// process runs, the log fills with "no parameter sets in keyframe", and the
// recordings tree stays empty.
func TestArgsPutParameterSetsBeforeEveryKeyframe(t *testing.T) {
	s := New(Config{URL: "rtsp://127.0.0.1:8554/cam", Transport: "tcp"})
	for _, codec := range []media.Codec{media.CodecH264, media.CodecH265} {
		args := s.ffmpegArgs(codec)

		i := slices.Index(args, "-bsf:v")
		if i < 0 || i+1 >= len(args) {
			t.Fatalf("%s: no -bsf:v in %v", codec, args)
		}
		if args[i+1] != "dump_extra=freq=keyframe" {
			t.Fatalf("%s: bitstream filter = %q, want dump_extra=freq=keyframe", codec, args[i+1])
		}
		// It must run before the muxer, otherwise ffmpeg has already framed
		// the output and the filter has nothing to prepend to.
		if f := slices.Index(args, "-f"); f >= 0 && f < i {
			t.Fatalf("%s: -f comes before the bitstream filter: %v", codec, args)
		}
		// The whole point is that this path never re-encodes.
		if c := slices.Index(args, "-c:v"); c < 0 || c+1 >= len(args) || args[c+1] != "copy" {
			t.Fatalf("%s: video codec must stay copy, got %v", codec, args)
		}
	}
}

func TestArgsPickTheMuxerThatMatchesTheCodec(t *testing.T) {
	s := New(Config{URL: "rtsp://127.0.0.1:8554/cam", Transport: "tcp"})
	cases := map[media.Codec]string{media.CodecH264: "h264", media.CodecH265: "hevc"}
	for codec, want := range cases {
		args := s.ffmpegArgs(codec)
		f := slices.Index(args, "-f")
		if f < 0 || f+1 >= len(args) {
			t.Fatalf("%s: no -f in %v", codec, args)
		}
		if args[f+1] != want {
			t.Fatalf("%s: muxer = %q, want %q", codec, args[f+1], want)
		}
	}
}

func TestArgsUseTheConfiguredTransport(t *testing.T) {
	s := New(Config{URL: "rtsp://127.0.0.1:8554/cam", Transport: "udp"})
	args := s.ffmpegArgs(media.CodecH264)
	i := slices.Index(args, "-rtsp_transport")
	if i < 0 || i+1 >= len(args) || args[i+1] != "udp" {
		t.Fatalf("transport not honoured: %v", args)
	}
	if !strings.Contains(strings.Join(args, " "), "rtsp://127.0.0.1:8554/cam") {
		t.Fatalf("url missing from %v", args)
	}
}
