package main

import (
	"context"
	"errors"
	"io/fs"
	"sync"
	"time"

	"github.com/clevi/ugreen-led-daemon/internal/config"
	"github.com/clevi/ugreen-led-daemon/internal/leds"
	"github.com/clevi/ugreen-led-daemon/internal/rules"
	"github.com/clevi/ugreen-led-daemon/internal/sources"
)

type tempResult struct {
	serial string
	disk   string
	temp   sources.Temp
	err    error
}

type linkResult struct {
	iface string
	link  sources.Link
	err   error
}

type statusSnapshot struct {
	drives    sources.Drives
	drivesErr error
	zpool     sources.Zpool
	zpoolErr  error
	temps     []tempResult
	links     []linkResult
}

func (s statusSnapshot) firstErr() error {
	if s.drivesErr != nil {
		return s.drivesErr
	}
	if s.zpoolErr != nil {
		return s.zpoolErr
	}
	for _, lr := range s.links {
		if lr.err != nil {
			return lr.err
		}
	}
	return nil
}

// blinkHold keeps hardware-blink activity active across brief gaps between
// bursty ZFS or network I/O ticks so the LED blinks at a steady rhythm.
const blinkHold = time.Second

type daemon struct {
	cfg    config.Settings
	writer leds.Writer
	procFS fs.FS
	netFS  fs.FS
	runner sources.Runner
	now    func() time.Time
	log    *logger

	// State owned exclusively by the main loop goroutine.
	drives      sources.Drives
	zpool       sources.Zpool
	hasZpool    bool
	tempKnown   map[string]bool
	tempCelsius map[string]float64
	linkUp      map[string]bool

	prevDisk      sources.DiskIO
	hasPrevDisk   bool
	prevNetPkts   map[string]uint64
	diskBusyTicks []int
	diskLastIO    []time.Time
	netBusyTicks  int
	netLastIO     time.Time

	hasState   map[leds.LED]bool
	lastState  map[leds.LED]rules.State
	hasLook    map[leds.LED]bool
	lastLook   map[leds.LED]rules.Look
	nextRetry  map[leds.LED]time.Time
	retryDelay map[leds.LED]time.Duration
}

func newDaemon(cfg config.Settings, writer leds.Writer, deps runtimeDeps, log *logger) *daemon {
	now := deps.now
	if now == nil {
		now = time.Now
	}
	return &daemon{
		cfg:           cfg,
		writer:        writer,
		procFS:        deps.procFS,
		netFS:         deps.netFS,
		runner:        deps.runner,
		now:           now,
		log:           log,
		tempKnown:     make(map[string]bool),
		tempCelsius:   make(map[string]float64),
		linkUp:        make(map[string]bool),
		prevNetPkts:   make(map[string]uint64),
		diskBusyTicks: make([]int, len(cfg.Bays)),
		diskLastIO:    make([]time.Time, len(cfg.Bays)),
		hasState:      make(map[leds.LED]bool),
		lastState:     make(map[leds.LED]rules.State),
		hasLook:       make(map[leds.LED]bool),
		lastLook:      make(map[leds.LED]rules.Look),
		nextRetry:     make(map[leds.LED]time.Time),
		retryDelay:    make(map[leds.LED]time.Duration),
	}
}

// runOnce performs one status check, writes every LED once, and returns any
// check or write error.
func (d *daemon) runOnce(ctx context.Context) error {
	snap := d.collectStatus(ctx)
	d.mergeStatus(snap)
	writeErr := d.apply(ctx, true)
	d.log.Flush()
	return errors.Join(snap.firstErr(), writeErr)
}

// runLoop runs the initial status check and full LED write, then drives the
// activity and status timers until ctx is canceled.
func (d *daemon) runLoop(ctx context.Context) {
	defer d.log.Flush()

	snap := d.collectStatus(ctx)
	if ctx.Err() != nil {
		return
	}
	d.mergeStatus(snap)
	_ = d.apply(ctx, true)
	d.primeActivity()

	statusCh := make(chan statusSnapshot)
	var wg sync.WaitGroup
	wg.Add(1)
	defer wg.Wait()
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(d.cfg.StatusInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if ctx.Err() != nil {
					return
				}
				snap := d.collectStatus(ctx)
				if ctx.Err() != nil {
					return
				}
				select {
				case statusCh <- snap:
				case <-ctx.Done():
					return
				}
			}
		}
	}()

	actTicker := time.NewTicker(d.cfg.ActivityInterval)
	defer actTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case snap := <-statusCh:
			if ctx.Err() != nil {
				return
			}
			d.mergeStatus(snap)
			_ = d.apply(ctx, false)
		case <-actTicker.C:
			if ctx.Err() != nil {
				return
			}
			d.checkActivity()
			_ = d.apply(ctx, false)
		}
	}
}

