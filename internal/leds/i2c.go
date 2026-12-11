package leds

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/clevi/ugreen-led-daemon/internal/config"
	"github.com/clevi/ugreen-led-daemon/internal/rules"
)

const (
	ugreenI2CAddr = 0x3a

	regAck    = 0x80
	regStatus = 0x81

	cmdBrightness = 0x01
	cmdRGB        = 0x02
	cmdOnOff      = 0x03
	cmdBlink      = 0x04
	cmdBreath     = 0x05

	statusFrameLen = 11

	// Linux <linux/i2c.h> adapter functionality flags required by the
	// smbus-block protocol and status probe.
	i2cFuncSMBusReadByteData   uint64 = 0x00080000
	i2cFuncSMBusWriteBlockData uint64 = 0x02000000
	i2cFuncSMBusReadI2CBlock   uint64 = 0x04000000

	requiredI2CFuncs = i2cFuncSMBusReadByteData |
		i2cFuncSMBusWriteBlockData |
		i2cFuncSMBusReadI2CBlock

	i2cMaxRetries   = 5
	i2cPreOpDelay   = 500 * time.Microsecond
	i2cPostOpDelay  = 2 * time.Millisecond
	i2cRetryDelay   = 3 * time.Millisecond
	i2cProbeDelay   = 8 * time.Millisecond
	i2cProbeRetries = 5
)

var ledIDs = map[LED]byte{
	Power:   0,
	Netdev:  1,
	Disk(1): 2,
	Disk(2): 3,
	Disk(3): 4,
	Disk(4): 5,
	Disk(5): 6,
	Disk(6): 7,
	Disk(7): 8,
	Disk(8): 9,
}

// smbus is the low-level I2C/SMBus device interface, backed by Linux ioctl
// calls in production and a fake in unit tests.
type smbus interface {
	funcs() (uint64, error)
	readI2CBlock(cmd byte, length int) ([]byte, error)
	writeSMBusBlock(cmd byte, data []byte) error
	readByte(cmd byte) (byte, error)
	close() error
}

type busOpener func(devPath string, addr uint16) (smbus, error)

// I2C writes looks directly to the UGREEN LED controller over /dev/i2c-N
// using the smbus-block protocol, keeping one file descriptor open for the
// lifetime of the daemon. It is safe for concurrent use.
type I2C struct {
	// Device is the /dev/i2c-N path selected at startup.
	Device string
	// Blink and Breath are the timings written for blink and breath effects.
	Blink, Breath config.Period

	mu    sync.Mutex
	bus   smbus
	sleep func(time.Duration)
}

var _ Writer = (*I2C)(nil)

// OpenI2C discovers the UGREEN LED controller on /sys/class/i2c-dev and
// returns an I2C writer holding that bus open. Buses that do not advertise
// the required SMBus capabilities via I2C_FUNCS are skipped without sending
// any bus transactions, avoiding kernel "Unsupported transaction" errors.
func OpenI2C(blink, breath config.Period) (*I2C, error) {
	return openI2C(os.DirFS("/sys/class/i2c-dev"), openLinuxI2C, time.Sleep, blink, breath)
}

func openI2C(sysI2C fs.FS, open busOpener, sleep func(time.Duration), blink, breath config.Period) (*I2C, error) {
	entries, err := fs.ReadDir(sysI2C, ".")
	if err != nil {
		return nil, fmt.Errorf("reading /sys/class/i2c-dev: %w", err)
	}

	var i801, others []string
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "i2c-") {
			continue
		}
		adapterName, _ := fs.ReadFile(sysI2C, path.Join(name, "device", "name"))
		if strings.HasPrefix(strings.TrimSpace(string(adapterName)), "SMBus I801 adapter") {
			i801 = append(i801, name)
		} else {
			others = append(others, name)
		}
	}
	sort.Strings(i801)
	sort.Strings(others)
	candidates := append(i801, others...)
	if len(candidates) == 0 {
		return nil, errors.New("no /dev/i2c-* buses found (is i2c-dev loaded?)")
	}

	var lastErr error
	for _, name := range candidates {
		devPath := "/dev/" + name
		bus, err := open(devPath, ugreenI2CAddr)
		if err != nil {
			lastErr = err
			continue
		}
		funcs, err := bus.funcs()
		if err != nil || funcs&requiredI2CFuncs != requiredI2CFuncs {
			_ = bus.close()
			continue
		}
		if probeController(bus, sleep) {
			return &I2C{
				Device: devPath,
				Blink:  blink,
				Breath: breath,
				bus:    bus,
				sleep:  sleep,
			}, nil
		}
		_ = bus.close()
	}
	if lastErr != nil {
		return nil, fmt.Errorf("UGREEN LED controller not found at 0x%02x (last open error: %w)", ugreenI2CAddr, lastErr)
	}
	return nil, fmt.Errorf("UGREEN LED controller not found at 0x%02x on any capable I2C bus", ugreenI2CAddr)
}

