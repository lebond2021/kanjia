//go:build linux

package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Disk is one physical device as the operator sees it: what it is, how big it
// is, and whether SMART thinks it is about to die.
type Disk struct {
	Name           string `json:"name"`
	Model          string `json:"model"`
	Serial         string `json:"serial,omitempty"`
	SizeBytes      uint64 `json:"size_bytes"`
	Rotational     bool   `json:"rotational"`
	Removable      bool   `json:"removable"`
	Health         string `json:"health"`   // passed | failing | unknown
	Smartctl       bool   `json:"smartctl"` // whether smartctl answered at all
	Temperature    int   `json:"temperature,omitempty"`
	// Zero reallocated sectors is the good answer, not a missing one, so these
	// two are always sent.
	Reallocated    int64 `json:"reallocated"`
	PendingSectors int64 `json:"pending_sectors"`
	PowerOnHours   int64 `json:"power_on_hours,omitempty"`
	Reason         string `json:"reason,omitempty"`
}

const (
	disksCacheTTL = 5 * time.Minute
	// A 16 TB drive can take longer than a small one to answer SMART, and the
	// first call after boot also waits for it to spin up.
	smartctlTimeout = 8 * time.Second
	// smartctl talks to the device, not the CPU, so a handful at once costs
	// nothing and turns seven sequential calls into two rounds.
	smartctlParallel = 4
)

// Disks lists the block devices and, when smartctl is installed, their SMART
// verdict. The answer is cached: /api/system/disks is polled by the ops page
// and the alert loop, and neither should wake a sleeping disk every few
// seconds.
func (r *Runtime) Disks(ctx context.Context) []Disk {
	r.disksMu.Lock()
	defer r.disksMu.Unlock()
	if r.disksAt.After(time.Time{}) && time.Since(r.disksAt) < disksCacheTTL {
		return r.disks
	}
	r.disks = readDisks(ctx)
	r.disksAt = time.Now()
	return r.disks
}

// SmartctlAvailable reports whether the SMART tool is on PATH. The ops page
// uses it to explain an empty health column instead of leaving it blank.
func (r *Runtime) SmartctlAvailable() bool {
	_, err := exec.LookPath("smartctl")
	return err == nil
}

// DiskHealth returns the disks whose SMART verdict is failing. It exists so the
// alert loop does not have to know about the cache or the field names.
func (r *Runtime) DiskHealth(ctx context.Context) []Disk {
	var out []Disk
	for _, d := range r.Disks(ctx) {
		if d.Health == "failing" {
			out = append(out, d)
		}
	}
	return out
}

func readDisks(ctx context.Context) []Disk {
	entries, err := os.ReadDir("/sys/block")
	if err != nil {
		return nil
	}
	var out []Disk
	for _, e := range entries {
		name := e.Name()
		// loop/ram/zram/dm/md are virtual: they have no SMART data and listing
		// them just buries the two devices the operator actually owns.
		if strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "ram") ||
			strings.HasPrefix(name, "zram") || strings.HasPrefix(name, "dm-") ||
			strings.HasPrefix(name, "md") {
			continue
		}
		d := Disk{Name: name, Health: "unknown"}
		base := filepath.Join("/sys/block", name)
		if sectors, err := readIntFile(filepath.Join(base, "size")); err == nil {
			d.SizeBytes = uint64(sectors) * 512
		}
		if rot, err := readIntFile(filepath.Join(base, "queue", "rotational")); err == nil {
			d.Rotational = rot == 1
		}
		if rem, err := readIntFile(filepath.Join(base, "removable")); err == nil {
			d.Removable = rem == 1
		}
		// /sys pads model and serial to a fixed width, so a name like
		// "WDC  WUH721816AL" arrives with a double space inside it.
		d.Model = strings.Join(strings.Fields(readStringFile(filepath.Join(base, "device", "model"))), " ")
		d.Serial = strings.Join(strings.Fields(readStringFile(filepath.Join(base, "device", "serial"))), " ")
		if d.Model == "" {
			d.Model = strings.Join(strings.Fields(readStringFile(filepath.Join(base, "device", "vendor"))), " ")
		}

		out = append(out, d)
	}

	// SMART is the slow part: a sleeping disk has to spin up first. Run a few
	// at a time and keep the order stable so the page does not reshuffle.
	sem := make(chan struct{}, smartctlParallel)
	var wg sync.WaitGroup
	for i := range out {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			smart, err := smartctl(ctx, out[i].Name)
			if err != nil {
				out[i].Reason = err.Error()
				return
			}
			out[i].Smartctl = true
			out[i].Health, out[i].Temperature, out[i].Reallocated, out[i].PendingSectors, out[i].PowerOnHours = smart.values()
			// smartctl exits 0 on a healthy disk and non-zero on a failing one,
			// so an exit status alone says nothing. A report with no
			// smart_status and an error message means it never opened the
			// device — say that instead of leaving a bare "unknown".
			if msg := smart.firstError(); msg != "" && out[i].Health == "unknown" {
				out[i].Reason = msg
			}
		}(i)
	}
	wg.Wait()
	return out
}

