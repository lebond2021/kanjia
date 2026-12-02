package runtime

import "testing"

func boolPtr(v bool) *bool { return &v }

func TestResolveDetectionChain(t *testing.T) {
	camOn := CameraDetection{Detect: DetectionSwitch{Motion: boolPtr(false), AI: boolPtr(true)}}
	lensOn := ParseLensOverrides(`{"motion":{"enabled":true},"ai":{"enabled":false}}`)
	lensInherit := ParseLensOverrides(`{"motion":{"threshold":0.2}}`)
	lensEmpty := ParseLensOverrides("")

	cases := []struct {
		name                     string
		globalM, globalA         bool
		cam                      CameraDetection
		lens                     LensOverrides
		wantM, wantA             bool
		wantMSrc, wantASrc       string
	}{
		{"global only", true, true, CameraDetection{}, lensEmpty, true, true, "global", "global"},
		{"global off", false, false, CameraDetection{}, lensEmpty, false, false, "global", "global"},
		{"camera wins", true, true, camOn, lensEmpty, false, true, "camera", "camera"},
		{"lens wins over camera", true, true, camOn, lensOn, true, false, "lens", "lens"},
		{"partial lens inherits camera", false, false, camOn, lensInherit, false, true, "camera", "camera"},
		{"lens only motion, global ai", true, true, CameraDetection{}, lensOn, true, false, "lens", "lens"},
		{"camera motion only", true, false, CameraDetection{Detect: DetectionSwitch{Motion: boolPtr(false)}}, lensEmpty, false, false, "camera", "global"},
		{"lens re-enables after camera off", false, true, camOn, lensOn, true, false, "lens", "lens"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := ResolveDetection(tc.globalM, tc.globalA, tc.cam, tc.lens)
			if st.Motion != tc.wantM || st.AI != tc.wantA {
				t.Fatalf("resolved motion/ai = %v/%v, want %v/%v", st.Motion, st.AI, tc.wantM, tc.wantA)
			}
			if st.MotionSource != tc.wantMSrc || st.AISource != tc.wantASrc {
				t.Fatalf("sources = %s/%s, want %s/%s", st.MotionSource, st.AISource, tc.wantMSrc, tc.wantASrc)
			}
		})
	}
}

func TestParseCameraDetectionToleratesGarbage(t *testing.T) {
	if got := ParseCameraDetection(""); got.Detect.Motion != nil || got.Detect.AI != nil {
		t.Fatalf("empty settings should leave both switches nil: %+v", got)
	}
	if got := ParseCameraDetection("{not json"); got.Detect.Motion != nil {
		t.Fatalf("garbage should not set switches: %+v", got)
	}
	got := ParseCameraDetection(`{"detect":{"motion":false},"other":{"keep":1}}`)
	if got.Detect.Motion == nil || *got.Detect.Motion {
		t.Fatalf("motion=false not parsed: %+v", got)
	}
	if got.Detect.AI != nil {
		t.Fatalf("absent ai should stay nil: %+v", got)
	}
}

func TestLensOverridesInheritWhenUnset(t *testing.T) {
	ov := ParseLensOverrides(`{"exclude":[]}`)
	if !ov.MotionEnabled() || !ov.AIEnabled() {
		t.Fatal("absent switches must inherit (true)")
	}
	off := ParseLensOverrides(`{"motion":{"enabled":false},"ai":{"enabled":false}}`)
	if off.MotionEnabled() || off.AIEnabled() {
		t.Fatal("explicit false must not inherit")
	}
}
