package sources

import (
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
// /sys/class/net on the host.
func ReadLink(net fs.FS, iface string) (Link, error) {
	state, err := readTrimmed(net, path.Join(iface, "operstate"))
	if err != nil {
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
	_, err := fs.Stat(net, path.Join(iface, "operstate"))
	return err == nil
}

func readTrimmed(fsys fs.FS, name string) (string, error) {
	b, err := fs.ReadFile(fsys, name)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}
