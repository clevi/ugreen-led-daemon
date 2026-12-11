package leds

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/clevi/ugreen-led-daemon/internal/config"
	"github.com/clevi/ugreen-led-daemon/internal/rules"
)

const helperEnv = "GO_WANT_LEDS_HELPER_PROCESS"

var green = rules.Color{G: 255}

func testCLI() (*CLI, *[][]string) {
	var calls [][]string
	c := NewCLI("/mnt/hdd/tools/ugreen_leds_cli",
		config.Period{On: 500 * time.Millisecond, Off: 250 * time.Millisecond},
		config.Period{On: 2 * time.Second, Off: 1500 * time.Millisecond})
	c.run = func(_ context.Context, path string, args []string) error {
		calls = append(calls, append([]string{path}, args...))
		return nil
	}
	return c, &calls
}

func TestCLIArgs(t *testing.T) {
	c, _ := testCLI()
	tests := []struct {
		led  LED
		look rules.Look
		want []string
	}{
		{Disk(1), rules.Look{}, []string{"disk1", "-off"}},
		{Disk(1), rules.Look{Color: green, Brightness: 0}, []string{"disk1", "-off"}},
		{Disk(1), rules.Look{Color: rules.Off, Brightness: 128}, []string{"disk1", "-off"}},
		{Disk(2), rules.Look{Color: green, Effect: rules.Solid, Brightness: 128}, []string{"disk2", "-on", "-color", "0", "255", "0", "-brightness", "128"}},
		{Netdev, rules.Look{Color: rules.Color{R: 255}, Effect: rules.Blink, Brightness: 16}, []string{"netdev", "-on", "-color", "255", "0", "0", "-brightness", "16", "-blink", "500", "250"}},
		{Power, rules.Look{Color: rules.Color{R: 255, G: 255, B: 255}, Effect: rules.Breath, Brightness: 255}, []string{"power", "-on", "-color", "255", "255", "255", "-brightness", "255", "-breath", "2000", "1500"}},
		{Disk(8), rules.Look{Color: rules.Color{R: 1, G: 2, B: 3}, Effect: rules.Solid, Brightness: 1}, []string{"disk8", "-on", "-color", "1", "2", "3", "-brightness", "1"}},
	}
	for _, tc := range tests {
		if got := c.Args(tc.led, tc.look); !slices.Equal(got, tc.want) {
			t.Errorf("Args(%s, %v) = %q, want %q", tc.led, tc.look, got, tc.want)
		}
	}
}

func TestCLIWrite(t *testing.T) {
	c, calls := testCLI()
	if err := c.Write(context.Background(), Power, rules.Look{}); err != nil {
		t.Fatalf("Write returned error: %v", err)
	}
	want := [][]string{{"/mnt/hdd/tools/ugreen_leds_cli", "power", "-off"}}
	if !slices.EqualFunc(*calls, want, slices.Equal) {
		t.Errorf("Write ran %q, want %q", *calls, want)
	}

	c.run = func(context.Context, string, []string) error { return errors.New("exit status 1: i2c error") }
	err := c.Write(context.Background(), Disk(3), rules.Look{})
	if err == nil || err.Error() != "ugreen_leds_cli disk3: exit status 1: i2c error" {
		t.Errorf("Write with a failing CLI: error = %v", err)
	}

	// Repeated failures for different looks on the same LED must produce
	// identical error text so the daemon's log summarizer collapses them.
	errOff := c.Write(context.Background(), Disk(1), rules.Look{})
	errOn := c.Write(context.Background(), Disk(1), rules.Look{Color: green, Effect: rules.Blink, Brightness: 128})
	if errOff == nil || errOn == nil {
		t.Fatalf("Write errors = %v, %v, want non-nil", errOff, errOn)
	}
	if errOff.Error() != errOn.Error() {
		t.Errorf("different looks produced different errors:\n off: %q\n  on: %q", errOff, errOn)
	}
}

// TestHelperProcess is not a real test; TestExecCLI re-execs the test binary
// with helperEnv set to exercise execCLI without real hardware.
func TestHelperProcess(t *testing.T) {
	if os.Getenv(helperEnv) != "1" {
		return
	}
	idx := slices.Index(os.Args, "--")
	if idx < 0 || idx+1 >= len(os.Args) {
		fmt.Fprintln(os.Stderr, "missing helper mode")
		os.Exit(2)
	}
	if got := os.Getenv("UGREEN_LEDS_WRITE_PROTOCOL"); got != "smbus-block" {
		fmt.Fprintf(os.Stderr, "UGREEN_LEDS_WRITE_PROTOCOL=%q, want smbus-block\n", got)
		os.Exit(2)
	}
	switch os.Args[idx+1] {
	case "ok":
		fmt.Fprintln(os.Stdout, "ok stdout noise")
		fmt.Fprintln(os.Stderr, "ok stderr noise")
		os.Exit(0)
	case "fail-multiline":
		fmt.Fprint(os.Stdout, "  first line\n\tsecond   line\n")
		fmt.Fprint(os.Stderr, "third line\n")
		os.Exit(1)
	case "fail-long":
		fmt.Fprint(os.Stderr, strings.Repeat("x", 300))
		os.Exit(1)
	case "fail-empty":
		os.Exit(1)
	default:
		fmt.Fprintf(os.Stderr, "unknown helper mode %q\n", os.Args[idx+1])
		os.Exit(2)
	}
}

