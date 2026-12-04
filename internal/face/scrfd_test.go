package face

import "testing"

func TestSCRFDClassifyAssignsNineOutputs(t *testing.T) {
	d := &SCRFD{size: 640}
	for i := range d.slots {
		// NewSCRFD pre-fills stride and cols; classify only fills the indices.
		d.slots[i] = scrfdSlot{score: -1, bbox: -1, kps: -1, stride: scrfdStrides[i], cols: 640 / scrfdStrides[i]}
	}
	// SCRFD-10GF emits score/bbox/kps for strides 8, 16 and 32. With a 640
	// input and two anchors per location that is 12800, 3200 and 800 rows.
	order := []struct {
		shape []int64
		slot  int
		field string
	}{
		{[]int64{1, 12800, 1}, 0, "score"},
		{[]int64{1, 12800, 4}, 0, "bbox"},
		{[]int64{1, 12800, 10}, 0, "kps"},
		{[]int64{1, 3200, 1}, 1, "score"},
		{[]int64{1, 3200, 4}, 1, "bbox"},
		{[]int64{1, 3200, 10}, 1, "kps"},
		{[]int64{1, 800, 1}, 2, "score"},
		{[]int64{1, 800, 4}, 2, "bbox"},
		{[]int64{1, 800, 10}, 2, "kps"},
	}
	for i, tc := range order {
		if err := d.classify(i, tc.shape); err != nil {
			t.Fatalf("output %d %v: %v", i, tc.shape, err)
		}
		if got := d.slots[tc.slot]; got.stride != scrfdStrides[tc.slot] {
			t.Fatalf("slot %d stride = %d, want %d", tc.slot, got.stride, scrfdStrides[tc.slot])
		}
		switch tc.field {
		case "score":
			if got := d.slots[tc.slot].score; got != i {
				t.Fatalf("slot %d score index = %d, want %d", tc.slot, got, i)
			}
		case "bbox":
			if got := d.slots[tc.slot].bbox; got != i {
				t.Fatalf("slot %d bbox index = %d, want %d", tc.slot, got, i)
			}
		case "kps":
			if got := d.slots[tc.slot].kps; got != i {
				t.Fatalf("slot %d kps index = %d, want %d", tc.slot, got, i)
			}
		}
		if got := d.slots[tc.slot].anchors; got != 2 {
			t.Fatalf("slot %d anchors = %d, want 2", tc.slot, got)
		}
	}
	for i, want := range []int{80, 40, 20} {
		if got := d.slots[i].cols; got != want {
			t.Fatalf("slot %d cols = %d, want %d", i, got, want)
		}
	}
}

func TestSCRFDClassifyRejectsUnknownShape(t *testing.T) {
	d := &SCRFD{size: 640}
	for i := range d.slots {
		// NewSCRFD pre-fills stride and cols; classify only fills the indices.
		d.slots[i] = scrfdSlot{score: -1, bbox: -1, kps: -1, stride: scrfdStrides[i], cols: 640 / scrfdStrides[i]}
	}
	if err := d.classify(0, []int64{1, 7, 7}); err == nil {
		t.Fatal("expected an unrecognised shape to be reported")
	}
}
