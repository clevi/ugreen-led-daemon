package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/clevi/ugreen-led-daemon/internal/config"
	"github.com/clevi/ugreen-led-daemon/internal/leds"
	"github.com/clevi/ugreen-led-daemon/internal/rules"
)

type mutableFS struct {
	mu    sync.RWMutex
	files map[string][]byte
}

func newMutableFS(initial map[string]string) *mutableFS {
	m := &mutableFS{files: make(map[string][]byte, len(initial))}
	for k, v := range initial {
		m.files[k] = []byte(v)
	}
	return m
}

func (m *mutableFS) set(name, data string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.files[name] = []byte(data)
}

func (m *mutableFS) Open(name string) (fs.File, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	fmap := make(fstest.MapFS, len(m.files))
	for k, v := range m.files {
		cp := append([]byte(nil), v...)
		fmap[k] = &fstest.MapFile{Data: cp}
	}
	return fmap.Open(name)
}

func mustLoadConfig(t *testing.T, env ...string) config.Settings {
	t.Helper()
	cfg, err := config.Load(env, "")
	if err != nil {
		t.Fatalf("config.Load(%v) failed: %v", env, err)
	}
	return cfg
}

func TestDaemonWriteOnlyOnChangeAndActivity(t *testing.T) {
	cfg := mustLoadConfig(t,
		"ULD_BAYS=A1,,B2",
		"ULD_NET_IF=eth0",
		"ULD_DISK_ACTIVITY_EFFECT=blink",
		"ULD_NET_ACTIVITY_EFFECT=blink",
	)
	procFS := newMutableFS(map[string]string{
		"diskstats": "8 0 sda 10 0 0 0 20 0 0 0 0 0 0\n8 16 sdb 5 0 0 0 5 0 0 0 0 0 0\n",
	})
	netFS := newMutableFS(map[string]string{
		"eth0/operstate":             "up\n",
		"eth0/statistics/rx_packets": "100\n",
		"eth0/statistics/tx_packets": "50\n",
	})
	var fake leds.Fake
	var logBuf bytes.Buffer
	now := time.Date(2026, 12, 11, 14, 0, 0, 0, time.UTC)

	deps := runtimeDeps{
		procFS: procFS,
		netFS:  netFS,
		runner: func(_ context.Context, name string, _ ...string) ([]byte, error) {
			switch name {
			case "lsblk":
				return []byte(`{"blockdevices":[
					{"name":"sda","pkname":null,"type":"disk","serial":"A1"},
					{"name":"sda1","pkname":"sda","type":"part","serial":null},
					{"name":"sdb","pkname":null,"type":"disk","serial":"B2"}
				]}`), nil
			case "zpool":
				return []byte("  pool: tank\n state: ONLINE\n  scan: none requested\nconfig:\n\tNAME STATE READ WRITE CKSUM\n\ttank ONLINE 0 0 0\n\t  /dev/sda1 ONLINE 0 0 0\n"), nil
			case "smartctl":
				return []byte(`{"temperature":{"current":35}}`), nil
			default:
				return nil, fmt.Errorf("unexpected cmd %s", name)
			}
		},
		now: func() time.Time { return now },
	}

	d := newDaemon(cfg, &fake, deps, newLogger(&logBuf, deps.now))
	ctx := context.Background()

	// Startup writes all 5 LEDs (power, netdev, disk1..disk3).
	d.mergeStatus(d.collectStatus(ctx))
	if err := d.apply(ctx, true); err != nil {
		t.Fatal(err)
	}
	if fake.Writes() != 5 {
		t.Fatalf("startup writes = %d, want 5", fake.Writes())
	}
	if got, _ := fake.Look(leds.Disk(2)); got != (rules.Look{}) {
		t.Errorf("empty bay disk2 look = %v, want off", got)
	}
	if got, _ := fake.Look(leds.Disk(3)); got.Color != (rules.Color{B: 255}) {
		t.Errorf("unused bay disk3 color = %v, want blue", got.Color)
	}

	// Idle activity ticks do zero writes and log nothing.
	d.primeActivity()
	logBefore := logBuf.Len()
	d.checkActivity()
	_ = d.apply(ctx, false)
	if fake.Writes() != 5 {
		t.Errorf("idle tick writes = %d, want 5", fake.Writes())
	}

	// Disk1 and netdev start I/O -> 2 writes (both switch to blink), still zero log lines.
	procFS.set("diskstats", "8 0 sda 11 0 0 0 20 0 0 0 0 0 0\n8 16 sdb 5 0 0 0 5 0 0 0 0 0 0\n")
	netFS.set("eth0/statistics/rx_packets", "105\n")
	d.checkActivity()
	_ = d.apply(ctx, false)
	if fake.Writes() != 7 {
		t.Errorf("after I/O start writes = %d, want 7", fake.Writes())
	}
	if got, _ := fake.Look(leds.Disk(1)); got.Effect != rules.Blink {
		t.Errorf("disk1 effect during I/O = %v, want blink", got.Effect)
	}
	if got, _ := fake.Look(leds.Netdev); got.Effect != rules.Blink {
		t.Errorf("netdev effect during I/O = %v, want blink", got.Effect)
	}

	// Continued I/O under blink causes zero extra writes.
	procFS.set("diskstats", "8 0 sda 15 0 0 0 20 0 0 0 0 0 0\n8 16 sdb 5 0 0 0 5 0 0 0 0 0 0\n")
	netFS.set("eth0/statistics/rx_packets", "110\n")
	d.checkActivity()
	_ = d.apply(ctx, false)
	if fake.Writes() != 7 {
		t.Errorf("continued blink writes = %d, want 7", fake.Writes())
	}

	// Brief idle tick within blinkHold stays blinking (zero writes).
	now = now.Add(250 * time.Millisecond)
	d.checkActivity()
	_ = d.apply(ctx, false)
	if fake.Writes() != 7 {
		t.Errorf("idle within blinkHold writes = %d, want 7", fake.Writes())
	}
	if got, _ := fake.Look(leds.Disk(1)); got.Effect != rules.Blink {
		t.Errorf("disk1 effect within blinkHold = %v, want blink", got.Effect)
	}

	// Once blinkHold elapses without new I/O, both return to solid.
	now = now.Add(blinkHold)
	d.checkActivity()
	_ = d.apply(ctx, false)
	if fake.Writes() != 9 {
		t.Errorf("after blinkHold writes = %d, want 9", fake.Writes())
	}
	if got, _ := fake.Look(leds.Disk(1)); got.Effect != rules.Solid {
		t.Errorf("disk1 effect after I/O = %v, want solid", got.Effect)
	}
	if logBuf.Len() != logBefore {
		t.Errorf("activity ticks logged unexpectedly: %q", logBuf.String()[logBefore:])
	}
}

