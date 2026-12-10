package face

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
)

// ModelIdentity is what the loaded model actually is, as opposed to what it is
// called. ModelName() reports "sface-128" for any 128-d recognizer, so a model
// file swapped for another file with the same output shape is invisible to it —
// and two different embedding spaces would then be compared as if they were one.
//
// The hash is the full file, computed once when the model is loaded. It is never
// recomputed per inference or per status request.
type ModelIdentity struct {
	Name      string `json:"name"`
	SHA256    string `json:"sha256,omitempty"`
	Short     string `json:"short,omitempty"`
	Size      int64  `json:"size,omitempty"`
	ModTimeMS int64  `json:"mtime_ms,omitempty"`
	Error     string `json:"error,omitempty"`
}

// Known reports whether the content hash was obtained. Without it a caller must
// not claim the vectors came from any particular file.
func (m ModelIdentity) Known() bool { return m.SHA256 != "" }

// HashFile streams the file through SHA-256. Models are hundreds of megabytes;
// reading them into memory to hash would cost more than the load itself, so the
// buffer stays at one megabyte regardless of file size.
func HashFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	buf := make([]byte, 1<<20)
	n, err := io.CopyBuffer(h, f, buf)
	if err != nil {
		return "", n, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// identityFor builds the identity of one model file. A read failure is recorded
// rather than returned: the engine can still run with the model it already
// opened, and the status endpoint should say the identity is unknown instead of
// the whole face subsystem refusing to start.
func identityFor(path, name string) ModelIdentity {
	id := ModelIdentity{Name: name}
	fi, err := os.Stat(path)
	if err != nil {
		id.Error = err.Error()
		return id
	}
	id.Size = fi.Size()
	id.ModTimeMS = fi.ModTime().UnixMilli()
	sum, _, err := HashFile(path)
	if err != nil {
		id.Error = fmt.Sprintf("hash: %v", err)
		return id
	}
	id.SHA256 = sum
	if len(sum) >= 12 {
		id.Short = sum[:12]
	} else {
		id.Short = sum
	}
	return id
}
