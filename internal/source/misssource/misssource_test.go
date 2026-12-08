package misssource

import (
	"testing"

	"kanjia/internal/media"
	"kanjia/internal/xiaomi/proto/miss"
)

// The codec ids are the camera's numbering, and getting one wrong turns a video
// packet into an audio frame (or drops it) without any error anywhere. These
// cases are the whole mapping.
func TestFrameFromPacketMapsCodecs(t *testing.T) {
	payload := []byte{0x00, 0x00, 0x00, 0x01, 0x65, 0x88, 0x84, 0x00}

	cases := []struct {
		name     string
		codecID  uint32
		want     bool
		video    media.Codec
		audio    bool
		audioOut media.AudioCodec
	}{
		{"h264", 4, true, media.CodecH264, false, media.AudioUnknown},
		{"h265", 5, true, media.CodecH265, false, media.AudioUnknown},
		{"opus", 1032, true, media.CodecUnknown, true, media.AudioOpus},
		{"unknown", 9, false, media.CodecUnknown, false, media.AudioUnknown},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, ok := frameFromPacket("cam#1", &miss.Packet{CodecID: c.codecID, Payload: payload}, 1234, true)
			if ok != c.want {
				t.Fatalf("kept = %v, want %v", ok, c.want)
			}
			if !ok {
				return
			}
			if f.Audio != c.audio {
				t.Errorf("Audio = %v, want %v", f.Audio, c.audio)
			}
			if c.audio {
				if f.ACodec != c.audioOut {
					t.Errorf("ACodec = %q, want %q", f.ACodec, c.audioOut)
				}
				if f.Rate != 48000 || f.Channels != 1 {
					t.Errorf("rate/channels = %d/%d, want 48000/1", f.Rate, f.Channels)
				}
			} else if f.Codec != c.video {
				t.Errorf("Codec = %q, want %q", f.Codec, c.video)
			}
			if f.Lens != "cam#1" {
				t.Errorf("Lens = %q", f.Lens)
			}
			if f.PTS != 1234 {
				t.Errorf("PTS = %d, want the arrival stamp", f.PTS)
			}
		})
	}
}

func TestFrameFromPacketDropsWhatWeCannotUse(t *testing.T) {
	payload := []byte{0x00, 0x00, 0x01, 0x02}

	if _, ok := frameFromPacket("cam#1", &miss.Packet{CodecID: 4}, 1, true); ok {
		t.Error("an empty payload must be dropped")
	}
	if _, ok := frameFromPacket("cam#1", nil, 1, true); ok {
		t.Error("a nil packet must be dropped")
	}
	if _, ok := frameFromPacket("cam#1", &miss.Packet{CodecID: 1032, Payload: payload}, 1, false); ok {
		t.Error("audio must be dropped when the recorder has sound turned off")
	}
	if _, ok := frameFromPacket("cam#1", &miss.Packet{CodecID: 4, Payload: payload}, 1, false); !ok {
		t.Error("turning sound off must not drop video")
	}
}

// Timestamp is milliseconds and SrcTS is what the recorder uses for ordering;
// the units have to survive the conversion.
func TestFrameFromPacketCarriesTimestamps(t *testing.T) {
	pkt := &miss.Packet{CodecID: 5, Sequence: 77, Timestamp: 1796699874000, Payload: []byte{0x00, 0x00, 0x01, 0x26}}
	f, ok := frameFromPacket("cam#2", pkt, 99, true)
	if !ok {
		t.Fatal("packet dropped")
	}
	if f.Seq != 77 {
		t.Errorf("Seq = %d, want 77", f.Seq)
	}
	if f.SrcTS != 1796699874000 {
		t.Errorf("SrcTS = %d, want the camera stamp", f.SrcTS)
	}
}

func TestApplyKeepsTransportSane(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", "auto"},
		{"auto", "auto"},
		{"lan", "lan"},
		{"wan", "wan"},
		{"WAN", "auto"},
		{"carrier-pigeon", "auto"},
	}
	for _, c := range cases {
		cfg := Config{IP: "192.168.50.14", Transport: c.in}
		cfg.apply()
		if cfg.Transport != c.want {
			t.Errorf("apply(%q).Transport = %q, want %q", c.in, cfg.Transport, c.want)
		}
	}
}

func TestApplySendsAnAddresslessCameraToTheCloud(t *testing.T) {
	// An imported camera on another network has no LAN address. "auto" cannot
	// mean "try the LAN" there, so it becomes wan; an explicit lan still stands
	// (and is rejected later, with a reason).
	cases := []struct{ in, want string }{
		{"", "wan"},
		{"auto", "wan"},
		{"wan", "wan"},
		{"lan", "lan"},
	}
	for _, c := range cases {
		cfg := Config{Transport: c.in}
		cfg.apply()
		if cfg.Transport != c.want {
			t.Errorf("apply(%q) without an ip = %q, want %q", c.in, cfg.Transport, c.want)
		}
	}
}

func TestCheckAddressOnlyStopsAForcedLAN(t *testing.T) {
	cases := []struct {
		ip, transport string
		wantErr       bool
	}{
		{"192.168.50.14", "auto", false},
		{"192.168.50.14", "lan", false},
		{"192.168.50.14", "wan", false},
		// No address: the cloud path is fine, a forced LAN is not.
		{"", "auto", false},
		{"", "wan", false},
		{"", "lan", true},
		{"   ", "lan", true},
	}
	for _, c := range cases {
		err := checkAddress(c.ip, c.transport)
		if (err != nil) != c.wantErr {
			t.Errorf("checkAddress(%q, %q) err = %v, want error %v", c.ip, c.transport, err, c.wantErr)
		}
	}
}
