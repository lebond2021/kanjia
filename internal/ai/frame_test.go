package ai

import (
	"strings"
	"testing"
)

// TestDetectRejectsWrongFrameSize locks in the guard that replaced a silent
// crop: the model reads exactly Size×Size×3 bytes, so a bigger buffer used to be
// read from its top-left corner and detections quietly dropped to zero.
func TestDetectRejectsWrongFrameSize(t *testing.T) {
	d := &Detector{opt: Options{Size: 640}}
	if _, err := d.Detect(make([]byte, 960*960*3)); err == nil {
		t.Fatal("960×960 frame accepted by a 640 model")
	} else if !strings.Contains(err.Error(), "want") {
		t.Fatalf("error = %v, want a size mismatch", err)
	}
}
