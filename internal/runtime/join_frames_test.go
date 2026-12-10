package runtime

import (
	"testing"

	"kanjia/internal/media"
)

// The frames the live path buffers before it has a keyframe are collected while
// the viewer waits, so they all precede the join point. This is where the
// filter used to betray itself: the first buffered frame disarmed it, and the
// leading pictures that arrive after the CRA then reached ffmpeg, four "Could
// not find ref with POC" per session on a 10 s open GOP.

func TestJoinFramesSkipTheBufferBeforeAnOpenGOPStart(t *testing.T) {
	pending := []media.Frame{
		au(media.CodecH265, 1),
		au(media.CodecH265, 1),
	}
	f := raslFilter{pending: true}
	if got := f.joinFrames(pending); len(got) != 0 {
		t.Fatalf("wrote %d frames buffered before the CRA, want 0", len(got))
	}
	if !f.pending {
		t.Fatal("the filter disarmed while scanning the buffer; the leading pictures would go through")
	}
	if !f.drop(au(media.CodecH265, 8)) {
		t.Fatal("the leading picture that follows the CRA was written to the decoder")
	}
}

func TestJoinFramesKeepTheBufferWhenTheJoinPointIsAnIDR(t *testing.T) {
	pending := []media.Frame{
		au(media.CodecH265, 1),
	}
	f := raslFilter{}
	if got := f.joinFrames(pending); len(got) != 1 {
		t.Fatalf("wrote %d frames after an IDR join, want 1", len(got))
	}
}

func TestJoinFramesOnH264WriteEverything(t *testing.T) {
	pending := []media.Frame{
		au(media.CodecH264, 1),
	}
	f := raslFilter{}
	if got := f.joinFrames(pending); len(got) != 1 {
		t.Fatalf("wrote %d H.264 frames, want 1", len(got))
	}
}
