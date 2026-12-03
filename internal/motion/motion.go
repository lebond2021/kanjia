package motion

import (
	"image"
	"image/color"
	"math"
	"math/bits"
	"sync/atomic"
	"time"
)

// Config tunes the detector. The defaults mirror what both reference
// implementations settled on after tuning against real footage.
type Config struct {
	Threshold     float64 // fraction of cells that must change before it counts
	ConfirmFrames int     // consecutive changed frames before an event fires
	Cooldown      time.Duration
	MinLuma       float64 // frames darker than this are treated as no-signal
	MinDelta      int     // per-cell luma change that counts as movement (0-255)
}

// Default returns a usable configuration.
func Default() Config {
	return Config{Threshold: 0.03, ConfirmFrames: 2, Cooldown: 30 * time.Second, MinLuma: 18, MinDelta: 10}
}

// Grid is the 8x8 cell means of one frame, row-major from the top-left.
type Grid [64]uint8

// Detector keeps per-lens state. It is not safe for concurrent use.
type Detector struct {
	cfg  Config
	mask uint64 // excluded 8x8 blocks, skipped in the diff
	// maskv mirrors mask for readers on other goroutines (the AI gate). Update
	// runs on the lens loop; the AI loop must not read mask unsynchronised.
	maskv atomic.Uint64

	prev    Grid
	hasPrev bool
	streak  int
	last    time.Time
	// changed is the set of unmasked cells that moved on the last Update. The
	// AI path reads it right after Update (same goroutine) so a detection can be
	// required to sit on something that actually moved.
	changed uint64
}

// Changed returns the cells that moved by at least MinDelta during the last
// Update, with the exclusion mask already removed.
func (d *Detector) Changed() uint64 { return d.changed }

// SetMask installs the exclusion mask (see ZoneMask). Excluded cells are left
// out of both the change count and the denominator, so blanking half the frame
// does not make the detector half as sensitive.
func (d *Detector) SetMask(mask uint64) {
	d.mask = mask
	d.maskv.Store(mask)
	d.hasPrev = false
}

// SetThreshold changes the sensitivity without rebuilding the detector. The
// per-lens settings use it so a slider takes effect immediately.
func (d *Detector) SetThreshold(v float64) {
	if v < 0.02 {
		v = 0.02
	}
	if v > 0.5 {
		v = 0.5
	}
	d.cfg.Threshold = v
}

// SetCooldown changes how long one trigger suppresses the next.
func (d *Detector) SetCooldown(v time.Duration) {
	if v < 0 {
		v = 0
	}
	d.cfg.Cooldown = v
}

// New builds a detector.
func New(cfg Config) *Detector {
	if cfg.Threshold <= 0 {
		cfg.Threshold = 0.03
	}
	if cfg.ConfirmFrames <= 0 {
		cfg.ConfirmFrames = 1
	}
	if cfg.Cooldown <= 0 {
		cfg.Cooldown = 30 * time.Second
	}
	if cfg.MinDelta <= 0 {
		cfg.MinDelta = 10
	}
	if cfg.MinDelta > 64 {
		cfg.MinDelta = 64
	}
	return &Detector{cfg: cfg}
}

// Hash computes a 8x8 average hash of a grayscale frame. Any size works: the
// frame is split into 64 blocks and each block is averaged.
func Hash(gray []byte, w, h int) uint64 {
	if w <= 0 || h <= 0 || len(gray) < w*h {
		return 0
	}
	var sums [64]int64
	var counts [64]int64
	for y := 0; y < h; y++ {
		by := y * 8 / h
		row := gray[y*w : (y+1)*w]
		for x := 0; x < w; x++ {
			bx := x * 8 / w
			idx := by*8 + bx
			sums[idx] += int64(row[x])
			counts[idx]++
		}
	}
	var means [64]int64
	var total int64
	for i := 0; i < 64; i++ {
		if counts[i] > 0 {
			means[i] = sums[i] / counts[i]
		}
		total += means[i]
	}
	avg := total / 64
	var hash uint64
	for i := 0; i < 64; i++ {
		if means[i] >= avg {
			hash |= 1 << uint(i)
		}
	}
	return hash
}

