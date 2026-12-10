package face

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeModel(t *testing.T, dir, name string, body []byte) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, body, 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return p
}

// The name is not an identity. Two files with the same name and the same size
// can still be different models, and that is the case a name-based check misses.
func TestIdentitySeparatesSameSizeDifferentTail(t *testing.T) {
	dir := t.TempDir()
	head := bytes.Repeat([]byte{0x7f}, 1<<20) // one full megabyte, identical in both
	a := append(append([]byte{}, head...), bytes.Repeat([]byte{0x01}, 4096)...)
	b := append(append([]byte{}, head...), bytes.Repeat([]byte{0x02}, 4096)...)
	if len(a) != len(b) {
		t.Fatal("the fixture must have equal size")
	}
	pa := writeModel(t, dir, "a.onnx", a)
	pb := writeModel(t, dir, "b.onnx", b)

	ia := identityFor(pa, "sface-128")
	ib := identityFor(pb, "sface-128")
	if !ia.Known() || !ib.Known() {
		t.Fatalf("identity not computed: %+v %+v", ia, ib)
	}
	if ia.SHA256 == ib.SHA256 {
		t.Fatal("a difference past the first megabyte must change the identity")
	}
	if ia.Size != ib.Size {
		t.Fatalf("sizes differ (%d vs %d), the fixture no longer tests the tail", ia.Size, ib.Size)
	}
}

// mtime is diagnostics, not identity: copying a model must not look like a new
// model.
func TestIdentityIgnoresModTime(t *testing.T) {
	dir := t.TempDir()
	body := bytes.Repeat([]byte{0x5a}, 2048)
	p := writeModel(t, dir, "m.onnx", body)
	first := identityFor(p, "sface-128")

	later := time.Now().Add(-72 * time.Hour)
	if err := os.Chtimes(p, later, later); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	second := identityFor(p, "sface-128")
	if first.SHA256 != second.SHA256 {
		t.Fatalf("hash changed with mtime: %s vs %s", first.SHA256, second.SHA256)
	}
	if first.ModTimeMS == second.ModTimeMS {
		t.Fatal("the mtime field must still report the new time")
	}
}

// A model that cannot be read leaves the engine running and the identity
// explicitly unknown, instead of pretending.
func TestIdentityReportsReadFailure(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "not-there.onnx")
	id := identityFor(missing, "sface-128")
	if id.Known() {
		t.Fatal("a missing file must not produce an identity")
	}
	if id.Error == "" {
		t.Fatal("the failure must be reported, not swallowed")
	}
	if id.Short != "" {
		t.Fatal("an unknown identity must not carry a short hash")
	}
}

// Hashing streams: a file larger than the read buffer must still hash correctly
// and must not be loaded whole. 3 MB exercises the loop, not just the fast path.
func TestHashFileStreamsLargeInput(t *testing.T) {
	dir := t.TempDir()
	body := make([]byte, 3<<20)
	for i := range body {
		body[i] = byte(i * 7)
	}
	p := writeModel(t, dir, "big.onnx", body)
	sum, n, err := HashFile(p)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if n != int64(len(body)) {
		t.Fatalf("hashed %d bytes, want %d", n, len(body))
	}
	if len(sum) != 64 {
		t.Fatalf("sha256 hex length = %d, want 64", len(sum))
	}
	// The same bytes hashed again must agree; and the value must match the
	// identity helper's short form.
	id := identityFor(p, "sface-128")
	if id.SHA256 != sum || id.Short != sum[:12] {
		t.Fatalf("identity and HashFile disagree: %s vs %s", id.SHA256, sum)
	}
}
