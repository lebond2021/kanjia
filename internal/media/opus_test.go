package media

import "testing"

func TestOpusPacketSamplesReadsTheTOC(t *testing.T) {
	const rate = 48000
	cases := []struct {
		name string
		pkt  []byte
		want int
	}{
		{"SILK 10 ms", []byte{0x00}, 480},
		{"SILK 20 ms", []byte{0x08}, 960},
		{"SILK 40 ms", []byte{0x10}, 1920},
		{"CELT FB 20 ms", []byte{31 << 3}, 960},
		{"CELT FB 2.5 ms", []byte{28 << 3}, 120},
		{"two frames", []byte{31<<3 | 0x01}, 1920},
		{"arbitrary frame count", []byte{31<<3 | 0x03, 0x03}, 2880},
	}
	for _, c := range cases {
		if got := OpusPacketSamples(c.pkt, rate); got != c.want {
			t.Errorf("%s: samples = %d, want %d", c.name, got, c.want)
		}
	}
}

func TestOpusPacketSamplesGivesUpOnGarbage(t *testing.T) {
	if got := OpusPacketSamples(nil, 48000); got != 0 {
		t.Fatalf("empty packet = %d, want 0", got)
	}
	if got := OpusPacketSamples([]byte{31<<3 | 0x03}, 48000); got != 0 {
		t.Fatalf("truncated arbitrary-count packet = %d, want 0", got)
	}
	if got := OpusPacketSamples([]byte{0x08}, 0); got != 0 {
		t.Fatalf("zero rate = %d, want 0", got)
	}
}