func TestDaemonFlicker(t *testing.T) {
	cfg := mustLoadConfig(t,
		"ULD_BAYS=A1",
		"ULD_NET_IF=eth0",
		"ULD_DISK_ACTIVITY_EFFECT=flicker",
	)
	procFS := newMutableFS(map[string]string{
		"diskstats": "8 0 sda 10 0 0 0 0 0 0 0 0 0 0\n",
	})
	netFS := newMutableFS(map[string]string{
		"eth0/operstate":             "up\n",
		"eth0/statistics/rx_packets": "0\n",
		"eth0/statistics/tx_packets": "0\n",
	})
	var fake leds.Fake
	var logBuf bytes.Buffer
	deps := runtimeDeps{
		procFS: procFS,
		netFS:  netFS,
		runner: func(_ context.Context, name string, _ ...string) ([]byte, error) {
			switch name {
			case "lsblk":
				return []byte(`{"blockdevices":[{"name":"sda","pkname":null,"type":"disk","serial":"A1"},{"name":"sda1","pkname":"sda","type":"part","serial":null}]}`), nil
			case "zpool":
				return []byte("  pool: tank\n state: ONLINE\nconfig:\n\tNAME STATE READ WRITE CKSUM\n\ttank ONLINE 0 0 0\n\t  /dev/sda1 ONLINE 0 0 0\n"), nil
			case "smartctl":
				return []byte(`{"temperature":{"current":30}}`), nil
			default:
				return nil, errors.New("unexpected")
			}
		},
		now: func() time.Time { return time.Date(2026, 12, 11, 14, 0, 0, 0, time.UTC) },
	}

	d := newDaemon(cfg, &fake, deps, newLogger(&logBuf, deps.now))
	ctx := context.Background()
	d.mergeStatus(d.collectStatus(ctx))
	_ = d.apply(ctx, true)
	d.primeActivity()

	// 1st busy tick -> dark (Look{}).
	procFS.set("diskstats", "8 0 sda 11 0 0 0 0 0 0 0 0 0 0\n")
	d.checkActivity()
	_ = d.apply(ctx, false)
	if got, _ := fake.Look(leds.Disk(1)); got != (rules.Look{}) {
		t.Errorf("1st flicker tick = %v, want off", got)
	}

	// 2nd busy tick -> lit green solid.
	procFS.set("diskstats", "8 0 sda 12 0 0 0 0 0 0 0 0 0 0\n")
	d.checkActivity()
	_ = d.apply(ctx, false)
	if got, _ := fake.Look(leds.Disk(1)); got.Color != (rules.Color{G: 255}) || got.Effect != rules.Solid {
		t.Errorf("2nd flicker tick = %v, want green solid", got)
	}
}

