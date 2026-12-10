package runtime

import (
	"testing"

	"kanjia/internal/media"
)

// Round 08 added a filter that dropped HEVC leading pictures from a live
// session, on the theory that a decoder joining at a CRA cannot use them. Round
// 10 measured the opposite: with the filter armed, every session on a 10 s open
// GOP logged four "Could not find ref with POC" lines and started 700 ms later;
// without it, none. The pictures after a leading picture reference it, so
// removing it moves the damage forward instead of removing it.
//
// This test pins the decision: leading pictures are written to the decoder.
func TestLeadingPicturesAreNotFiltered(t *testing.T) {
	// A RASL_N access unit: HEVC NAL type 8, header byte 8<<1.
	rasl := media.Frame{
		Codec: media.CodecH265,
		Data:  []byte{0, 0, 0, 1, 8 << 1, 0x01, 0x02},
	}
	if !keepFrame(rasl) {
		t.Fatal("a leading picture was dropped: this is the filter that cost " +
			"four POC errors per session")
	}

	// A CRA access unit must pass as well: it is the join point itself.
	cra := media.Frame{
		Codec:    media.CodecH265,
		Keyframe: true,
		Data:     []byte{0, 0, 0, 1, 21 << 1, 0x01, 0x02},
	}
	if !keepFrame(cra) {
		t.Fatal("the join point itself was dropped")
	}
}

func TestEmptyFramesAreSkipped(t *testing.T) {
	if keepFrame(media.Frame{Codec: media.CodecH265}) {
		t.Fatal("a frame with no payload must not be written to the decoder")
	}
}
