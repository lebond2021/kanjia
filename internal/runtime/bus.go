package runtime

import (
	"sync"

	"kanjia/internal/store"
)

// EventBus fans newly stored events and alerts out to live subscribers — the
// SSE endpoint behind the phone and the browser's event badge.
//
// It is deliberately lossy. A subscriber that stops reading loses messages
// instead of stalling the detector, because every message is also a row in
// SQLite: the client can always catch up with GET /api/events?from=<ms>.
type EventBus struct {
	mu     sync.Mutex
	subs   map[int]chan EventNote
	nextID int
}

// EventNote is one pushed message. Kind tells the client which field is set.
type EventNote struct {
	Kind  string      `json:"kind"`
	Event store.Event `json:"event,omitempty"`
	Alert store.Alert `json:"alert,omitempty"`
}

// Kinds of EventNote.
const (
	NoteEvent = "event"
	NoteAlert = "alert"
)

// busBuffer is how many messages a slow subscriber may fall behind before it
// starts dropping. One detector burst is a handful of events, so 32 is plenty.
const busBuffer = 32

// maxSubscribers caps the number of open streams. Each one holds a goroutine
// and a socket; a phone and a couple of browser tabs never need more.
const maxSubscribers = 16

func newEventBus() *EventBus {
	return &EventBus{subs: make(map[int]chan EventNote)}
}

// Subscribe returns a channel of notes and a function that releases it. The
// channel is closed by the release function, so a reader that ranges over it
// ends cleanly. A nil channel means the bus is full.
func (b *EventBus) Subscribe() (<-chan EventNote, func()) {
	if b == nil {
		return nil, func() {}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.subs) >= maxSubscribers {
		return nil, func() {}
	}
	id := b.nextID
	b.nextID++
	ch := make(chan EventNote, busBuffer)
	b.subs[id] = ch
	return ch, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if c, ok := b.subs[id]; ok {
			delete(b.subs, id)
			close(c)
		}
	}
}

// Publish hands a note to every subscriber without blocking. A full channel
// loses that message, which is the point.
func (b *EventBus) Publish(n EventNote) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, ch := range b.subs {
		select {
		case ch <- n:
		default:
		}
	}
}

// Count reports how many streams are open, for /metrics and diagnostics.
func (b *EventBus) Count() int {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.subs)
}

// SubscribeEvents opens a stream of new events and alerts.
func (r *Runtime) SubscribeEvents() (<-chan EventNote, func()) {
	return r.bus.Subscribe()
}

// EventStreamCount reports the number of open streams.
func (r *Runtime) EventStreamCount() int {
	return r.bus.Count()
}

// publishEvent tells live subscribers a row was just stored. Callers hold no
// lock: the bus drops instead of blocking.
func (r *Runtime) publishEvent(ev store.Event) {
	r.bus.Publish(EventNote{Kind: NoteEvent, Event: ev})
}

// publishAlert does the same for a newly raised (or re-raised) alert.
func (r *Runtime) publishAlert(a store.Alert) {
	r.bus.Publish(EventNote{Kind: NoteAlert, Alert: a})
}
