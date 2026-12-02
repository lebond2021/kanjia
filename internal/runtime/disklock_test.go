package runtime

import (
	"errors"
	"testing"
)

func TestLockDiskExcludesSecondCaller(t *testing.T) {
	rt := &Runtime{}
	unlock, err := rt.lockDisk()
	if err != nil {
		t.Fatalf("first lock: %v", err)
	}
	if _, err := rt.lockDisk(); !errors.Is(err, ErrStorageBusy) {
		t.Fatalf("second lock = %v, want ErrStorageBusy", err)
	}
	unlock()
	if unlock2, err := rt.lockDisk(); err != nil {
		t.Fatalf("after release: %v", err)
	} else {
		unlock2()
	}
}
