package sources

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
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
	for _, in := range []string{
		"lsblk: unknown column",
		"{}",
		`{"blockdevices": null}`,
	} {
		if _, err := ParseLsblk([]byte(in)); err == nil {
			t.Errorf("ParseLsblk(%q) returned no error", in)
		}
	}
	d, err := ParseLsblk([]byte(`{"blockdevices": []}`))
	if err != nil {
		t.Fatalf("ParseLsblk(empty list) returned error: %v", err)
	}
	if len(d.BySerial) != 0 || len(d.DiskOf) != 0 {
		t.Errorf("ParseLsblk(empty list) = %+v, want empty maps", d)
	}
}

func TestParseLsblkEdgeCases(t *testing.T) {
	d, err := ParseLsblk([]byte(`{"blockdevices": [
		{"name": "sda", "pkname": null, "type": "disk", "serial": "UNIQUE1"},
		{"name": "sda1", "pkname": "sda", "type": "part", "serial": "PART_SER"},
		{"name": "sr0", "pkname": null, "type": "rom", "serial": "ROM_SER"},
		{"name": "sdb", "pkname": null, "type": "disk", "serial": "   "},
		{"name": "nvme0n1", "pkname": null, "type": "disk", "serial": "DUP_SER"},
		{"name": "nvme0n2", "pkname": null, "type": "disk", "serial": "DUP_SER"},
		{"name": "nvme0n3", "pkname": null, "type": "disk", "serial": "DUP_SER"},
		{"name": "loop0", "pkname": null, "type": "loop", "serial": null},
		{"name": "loop0p1", "pkname": "loop0", "type": "part", "serial": null}
	]}`))
	if err != nil {
		t.Fatalf("ParseLsblk returned error: %v", err)
	}
	if len(d.BySerial) != 1 || d.BySerial["UNIQUE1"] != "sda" {
		t.Errorf("BySerial = %v, want map[UNIQUE1:sda]", d.BySerial)
	}
	for _, name := range []string{"sr0", "loop0", "loop0p1"} {
		if got, ok := d.DiskOf[name]; ok {
			t.Errorf("DiskOf[%q] = %q, want absent", name, got)
		}
	}
	if got := d.DiskOf["sda1"]; got != "sda" {
		t.Errorf("DiskOf[sda1] = %q, want sda", got)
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
		t.Errorf("ReadDrives with a failing lsblk: error = %v, want one mentioning %q", err, "running lsblk")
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
		`{"smartctl": {"messages": [{"string": "Device is in SLEEP mode, exit(2)"}]}}`,
	} {
		if got, err := ParseSmartctl([]byte(in)); err == nil {
			t.Errorf("ParseSmartctl(%q) = %+v, want error", in, got)
		}
	}
	for _, mode := range []string{"STANDBY", "STANDBY_Y", "STANDBY_Z"} {
		in := `{"smartctl": {"messages": [{"string": "Device is in ` + mode + ` mode, exit(2)"}]}}`
		got, err := ParseSmartctl([]byte(in))
		if err != nil || !got.Asleep {
			t.Errorf("ParseSmartctl(%s) = %+v, %v, want asleep", mode, got, err)
		}
	}
	got, err := ParseSmartctl([]byte(`{"temperature": {"current": 0}}`))
	if err != nil || got != (Temp{Celsius: 0}) {
		t.Errorf("ParseSmartctl(0 °C) = %+v, %v, want 0 °C", got, err)
	}
}

