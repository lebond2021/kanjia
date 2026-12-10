package runtime

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"kanjia/internal/store"
)

// The guard has to outlive the process. The old version kept the baseline in
// memory and re-took it on the first segment open, so after a reboot with the
// wrong disk mounted the first write adopted it — which is the accident this
// whole thing exists to prevent.
func TestStorageGuardSurvivesARestart(t *testing.T) {
	rt := newTestRuntime(t)
	root := rt.cfg.Storage.RecordingsDir
	cur, err := statStorage(root)
	if err != nil {
		t.Skipf("cannot identify the test volume: %v", err)
	}

	// A previous run recorded a different volume.
	if err := rt.st.SaveStorageIdentity(context.Background(), store.StorageIdentity{
		Root: root, Source: "dev:elsewhere", FSType: "ext4", MountPoint: "/mnt/other",
		UpdatedMS: time.Now().UnixMilli(),
	}); err != nil {
		t.Fatalf("save: %v", err)
	}

	rt.initStorageGuard(context.Background())
	if !rt.storageRootMoved() {
		t.Fatal("a different volume must be reported as moved")
	}
	if err := rt.checkStorageRoot(root); err == nil {
		t.Fatal("the recorder must refuse to open a segment on the wrong volume")
	} else if !strings.Contains(err.Error(), "不是原来的存储") {
		t.Fatalf("error = %q, want it to say the volume changed", err)
	}

	// The same process, asked again, must still refuse: nothing re-blesses the
	// volume by itself.
	rt.initStorageGuard(context.Background())
	if !rt.storageRootMoved() {
		t.Fatal("a second check adopted the wrong volume")
	}

	// An administrator can accept it explicitly.
	vol, err := rt.AdoptStorageVolume(context.Background())
	if err != nil {
		t.Fatalf("adopt: %v", err)
	}
	if vol == "" {
		t.Fatal("adopt returned no volume description")
	}
	if rt.storageRootMoved() {
		t.Fatal("adoption did not reopen the guard")
	}
	if err := rt.checkStorageRoot(root); err != nil {
		t.Fatalf("after adoption the recorder still refuses: %v", err)
	}
	saved, ok, err := rt.st.GetStorageIdentity(context.Background(), root)
	if err != nil || !ok {
		t.Fatalf("identity row: ok=%v err=%v", ok, err)
	}
	if saved.Source != cur.Source {
		t.Fatalf("saved source = %q, want %q", saved.Source, cur.Source)
	}
}

// First run has nothing to compare against: it records what is mounted and lets
// recording start.
func TestStorageGuardRecordsTheFirstVolume(t *testing.T) {
	rt := newTestRuntime(t)
	root := rt.cfg.Storage.RecordingsDir
	if _, err := statStorage(root); err != nil {
		t.Skipf("cannot identify the test volume: %v", err)
	}
	rt.initStorageGuard(context.Background())
	if rt.storageRootMoved() {
		t.Fatal("a fresh install must not be blocked")
	}
	if err := rt.checkStorageRoot(root); err != nil {
		t.Fatalf("fresh install refused: %v", err)
	}
	if _, ok, err := rt.st.GetStorageIdentity(context.Background(), root); err != nil || !ok {
		t.Fatalf("the first volume was not recorded: ok=%v err=%v", ok, err)
	}
}

// Same volume, new device numbers: a reboot renumbers them, and that must not
// look like a move.
func TestStorageGuardIgnoresRenumberedDevices(t *testing.T) {
	rt := newTestRuntime(t)
	root := rt.cfg.Storage.RecordingsDir
	cur, err := statStorage(root)
	if err != nil {
		t.Skipf("cannot identify the test volume: %v", err)
	}
	if err := rt.st.SaveStorageIdentity(context.Background(), store.StorageIdentity{
		Root: root, Source: cur.Source, FSType: cur.FSType, MountPoint: cur.MountPoint,
		Major: int(cur.Major) + 7, Minor: int(cur.Minor) + 3,
		UpdatedMS: time.Now().UnixMilli(),
	}); err != nil {
		t.Fatalf("save: %v", err)
	}
	rt.initStorageGuard(context.Background())
	if rt.storageRootMoved() {
		t.Fatal("a device renumbering was treated as a different volume")
	}
	saved, _, err := rt.st.GetStorageIdentity(context.Background(), root)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if saved.Major != int(cur.Major) {
		t.Fatalf("device numbers were not refreshed: %d, want %d", saved.Major, cur.Major)
	}
}

// A moved volume makes the backfill wait instead of declaring recordings deleted.
func TestMovedVolumeClassifiesAsMountMissing(t *testing.T) {
	env := scanEnv{RootOK: true, Moved: true}
	f := classifyScanFailure(fmt.Errorf("open segment: %w", os.ErrNotExist), env)
	if f.Reason != store.ReasonMountMissing {
		t.Fatalf("reason = %q, want %q", f.Reason, store.ReasonMountMissing)
	}
	if !f.Blocked || f.Permanent {
		t.Fatalf("blocked=%v permanent=%v, want blocked and not permanent", f.Blocked, f.Permanent)
	}
	if !store.ReasonBlocked(store.ReasonMountMissing) {
		t.Fatal("mount_missing must be a blocked reason")
	}
}

func TestParseMountInfoPicksTheLongestMountPoint(t *testing.T) {
	data := strings.Join([]string{
		`22 1 8:1 / / rw,relatime - ext4 /dev/sda1 rw`,
		`33 22 8:17 / /vol5 rw,relatime - ext4 /dev/sdb1 rw`,
		`34 33 0:44 / /vol5/1000/kanjia/data rw,relatime - fuse.sshfs host:/x rw`,
		`35 33 8:18 / /vol5/other rw,relatime - ext4 /dev/sdc1 rw`,
	}, "\n")
	id, ok := parseMountInfo(data, "/vol5/1000/kanjia/data/recordings/cam1")
	if !ok {
		t.Fatal("no mount matched")
	}
	if id.Source != "host:/x" || id.FSType != "fuse.sshfs" {
		t.Fatalf("picked %s (%s), want the deepest mount", id.Source, id.FSType)
	}
	// A path with a space arrives escaped.
	id, ok = parseMountInfo(`36 33 8:19 / /vol5/my\040disk rw - ext4 /dev/sdd1 rw`, "/vol5/my disk/rec")
	if !ok || id.MountPoint != "/vol5/my disk" {
		t.Fatalf("escape handling: ok=%v mount=%q", ok, id.MountPoint)
	}
	// A sibling directory must not match by string prefix: /vol5x is not inside
	// /vol5, so with only that mount present nothing matches.
	if id, ok := parseMountInfo(`33 22 8:17 / /vol5 rw - ext4 /dev/sdb1 rw`, "/vol5x/rec"); ok {
		t.Fatalf("/vol5x matched /vol5 (got %q)", id.MountPoint)
	}
}
