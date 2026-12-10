package sources

import (
	"bufio"
	"fmt"
	"io"
	"io/fs"
	"strconv"
	"strings"
)

// DiskIO is a running count of completed I/O for each block device, by
// kernel name (sda, sda1, nvme0n1). A whole disk's count includes its
// partitions.
type DiskIO map[string]uint64

// ParseDiskstats parses /proc/diskstats. Each device's count is its reads
// completed plus its writes completed.
func ParseDiskstats(r io.Reader) (DiskIO, error) {
	counts := make(DiskIO)
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		f := strings.Fields(sc.Text())
		if len(f) == 0 {
			continue
		}
		// major minor name reads merged sectors ms writes ...
		if len(f) < 8 {
			return nil, fmt.Errorf("diskstats line %d: %d fields, want at least 8", n, len(f))
		}
		reads, err := strconv.ParseUint(f[3], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("diskstats line %d: reads completed: %w", n, err)
		}
		writes, err := strconv.ParseUint(f[7], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("diskstats line %d: writes completed: %w", n, err)
		}
		counts[f[2]] = reads + writes
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("reading diskstats: %w", err)
	}
	return counts, nil
}

// ReadDiskstats reads and parses "diskstats" in proc, which is /proc on the
// host.
func ReadDiskstats(proc fs.FS) (DiskIO, error) {
	f, err := proc.Open("diskstats")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ParseDiskstats(f)
}

// Busy reports whether disk did any I/O between prev and cur. A disk
// missing from either is not busy.
func Busy(prev, cur DiskIO, disk string) bool {
	p, ok1 := prev[disk]
	c, ok2 := cur[disk]
	return ok1 && ok2 && c != p
}
