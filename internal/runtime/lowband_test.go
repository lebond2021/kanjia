package runtime

import (
	"testing"

	"kanjia/internal/store"
)

// The small lane is what makes a camera on the far side of a relay watchable.
// It has to be chosen without a human: an imported camera simply has no LAN
// address, and a 1440p firehose over the cloud never arrives.
func TestLowBandwidthLane(t *testing.T) {
	cases := []struct {
		name string
		cam  store.Camera
		want bool
	}{
		{"explicit switch wins", store.Camera{LowBandwidth: true, Host: "192.168.1.9"}, true},
		{"no address means the relay", store.Camera{Source: store.CameraSourceAuto}, true},
		{"whitespace is not an address", store.Camera{Source: store.CameraSourceAuto, Host: "   "}, true},
		{"miss with an address stays on the big lane", store.Camera{Source: store.CameraSourceMiss, Host: "192.168.50.18"}, false},
		{"a local camera keeps its full picture", store.Camera{Source: store.CameraSourceAuto, Host: "192.168.50.18"}, false},
		{"rtsp is the user's own business", store.Camera{Source: store.CameraSourceRTSP, Host: ""}, false},
	}
	for _, c := range cases {
		if got := lowBandwidthLane(c.cam); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
