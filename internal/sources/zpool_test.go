package sources

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/clevi/ugreen-led-daemon/internal/rules"
)

func TestParseZpoolStatusOnline(t *testing.T) {
	z, err := ParseZpoolStatus(readTestdata(t, "zpool-status-online.txt"))
	if err != nil {
		t.Fatalf("ParseZpoolStatus returned error: %v", err)
	}
	want := []Pool{
		{Name: "boot-pool", State: "ONLINE"},
		{Name: "hdd", State: "ONLINE"},
	}
	if !slices.Equal(z.Pools, want) {
		t.Errorf("Pools = %+v, want %+v", z.Pools, want)
	}
	wantDevices := map[string]string{
		"/dev/sde3": "ONLINE", "/dev/sdf3": "ONLINE",
		"/dev/sda1": "ONLINE", "/dev/sdb1": "ONLINE", "/dev/sdc1": "ONLINE", "/dev/sdd1": "ONLINE",
	}
	if len(z.Devices) != len(wantDevices) {
		t.Errorf("Devices = %v, want %v", z.Devices, wantDevices)
	}
	for path, state := range wantDevices {
		if z.Devices[path] != state {
			t.Errorf("Devices[%q] = %q, want %q", path, z.Devices[path], state)
		}
	}
	if z.UnmatchedUnhealthy {
		t.Errorf("UnmatchedUnhealthy = true, want false")
	}
	if got, want := z.PoolsSummary(), (rules.Pools{}); got != want {
		t.Errorf("PoolsSummary() = %+v, want %+v", got, want)
	}
}

func TestParseZpoolStatusScrub(t *testing.T) {
	z, err := ParseZpoolStatus(readTestdata(t, "zpool-status-scrub.txt"))
	if err != nil {
		t.Fatalf("ParseZpoolStatus returned error: %v", err)
	}
	want := []Pool{
		{Name: "boot-pool", State: "ONLINE"},
		{Name: "hdd", State: "ONLINE", Scrubbing: true},
	}
	if !slices.Equal(z.Pools, want) {
		t.Errorf("Pools = %+v, want %+v", z.Pools, want)
	}
	wantDevices := map[string]string{
		"/dev/sde3": "ONLINE", "/dev/sdf3": "ONLINE",
		"/dev/sda1": "ONLINE", "/dev/sdb1": "ONLINE", "/dev/sdc1": "ONLINE", "/dev/sdd1": "ONLINE",
	}
	if len(z.Devices) != len(wantDevices) {
		t.Errorf("Devices = %v, want %v", z.Devices, wantDevices)
	}
	for path, state := range wantDevices {
		if z.Devices[path] != state {
			t.Errorf("Devices[%q] = %q, want %q", path, z.Devices[path], state)
		}
	}
	if got, want := z.PoolsSummary(), (rules.Pools{Scrubbing: true}); got != want {
		t.Errorf("PoolsSummary() = %+v, want %+v", got, want)
	}
}

func TestParseZpoolStatusResilver(t *testing.T) {
	z, err := ParseZpoolStatus(readTestdata(t, "zpool-status-resilver.txt"))
	if err != nil {
		t.Fatalf("ParseZpoolStatus returned error: %v", err)
	}
	want := []Pool{{Name: "hdd", State: "DEGRADED", Resilvering: true}}
	if !slices.Equal(z.Pools, want) {
		t.Errorf("Pools = %+v, want %+v", z.Pools, want)
	}
	wantDevices := map[string]string{
		"/dev/sda1": "ONLINE", "/dev/sdg1": "ONLINE", "/dev/sdc1": "ONLINE",
		"/dev/sdd1": "FAULTED", "/dev/nvme0n1p1": "ONLINE",
		"/dev/sdh1": "AVAIL", "/dev/sdi1": "INUSE",
	}
	if len(z.Devices) != len(wantDevices) {
		t.Errorf("Devices = %v, want %v", z.Devices, wantDevices)
	}
	for path, state := range wantDevices {
		if z.Devices[path] != state {
			t.Errorf("Devices[%q] = %q, want %q", path, z.Devices[path], state)
		}
	}
	if !z.UnmatchedUnhealthy {
		t.Errorf("UnmatchedUnhealthy = false, want true")
	}
	if got, want := z.PoolsSummary(), (rules.Pools{Unhealthy: true, Resilvering: true}); got != want {
		t.Errorf("PoolsSummary() = %+v, want %+v", got, want)
	}
}