func TestExecCLI(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	helperArgs := func(mode string) []string {
		return []string{"-test.run=^TestHelperProcess$", "--", mode}
	}

	t.Run("success drops output and sets write protocol env", func(t *testing.T) {
		t.Setenv(helperEnv, "1")
		t.Setenv("UGREEN_LEDS_WRITE_PROTOCOL", "wrong")
		if err := execCLI(context.Background(), exe, helperArgs("ok")); err != nil {
			t.Fatalf("execCLI(ok) returned error: %v", err)
		}
	})

	t.Run("failure collapses multiline output to one line", func(t *testing.T) {
		t.Setenv(helperEnv, "1")
		err := execCLI(context.Background(), exe, helperArgs("fail-multiline"))
		if err == nil {
			t.Fatal("execCLI(fail-multiline) returned nil error")
		}
		msg := err.Error()
		if strings.Contains(msg, "\n") {
			t.Errorf("error contains newline: %q", msg)
		}
		if !strings.Contains(msg, "first line second line third line") {
			t.Errorf("error = %q, want collapsed output", msg)
		}
	})

	t.Run("failure truncates output over 200 bytes", func(t *testing.T) {
		t.Setenv(helperEnv, "1")
		err := execCLI(context.Background(), exe, helperArgs("fail-long"))
		if err == nil {
			t.Fatal("execCLI(fail-long) returned nil error")
		}
		msg := err.Error()
		wantTrunc := strings.Repeat("x", maxOutputBytes-len("...")) + "..."
		if !strings.HasSuffix(msg, ": "+wantTrunc) {
			t.Errorf("error = %q, want suffix %q", msg, ": "+wantTrunc)
		}
	})

	t.Run("failure without output omits trailing colon", func(t *testing.T) {
		t.Setenv(helperEnv, "1")
		err := execCLI(context.Background(), exe, helperArgs("fail-empty"))
		if err == nil {
			t.Fatal("execCLI(fail-empty) returned nil error")
		}
		if strings.HasSuffix(err.Error(), ": ") {
			t.Errorf("error = %q has empty output suffix", err)
		}
	})

	t.Run("struct literal falls back to execCLI without panicking", func(t *testing.T) {
		c := &CLI{Path: filepath.Join(t.TempDir(), "missing-ugreen-leds-cli")}
		err := c.Write(context.Background(), Disk(1), rules.Look{})
		if err == nil {
			t.Fatal("Write with missing binary returned nil error")
		}
		if !strings.HasPrefix(err.Error(), "ugreen_leds_cli disk1: ") {
			t.Errorf("Write error = %q, want prefix %q", err, "ugreen_leds_cli disk1: ")
		}
	})
}

func TestFormatOutput(t *testing.T) {
	exact := strings.Repeat("a", maxOutputBytes)
	if got := formatOutput([]byte(exact)); got != exact {
		t.Errorf("formatOutput(200 bytes) len = %d, want unchanged %d", len(got), len(exact))
	}
	// Multi-byte UTF-8 rune straddling the cut point must not be split.
	utf8In := strings.Repeat("a", maxOutputBytes-4) + "é" + "bbbb"
	got := formatOutput([]byte(utf8In))
	if !utf8.ValidString(got) || len(got) > maxOutputBytes || !strings.HasSuffix(got, "...") {
		t.Errorf("formatOutput(utf8) = %q (len %d, valid %v), want valid <= %d ending in ...", got, len(got), utf8.ValidString(got), maxOutputBytes)
	}
}

func TestFake(t *testing.T) {
	var f Fake
	ctx := context.Background()
	look := rules.Look{Color: green, Brightness: 128}
	if err := f.Write(ctx, Disk(1), look); err != nil {
		t.Fatal(err)
	}
	if err := f.Write(ctx, Power, rules.Look{}); err != nil {
		t.Fatal(err)
	}
	if got, ok := f.Look(Disk(1)); !ok || got != look {
		t.Errorf("Look(disk1) = %v, %v, want %v, true", got, ok, look)
	}
	if _, ok := f.Look(Netdev); ok {
		t.Error("Look(netdev) ok = true for an LED never written")
	}
	if got, want := f.LEDs(), []LED{Disk(1), Power}; !slices.Equal(got, want) {
		t.Errorf("LEDs() = %v, want %v", got, want)
	}
	f.SetErr(errors.New("broken"))
	if err := f.Write(ctx, Netdev, look); err == nil {
		t.Error("Write with SetErr returned no error")
	}
	f.SetErr(nil)
	f.Err = errors.New("broken again")
	if err := f.Write(ctx, Netdev, look); err == nil {
		t.Error("Write with Err set returned no error")
	}
	if f.Writes() != 2 {
		t.Errorf("Writes() = %d, want 2", f.Writes())
	}
}

func TestFakeConcurrent(t *testing.T) {
	var f Fake
	ctx := context.Background()
	look := rules.Look{Color: green, Brightness: 128}
	boom := errors.New("broken")

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(bay int) {
			defer wg.Done()
			led := Disk(bay + 1)
			for j := range 20 {
				if j%5 == 0 {
					f.SetErr(boom)
				} else {
					f.SetErr(nil)
				}
				_ = f.Write(ctx, led, look)
				_, _ = f.Look(led)
				_ = f.Writes()
				_ = f.LEDs()
			}
		}(i)
	}
	wg.Wait()
}

func TestPrinter(t *testing.T) {
	var buf bytes.Buffer
	p := &Printer{Out: &buf}
	ctx := context.Background()
	if err := p.Write(ctx, Disk(1), rules.Look{Color: green, Effect: rules.Solid, Brightness: 128}); err != nil {
		t.Fatal(err)
	}
	if err := p.Write(ctx, Netdev, rules.Look{}); err != nil {
		t.Fatal(err)
	}
	if got, want := buf.String(), "disk1: #00ff00 solid 128\nnetdev: off\n"; got != want {
		t.Errorf("Printer wrote %q, want %q", got, want)
	}
}
