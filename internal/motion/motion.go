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
	return Config{Threshold: 0.008, ConfirmFrames: 2, Cooldown: 30 * time.Second, MinLuma: 18, MinDelta: 6}
}

// GridN is the detector's cell grid. 16x16 gives each cell 1/256 of the frame:
// with the old 8x8 a person standing 15 m away covered a fraction of one cell,
// so the cell mean barely moved and the event never fired. Exclusion zones are
// still drawn on an 8x8 grid; each zone cell covers 2x2 detector cells.
const GridN = 16

// gridCells is the number of cells in a Grid.
const gridCells = GridN * GridN

// Grid is the 16x16 cell means of one frame, row-major from the top-left.
type Grid [gridCells]uint8

// Bits is a 256-bit set, one bit per grid cell. Four words because Go has no
// 256-bit integer and a map would allocate on every frame.
type Bits [4]uint64

// Test reports whether cell i is in the set.
func (b Bits) Test(i int) bool {
	if i < 0 || i >= gridCells {
		return false
	}
	return b[i/64]&(1<<uint(i%64)) != 0
}

// Set adds cell i to the set.
func (b *Bits) Set(i int) {
	if i < 0 || i >= gridCells {
		return
	}
	b[i/64] |= 1 << uint(i%64)
}

// Count returns how many cells are in the set.
func (b Bits) Count() int {
	n := 0
	for _, w := range b {
		n += bits.OnesCount64(w)
	}
	return n
}

// Any reports whether the set has at least one cell.
func (b Bits) Any() bool {
	return b[0]|b[1]|b[2]|b[3] != 0
}

// Masked reports whether the detector cell i sits inside an exclusion zone. The
// zone mask is 8x8, so each of its cells covers a 2x2 block of detector cells.
func Masked(mask uint64, i int) bool {
	if i < 0 || i >= gridCells {
		return false
	}
	row, col := i/GridN, i%GridN
	return mask&(1<<uint((row/2)*8+col/2)) != 0
}

// unmasked returns how many detector cells survive the exclusion mask.
func unmasked(mask uint64) int {
	n := 0
	for i := 0; i < gridCells; i++ {
		if !Masked(mask, i) {
			n++
		}
	}
	return n
}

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
	changed Bits
}

// Changed returns the cells that moved by at least MinDelta during the last
// Update, with the exclusion mask already removed.
func (d *Detector) Changed() Bits { return d.changed }

// SetMask installs the exclusion mask (see ZoneMask). Excluded cells are left
// out of both the change count and the denominator, so blanking half the frame
// does not make the detector half as sensitive.
func (d *Detector) SetMask(mask uint64) {
	d.mask = mask
	d.maskv.Store(mask)
	d.hasPrev = false
}

// SetThreshold changes the sensitivity without rebuilding the detector. The
// per-lens settings use it so a slider takes effect immediately. The floor is
// one cell of the 16x16 grid (0.0039), rounded down a little.
func (d *Detector) SetThreshold(v float64) {
	if v < 0.002 {
		v = 0.002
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
		cfg.MinDelta = 6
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
// the settings page says it means 鈥?the share of the frame that moved.
func Cells(gray []byte, w, h int) Grid {
	var g Grid
	if w <= 0 || h <= 0 || len(gray) < w*h {
		return g
	}
	var sums, counts [gridCells]int64
	for y := 0; y < h; y++ {
		by := y * GridN / h
		row := gray[y*w : (y+1)*w]
		for x := 0; x < w; x++ {
			idx := by*GridN + x*GridN/w
			sums[idx] += int64(row[x])
			counts[idx]++
		}
	}
	for i := 0; i < gridCells; i++ {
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
	total := unmasked(d.mask)
	if total <= 0 {
		total = 1
	}
	if !d.hasPrev {
		d.prev, d.hasPrev = cells, true
		d.changed = Bits{}
		return false, 0
	}
	var changedBits Bits
	changed := 0
	for i := 0; i < gridCells; i++ {
		if Masked(d.mask, i) {
			continue
		}
		delta := int(cells[i]) - int(d.prev[i])
		if delta < 0 {
			delta = -delta
		}
		if delta >= d.cfg.MinDelta {
			changed++
			changedBits.Set(i)
		}
	}
	d.changed = changedBits
	d.prev = cells
	score = float64(changed) / float64(total)

	if luma < d.cfg.MinLuma {
		d.streak = 0
		return false, score
	}
	// A fraction alone is too blunt: one cell out of 256 is 0.0039, so a
	// threshold below that would round down to "nothing moved". Require at
	// least one cell, and let the threshold decide the rest.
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