func TestDaemonKeepsLastStateOnErrorsAndStandby(t *testing.T) {
	cfg := mustLoadConfig(t,
		"ULD_BAYS=A1",
		"ULD_NET_IF=eth0",
		"ULD_TEMP_WARM=45",
		"ULD_TEMP_HOT=50",
		"ULD_NIGHT_START=23:00",
		"ULD_NIGHT_END=07:00",
		"ULD_NIGHT_BRIGHTNESS=16",
	)
	netFS := newMutableFS(map[string]string{
		"eth0/operstate":             "up\n",
		"eth0/statistics/rx_packets": "0\n",
		"eth0/statistics/tx_packets": "0\n",
	})
	var fake leds.Fake
	var logBuf bytes.Buffer
	now := time.Date(2026, 12, 11, 14, 0, 0, 0, time.UTC)

	lsblkOut := `{"blockdevices":[{"name":"sda","pkname":null,"type":"disk","serial":"A1"},{"name":"sda1","pkname":"sda","type":"part","serial":null}]}`
	zpoolOut := "  pool: tank\n state: ONLINE\n  scan: scrub in progress since Fri Dec 11 00:00:00 2026\nconfig:\n\tNAME STATE READ WRITE CKSUM\n\ttank ONLINE 0 0 0\n\t  /dev/sda1 ONLINE 0 0 0\n"
	smartOut := `{"temperature":{"current":35}}`
	var lsblkErr, zpoolErr, smartErr error
	var smartCalls int

	deps := runtimeDeps{
		procFS: newMutableFS(map[string]string{"diskstats": ""}),
		netFS:  netFS,
		runner: func(_ context.Context, name string, _ ...string) ([]byte, error) {
			switch name {
			case "lsblk":
				return []byte(lsblkOut), lsblkErr
			case "zpool":
				return []byte(zpoolOut), zpoolErr
			case "smartctl":
				smartCalls++
				return []byte(smartOut), smartErr
			default:
				return nil, errors.New("unexpected")
			}
		},
		now: func() time.Time { return now },
	}

	d := newDaemon(cfg, &fake, deps, newLogger(&logBuf, deps.now))
	ctx := context.Background()

	wantScrub := rules.Look{Color: rules.Color{R: 255, G: 255, B: 255}, Effect: rules.Breath, Brightness: 128}
	wantDiskOK := rules.Look{Color: rules.Color{G: 255}, Effect: rules.Solid, Brightness: 128}
	wantDiskWarm := rules.Look{Color: rules.Color{R: 255, G: 255}, Effect: rules.Solid, Brightness: 128}

	// Initial check: pool is SCRUB, disk1 is cool (35°C -> OK, green 128).
	d.mergeStatus(d.collectStatus(ctx))
	_ = d.apply(ctx, true)
	if got, _ := fake.Look(leds.Power); got != wantScrub {
		t.Fatalf("initial power look = %v, want %v (SCRUB)", got, wantScrub)
	}
	if got, _ := fake.Look(leds.Disk(1)); got != wantDiskOK {
		t.Fatalf("initial disk1 look = %v, want %v (OK)", got, wantDiskOK)
	}

	// Failing zpool on its own (with temp below WARM) keeps both power SCRUB
	// and bay OK instead of flipping power to OK/FAULT or bay to UNUSED.
	zpoolErr = errors.New("zpool failed")
	d.mergeStatus(d.collectStatus(ctx))
	_ = d.apply(ctx, false)
	if got, _ := fake.Look(leds.Power); got != wantScrub {
		t.Errorf("after zpool error power look = %v, want kept %v (SCRUB)", got, wantScrub)
	}
	if got, _ := fake.Look(leds.Disk(1)); got != wantDiskOK {
		t.Errorf("after zpool error disk1 look = %v, want kept %v (OK)", got, wantDiskOK)
	}
	zpoolErr = nil

	// Failing lsblk on its own keeps both power SCRUB and bay OK instead of
	// flipping the bay to FAULT.
	lsblkErr = errors.New("lsblk failed")
	d.mergeStatus(d.collectStatus(ctx))
	_ = d.apply(ctx, false)
	if got, _ := fake.Look(leds.Power); got != wantScrub {
		t.Errorf("after lsblk error power look = %v, want kept %v (SCRUB)", got, wantScrub)
	}
	if got, _ := fake.Look(leds.Disk(1)); got != wantDiskOK {
		t.Errorf("after lsblk error disk1 look = %v, want kept %v (OK)", got, wantDiskOK)
	}
	lsblkErr = nil

	// Drive warms to 46°C -> WARM (yellow, brightness 128).
	smartOut = `{"temperature":{"current":46}}`
	d.mergeStatus(d.collectStatus(ctx))
	_ = d.apply(ctx, false)
	if got, _ := fake.Look(leds.Disk(1)); got != wantDiskWarm {
		t.Fatalf("warm disk1 look = %v, want %v (WARM)", got, wantDiskWarm)
	}

	// Standby keeps last temperature (still WARM).
	smartOut = `{"smartctl":{"messages":[{"string":"Device is in STANDBY mode, exit(2)"}]}}`
	smartErr = errors.New("exit status 2")
	d.mergeStatus(d.collectStatus(ctx))
	_ = d.apply(ctx, false)
	if got, _ := fake.Look(leds.Power); got != wantScrub {
		t.Errorf("standby power look = %v, want kept %v (SCRUB)", got, wantScrub)
	}
	if got, _ := fake.Look(leds.Disk(1)); got != wantDiskWarm {
		t.Errorf("standby disk1 look = %v, want kept %v (WARM)", got, wantDiskWarm)
	}

	// Failing smartctl on its own (lsblk succeeds so smartctl runs) keeps last
	// temperature and logs the error.
	smartBefore := smartCalls
	smartOut = ""
	smartErr = errors.New("smartctl failed")
	d.mergeStatus(d.collectStatus(ctx))
	_ = d.apply(ctx, false)
	if smartCalls != smartBefore+1 {
		t.Errorf("smartctl calls = %d, want %d", smartCalls, smartBefore+1)
	}
	if got, _ := fake.Look(leds.Power); got != wantScrub {
		t.Errorf("after smartctl error power look = %v, want kept %v (SCRUB)", got, wantScrub)
	}
	if got, _ := fake.Look(leds.Disk(1)); got != wantDiskWarm {
		t.Errorf("after smartctl error disk1 look = %v, want kept %v (WARM)", got, wantDiskWarm)
	}
	if !strings.Contains(logBuf.String(), "smartctl:sda") {
		t.Errorf("expected smartctl error in log, got:\n%s", logBuf.String())
	}
	smartErr = nil

	// Night mode dims WARM (notice < error) to brightness 16.
	now = time.Date(2026, 12, 11, 23, 30, 0, 0, time.UTC)
	_ = d.apply(ctx, false)
	if got, _ := fake.Look(leds.Disk(1)); got.Brightness != 16 {
		t.Errorf("night WARM brightness = %d, want 16", got.Brightness)
	}

	// A successful lsblk where the configured drive disappeared IS FAULT (and overrides night brightness).
	lsblkOut = `{"blockdevices":[]}`
	d.mergeStatus(d.collectStatus(ctx))
	_ = d.apply(ctx, false)
	if got, _ := fake.Look(leds.Disk(1)); got.Color != (rules.Color{R: 255}) || got.Effect != rules.Blink || got.Brightness != 128 {
		t.Errorf("missing drive at night look = %v, want red blink 128", got)
	}
	if !strings.Contains(logBuf.String(), "disk1: WARM -> FAULT") {
		t.Errorf("expected state transition log, got:\n%s", logBuf.String())
	}
}

