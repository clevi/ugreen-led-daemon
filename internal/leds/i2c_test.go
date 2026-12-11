package leds

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/clevi/ugreen-led-daemon/internal/config"
	"github.com/clevi/ugreen-led-daemon/internal/rules"
)

type recordedWrite struct {
	cmd  byte
	data []byte
}

type fakeSMBus struct {
	funcMask   uint64
	funcErr    error
	status     []byte
	statusErr  error
	probeCalls int

	writes   []recordedWrite
	writeErr error
	acks     []byte
	ackIdx   int
	closed   bool
}

func (f *fakeSMBus) funcs() (uint64, error) {
	return f.funcMask, f.funcErr
}

func (f *fakeSMBus) readI2CBlock(cmd byte, length int) ([]byte, error) {
	f.probeCalls++
	if f.statusErr != nil {
		return nil, f.statusErr
	}
	return f.status, nil
}

func (f *fakeSMBus) writeSMBusBlock(cmd byte, data []byte) error {
	cp := append([]byte(nil), data...)
	f.writes = append(f.writes, recordedWrite{cmd: cmd, data: cp})
	return f.writeErr
}

func (f *fakeSMBus) readByte(cmd byte) (byte, error) {
	if cmd != regAck {
		return 0, errors.New("unexpected register")
	}
	if len(f.acks) == 0 {
		return 1, nil
	}
	i := f.ackIdx
	if i >= len(f.acks) {
		i = len(f.acks) - 1
	}
	f.ackIdx++
	return f.acks[i], nil
}

func (f *fakeSMBus) close() error {
	f.closed = true
	return nil
}

func makeStatusFrame(mode, brightness, r, g, b byte) []byte {
	raw := make([]byte, statusFrameLen)
	raw[0] = mode
	raw[1] = brightness
	raw[2] = r
	raw[3] = g
	raw[4] = b
	sum := 0
	for i := 0; i < statusFrameLen-2; i++ {
		sum += int(raw[i])
	}
	raw[9] = byte((sum >> 8) & 0xff)
	raw[10] = byte(sum & 0xff)
	return raw
}

func TestOpenI2CSkipsIncapableBusesWithoutProbing(t *testing.T) {
	sys := fstest.MapFS{
		"i2c-1/device/name": &fstest.MapFile{Data: []byte("Synopsys DesignWare I2C adapter\n")},
		"i2c-2/device/name": &fstest.MapFile{Data: []byte("SMBus PIIX4 adapter port 0\n")},
		"i2c-3/device/name": &fstest.MapFile{Data: []byte("SMBus PIIX4 adapter port 2\n")},
		"i2c-4/device/name": &fstest.MapFile{Data: []byte("SMBus PIIX4 adapter port 3\n")},
	}
	// PIIX4 lacks I2C_FUNC_SMBUS_READ_I2C_BLOCK, which previously triggered
	// kernel "Unsupported transaction 8" spam when probed blindly.
	piix4Funcs := i2cFuncSMBusReadByteData | i2cFuncSMBusWriteBlockData
	buses := map[string]*fakeSMBus{
		"/dev/i2c-1": {funcMask: requiredI2CFuncs, status: makeStatusFrame(1, 128, 255, 255, 255)},
		"/dev/i2c-2": {funcMask: piix4Funcs},
		"/dev/i2c-3": {funcMask: piix4Funcs},
		"/dev/i2c-4": {funcMask: piix4Funcs},
	}

	opener := func(devPath string, addr uint16) (smbus, error) {
		if addr != ugreenI2CAddr {
			t.Errorf("addr = 0x%02x, want 0x%02x", addr, ugreenI2CAddr)
		}
		return buses[devPath], nil
	}

	w, err := openI2C(sys, opener, func(time.Duration) {},
		config.Period{On: 500 * time.Millisecond, Off: 500 * time.Millisecond},
		config.Period{On: 2 * time.Second, Off: 2 * time.Second},
	)
	if err != nil {
		t.Fatalf("openI2C failed: %v", err)
	}
	defer func() { _ = w.Close() }()

	if w.Device != "/dev/i2c-1" {
		t.Errorf("Device = %q, want /dev/i2c-1", w.Device)
	}
	for _, dev := range []string{"/dev/i2c-2", "/dev/i2c-3", "/dev/i2c-4"} {
		if buses[dev].probeCalls != 0 {
			t.Errorf("%s was probed %d times, want 0 (incapable bus)", dev, buses[dev].probeCalls)
		}
	}
}

func TestOpenI2CPrefersI801(t *testing.T) {
	sys := fstest.MapFS{
		"i2c-0/device/name": &fstest.MapFile{Data: []byte("Other adapter\n")},
		"i2c-5/device/name": &fstest.MapFile{Data: []byte("SMBus I801 adapter at efa0\n")},
	}
	buses := map[string]*fakeSMBus{
		"/dev/i2c-0": {funcMask: requiredI2CFuncs, status: makeStatusFrame(1, 128, 255, 255, 255)},
		"/dev/i2c-5": {funcMask: requiredI2CFuncs, status: makeStatusFrame(1, 128, 255, 255, 255)},
	}
	w, err := openI2C(sys, func(p string, _ uint16) (smbus, error) { return buses[p], nil },
		func(time.Duration) {}, config.Period{}, config.Period{})
	if err != nil {
		t.Fatalf("openI2C failed: %v", err)
	}
	if w.Device != "/dev/i2c-5" {
		t.Errorf("Device = %q, want /dev/i2c-5", w.Device)
	}
	if buses["/dev/i2c-0"].probeCalls != 0 {
		t.Errorf("i2c-0 was probed even though I801 matched first")
	}
}

