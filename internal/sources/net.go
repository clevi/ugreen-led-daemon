package sources

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"
)

// Link is one network interface's state.
type Link struct {
	// Up is whether the interface has a link: operstate is "up".
	Up bool
	// Packets is a running count of packets received and sent.
	Packets uint64
}

// ReadLink reads iface's link state and packet counters from net, which is
// /sys/class/net on the host. If iface does not exist in net, ReadLink
// reports a down link with no error so a vanished interface does not leave
// callers showing a stale up state.
func ReadLink(net fs.FS, iface string) (Link, error) {
	if !validInterfaceName(iface) {
		return Link{}, fmt.Errorf("invalid interface name %q", iface)
	}
	state, err := readTrimmed(net, path.Join(iface, "operstate"))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Link{Up: false}, nil
		}
		return Link{}, err
	}
	var packets uint64
	for _, name := range []string{"rx_packets", "tx_packets"} {
		s, err := readTrimmed(net, path.Join(iface, "statistics", name))
		if err != nil {
			return Link{}, err
		}
		n, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			return Link{}, fmt.Errorf("%s %s: %w", iface, name, err)
		}
		packets += n
	}
	return Link{Up: state == "up", Packets: packets}, nil
}

// InterfaceExists reports whether iface is a network interface in net.
func InterfaceExists(net fs.FS, iface string) bool {
	if !validInterfaceName(iface) {
		return false
	}
	_, err := fs.Stat(net, path.Join(iface, "operstate"))
	return err == nil
}

func validInterfaceName(iface string) bool {
	return iface != "" && iface != "." && iface != ".." && !strings.ContainsAny(iface, "/\\")
}

func readTrimmed(fsys fs.FS, name string) (string, error) {
	b, err := fs.ReadFile(fsys, name)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}