func probeController(bus smbus, sleep func(time.Duration)) bool {
	for attempt := 0; attempt < i2cProbeRetries; attempt++ {
		if attempt == 0 {
			sleep(i2cProbeDelay)
		} else {
			sleep(i2cRetryDelay)
		}
		raw, err := bus.readI2CBlock(regStatus+ledIDs[Power], statusFrameLen)
		if err == nil && validStatusFrame(raw) {
			return true
		}
	}
	return false
}

// validStatusFrame checks a status read from 0x81+id: 11 bytes, op_mode in
// 0..3, and non-zero big-endian 16-bit sum of bytes 0..8 in bytes 9..10.
func validStatusFrame(raw []byte) bool {
	if len(raw) != statusFrameLen || raw[0] > 3 {
		return false
	}
	sum := 0
	for i := 0; i < statusFrameLen-2; i++ {
		sum += int(raw[i])
	}
	want := (int(raw[statusFrameLen-2]) << 8) | int(raw[statusFrameLen-1])
	return sum != 0 && sum == want
}

// smbusBlockFrame encodes an 11-byte smbus-block write payload (checksum
// low-byte first) matching upstream ugreen_leds_controller v0.4-beta.
func smbusBlockFrame(cmd byte, p0, p1, p2, p3 byte) [11]byte {
	frame := [11]byte{
		0xa0, 0x01, 0x00, 0x00,
		cmd,
		p0, p1, p2, p3,
	}
	sum := 0
	for i := 0; i < 9; i++ {
		sum += int(frame[i])
	}
	frame[9] = byte(sum & 0xff)
	frame[10] = byte((sum >> 8) & 0xff)
	return frame
}

// Write sets led to look directly over the open I2C bus.
func (w *I2C) Write(ctx context.Context, led LED, look rules.Look) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("i2c %s: %w", led, err)
	}
	id, ok := ledIDs[led]
	if !ok {
		return fmt.Errorf("i2c %s: unknown LED", led)
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	if w.bus == nil {
		return fmt.Errorf("i2c %s: bus is closed", led)
	}

	if look.Color.IsOff() || look.Brightness == 0 {
		return w.sendOp(led, id, cmdOnOff, 0, 0, 0, 0)
	}

	if err := w.sendOp(led, id, cmdOnOff, 1, 0, 0, 0); err != nil {
		return err
	}
	if err := w.sendOp(led, id, cmdRGB, look.Color.R, look.Color.G, look.Color.B, 0); err != nil {
		return err
	}
	if err := w.sendOp(led, id, cmdBrightness, look.Brightness, 0, 0, 0); err != nil {
		return err
	}

	switch look.Effect {
	case rules.Blink:
		return w.sendTiming(led, id, cmdBlink, w.Blink)
	case rules.Breath:
		return w.sendTiming(led, id, cmdBreath, w.Breath)
	}
	return nil
}

func (w *I2C) sendTiming(led LED, id, cmd byte, p config.Period) error {
	tOn := uint16(p.On.Milliseconds())
	tTotal := uint16(p.On.Milliseconds() + p.Off.Milliseconds())
	return w.sendOp(led, id, cmd, byte(tTotal>>8), byte(tTotal), byte(tOn>>8), byte(tOn))
}

func (w *I2C) sendOp(led LED, id, cmd, p0, p1, p2, p3 byte) error {
	frame := smbusBlockFrame(cmd, p0, p1, p2, p3)
	var lastErr error
	for attempt := 0; attempt < i2cMaxRetries; attempt++ {
		if attempt == 0 {
			w.sleep(i2cPreOpDelay)
		} else {
			w.sleep(i2cRetryDelay)
		}
		if err := w.bus.writeSMBusBlock(id, frame[:]); err != nil {
			lastErr = err
			continue
		}
		w.sleep(i2cPostOpDelay)
		ack, err := w.bus.readByte(regAck)
		if err != nil {
			lastErr = err
			continue
		}
		if ack == 1 {
			return nil
		}
		lastErr = fmt.Errorf("controller rejected command (ack=%d)", ack)
	}
	return fmt.Errorf("i2c %s: %w", led, lastErr)
}

// Close closes the underlying I2C device.
func (w *I2C) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.bus == nil {
		return nil
	}
	err := w.bus.close()
	w.bus = nil
	return err
}
