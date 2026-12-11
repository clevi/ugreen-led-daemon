//go:build linux

package leds

import (
	"fmt"
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

// Linux <linux/i2c-dev.h> and <linux/i2c.h> constants.
const (
	ioctlI2CSlave = 0x0703
	ioctlI2CFuncs = 0x0705
	ioctlI2CSMBus = 0x0720

	smbusWrite = 0
	smbusRead  = 1

	smbusByteData     = 2
	smbusBlockData    = 5
	smbusI2CBlockData = 8

	smbusBlockMax = 32
)

// smbusIoctlData matches struct i2c_smbus_ioctl_data in <linux/i2c-dev.h>.
type smbusIoctlData struct {
	readWrite uint8
	command   uint8
	_         [2]byte
	size      uint32
	data      *[smbusBlockMax + 2]byte
}

type linuxI2C struct {
	f *os.File
}

func openLinuxI2C(devPath string, addr uint16) (smbus, error) {
	f, err := os.OpenFile(devPath, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), ioctlI2CSlave, uintptr(addr)); errno != 0 {
		_ = f.Close()
		return nil, fmt.Errorf("I2C_SLAVE 0x%02x on %s: %w", addr, devPath, errno)
	}
	return &linuxI2C{f: f}, nil
}

func (b *linuxI2C) funcs() (uint64, error) {
	// I2C_FUNCS takes a pointer to C unsigned long (uintptr on Linux).
	var mask uintptr
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, b.f.Fd(), ioctlI2CFuncs, uintptr(unsafe.Pointer(&mask)))
	runtime.KeepAlive(&mask)
	if errno != 0 {
		return 0, fmt.Errorf("I2C_FUNCS: %w", errno)
	}
	return uint64(mask), nil
}

func (b *linuxI2C) smbusXfer(rw, cmd uint8, size uint32, buf *[smbusBlockMax + 2]byte) error {
	arg := smbusIoctlData{
		readWrite: rw,
		command:   cmd,
		size:      size,
		data:      buf,
	}
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, b.f.Fd(), ioctlI2CSMBus, uintptr(unsafe.Pointer(&arg)))
	runtime.KeepAlive(&arg)
	runtime.KeepAlive(buf)
	if errno != 0 {
		return errno
	}
	return nil
}

func (b *linuxI2C) readI2CBlock(cmd byte, length int) ([]byte, error) {
	if length < 0 || length > smbusBlockMax {
		return nil, fmt.Errorf("invalid block read length %d", length)
	}
	var buf [smbusBlockMax + 2]byte
	buf[0] = byte(length)
	if err := b.smbusXfer(smbusRead, cmd, smbusI2CBlockData, &buf); err != nil {
		return nil, err
	}
	out := make([]byte, length)
	copy(out, buf[1:1+length])
	return out, nil
}

func (b *linuxI2C) writeSMBusBlock(cmd byte, data []byte) error {
	if len(data) > smbusBlockMax {
		return fmt.Errorf("invalid block write length %d", len(data))
	}
	var buf [smbusBlockMax + 2]byte
	buf[0] = byte(len(data))
	copy(buf[1:], data)
	return b.smbusXfer(smbusWrite, cmd, smbusBlockData, &buf)
}

func (b *linuxI2C) readByte(cmd byte) (byte, error) {
	var buf [smbusBlockMax + 2]byte
	if err := b.smbusXfer(smbusRead, cmd, smbusByteData, &buf); err != nil {
		return 0, err
	}
	return buf[0], nil
}

func (b *linuxI2C) close() error {
	return b.f.Close()
}
