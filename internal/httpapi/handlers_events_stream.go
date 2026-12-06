package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// The event stream is how a phone learns that someone walked past without
// asking every few seconds. It is plain SSE: one long response, one JSON line
// per note, a comment line every 25 seconds so proxies keep the socket open.

const (
	// maxStreamsPerUser keeps one open tab from holding every slot. The phone
	// uses one, a browser tab one; four leaves room for a reload race.
	maxStreamsPerUser = 4
	// streamHeartbeat must stay below the idle timeout of whatever sits in
	// front of us (nginx defaults to 60 s).
	streamHeartbeat = 25 * time.Second
)

// handleEventStream serves GET /api/events/stream.
func (s *Server) handleEventStream(w http.ResponseWriter, r *http.Request) {
	if s.d.Live == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "runtime_unavailable"})
		return
	}
	fl, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "no_streaming"})
		return
	}

	who := "anonymous"
	if p, ok := principalFrom(r.Context()); ok && p.Username != "" {
		who = p.Username
	}
	if !s.acquireStream(who) {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{
			"error":   "too_many_streams",
			"message": "this account already has four open event streams",
		})
		return
	}
	defer s.releaseStream(who)

	ch, cancel := s.d.Live.SubscribeEvents()
	defer cancel()
	if ch == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "no_stream_slots"})
		return
	}

	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no") // nginx would otherwise buffer the stream
	w.WriteHeader(http.StatusOK)

	// retry tells EventSource how long to wait before reconnecting; the phone
	// uses the same number when it has to rebuild the connection itself.
	fmt.Fprint(w, "retry: 3000\n\n")
	fl.Flush()

	beat := time.NewTicker(streamHeartbeat)
	defer beat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case note, ok := <-ch:
			if !ok {
				return // the bus closed under us (shutdown)
			}
			body, err := json.Marshal(note)
			if err != nil {
				continue
			}
			if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", note.Kind, body); err != nil {
				return
			}
			fl.Flush()
		case <-beat.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			fl.Flush()
		}
	}
}

func (s *Server) acquireStream(who string) bool {
	s.streamMu.Lock()
	defer s.streamMu.Unlock()
	if s.streams == nil {
		s.streams = make(map[string]int)
	}
	if s.streams[who] >= maxStreamsPerUser {
		return false
	}
	s.streams[who]++
	return true
}

func (s *Server) releaseStream(who string) {
	s.streamMu.Lock()
	defer s.streamMu.Unlock()
	if s.streams[who] <= 1 {
		delete(s.streams, who)
		return
	}
	s.streams[who]--
}