func TestDaemonStartupZpoolFailureFailsLoud(t *testing.T) {
	cfg := mustLoadConfig(t, "ULD_BAYS=A1", "ULD_NET_IF=eth0")
	var fake leds.Fake
	var logBuf bytes.Buffer
	deps := fakeHostDeps(t, &fake)
	origRunner := deps.runner
	zpoolFail := true
	deps.runner = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name == "zpool" && zpoolFail {
			return nil, errors.New("zpool failed")
		}
		return origRunner(ctx, name, args...)
	}

	d := newDaemon(cfg, &fake, deps, newLogger(&logBuf, deps.now))
	ctx := context.Background()

	// If zpool has never succeeded, runOnce returns an error and both power and
	// present configured bays show FAULT (red blink) instead of guessing OK/UNUSED.
	if err := d.runOnce(ctx); err == nil {
		t.Fatal("runOnce with failing zpool = nil, want error")
	}
	wantFault := rules.Look{Color: rules.Color{R: 255}, Effect: rules.Blink, Brightness: 128}
	if got, _ := fake.Look(leds.Power); got != wantFault {
		t.Errorf("startup zpool error power look = %v, want %v (FAULT)", got, wantFault)
	}
	if got, _ := fake.Look(leds.Disk(1)); got != wantFault {
		t.Errorf("startup zpool error disk1 look = %v, want %v (FAULT)", got, wantFault)
	}

	// Once zpool succeeds, LEDs transition to their real healthy states.
	zpoolFail = false
	d.mergeStatus(d.collectStatus(ctx))
	if err := d.apply(ctx, false); err != nil {
		t.Fatalf("apply after zpool recovery failed: %v", err)
	}
	wantPowerOK := rules.Look{Color: rules.Color{R: 255, G: 255, B: 255}, Effect: rules.Solid, Brightness: 128}
	wantDiskOK := rules.Look{Color: rules.Color{G: 255}, Effect: rules.Solid, Brightness: 128}
	if got, _ := fake.Look(leds.Power); got != wantPowerOK {
		t.Errorf("recovered power look = %v, want %v (OK)", got, wantPowerOK)
	}
	if got, _ := fake.Look(leds.Disk(1)); got != wantDiskOK {
		t.Errorf("recovered disk1 look = %v, want %v (OK)", got, wantDiskOK)
	}
}

