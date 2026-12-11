package media

// Opus packet timing, straight from RFC 6716 §3.1 (the TOC byte).
//
// The recorder needs to know how long an audio packet lasts, because an mp4
// sample carries its duration in the fragment header. The Xiaomi path has no
// choice but to guess from arrival gaps; an RTSP pull can do better, because
// every Opus packet states its own frame duration in the first byte. Getting
// this wrong is not cosmetic: measured on a real RTSP camera, guessing from
// arrival gaps inflated a 60 s segment's audio track to 85 s, because the
// packets arrive in bursts and every burst looked like a 40 ms packet.
// opusFrameMs returns the duration of one Opus frame for a TOC config.
//
// RFC 6716 table 2 groups the 32 configs into four modes of four durations
// each, except the two hybrid groups, which only offer 10 and 20 ms.
func opusFrameMs(config int) float64 {
	switch {
	case config < 12: // SILK narrow/medium/wide band
		return []float64{10, 20, 40, 60}[config%4]
	case config < 20: // hybrid SWB / FB
		return []float64{10, 20}[config%2]
	default: // CELT narrow/wide/super-wide/full band
		return []float64{2.5, 5, 10, 20}[config%4]
	}
}

// OpusPacketSamples returns how many samples at rate one Opus packet carries.
// It returns 0 when the packet is too short to parse, which tells the caller to
// fall back to arrival timing.
func OpusPacketSamples(pkt []byte, rate int) int {
	if len(pkt) < 1 || rate <= 0 {
		return 0
	}
	toc := pkt[0]
	config := int(toc >> 3)
	frames := 1
	switch toc & 0x03 {
	case 1, 2:
		frames = 2
	case 3:
		if len(pkt) < 2 {
			return 0
		}
		frames = int(pkt[1] & 0x3F)
		if frames <= 0 {
			return 0
		}
	}
	perFrame := int(opusFrameMs(config) * float64(rate) / 1000)
	if perFrame <= 0 {
		return 0
	}
	return perFrame * frames
}
