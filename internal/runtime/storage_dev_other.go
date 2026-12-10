//go:build !linux

package runtime

import "os"

// fileDev has no portable equivalent off Linux; callers fall back to
// os.SameFile, which compares the volume serial and file index instead.
func fileDev(os.FileInfo) (uint64, bool) { return 0, false }