func TestDaemonRetriesFailedWrite(t *testing.T) {
	cfg := mustLoadConfig(t, "ULD_BAYS=A1", "ULD_NET_IF=eth0")
	var fake leds.Fake
	var logBuf bytes.Buffer
	now := time.Date(2026, 12, 11, 14, 0, 0, 0, time.UTC)
	deps := fakeHostDeps(t, &fake)
	deps.now = func() time.Time { return now }
	d := newDaemon(cfg, &fake, deps, newLogger(&logBuf, deps.now))
	ctx := context.Background()

	d.mergeStatus(d.collectStatus(ctx))
	fake.Err = errors.New("temporary i2c failure")
	if err := d.apply(ctx, true); err == nil {
		t.Fatal("expected write error")
	}
	if fake.Writes() != 0 {
		t.Fatalf("writes = %d, want 0", fake.Writes())
	}

	// Once hardware recovers and backoff elapses, next apply writes all LEDs
	// even with forceAll=false.
	now = now.Add(time.Second)
	fake.Err = nil
	if err := d.apply(ctx, false); err != nil {
		t.Fatalf("retry apply failed: %v", err)
	}
	if fake.Writes() != 3 {
		t.Errorf("writes after retry = %d, want 3", fake.Writes())
	}
}

type stubWriter struct {
	fn func(ctx context.Context, led leds.LED, look rules.Look) error
}

