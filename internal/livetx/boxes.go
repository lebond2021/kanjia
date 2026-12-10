package livetx

import "encoding/binary"

// boxScanner turns a byte stream into complete top-level ISO BMFF boxes.
//
// The encoder writes ftyp, moov, then repeating moof+mdat. The fan-out has to
// hand every client whole boxes: a client that joins in the middle of a moof
// would be given a header it cannot parse, and a player given half an mdat
// freezes.
type boxScanner struct {
	buf []byte
}

// push appends bytes and returns every box that is now complete. The returned
// slices are copies; the caller may keep them.
func (s *boxScanner) push(p []byte) [][]byte {
	s.buf = append(s.buf, p...)
	var out [][]byte
	for {
		if len(s.buf) < 8 {
			return out
		}
		size := int(binary.BigEndian.Uint32(s.buf[:4]))
		typ := string(s.buf[4:8])
		header := 8
		if size == 1 {
			if len(s.buf) < 16 {
				return out
			}
			size = int(binary.BigEndian.Uint64(s.buf[8:16]))
			header = 16
		}
		if size == 0 {
			// "until end of file": only legal for the last box. Without a
			// length there is nothing to frame, so drop the byte stream rather
			// than guess.
			s.buf = nil
			return out
		}
		if size < header {
			// A corrupt length would make the scanner loop forever.
			s.buf = nil
			return out
		}
		if len(s.buf) < size {
			return out
		}
		box := make([]byte, size)
		copy(box, s.buf[:size])
		s.buf = s.buf[size:]
		_ = typ
		out = append(out, box)
	}
}

// boxType reads the four character type of a complete box.
func boxType(box []byte) string {
	if len(box) < 8 {
		return ""
	}
	return string(box[4:8])
}
