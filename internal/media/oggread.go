// Package media: Ogg demuxing for the audio side of an RTSP pull.
//
// The recorder's second track is Opus (one packet per mp4 sample). An RTSP
// camera sends whatever it likes — G.711, AAC, occasionally Opus — so the pull
// asks ffmpeg to re-encode the audio to Opus inside an Ogg container and this
// reader turns that byte stream back into individual packets. Re-encoding keeps
// the recorder untouched and costs one cheap audio encoder per RTSP camera
// (mono 48 kHz); copying the camera's codec instead would mean teaching the mp4
// writer a second sample entry.
//
// This is the mirror of OggOpusWriter in ogg.go: the writer feeds ffmpeg when a
// shared H.264 encoder needs sound, the reader takes sound out of ffmpeg when an
// RTSP camera has some.
package media

import (
	"errors"
	"io"
)

// Ogg page layout: "OggS", version, header type, granule (8), serial (4),
// sequence (4), checksum (4), segment count (1), then that many lace values,
// then the bodies those laces describe.
const oggHeaderLen = 27

// errOggSync means the stream is not Ogg (or the pipe was reused for something
// else, which must stop the reader instead of feeding garbage to the recorder).
var errOggSync = errors.New("media: not an Ogg page")

// OggOpusReader yields Opus packets from an Ogg stream.
//
// A packet can span pages: a lace value of 255 means "the packet continues",
// anything below 255 ends it. The two header packets of the Ogg-Opus mapping
// (OpusHead, OpusTags) are skipped — they describe the stream, they are not
// audio, and handing them to the recorder would write a 19-byte "sample".
type OggOpusReader struct {
	r      io.Reader
	lace   []byte // remaining lace values of the current page
	body   []byte // remaining body bytes of the current page
	packet []byte // packet under construction
	seen   int    // packets seen so far, to recognise the two headers
}

// NewOggOpusReader wraps r.
func NewOggOpusReader(r io.Reader) *OggOpusReader {
	return &OggOpusReader{r: r}
}

// Next returns the next Opus packet. It returns io.EOF at a page boundary and
// io.ErrUnexpectedEOF when the stream ends mid-packet.
func (o *OggOpusReader) Next() ([]byte, error) {
	for {
		if len(o.lace) == 0 {
			if err := o.readPage(); err != nil {
				if errors.Is(err, io.EOF) && len(o.packet) > 0 {
					return nil, io.ErrUnexpectedEOF
				}
				return nil, err
			}
		}
		v := int(o.lace[0])
		o.lace = o.lace[1:]
		if v > len(o.body) {
			return nil, io.ErrUnexpectedEOF
		}
		o.packet = append(o.packet, o.body[:v]...)
		o.body = o.body[v:]
		if v == 255 {
			continue // packet continues on this or the next page
		}
		pkt := o.packet
		o.packet = nil
		o.seen++
		if o.seen <= 2 && isOpusHeader(pkt) {
			continue
		}
		if len(pkt) == 0 {
			continue
		}
		return pkt, nil
	}
}

// isOpusHeader reports whether pkt is one of the two Ogg-Opus header packets.
func isOpusHeader(pkt []byte) bool {
	if len(pkt) < 8 {
		return false
	}
	return string(pkt[:8]) == "OpusHead" || string(pkt[:8]) == "OpusTags"
}

// readPage reads one page header, its lace table and its body.
func (o *OggOpusReader) readPage() error {
	hdr := make([]byte, oggHeaderLen)
	if _, err := io.ReadFull(o.r, hdr); err != nil {
		// A short page header is not a truncated packet, it is not a page at
		// all: report it as a sync failure so the caller stops instead of
		// waiting for bytes that will never form an Ogg stream.
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return errOggSync
		}
		return err
	}
	if string(hdr[:4]) != "OggS" {
		return errOggSync
	}
	n := int(hdr[26])
	lace := make([]byte, n)
	if _, err := io.ReadFull(o.r, lace); err != nil {
		return err
	}
	total := 0
	for _, v := range lace {
		total += int(v)
	}
	body := make([]byte, total)
	if _, err := io.ReadFull(o.r, body); err != nil {
		return err
	}
	o.lace, o.body = lace, body
	return nil
}
