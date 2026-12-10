//go:build !linux

package runtime

import (
	"fmt"
	"os"
)

// statStorage falls back to the device number where mountinfo does not exist.
// The identity is weaker there (device numbers can be reused), but it still
// separates "the volume is gone" from "the same volume".
func statStorage(path string) (storageID, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return storageID{}, fmt.Errorf("stat %s: %w", path, err)
	}
	dev, ok := fileDev(fi)
	if !ok {
		return storageID{}, fmt.Errorf("cannot identify the filesystem of %s", path)
	}
	return storageID{Source: fmt.Sprintf("dev:%d", dev)}, nil
}
