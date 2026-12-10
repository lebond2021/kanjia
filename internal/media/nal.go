package media

import "encoding/binary"

// NAL type constants.
const (
	// H.264
	h264IDR = 5
	h264SPS = 7
	h264PPS = 8
	h264SEI = 6
	// H.265
	h265VPS     = 32
	h265SPS     = 33
	h265PPS     = 34
	h265IDRWLp  = 19
	h265IDRNLp  = 20
	h265CRA     = 21
	h265BLAWLP  = 16
	h265BLAWRad = 17
	h265BLANLp  = 18
	h265RASL    = 8
	h265RADL    = 9
)

// IterateNAL walks every Annex-B NAL unit in data. The slice handed to fn
// starts at the NAL header byte and excludes the start code. Return false from
// fn to stop early.
func IterateNAL(data []byte, fn func(nal []byte) bool) {
	i := 0
	for i+3 <= len(data) {
		// find start code
		start := -1
		next := 0
		for j := i; j+3 <= len(data); j++ {
			if data[j] == 0 && data[j+1] == 0 && data[j+2] == 1 {
				start = j
				next = j + 3
				break
			}
			if j+4 <= len(data) && data[j] == 0 && data[j+1] == 0 && data[j+2] == 0 && data[j+3] == 1 {
				start = j
				next = j + 4
				break
			}
		}
		if start < 0 {
			return
		}
		end := len(data)
		for j := next; j+3 <= len(data); j++ {
			if data[j] == 0 && data[j+1] == 0 && (data[j+2] == 1 || (j+3 < len(data) && data[j+2] == 0 && data[j+3] == 1)) {
				end = j
				break
			}
		}
		if next < end {
			if !fn(data[next:end]) {
				return
			}
		}
		i = end
	}
}

// SplitNAL returns every Annex-B NAL unit in data (start codes stripped).
func SplitNAL(data []byte) [][]byte {
	out := make([][]byte, 0, 8)
	IterateNAL(data, func(nal []byte) bool {
		out = append(out, nal)
		return true
	})
	return out
}

// NALType returns the codec-specific NAL unit type of the given NAL header byte.
func NALType(codec Codec, hdr byte) byte {
	switch codec {
	case CodecH264:
		return hdr & 0x1F
	case CodecH265:
		return (hdr >> 1) & 0x3F
	default:
		return 0
	}
}

// Sniff guesses the codec of an Annex-B access unit from its NAL headers.
func Sniff(data []byte) Codec {
	codec := CodecUnknown
	IterateNAL(data, func(nal []byte) bool {
		if len(nal) == 0 {
			return true
		}
		h := nal[0]
		switch (h >> 1) & 0x3F {
		case h265VPS, h265SPS, h265PPS, h265IDRWLp, h265IDRNLp, h265CRA, h265BLAWLP, h265BLAWRad, h265BLANLp:
			codec = CodecH265
			return false
		}
		switch h & 0x1F {
		case h264IDR, h264SPS, h264PPS:
			codec = CodecH264
			return false
		}
		return true
	})
	if codec != CodecUnknown {
		return codec
	}
	// Fall back to the shape of the first header byte: HEVC headers are always
	// even in their low bit (forbidden_zero_bit + nal_unit_type<<1).
	if len(data) >= 4 {
		first := data[3]
		if (first>>1)&0x3F >= 32 {
			return CodecH265
		}
		return CodecH264
	}
	return CodecUnknown
}

// IsOpenGOPStart reports whether the access unit is a HEVC random access point
// that is not an IDR (CRA or BLA). A decoder may start here, but the leading
// pictures that follow reference frames before this point, so whoever joins the
// stream at such a frame has to drop those pictures or the decoder reports
// "Could not find ref with POC" and paints garbage until the next IDR.
func IsOpenGOPStart(codec Codec, data []byte) bool {
	if codec != CodecH265 {
		return false
	}
	open := false
	IterateNAL(data, func(nal []byte) bool {
		if len(nal) == 0 {
			return true
		}
		switch NALType(codec, nal[0]) {
		case h265CRA, h265BLAWLP, h265BLAWRad, h265BLANLp:
			open = true
			return false
		}
		return true
	})
	return open
}

// IsRASL reports whether the access unit is a leading picture that references
// frames decoded before the random access point it follows (HEVC NAL types 8
// and 9).
//
// Do not use it to filter a live stream. Round 08 did exactly that, and Round 10
// measured what it cost: dropping the leading pictures broke the pictures that
// reference them, so a session on a 10 s open GOP logged four "Could not find
// ref with POC" lines per session and started later, while the same stream
// without the filter logged none. The helper stays for analysis only.
func IsRASL(codec Codec, data []byte) bool {
	if codec != CodecH265 {
		return false
	}
	rasl := false
	IterateNAL(data, func(nal []byte) bool {
		if len(nal) == 0 {
			return true
		}
		switch NALType(codec, nal[0]) {
		case h265RASL, h265RADL:
			rasl = true
			return false
		}
		return true
	})
	return rasl
}

// Classify reports whether the access unit contains a keyframe and whether it
// carries parameter sets. The library's own frame_type field proved useless on
// real hardware (always 0), so this parses the bitstream instead.
func Classify(codec Codec, data []byte) (keyframe, params bool) {
	IterateNAL(data, func(nal []byte) bool {
		if len(nal) == 0 {
			return true
		}
		switch codec {
		case CodecH265:
			switch NALType(codec, nal[0]) {
			case h265BLAWLP, h265BLAWRad, h265BLANLp, h265IDRWLp, h265IDRNLp, h265CRA:
				keyframe = true
			case h265VPS, h265SPS, h265PPS:
				params = true
			}
		case CodecH264:
			switch NALType(codec, nal[0]) {
			case h264IDR:
				keyframe = true
			case h264SPS, h264PPS:
				params = true
			}
		}
		return true
	})
	return keyframe, params
}

// IsAnnexB reports whether data starts with a 3- or 4-byte Annex-B start code.
// Cameras and the MIoT library deliver Annex-B; MP4 boxes need AVCC, so the
// recorder uses this to decide whether a conversion is needed.
func IsAnnexB(data []byte) bool {
	if len(data) >= 4 && data[0] == 0 && data[1] == 0 && data[2] == 0 && data[3] == 1 {
		return true
	}
	return len(data) >= 3 && data[0] == 0 && data[1] == 0 && data[2] == 1
}

// ToAVCC rewrites Annex-B start codes into 4-byte length prefixes (the layout
// MP4 boxes require). The returned slice is freshly allocated.
func ToAVCC(data []byte) []byte {
	nals := SplitNAL(data)
	total := 0
	for _, n := range nals {
		total += 4 + len(n)
	}
	out := make([]byte, 0, total)
	var hdr [4]byte
	for _, n := range nals {
		binary.BigEndian.PutUint32(hdr[:], uint32(len(n)))
		out = append(out, hdr[:]...)
		out = append(out, n...)
	}
	return out
}

// ParamSets returns the VPS/SPS/PPS (or SPS/PPS for H.264) NAL units found in
// data, in bitstream order.
func ParamSets(codec Codec, data []byte) [][]byte {
	var out [][]byte
	IterateNAL(data, func(nal []byte) bool {
		if len(nal) == 0 {
			return true
		}
		switch codec {
		case CodecH265:
			switch NALType(codec, nal[0]) {
			case h265VPS, h265SPS, h265PPS:
				out = append(out, nal)
			}
		case CodecH264:
			switch NALType(codec, nal[0]) {
			case h264SPS, h264PPS:
				out = append(out, nal)
			}
		}
		return true
	})
	return out
}
