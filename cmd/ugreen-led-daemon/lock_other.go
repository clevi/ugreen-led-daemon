//go:build !unix

package main

// acquireLock is a no-op on non-Unix platforms (the daemon targets Linux).
func acquireLock(string) (func() error, error) {
	return func() error { return nil }, nil
}
