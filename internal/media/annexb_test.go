package media

import "testing"

// nal builds an Annex-B NAL with a 4-byte start code.
func nal(b ...byte) []byte {
	return append([]byte{0, 0, 0, 1}, b...)
}

// splitAll feeds every NAL one at a time and returns the access units, flushing
// at the end so the trailing picture is included.
func splitAll(s *AUSplitter, stream [][]byte) [][]byte {
	var aus [][]byte
	for _, n := range stream {
		aus = append(aus, s.Feed(n)...)
	}
	if au := s.Flush(); len(au) > 0 {
		aus = append(aus, au)
	}
	return aus
}

func TestAUSplitterGroupsPictureWithParameterSets(t *testing.T) {
	sps := nal(0x67, 0x42, 0x00, 0x1f)       // SPS
	pps := nal(0x68, 0xce, 0x3c, 0x80)       // PPS
	idr := nal(0x65, 0x88, 0x84, 0x00, 0x21) // IDR, first_mb_in_slice = 0
	p1 := nal(0x41, 0x9a, 0x22, 0x11)        // non-IDR, first slice of a picture
	p2 := nal(0x41, 0x1a, 0x33, 0x44)        // same picture, first_mb_in_slice != 0

	aus := splitAll(NewAUSplitter(CodecUnknown), [][]byte{sps, pps, idr, p1, p2})
	if len(aus) != 2 {
		t.Fatalf("got %d access units, want 2", len(aus))
	}
	key, params := Classify(CodecH264, aus[0])
	if !key || !params {
		t.Fatalf("first access unit: keyframe=%v params=%v, want both true", key, params)
	}
	key, _ = Classify(CodecH264, aus[1])
	if key {
		t.Fatal("second access unit must not be a keyframe")
	}
	if got := len(SplitNAL(aus[1])); got != 2 {
		t.Fatalf("second access unit has %d NAL units, want 2 (the picture's two slices)", got)
	}
}

func TestAUSplitterHandlesThreeByteStartCodes(t *testing.T) {
	// 3-byte start codes are what most cameras actually send.
	short := func(b ...byte) []byte { return append([]byte{0, 0, 1}, b...) }
	stream := [][]byte{
		short(0x67, 0x42, 0x00, 0x1f),
		short(0x68, 0xce, 0x3c, 0x80),
		short(0x65, 0x88, 0x84),
		short(0x41, 0x9a, 0x22),
	}
	aus := splitAll(NewAUSplitter(CodecH264), stream)
	if len(aus) != 2 {
		t.Fatalf("got %d access units, want 2", len(aus))
	}
}

func TestAUSplitterWaitsForTheNextStartCode(t *testing.T) {
	// A NAL is not complete until the following start code arrives; feeding the
	// same bytes in two halves must produce the same access units.
	full := append(nal(0x67, 0x42, 0x00, 0x1f), nal(0x68, 0xce, 0x3c, 0x80)...)
	full = append(full, nal(0x65, 0x88, 0x84)...)
	full = append(full, nal(0x41, 0x9a, 0x22)...)

	s := NewAUSplitter(CodecH264)
	var aus [][]byte
	aus = append(aus, s.Feed(full[:7])...)
	aus = append(aus, s.Feed(full[7:])...)
	if au := s.Flush(); len(au) > 0 {
		aus = append(aus, au)
	}
	if len(aus) != 2 {
		t.Fatalf("got %d access units after a split feed, want 2", len(aus))
	}
}

func TestAUSplitterSeparatesAccessUnitDelimiters(t *testing.T) {
	aud := nal(0x09, 0xf0)
	idr := nal(0x65, 0x88, 0x84)
	p := nal(0x41, 0x9a, 0x22)
	aus := splitAll(NewAUSplitter(CodecH264), [][]byte{aud, idr, aud, p})
	if len(aus) != 2 {
		t.Fatalf("got %d access units, want 2", len(aus))
	}
	if len(aus[0]) == 0 || len(aus[1]) == 0 {
		t.Fatal("an access unit came out empty")
	}
}

func TestAUSplitterSniffsHEVC(t *testing.T) {
	// HEVC: VPS(32), SPS(33), PPS(34), IDR_W_RADL(19).
	h := func(typ byte, body ...byte) []byte {
		return append(append([]byte{0, 0, 0, 1}, typ<<1), body...)
	}
	stream := [][]byte{h(32, 0x01), h(33, 0x02), h(34, 0x03), h(19, 0x80, 0x11)}
	aus := splitAll(NewAUSplitter(CodecUnknown), stream)
	if len(aus) != 1 {
		t.Fatalf("got %d access units, want 1", len(aus))
	}
	key, params := Classify(CodecH265, aus[0])
	if !key || !params {
		t.Fatalf("hevc access unit: keyframe=%v params=%v, want both true", key, params)
	}
}

func TestAUSplitterFlushReturnsTheTail(t *testing.T) {
	s := NewAUSplitter(CodecH264)
	s.Feed(nal(0x65, 0x88, 0x84))
	if got := s.Flush(); len(got) == 0 {
		t.Fatal("flush returned nothing after a single buffered NAL")
	}
	if got := s.Flush(); len(got) != 0 {
		t.Fatalf("second flush returned %d bytes, want 0", len(got))
	}
}