// Luma returns the mean brightness of a grayscale frame.
func Luma(gray []byte) float64 {
	if len(gray) == 0 {
		return 0
	}
	var sum int64
	for _, v := range gray {
		sum += int64(v)
	}
	return float64(sum) / float64(len(gray))
}

// Cells averages a grayscale frame into the 8x8 grid the detector diffs. The
// previous implementation hashed each cell against the frame average and then
// counted flipped bits: a person walking through only flips the cells that
// cross the average, so the "score" sat near 0.02 and no threshold in the UI
// range ever fired. Comparing cell means directly makes the number mean what
// the settings page says it means — the share of the frame that moved.
func Cells(gray []byte, w, h int) Grid {
	var g Grid
	if w <= 0 || h <= 0 || len(gray) < w*h {
		return g
	}
	var sums, counts [64]int64
	for y := 0; y < h; y++ {
		by := y * 8 / h
		row := gray[y*w : (y+1)*w]
		for x := 0; x < w; x++ {
			idx := by*8 + x*8/w
			sums[idx] += int64(row[x])
			counts[idx]++
		}
	}
	for i := 0; i < 64; i++ {
		if counts[i] > 0 {
			g[i] = uint8(sums[i] / counts[i])
		}
	}
	return g
}

// Update feeds one grid and reports whether motion should be reported now.
// score is the fraction of unmasked cells whose brightness moved by at least
// Config.MinDelta since the previous frame.
func (d *Detector) Update(cells Grid, luma float64, now time.Time) (fired bool, score float64) {
	total := 64 - bits.OnesCount64(d.mask)
	if total <= 0 {
		total = 1
	}
	if !d.hasPrev {
		d.prev, d.hasPrev = cells, true
		d.changed = 0
		return false, 0
	}
	var changedBits uint64
	changed := 0
	for i := 0; i < 64; i++ {
		if d.mask&(1<<uint(i)) != 0 {
			continue
		}
		delta := int(cells[i]) - int(d.prev[i])
		if delta < 0 {
			delta = -delta
		}
		if delta >= d.cfg.MinDelta {
			changed++
			changedBits |= 1 << uint(i)
		}
	}
	d.changed = changedBits
	d.prev = cells
	score = float64(changed) / float64(total)

	if luma < d.cfg.MinLuma {
		d.streak = 0
		return false, score
	}
	// A fraction alone is too blunt on an 8x8 grid: one cell is 1/64, so a
	// threshold of 0.01 would round down to "nothing moved". Require at least
	// one cell, and let the threshold decide the rest.
	need := int(math.Ceil(d.cfg.Threshold * float64(total)))
	if need < 1 {
		need = 1
	}
	if changed < need {
		d.streak = 0
		return false, score
	}
	d.streak++
	if d.streak < d.cfg.ConfirmFrames {
		return false, score
	}
	if !d.last.IsZero() && now.Sub(d.last) < d.cfg.Cooldown {
		return false, score
	}
	d.last = now
	d.streak = 0
	return true, score
}

// GrayImage wraps a raw grayscale buffer as an image.Image so it can be encoded
// as a JPEG thumbnail.
func GrayImage(gray []byte, w, h int) *image.Gray {
	img := image.NewGray(image.Rect(0, 0, w, h))
	copy(img.Pix, gray)
	return img
}

// ZoneMask builds a 64-bit mask from exclusion rectangles expressed in
// fractions of the frame (0..1). Bits inside an excluded rectangle are set.
func ZoneMask(rects [][4]float64) uint64 {
	var mask uint64
	for _, r := range rects {
		x0, y0, x1, y1 := r[0], r[1], r[2], r[3]
		for by := 0; by < 8; by++ {
			for bx := 0; bx < 8; bx++ {
				cx := (float64(bx) + 0.5) / 8
				cy := (float64(by) + 0.5) / 8
				if cx >= x0 && cx <= x1 && cy >= y0 && cy <= y1 {
					mask |= 1 << uint(by*8+bx)
				}
			}
		}
	}
	return mask
}

// Mask returns the current exclusion bits. The AI gate needs them to tell "the
// object sits inside an excluded zone" from "the object is somewhere else".
func (d *Detector) Mask() uint64 { return d.maskv.Load() }

// MaskedHash clears excluded blocks so they never contribute to the diff.
func MaskedHash(hash, mask uint64) uint64 { return hash &^ mask }

var _ = color.Gray{}
