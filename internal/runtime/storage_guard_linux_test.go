//go:build linux

package runtime

import (
	"os"
	"syscall"
	"testing"
	"time"
)

// fakeStat is an os.FileInfo whose device we choose.
type fakeStat struct{ dev uint64 }

func (f fakeStat) Name() string       { return "recordings" }
func (f fakeStat) Size() int64        { return 0 }
func (f fakeStat) Mode() os.FileMode  { return os.ModeDir | 0o755 }
func (f fakeStat) ModTime() time.Time { return time.Time{} }
func (f fakeStat) IsDir() bool        { return true }
func (f fakeStat) Sys() any           { return &syscall.Stat_t{Dev: f.dev} }

// fileDev is the fallback identity on platforms without mountinfo, and the
// cross-check on Linux.
func TestFileDevReadsTheDevice(t *testing.T) {
	if dev, ok := fileDev(fakeStat{dev: 1234}); !ok || dev != 1234 {
		t.Fatalf("fileDev = %d,%v, want 1234,true", dev, ok)
	}
	if _, ok := fileDev(fakeStatNoSys{}); ok {
		t.Fatal("a FileInfo without Stat_t must report no device")
	}
}

type fakeStatNoSys struct{}

func (fakeStatNoSys) Name() string       { return "x" }
func (fakeStatNoSys) Size() int64        { return 0 }
func (fakeStatNoSys) Mode() os.FileMode  { return os.ModeDir }
func (fakeStatNoSys) ModTime() time.Time { return time.Time{} }
func (fakeStatNoSys) IsDir() bool        { return true }
func (fakeStatNoSys) Sys() any           { return nil }
