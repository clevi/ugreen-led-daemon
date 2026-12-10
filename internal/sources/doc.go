// Package sources reads the daemon's inputs from the host: activity
// counters from /proc and /sys, drives from lsblk, temperatures from
// smartctl and ZFS state from zpool status.
//
// Each source is split in two: a parser that takes the raw text and is
// tested on captured output in testdata/, and a thin reader that fetches
// that text from the host. Readers take an fs.FS or a command runner so
// tests never touch the real system.
package sources
