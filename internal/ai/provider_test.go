package ai

import "testing"

func TestNormalizeProvider(t *testing.T) {
	cases := map[string]string{
		"":            ProviderCPU,
		"cpu":         ProviderCPU,
		" OpenVINO ":  ProviderOpenVINO,
		"OpenVino":    ProviderOpenVINO,
		"openvino":    ProviderOpenVINO,
		"tensorrt":    ProviderCPU, // unknown names must not disable detection
		"directml":    ProviderCPU,
	}
	for in, want := range cases {
		if got := NormalizeProvider(in); got != want {
			t.Fatalf("NormalizeProvider(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFillClampsThreadsAndDevice(t *testing.T) {
	o := Options{Threads: 99}
	o.fill()
	if o.Threads != 16 {
		t.Fatalf("threads = %d, want 16", o.Threads)
	}
	if o.OpenVINODevice != "CPU" {
		t.Fatalf("device = %q, want CPU", o.OpenVINODevice)
	}
	if o.Provider != ProviderCPU {
		t.Fatalf("provider = %q, want cpu", o.Provider)
	}
}
