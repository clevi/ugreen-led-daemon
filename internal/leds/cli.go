package leds

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/clevi/ugreen-led-daemon/internal/config"
	"github.com/clevi/ugreen-led-daemon/internal/rules"
)

// WriteProtocolEnv is the environment setting ugreen_leds_cli needs on the
// DXP4800 GT.
const WriteProtocolEnv = "UGREEN_LEDS_WRITE_PROTOCOL=smbus-block"

// CLI writes looks by running ugreen_leds_cli, one process per write.
type CLI struct {
	// Path is the ugreen_leds_cli binary.
	Path string
	// Blink and Breath are the times passed to -blink and -breath.
	Blink, Breath config.Period

	// run runs the CLI; tests replace it.
	run func(ctx context.Context, path string, args []string) error
}

// NewCLI returns a CLI writer for the binary at path.
func NewCLI(path string, blink, breath config.Period) *CLI {
	return &CLI{Path: path, Blink: blink, Breath: breath, run: execCLI}
}

// Args returns the ugreen_leds_cli arguments that set led to look.
// Brightness is always passed: the DXP4800 GT leaves its LEDs at
// brightness 0 after its startup pattern.
func (c *CLI) Args(led LED, look rules.Look) []string {
	if look == (rules.Look{}) {
		return []string{string(led), "-off"}
	}
	args := []string{
		string(led), "-on",
		"-color", strconv.Itoa(int(look.Color.R)), strconv.Itoa(int(look.Color.G)), strconv.Itoa(int(look.Color.B)),
		"-brightness", strconv.Itoa(int(look.Brightness)),
	}
	switch look.Effect {
	case rules.Blink:
		args = append(args, "-blink", millis(c.Blink.On), millis(c.Blink.Off))
	case rules.Breath:
		args = append(args, "-breath", millis(c.Breath.On), millis(c.Breath.Off))
	}
	return args
}

// Write runs ugreen_leds_cli to set led to look.
func (c *CLI) Write(ctx context.Context, led LED, look rules.Look) error {
	args := c.Args(led, look)
	if err := c.run(ctx, c.Path, args); err != nil {
		return fmt.Errorf("ugreen_leds_cli %s: %w", strings.Join(args, " "), err)
	}
	return nil
}

func millis(d time.Duration) string {
	return strconv.FormatInt(d.Milliseconds(), 10)
}

// execCLI runs the CLI with WriteProtocolEnv added to the environment, and
// includes its output in the error if it fails.
func execCLI(ctx context.Context, path string, args []string) error {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = append(os.Environ(), WriteProtocolEnv)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if msg := string(bytes.TrimSpace(out)); msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}
	return nil
}
