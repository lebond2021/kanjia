package media

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

// oggPageBytes builds one Ogg page. lace describes the segments of body; the
// caller is responsible for making the sum of lace equal len(body). The checksum
// is left zero: the reader does not validate it, and computing a real one would
// only test the CRC table.
func oggPageBytes(lace []byte, body []byte, headerType byte) []byte {
	var b bytes.Buffer
	b.WriteString("OggS")
	b.WriteByte(0)              // version
	b.WriteByte(headerType)     // 0x00 normal, 0x01 continued, 0x02 BOS, 0x04 EOS
	b.Write(make([]byte, 8))    // granule
	b.Write([]byte{1, 2, 3, 4}) // serial
	b.Write([]byte{0, 0, 0, 0}) // sequence
	b.Write([]byte{0, 0, 0, 0}) // crc (not validated by the reader)
	b.WriteByte(byte(len(lace)))
	b.Write(lace)
	b.Write(body)
	return b.Bytes()
}

func TestOggReaderSkipsHeadersAndSplitsPackets(t *testing.T) {
	a := []byte("packet-one")
	c := []byte("packet-two")
	stream := bytes.Join([][]byte{
		oggPageBytes([]byte{19}, []byte("OpusHead\x01\x02\x00\x00\x80\xbb\x00\x00\x00\x00\x00"), 0x02),
		oggPageBytes([]byte{8}, []byte("OpusTags"), 0x00),
		oggPageBytes([]byte{byte(len(a))}, a, 0x00),
		oggPageBytes([]byte{byte(len(c))}, c, 0x04),
	}, nil)

	r := NewOggOpusReader(bytes.NewReader(stream))
	got, err := r.Next()
	if err != nil || string(got) != string(a) {
		t.Fatalf("first packet = %q, %v; want %q", got, err, a)
	}
	got, err = r.Next()
	if err != nil || string(got) != string(c) {
		t.Fatalf("second packet = %q, %v; want %q", got, err, c)
	}
	if _, err = r.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("third Next = %v, want io.EOF", err)
	}
}

func TestOggReaderJoinsAPacketAcrossPages(t *testing.T) {
	head := bytes.Repeat([]byte{0x11}, 255)
	stream := bytes.Join([][]byte{
		oggPageBytes([]byte{19}, []byte("OpusHead\x01\x02\x00\x00\x80\xbb\x00\x00\x00\x00\x00"), 0x02),
		oggPageBytes([]byte{8}, []byte("OpusTags"), 0x00),
		oggPageBytes([]byte{255}, head, 0x00),
		// The continued page finishes the 256-byte packet (one more byte) and
		// then carries a complete four-byte packet.
		oggPageBytes([]byte{0x01, 0x04}, append([]byte{0x22}, []byte("tail")...), 0x01),
	}, nil)

	r := NewOggOpusReader(bytes.NewReader(stream))
	got, err := r.Next()
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	want := append(append([]byte{}, head...), 0x22)
	if !bytes.Equal(got, want) {
		t.Fatalf("joined packet length %d, want %d", len(got), len(want))
	}
	if second, err := r.Next(); err != nil || string(second) != "tail" {
		t.Fatalf("packet after the continued one = %q, %v; want \"tail\"", second, err)
	}
}

func TestOggReaderRejectsATruncatedPacket(t *testing.T) {
	stream := bytes.Join([][]byte{
		oggPageBytes([]byte{19}, []byte("OpusHead\x01\x02\x00\x00\x80\xbb\x00\x00\x00\x00\x00"), 0x02),
		oggPageBytes([]byte{8}, []byte("OpusTags"), 0x00),
		oggPageBytes([]byte{255}, bytes.Repeat([]byte{0x33}, 255), 0x00),
	}, nil)

	r := NewOggOpusReader(bytes.NewReader(stream))
	if _, err := r.Next(); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("Next on truncated stream = %v, want io.ErrUnexpectedEOF", err)
	}
}

func TestOggReaderRejectsNonOggInput(t *testing.T) {
	r := NewOggOpusReader(bytes.NewReader([]byte("RIFF....WAVEfmt ")))
	if _, err := r.Next(); !errors.Is(err, errOggSync) {
		t.Fatalf("Next on non-Ogg = %v, want errOggSync", err)
	}
}
