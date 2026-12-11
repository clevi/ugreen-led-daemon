package leds

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestEnsureCLI(t *testing.T) {
	payload := []byte("#!/bin/sh\necho ok\n")
	wantSHA := sha256Hex(payload)

	t.Run("configured path used as-is", func(t *testing.T) {
		dir := t.TempDir()
		custom := filepath.Join(dir, "my-cli")
		if err := os.WriteFile(custom, []byte("custom"), 0o755); err != nil {
			t.Fatal(err)
		}
		called := false
		client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			called = true
			return nil, errors.New("should not download")
		})}

		got, err := ensureCLI(context.Background(), custom, dir, "https://example.invalid/cli", wantSHA, client)
		if err != nil {
			t.Fatalf("ensureCLI returned error: %v", err)
		}
		if got != custom {
			t.Errorf("got %q, want %q", got, custom)
		}
		if called {
			t.Error("downloaded when ULD_CLI was set")
		}
	})

	t.Run("configured bare name resolved via PATH", func(t *testing.T) {
		dir := t.TempDir()
		custom := filepath.Join(dir, "my-cli")
		if err := os.WriteFile(custom, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("should not download")
		})}

		t.Setenv("PATH", dir)
		got, err := ensureCLI(context.Background(), "my-cli", dir, "https://example.invalid/cli", wantSHA, client)
		if err != nil {
			t.Fatalf("ensureCLI returned error: %v", err)
		}
		if got != custom {
			t.Errorf("got %q, want %q", got, custom)
		}

		// Bare name present only in the working directory (not in PATH) must fail.
		t.Chdir(dir)
		t.Setenv("PATH", t.TempDir())
		if _, err := ensureCLI(context.Background(), "my-cli", dir, "https://example.invalid/cli", wantSHA, client); err == nil {
			t.Error("expected error for bare ULD_CLI not in PATH")
		}
	})

	t.Run("configured path missing, directory, or non-executable fails", func(t *testing.T) {
		dir := t.TempDir()
		nonExec := filepath.Join(dir, "non-exec")
		if err := os.WriteFile(nonExec, []byte("custom"), 0o644); err != nil {
			t.Fatal(err)
		}
		client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("should not download")
		})}
		if _, err := ensureCLI(context.Background(), filepath.Join(dir, "missing"), dir, "https://example.invalid/cli", wantSHA, client); err == nil {
			t.Error("expected error for missing ULD_CLI")
		}
		if _, err := ensureCLI(context.Background(), dir, dir, "https://example.invalid/cli", wantSHA, client); err == nil {
			t.Error("expected error for directory ULD_CLI")
		}
		if _, err := ensureCLI(context.Background(), nonExec, dir, "https://example.invalid/cli", wantSHA, client); err == nil {
			t.Error("expected error for non-executable ULD_CLI")
		}
	})

	t.Run("empty dir fails", func(t *testing.T) {
		client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("should not download")
		})}
		_, err := ensureCLI(context.Background(), "", "", "https://example.invalid/cli", wantSHA, client)
		if err == nil || !strings.Contains(err.Error(), "daemon directory is empty") {
			t.Fatalf("got error %v, want daemon directory is empty", err)
		}
	})

	t.Run("directory at target fails without downloading", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, CLIAsset), 0o755); err != nil {
			t.Fatal(err)
		}
		called := false
		client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			called = true
			return nil, errors.New("should not download")
		})}
		if _, err := ensureCLI(context.Background(), "", dir, "https://example.invalid/cli", wantSHA, client); err == nil {
			t.Fatal("expected error when target is a directory")
		}
		if called {
			t.Error("downloaded even though target is a directory")
		}
	})

	t.Run("existing matching binary with 0644 is made executable without downloading", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, CLIAsset)
		if err := os.WriteFile(target, payload, 0o644); err != nil {
			t.Fatal(err)
		}
		called := false
		client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			called = true
			return nil, errors.New("should not download")
		})}
		got, err := ensureCLI(context.Background(), "", dir, "https://example.invalid/cli", wantSHA, client)
		if err != nil {
			t.Fatalf("ensureCLI returned error: %v", err)
		}
		if got != target {
			t.Errorf("got %q, want %q", got, target)
		}
		if called {
			t.Error("downloaded when existing binary matched checksum")
		}
		info, err := os.Stat(got)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode()&0o111 == 0 {
			t.Errorf("mode = %v, want executable", info.Mode())
		}
	})

	t.Run("downloads and verifies pinned binary", func(t *testing.T) {
		dir := t.TempDir()
		downloads := 0
		const wantURL = "https://example.invalid/cli"
		client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			downloads++
			if r.URL.String() != wantURL {
				t.Errorf("request URL = %q, want %q", r.URL, wantURL)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Status:     "200 OK",
				Body:       io.NopCloser(bytes.NewReader(payload)),
			}, nil
		})}

		got, err := ensureCLI(context.Background(), "", dir, wantURL, wantSHA, client)
		if err != nil {
			t.Fatalf("first ensureCLI failed: %v", err)
		}
		wantPath := filepath.Join(dir, CLIAsset)
		if got != wantPath {
			t.Errorf("got %q, want %q", got, wantPath)
		}
		if downloads != 1 {
			t.Errorf("downloads = %d, want 1", downloads)
		}
		info, err := os.Stat(got)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode()&0o111 == 0 {
			t.Errorf("downloaded binary mode = %v, want executable", info.Mode())
		}

		// Second call reuses the verified binary without downloading again.
		got2, err := ensureCLI(context.Background(), "", dir, wantURL, wantSHA, client)
		if err != nil {
			t.Fatalf("second ensureCLI failed: %v", err)
		}
		if got2 != wantPath {
			t.Errorf("got %q, want %q", got2, wantPath)
		}
		if downloads != 1 {
			t.Errorf("downloads after reuse = %d, want 1", downloads)
		}
	})

	t.Run("re-downloads when existing binary has stale checksum", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, CLIAsset)
		if err := os.WriteFile(target, []byte("old version"), 0o755); err != nil {
			t.Fatal(err)
		}
		client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Status:     "200 OK",
				Body:       io.NopCloser(bytes.NewReader(payload)),
			}, nil
		})}

		got, err := ensureCLI(context.Background(), "", dir, "https://example.invalid/cli", wantSHA, client)
		if err != nil {
			t.Fatalf("ensureCLI failed: %v", err)
		}
		content, err := os.ReadFile(got)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(content, payload) {
			t.Errorf("binary was not replaced: got %q", content)
		}
	})

	t.Run("removes stale temp files before download", func(t *testing.T) {
		dir := t.TempDir()
		stale := filepath.Join(dir, "."+CLIAsset+".stale123")
		if err := os.WriteFile(stale, []byte("partial"), 0o600); err != nil {
			t.Fatal(err)
		}
		client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Status:     "200 OK",
				Body:       io.NopCloser(bytes.NewReader(payload)),
			}, nil
		})}

		if _, err := ensureCLI(context.Background(), "", dir, "https://example.invalid/cli", wantSHA, client); err != nil {
			t.Fatalf("ensureCLI failed: %v", err)
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 1 || entries[0].Name() != CLIAsset {
			t.Errorf("entries in %s = %v, want only %q", dir, entries, CLIAsset)
		}
	})

	t.Run("oversized download fails and removes temp file", func(t *testing.T) {
		dir := t.TempDir()
		client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Status:     "200 OK",
				Body:       io.NopCloser(strings.NewReader(strings.Repeat("a", 17))),
			}, nil
		})}

		target := filepath.Join(dir, CLIAsset)
		err := downloadCLI(context.Background(), "https://example.invalid/cli", wantSHA, dir, target, 16, client)
		if err == nil || !strings.Contains(err.Error(), "exceeds 16 bytes") {
			t.Fatalf("got error %v, want exceeds 16 bytes", err)
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Errorf("left files behind in %s: %v", dir, entries)
		}
	})

	t.Run("checksum mismatch removes temp file and fails", func(t *testing.T) {
		dir := t.TempDir()
		client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Status:     "200 OK",
				Body:       io.NopCloser(strings.NewReader("corrupted")),
			}, nil
		})}

		_, err := ensureCLI(context.Background(), "", dir, "https://example.invalid/cli", wantSHA, client)
		if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
			t.Fatalf("got error %v, want checksum mismatch", err)
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Errorf("left files behind in %s: %v", dir, entries)
		}
	})

	t.Run("HTTP error fails cleanly", func(t *testing.T) {
		dir := t.TempDir()
		client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusNotFound,
				Status:     "404 Not Found",
				Body:       io.NopCloser(strings.NewReader("not found")),
			}, nil
		})}

		_, err := ensureCLI(context.Background(), "", dir, "https://example.invalid/cli", wantSHA, client)
		if err == nil || !strings.Contains(err.Error(), "404 Not Found") {
			t.Fatalf("got error %v, want 404 Not Found", err)
		}
	})
}