// collectStatus runs the slow checks without touching mutable daemon state,
// so it can run on its own goroutine without blocking activity ticks.
func (d *daemon) collectStatus(ctx context.Context) statusSnapshot {
	var snap statusSnapshot
	snap.drives, snap.drivesErr = sources.ReadDrives(ctx, d.runner)
	snap.zpool, snap.zpoolErr = sources.ReadZpool(ctx, d.runner)

	if snap.drivesErr == nil {
		for _, serial := range d.cfg.Bays {
			if serial == "" {
				continue
			}
			disk, present := snap.drives.BySerial[serial]
			if !present {
				continue
			}
			t, err := sources.ReadTemp(ctx, d.runner, disk)
			snap.temps = append(snap.temps, tempResult{
				serial: serial,
				disk:   disk,
				temp:   t,
				err:    err,
			})
		}
	}

	for _, iface := range d.cfg.NetIfs {
		link, err := sources.ReadLink(d.netFS, iface)
		snap.links = append(snap.links, linkResult{
			iface: iface,
			link:  link,
			err:   err,
		})
	}
	return snap
}

func (d *daemon) mergeStatus(snap statusSnapshot) {
	if snap.drivesErr != nil {
		d.log.Error("lsblk", snap.drivesErr)
	} else {
		d.log.Clear("lsblk")
		d.drives = snap.drives
	}

	if snap.zpoolErr != nil {
		d.log.Error("zpool", snap.zpoolErr)
	} else {
		d.log.Clear("zpool")
		d.zpool = snap.zpool
		d.hasZpool = true
	}

	for _, tr := range snap.temps {
		key := "smartctl:" + tr.disk
		if tr.err != nil {
			d.log.Error(key, tr.err)
			continue
		}
		d.log.Clear(key)
		if !tr.temp.Asleep {
			d.tempKnown[tr.serial] = true
			d.tempCelsius[tr.serial] = tr.temp.Celsius
		}
	}

	for _, lr := range snap.links {
		key := "net:" + lr.iface
		if lr.err != nil {
			d.log.Error(key, lr.err)
			continue
		}
		d.log.Clear(key)
		d.linkUp[lr.iface] = lr.link.Up
	}
}

func (d *daemon) primeActivity() {
	if cur, err := sources.ReadDiskstats(d.procFS); err == nil {
		d.prevDisk = cur
		d.hasPrevDisk = true
	}
	for _, iface := range d.cfg.NetIfs {
		if link, err := sources.ReadLink(d.netFS, iface); err == nil {
			d.linkUp[iface] = link.Up
			d.prevNetPkts[iface] = link.Packets
		}
	}
}

func (d *daemon) checkActivity() {
	now := d.now()
	if cur, err := sources.ReadDiskstats(d.procFS); err != nil {
		d.log.Error("diskstats", err)
		for i := range d.diskBusyTicks {
			d.diskBusyTicks[i] = 0
		}
	} else {
		d.log.Clear("diskstats")
		for i, serial := range d.cfg.Bays {
			if serial == "" {
				d.diskBusyTicks[i] = 0
				continue
			}
			disk, present := d.drives.BySerial[serial]
			if present && d.hasPrevDisk && sources.Busy(d.prevDisk, cur, disk) {
				d.diskBusyTicks[i]++
				d.diskLastIO[i] = now
			} else {
				d.diskBusyTicks[i] = 0
			}
		}
		d.prevDisk = cur
		d.hasPrevDisk = true
	}

	anyNetBusy := false
	for _, iface := range d.cfg.NetIfs {
		link, err := sources.ReadLink(d.netFS, iface)
		key := "net:" + iface
		if err != nil {
			d.log.Error(key, err)
			continue
		}
		d.log.Clear(key)
		d.linkUp[iface] = link.Up
		if prev, ok := d.prevNetPkts[iface]; ok && link.Packets != prev {
			anyNetBusy = true
		}
		d.prevNetPkts[iface] = link.Packets
	}
	if anyNetBusy {
		d.netBusyTicks++
		d.netLastIO = now
	} else {
		d.netBusyTicks = 0
	}
}