func TestParseZpoolStatusFaultedActiveSpare(t *testing.T) {
	in := strings.Join([]string{
		"  pool: hdd",
		" state: DEGRADED",
		"config:",
		"",
		"\tNAME             STATE     READ WRITE CKSUM",
		"\thdd              DEGRADED     0     0     0",
		"\t  raidz2-0       DEGRADED     0     0     0",
		"\t    /dev/sda1    ONLINE       0     0     0",
		"\t    spare-1      DEGRADED     0     0     0",
		"\t      /dev/sdb1  UNAVAIL      0     0     0",
		"\t      /dev/sdi1  FAULTED      3     0     0  too many errors",
		"\t    spare-2      DEGRADED     0     0     0",
		"\t      /dev/sdc1  UNAVAIL      0     0     0",
		"\t      /dev/sdj1  ONLINE       0     0     0",
		"\tspares",
		"\t  /dev/sdi1      INUSE     currently in use",
		"\t  /dev/sdj1      INUSE     currently in use",
		"",
		"errors: No known data errors",
	}, "\n")
	z, err := ParseZpoolStatus([]byte(in))
	if err != nil {
		t.Fatalf("ParseZpoolStatus returned error: %v", err)
	}
	if got := z.Devices["/dev/sdi1"]; got != "FAULTED" {
		t.Errorf("Devices[/dev/sdi1] = %q, want FAULTED", got)
	}
	drives := Drives{DiskOf: map[string]string{
		"sda1": "sda", "sdb1": "sdb", "sdc1": "sdc",
		"sdi1": "sdi", "sdj1": "sdj",
	}}
	if got := z.DiskZFS("sdi", drives); got != rules.ZFSUnhealthy {
		t.Errorf("DiskZFS(sdi) = %v, want ZFSUnhealthy", got)
	}
	if got := z.DiskZFS("sdj", drives); got != rules.ZFSOnline {
		t.Errorf("DiskZFS(sdj) = %v, want ZFSOnline", got)
	}
}

func TestParseZpoolStatusDataErrors(t *testing.T) {
	in := strings.Join([]string{
		"  pool: hdd",
		" state: ONLINE",
		"config:",
		"",
		"\tNAME           STATE     READ WRITE CKSUM",
		"\thdd            ONLINE       0     0     0",
		"\t  /dev/sda1    ONLINE       0     0     0",
		"",
		"errors: 2 data errors, use '-v' for a list",
	}, "\n")
	z, err := ParseZpoolStatus([]byte(in))
	if err != nil {
		t.Fatalf("ParseZpoolStatus returned error: %v", err)
	}
	if !z.Pools[0].HasErrors {
		t.Errorf("Pools[0].HasErrors = false, want true")
	}
	if got, want := z.PoolsSummary(), (rules.Pools{Unhealthy: true}); got != want {
		t.Errorf("PoolsSummary() = %+v, want %+v", got, want)
	}
}

func TestParseZpoolStatusNoPools(t *testing.T) {
	z, err := ParseZpoolStatus(readTestdata(t, "zpool-status-none.txt"))
	if err != nil || len(z.Pools) != 0 || len(z.Devices) != 0 {
		t.Errorf("ParseZpoolStatus(no pools) = %+v, %v, want empty, nil", z, err)
	}
	if got := z.PoolsSummary(); got != (rules.Pools{}) {
		t.Errorf("PoolsSummary() = %+v, want all false", got)
	}
}

func TestParseZpoolStatusErrors(t *testing.T) {
	for _, in := range []string{
		"",
		"cannot open 'hdd': no such pool\n",
		"  pool: hdd\nconfig:\n",
	} {
		if z, err := ParseZpoolStatus([]byte(in)); err == nil {
			t.Errorf("ParseZpoolStatus(%q) = %+v, want error", in, z)
		}
	}
}