func TestEnsureI2C(t *testing.T) {
	t.Run("skips modprobe when i2c-dev already loaded", func(t *testing.T) {
		sys := fstest.MapFS{"class/i2c-dev": &fstest.MapFile{Mode: os.ModeDir}}
		called := false
		err := ensureI2C(context.Background(), sys, func(context.Context) error {
			called = true
			return nil
		})
		if err != nil {
			t.Fatalf("ensureI2C returned error: %v", err)
		}
		if called {
			t.Error("modprobe called even though class/i2c-dev exists")
		}
	})

	t.Run("loads i2c-dev when missing", func(t *testing.T) {
		sys := fstest.MapFS{}
		called := false
		err := ensureI2C(context.Background(), sys, func(context.Context) error {
			called = true
			return nil
		})
		if err != nil {
			t.Fatalf("ensureI2C returned error: %v", err)
		}
		if !called {
			t.Error("modprobe was not called")
		}
	})

	t.Run("returns error when modprobe fails", func(t *testing.T) {
		sys := fstest.MapFS{}
		err := ensureI2C(context.Background(), sys, func(context.Context) error {
			return errors.New("exit status 1: permission denied")
		})
		if err == nil || !strings.Contains(err.Error(), "loading i2c-dev") {
			t.Fatalf("got error %v, want loading i2c-dev error", err)
		}
	})
}

func TestPinnedCLIMatchesDesignDoc(t *testing.T) {
	data, err := os.ReadFile("../../DESIGN.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := string(data)
	wantTagURL := CLIRepoURL + "/releases/tag/" + CLIRelease
	for _, want := range []string{CLIRelease, CLIAsset, CLISHA256, wantTagURL} {
		if !strings.Contains(doc, want) {
			t.Errorf("DESIGN.md does not contain %q", want)
		}
	}
}
