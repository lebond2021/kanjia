package config

import "testing"

// A config file written before max_segment_mb existed must still get a ceiling:
// without one, a camera that never sends an IDR writes a single file until the
// disk is full, and the time-based rotation only runs at a keyframe.
func TestMaxSegmentDefaultsWhenMissing(t *testing.T) {
	c := Default()
	if c.Storage.MaxSegmentMB != defaultMaxSegmentMB {
		t.Fatalf("default max_segment_mb = %d, want %d", c.Storage.MaxSegmentMB, defaultMaxSegmentMB)
	}

	zero := Default()
	zero.Storage.MaxSegmentMB = 0
	if err := zero.finalize(); err != nil {
		t.Fatalf("finalize: %v", err)
	}
	if zero.Storage.MaxSegmentMB != defaultMaxSegmentMB {
		t.Fatalf("max_segment_mb after finalize = %d, want the default %d", zero.Storage.MaxSegmentMB, defaultMaxSegmentMB)
	}
}

func TestMaxSegmentIsClamped(t *testing.T) {
	cases := []struct {
		in, want int
	}{
		{1, 64},
		{64, 64},
		{2048, 2048},
		{999999, 16384},
	}
	for _, tc := range cases {
		c := Default()
		c.Storage.MaxSegmentMB = tc.in
		if err := c.finalize(); err != nil {
			t.Fatalf("finalize(%d): %v", tc.in, err)
		}
		if c.Storage.MaxSegmentMB != tc.want {
			t.Fatalf("max_segment_mb %d -> %d, want %d", tc.in, c.Storage.MaxSegmentMB, tc.want)
		}
	}
}

// A hand-built Config (tests, embedded defaults) may leave the field zero.
// Validate must accept that and reject only a value that is actually wrong.
func TestMaxSegmentValidation(t *testing.T) {
	c := Default()
	c.Storage.MaxSegmentMB = 0
	if err := c.Validate(); err != nil {
		t.Fatalf("zero should mean 'use the default': %v", err)
	}
	c.Storage.MaxSegmentMB = 32
	if err := c.Validate(); err == nil {
		t.Fatal("32 MB is below the floor of 64 and must be rejected")
	}
	c.Storage.MaxSegmentMB = 20000
	if err := c.Validate(); err == nil {
		t.Fatal("20000 MB is above the ceiling of 16384 and must be rejected")
	}
}
