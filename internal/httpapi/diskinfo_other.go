//go:build !linux

package httpapi

// dirUsage is a no-op on non-Linux hosts (development builds only).
func dirUsage(path string) (total, free uint64, err error) { return 0, 0, nil }
