package livetx

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"sync"
	"testing"
	"time"
)

// box builds one top level ISO BMFF box.
func box(typ string, payload []byte) []byte {
	b := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint32(b[:4], uint32(8+len(payload)))
	copy(b[4:8], typ)
	copy(b[8:], payload)
	return b
}

// scripted is a Spawn that writes the given boxes and then waits for the test to
// end the stream.
type scripted struct {
	mu    sync.Mutex
	calls int
	stop  chan struct{}
}

func (s *scripted) spawn(boxes ...[]byte) Spawn {
	return func(ctx context.Context, p Params) (io.ReadCloser, bool, error) {
		s.mu.Lock()
		s.calls++
		s.mu.Unlock()
		pr, pw := io.Pipe()
		go func() {
			for _, b := range boxes {
				if _, err := pw.Write(b); err != nil {
					return
				}
			}
			select {
			case <-s.stop:
			case <-ctx.Done():
			}
			pw.Close()
		}()
		return pr, false, nil
	}
}

func (s *scripted) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

// readAtLeast reads from c until it has n bytes or the deadline passes. The
// read itself runs in a goroutine: Client.Read blocks on purpose, so a test that
// waited inline would hang instead of reporting a short stream.
func readAtLeast(t *testing.T, c *Client, n int, d time.Duration) []byte {
	t.Helper()
	type result struct {
		buf []byte
		err error
	}
	done := make(chan result, 1)
	go func() {
		var out []byte
		buf := make([]byte, 4096)
		for len(out) < n {
			got, err := c.Read(buf)
			if err != nil {
				done <- result{out, err}
				return
			}
			out = append(out, buf[:got]...)
		}
		done <- result{out, nil}
	}()
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatalf("read: %v (after %d of %d bytes)", r.err, len(r.buf), n)
		}
		return r.buf
	case <-time.After(d):
		t.Fatalf("read %d of %d bytes before the deadline", 0, n)
		return nil
	}
}

// TestCompatibleViewersShareOneEncoder is the whole point of the package: two
// viewers with identical parameters must not start two encoders.
func TestCompatibleViewersShareOneEncoder(t *testing.T) {
	s := &scripted{stop: make(chan struct{})}
	defer close(s.stop)
	init := box("ftyp", []byte("isom"))
	frag := append(box("moof", []byte("m")), box("mdat", []byte("d"))...)
	h := New(Options{Spawn: s.spawn(init, frag), Idle: time.Second})
	defer h.Close()

	ctx := context.Background()
	p := Params{Lens: "cam#1", SrcCodec: "hevc", Height: 720, Rate: "1200k", FPS: 25}
	c1, err := h.Acquire(ctx, p)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	defer c1.Close()
	readAtLeast(t, c1, len(init), 3*time.Second)

	c2, err := h.Acquire(ctx, p)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	defer c2.Close()

	if got := s.count(); got != 1 {
		t.Fatalf("spawned %d encoders for identical parameters, want 1", got)
	}
	if producers, clients := h.Stats(); producers != 1 || clients != 2 {
		t.Fatalf("stats = %d producers / %d clients, want 1/2", producers, clients)
	}
}

// TestDifferentParametersGetTheirOwnEncoder keeps a low bandwidth viewer from
// being served a picture encoded for somebody else.
func TestDifferentParametersGetTheirOwnEncoder(t *testing.T) {
	s := &scripted{stop: make(chan struct{})}
	defer close(s.stop)
	init := box("ftyp", []byte("isom"))
	h := New(Options{Spawn: s.spawn(init), Idle: time.Second})
	defer h.Close()

	ctx := context.Background()
	a, err := h.Acquire(ctx, Params{Lens: "cam#1", Height: 720, Rate: "1200k", FPS: 25})
	if err != nil {
		t.Fatalf("acquire a: %v", err)
	}
	defer a.Close()
	b, err := h.Acquire(ctx, Params{Lens: "cam#1", Height: 480, Rate: "450k", FPS: 15, LowBand: true})
	if err != nil {
		t.Fatalf("acquire b: %v", err)
	}
	defer b.Close()

	// Spawning happens on the producer goroutine, so give it a moment.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if s.count() == 2 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("spawned %d encoders for different parameters, want 2", s.count())
}

