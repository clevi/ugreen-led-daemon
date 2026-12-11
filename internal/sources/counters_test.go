package sources

import (
	"errors"
	"io/fs"
	"maps"
	"math"
	"os"
	"strings"
	"testing"
	"testing/fstest"
)

type errFS struct {
	err error
}

func (e errFS) Open(name string) (fs.File, error) {
	return nil, &fs.PathError{Op: "open", Path: name, Err: e.err}
}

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
	want := DiskIO{
		"loop0":     41,
		"nvme0n1":   8231 + 99120,
		"nvme0n1p1": 112 + 2,
		"sda":       214907 + 98213,
		"sda1":      214512 + 98213,
		"sdb":       213885 + 98207,
		"sdb1":      213490 + 98207,
		"sdc":       4321,
	}
	if !maps.Equal(got, want) {
		t.Errorf("ParseDiskstats() = %v, want %v", got, want)
	}

	// Exactly 8 fields: major minor name reads merged sectors ms writes.
	got8, err := ParseDiskstats(strings.NewReader("8 1 sda1 10 0 0 0 25\n"))
	if err != nil {
		t.Fatalf("ParseDiskstats(8 fields) returned error: %v", err)
	}
	want8 := DiskIO{"sda1": 35}
	if !maps.Equal(got8, want8) {
		t.Errorf("ParseDiskstats(8 fields) = %v, want %v", got8, want8)
	}
}

func TestParseDiskstatsErrors(t *testing.T) {
	for _, in := range []string{
		"8 0 sda 1 2 3\n",
		"8 1 sda1 1 0 0 0\n",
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
	tests := []struct {
		name string
		prev DiskIO
		cur  DiskIO
		disk string
		want bool
	}{
		{
			name: "increased",
			prev: DiskIO{"sda": 10, "sdb": 20},
			cur:  DiskIO{"sda": 11, "sdb": 20, "sdc": 5},
			disk: "sda",
			want: true,
		},
		{
			name: "unchanged",
			prev: DiskIO{"sda": 10, "sdb": 20},
			cur:  DiskIO{"sda": 11, "sdb": 20, "sdc": 5},
			disk: "sdb",
			want: false,
		},
		{
			name: "newly added",
			prev: DiskIO{"sda": 10, "sdb": 20},
			cur:  DiskIO{"sda": 11, "sdb": 20, "sdc": 5},
			disk: "sdc",
			want: false,
		},
		{
			name: "absent from both",
			prev: DiskIO{"sda": 10, "sdb": 20},
			cur:  DiskIO{"sda": 11, "sdb": 20, "sdc": 5},
			disk: "sdd",
			want: false,
		},
		{
			name: "hot-removed",
			prev: DiskIO{"sda": 10, "sde": 42},
			cur:  DiskIO{"sda": 10},
			disk: "sde",
			want: false,
		},
		{
			name: "nil prev",
			prev: nil,
			cur:  DiskIO{"sda": 10},
			disk: "sda",
			want: false,
		},
		{
			name: "nil cur",
			prev: DiskIO{"sda": 10},
			cur:  nil,
			disk: "sda",
			want: false,
		},
		{
			name: "both nil",
			prev: nil,
			cur:  nil,
			disk: "sda",
			want: false,
		},
		{
			name: "uint64 wraparound",
			prev: DiskIO{"sda": math.MaxUint64},
			cur:  DiskIO{"sda": 5},
			disk: "sda",
			want: true,
		},
	}
	for _, tc := range tests {
		if got := Busy(tc.prev, tc.cur, tc.disk); got != tc.want {
			t.Errorf("Busy(%s, %q) = %v, want %v", tc.name, tc.disk, got, tc.want)
		}
	}
}

func TestReadLink(t *testing.T) {
	net := fstest.MapFS{
		"enp4s0/operstate":                    {Data: []byte("up\n")},
		"enp4s0/statistics/rx_packets":        {Data: []byte("1000\n")},
		"enp4s0/statistics/tx_packets":        {Data: []byte("234\n")},
		"enp4s0/master/operstate":             {Data: []byte("up\n")},
		"enp4s0/master/statistics/rx_packets": {Data: []byte("10\n")},
		"enp4s0/master/statistics/tx_packets": {Data: []byte("20\n")},
		"enp9s0/operstate":                    {Data: []byte("down\n")},
		"enp9s0/statistics/rx_packets":        {Data: []byte("0\n")},
		"enp9s0/statistics/tx_packets":        {Data: []byte("0\n")},
		"unk0/operstate":                      {Data: []byte("unknown\n")},
		"unk0/statistics/rx_packets":          {Data: []byte("50\n")},
		"unk0/statistics/tx_packets":          {Data: []byte("25\n")},
		"bad0/operstate":                      {Data: []byte("up\n")},
		"bad0/statistics/rx_packets":          {Data: []byte("lots\n")},
		"bad0/statistics/tx_packets":          {Data: []byte("0\n")},
		"nostats0/operstate":                  {Data: []byte("unknown\n")},
		"nostats0/statistics/rx_packets":      {Data: []byte("1\n")},
		"operstate":                           {Data: []byte("up\n")},
		"statistics/rx_packets":               {Data: []byte("1\n")},
		"statistics/tx_packets":               {Data: []byte("2\n")},
	}
	tests := []struct {
		iface   string
		want    Link
		wantErr bool
	}{
		{"enp4s0", Link{Up: true, Packets: 1234}, false},
		{"enp9s0", Link{Up: false, Packets: 0}, false},
		{"unk0", Link{Up: false, Packets: 75}, false},
		{"missing0", Link{Up: false}, false},
		{"bad0", Link{}, true},
		{"nostats0", Link{}, true},
		{"", Link{}, true},
		{".", Link{}, true},
		{"..", Link{}, true},
		{"foo/../enp4s0", Link{}, true},
		{"enp4s0/master", Link{}, true},
		{`enp4s0\operstate`, Link{}, true},
	}
	for _, tc := range tests {
		got, err := ReadLink(net, tc.iface)
		if (err != nil) != tc.wantErr || got != tc.want {
			t.Errorf("ReadLink(%q) = %+v, %v, want %+v, error %v", tc.iface, got, err, tc.want, tc.wantErr)
		}
	}

	if got, err := ReadLink(errFS{err: fs.ErrPermission}, "enp4s0"); !errors.Is(err, fs.ErrPermission) || got != (Link{}) {
		t.Errorf("ReadLink(permission denied) = %+v, %v, want %+v, %v", got, err, Link{}, fs.ErrPermission)
	}

	existsTests := []struct {
		iface string
		want  bool
	}{
		{"enp4s0", true},
		{"unk0", true},
		{"missing0", false},
		{"", false},
		{".", false},
		{"..", false},
		{"foo/../enp4s0", false},
		{"enp4s0/master", false},
		{`enp4s0\operstate`, false},
	}
	for _, tc := range existsTests {
		if got := InterfaceExists(net, tc.iface); got != tc.want {
			t.Errorf("InterfaceExists(%q) = %v, want %v", tc.iface, got, tc.want)
		}
	}
}
