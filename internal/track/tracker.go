// Package track turns per-frame detections into short-lived tracks.
//
// The detector sees the world one frame at a time: two consecutive frames are
// two unrelated lists of boxes. Everything useful afterwards -- "one person
// walked through", "this lamp keeps being reported", "someone crossed the
// line" -- needs identity across frames, which is what this package adds.
package track

import (
	"math"
	"time"
)

// Box is a normalized box, 0..1 on both axes, as the detector reports it.
type Box struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// Det is one detection handed to the tracker.
type Det struct {
	Class int
	Score float64
	Box   Box
}

// Track is one object followed across frames.
type Track struct {
	ID    int64
	Class int
	Box   Box
	Score float64

	// Hits counts matched frames, Misses counts consecutive frames without a
	// match. A track survives a few misses so a brief occlusion does not split
	// one person into two identities.
	Hits   int
	Misses int

	First time.Time
	Last  time.Time

	// Travel is the summed centre displacement over the track's life, in
	// normalized units. A lamp accumulates ~0, a walking person does not.
	Travel float64
	// StillSince is when Travel last changed meaningfully, so "this thing has
	// not moved for 20 s" can be answered without storing the whole path.
	stillSince time.Time
	prevCx     float64
	prevCy     float64
	hasPrev    bool
}

// Confirmed reports whether the track has been seen often enough to be treated
// as a real object rather than a single-frame false positive.
func (t *Track) Confirmed(minHits int) bool {
	return t.Hits >= minHits
}

// Still reports whether the track has barely moved for at least span.
func (t *Track) Still(span time.Duration, now time.Time) bool {
	return t.Hits >= 3 && !t.stillSince.IsZero() && now.Sub(t.stillSince) >= span
}

// Tracker keeps the tracks of one lens. It is not safe for concurrent use; the
// AI loop is the only caller.
type Tracker struct {
	iouMin    float64
	maxMisses int
	nextID    int64
	tracks    []*Track
}

// New returns a tracker tuned for 2 fps inference: a few missed frames are
// tolerated, but an object that disappears for more than ~2.5 s is gone.
func New() *Tracker {
	return &Tracker{iouMin: 0.15, maxMisses: 5}
}

// Update matches dets against the live tracks, creates tracks for unmatched
// detections and returns the tracks in the same order as dets.
//
// Matching is greedy over (track, detection) pairs sorted by IoU. A pair may
// also match without overlap when the centres are close and the sizes are
// comparable: at 2 fps a walking person can move far enough between frames
// that the boxes do not touch at all.
func (tr *Tracker) Update(dets []Det, now time.Time) []*Track {
	type pair struct {
		ti, di int
		cost   float64
	}
	pairs := make([]pair, 0, len(tr.tracks)*len(dets))
	for ti, t := range tr.tracks {
		for di, d := range dets {
			if d.Class != t.Class {
				continue
			}
			if c, ok := matchCost(t.Box, d.Box, tr.iouMin); ok {
				pairs = append(pairs, pair{ti, di, c})
			}
		}
	}
	// Insertion sort: at most a handful of objects per frame.
	for i := 1; i < len(pairs); i++ {
		for j := i; j > 0 && pairs[j].cost > pairs[j-1].cost; j-- {
			pairs[j], pairs[j-1] = pairs[j-1], pairs[j]
		}
	}
	usedTrack := make([]bool, len(tr.tracks))
	usedDet := make([]bool, len(dets))
	out := make([]*Track, len(dets))
	for _, p := range pairs {
		if usedTrack[p.ti] || usedDet[p.di] {
			continue
		}
		usedTrack[p.ti] = true
		usedDet[p.di] = true
		t := tr.tracks[p.ti]
		d := dets[p.di]
		t.update(d, now)
		out[p.di] = t
	}
	for i, d := range dets {
		if usedDet[i] {
			continue
		}
		t := &Track{ID: tr.newID(), Class: d.Class, First: now, stillSince: now}
		t.update(d, now)
		tr.tracks = append(tr.tracks, t)
		out[i] = t
	}
	// Only tracks that existed before this frame can be unmatched; usedTrack has
	// exactly that length and the indices still line up, because new tracks are
	// appended at the end.
	for ti := range usedTrack {
		if !usedTrack[ti] {
			tr.tracks[ti].Misses++
		}
	}
	// Drop tracks that have been gone long enough to be a different object.
	live := tr.tracks[:0]
	for _, t := range tr.tracks {
		if t.Misses <= tr.maxMisses {
			live = append(live, t)
		}
	}
	tr.tracks = live
	return out
}

func (tr *Tracker) newID() int64 {
	tr.nextID++
	return tr.nextID
}

func (t *Track) update(d Det, now time.Time) {
	t.Box = d.Box
	t.Score = d.Score
	t.Hits++
	t.Misses = 0
	t.Last = now
	cx, cy := center(d.Box)
	if t.hasPrev {
		step := math.Hypot(cx-t.prevCx, cy-t.prevCy)
		// Jitter of a stationary object is a fraction of a percent; a walking
		// person moves several percent per frame. Only count the larger moves.
		if step >= stillStep {
			t.Travel += step
			t.stillSince = now
		}
	}
	t.prevCx, t.prevCy, t.hasPrev = cx, cy, true
}

// stillStep is the per-frame centre displacement below which a box counts as
// "did not move". At 2 fps with a 0.5% box jitter this ignores noise while
// keeping a slow walk visible.
const stillStep = 0.004

// matchCost returns a ranking score when the boxes plausibly belong to the
// same object, and false otherwise. Higher is better.
func matchCost(prev, next Box, iouMin float64) (float64, bool) {
	if iou := IoU(prev, next); iou >= iouMin {
		return iou, true
	}
	// No overlap: allow a jump when the centres are close relative to the box
	// size and the box did not change scale drastically.
	pcx, pcy := center(prev)
	ncx, ncy := center(next)
	d := math.Hypot(ncx-pcx, ncy-pcy)
	size := math.Max(math.Max(prev.W, prev.H), math.Max(next.W, next.H))
	if size <= 0 {
		return 0, false
	}
	if d > size*1.5 {
		return 0, false
	}
	ratio := (next.W * next.H) / (prev.W * prev.H)
	if prev.W*prev.H <= 0 || ratio < 0.4 || ratio > 2.5 {
		return 0, false
	}
	return 0.1 * (1 - d/(size*1.5)), true
}

func center(b Box) (float64, float64) {
	return b.X + b.W/2, b.Y + b.H/2
}

// IoU is the intersection-over-union of two normalized boxes.
func IoU(a, b Box) float64 {
	x1 := math.Max(a.X, b.X)
	y1 := math.Max(a.Y, b.Y)
	x2 := math.Min(a.X+a.W, b.X+b.W)
	y2 := math.Min(a.Y+a.H, b.Y+b.H)
	if x2 <= x1 || y2 <= y1 {
		return 0
	}
	inter := (x2 - x1) * (y2 - y1)
	union := a.W*a.H + b.W*b.H - inter
	if union <= 0 {
		return 0
	}
	return inter / union
}
