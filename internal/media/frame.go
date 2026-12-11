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

// AudioCodec is the codec of an audio sample.
type AudioCodec uint8

// Supported audio codecs. Opus is what the Xiaomi cameras send (48 kHz mono,
// 20 ms packets); AAC is what an RTSP camera or ffmpeg hands us.
const (
	AudioUnknown AudioCodec = 0
	AudioOpus    AudioCodec = 1
	AudioAAC     AudioCodec = 2
)

// String implements fmt.Stringer.
func (a AudioCodec) String() string {
	switch a {
	case AudioOpus:
		return "opus"
	case AudioAAC:
		return "aac"
	default:
		return "unknown"
	}
}

// Frame is one access unit (a complete frame, Annex-B/AVCC payload intact).
//
// A frame is either video or audio. Audio frames carry one compressed packet
// (an Opus packet is 20 ms; an AAC access unit is 1024 samples) and reuse the
// same Lens/PTS/Seq fields so the recorder can interleave the two tracks by
// arrival time.
type Frame struct {
	Codec     Codec
	Keyframe  bool
	HasParams bool   // VPS/SPS/PPS present in this frame
	PTS       int64  // microseconds of arrival, UTC epoch
	SrcTS     uint64 // timestamp reported by the camera library (diagnostics only)
	Seq       uint32 // monotonic per stream
	Lens      string // logical lens id, e.g. "1036357973#0"
	Data      []byte

	// Audio marks a frame that carries sound. Video consumers (motion, AI,
	// HLS, live, RTSP, WebRTC) skip these; the recorder writes them into a
	// second track.
	Audio    bool
	ACodec   AudioCodec
	Rate     int // samples per second, e.g. 48000
	Channels int // 1 for the Xiaomi cameras
	// Samples is how many audio samples this packet carries, when the source
	// knows it (an Ogg-Opus page states it as a granule delta). Zero means
	// unknown, and the recorder falls back to the arrival gap — which is what
	// the Xiaomi cameras need, since their packets carry no timestamp.
	Samples int
}

// Size returns the payload length in bytes.
func (f Frame) Size() int { return len(f.Data) }
