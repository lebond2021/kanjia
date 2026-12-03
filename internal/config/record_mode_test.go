package config

import "testing"

// record_mode defaults to continuous and only accepts the two known values.
func TestRecordMode(t *testing.T) {
	c := Default()
	if c.Storage.RecordMode != "continuous" {
		t.Fatalf("default record_mode = %q", c.Storage.RecordMode)
	}
	c.DataDir = t.TempDir()
	if err := c.Validate(); err != nil {
		t.Fatalf("default config should validate: %v", err)
	}

	c.Storage.RecordMode = "motion"
	if err := c.Validate(); err != nil {
		t.Fatalf("motion should validate: %v", err)
	}

	c.Storage.RecordMode = "always"
	if err := c.Validate(); err == nil {
		t.Fatal("an unknown record_mode must not validate")
	}
}
