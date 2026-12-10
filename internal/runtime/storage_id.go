package runtime

import (
	"fmt"
	"strings"
)

// storageID identifies the filesystem a path lives on, in a way that survives a
// restart.
//
// The device number alone does not: Linux assigns them in discovery order, so
// the same disk can come back as /dev/sdc after a reboot. The *source* of the
// mount (the device path, the NFS export, tmpfs) plus the filesystem type is the
// pair that stays put, and it is also what distinguishes "the volume is gone"
// from "a different volume is mounted in its place".
type storageID struct {
	Source     string `json:"source"`
	FSType     string `json:"fstype"`
	MountPoint string `json:"mount_point"`
	Major      uint32 `json:"major"`
	Minor      uint32 `json:"minor"`
}

// sameVolume reports whether two identities describe the same volume.
//
// Major/minor are deliberately excluded: they are allowed to change across a
// reboot for the same device. Everything else has to match, including the mount
// point, because a different mount point means the operator pointed the
// recordings somewhere else.
func (id storageID) sameVolume(other storageID) bool {
	if id.Source == "" || other.Source == "" {
		return false
	}
	return id.Source == other.Source && id.FSType == other.FSType && id.MountPoint == other.MountPoint
}

func (id storageID) String() string {
	if id.Source == "" {
		return "unknown"
	}
	return id.Source + " (" + id.FSType + " at " + id.MountPoint + ")"
}

// unescapeMountInfo undoes the octal escapes the kernel uses in mountinfo
// (a space in a path arrives as \040).
func unescapeMountInfo(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			var v int
			ok := true
			for _, c := range []byte{s[i+1], s[i+2], s[i+3]} {
				if c < '0' || c > '7' {
					ok = false
					break
				}
				v = v*8 + int(c-'0')
			}
			if ok {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// parseMountInfo picks the mount that contains path: the longest mount point
// that is a prefix of it, which is how the kernel resolves it too.
func parseMountInfo(data, path string) (storageID, bool) {
	best := storageID{}
	found := false
	for _, line := range strings.Split(data, "\n") {
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		// id parent major:minor root mountpoint options [optional...] - fstype source superopts
		sep := -1
		for i, f := range fields {
			if f == "-" {
				sep = i
				break
			}
		}
		if sep < 6 || sep+2 >= len(fields) {
			continue
		}
		mountPoint := unescapeMountInfo(fields[4])
		if !pathHasPrefix(path, mountPoint) {
			continue
		}
		if found && len(mountPoint) <= len(best.MountPoint) {
			continue
		}
		var major, minor uint32
		if _, err := fmt.Sscanf(fields[2], "%d:%d", &major, &minor); err != nil {
			continue
		}
		best = storageID{
			Source:     unescapeMountInfo(fields[sep+2]),
			FSType:     fields[sep+1],
			MountPoint: mountPoint,
			Major:      major,
			Minor:      minor,
		}
		found = true
	}
	return best, found
}

func pathHasPrefix(path, prefix string) bool {
	if prefix == "/" {
		return strings.HasPrefix(path, "/")
	}
	return path == prefix || strings.HasPrefix(path, prefix+"/")
}
