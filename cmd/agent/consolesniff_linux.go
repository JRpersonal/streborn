//go:build linux

package main

import (
	"net"
	"os"
	"sync/atomic"
	"syscall"

	"golang.org/x/sys/unix"
)

// linkCapture is a passive AF_PACKET socket on one interface. It is opened
// for IPv4 only (the kernel hands the agent no other frame type), without
// promiscuous mode or any other change to the interface, and it never sends.
type linkCapture struct {
	f      *os.File
	rc     syscall.RawConn
	closed atomic.Bool
}

func htons(v uint16) uint16 { return v<<8 | v>>8 }

// openLinkCapture opens the capture. It needs CAP_NET_RAW, which the agent
// has as root on the speaker.
func openLinkCapture(iface string) (packetSource, error) {
	ifc, err := net.InterfaceByName(iface)
	if err != nil {
		return nil, err
	}
	proto := htons(unix.ETH_P_IP)
	fd, err := unix.Socket(unix.AF_PACKET, unix.SOCK_DGRAM|unix.SOCK_NONBLOCK|unix.SOCK_CLOEXEC, int(proto))
	if err != nil {
		return nil, os.NewSyscallError("socket", err)
	}
	if err := unix.Bind(fd, &unix.SockaddrLinklayer{Protocol: proto, Ifindex: ifc.Index}); err != nil {
		_ = unix.Close(fd)
		return nil, os.NewSyscallError("bind", err)
	}
	// A small receive buffer: when the agent falls behind, the kernel drops
	// the copies meant for the recorder, never the console's own packets.
	_ = unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_RCVBUF, 64<<10)
	// The non-blocking descriptor joins Go's poller, so a read waits without
	// holding a thread and Close wakes it.
	f := os.NewFile(uintptr(fd), "packet:"+iface)
	rc, err := f.SyscallConn()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return &linkCapture{f: f, rc: rc}, nil
}

func (c *linkCapture) Read(buf []byte) (int, error) {
	if c.closed.Load() {
		return 0, os.ErrClosed
	}
	var n int
	var rerr error
	err := c.rc.Read(func(fd uintptr) bool {
		n, rerr = unix.Read(int(fd), buf)
		return rerr != unix.EAGAIN
	})
	if c.closed.Load() {
		return 0, os.ErrClosed
	}
	if err != nil {
		return 0, err
	}
	if rerr != nil {
		return 0, rerr
	}
	return n, nil
}

func (c *linkCapture) Close() error {
	if c.closed.Swap(true) {
		return nil
	}
	return c.f.Close()
}
