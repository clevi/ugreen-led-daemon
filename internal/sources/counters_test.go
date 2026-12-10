package sources

import (
	"os"
	"strings"
	"testing"
	"testing/fstest"
)

func TestParseDiskstats(t *testing.T) {
	f, err := os.Open("testdata/diskstats")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	got, err := ParseDiskstats(f)
	if err != nil {
		t.Fatalf("ParseDiskstats returned error: %v", err)
	}
	want := map[string]uint64{
		"loop0":     41,
		"nvme0n1":   8231 + 99120,
		"nvme0n1p1": 112 + 2,
		"sda":       214907 + 98213,
		"sda1":      214512 + 98213,
		"sdb":       213885 + 98207,
		"sdb1":      213490 + 98207,
		"sdc":       4321,
	}
	if len(got) != len(want) {
		t.Errorf("ParseDiskstats found %d devices, want %d", len(got), len(want))
	}
	for name, w := range want {
		if got[name] != w {
			t.Errorf("ParseDiskstats()[%q] = %d, want %d", name, got[name], w)
		}
	}
}

func TestParseDiskstatsErrors(t *testing.T) {
	for _, in := range []string{
		"8 0 sda 1 2 3\n",
		"8 0 sda x 0 0 0 1 0 0 0 0 0 0\n",
		"8 0 sda 1 0 0 0 -1 0 0 0 0 0 0\n",
	} {
		if _, err := ParseDiskstats(strings.NewReader(in)); err == nil {
			t.Errorf("ParseDiskstats(%q) returned no error", in)
		}
	}
	if got, err := ParseDiskstats(strings.NewReader("\n")); err != nil || len(got) != 0 {
		t.Errorf("ParseDiskstats(blank) = %v, %v, want empty, nil", got, err)
	}
}

func TestReadDiskstats(t *testing.T) {
	proc := fstest.MapFS{"diskstats": {Data: []byte("8 0 sda 5 0 0 0 7 0 0 0 0 0 0\n")}}
	got, err := ReadDiskstats(proc)
	if err != nil || got["sda"] != 12 {
		t.Errorf("ReadDiskstats() = %v, %v, want sda=12", got, err)
	}
	if _, err := ReadDiskstats(fstest.MapFS{}); err == nil {
		t.Error("ReadDiskstats(empty fs) returned no error")
	}
}

func TestBusy(t *testing.T) {
	prev := DiskIO{"sda": 10, "sdb": 20}
	cur := DiskIO{"sda": 11, "sdb": 20, "sdc": 5}
	tests := map[string]bool{"sda": true, "sdb": false, "sdc": false, "sdd": false}
	for disk, want := range tests {
		if got := Busy(prev, cur, disk); got != want {
			t.Errorf("Busy(%q) = %v, want %v", disk, got, want)
		}
	}
}

func TestReadLink(t *testing.T) {
	net := fstest.MapFS{
		"enp4s0/operstate":               {Data: []byte("up\n")},
		"enp4s0/statistics/rx_packets":   {Data: []byte("1000\n")},
		"enp4s0/statistics/tx_packets":   {Data: []byte("234\n")},
		"enp9s0/operstate":               {Data: []byte("down\n")},
		"enp9s0/statistics/rx_packets":   {Data: []byte("0\n")},
		"enp9s0/statistics/tx_packets":   {Data: []byte("0\n")},
		"bad0/operstate":                 {Data: []byte("up\n")},
		"bad0/statistics/rx_packets":     {Data: []byte("lots\n")},
		"bad0/statistics/tx_packets":     {Data: []byte("0\n")},
		"nostats0/operstate":             {Data: []byte("unknown\n")},
		"nostats0/statistics/rx_packets": {Data: []byte("1\n")},
	}
	tests := []struct {
		iface   string
		want    Link
		wantErr bool
	}{
		{"enp4s0", Link{Up: true, Packets: 1234}, false},
		{"enp9s0", Link{Up: false, Packets: 0}, false},
		{"bad0", Link{}, true},
		{"nostats0", Link{}, true},
		{"missing0", Link{}, true},
	}
	for _, tc := range tests {
		got, err := ReadLink(net, tc.iface)
		if (err != nil) != tc.wantErr || got != tc.want {
			t.Errorf("ReadLink(%q) = %+v, %v, want %+v, error %v", tc.iface, got, err, tc.want, tc.wantErr)
		}
	}
	if !InterfaceExists(net, "enp4s0") || InterfaceExists(net, "missing0") {
		t.Error("InterfaceExists is wrong for enp4s0 or missing0")
	}
}
