package leds

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// Pinned upstream ugreen_leds_cli release (see DESIGN.md).
const (
	CLIRelease = "v0.4-beta"
	CLIAsset   = "ugreen_leds_cli"
	CLIURL     = "https://github.com/miskcoo/ugreen_leds_controller/releases/download/" + CLIRelease + "/" + CLIAsset
	CLISHA256  = "415ef659b0cf5569184abe7f946dbda90ef7c03db4043fbe84e382127b928723"
)

const (
	downloadTimeout = 2 * time.Minute
	maxCLISize      = 32 << 20 // 32 MiB
)

// EnsureCLI returns the path to ugreen_leds_cli. If configured is non-empty,
// it checks that the file exists and returns it as-is. Otherwise it ensures
// the pinned release is downloaded next to the daemon in dir and matches
// CLISHA256.
func EnsureCLI(ctx context.Context, configured, dir string) (string, error) {
	client := &http.Client{Timeout: downloadTimeout}
	return ensureCLI(ctx, configured, dir, CLIURL, CLISHA256, client)
}

func ensureCLI(ctx context.Context, configured, dir, url, wantSHA string, client *http.Client) (string, error) {
	if configured != "" {
		info, err := os.Stat(configured)
		if err != nil {
			return "", fmt.Errorf("checking ULD_CLI %s: %w", configured, err)
		}
		if info.IsDir() {
			return "", fmt.Errorf("ULD_CLI %s is a directory", configured)
		}
		return configured, nil
	}

	target := filepath.Join(dir, CLIAsset)
	if ok, err := matchesSHA256(target, wantSHA); err == nil && ok {
		if err := ensureExecutable(target); err != nil {
			return "", err
		}
		return target, nil
	}

	if err := downloadCLI(ctx, url, wantSHA, dir, target, client); err != nil {
		return "", err
	}
	return target, nil
}

func matchesSHA256(path, want string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false, err
	}
	return hex.EncodeToString(h.Sum(nil)) == want, nil
}

func ensureExecutable(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.Mode()&0o111 != 0 {
		return nil
	}
	return os.Chmod(path, 0o755)
}

func downloadCLI(ctx context.Context, url, wantSHA, dir, target string, client *http.Client) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("requesting %s: %w", url, err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("downloading %s: %w", url, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("downloading %s: HTTP %s", url, resp.Status)
	}

	tmp, err := os.CreateTemp(dir, "."+CLIAsset+".*")
	if err != nil {
		return fmt.Errorf("creating temp file in %s: %w", dir, err)
	}
	tmpPath := tmp.Name()
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(tmpPath)
		}
	}()

	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(resp.Body, maxCLISize+1))
	if err != nil {
		_ = tmp.Close()
		return fmt.Errorf("downloading %s: %w", url, err)
	}
	if n > maxCLISize {
		_ = tmp.Close()
		return fmt.Errorf("downloading %s: exceeds %d bytes", url, maxCLISize)
	}
	if err := tmp.Chmod(0o755); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod %s: %w", tmpPath, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("closing %s: %w", tmpPath, err)
	}

	gotSHA := hex.EncodeToString(h.Sum(nil))
	if gotSHA != wantSHA {
		return fmt.Errorf("checksum mismatch for %s: got %s, want %s", url, gotSHA, wantSHA)
	}
	if err := os.Rename(tmpPath, target); err != nil {
		return fmt.Errorf("installing %s: %w", target, err)
	}
	keep = true
	return nil
}

// EnsureI2C loads the i2c-dev kernel module if it is not already loaded.
func EnsureI2C(ctx context.Context) error {
	return ensureI2C(ctx, os.DirFS("/sys"), execModprobeI2C)
}

func ensureI2C(ctx context.Context, sys fs.FS, load func(context.Context) error) error {
	if _, err := fs.Stat(sys, "class/i2c-dev"); err == nil {
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("checking /sys/class/i2c-dev: %w", err)
	}
	if err := load(ctx); err != nil {
		return fmt.Errorf("loading i2c-dev: %w", err)
	}
	return nil
}

func execModprobeI2C(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, "modprobe", "i2c-dev")
	out, err := cmd.CombinedOutput()
	if err != nil {
		if msg := string(bytes.TrimSpace(out)); msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}
	return nil
}
