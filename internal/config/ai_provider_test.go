package config

import "testing"

func TestAIProviderAndThreads(t *testing.T) {
	c := Default()
	c.AI.Provider = "openvino"
	c.AI.OpenVINODevice = "GPU"
	c.AI.Threads = 4
	if err := c.Validate(); err != nil {
		t.Fatalf("openvino should be accepted: %v", err)
	}

	c = Default()
	c.AI.Provider = "tensorrt"
	if err := c.Validate(); err == nil {
		t.Fatal("unknown provider must be rejected")
	}

	c = Default()
	c.AI.OpenVINODevice = "TPU"
	if err := c.Validate(); err == nil {
		t.Fatal("unknown device must be rejected")
	}

	// Threads are clamped rather than rejected: a stale config must not stop
	// the daemon from starting.
	c = Default()
	c.AI.Threads = 99
	c.finalize()
	if c.AI.Threads != 16 {
		t.Fatalf("threads = %d, want 16", c.AI.Threads)
	}
}
