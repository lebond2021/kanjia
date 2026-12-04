package face

import "testing"

func TestTileBoxesCoversTheWholeFrame(t *testing.T) {
	boxes := tileBoxes(2560, 1440, 960)
	if len(boxes) != 6 {
		t.Fatalf("want 6 tiles, got %d: %v", len(boxes), boxes)
	}
	for _, b := range boxes {
		if b.X < 0 || b.Y < 0 || b.X+b.W > 2560 || b.Y+b.H > 1440 {
			t.Fatalf("tile out of frame: %v", b)
		}
	}
	// Every corner and the centre must land inside some tile; that is enough to
	// catch a gap between columns or rows.
	points := [][2]float64{{0, 0}, {2559, 0}, {0, 1439}, {2559, 1439}, {1280, 720}, {959, 719}}
	for _, p := range points {
		hit := false
		for _, b := range boxes {
			if p[0] >= b.X && p[0] < b.X+b.W && p[1] >= b.Y && p[1] < b.Y+b.H {
				hit = true
				break
			}
		}
		if !hit {
			t.Fatalf("point %v not covered", p)
		}
	}
}

func TestTileBoxesSmallFrameIsOneTile(t *testing.T) {
	boxes := tileBoxes(640, 360, 960)
	if len(boxes) != 1 || boxes[0].W != 640 || boxes[0].H != 360 {
		t.Fatalf("small frame should be a single tile, got %v", boxes)
	}
	if got := tileBoxes(640, 360, 0); got != nil {
		t.Fatalf("tile=0 disables tiling, got %v", got)
	}
}

func TestClippedByTileOnlyWhenAnotherTileHasMore(t *testing.T) {
	// A face cut by the right edge of an inner tile must be skipped: the
	// overlapping tile to the right sees all of it.
	if !clippedByTile(Box{X: 930, Y: 100, W: 50, H: 60}, 0, 0, 960, 960, 2560, 1440) {
		t.Fatal("face cut by the inner right edge should be marked clipped")
	}
	// A face that ends just inside the tile is complete and kept.
	if clippedByTile(Box{X: 900, Y: 100, W: 50, H: 60}, 0, 0, 960, 960, 2560, 1440) {
		t.Fatal("face inside the tile should not be marked clipped")
	}
	// ...but the same face at the frame's own right edge is complete.
	if clippedByTile(Box{X: 2500, Y: 100, W: 50, H: 60}, 1600, 0, 960, 960, 2560, 1440) {
		t.Fatal("face at the frame edge is not clipped")
	}
	// A face in the middle of a tile is untouched.
	if clippedByTile(Box{X: 400, Y: 400, W: 50, H: 60}, 0, 0, 960, 960, 2560, 1440) {
		t.Fatal("interior face should not be marked clipped")
	}
}