func readStringFile(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(b)
}

func readIntFile(path string) (int64, error) {
	s := strings.TrimSpace(readStringFile(path))
	if s == "" {
		return 0, errors.New("empty")
	}
	return strconv.ParseInt(s, 10, 64)
}

// smartctl runs the tool in JSON mode. A disk that is asleep or behind a RAID
// controller answers with an exit status but still prints usable JSON, so the
// output is parsed even when the command reports a failure.
func smartctl(ctx context.Context, dev string) (*smartReport, error) {
	path, err := exec.LookPath("smartctl")
	if err != nil {
		return nil, errors.New("这个容器里没有 smartctl，装一份或挂载宿主机的二进制才能看健康度")
	}
	ctx, cancel := context.WithTimeout(ctx, smartctlTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "-H", "-A", "-j", "/dev/"+dev)
	out, err := cmd.Output()
	if len(out) == 0 {
		if err != nil {
			return nil, fmt.Errorf("smartctl %s: %v", dev, err)
		}
		return nil, fmt.Errorf("smartctl %s: 没有输出", dev)
	}
	var rep smartReport
	if err := json.Unmarshal(out, &rep); err != nil {
		return nil, fmt.Errorf("smartctl %s: 解析失败: %v", dev, err)
	}
	return &rep, nil
}

// smartReport is the subset of smartctl's JSON we render. Both the ATA and the
// NVMe shapes are present because a NAS usually has one of each.
type smartReport struct {
	SmartStatus *struct {
		Passed bool `json:"passed"`
	} `json:"smart_status"`
	Temperature *struct {
		Current int `json:"current"`
	} `json:"temperature"`
	PowerOnTime *struct {
		Hours int64 `json:"hours"`
	} `json:"power_on_time"`
	ATAAttributes *struct {
		Table []struct {
			ID  int `json:"id"`
			Raw *struct {
				Value int64 `json:"value"`
			} `json:"raw"`
		} `json:"table"`
	} `json:"ata_smart_attributes"`
	NVMe *struct {
		Temperature    int   `json:"temperature"`
		MediaErrors    int64 `json:"media_errors"`
		PercentageUsed int   `json:"percentage_used"`
	} `json:"nvme_smart_health_information_log"`
	// Smartctl carries the reason a device could not be read at all — a
	// permission problem, a USB bridge that speaks nothing smartctl knows.
	// Without it the page would show "unknown" and nothing else.
	Smartctl *struct {
		Messages []struct {
			String   string `json:"string"`
			Severity string `json:"severity"`
		} `json:"messages"`
	} `json:"smartctl"`
}

// firstError returns the first error-level message smartctl printed, if any.
func (r *smartReport) firstError() string {
	if r.Smartctl == nil {
		return ""
	}
	for _, m := range r.Smartctl.Messages {
		if m.Severity == "error" && m.String != "" {
			return m.String
		}
	}
	return ""
}

func (r *smartReport) values() (health string, temp int, realloc, pending, hours int64) {
	health = "unknown"
	if r.SmartStatus != nil {
		if r.SmartStatus.Passed {
			health = "passed"
		} else {
			health = "failing"
		}
	}
	if r.Temperature != nil {
		temp = r.Temperature.Current
	}
	if r.PowerOnTime != nil {
		hours = r.PowerOnTime.Hours
	}
	if r.ATAAttributes != nil {
		for _, a := range r.ATAAttributes.Table {
			if a.Raw == nil {
				continue
			}
			switch a.ID {
			case 5:
				realloc = a.Raw.Value
			case 197:
				pending = a.Raw.Value
			}
		}
	}
	if r.NVMe != nil {
		if temp == 0 {
			temp = r.NVMe.Temperature
		}
		// NVMe reports media errors instead of reallocated sectors; they mean
		// the same thing to an operator, so they land in the same column.
		if realloc == 0 {
			realloc = r.NVMe.MediaErrors
		}
	}
	return health, temp, realloc, pending, hours
}

// disksSettle is a test hook: it lets a test wait for the cache to expire
// without sleeping for minutes.
var disksSettle = func() {}
