package miotsource

import (
	"context"
	"errors"
	"testing"

	"kanjia/internal/media"
)

// A camera on another network has no LAN address in the cloud record. Starting
// a session with an empty address used to burn ten seconds in the stall
// watchdog before failing; it must fail immediately with a nameable error.
func TestRunRefusesAnEmptyAddress(t *testing.T) {
	s := New(Config{DID: "123", Model: "chuangmi.camera.069a01"})
	err := s.Run(context.Background(), func(media.Frame) {})
	if !errors.Is(err, ErrNoLocalIP) {
		t.Fatalf("err = %v, want ErrNoLocalIP", err)
	}
}
