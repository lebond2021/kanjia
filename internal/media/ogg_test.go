package media

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// readPages splits an Ogg stream into its pages and checks each one's layout.
func readPages(t *testing.T, b []byte) [][]byte {
	t.Helper()
	var out [][]byte
	for len(b) > 0 {
		if len(b) < 27 {
			t.Fatalf("short page header: %d bytes left", len(b))
		}
		if string(b[:4]) != "OggS" {
			t.Fatalf("bad capture pattern %q", b[:4])
		}
		nseg := int(b[26])
		if len(b) < 27+nseg {
			t.Fatalf("short segment table")
		}
		size := 0
		for i := 0; i < nseg; i++ {
			size += int(b[27+i])
		}
		page := b[:27+nseg+size]
		want := oggCRC32(append(append([]byte{}, page[:22]...), append([]byte{0, 0, 0, 0}, page[26:]...)...))
		got := binary.LittleEndian.Uint32(page[22:])
		if got != want {
			t.Fatalf("page %d: checksum %08x, want %08x", len(out), got, want)
		}
		out = append(out, page)
		b = b[len(page):]
	}
	return out
}

func TestOggHeaderStartsTheStream(t *testing.T) {
	var buf bytes.Buffer
	w := NewOggOpusWriter(&buf, 0x1234, 1)
	if err := w.Header(); err != nil {
		t.Fatal(err)
	}
	pages := readPages(t, buf.Bytes())
	if len(pages) != 2 {
		t.Fatalf("got %d pages, want 2", len(pages))
	}
	if pages[0][5]&0x02 == 0 {
		t.Fatal("first page is not BOS")
	}
	if !bytes.Contains(pages[0], []byte("OpusHead")) {
		t.Fatal("no OpusHead")
	}
	if !bytes.Contains(pages[1], []byte("OpusTags")) {
		t.Fatal("no OpusTags")
	}
	// 19-byte OpusHead: version 1, mono, 48 kHz.
	idx := bytes.Index(pages[0], []byte("OpusHead"))
	head := pages[0][idx:]
	if head[8] != 1 || head[9] != 1 {
		t.Fatalf("version/channels = %d/%d", head[8], head[9])
	}
	if binary.LittleEndian.Uint32(head[12:]) != 48000 {
		t.Fatal("wrong input rate")
	}
}

func TestOggPacketsAdvanceTheGranule(t *testing.T) {
	var buf bytes.Buffer
	w := NewOggOpusWriter(&buf, 7, 1)
	if err := w.Header(); err != nil {
		t.Fatal(err)
	}
	pkt := []byte{0xfc, 0x01, 0x02, 0x03}
	for i := 0; i < 3; i++ {
		if err := w.WritePacket(pkt, 960); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	pages := readPages(t, buf.Bytes())
	if len(pages) != 6 {
		t.Fatalf("got %d pages, want 6", len(pages))
	}
	for i, want := range []uint64{960, 1920, 2880} {
		g := binary.LittleEndian.Uint64(pages[2+i][6:])
		if g != want {
			t.Fatalf("packet %d granule %d, want %d", i, g, want)
		}
		if !bytes.HasSuffix(pages[2+i], pkt) {
			t.Fatalf("packet %d payload missing", i)
		}
	}
	if pages[5][5]&0x04 == 0 {
		t.Fatal("last page is not EOS")
	}
	if seq := binary.LittleEndian.Uint32(pages[5][18:]); seq != 5 {
		t.Fatalf("page sequence %d, want 5", seq)
	}
}

func TestOggSerialIsStable(t *testing.T) {
	var buf bytes.Buffer
	w := NewOggOpusWriter(&buf, 0xdeadbeef, 1)
	_ = w.Header()
	_ = w.WritePacket([]byte{1}, 960)
	for i, p := range readPages(t, buf.Bytes()) {
		if got := binary.LittleEndian.Uint32(p[14:]); got != 0xdeadbeef {
			t.Fatalf("page %d serial %08x", i, got)
		}
	}
}
