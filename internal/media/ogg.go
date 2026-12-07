package media

import (
	"encoding/binary"
	"errors"
	"io"
)

// OggOpusWriter wraps raw Opus packets in Ogg so ffmpeg can read them as a
// second input. The camera hands us bare 20 ms packets (codec_id 1032); nothing
// in the pipeline speaks "raw Opus", but everything speaks Ogg.
//
// One packet per page: the camera sends 50 packets a second, and a page header
// is 28 bytes, so the overhead is negligible next to the simplicity of never
// having to handle continuation flags.
type OggOpusWriter struct {
	w       io.Writer
	serial  uint32
	seq     uint32
	granule uint64
	ch      int
}

// Ogg's checksum is a plain CRC-32 (polynomial 0x04C11DB7, MSB first, init 0,
// no final xor). Go's hash/crc32 only builds reflected tables, so this one is
// rolled by hand — it is a dozen lines and the alternative is a stream that
// every demuxer rejects.
var oggTable = func() [256]uint32 {
	var t [256]uint32
	for i := 0; i < 256; i++ {
		c := uint32(i) << 24
		for j := 0; j < 8; j++ {
			if c&0x80000000 != 0 {
				c = c<<1 ^ 0x04C11DB7
			} else {
				c <<= 1
			}
		}
		t[i] = c
	}
	return t
}()

func oggCRC32(buf []byte) uint32 {
	var c uint32
	for _, b := range buf {
		c = c<<8 ^ oggTable[byte(c>>24)^b]
	}
	return c
}

// NewOggOpusWriter prepares a writer. serial identifies the logical stream and
// only has to be stable for the life of the stream.
func NewOggOpusWriter(w io.Writer, serial uint32, channels int) *OggOpusWriter {
	if channels <= 0 {
		channels = 1
	}
	return &OggOpusWriter{w: w, serial: serial, ch: channels}
}

// Header writes the two pages every Ogg Opus stream has to start with:
// OpusHead (BOS) and OpusTags.
func (o *OggOpusWriter) Header() error {
	head := make([]byte, 19)
	copy(head, "OpusHead")
	head[8] = 1 // version
	head[9] = byte(o.ch)
	binary.LittleEndian.PutUint16(head[10:], 312)   // pre-skip
	binary.LittleEndian.PutUint32(head[12:], 48000) // input rate
	binary.LittleEndian.PutUint16(head[16:], 0)     // output gain
	head[18] = 0                                    // channel mapping family
	if err := o.page(head, 0x02, 0); err != nil {
		return err
	}
	vendor := []byte("kanjia")
	tags := make([]byte, 8+4+len(vendor)+4)
	copy(tags, "OpusTags")
	binary.LittleEndian.PutUint32(tags[8:], uint32(len(vendor)))
	copy(tags[12:], vendor)
	// comment count stays zero
	return o.page(tags, 0, 0)
}

// WritePacket appends one Opus packet. samples is how many 48 kHz samples it
// decodes to (960 for a 20 ms packet), which is what the granule position
// counts.
func (o *OggOpusWriter) WritePacket(p []byte, samples int) error {
	if samples <= 0 {
		samples = 960
	}
	o.granule += uint64(samples)
	return o.page(p, 0, o.granule)
}

// Close marks the end of the stream. Readers tolerate a missing EOS page, but
// ffmpeg logs less when it sees one.
func (o *OggOpusWriter) Close() error {
	return o.page(nil, 0x04, o.granule)
}

func (o *OggOpusWriter) page(payload []byte, flags byte, granule uint64) error {
	if len(payload) > 255*255 {
		return errors.New("ogg: packet too large")
	}
	nseg := (len(payload) + 254) / 255
	if len(payload) == 0 {
		nseg = 1
	}
	hdr := make([]byte, 27+nseg)
	copy(hdr, "OggS")
	hdr[4] = 0 // version
	hdr[5] = flags
	binary.LittleEndian.PutUint64(hdr[6:], granule)
	binary.LittleEndian.PutUint32(hdr[14:], o.serial)
	binary.LittleEndian.PutUint32(hdr[18:], o.seq)
	// hdr[22:26] is the checksum, filled below
	hdr[26] = byte(nseg)
	for i := 0; i < nseg; i++ {
		left := len(payload) - i*255
		switch {
		case left >= 255:
			hdr[27+i] = 255
		case left > 0:
			hdr[27+i] = byte(left)
		default:
			hdr[27+i] = 0
		}
	}
	o.seq++

	buf := make([]byte, 0, len(hdr)+len(payload))
	buf = append(buf, hdr...)
	buf = append(buf, payload...)
	sum := oggCRC32(buf)
	binary.LittleEndian.PutUint32(buf[22:], sum)
	_, err := o.w.Write(buf)
	return err
}
