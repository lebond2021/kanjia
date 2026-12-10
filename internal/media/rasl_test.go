package media

import "testing"

// nalUnit builds one Annex-B NAL unit: a start code, the two-byte HEVC header
// with the given type, and one payload byte.
func nalUnit(t byte) []byte {
	return []byte{0, 0, 0, 1, byte(t << 1), 0x01, 0xAA}
}

func TestIsOpenGOPStartSeesCRA(t *testing.T) {
	cases := []struct {
		name string
		data []byte
		want bool
	}{
		{"cra", nalUnit(h265CRA), true},
		{"bla", nalUnit(h265BLAWLP), true},
		{"idr", nalUnit(h265IDRNLp), false},
		{"trail", nalUnit(1), false},
		{"empty", nil, false},
	}
	for _, c := range cases {
		if got := IsOpenGOPStart(CodecH265, c.data); got != c.want {
			t.Errorf("%s: IsOpenGOPStart = %v, want %v", c.name, got, c.want)
		}
	}
	if IsOpenGOPStart(CodecH264, nalUnit(h264IDR)) {
		t.Error("H.264 has no CRA; IsOpenGOPStart must be false")
	}
}

func TestIsRASLSeesLeadingPictures(t *testing.T) {
	if !IsRASL(CodecH265, nalUnit(h265RASL)) {
		t.Error("RASL_N should be reported as a leading picture")
	}
	if !IsRASL(CodecH265, nalUnit(h265RADL)) {
		t.Error("RASL_R should be reported as a leading picture")
	}
	if IsRASL(CodecH265, nalUnit(h265CRA)) {
		t.Error("the CRA itself is not a leading picture")
	}
	if IsRASL(CodecH265, nalUnit(1)) {
		t.Error("a trailing picture is not a leading picture")
	}
}

// A real access unit carries parameter sets before the slice; the slice type is
// what decides, not the first NAL in the buffer.
func TestIsRASLIgnoresParameterSets(t *testing.T) {
	data := append(nalUnit(h265VPS), nalUnit(h265SPS)...)
	data = append(data, nalUnit(h265PPS)...)
	data = append(data, nalUnit(h265RASL)...)
	if !IsRASL(CodecH265, data) {
		t.Error("RASL hidden behind parameter sets was not found")
	}
	clean := append(nalUnit(h265VPS), nalUnit(h265IDRNLp)...)
	if IsRASL(CodecH265, clean) {
		t.Error("an IDR access unit was reported as a leading picture")
	}
}
