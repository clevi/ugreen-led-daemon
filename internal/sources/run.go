package sources

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// CommandTimeout caps how long Exec lets a single command run before
	// killing it, so a hung drive or suspended pool cannot stall status
	// checks forever.
	CommandTimeout = 30 * time.Second

	// commandWaitDelay bounds how long Exec waits for a killed command's
	// pipes to close (for example, if a child is stuck in uninterruptible
	// I/O).
	commandWaitDelay = 5 * time.Second

	// maxStderrBytes caps how much stderr Exec attaches to an error so a
	// noisy command does not flood the journal.
	maxStderrBytes = 200
)

// Runner runs a command and returns its standard output. A command that
// exits with a non-zero status returns an error, but its output is still
// returned, since smartctl reports some conditions through its exit
// status and still prints valid output.
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

// Exec runs commands on the host, enforcing CommandTimeout on each call.
func Exec(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmdCtx, cancel := context.WithTimeout(ctx, CommandTimeout)
	defer cancel()

	cmd := exec.CommandContext(cmdCtx, name, args...)
	cmd.WaitDelay = commandWaitDelay
	out, err := cmd.Output()
	if err == nil {
		return out, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if msg := summarizeStderr(exitErr.Stderr); msg != "" {
			err = fmt.Errorf("%w: %s", err, msg)
		}
	}
	if errors.Is(cmdCtx.Err(), context.DeadlineExceeded) && !errors.Is(err, context.DeadlineExceeded) {
		err = fmt.Errorf("%w: %w", context.DeadlineExceeded, err)
	}
	return out, err
}

// summarizeStderr collapses whitespace in stderr to a single line and caps
// the result at maxStderrBytes bytes.
func summarizeStderr(stderr []byte) string {
	s := strings.Join(strings.Fields(string(stderr)), " ")
	if len(s) <= maxStderrBytes {
		return s
	}
	// Back off from the cut point so we do not split a UTF-8 rune.
	cut := maxStderrBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.TrimSpace(s[:cut]) + "..."
}
