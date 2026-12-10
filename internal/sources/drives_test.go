package sources

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// fakeRunner returns out and err for any command, and records the command.
type fakeRunner struct {
	out []byte
	err error
	got []string
}

func (f *fakeRunner) run(_ context.Context, name string, args ...string) ([]byte, error) {
	f.got = append([]string{name}, args...)
	return f.out, f.err
}

func TestParseLsblk(t *testing.T) {
	d, err := ParseLsblk(readTestdata(t, "lsblk.json"))
	if err != nil {
		t.Fatalf("ParseLsblk returned error: %v", err)
	}
	wantSerial := map[string]string{
		"ZR5ABC01":        "sda",
		"ZR5ABC02":        "sdb",
		"ZR5ABC03":        "sdc",
		"ZR5ABC04":        "sdd",
		"2219E5A1B2C3":    "sde",
		"0x1a2b3c4d":      "mmcblk0",
		"S6S2NS0T123456A": "nvme0n1",
	}
	if len(d.BySerial) != len(wantSerial) {
		t.Errorf("BySerial has %d entries, want %d: %v", len(d.BySerial), len(wantSerial), d.BySerial)
	}
	for serial, want := range wantSerial {
		if got := d.BySerial[serial]; got != want {
			t.Errorf("BySerial[%q] = %q, want %q", serial, got, want)
		}
	}
	wantDisk := map[string]string{
		"sda":       "sda",
		"sda1":      "sda",
		"sdc1":      "sdc",
		"sde3":      "sde",
		"nvme0n1p1": "nvme0n1",
		"md127":     "nvme0n1",
		"zd0":       "zd0",
	}
	for name, want := range wantDisk {
		if got := d.DiskOf[name]; got != want {
			t.Errorf("DiskOf[%q] = %q, want %q", name, got, want)
		}
	}
}

func TestParseLsblkLoop(t *testing.T) {
	d, err := ParseLsblk([]byte(`{"blockdevices": [
		{"name": "a", "pkname": "b", "type": "part"},
		{"name": "b", "pkname": "a", "type": "part"}]}`))
	if err != nil {
		t.Fatalf("ParseLsblk returned error: %v", err)
	}
	if len(d.DiskOf) != 0 {
		t.Errorf("DiskOf = %v, want empty", d.DiskOf)
	}
}

func TestParseLsblkErrors(t *testing.T) {
	if _, err := ParseLsblk([]byte("lsblk: unknown column")); err == nil {
		t.Error("ParseLsblk(not JSON) returned no error")
	}
}

func TestReadDrives(t *testing.T) {
	f := &fakeRunner{out: readTestdata(t, "lsblk.json")}
	d, err := ReadDrives(context.Background(), f.run)
	if err != nil || d.BySerial["ZR5ABC01"] != "sda" {
		t.Errorf("ReadDrives() = %v, %v, want sda for ZR5ABC01", d.BySerial, err)
	}
	if want := append([]string{"lsblk"}, LsblkArgs...); !slices.Equal(f.got, want) {
		t.Errorf("ReadDrives ran %q, want %q", f.got, want)
	}
	f = &fakeRunner{err: errors.New("exit status 1")}
	if _, err := ReadDrives(context.Background(), f.run); err == nil || !strings.Contains(err.Error(), "running lsblk") {
		t.Errorf("ReadDrives with a failing lsblk: error = %v", err)
	}
}

func TestParseSmartctl(t *testing.T) {
	tests := []struct {
		file    string
		want    Temp
		wantErr string
	}{
		{"smartctl-sata.json", Temp{Celsius: 37}, ""},
		{"smartctl-nvme.json", Temp{Celsius: 41}, ""},
		{"smartctl-standby.json", Temp{Asleep: true}, ""},
		{"smartctl-unsupported.json", Temp{}, "Unknown USB bridge"},
	}
	for _, tc := range tests {
		got, err := ParseSmartctl(readTestdata(t, tc.file))
		if tc.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("ParseSmartctl(%s) error = %v, want one mentioning %q", tc.file, err, tc.wantErr)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("ParseSmartctl(%s) = %+v, %v, want %+v, nil", tc.file, got, err, tc.want)
		}
	}
}

func TestParseSmartctlEdgeCases(t *testing.T) {
	for _, in := range []string{
		"",
		"{}",
		`{"temperature": {}}`,
		`{"smartctl": {"messages": [{"string": "Device is a toaster"}]}}`,
	} {
		if got, err := ParseSmartctl([]byte(in)); err == nil {
			t.Errorf("ParseSmartctl(%q) = %+v, want error", in, got)
		}
	}
	got, err := ParseSmartctl([]byte(`{"smartctl": {"messages": [{"string": "Device is in SLEEP mode, exit(2)"}]}}`))
	if err != nil || !got.Asleep {
		t.Errorf("ParseSmartctl(SLEEP) = %+v, %v, want asleep", got, err)
	}
	got, err = ParseSmartctl([]byte(`{"temperature": {"current": 0}}`))
	if err != nil || got != (Temp{Celsius: 0}) {
		t.Errorf("ParseSmartctl(0 °C) = %+v, %v, want 0 °C", got, err)
	}
}

func TestReadTemp(t *testing.T) {
	exit2 := errors.New("exit status 2")
	tests := []struct {
		name    string
		out     string
		err     error
		want    Temp
		wantErr string
	}{
		{"healthy", "smartctl-sata.json", nil, Temp{Celsius: 37}, ""},
		{"standby exits 2 but is fine", "smartctl-standby.json", exit2, Temp{Asleep: true}, ""},
		{"non-zero exit with a temperature is fine", "smartctl-sata.json", errors.New("exit status 64"), Temp{Celsius: 37}, ""},
		{"failure with output", "smartctl-unsupported.json", errors.New("exit status 1"), Temp{}, "running smartctl on sda: exit status 1"},
		{"no temperature, exit 0", "smartctl-unsupported.json", nil, Temp{}, "smartctl on sda: smartctl reported no temperature"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeRunner{out: readTestdata(t, tc.out), err: tc.err}
			got, err := ReadTemp(context.Background(), f.run, "sda")
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("ReadTemp error = %v, want one mentioning %q", err, tc.wantErr)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Errorf("ReadTemp() = %+v, %v, want %+v, nil", got, err, tc.want)
			}
			if want := append([]string{"smartctl"}, SmartctlArgs("sda")...); !slices.Equal(f.got, want) {
				t.Errorf("ReadTemp ran %q, want %q", f.got, want)
			}
		})
	}
}