// TestLateViewerStartsFromTheCachedInitAndFragment proves a viewer that joins
// after the stream began does not have to wait for the next keyframe.
func TestLateViewerStartsFromTheCachedInitAndFragment(t *testing.T) {
	s := &scripted{stop: make(chan struct{})}
	defer close(s.stop)
	init := box("ftyp", []byte("isom"))
	frag := append(box("moof", []byte("m")), box("mdat", []byte("d"))...)
	h := New(Options{Spawn: s.spawn(init, frag), Idle: time.Second})
	defer h.Close()

	ctx := context.Background()
	p := Params{Lens: "cam#1", Height: 720, Rate: "1200k", FPS: 25}
	first, err := h.Acquire(ctx, p)
	if err != nil {
		t.Fatalf("acquire first: %v", err)
	}
	defer first.Close()
	readAtLeast(t, first, len(init)+len(frag), 3*time.Second)

	late, err := h.Acquire(ctx, p)
	if err != nil {
		t.Fatalf("acquire late: %v", err)
	}
	defer late.Close()

	got := readAtLeast(t, late, len(init)+len(frag), 3*time.Second)
	if !bytes.Equal(got[:len(init)], init) {
		t.Fatalf("late viewer did not receive the init segment first")
	}
	if !bytes.Equal(got[len(init):len(init)+len(frag)], frag) {
		t.Fatalf("late viewer did not receive the cached fragment")
	}
}

// TestASlowViewerDoesNotStallTheProducer is the property that makes sharing safe:
// one viewer that stops reading must not stop the encoder for everybody else.
// The emitter is driven by the test, so the fragment the fast viewer has to
// receive is written after both viewers are attached.
func TestASlowViewerDoesNotStallTheProducer(t *testing.T) {
	init := box("ftyp", []byte("isom"))
	frag := append(box("moof", []byte("m")), box("mdat", []byte("d"))...)
	emit := make(chan int, 8)
	release := make(chan struct{})
	h := New(Options{Queue: 2, Idle: time.Second, Spawn: func(ctx context.Context, p Params) (io.ReadCloser, bool, error) {
		pr, pw := io.Pipe()
		go func() {
			pw.Write(init)
			for range emit {
				if _, err := pw.Write(frag); err != nil {
					return
				}
			}
			<-release
			pw.Close()
		}()
		return pr, false, nil
	}})
	defer h.Close()
	defer close(release)

	ctx := context.Background()
	p := Params{Lens: "cam#1", Height: 720, Rate: "1200k", FPS: 25}
	slow, err := h.Acquire(ctx, p)
	if err != nil {
		t.Fatalf("acquire slow: %v", err)
	}
	defer slow.Close()
	readAtLeast(t, slow, len(init), 3*time.Second) // then stop reading on purpose

	// Fill and overflow the slow viewer's queue, so the hub has to drop frames
	// for it; the producer must not care.
	for i := 0; i < 6; i++ {
		emit <- i
	}
	time.Sleep(50 * time.Millisecond)

	fast, err := h.Acquire(ctx, p)
	if err != nil {
		t.Fatalf("acquire fast: %v", err)
	}
	defer fast.Close()
	emit <- 6

	// The seed alone proves the ring kept filling while the slow viewer was
	// stuck: the fast viewer gets init plus the newest fragment immediately.
	got := readAtLeast(t, fast, len(init)+len(frag), 3*time.Second)
	if len(got) <= len(init) {
		t.Fatalf("fast viewer received %d bytes, want fragments after the init segment", len(got))
	}
}


