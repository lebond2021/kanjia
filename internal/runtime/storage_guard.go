package runtime

import (
	"context"
	"fmt"
	"sync"
	"time"

	"kanjia/internal/store"
)

// Where the recordings live is not just a path: it is a volume. A path can exist
// while the volume behind it is gone — the mountpoint stays, the data does not —
// and that is the difference between "the recording was deleted" and "the disk is
// not attached". The backfill needs it to choose between a permanent verdict and
// waiting, and the recorder needs it to refuse writing to the wrong disk.
//
// The identity is persisted, not remembered per process. An in-memory baseline
// re-blesses whatever it finds on the first segment open, which means the guard
// only ever protects against a volume disappearing *during* a run: after a reboot
// with the wrong disk mounted, the first write would adopt it. Recording a whole
// day of video onto the system disk is exactly the accident this exists to
// prevent, so the baseline has to outlive the process.
type storageGuard struct {
	mu    sync.Mutex
	root  string
	id    storageID // what is mounted now
	saved storageID // what the recordings were written to
	ready bool
	ok    bool
	why   string
}

// initStorageGuard loads the recorded identity and compares it with what is
// mounted right now.
//
// First run records the current volume: there is nothing to compare against, and
// refusing to record on a fresh install would be worse. Every later start
// compares, and a mismatch leaves the guard closed until an administrator says
// the new volume is the intended one.
func (r *Runtime) initStorageGuard(ctx context.Context) {
	root := r.cfg.Storage.RecordingsDir
	if root == "" {
		return
	}
	id, err := statStorage(root)
	if err != nil {
		r.storage.mu.Lock()
		r.storage.root, r.storage.ready, r.storage.ok = root, false, false
		r.storage.why = "录像目录不可访问：" + err.Error()
		r.storage.mu.Unlock()
		r.log.Error("storage: cannot identify the recordings volume", "root", root, "err", err)
		return
	}
	saved, ok, err := r.st.GetStorageIdentity(ctx, root)
	if err != nil {
		r.log.Warn("storage: read identity", "err", err)
	}
	if !ok {
		if err := r.st.SaveStorageIdentity(ctx, store.StorageIdentity{
			Root: root, Source: id.Source, FSType: id.FSType, MountPoint: id.MountPoint,
			Major: int(id.Major), Minor: int(id.Minor), UpdatedMS: time.Now().UnixMilli(),
			Note: "首次记录",
		}); err != nil {
			r.log.Warn("storage: save identity", "err", err)
		}
		r.storage.mu.Lock()
		r.storage.root, r.storage.id, r.storage.saved = root, id, id
		r.storage.ready, r.storage.ok = true, true
		r.storage.mu.Unlock()
		r.log.Info("storage: identity recorded", "root", root, "volume", id.String())
		return
	}
	prev := storageID{
		Source: saved.Source, FSType: saved.FSType, MountPoint: saved.MountPoint,
		Major: uint32(saved.Major), Minor: uint32(saved.Minor),
	}
	same := prev.sameVolume(id)
	r.storage.mu.Lock()
	r.storage.root, r.storage.id, r.storage.saved = root, id, prev
	r.storage.ready, r.storage.ok = true, same
	if same {
		r.storage.why = ""
	} else {
		r.storage.why = fmt.Sprintf("录像目录现在是 %s，而录像写在 %s 上", id.String(), prev.String())
	}
	r.storage.mu.Unlock()
	if !same {
		// Not a warning: recording is blocked until somebody decides.
		r.log.Error("storage: the recordings volume changed, writing is blocked",
			"root", root, "was", prev.String(), "now", id.String())
		return
	}
	if prev.Major != id.Major || prev.Minor != id.Minor {
		// Same device path, new numbers: that is a reboot, not a move.
		if err := r.st.SaveStorageIdentity(ctx, store.StorageIdentity{
			Root: root, Source: id.Source, FSType: id.FSType, MountPoint: id.MountPoint,
			Major: int(id.Major), Minor: int(id.Minor), UpdatedMS: time.Now().UnixMilli(),
			Note: "设备号变化，同一卷",
		}); err != nil {
			r.log.Warn("storage: refresh identity", "err", err)
		}
	}
	r.log.Info("storage: recordings volume verified", "root", root, "volume", id.String())
}

// storageRootMoved reports whether the recordings root no longer points at the
// volume the recordings were written to.
func (r *Runtime) storageRootMoved() bool {
	r.storage.mu.Lock()
	defer r.storage.mu.Unlock()
	if !r.storage.ready {
		return false
	}
	return !r.storage.ok
}

// storageStatus is the read-only view used by the status endpoint.
func (r *Runtime) storageStatus() (root, volume, why string, ok bool) {
	r.storage.mu.Lock()
	defer r.storage.mu.Unlock()
	if !r.storage.ready {
		return r.storage.root, "", r.storage.why, false
	}
	return r.storage.root, r.storage.id.String(), r.storage.why, r.storage.ok
}

// checkStorageRoot is the recorder's guard. It refuses to create a segment when
// the volume is not the one the recordings were written to, because os.MkdirAll
// would happily build the whole camera/day tree on whatever filesystem happens
// to be mounted and fill it with video.
func (r *Runtime) checkStorageRoot(root string) error {
	if root == "" {
		return nil
	}
	r.storage.mu.Lock()
	ready, ok, why := r.storage.ready, r.storage.ok, r.storage.why
	r.storage.mu.Unlock()
	if !ready {
		// The guard never got a baseline: refuse rather than guess. A recording
		// system that writes to an unknown volume is worse than one that says so.
		return fmt.Errorf("录像目录的存储身份还没有确认（%s），先检查挂载", root)
	}
	if !ok {
		return fmt.Errorf("录像目录不是原来的存储：%s", why)
	}
	return nil
}

// AdoptStorageVolume accepts the volume that is mounted now as the place where
// recordings belong. It is the one explicit decision that reopens a closed guard;
// nothing does it automatically.
func (r *Runtime) AdoptStorageVolume(ctx context.Context) (string, error) {
	root := r.cfg.Storage.RecordingsDir
	if root == "" {
		return "", fmt.Errorf("没有配置录像目录")
	}
	id, err := statStorage(root)
	if err != nil {
		return "", fmt.Errorf("识别录像目录失败：%w", err)
	}
	if err := r.st.SaveStorageIdentity(ctx, store.StorageIdentity{
		Root: root, Source: id.Source, FSType: id.FSType, MountPoint: id.MountPoint,
		Major: int(id.Major), Minor: int(id.Minor), UpdatedMS: time.Now().UnixMilli(),
		Note: "管理员确认",
	}); err != nil {
		return "", err
	}
	r.storage.mu.Lock()
	r.storage.id, r.storage.saved = id, id
	r.storage.ready, r.storage.ok, r.storage.why = true, true, ""
	r.storage.mu.Unlock()
	r.log.Warn("storage: recordings volume adopted by an administrator", "root", root, "volume", id.String())
	return id.String(), nil
}
