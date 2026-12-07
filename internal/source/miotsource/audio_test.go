package miotsource

import (
	"testing"

	"kanjia/internal/media"
	"kanjia/internal/miotlib"
)

// The audio packets arrive on the same callback as video, tagged with a codec
// id the video path does not know. They have to come out as audio frames with
// the rate the camera actually uses, or the muxer writes a track nothing can
// play.
func TestOnAudioEmitsOpusFrames(t *testing.T) {
	s := New(Config{DID: "cam", Audio: true, Queue: 4})
	s.onAudio(miotlib.Frame{CodecID: miotlib.CodecOpus, Channel: 0, Data: make([]byte, 60)})

	select {
	case f := <-s.ch:
		if !f.Audio {
			t.Fatal("frame is not marked as audio")
		}
		if f.ACodec != media.AudioOpus {
			t.Fatalf("codec: got %v, want opus", f.ACodec)
		}
		if f.Rate != 48000 || f.Channels != 1 {
			t.Fatalf("rate/channels: got %d/%d, want 48000/1", f.Rate, f.Channels)
		}
		if f.Lens != "cam#1" {
			t.Fatalf("lens: got %q, want cam#1", f.Lens)
		}
		if f.Seq == 0 {
			t.Fatal("audio sequence number was not assigned")
		}
	default:
		t.Fatal("no audio frame was emitted")
	}
}

// With sound off the camera should not even be asked; if a packet slips through
// anyway it must not reach the recorder.
func TestOnAudioHonoursTheSwitch(t *testing.T) {
	s := New(Config{DID: "cam", Audio: false, Queue: 4})
	s.onAudio(miotlib.Frame{CodecID: miotlib.CodecOpus, Data: make([]byte, 60)})

	select {
	case f := <-s.ch:
		t.Fatalf("emitted a frame with audio off: %+v", f)
	default:
	}
}