func (s stubWriter) Write(ctx context.Context, led leds.LED, look rules.Look) error {
	return s.fn(ctx, led, look)
}

func TestDaemonWriteErrorBackoff(t *testing.T) {
	cfg := mustLoadConfig(t, "ULD_BAYS=A1", "ULD_NET_IF=eth0", "ULD_STATUS_MS=3000")
	now := time.Date(2026, 12, 11, 14, 0, 0, 0, time.UTC)

	attempts := make(map[leds.LED]int)
	failPower := true
	writer := stubWriter{fn: func(_ context.Context, led leds.LED, _ rules.Look) error {
		attempts[led]++
		if led == leds.Power && failPower {
			return errors.New("i2c busy")
		}
		return nil
	}}

	var logBuf bytes.Buffer
	deps := fakeHostDeps(t, writer)
	deps.now = func() time.Time { return now }
	d := newDaemon(cfg, writer, deps, newLogger(&logBuf, deps.now))
	ctx := context.Background()

	d.mergeStatus(d.collectStatus(ctx))

	// First failure on power schedules next retry at +1s; other LEDs succeed.
	if err := d.apply(ctx, true); err == nil {
		t.Fatal("initial apply = nil, want power error")
	}
	if attempts[leds.Power] != 1 || attempts[leds.Netdev] != 1 || attempts[leds.Disk(1)] != 1 {
		t.Fatalf("initial attempts = %v, want 1 each", attempts)
	}

	// Repeated ticks before +1s must not retry power.
	for _, dt := range []time.Duration{125 * time.Millisecond, 500 * time.Millisecond, 999 * time.Millisecond} {
		now = time.Date(2026, 12, 11, 14, 0, 0, 0, time.UTC).Add(dt)
		if err := d.apply(ctx, false); err != nil {
			t.Fatalf("apply at +%v returned unexpected error: %v", dt, err)
		}
		if attempts[leds.Power] != 1 {
			t.Fatalf("power attempts at +%v = %d, want 1 (still in backoff)", dt, attempts[leds.Power])
		}
	}

	// At +1s, retry runs and fails -> backoff doubles to 2s (+3s total).
	now = time.Date(2026, 12, 11, 14, 0, 1, 0, time.UTC)
	if err := d.apply(ctx, false); err == nil {
		t.Fatal("apply at +1s = nil, want power error")
	}
	if attempts[leds.Power] != 2 {
		t.Fatalf("power attempts at +1s = %d, want 2", attempts[leds.Power])
	}

	// Still backed off at +2s.
	now = now.Add(time.Second)
	_ = d.apply(ctx, false)
	if attempts[leds.Power] != 2 {
		t.Fatalf("power attempts at +2s = %d, want 2", attempts[leds.Power])
	}

	// At +3s (2s after +1s), retry runs and fails -> backoff capped at StatusInterval (3s -> +6s).
	now = now.Add(time.Second)
	if err := d.apply(ctx, false); err == nil {
		t.Fatal("apply at +3s = nil, want power error")
	}
	if attempts[leds.Power] != 3 {
		t.Fatalf("power attempts at +3s = %d, want 3", attempts[leds.Power])
	}

	// Still backed off at +5s.
	now = now.Add(2 * time.Second)
	_ = d.apply(ctx, false)
	if attempts[leds.Power] != 3 {
		t.Fatalf("power attempts at +5s = %d, want 3", attempts[leds.Power])
	}

	// At +6s, power recovers -> succeeds and resets backoff.
	now = now.Add(time.Second)
	failPower = false
	if err := d.apply(ctx, false); err != nil {
		t.Fatalf("apply at +6s failed: %v", err)
	}
	if attempts[leds.Power] != 4 {
		t.Fatalf("power attempts at +6s = %d, want 4", attempts[leds.Power])
	}

	// Trigger a state change on power while writes fail again and verify
	// backoff starts back at 1s (not 3s).
	failPower = true
	d.hasZpool = false // power state changes OK -> FAULT, requiring a write
	if err := d.apply(ctx, false); err == nil {
		t.Fatal("apply with failing power on state change = nil, want error")
	}
	if attempts[leds.Power] != 5 {
		t.Fatalf("power attempts after new failure = %d, want 5", attempts[leds.Power])
	}
	now = now.Add(time.Second)
	if err := d.apply(ctx, false); err == nil {
		t.Fatal("apply 1s after reset failure = nil, want error")
	}
	if attempts[leds.Power] != 6 {
		t.Fatalf("power attempts 1s after reset failure = %d, want 6 (backoff was reset)", attempts[leds.Power])
	}
}