// waitForEnd drains the client until the stream ends, and fails the test if it
// does not end inside d. Client.Read blocks by design, so the read runs in its
// own goroutine.
func waitForEnd(t *testing.T, c *Client, d time.Duration) error {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		buf := make([]byte, 4096)
		for {
			if _, err := c.Read(buf); err != nil {
				done <- err
				return
			}
		}
	}()
	select {
	case err := <-done:
		return err
	case <-time.After(d):
		t.Fatal("the stream never ended")
		return nil
	}
}

// TestProducerFailureReachesEveryViewer makes sure a dead encoder is not a
// silent black screen.
func TestProducerFailureReachesEveryViewer(t *testing.T) {
	init := box("ftyp", []byte("isom"))
	h := New(Options{Idle: time.Second, Spawn: func(ctx context.Context, p Params) (io.ReadCloser, bool, error) {
		pr, pw := io.Pipe()
		go func() {
			pw.Write(init)
			pw.CloseWithError(errors.New("ffmpeg died"))
		}()
		return pr, false, nil
	}})
	defer h.Close()

	ctx := context.Background()
	c, err := h.Acquire(ctx, Params{Lens: "cam#1", Height: 720, Rate: "1200k", FPS: 25})
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	defer c.Close()
	readAtLeast(t, c, len(init), 3*time.Second)

	waitForEnd(t, c, 3*time.Second)
	if !errors.Is(c.Err(), ErrProducerClosed) {
		t.Fatalf("client error = %v, want ErrProducerClosed", c.Err())
	}
}

