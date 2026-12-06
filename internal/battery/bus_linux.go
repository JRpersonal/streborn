//go:build linux

package battery

import (
	"fmt"
	"os"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	batteryAddr = 0x0b   // the SBS address
	i2cRDWR     = 0x0707 // ioctl: one combined transfer
	i2cMRD      = 0x0001 // message flag: read
)

// i2cMsg and i2cRdwr mirror the kernel's struct i2c_msg and
// struct i2c_rdwr_ioctl_data; Go's alignment matches C's here.
type i2cMsg struct {
	addr  uint16
	flags uint16
	len   uint16
	buf   uintptr
}

type i2cRdwr struct {
	msgs  uintptr
	nmsgs uint32
}

// busMu keeps two reads of ours from interleaving. The kernel serialises the
// transfers themselves, also against Bose's BatteryMonitor on the same bus.
var busMu sync.Mutex

// readBus opens the bus, reads the registers and closes it again: one read
// every couple of minutes does not earn a descriptor held for good.
func readBus(now time.Time) (Reading, error) {
	busMu.Lock()
	defer busMu.Unlock()
	f, err := os.OpenFile(busPath, os.O_RDWR, 0)
	if err != nil {
		return Reading{}, fmt.Errorf("battery: open bus: %w", err)
	}
	defer f.Close()
	return decode(func(reg byte) (uint16, error) { return readWord(f.Fd(), reg) }, now)
}

// readWord is the SMBus "read word": the register number out, two bytes back,
// in one transfer with a repeated start, so nothing can slip in between.
func readWord(fd uintptr, reg byte) (uint16, error) {
	out := [1]byte{reg}
	var in [2]byte
	msgs := [2]i2cMsg{
		{addr: batteryAddr, len: 1, buf: uintptr(unsafe.Pointer(&out[0]))},
		{addr: batteryAddr, flags: i2cMRD, len: 2, buf: uintptr(unsafe.Pointer(&in[0]))},
	}
	data := i2cRdwr{msgs: uintptr(unsafe.Pointer(&msgs[0])), nmsgs: 2}
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, i2cRDWR, uintptr(unsafe.Pointer(&data))); errno != 0 {
		// The address was not acknowledged: nobody answers on the bus. Kept
		// apart from every other failure (ErrNoAnswer); the text is the same.
		if errno == syscall.EREMOTEIO || errno == syscall.ENXIO {
			return 0, NoAnswer(reg, errno)
		}
		return 0, fmt.Errorf("battery: read register 0x%02x: %w", reg, errno)
	}
	return uint16(in[0]) | uint16(in[1])<<8, nil
}
