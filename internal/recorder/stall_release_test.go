//go:build !teststall

package recorder

import "testing"

// The release build must have no way to stop recording on command. This test is
// the cheap proof: with the teststall tag the hook is set by init(), without it
// nothing assigns it.
func TestTheReleaseBuildHasNoStallHook(t *testing.T) {
	if stallHook != nil {
		t.Fatal("stallHook is set in a build without the teststall tag")
	}
}