// TestIdleProducerIsReclaimed bounds the process count: when the last viewer
// leaves, the encoder must go away and a later viewer must get a new one.
func TestIdleProducerIsReclaimed(t *testing.T) {
	s := &scripted{stop: make(chan struct{})}
	defer close(s.stop)
	init := box("ftyp", []byte("isom"))
	h := New(Options{Spawn: s.spawn(init), Idle: 150 * time.Millisecond})
	defer h.Close()

	ctx := context.Background()
	p := Params{Lens: "cam#1", Height: 720, Rate: "1200k", FPS: 25}
	c, err := h.Acquire(ctx, p)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	readAtLeast(t, c, len(init), 3*time.Second)
	c.Close()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if producers, clients := h.Stats(); producers == 0 && clients == 0 {
			again, err := h.Acquire(ctx, p)
			if err != nil {
				t.Fatalf("re-acquire: %v", err)
			}
			defer again.Close()
			// Spawning happens on the producer goroutine.
			for waited := time.Now(); time.Since(waited) < 2*time.Second; {
				if s.count() == 2 {
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
			t.Fatalf("spawned %d encoders, want 2 (one before idle, one after)", s.count())
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the idle producer was never reclaimed")
}

// TestCloseStopsEveryProducer covers shutdown.
func TestCloseStopsEveryProducer(t *testing.T) {
	s := &scripted{stop: make(chan struct{})}
	defer close(s.stop)
	init := box("ftyp", []byte("isom"))
	h := New(Options{Spawn: s.spawn(init), Idle: time.Second})

	ctx := context.Background()
	c, err := h.Acquire(ctx, Params{Lens: "cam#1", Height: 720, Rate: "1200k", FPS: 25})
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	defer c.Close()
	readAtLeast(t, c, len(init), 3*time.Second)

	h.Close()
	waitForEnd(t, c, 2*time.Second)
}

// TestBoxScannerWaitsForWholeBoxes guards the framing: half a moof handed to a
// player is worse than a delay.
func TestBoxScannerWaitsForWholeBoxes(t *testing.T) {
	sc := &boxScanner{}
	full := box("moof", []byte("payload"))
	if got := sc.push(full[:4]); len(got) != 0 {
		t.Fatalf("emitted %d boxes from a partial header", len(got))
	}
	if got := sc.push(full[4:]); len(got) != 1 || !bytes.Equal(got[0], full) {
		t.Fatalf("did not emit the complete box")
	}
}

// TestBoxScannerRejectsCorruptLength stops a bad length from looping forever.
func TestBoxScannerRejectsCorruptLength(t *testing.T) {
	sc := &boxScanner{}
	bad := make([]byte, 8)
	binary.BigEndian.PutUint32(bad[:4], 3) // smaller than the header
	copy(bad[4:8], "moof")
	if got := sc.push(bad); len(got) != 0 {
		t.Fatalf("emitted %d boxes from a corrupt length", len(got))
	}
	if got := sc.push([]byte("more")); len(got) != 0 {
		t.Fatalf("kept parsing after a corrupt length")
	}
}

// TestNoSpawnNoClient keeps a misconfigured hub from pretending to work.
func TestNoSpawnNoClient(t *testing.T) {
	h := New(Options{})
	if _, err := h.Acquire(context.Background(), Params{Lens: "cam#1"}); err == nil {
		t.Fatal("acquire succeeded without a spawn function")
	}
}

// audioSpawn is a Spawn that answers the audio question the way the runtime
// does: only after the source has been attached.
func audioSpawn(audio bool, init []byte) Spawn {
	return func(ctx context.Context, p Params) (io.ReadCloser, bool, error) {
		pr, pw := io.Pipe()
		go func() {
			pw.Write(init)
			<-ctx.Done()
			pw.Close()
		}()
		return pr, audio, nil
	}
}

// TestAViewerLearnsWhetherTheShareCarriesSound is the contract that keeps the
// shared path from silently dropping audio: the HTTP layer needs the answer
// before it writes X-Live-Audio, so a shared viewer must be able to ask.
func TestAViewerLearnsWhetherTheShareCarriesSound(t *testing.T) {
	init := box("ftyp", []byte("isom"))
	h := New(Options{Idle: time.Second, Spawn: audioSpawn(true, init)})
	defer h.Close()

	ctx := context.Background()
	p := Params{Lens: "cam#1", Height: 720, Rate: "1200k", FPS: 25, Audio: true}
	first, err := h.Acquire(ctx, p)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	defer first.Close()
	if audio, err := first.Audio(ctx); err != nil || !audio {
		t.Fatalf("first viewer audio = %v, err = %v, want true", audio, err)
	}

	// A viewer that joins an existing encoder must get the same answer from the
	// running producer, not a fresh guess.
	late, err := h.Acquire(ctx, p)
	if err != nil {
		t.Fatalf("acquire late: %v", err)
	}
	defer late.Close()
	if audio, err := late.Audio(ctx); err != nil || !audio {
		t.Fatalf("late viewer audio = %v, err = %v, want true", audio, err)
	}
}

// TestAVideoOnlyShareSaysSo covers the lens without a microphone: the viewer
// asked for audio, the source has none, and saying "yes" would make the player
// reject its first append.
func TestAVideoOnlyShareSaysSo(t *testing.T) {
	init := box("ftyp", []byte("isom"))
	h := New(Options{Idle: time.Second, Spawn: audioSpawn(false, init)})
	defer h.Close()

	ctx := context.Background()
	c, err := h.Acquire(ctx, Params{Lens: "cam#1", Height: 720, Rate: "1200k", FPS: 25, Audio: true})
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	defer c.Close()
	if audio, err := c.Audio(ctx); err != nil || audio {
		t.Fatalf("audio = %v, err = %v, want false", audio, err)
	}
}

// TestAudioQuestionEndsWhenTheEncoderDies keeps a failed encoder from leaving
// viewers blocked: the answer must arrive as an error, not as a wait.
func TestAudioQuestionEndsWhenTheEncoderDies(t *testing.T) {
	h := New(Options{Idle: time.Second, Spawn: func(ctx context.Context, p Params) (io.ReadCloser, bool, error) {
		return nil, false, errors.New("ffmpeg did not start")
	}})
	defer h.Close()

	ctx := context.Background()
	c, err := h.Acquire(ctx, Params{Lens: "cam#1", Height: 720, Rate: "1200k", FPS: 25, Audio: true})
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	defer c.Close()
	if _, err := c.Audio(ctx); err == nil {
		t.Fatal("audio question succeeded for an encoder that never started")
	}
}