func effectiveBusyTicks(effect rules.ActivityEffect, ticks int, lastIO, now time.Time) int {
	if ticks > 0 {
		return ticks
	}
	if effect == rules.ActivityBlink && !lastIO.IsZero() && now.Sub(lastIO) < blinkHold {
		return 1
	}
	return 0
}

type ledUpdate struct {
	led       leds.LED
	state     rules.State
	busyTicks int
}

func (d *daemon) apply(ctx context.Context, forceAll bool) error {
	now := d.now()
	night := d.cfg.Night.Contains(now)
	params := d.cfg.LookParams()

	var firstErr error
	for _, u := range d.updates(now) {
		d.log.StateChange(u.led, d.lastState[u.led], d.hasState[u.led], u.state)
		d.hasState[u.led] = true
		d.lastState[u.led] = u.state

		look := params.Look(u.state, rules.Moment{BusyTicks: u.busyTicks, Night: night})
		if !forceAll && d.hasLook[u.led] && d.lastLook[u.led] == look {
			continue
		}
		if next, ok := d.nextRetry[u.led]; !forceAll && ok && d.now().Before(next) {
			continue
		}
		if ctx.Err() != nil {
			break
		}
		key := "write:" + string(u.led)
		if err := d.writer.Write(context.WithoutCancel(ctx), u.led, look); err != nil {
			d.log.Error(key, err)
			delay := d.retryDelay[u.led] * 2
			if delay < time.Second {
				delay = time.Second
			}
			maxDelay := max(time.Second, d.cfg.StatusInterval)
			if delay > maxDelay {
				delay = maxDelay
			}
			d.retryDelay[u.led] = delay
			d.nextRetry[u.led] = d.now().Add(delay)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		d.log.Clear(key)
		delete(d.retryDelay, u.led)
		delete(d.nextRetry, u.led)
		d.hasLook[u.led] = true
		d.lastLook[u.led] = look
	}
	return firstErr
}

// updates returns every LED's state from what the daemon knows at now, in
// panel order: power, netdev, then the bays.
func (d *daemon) updates(now time.Time) []ledUpdate {
	thresh := d.cfg.Thresholds()

	anyLinkUp := false
	for _, iface := range d.cfg.NetIfs {
		if d.linkUp[iface] {
			anyLinkUp = true
			break
		}
	}

	pools := rules.Pools{Unhealthy: true}
	if d.hasZpool {
		pools = d.zpool.PoolsSummary()
	}

	updates := make([]ledUpdate, 0, 2+len(d.cfg.Bays))
	updates = append(updates,
		ledUpdate{led: leds.Power, state: rules.PowerState(pools)},
		ledUpdate{
			led:       leds.Netdev,
			state:     rules.NetState(anyLinkUp),
			busyTicks: effectiveBusyTicks(d.cfg.NetActivity.Effect, d.netBusyTicks, d.netLastIO, now),
		},
	)

	for i, serial := range d.cfg.Bays {
		var bay rules.Bay
		if serial != "" {
			disk, present := d.drives.BySerial[serial]
			zfsState := rules.NotInPool
			if present {
				if d.hasZpool {
					zfsState = d.zpool.DiskZFS(disk, d.drives)
				} else {
					zfsState = rules.ZFSUnhealthy
				}
			}
			bay = rules.Bay{
				Configured:  true,
				Present:     present,
				ZFS:         zfsState,
				TempKnown:   d.tempKnown[serial],
				TempCelsius: d.tempCelsius[serial],
			}
		}
		updates = append(updates, ledUpdate{
			led:       leds.Disk(i + 1),
			state:     rules.BayState(bay, thresh),
			busyTicks: effectiveBusyTicks(d.cfg.DiskActivity.Effect, d.diskBusyTicks[i], d.diskLastIO[i], now),
		})
	}
	return updates
}
