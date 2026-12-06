package httpapi

import (
	"bufio"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"kanjia/internal/runtime"
	"kanjia/internal/store"
)

// fakeStreamLive implements just the two methods the stream endpoint needs.
// Everything else panics if called, which is what we want: a stream must not
// touch the camera side.
type fakeStreamLive struct {
	Live

	mu    sync.Mutex
	chans []chan runtime.EventNote
	open  int
}

func (f *fakeStreamLive) SubscribeEvents() (<-chan runtime.EventNote, func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ch := make(chan runtime.EventNote, 8)
	f.chans = append(f.chans, ch)
	f.open++
	return ch, func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.open--
	}
}

func (f *fakeStreamLive) EventStreamCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.open
}

func (f *fakeStreamLive) last() chan runtime.EventNote {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.chans[len(f.chans)-1]
}

// openStream starts a request and returns the response once the headers are in.
func openStream(t *testing.T, h *harness, token string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, h.srv.URL+"/api/events/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// readLine reads one line with a deadline so a broken stream fails the test
// instead of hanging it.
func readLine(t *testing.T, br *bufio.Reader) string {
	t.Helper()
	type result struct {
		line string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		s, err := br.ReadString('\n')
		done <- result{s, err}
	}()
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatalf("read: %v", r.err)
		}
		return strings.TrimRight(r.line, "\r\n")
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for a stream line")
		return ""
	}
}

func TestEventStreamNeedsALogin(t *testing.T) {
	fake := &fakeStreamLive{}
	h := newHarnessWith(t, fake)

	res := openStream(t, h, "")
	defer res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", res.StatusCode)
	}
	if n := fake.EventStreamCount(); n != 0 {
		t.Fatalf("opened %d streams for an anonymous request", n)
	}
}

func TestEventStreamPushesWhatItIsGiven(t *testing.T) {
	fake := &fakeStreamLive{}
	h := newHarnessWith(t, fake)
	token := h.login(t)

	res := openStream(t, h, token)
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.StatusCode)
	}
	if ct := res.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("content-type = %q", ct)
	}
	br := bufio.NewReader(res.Body)
	if line := readLine(t, br); line != "retry: 3000" {
		t.Fatalf("first line = %q, want the retry hint", line)
	}
	if line := readLine(t, br); line != "" {
		t.Fatalf("expected a blank line after retry, got %q", line)
	}

	fake.last() <- runtime.EventNote{Kind: runtime.NoteEvent, Event: store.Event{ID: 4242, Type: "person"}}

	if line := readLine(t, br); line != "event: event" {
		t.Fatalf("event line = %q", line)
	}
	data := strings.TrimPrefix(readLine(t, br), "data: ")
	var note runtime.EventNote
	if err := json.Unmarshal([]byte(data), &note); err != nil {
		t.Fatalf("data is not JSON: %v (%q)", err, data)
	}
	if note.Event.ID != 4242 || note.Kind != runtime.NoteEvent {
		t.Fatalf("note = %+v", note)
	}
	if line := readLine(t, br); line != "" {
		t.Fatalf("expected a blank line after the note, got %q", line)
	}
}

func TestEventStreamCapsOneAccount(t *testing.T) {
	fake := &fakeStreamLive{}
	h := newHarnessWith(t, fake)
	token := h.login(t)

	var opened []*http.Response
	for i := 0; i < maxStreamsPerUser; i++ {
		res := openStream(t, h, token)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("stream %d: status = %d", i, res.StatusCode)
		}
		opened = append(opened, res)
	}
	defer func() {
		for _, res := range opened {
			res.Body.Close()
		}
	}()

	over := openStream(t, h, token)
	defer over.Body.Close()
	if over.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("fifth stream: status = %d, want 429", over.StatusCode)
	}
}
