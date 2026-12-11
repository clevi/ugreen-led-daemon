package leds

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/clevi/ugreen-led-daemon/internal/config"
	"github.com/clevi/ugreen-led-daemon/internal/rules"
)

// WriteProtocolEnv is the environment setting ugreen_leds_cli needs on the
// DXP4800 GT.
const WriteProtocolEnv = "UGREEN_LEDS_WRITE_PROTOCOL=smbus-block"

const (
	// writeTimeout bounds a single ugreen_leds_cli invocation so a stuck I2C
	// write cannot stall the daemon's main loop.
	writeTimeout = 5 * time.Second
	// writeWaitDelay limits how long exec waits for open I/O pipes after
	// killing a timed-out or cancelled child process.
	writeWaitDelay = 2 * time.Second
	// maxOutputBytes caps CLI output included in write errors.
	maxOutputBytes = 200
)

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
	if look.Color.IsOff() || look.Brightness == 0 {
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
	run := c.run
	if run == nil {
		run = execCLI
	}
	if err := run(ctx, c.Path, c.Args(led, look)); err != nil {
		return fmt.Errorf("ugreen_leds_cli %s: %w", led, err)
	}
	return nil
}

func millis(d time.Duration) string {
	return strconv.FormatInt(d.Milliseconds(), 10)
}

// execCLI runs the CLI with WriteProtocolEnv added to the environment, and
// includes its collapsed output in the error if it fails.
func execCLI(ctx context.Context, path string, args []string) error {
	cmdCtx, cancel := context.WithTimeout(ctx, writeTimeout)
	defer cancel()

	cmd := exec.CommandContext(cmdCtx, path, args...)
	cmd.WaitDelay = writeWaitDelay
	cmd.Env = append(os.Environ(), WriteProtocolEnv)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if msg := formatOutput(out); msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}
	return nil
}

// formatOutput collapses whitespace and newlines in CLI output to a single
// line and caps it at maxOutputBytes.
func formatOutput(out []byte) string {
	msg := strings.Join(strings.Fields(string(out)), " ")
	if len(msg) > maxOutputBytes {
		n := maxOutputBytes - len("...")
		for n > 0 && !utf8.RuneStart(msg[n]) {
			n--
		}
		msg = msg[:n] + "..."
	}
	return msg
}
