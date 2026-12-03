package runtime

import (
	"strings"
	"testing"
)

// The two ffmpeg tails that send people to the wrong conclusion deserve a hint.
func TestVAAPIHintNamesTheMissingPiece(t *testing.T) {
	cases := []struct {
		name string
		msg  string
		want string
	}{
		{
			name: "no vendor driver",
			msg: "[AVHWDeviceContext @ 0x5] Failed to initialise VAAPI connection: -1 (unknown libva error).\n" +
				"Device creation failed: -5.",
			want: "intel-media-va-driver",
		},
		{
			name: "render node not readable",
			msg:  "Cannot open /dev/dri/renderD128: Permission denied",
			want: "video/render",
		},
		{
			name: "something else entirely",
			msg:  "Unknown encoder 'h264_vaapi'",
			want: "",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := vaapiHint(c.msg)
			if c.want == "" {
				if got != "" {
					t.Fatalf("expected no hint, got %q", got)
				}
				return
			}
			if !strings.Contains(got, c.want) {
				t.Fatalf("hint %q does not mention %q", got, c.want)
			}
		})
	}
}
