package decode

import "testing"

func TestGray(t *testing.T) {
	// 2x2 RGB image: black, white, red-ish, green-ish.
	rgb := []byte{
		0, 0, 0, 255, 255, 255,
		255, 0, 0, 0, 255, 0,
	}
	got := Gray(rgb, 2, 2, 1, 1)
	if len(got) != 1 {
		t.Fatalf("len = %d", len(got))
	}
	// Average of (0+255+77+150)/4 ≈ 120.5 → 120.
	if got[0] < 115 || got[0] > 125 {
		t.Fatalf("gray = %d, want ≈120", got[0])
	}
}

func TestGrayDownscale(t *testing.T) {
	rgb := make([]byte, 4*4*3)
	for i := range rgb {
		rgb[i] = 200
	}
	got := Gray(rgb, 4, 4, 2, 2)
	if len(got) != 4 {
		t.Fatalf("len = %d", len(got))
	}
	for i, v := range got {
		if v < 195 || v > 205 {
			t.Fatalf("pixel %d = %d, want ≈200", i, v)
		}
	}
}

func TestGrayRejectsShortInput(t *testing.T) {
	if Gray([]byte{1, 2, 3}, 4, 4, 2, 2) != nil {
		t.Fatal("expected nil for short input")
	}
	if Gray(nil, 0, 0, 2, 2) != nil {
		t.Fatal("expected nil for zero size")
	}
}
