package rtspserver

import (
	"encoding/binary"
	"strings"
	"testing"

	"kanjia/internal/media"
)

func TestSplitAnnexB(t *testing.T) {
	data := []byte{0, 0, 0, 1, 0x40, 0x01, 0x0c, 0, 0, 0, 1, 0x42, 0x01, 0x01, 0, 0}
	nals := splitAnnexB(data)
	if len(nals) != 2 {
		t.Fatalf("want 2 nals, got %d", len(nals))
	}
	if nals[0][0] != 0x40 || nals[1][0] != 0x42 {
		t.Fatalf("unexpected nals: %x %x", nals[0], nals[1])
	}
	if len(nals[1]) != 3 {
		t.Fatalf("trailing zeros not trimmed: %x", nals[1])
	}
}

func TestSplitAnnexBSingleNAL(t *testing.T) {
	nals := splitAnnexB([]byte{0x40, 0x01, 0x0c})
	if len(nals) != 1 || len(nals[0]) != 3 {
		t.Fatalf("want single nal, got %v", nals)
	}
}

func TestLensFromPath(t *testing.T) {
	cases := map[string]string{
		"rtsp://host:8654/lens/14e50f073c83a0d2/2":         "14e50f073c83a0d2#2",
		"rtsp://host:8654/lens/14e50f073c83a0d2%232":       "14e50f073c83a0d2#2",
		"rtsp://host:8654/lens/14e50f073c83a0d2/2/trackID": "14e50f073c83a0d2#2",
	}
	for raw, want := range cases {
		got, err := lensFromPath(raw)
		if err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		if got != want {
			t.Fatalf("%s: got %q want %q", raw, got, want)
		}
	}
	if _, err := lensFromPath("rtsp://host/other"); err == nil {
		t.Fatal("expected error for unknown path")
	}
}

func TestBuildSDPH265(t *testing.T) {
	vps := []byte{0x40, 0x01, 0x0c, 0x01}
	sps := []byte{0x42, 0x01, 0x01, 0x01}
	pps := []byte{0x44, 0x01, 0xc0}
	sdp := buildSDP(&Stream{Codec: media.CodecH265, Params: [][]byte{vps, sps, pps}})
	for _, want := range []string{"m=video 0 RTP/AVP 96", "a=rtpmap:96 H265/90000", "sprop-vps=", "sprop-sps=", "sprop-pps=", "a=control:trackID=0"} {
		if !strings.Contains(sdp, want) {
			t.Fatalf("sdp missing %q:\n%s", want, sdp)
		}
	}
}

func TestBuildSDPH264(t *testing.T) {
	sps := []byte{0x67, 0x42, 0x00, 0x1e}
	pps := []byte{0x68, 0xce, 0x3c, 0x80}
	sdp := buildSDP(&Stream{Codec: media.CodecH264, Params: [][]byte{sps, pps}})
	if !strings.Contains(sdp, "a=rtpmap:96 H264/90000") || !strings.Contains(sdp, "sprop-parameter-sets=") {
		t.Fatalf("bad h264 sdp:\n%s", sdp)
	}
}

type rtpRec struct {
	payload []byte
	ts      uint32
	marker  bool
}

func TestSendNALFragmentsH265(t *testing.T) {
	var got []rtpRec
	send := func(p []byte, ts uint32, marker bool) error {
		cp := make([]byte, len(p))
		copy(cp, p)
		got = append(got, rtpRec{payload: cp, ts: ts, marker: marker})
		return nil
	}
	nal := make([]byte, 2+3000)
	nal[0] = 0x26 // IDR_W_RADL (type 19) << 1
	nal[1] = 0x01
	for i := 2; i < len(nal); i++ {
		nal[i] = byte(i)
	}
	if err := sendNAL(send, nal, 9000, true, media.CodecH265, 1200); err != nil {
		t.Fatal(err)
	}
	if len(got) < 3 {
		t.Fatalf("want >=3 fragments, got %d", len(got))
	}
	if got[0].payload[0]&0x7e != 49<<1 {
		t.Fatalf("first fragment is not an FU: %x", got[0].payload[0])
	}
	if got[0].payload[2]&0x80 == 0 {
		t.Fatal("first fragment missing start bit")
	}
	last := got[len(got)-1]
	if last.payload[2]&0x40 == 0 {
		t.Fatal("last fragment missing end bit")
	}
	if !last.marker {
		t.Fatal("last fragment must carry the marker bit")
	}
	for i, f := range got {
		if f.ts != 9000 {
			t.Fatalf("fragment %d ts=%d", i, f.ts)
		}
		if i < len(got)-1 && f.marker {
			t.Fatalf("fragment %d marked early", i)
		}
	}
}

func TestSendNALFragmentsH264(t *testing.T) {
	var got []rtpRec
	send := func(p []byte, ts uint32, marker bool) error {
		cp := make([]byte, len(p))
		copy(cp, p)
		got = append(got, rtpRec{payload: cp, ts: ts, marker: marker})
		return nil
	}
	nal := make([]byte, 1+2500)
	nal[0] = 0x65
	for i := 1; i < len(nal); i++ {
		nal[i] = byte(i)
	}
	if err := sendNAL(send, nal, 1, true, media.CodecH264, 1200); err != nil {
		t.Fatal(err)
	}
	if len(got) < 2 {
		t.Fatalf("want >=2 fragments, got %d", len(got))
	}
	if got[0].payload[0]&0x1f != 28 {
		t.Fatalf("not an FU-A: %x", got[0].payload[0])
	}
	if got[0].payload[0]&0x60 != 0x60 {
		t.Fatalf("NRI not preserved: %x", got[0].payload[0])
	}
	if got[len(got)-1].payload[1]&0x40 == 0 {
		t.Fatal("missing end bit")
	}
}

func TestSendNALSingle(t *testing.T) {
	var got []rtpRec
	send := func(p []byte, ts uint32, marker bool) error {
		got = append(got, rtpRec{payload: p, marker: marker})
		return nil
	}
	nal := []byte{0x26, 0x01, 0xaa, 0xbb}
	if err := sendNAL(send, nal, 7, true, media.CodecH265, 1200); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !got[0].marker || binary.BigEndian.Uint16(got[0].payload[:2]) != 0x2601 {
		t.Fatalf("bad single nal packet: %+v", got)
	}
}
