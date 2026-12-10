package runtime

import (
	"testing"

	"kanjia/internal/media"
)

// au builds an Annex-B access unit from NAL types, so the tests speak the same
// language as the bitstream instead of hand-writing escape sequences. The first
// byte of an HEVC NAL carries its type in bits 1-6, so the fixture has to shift;
// an H.264 type lives in the low five bits.
func au(codec media.Codec, types ...byte) media.Frame {
	var data []byte
	for _, t := range types {
		hdr := t
		if codec == media.CodecH265 {
			hdr = t << 1
		}
		data = append(data, 0, 0, 0, 1, hdr)
		data = append(data, 0x00, 0x01, 0x02)
	}
	key, _ := media.Classify(codec, data)
	return media.Frame{Codec: codec, Data: data, Keyframe: key}
}

func TestRASLFilterDropsLeadingPicturesAfterAnOpenGOPStart(t *testing.T) {
	f := &raslFilter{}
	// VPS/SPS/PPS then CRA is what a real HEVC camera sends at a random access
	// point; the CRA is the fourth NAL of the access unit.
	cra := au(media.CodecH265, 32, 33, 34, 21)
	if !cra.Keyframe {
		t.Fatal("the fixture CRA must classify as a keyframe")
	}
	if f.drop(cra) {
		t.Fatal("the keyframe itself must reach the decoder")
	}
	if !f.drop(au(media.CodecH265, 8)) {
		t.Fatal("a RASL picture after the CRA must be dropped")
	}
	if !f.drop(au(media.CodecH265, 9)) {
		t.Fatal("a RASL_R picture must be dropped too")
	}
	if f.drop(au(media.CodecH265, 1)) {
		t.Fatal("a picture that only references this GOP must be kept")
	}
	if f.drop(au(media.CodecH265, 1)) {
		t.Fatal("the filter must stay disarmed for the rest of the GOP")
	}
}

func TestRASLFilterArmsAgainOnAReplayedGOP(t *testing.T) {
	f := &raslFilter{}
	cra := au(media.CodecH265, 21)
	f.drop(cra)
	f.drop(au(media.CodecH265, 1))
	// The hub replays its cache into a viewer that fell behind: the replay
	// starts on a keyframe in the middle of the session, so the filter has to
	// arm again even though it was disarmed a moment ago.
	f.drop(cra)
	if !f.drop(au(media.CodecH265, 8)) {
		t.Fatal("a RASL picture after a replayed CRA must be dropped")
	}
}

func TestRASLFilterIgnoresIDRAndH264(t *testing.T) {
	f := &raslFilter{}
	// An IDR closes the GOP: nothing after it is a leading picture.
	if f.drop(au(media.CodecH265, 19)) {
		t.Fatal("an IDR must reach the decoder")
	}
	if f.drop(au(media.CodecH265, 1)) {
		t.Fatal("a normal picture after an IDR must be kept")
	}
	// H.264 has no leading pictures; the filter must not touch it.
	h := &raslFilter{}
	if h.drop(au(media.CodecH264, 5)) {
		t.Fatal("an H.264 IDR must reach the decoder")
	}
	if h.drop(au(media.CodecH264, 1)) {
		t.Fatal("an H.264 picture must be kept")
	}
}