func TestParseZpoolStatusScanStates(t *testing.T) {
	tests := []struct {
		scan                   string
		scrubbing, resilvering bool
	}{
		{"scrub in progress since Thu Dec 10 00:00:01 2026", true, false},
		{"resilver in progress since Thu Dec 10 00:00:01 2026", false, true},
		{"scrub paused since Thu Dec 10 00:00:01 2026", false, false},
		{"scrub repaired 0B in 00:00:12 with 0 errors on Sun Dec  6 03:45:13 2026", false, false},
		{"resilvered 1.2T in 05:00:00 with 0 errors on Sun Dec  6 03:45:13 2026", false, false},
		{"none requested", false, false},
	}
	for _, tc := range tests {
		in := "  pool: hdd\n state: ONLINE\n  scan: " + tc.scan + "\nconfig:\n"
		z, err := ParseZpoolStatus([]byte(in))
		if err != nil {
			t.Errorf("ParseZpoolStatus(scan %q) returned error: %v", tc.scan, err)
			continue
		}
		if p := z.Pools[0]; p.Scrubbing != tc.scrubbing || p.Resilvering != tc.resilvering {
			t.Errorf("scan %q: scrubbing, resilvering = %v, %v, want %v, %v", tc.scan, p.Scrubbing, p.Resilvering, tc.scrubbing, tc.resilvering)
		}
	}
}

func TestDiskZFS(t *testing.T) {
	z, err := ParseZpoolStatus(readTestdata(t, "zpool-status-resilver.txt"))
	if err != nil {
		t.Fatal(err)
	}
	drives := Drives{DiskOf: map[string]string{
		"sda": "sda", "sda1": "sda",
		"sdc1": "sdc", "sdd1": "sdd", "sdg1": "sdg",
		"sdh1": "sdh", "sdi1": "sdi",
		"sdj":       "sdj",
		"nvme0n1p1": "nvme0n1",
	}}
	tests := map[string]rules.ZFSState{
		"":        rules.NotInPool,
		"sda":     rules.ZFSOnline,
		"sdc":     rules.ZFSOnline,
		"sdd":     rules.ZFSUnhealthy, // FAULTED
		"sdg":     rules.ZFSOnline,    // resilvering in
		"sdh":     rules.ZFSOnline,    // available spare
		"sdi":     rules.ZFSOnline,    // spare in use
		"sdj":     rules.ZFSUnhealthy, // unpooled while pool has unmatched GUID UNAVAIL
		"nvme0n1": rules.ZFSOnline,    // log device
		"sdb":     rules.ZFSUnhealthy, // removed drive shown only as GUID UNAVAIL
	}
	for disk, want := range tests {
		if got := z.DiskZFS(disk, drives); got != want {
			t.Errorf("DiskZFS(%q) = %v, want %v", disk, got, want)
		}
	}
}

