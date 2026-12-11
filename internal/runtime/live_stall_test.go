package runtime

import (
	"context"
	"errors"
	"testing"
	"time"
)

// blockingWriter accepts one write and then never returns, which is what an
// encoder that stopped reading its stdin looks like from this side.
type blockingWriter struct {
	started chan struct{}
	release chan struct{}
}

func newBlockingWriter() *blockingWriter {
	return &blockingWriter{started: make(chan struct{}, 1), release: make(chan struct{})}
}

func (b *blockingWriter) Write(p []byte) (int, error) {
	select {
	case b.started <- struct{}{}:
	default:
	}
	<-b.release
	return len(p), nil
}

// TestAPutWithNoRoomGivesUp covers the escape hatch that makes the stall bound
// real: once the queue is full and the encoder is not draining it, a put that
// waited for room must return DeadlineExceeded instead of blocking the live loop
// for as long as the client stays connected.
func TestAPutWithNoRoomGivesUp(t *testing.T) {
	w := newBlockingWriter()
	sink := newVideoSink(w, false)
	// Get the writer goroutine stuck on its first frame, then fill the queue.
	if _, err := sink.write([]byte{0x00}); err != nil {
		t.Fatalf("first write: %v", err)
	}
	<-w.started
	filled := 0
	for i := 0; i < 64; i++ {
		if !sink.try([]byte{byte(i)}) {
			break
		}
		filled++
	}
	if filled == 0 {
		t.Fatal("the queue never filled, so this test proves nothing")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	err := sink.put(ctx, []byte{0xFF})
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("put returned %v, want context.DeadlineExceeded after the bound", err)
	}
	close(w.release)
}

// TestTheSinkQueueIsBounded keeps the bound honest: an unbounded queue would
// make the wait never happen, and a stalled viewer would never be closed.
func TestTheSinkQueueIsBounded(t *testing.T) {
	w := newBlockingWriter()
	sink := newVideoSink(w, false)
	if _, err := sink.write([]byte{0x00}); err != nil {
		t.Fatalf("first write: %v", err)
	}
	<-w.started
	filled := 0
	for i := 0; i < 1000; i++ {
		if !sink.try([]byte{byte(i)}) {
			break
		}
		filled++
	}
	close(w.release)
	if filled > 256 {
		t.Fatalf("the sink queued %d frames without the encoder reading any, want a bounded buffer", filled)
	}
}
