//go:build !linux

package runtime

// diskFree is a stub for non-Linux builds (development on Windows/macOS).
func diskFree(path string) (free, total uint64) { return 0, 0 }
