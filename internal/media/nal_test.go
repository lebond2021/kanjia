package media

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func annexB(nals ...[]byte) []byte {
	var buf bytes.Buffer
	for i, n := range nals {
		if i%2 == 0 {
			buf.Write([]byte{0, 0, 0, 1})
		} else {
			buf.Write([]byte{0, 0, 1})
		}
		buf.Write(n)
	}
	return buf.Bytes()
}

func TestIterateNAL(t *testing.T) {
	data := annexB([]byte{0x40, 0x01}, []byte{0x42, 0x01}, []byte{0x44, 0x01}, []byte{0x26, 0x01})
	got := SplitNAL(data)
	if len(got) != 4 {
		t.Fatalf("want 4 NALs, got %d", len(got))
	}
	for i, want := range []byte{0x40, 0x42, 0x44, 0x26} {
		if got[i][0] != want {
			t.Fatalf("NAL %d header = %#x, want %#x", i, got[i][0], want)
		}
	}
}

func TestIterateNALStopsEarly(t *testing.T) {
	data := annexB([]byte{0x40, 0x01}, []byte{0x42, 0x01}, []byte{0x44, 0x01})
	n := 0
	IterateNAL(data, func([]byte) bool {
		n++
		return n < 2
	})
	if n != 2 {
		t.Fatalf("callback ran %d times, want 2", n)
	}
}

func TestClassifyHEVC(t *testing.T) {
	vps := []byte{0x40, 0x01}
	sps := []byte{0x42, 0x01}
	pps := []byte{0x44, 0x01}
	idr := []byte{0x26, 0x01}
	trail := []byte{0x02, 0x01}

	key, params := Classify(CodecH265, annexB(vps, sps, pps, idr))
	if !key || !params {
		t.Fatalf("IDR frame: key=%v params=%v, want true/true", key, params)
	}

	key, params = Classify(CodecH265, annexB(trail))
	if key || params {
		t.Fatalf("TRAIL_R frame: key=%v params=%v, want false/false", key, params)
	}

	// CRA is a keyframe too (open GOP).
	if key, _ := Classify(CodecH265, annexB([]byte{0x2A, 0x01})); !key {
		t.Fatal("CRA_NUT not treated as keyframe")
	}
}

func TestClassifyH264(t *testing.T) {
	sps := []byte{0x67, 0x64, 0x00}
	pps := []byte{0x68, 0xee}
	idr := []byte{0x65, 0x88}
	p := []byte{0x41, 0x9a}

	key, params := Classify(CodecH264, annexB(sps, pps, idr))
	if !key || !params {
		t.Fatalf("H264 IDR: key=%v params=%v, want true/true", key, params)
	}
	if key, _ := Classify(CodecH264, annexB(p)); key {
		t.Fatal("H264 P frame treated as keyframe")
	}
}

func TestSniff(t *testing.T) {
	hevc := annexB([]byte{0x40, 0x01}, []byte{0x26, 0x01})
	if got := Sniff(hevc); got != CodecH265 {
		t.Fatalf("sniff HEVC = %v", got)
	}
	h264 := annexB([]byte{0x67, 0x64}, []byte{0x65, 0x88})
	if got := Sniff(h264); got != CodecH264 {
		t.Fatalf("sniff H264 = %v", got)
	}
}

func TestToAVCC(t *testing.T) {
	data := annexB([]byte{0x40, 0x01, 0x02}, []byte{0x42, 0x03})
	out := ToAVCC(data)
	if len(out) != 4+3+4+2 {
		t.Fatalf("length = %d, want 13", len(out))
	}
	if n := binary.BigEndian.Uint32(out[0:4]); n != 3 {
		t.Fatalf("first unit length = %d, want 3", n)
	}
	if n := binary.BigEndian.Uint32(out[7:11]); n != 2 {
		t.Fatalf("second unit length = %d, want 2", n)
	}
	if !bytes.Equal(out[4:7], []byte{0x40, 0x01, 0x02}) {
		t.Fatalf("payload mismatch: %x", out[4:7])
	}
}

func TestParamSets(t *testing.T) {
	data := annexB([]byte{0x40, 0x01}, []byte{0x42, 0x01}, []byte{0x44, 0x01}, []byte{0x26, 0x01})
	ps := ParamSets(CodecH265, data)
	if len(ps) != 3 {
		t.Fatalf("param sets = %d, want 3", len(ps))
	}
}

func TestCodecString(t *testing.T) {
	cases := map[Codec]string{CodecH264: "h264", CodecH265: "hevc", CodecUnknown: "unknown"}
	for c, want := range cases {
		if got := c.String(); got != want {
			t.Fatalf("%d.String() = %q, want %q", c, got, want)
		}
	}
}

func TestIterateNALNoStartCode(t *testing.T) {
	n := 0
	IterateNAL([]byte{1, 2, 3, 4}, func([]byte) bool { n++; return true })
	if n != 0 {
		t.Fatalf("ran %d times on data without start code", n)
	}
}
