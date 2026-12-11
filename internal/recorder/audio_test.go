package recorder

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"kanjia/internal/media"
)

func audioFrame(ptsUS int64, size int) media.Frame {
	return media.Frame{
		Audio:    true,
		ACodec:   media.AudioOpus,
		Rate:     48000,
		Channels: 1,
		PTS:      ptsUS,
		Data:     make([]byte, size),
	}
}

// The header has to describe both tracks up front: a player reads the moov once
// and then expects every trak it was told about to appear in the fragments.
func TestBuildInitWritesBothTracks(t *testing.T) {
	withAudio := buildInit(media.CodecH265, 2560, 1440, []byte{1, 2, 3}, audioSpec{
		On: true, Codec: media.AudioOpus, Rate: 48000, Channels: 1,
	})
	if n := bytes.Count(withAudio, []byte("trak")); n != 2 {
		t.Fatalf("trak atoms: got %d, want 2", n)
	}
	if n := bytes.Count(withAudio, []byte("trex")); n != 2 {
		t.Fatalf("trex atoms: got %d, want 2", n)
	}
	if !bytes.Contains(withAudio, []byte("Opus")) {
		t.Fatal("no Opus sample entry")
	}

	videoOnly := buildInit(media.CodecH265, 2560, 1440, []byte{1, 2, 3}, audioSpec{})
	if n := bytes.Count(videoOnly, []byte("trak")); n != 1 {
		t.Fatalf("video-only trak atoms: got %d, want 1", n)
	}
	if bytes.Contains(videoOnly, []byte("Opus")) {
		t.Fatal("video-only header carries an audio sample entry")
	}
}

// Each packet becomes its own moof+mdat on track 2, timed by arrival.
func TestSegmentWritesAudioFragments(t *testing.T) {
	path := filepath.Join(t.TempDir(), "seg.mp4")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	s := &segment{file: f, path: path, audioOn: true, audioRate: 48000}

	start := int64(1_700_000_000_000_000)
	for i := 0; i < 3; i++ {
		if err := s.addAudio(audioFrame(start+int64(i)*20_000, 40)); err != nil {
			t.Fatalf("addAudio %d: %v", i, err)
		}
	}
	if s.aFrames != 3 {
		t.Fatalf("audio frames: got %d, want 3", s.aFrames)
	}
	if s.aDTS != 3*960 {
		t.Fatalf("audio dts: got %d, want %d", s.aDTS, 3*960)
	}
	if s.aBytes != 120 {
		t.Fatalf("audio bytes: got %d, want 120", s.aBytes)
	}
	if s.audioCodec != media.AudioOpus {
		t.Fatalf("audio codec: got %v", s.audioCodec)
	}

	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if n := bytes.Count(raw, []byte("moof")); n != 3 {
		t.Fatalf("moof atoms: got %d, want 3", n)
	}
	if n := bytes.Count(raw, []byte("mdat")); n != 3 {
		t.Fatalf("mdat atoms: got %d, want 3", n)
	}
}

// Audio never opens a segment: a file that starts with sound and no keyframe
// would not decode.
func TestAudioDoesNotOpenSegment(t *testing.T) {
	opt := Options{Root: t.TempDir(), Audio: true}
	opt.apply()
	r := NewRecorder(opt, "cam#1", "cam", "1")
	r.mode = ModeContinuous

	if err := r.Write(audioFrame(1_700_000_000_000_000, 40)); err != nil {
		t.Fatalf("write audio: %v", err)
	}
	if r.seg != nil {
		t.Fatal("audio opened a segment")
	}
	if r.audioDropped != 1 {
		t.Fatalf("audioDropped: got %d, want 1", r.audioDropped)
	}
}

// With sound switched off the packet is dropped, not written.
func TestAudioDroppedWhenDisabled(t *testing.T) {
	opt := Options{Root: t.TempDir()}
	opt.apply()
	r := NewRecorder(opt, "cam#1", "cam", "1")
	r.seg = &segment{audioOn: false}

	if err := r.Write(audioFrame(1_700_000_000_000_000, 40)); err != nil {
		t.Fatalf("write audio: %v", err)
	}
	if r.audioDropped != 1 {
		t.Fatalf("audioDropped: got %d, want 1", r.audioDropped)
	}
}

// AudioFor overrides the global switch per lens: an RTSP camera is pulled with
// -an, so a segment of that lens must not declare an Opus track with zero
// packets (KJ-R12-003).
func TestAudioForSkipsTheTrackForALensWithoutSound(t *testing.T) {
	opt := Options{
		Root:  t.TempDir(),
		Audio: true,
		AudioFor: func(lens string) bool {
			return lens != "rtsp#1"
		},
	}
	opt.apply()

	silent := NewRecorder(opt, "rtsp#1", "cam", "1")
	silent.mode = ModeContinuous
	if silent.audioWanted() {
		t.Fatal("audioWanted: an RTSP lens asked for an audio track")
	}

	voiced := NewRecorder(opt, "mi#1", "cam", "1")
	voiced.mode = ModeContinuous
	if !voiced.audioWanted() {
		t.Fatal("audioWanted: a camera with sound was denied its track")
	}

	// And a segment opened without a track refuses audio packets instead of
	// writing them into a track the initialisation segment never declared.
	silent.seg = &segment{audioOn: false}
	if err := silent.Write(audioFrame(1_700_000_000_000_000, 40)); err != nil {
		t.Fatalf("write audio: %v", err)
	}
	if silent.audioDropped != 1 {
		t.Fatalf("audioDropped: got %d, want 1", silent.audioDropped)
	}
}
