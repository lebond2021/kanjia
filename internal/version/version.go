// Package version carries build identity for the binary and the HTTP API.
package version

import (
	"fmt"
	"runtime"
)

var (
	// Version is stamped at build time (-X kanjia/internal/version.Version=...).
	Version = "dev"
	// Commit is stamped at build time.
	Commit = "dev"
)

// String renders the human-facing version line.
func String() string {
	return fmt.Sprintf("kanjia %s (%s) %s/%s %s", Version, Commit, runtime.GOOS, runtime.GOARCH, runtime.Version())
}

// Info is the JSON projection exposed by /api/v1/system/version.
type Info struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
	Go      string `json:"go"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
}

// Get returns the structured version info.
func Get() Info {
	return Info{
		Version: Version,
		Commit:  Commit,
		Go:      runtime.Version(),
		OS:      runtime.GOOS,
		Arch:    runtime.GOARCH,
	}
}
