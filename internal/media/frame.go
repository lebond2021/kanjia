// Package media holds the bitstream types shared by the hub, the recorder and
// the live transports.
package media

// Codec is the video codec of a frame.
type Codec uint8

// Supported video codecs.
const (
	CodecUnknown Codec = 0
	CodecH264    Codec = 1
	CodecH265    Codec = 2
)

// String implements fmt.Stringer.
func (c Codec) String() string {
	switch c {
	case CodecH264:
		return "h264"
	case CodecH265:
		return "hevc"
	default:
		return "unknown"
	}
}

// Frame is one access unit (a complete frame, Annex-B/AVCC payload intact).
type Frame struct {
	Codec     Codec
	Keyframe  bool
	HasParams bool   // VPS/SPS/PPS present in this frame
	PTS       int64  // microseconds of arrival, UTC epoch
	SrcTS     uint64 // timestamp reported by the camera library (diagnostics only)
	Seq       uint32 // monotonic per stream
	Lens      string // logical lens id, e.g. "1036357973#0"
	Data      []byte
}

// Size returns the payload length in bytes.
func (f Frame) Size() int { return len(f.Data) }