func TestDiskZFSUnmatchedFault(t *testing.T) {
	t.Run("GUID UNAVAIL", func(t *testing.T) {
		in := strings.Join([]string{
			"  pool: hdd",
			" state: DEGRADED",
			"config:",
			"",
			"\tNAME                       STATE     READ WRITE CKSUM",
			"\thdd                        DEGRADED     0     0     0",
			"\t  mirror-0                 DEGRADED     0     0     0",
			"\t    /dev/sda1              ONLINE       0     0     0",
			"\t    1234567890123456789    UNAVAIL      0     0     0  was /dev/sdb1",
			"",
			"errors: No known data errors",
		}, "\n")
		z, err := ParseZpoolStatus([]byte(in))
		if err != nil {
			t.Fatalf("ParseZpoolStatus returned error: %v", err)
		}
		// sdb is still in lsblk, but its partition table vanished (no sdb1).
		drives := Drives{DiskOf: map[string]string{
			"sda": "sda", "sda1": "sda",
			"sdb": "sdb",
		}}
		if got := z.DiskZFS("sda", drives); got != rules.ZFSOnline {
			t.Errorf("DiskZFS(sda) = %v, want ZFSOnline", got)
		}
		if got := z.DiskZFS("sdb", drives); got != rules.ZFSUnhealthy {
			t.Errorf("DiskZFS(sdb) = %v, want ZFSUnhealthy", got)
		}
	})

	t.Run("unresolved by-partuuid UNAVAIL", func(t *testing.T) {
		in := strings.Join([]string{
			"  pool: hdd",
			" state: DEGRADED",
			"config:",
			"",
			"\tNAME                                                   STATE     READ WRITE CKSUM",
			"\thdd                                                    DEGRADED     0     0     0",
			"\t  mirror-0                                             DEGRADED     0     0     0",
			"\t    /dev/sda1                                          ONLINE       0     0     0",
			"\t    /dev/disk/by-partuuid/01234567-89ab-cdef-0123-4567 UNAVAIL      0     0     0",
			"",
			"errors: No known data errors",
		}, "\n")
		z, err := ParseZpoolStatus([]byte(in))
		if err != nil {
			t.Fatalf("ParseZpoolStatus returned error: %v", err)
		}
		drives := Drives{DiskOf: map[string]string{
			"sda": "sda", "sda1": "sda",
			"sdb": "sdb",
		}}
		if got := z.DiskZFS("sda", drives); got != rules.ZFSOnline {
			t.Errorf("DiskZFS(sda) = %v, want ZFSOnline", got)
		}
		if got := z.DiskZFS("sdb", drives); got != rules.ZFSUnhealthy {
			t.Errorf("DiskZFS(sdb) = %v, want ZFSUnhealthy", got)
		}
	})

	t.Run("healthy pool with unpooled drive", func(t *testing.T) {
		z, err := ParseZpoolStatus(readTestdata(t, "zpool-status-online.txt"))
		if err != nil {
			t.Fatalf("ParseZpoolStatus returned error: %v", err)
		}
		drives := Drives{DiskOf: map[string]string{
			"sda": "sda", "sda1": "sda",
			"sdb": "sdb", "sdb1": "sdb",
			"sdc": "sdc", "sdc1": "sdc",
			"sdd": "sdd", "sdd1": "sdd",
			"sdj": "sdj",
		}}
		if got := z.DiskZFS("sda", drives); got != rules.ZFSOnline {
			t.Errorf("DiskZFS(sda) = %v, want ZFSOnline", got)
		}
		if got := z.DiskZFS("sdj", drives); got != rules.NotInPool {
			t.Errorf("DiskZFS(sdj) = %v, want NotInPool", got)
		}
	})

	t.Run("matched fault does not taint unpooled drive", func(t *testing.T) {
		z := Zpool{Devices: map[string]string{
			"/dev/sda1": "ONLINE",
			"/dev/sdd1": "FAULTED",
		}}
		drives := Drives{DiskOf: map[string]string{
			"sda": "sda", "sda1": "sda",
			"sdd": "sdd", "sdd1": "sdd",
			"sdj": "sdj",
		}}
		if got := z.DiskZFS("sdd", drives); got != rules.ZFSUnhealthy {
			t.Errorf("DiskZFS(sdd) = %v, want ZFSUnhealthy", got)
		}
		if got := z.DiskZFS("sdj", drives); got != rules.NotInPool {
			t.Errorf("DiskZFS(sdj) = %v, want NotInPool", got)
		}
	})
}

func TestDiskZFSEmptyDisk(t *testing.T) {
	z := Zpool{
		Devices: map[string]string{
			"/dev/sda1":                  "ONLINE",
			"/dev/disk/by-partuuid/dead": "UNAVAIL",
		},
		UnmatchedUnhealthy: true,
	}
	drives := Drives{DiskOf: map[string]string{"sda1": "sda"}}
	if got := z.DiskZFS("", drives); got != rules.NotInPool {
		t.Errorf("DiskZFS(\"\") = %v, want NotInPool", got)
	}
}

func TestDiskZFSWorstPartitionWins(t *testing.T) {
	z := Zpool{Devices: map[string]string{"/dev/sda1": "ONLINE", "/dev/sda2": "DEGRADED"}}
	drives := Drives{DiskOf: map[string]string{"sda1": "sda", "sda2": "sda"}}
	if got := z.DiskZFS("sda", drives); got != rules.ZFSUnhealthy {
		t.Errorf("DiskZFS(sda) = %v, want unhealthy", got)
	}
}

func TestReadZpool(t *testing.T) {
	f := &fakeRunner{out: readTestdata(t, "zpool-status-scrub.txt")}
	z, err := ReadZpool(context.Background(), f.run)
	if err != nil || len(z.Pools) != 2 {
		t.Errorf("ReadZpool() = %+v, %v, want 2 pools", z, err)
	}
	if want := append([]string{"zpool"}, ZpoolArgs...); !slices.Equal(f.got, want) {
		t.Errorf("ReadZpool ran %q, want %q", f.got, want)
	}
	f = &fakeRunner{err: errors.New("exit status 1")}
	if _, err := ReadZpool(context.Background(), f.run); err == nil || !strings.Contains(err.Error(), "running zpool status") {
		t.Errorf("ReadZpool with a failing zpool: error = %v", err)
	}
}
