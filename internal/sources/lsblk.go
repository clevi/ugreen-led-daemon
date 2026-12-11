package sources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// LsblkArgs are the arguments ReadDrives passes to lsblk: a flat list, as
// JSON, of each device's name, parent and serial number.
var LsblkArgs = []string{"--json", "--list", "--output", "NAME,PKNAME,TYPE,SERIAL"}

// Drives maps drives found by lsblk to kernel names.
type Drives struct {
	// BySerial maps a whole disk's serial number to its name (sda).
	BySerial map[string]string
	// DiskOf maps any device's name (sda, sda1) to its whole disk's name.
	DiskOf map[string]string
}

type lsblkDevice struct {
	Name   string  `json:"name"`
	PKName *string `json:"pkname"`
	Type   string  `json:"type"`
	Serial *string `json:"serial"`
}

// ParseLsblk parses the output of lsblk with LsblkArgs.
func ParseLsblk(data []byte) (Drives, error) {
	var out struct {
		BlockDevices []lsblkDevice `json:"blockdevices"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return Drives{}, fmt.Errorf("parsing lsblk output: %w", err)
	}
	if out.BlockDevices == nil {
		return Drives{}, errors.New("parsing lsblk output: missing blockdevices")
	}

	parent := make(map[string]string)
	disks := make(map[string]bool)
	dupSerial := make(map[string]bool)
	d := Drives{BySerial: make(map[string]string), DiskOf: make(map[string]string)}
	for _, dev := range out.BlockDevices {
		if dev.PKName != nil && *dev.PKName != "" {
			parent[dev.Name] = *dev.PKName
		}
		if dev.Type != "disk" {
			continue
		}
		disks[dev.Name] = true
		if dev.Serial != nil {
			if serial := strings.TrimSpace(*dev.Serial); serial != "" {
				if prev, exists := d.BySerial[serial]; exists && prev != dev.Name {
					delete(d.BySerial, serial)
					dupSerial[serial] = true
				} else if !dupSerial[serial] {
					d.BySerial[serial] = dev.Name
				}
			}
		}
	}
	for _, dev := range out.BlockDevices {
		// Walk up the parents to a disk. The hop limit guards against a
		// loop in malformed output.
		name := dev.Name
		for hops := 0; !disks[name] && hops < 8; hops++ {
			p, ok := parent[name]
			if !ok {
				break
			}
			name = p
		}
		if disks[name] {
			d.DiskOf[dev.Name] = name
		}
	}
	return d, nil
}

// ReadDrives runs lsblk and parses its output.
func ReadDrives(ctx context.Context, run Runner) (Drives, error) {
	out, err := run(ctx, "lsblk", LsblkArgs...)
	if err != nil {
		return Drives{}, fmt.Errorf("running lsblk: %w", err)
	}
	return ParseLsblk(out)
}
