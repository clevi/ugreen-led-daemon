package sources

import (
	"context"
	"os/exec"
)

// Runner runs a command and returns its standard output. A command that
// exits with a non-zero status returns an error, but its output is still
// returned, since smartctl reports some conditions through its exit
// status and still prints valid output.
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

// Exec runs commands on the host.
func Exec(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).Output()
}
