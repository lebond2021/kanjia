//go:build linux

package runtime

import (
	"fmt"
	"os"
	"path/filepath"
)

// statStorage resolves the mount that contains path through
// /proc/self/mountinfo, which is the same table the kernel uses to answer "what
// filesystem is this".
func statStorage(path string) (storageID, error) {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return storageID{}, fmt.Errorf("resolve %s: %w", path, err)
	}
	if abs, aerr := filepath.Abs(real); aerr == nil {
		real = abs
	}
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return storageID{}, fmt.Errorf("read mountinfo: %w", err)
	}
	id, ok := parseMountInfo(string(data), real)
	if !ok {
		return storageID{}, fmt.Errorf("no mount covers %s", real)
	}
	return id, nil
}