func TestOpenI2CNotFound(t *testing.T) {
	sys := fstest.MapFS{
		"i2c-1/device/name": &fstest.MapFile{Data: []byte("Adapter\n")},
	}
	bus := &fakeSMBus{funcMask: requiredI2CFuncs, status: []byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}}
	_, err := openI2C(sys, func(string, uint16) (smbus, error) { return bus, nil },
		func(time.Duration) {}, config.Period{}, config.Period{})
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("got error %v, want not found", err)
	}
	if !bus.closed {
		t.Error("bus was not closed after failed probe")
	}
}

func TestSMBusBlockFrameChecksum(t *testing.T) {
	// RGB (0, 255, 0) -> cmd=0x02, sum = 0xa0 + 0x01 + 0x02 + 0xff = 0x1a2
	// low byte first: 0xa2, 0x01.
	got := smbusBlockFrame(cmdRGB, 0, 255, 0, 0)
	want := [11]byte{0xa0, 0x01, 0x00, 0x00, 0x02, 0x00, 0xff, 0x00, 0x00, 0xa2, 0x01}
	if got != want {
		t.Errorf("smbusBlockFrame = %x, want %x", got, want)
	}
}

func TestI2CWriteFrames(t *testing.T) {
	bus := &fakeSMBus{}
	w := &I2C{
		Device: "/dev/i2c-1",
		Blink:  config.Period{On: 500 * time.Millisecond, Off: 250 * time.Millisecond},
		Breath: config.Period{On: 2000 * time.Millisecond, Off: 1500 * time.Millisecond},
		bus:    bus,
		sleep:  func(time.Duration) {},
	}
	ctx := context.Background()

	// Off look writes only cmdOnOff(0).
	if err := w.Write(ctx, Disk(1), rules.Look{}); err != nil {
		t.Fatalf("Write off failed: %v", err)
	}
	wantOff := smbusBlockFrame(cmdOnOff, 0, 0, 0, 0)
	if len(bus.writes) != 1 || bus.writes[0].cmd != ledIDs[Disk(1)] || !bytes.Equal(bus.writes[0].data, wantOff[:]) {
		t.Fatalf("off writes = %+v, want cmd=%d data=%x", bus.writes, ledIDs[Disk(1)], wantOff)
	}

	// Blink look writes on, rgb, brightness, blink (tTotal=750=0x02ee, tOn=500=0x01f4).
	bus.writes = nil
	blinkLook := rules.Look{Color: rules.Color{R: 255, G: 128, B: 0}, Effect: rules.Blink, Brightness: 128}
	if err := w.Write(ctx, Netdev, blinkLook); err != nil {
		t.Fatalf("Write blink failed: %v", err)
	}
	wantBlink := [][11]byte{
		smbusBlockFrame(cmdOnOff, 1, 0, 0, 0),
		smbusBlockFrame(cmdRGB, 255, 128, 0, 0),
		smbusBlockFrame(cmdBrightness, 128, 0, 0, 0),
		smbusBlockFrame(cmdBlink, 0x02, 0xee, 0x01, 0xf4),
	}
	if len(bus.writes) != len(wantBlink) {
		t.Fatalf("blink wrote %d frames, want %d", len(bus.writes), len(wantBlink))
	}
	for i, want := range wantBlink {
		if bus.writes[i].cmd != ledIDs[Netdev] || !bytes.Equal(bus.writes[i].data, want[:]) {
			t.Errorf("frame %d = (cmd=%d %x), want (cmd=%d %x)", i, bus.writes[i].cmd, bus.writes[i].data, ledIDs[Netdev], want)
		}
	}

	// Retries until ack == 1.
	bus.writes = nil
	bus.acks = []byte{0, 0, 1}
	bus.ackIdx = 0
	if err := w.Write(ctx, Power, rules.Look{}); err != nil {
		t.Fatalf("Write with retry failed: %v", err)
	}
	if len(bus.writes) != 3 {
		t.Errorf("retry attempts = %d, want 3", len(bus.writes))
	}

	// Exhausted retries return stable per-LED error.
	bus.acks = []byte{0}
	bus.ackIdx = 0
	err1 := w.Write(ctx, Disk(2), rules.Look{})
	bus.ackIdx = 0
	err2 := w.Write(ctx, Disk(2), blinkLook)
	if err1 == nil || err2 == nil {
		t.Fatalf("expected errors on rejected ack, got %v / %v", err1, err2)
	}
	if err1.Error() != err2.Error() {
		t.Errorf("errors differ across looks: %q vs %q", err1, err2)
	}
}