func TestDaemonApplyCancelDoesNotCancelInFlightWrite(t *testing.T) {
	cfg := mustLoadConfig(t, "ULD_BAYS=A1", "ULD_NET_IF=eth0")
	ctx, cancel := context.WithCancel(context.Background())

	var written []leds.LED
	var writeCtxErr error
	writer := stubWriter{fn: func(wctx context.Context, led leds.LED, _ rules.Look) error {
		written = append(written, led)
		// Simulate SIGTERM arriving while the first LED write is in flight.
		cancel()
		writeCtxErr = wctx.Err()
		return nil
	}}

	var logBuf bytes.Buffer
	deps := fakeHostDeps(t, writer)
	d := newDaemon(cfg, writer, deps, newLogger(&logBuf, deps.now))
	d.mergeStatus(d.collectStatus(context.Background()))

	if err := d.apply(ctx, true); err != nil {
		t.Fatalf("apply returned error: %v", err)
	}
	if writeCtxErr != nil {
		t.Errorf("in-flight Write received canceled context: %v", writeCtxErr)
	}
	if len(written) != 1 || written[0] != leds.Power {
		t.Errorf("written LEDs = %v, want only [power] before stopping on cancel", written)
	}
}

func TestDaemonLoopNonOverlappingAndCleanShutdown(t *testing.T) {
	cfg := mustLoadConfig(t,
		"ULD_BAYS=A1",
		"ULD_NET_IF=eth0",
		"ULD_ACTIVITY_MS=10",
		"ULD_STATUS_MS=15",
	)
	var fake leds.Fake
	var logBuf bytes.Buffer
	var inFlight atomic.Int32
	var maxInFlight atomic.Int32
	var statusRuns atomic.Int32
	twoRuns := make(chan struct{})
	var closeTwoRuns sync.Once

	deps := fakeHostDeps(t, &fake)
	origRunner := deps.runner
	deps.runner = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name == "lsblk" {
			cur := inFlight.Add(1)
			defer inFlight.Add(-1)
			for {
				prev := maxInFlight.Load()
				if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
					break
				}
			}
			// Hold longer than ULD_STATUS_MS so overlapping calls would happen if unguarded.
			select {
			case <-time.After(25 * time.Millisecond):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			if statusRuns.Add(1) >= 2 {
				closeTwoRuns.Do(func() { close(twoRuns) })
			}
		}
		return origRunner(ctx, name, args...)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d := newDaemon(cfg, &fake, deps, newLogger(&logBuf, deps.now))

	done := make(chan struct{})
	go func() {
		d.runLoop(ctx)
		close(done)
	}()

	select {
	case <-twoRuns:
	case <-time.After(5 * time.Second):
		cancel()
		t.Fatal("timed out waiting for at least 2 status runs")
	}
	cancel()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("runLoop did not exit cleanly after cancel")
	}

	if maxInFlight.Load() > 1 {
		t.Errorf("max concurrent status checks = %d, want <= 1", maxInFlight.Load())
	}
	if statusRuns.Load() < 2 {
		t.Errorf("statusRuns = %d, want at least 2", statusRuns.Load())
	}
	// Shutdown must leave LEDs as they are (still lit, not turned off).
	if got, ok := fake.Look(leds.Power); !ok || got == (rules.Look{}) {
		t.Errorf("power look after shutdown = %v (ok=%v), want lit", got, ok)
	}
}

