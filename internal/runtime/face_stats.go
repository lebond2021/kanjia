package runtime

import "sync"

// faceStats counts what happened between "a person was detected" and "a face
// was stored". The old pipeline could only report "no face found", which hid
// the difference between three very different problems: the detector saw
// nothing (frame too small), the gates dropped it (too_small/low_score), or the
// frame never had the pixels at all. With 1092 person events producing 3
// candidates, that difference was the whole diagnosis.
//
// Volume is one increment per event at most, so a mutex is cheaper than
// juggling atomics per key.
type faceStats struct {
	mu sync.Mutex
	n  map[string]int64
}

func (s *faceStats) add(key string) { s.addN(key, 1) }

func (s *faceStats) addN(key string, n int64) {
	if n == 0 {
		return
	}
	s.mu.Lock()
	if s.n == nil {
		s.n = make(map[string]int64, 12)
	}
	s.n[key] += n
	s.mu.Unlock()
}

func (s *faceStats) snapshot() map[string]int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]int64, len(s.n))
	for k, v := range s.n {
		out[k] = v
	}
	return out
}
