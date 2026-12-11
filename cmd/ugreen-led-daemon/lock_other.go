//go:build !unix

package main

import "errors"

// acquireLock is a no-op on non-Unix platforms (the daemon targets Linux).
func acquireLock(string) (func() error, error) {
	return func() error { return nil }, nil
}

// probeLock can't tell whether a daemon is running on non-Unix platforms.
func probeLock(string) (bool, int, error) {
	return false, 0, errors.New("checking for a running daemon needs a Unix system")
}
