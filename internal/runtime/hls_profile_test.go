package runtime

import (
	"strings"
	"testing"

	"kanjia/internal/media"
)

func TestHLSProfileKey(t *testing.T) {
	cases := []struct {
		in   HLSProfile
		key  string
		suff string
	}{
		{HLSProfile{}, "", ""},
		{HLSProfile{Codec: "copy", Height: 720}, "", ""},
		{HLSProfile{Codec: "h264", Height: 720}, "h264-720", "-h264-720"},
		{HLSProfile{Codec: "h264"}, "h264-720", "-h264-720"},
		{HLSProfile{Codec: "h264", Height: 1080}, "h264-1080", "-h264-1080"},
	}
	for _, c := range cases {
		if got := c.in.key(); got != c.key {
			t.Errorf("%+v key = %q, want %q", c.in, got, c.key)
		}
		if got := c.in.suffix(); got != c.suff {
			t.Errorf("%+v suffix = %q, want %q", c.in, got, c.suff)
		}
	}
}

func TestHLSArgsCopyKeepsTheSourceCodec(t *testing.T) {
	args := strings.Join(hlsArgs(HLSProfile{}, media.CodecH265, "/tmp/hls/x", 2, 6, false), " ")
	for _, want := range []string{"-c copy", "-tag:v hvc1", "-hls_time 2", "-hls_list_size 6", "delete_segments"} {
		if !strings.Contains(args, want) {
			t.Errorf("copy args missing %q:\n%s", want, args)
		}
	}
	if strings.Contains(args, "libx264") {
		t.Errorf("copy args must not transcode:\n%s", args)
	}
	if !strings.Contains(args, "-f hevc") {
		t.Errorf("copy args should read the source as hevc:\n%s", args)
	}
}

func TestHLSArgsTranscodePinsH264(t *testing.T) {
	args := strings.Join(hlsArgs(HLSProfile{Codec: "h264", Height: 720}, media.CodecH265, "/tmp/hls/x-h264-720", 2, 6, false), " ")
	for _, want := range []string{
		"-vf scale=-2:720",
		"-c:v libx264",
		"-tag:v avc1",
		"-force_key_frames expr:gte(t,n_forced*2)",
		"/tmp/hls/x-h264-720/seg%d.m4s",
	} {
		if !strings.Contains(args, want) {
			t.Errorf("transcode args missing %q:\n%s", want, args)
		}
	}
	if strings.Contains(args, "-c copy") {
		t.Errorf("transcode args must not copy:\n%s", args)
	}
}

func TestHLSProfileTranscode(t *testing.T) {
	if (HLSProfile{}).transcode() {
		t.Error("zero profile should copy")
	}
	if !(HLSProfile{Codec: "h264", Height: 720}).transcode() {
		t.Error("h264 profile should transcode")
	}
}

func TestHLSArgsCarriesAudioWhenAsked(t *testing.T) {
	args := strings.Join(hlsArgs(HLSProfile{}, media.CodecH265, "/tmp/hls/x", 2, 6, true), " ")
	for _, want := range []string{
		"-f ogg -i pipe:3",
		"-map 0:v:0 -map 1:a:0",
		"-c:a aac",
		"-b:a 64k",
	} {
		if !strings.Contains(args, want) {
			t.Errorf("audio args missing %q:\n%s", want, args)
		}
	}
	if strings.Contains(args, "-an") {
		t.Errorf("audio args must not mute the output:\n%s", args)
	}
}

func TestHLSArgsStaysMuteWithoutAudio(t *testing.T) {
	args := strings.Join(hlsArgs(HLSProfile{}, media.CodecH265, "/tmp/hls/x", 2, 6, false), " ")
	if !strings.Contains(args, "-an") {
		t.Errorf("video-only args should pass -an:\n%s", args)
	}
	if strings.Contains(args, "pipe:3") {
		t.Errorf("video-only args must not open the audio pipe:\n%s", args)
	}
}
