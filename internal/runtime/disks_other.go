//go:build !linux

package runtime

import "context"

// Disk is one physical device as the operator sees it. The non-Linux build has
// no /sys/block and no smartctl, so the list stays empty and the UI says why.
type Disk struct {
	Name           string `json:"name"`
	Model          string `json:"model"`
	Serial         string `json:"serial,omitempty"`
	SizeBytes      uint64 `json:"size_bytes"`
	Rotational     bool   `json:"rotational"`
	Removable      bool   `json:"removable"`
	Health         string `json:"health"`
	Smartctl       bool   `json:"smartctl"`
	Temperature    int    `json:"temperature,omitempty"`
	Reallocated    int64  `json:"reallocated,omitempty"`
	PendingSectors int64  `json:"pending_sectors,omitempty"`
	PowerOnHours   int64  `json:"power_on_hours,omitempty"`
	Reason         string `json:"reason,omitempty"`
}

// Disks is only implemented on Linux; elsewhere the ops page shows an empty
// list rather than pretending it knows something.
func (r *Runtime) Disks(ctx context.Context) []Disk { return nil }

// DiskHealth mirrors the Linux implementation.
func (r *Runtime) DiskHealth(ctx context.Context) []Disk { return nil }

// SmartctlAvailable is always false off Linux.
func (r *Runtime) SmartctlAvailable() bool { return false }
