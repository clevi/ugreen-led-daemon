// Package leds writes looks to the front-panel LEDs.
//
// Every write goes through Writer, so the transport can change without
// touching the rules: CLI runs ugreen_leds_cli, Fake records writes for
// tests, and Printer prints them for --dry-run.
package leds

import (
	"context"
	"fmt"
	"io"
	"slices"
	"sync"

	"github.com/clevi/ugreen-led-daemon/internal/rules"
)

// LED is an LED's name as the controller knows it.
type LED string

// The LEDs that aren't bays.
const (
	Power  LED = "power"
	Netdev LED = "netdev"
)

// Disk returns the LED of bay n, counting from 1.
func Disk(n int) LED {
	return LED(fmt.Sprintf("disk%d", n))
}

// Writer sets one LED to a look.
type Writer interface {
	Write(ctx context.Context, led LED, look rules.Look) error
}

var (
	_ Writer = (*CLI)(nil)
	_ Writer = (*Fake)(nil)
	_ Writer = (*Printer)(nil)
)

// Fake records writes, for tests. It is safe for concurrent use when Err is
// changed through SetErr.
type Fake struct {
	mu     sync.Mutex
	looks  map[LED]rules.Look
	writes int
	// Err, if set, is returned by every Write, which then records nothing.
	// Use SetErr to change it concurrently with Write.
	Err error
}

// SetErr sets Err safely for concurrent callers.
func (f *Fake) SetErr(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Err = err
}

// Write records look as led's current look.
func (f *Fake) Write(_ context.Context, led LED, look rules.Look) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return f.Err
	}
	if f.looks == nil {
		f.looks = make(map[LED]rules.Look)
	}
	f.looks[led] = look
	f.writes++
	return nil
}

// Look returns led's last written look, and whether it was ever written.
func (f *Fake) Look(led LED) (rules.Look, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	l, ok := f.looks[led]
	return l, ok
}

// Writes returns how many writes succeeded.
func (f *Fake) Writes() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.writes
}

// LEDs returns every LED written to, sorted.
func (f *Fake) LEDs() []LED {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]LED, 0, len(f.looks))
	for led := range f.looks {
		out = append(out, led)
	}
	slices.Sort(out)
	return out
}

// Printer prints each write as a line instead of touching the LEDs. It is
// the writer for --dry-run.
type Printer struct {
	mu  sync.Mutex
	Out io.Writer
}

// Write prints "<led>: <look>", such as "disk1: #00ff00 solid 128".
func (p *Printer) Write(_ context.Context, led LED, look rules.Look) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, err := fmt.Fprintf(p.Out, "%s: %v\n", led, look)
	return err
}
