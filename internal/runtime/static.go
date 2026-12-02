package runtime

import (
	"context"
	"encoding/json"
	"math"
	"sync"
	"time"

	"kanjia/internal/ai"
	"kanjia/internal/store"
)

// A fixed scene keeps producing the same detection: a red lantern by the gate,
// a floor lamp in the corner, a parked trailer. YOLO scores them high enough to
// clear any sane threshold, so raising the threshold would only hide the
// lanterns while also hiding real people.
//
// The discriminator is repetition, not confidence. A box that keeps coming back
// in the same place, hours apart, on a camera that has not moved, is scenery.
// Real people do not stand in the same three-square-metre box from 06:28 to
// 22:43.
const (
	// A fixed object's box jitters by a few percent between frames — the same
	// lantern came back as 0.111×0.417×0.072×0.152 and 0.125×0.430×0.058×0.139
	// in one evening (IoU 0.72). Matching on IoU alone therefore split one
	// lantern into five "different" objects and nothing was ever suppressed.
	staticIoU     = 0.55
	staticCenter  = 0.05 // centre distance, in frame fractions
	staticSizeLo  = 0.6  // W and H ratio bounds for the centre-distance match
	staticSizeHi  = 1.6
	staticMinHits = 4
	staticMinSpan = 20 * time.Minute
	staticForget  = 24 * time.Hour
	staticMaxSpot = 48
)

// sameSpot reports whether two boxes describe the same piece of scenery.
func sameSpot(a, b ai.Box) bool {
	if iouBox(a, b) >= staticIoU {
		return true
	}
	ax, ay := a.X+a.W/2, a.Y+a.H/2
	bx, by := b.X+b.W/2, b.Y+b.H/2
	dx, dy := ax-bx, ay-by
	if math.Hypot(dx, dy) > staticCenter {
		return false
	}
	wr := a.W / b.W
	hr := a.H / b.H
	if wr < staticSizeLo || wr > staticSizeHi || hr < staticSizeLo || hr > staticSizeHi {
		return false
	}
	return true
}

type staticSpot struct {
	kind  string
	box   ai.Box
	hits  int
	first int64
	last  int64
}

// staticFilter remembers repeated detections per lens and drops them once they
// have proven to be scenery.
type staticFilter struct {
	mu    sync.Mutex
	spots []staticSpot
}

func iouBox(a, b ai.Box) float64 {
	ax1, ay1, ax2, ay2 := a.X, a.Y, a.X+a.W, a.Y+a.H
	bx1, by1, bx2, by2 := b.X, b.Y, b.X+b.W, b.Y+b.H
	ix := minf(ax2, bx2) - maxf(ax1, bx1)
	iy := minf(ay2, by2) - maxf(ay1, by1)
	if ix <= 0 || iy <= 0 {
		return 0
	}
	inter := ix * iy
	union := a.W*a.H + b.W*b.H - inter
	if union <= 0 {
		return 0
	}
	return inter / union
}

func minf(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

func maxf(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

// observe records one frame's detections and returns the ones that still look
// like live objects. A detection is dropped once its spot has been seen
// staticMinHits times spread over at least staticMinSpan.
func (s *staticFilter) observe(dets []ai.Detection, now int64) []ai.Detection {
	if len(dets) == 0 {
		return dets
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	s.forgetLocked(now)
	kept := dets[:0:0]
	for _, d := range dets {
		kind := ai.Kind(d.Class)
		idx := -1
		for i := range s.spots {
			if s.spots[i].kind == kind && sameSpot(s.spots[i].box, d.Box) {
				idx = i
				break
			}
		}
		if idx < 0 {
			if len(s.spots) >= staticMaxSpot {
				// Drop whatever has not been seen for longest: a moved-away plant
				// should not keep a live spot from being learned.
				worst := 0
				for i := 1; i < len(s.spots); i++ {
					if s.spots[i].last < s.spots[worst].last {
						worst = i
					}
				}
				s.spots = append(s.spots[:worst], s.spots[worst+1:]...)
			}
			s.spots = append(s.spots, staticSpot{kind: kind, box: d.Box, hits: 1, first: now, last: now})
			kept = append(kept, d)
			continue
		}
		sp := &s.spots[idx]
		sp.hits++
		sp.last = now
		// Average the boxes so a slowly drifting reflection still matches.
		sp.box = ai.Box{
			X: (sp.box.X*0.7 + d.Box.X*0.3),
			Y: (sp.box.Y*0.7 + d.Box.Y*0.3),
			W: (sp.box.W*0.7 + d.Box.W*0.3),
			H: (sp.box.H*0.7 + d.Box.H*0.3),
		}
		if sp.hits >= staticMinHits && sp.last-sp.first >= staticMinSpan.Milliseconds() {
			continue // scenery: swallow it
		}
		kept = append(kept, d)
	}
	return kept
}

// forgetLocked drops spots that have not been reinforced in a day, so furniture
// that was moved away does not stay blacklisted for ever.
func (s *staticFilter) forgetLocked(now int64) {
	if len(s.spots) == 0 {
		return
	}
	out := s.spots[:0]
	for _, sp := range s.spots {
		if now-sp.last <= staticForget.Milliseconds() {
			out = append(out, sp)
		}
	}
	s.spots = out
}

// seedStatic rebuilds the filter from what the camera already recorded, so the
// lantern that has been producing events since this morning is suppressed from
// the first frame after a restart instead of after four more hours.
func (r *Runtime) seedStatic(lens string, f *staticFilter) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	now := time.Now().UnixMilli()
	evs, err := r.st.ListEvents(ctx, store.EventFilter{
		LensID: lens,
		Types:  []string{"person", "vehicle", "pet"},
		FromMS: now - staticForget.Milliseconds(),
		Limit:  600,
	})
	if err != nil {
		r.log.Warn("static: seed failed", "lens", lens, "err", err)
		return
	}
	seeded := 0
	// ListEvents is newest first; replay oldest first so first/last spans stay
	// ordered.
	for i := len(evs) - 1; i >= 0; i-- {
		ev := evs[i]
		if ev.Detections == "" {
			continue
		}
		var dets []ai.Detection
		if err := json.Unmarshal([]byte(ev.Detections), &dets); err != nil {
			continue
		}
		before := f.size()
		f.observe(dets, ev.StartMS)
		if f.size() > before {
			seeded++
		}
	}
	if seeded > 0 {
		r.log.Info("static: seeded spots", "lens", lens, "events", len(evs), "spots", f.size())
	}
}

func (s *staticFilter) size() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.spots)
}