func TestDaemonLoopCancelDuringStartupLogsNoErrors(t *testing.T) {
	cfg := mustLoadConfig(t, "ULD_BAYS=A1", "ULD_NET_IF=eth0")
	var fake leds.Fake
	var logBuf bytes.Buffer
	started := make(chan struct{})

	deps := fakeHostDeps(t, &fake)
	deps.runner = func(ctx context.Context, name string, _ ...string) ([]byte, error) {
		if name == "lsblk" {
			close(started)
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d := newDaemon(cfg, &fake, deps, newLogger(&logBuf, deps.now))

	done := make(chan struct{})
	go func() {
		d.runLoop(ctx)
		close(done)
	}()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("timed out waiting for initial status check to start")
	}
	cancel()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("runLoop did not exit cleanly after cancel")
	}

	if got := logBuf.String(); got != "" {
		t.Errorf("canceled startup logged unexpectedly: %q", got)
	}
	if fake.Writes() != 0 {
		t.Errorf("canceled startup writes = %d, want 0", fake.Writes())
	}
}

// TestDaemonOneLinkDown pulls one of two cables, with traffic still flowing
// on the other, and plugs it back in.
func TestDaemonOneLinkDown(t *testing.T) {
	cfg := mustLoadConfig(t,
		"ULD_BAYS=A1",
		"ULD_NET_IF=eth0,eth1",
		"ULD_NET_ACTIVITY_COLOR=cyan",
	)
	netFS := newMutableFS(map[string]string{
		"eth0/operstate":             "up\n",
		"eth0/statistics/rx_packets": "100\n",
		"eth0/statistics/tx_packets": "50\n",
		"eth1/operstate":             "up\n",
		"eth1/statistics/rx_packets": "100\n",
		"eth1/statistics/tx_packets": "50\n",
	})
	var fake leds.Fake
	var logBuf bytes.Buffer
	now := time.Date(2026, 12, 11, 14, 0, 0, 0, time.UTC)
	deps := fakeHostDeps(t, &fake)
	deps.netFS = netFS
	deps.now = func() time.Time { return now }

	d := newDaemon(cfg, &fake, deps, newLogger(&logBuf, deps.now))
	ctx := context.Background()
	d.mergeStatus(d.collectStatus(ctx))
	if err := d.apply(ctx, true); err != nil {
		t.Fatal(err)
	}
	d.primeActivity()

	white := rules.Color{R: 255, G: 255, B: 255}
	orange := rules.Color{R: 255, G: 128}
	tick := func(step string, want rules.Look) {
		t.Helper()
		// Past blinkHold, so earlier traffic doesn't keep the LED blinking.
		now = now.Add(2 * blinkHold)
		d.checkActivity()
		if err := d.apply(ctx, false); err != nil {
			t.Fatal(err)
		}
		if got, _ := fake.Look(leds.Netdev); got != want {
			t.Errorf("%s: netdev look = %v, want %v", step, got, want)
		}
	}

	tick("both linked", rules.Look{Color: white, Effect: rules.Solid, Brightness: 128})

	netFS.set("eth1/operstate", "down\n")
	tick("eth1 pulled", rules.Look{Color: orange, Effect: rules.Solid, Brightness: 128})

	netFS.set("eth0/statistics/rx_packets", "105\n")
	tick("traffic on eth0", rules.Look{Color: orange, Effect: rules.Blink, Brightness: 128})

	netFS.set("eth1/operstate", "up\n")
	tick("eth1 back", rules.Look{Color: white, Effect: rules.Solid, Brightness: 128})

	for _, want := range []string{"netdev: UP -> DEGRADED\n", "netdev: DEGRADED -> UP\n"} {
		if !strings.Contains(logBuf.String(), want) {
			t.Errorf("log = %q, want it to contain %q", logBuf.String(), want)
		}
	}
}
