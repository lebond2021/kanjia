package recorder

import (
	"errors"
	"os"
	"strings"
	"testing"

	"kanjia/internal/media"
)

// keyframeWithParams builds an H.264 keyframe carrying an SPS and a PPS, which
// is the minimum the muxer needs before it can open a segment.
func keyframeWithParams(ptsUS int64) media.Frame {
	nal := func(b ...byte) []byte { return append([]byte{0, 0, 0, 1}, b...) }
	data := nal(0x67, 0x42, 0x00, 0x1e, 0x95, 0xa8, 0x28, 0x0f, 0x00, 0x44, 0xfc, 0xb8, 0x08, 0x80)
	data = append(data, nal(0x68, 0xce, 0x3c, 0x80)...)
	data = append(data, nal(0x65, 0x88, 0x84, 0x00, 0x33, 0xff)...)
	return media.Frame{
		Codec:     media.CodecH264,
		Keyframe:  true,
		HasParams: true,
		PTS:       ptsUS,
		Data:      data,
	}
}

// The recordings volume is gone, so a segment must not be opened. Before this
// check existed, os.MkdirAll would happily build the camera/day tree on the
// host's system disk and the recording would fill it.
func TestRootCheckBlocksASegmentOnAnotherDisk(t *testing.T) {
	root := t.TempDir()
	asked := 0
	opt := Options{
		Root: root,
		RootCheck: func(got string) error {
			asked++
			if got != root {
				t.Fatalf("RootCheck got %q, want the recordings root %q", got, root)
			}
			return errors.New("录像目录所在的文件系统变了")
		},
	}
	opt.apply()
	r := NewRecorder(opt, "cam#1", "cam", "1")
	r.mode = ModeContinuous

	err := r.Write(keyframeWithParams(1_700_000_000_000_000))
	if err == nil {
		t.Fatal("a segment was opened on a volume the guard rejected")
	}
	if !strings.Contains(err.Error(), "refusing to open a segment") {
		t.Fatalf("error = %q, want the refusal to name itself", err)
	}
	if asked != 1 {
		t.Fatalf("RootCheck ran %d times, want 1", asked)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("read root: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("the refused segment still created %d entries under the root", len(entries))
	}
}

// And when the check passes the segment is written as before: the guard must
// not turn into an outage of its own.
func TestRootCheckPassingLetsTheSegmentOpen(t *testing.T) {
	root := t.TempDir()
	opt := Options{Root: root, RootCheck: func(string) error { return nil }}
	opt.apply()
	r := NewRecorder(opt, "cam#1", "cam", "1")
	r.mode = ModeContinuous

	if err := r.Write(keyframeWithParams(1_700_000_000_000_000)); err != nil {
		t.Fatalf("write: %v", err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("read root: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("the accepted segment was not created")
	}
}
