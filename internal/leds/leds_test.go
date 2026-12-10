package leds

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/clevi/ugreen-led-daemon/internal/config"
	"github.com/clevi/ugreen-led-daemon/internal/rules"
)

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
		want string
	}{
		{Disk(1), rules.Look{}, "disk1 -off"},
		{Disk(2), rules.Look{Color: green, Effect: rules.Solid, Brightness: 128}, "disk2 -on -color 0 255 0 -brightness 128"},
		{Netdev, rules.Look{Color: rules.Color{R: 255}, Effect: rules.Blink, Brightness: 16}, "netdev -on -color 255 0 0 -brightness 16 -blink 500 250"},
		{Power, rules.Look{Color: rules.Color{R: 255, G: 255, B: 255}, Effect: rules.Breath, Brightness: 255}, "power -on -color 255 255 255 -brightness 255 -breath 2000 1500"},
		{Disk(8), rules.Look{Color: rules.Color{R: 1, G: 2, B: 3}, Effect: rules.Solid, Brightness: 1}, "disk8 -on -color 1 2 3 -brightness 1"},
	}
	for _, tc := range tests {
		if got := strings.Join(c.Args(tc.led, tc.look), " "); got != tc.want {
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
	if err == nil || !strings.Contains(err.Error(), "ugreen_leds_cli disk3 -off: exit status 1: i2c error") {
		t.Errorf("Write with a failing CLI: error = %v", err)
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
	f.Err = errors.New("broken")
	if err := f.Write(ctx, Netdev, look); err == nil {
		t.Error("Write with Err set returned no error")
	}
	if f.Writes() != 2 {
		t.Errorf("Writes() = %d, want 2", f.Writes())
	}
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