func TestReadTemp(t *testing.T) {
	exit2 := errors.New("exit status 2")
	tests := []struct {
		name      string
		out       string
		err       error
		want      Temp
		wantErr   string
		forbidErr string
	}{
		{"healthy", "smartctl-sata.json", nil, Temp{Celsius: 37}, "", ""},
		{"standby exits 2 but is fine", "smartctl-standby.json", exit2, Temp{Asleep: true}, "", ""},
		{"non-zero exit with a temperature is fine", "smartctl-sata.json", errors.New("exit status 64"), Temp{Celsius: 37}, "", ""},
		{"failure with output", "smartctl-unsupported.json", errors.New("exit status 1"), Temp{}, "running smartctl on sda: exit status 1", ""},
		{"failure with empty output", "", errors.New("exit status 1"), Temp{}, "running smartctl on sda: exit status 1", "parsing smartctl output"},
		{"no temperature, exit 0", "smartctl-unsupported.json", nil, Temp{}, "smartctl on sda: smartctl reported no temperature", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var out []byte
			if tc.out != "" {
				out = readTestdata(t, tc.out)
			}
			f := &fakeRunner{out: out, err: tc.err}
			got, err := ReadTemp(context.Background(), f.run, "sda")
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("ReadTemp error = %v, want one mentioning %q", err, tc.wantErr)
				}
				if tc.forbidErr != "" && err != nil && strings.Contains(err.Error(), tc.forbidErr) {
					t.Errorf("ReadTemp error = %v, must not mention %q", err, tc.forbidErr)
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

func TestHelperProcess(_ *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}
	idx := slices.Index(os.Args, "--")
	if idx < 0 || idx+1 >= len(os.Args) {
		fmt.Fprintln(os.Stderr, "missing helper mode")
		os.Exit(2)
	}
	switch os.Args[idx+1] {
	case "stdout":
		fmt.Fprint(os.Stdout, "hello stdout\n")
		os.Exit(0)
	case "fail-stderr":
		fmt.Fprint(os.Stdout, "partial output")
		fmt.Fprint(os.Stderr, "  line one\n\tline two  \n")
		os.Exit(2)
	case "fail-long-stderr":
		fmt.Fprint(os.Stderr, strings.Repeat("x", maxStderrBytes+50))
		os.Exit(1)
	case "fail-no-stderr":
		os.Exit(3)
	case "hang":
		time.Sleep(10 * time.Second)
		os.Exit(0)
	default:
		fmt.Fprintf(os.Stderr, "unknown helper mode: %s\n", os.Args[idx+1])
		os.Exit(2)
	}
}

func TestExec(t *testing.T) {
	t.Setenv("GO_WANT_HELPER_PROCESS", "1")
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	runHelper := func(ctx context.Context, mode string) ([]byte, error) {
		return Exec(ctx, exe, "-test.run=^TestHelperProcess$", "--", mode)
	}

	t.Run("captures stdout on success", func(t *testing.T) {
		out, err := runHelper(context.Background(), "stdout")
		if err != nil {
			t.Fatalf("Exec(stdout) returned error: %v", err)
		}
		if string(out) != "hello stdout\n" {
			t.Errorf("Exec(stdout) = %q, want %q", out, "hello stdout\n")
		}
	})

	t.Run("preserves stdout and includes collapsed stderr on failure", func(t *testing.T) {
		out, err := runHelper(context.Background(), "fail-stderr")
		if string(out) != "partial output" {
			t.Errorf("Exec(fail-stderr) stdout = %q, want %q", out, "partial output")
		}
		if err == nil {
			t.Fatal("Exec(fail-stderr) returned no error")
		}
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 2 {
			t.Errorf("Exec(fail-stderr) error = %v, want *exec.ExitError with code 2", err)
		}
		if !strings.Contains(err.Error(), "line one line two") || strings.Contains(err.Error(), "\n") {
			t.Errorf("Exec(fail-stderr) error = %q, want single line containing %q", err.Error(), "line one line two")
		}
	})

	t.Run("truncates long stderr", func(t *testing.T) {
		_, err := runHelper(context.Background(), "fail-long-stderr")
		if err == nil {
			t.Fatal("Exec(fail-long-stderr) returned no error")
		}
		if !strings.HasSuffix(err.Error(), "...") || len(err.Error()) >= maxStderrBytes+50 {
			t.Errorf("Exec(fail-long-stderr) error = %q (len %d), want truncated with ...", err.Error(), len(err.Error()))
		}
	})

	t.Run("non-zero exit without stderr", func(t *testing.T) {
		_, err := runHelper(context.Background(), "fail-no-stderr")
		if err == nil {
			t.Fatal("Exec(fail-no-stderr) returned no error")
		}
		if err.Error() != "exit status 3" {
			t.Errorf("Exec(fail-no-stderr) error = %q, want %q", err.Error(), "exit status 3")
		}
	})

	t.Run("respects context timeout", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		_, err := runHelper(ctx, "hang")
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Exec(hang) error = %v, want context.DeadlineExceeded", err)
		}
	})
}

func TestSummarizeStderrUTF8(t *testing.T) {
	in := "a" + strings.Repeat("é", maxStderrBytes)
	got := summarizeStderr([]byte(in))
	if !utf8.ValidString(got) {
		t.Errorf("summarizeStderr produced invalid UTF-8: %q", got)
	}
	if !strings.HasSuffix(got, "...") || len(got) > maxStderrBytes+3 {
		t.Errorf("summarizeStderr = %q (len %d), want truncated to <= %d bytes", got, len(got), maxStderrBytes+3)
	}
}
