package runtime

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"
)

// stuckWriter accepts nothing and never returns: a client that stopped reading.
type stuckWriter struct{ started chan struct{} }

func newStuckWriter() *stuckWriter {
	return &stuckWriter{started: make(chan struct{}, 1)}
}

func (s *stuckWriter) Write(p []byte) (int, error) {
	select {
	case s.started <- struct{}{}:
	default:
	}
	select {} // block forever, like a socket whose peer stopped reading
}

// TestASharedViewerThatStopsReadingEnds covers the shared path's own bound: the
// encoder is healthy and keeps producing, but this one client accepts nothing,
// so its response has to end instead of hanging on a frozen picture.
func TestASharedViewerThatStopsReadingEnds(t *testing.T) {
	src := bytes.NewReader(bytes.Repeat([]byte{0xAB}, 64<<10))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	n, err := copyBoundedWithin(ctx, newStuckWriter(), src, 60*time.Millisecond)
	if !errors.Is(err, errWriteStalled) {
		t.Fatalf("copy returned %v after %d bytes, want errWriteStalled", err, n)
	}
}

// TestASharedViewerFasterThanTheBoundIsNotTouched keeps the bound honest: it
// measures inactivity, not duration, so a slow but live client keeps its stream.
func TestASharedViewerFasterThanTheBoundIsNotTouched(t *testing.T) {
	src := bytes.NewReader(bytes.Repeat([]byte{0xCD}, 8<<10))
	var got bytes.Buffer
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	n, err := copyBoundedWithin(ctx, &got, src, 5*time.Second)
	if err != nil {
		t.Fatalf("copy: %v", err)
	}
	if n != 8<<10 || got.Len() != 8<<10 {
		t.Fatalf("copied %d bytes into %d, want %d", n, got.Len(), 8<<10)
	}
}

// TestASharedCopyStopsWhenTheEncoderEnds guards against a reader that goes away
// being reported as a stalled client.
func TestASharedCopyStopsWhenTheEncoderEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	n, err := copyBoundedWithin(ctx, io.Discard, bytes.NewReader(nil), 5*time.Second)
	if err != nil || n != 0 {
		t.Fatalf("copy of an empty stream returned %d, %v", n, err)
	}
}
