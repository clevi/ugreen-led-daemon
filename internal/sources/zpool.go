package sources

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"strings"

	"github.com/clevi/ugreen-led-daemon/internal/rules"
)

// ZpoolArgs are the arguments ReadZpool passes to zpool: status with
// symlinks resolved (-L), so devices show as /dev/sda1 rather than
// /dev/disk/by-partuuid/..., and full paths (-P).
var ZpoolArgs = []string{"status", "-LP"}

// Zpool is what zpool status says about every pool.
type Zpool struct {
	Pools []Pool
	// Devices maps each device path in any pool (/dev/sda1) to its state
	// (ONLINE, DEGRADED, FAULTED, AVAIL, ...).
	Devices map[string]string
	// UnmatchedUnhealthy reports whether any GUID leaf row in config:
	// (a lost device ZFS can no longer identify by path) is unhealthy.
	UnmatchedUnhealthy bool
}

// Pool is one pool's state.
type Pool struct {
	Name, State string
	Scrubbing   bool
	Resilvering bool
	HasErrors   bool
}

// ParseZpoolStatus parses the output of zpool with ZpoolArgs.
func ParseZpoolStatus(data []byte) (Zpool, error) {
	z := Zpool{Devices: make(map[string]string)}
	var pool *Pool
	inConfig := false
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		line := sc.Text()
		// Headers ("  pool: hdd") are indented with spaces; continuation
		// lines and the config table with tabs.
		key, value, isHeader := strings.Cut(strings.TrimLeft(line, " "), ": ")
		if isHeader && !strings.HasPrefix(line, "\t") && !strings.Contains(key, " ") {
			inConfig = false
			value = strings.TrimSpace(value)
			switch key {
			case "pool":
				z.Pools = append(z.Pools, Pool{Name: value})
				pool = &z.Pools[len(z.Pools)-1]
			case "state":
				if pool != nil {
					pool.State = value
				}
			case "scan":
				if pool != nil && strings.Contains(value, "in progress") {
					pool.Scrubbing = strings.HasPrefix(value, "scrub")
					pool.Resilvering = strings.HasPrefix(value, "resilver")
				}
			case "errors":
				if pool != nil && value != "No known data errors" {
					pool.HasErrors = true
				}
			}
			continue
		}
		if strings.TrimSpace(line) == "config:" {
			inConfig = pool != nil
			continue
		}
		if !inConfig {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		// Device rows start with a path; removed devices ZFS can no longer
		// map to a path appear as numeric GUIDs. Vdev rows (raidz2-0,
		// mirror-0) and group rows (spares, logs) are neither.
		switch {
		case strings.HasPrefix(f[0], "/"):
			// An active hot spare appears under spare-N with its real state
			// and again under spares as INUSE; never let a healthy row
			// overwrite a fault.
			if prev, ok := z.Devices[f[0]]; !ok || healthyDevice[prev] {
				z.Devices[f[0]] = f[1]
			}
		case isDigits(f[0]):
			if !healthyDevice[f[1]] {
				z.UnmatchedUnhealthy = true
			}
		}
	}
	if err := sc.Err(); err != nil {
		return Zpool{}, fmt.Errorf("reading zpool status: %w", err)
	}
	for _, p := range z.Pools {
		if p.State == "" {
			return Zpool{}, fmt.Errorf("zpool status: pool %q has no state", p.Name)
		}
	}
	if len(z.Pools) == 0 && !bytes.Contains(data, []byte("no pools available")) {
		return Zpool{}, fmt.Errorf("zpool status: no pools found in %q", firstLine(data))
	}
	return z, nil
}

func firstLine(b []byte) string {
	line, _, _ := bytes.Cut(b, []byte("\n"))
	return string(line)
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// ReadZpool runs zpool status and parses its output.
func ReadZpool(ctx context.Context, run Runner) (Zpool, error) {
	out, err := run(ctx, "zpool", ZpoolArgs...)
	if err != nil {
		return Zpool{}, fmt.Errorf("running zpool status: %w", err)
	}
	return ParseZpoolStatus(out)
}

// healthyDevice are the device states that aren't a fault: an online
// device, and a hot spare that is available or in use.
var healthyDevice = map[string]bool{"ONLINE": true, "AVAIL": true, "INUSE": true}

// PoolsSummary sums up every pool for the power LED. A pool in any state
// other than ONLINE, or with data errors, is unhealthy.
func (z Zpool) PoolsSummary() rules.Pools {
	var p rules.Pools
	for _, pool := range z.Pools {
		p.Unhealthy = p.Unhealthy || pool.State != "ONLINE" || pool.HasErrors
		p.Scrubbing = p.Scrubbing || pool.Scrubbing
		p.Resilvering = p.Resilvering || pool.Resilvering
	}
	return p
}

// hasUnmatchedFault reports whether ZFS has an unhealthy device that cannot
// be matched to any disk in drives: either a GUID leaf row or an unhealthy
// device path absent from drives.DiskOf (such as an unresolved
// /dev/disk/by-partuuid/... path).
func (z Zpool) hasUnmatchedFault(drives Drives) bool {
	if z.UnmatchedUnhealthy {
		return true
	}
	for path, devState := range z.Devices {
		if healthyDevice[devState] {
			continue
		}
		if drives.DiskOf[strings.TrimPrefix(path, "/dev/")] == "" {
			return true
		}
	}
	return false
}

// DiskZFS returns the ZFS state of a whole disk (sda): unhealthy if any of
// its partitions in any pool is, online if one is in a pool, and otherwise
// in no pool — except when ZFS has an unmatched unhealthy device, in which
// case an unpooled disk is treated as unhealthy so a dying drive whose
// partition table vanished is not shown as unused.
func (z Zpool) DiskZFS(disk string, drives Drives) rules.ZFSState {
	if disk == "" {
		return rules.NotInPool
	}
	state := rules.NotInPool
	for path, devState := range z.Devices {
		name := strings.TrimPrefix(path, "/dev/")
		if d, ok := drives.DiskOf[name]; !ok || d != disk {
			continue
		}
		if !healthyDevice[devState] {
			return rules.ZFSUnhealthy
		}
		state = rules.ZFSOnline
	}
	if state == rules.NotInPool && z.hasUnmatchedFault(drives) {
		return rules.ZFSUnhealthy
	}
	return state
}
