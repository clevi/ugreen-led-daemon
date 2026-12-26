package rules

// ZFSState is a drive's state in ZFS, as far as its bay LED cares.
type ZFSState int

// ZFS states of a drive.
const (
	// NotInPool is a drive that is in no ZFS pool.
	NotInPool ZFSState = iota
	// ZFSOnline is a drive whose device in its pool is ONLINE (or a hot
	// spare that is AVAIL or INUSE).
	ZFSOnline
	// ZFSUnhealthy is a drive whose device in its pool is in any other
	// state: DEGRADED, FAULTED, OFFLINE, REMOVED or UNAVAIL.
	ZFSUnhealthy
)

// Bay is what the daemon knows about one bay.
type Bay struct {
	// Configured is whether ULD_BAYS names a drive for this bay.
	Configured bool
	// Present is whether that drive was found.
	Present bool
	// ZFS is the drive's state in ZFS.
	ZFS ZFSState
	// TempKnown is whether the drive's temperature has ever been read.
	TempKnown bool
	// TempCelsius is the drive's last temperature, in °C.
	TempCelsius float64
}

// Thresholds are the WARM and HOT temperatures, in Unit.
type Thresholds struct {
	Unit      TempUnit
	Warm, Hot int
}

// BayState returns a bay's state: the first, in priority order, whose
// condition holds.
func BayState(b Bay, t Thresholds) State {
	if !b.Configured {
		return DiskEmpty
	}
	if !b.Present || b.ZFS == ZFSUnhealthy {
		return DiskFault
	}
	if b.TempKnown {
		temp := t.Unit.FromCelsius(b.TempCelsius)
		if temp >= float64(t.Hot) {
			return DiskHot
		}
		if temp >= float64(t.Warm) {
			return DiskWarm
		}
	}
	if b.ZFS == NotInPool {
		return DiskUnused
	}
	return DiskOK
}

// NetState returns the network LED's state, given how many interfaces are
// listed and how many of those have a link.
func NetState(up, listed int) State {
	switch {
	case up == 0:
		return NetDown
	case up < listed:
		return NetDegraded
	}
	return NetUp
}

// Pools is what the power LED shows, summed over every pool.
type Pools struct {
	// Unhealthy is whether any pool is DEGRADED or worse.
	Unhealthy bool
	// Resilvering is whether any pool is resilvering.
	Resilvering bool
	// Scrubbing is whether any pool is scrubbing.
	Scrubbing bool
}

// PowerState returns the power LED's state.
func PowerState(p Pools) State {
	switch {
	case p.Unhealthy:
		return PowerFault
	case p.Resilvering:
		return PowerResilver
	case p.Scrubbing:
		return PowerScrub
	}
	return PowerOK
}
