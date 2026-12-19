//go:build linux

package main

import (
	"net"
	"os"
	"sync/atomic"
	"syscall"

	"golang.org/x/sys/unix"
)

// linkCapture is a passive AF_PACKET socket on one interface. It listens for
// every protocol, because Linux hands the frames an interface SENDS only to
// such sockets, and the console's answers are exactly those (#2091). It stays
// bound to that one interface, does not switch on promiscuous mode or change
// anything else on the interface, and it never sends. Frames that are not
// IPv4 come back as dirSkip and are not parsed.
type linkCapture struct {
	f       *os.File
	rc      syscall.RawConn
	ifindex int
	closed  atomic.Bool
}

func htons(v uint16) uint16 { return v<<8 | v>>8 }

// openLinkCapture opens the capture. It needs CAP_NET_RAW, which the agent
// has as root on the speaker.
func openLinkCapture(iface string) (packetSource, error) {
	ifc, err := net.InterfaceByName(iface)
	if err != nil {
		return nil, err
	}
	// Protocol 0 at socket() receives nothing; the bind below turns on all
	// protocols for this one interface only, so no frame of another
	// interface is ever queued in between.
	fd, err := unix.Socket(unix.AF_PACKET, unix.SOCK_DGRAM|unix.SOCK_NONBLOCK|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, os.NewSyscallError("socket", err)
	}
	if err := unix.Bind(fd, &unix.SockaddrLinklayer{Protocol: htons(unix.ETH_P_ALL), Ifindex: ifc.Index}); err != nil {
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
	return &linkCapture{f: f, rc: rc, ifindex: ifc.Index}, nil
}

// Read returns the next frame (without its link-layer header) and the way it
// went. recvfrom supplies the sockaddr_ll with the ethertype and the packet
// type the direction is read from.
func (c *linkCapture) Read(buf []byte) (int, linkDir, error) {
	if c.closed.Load() {
		return 0, dirSkip, os.ErrClosed
	}
	var n int
	var from unix.Sockaddr
	var rerr error
	err := c.rc.Read(func(fd uintptr) bool {
		n, from, rerr = unix.Recvfrom(int(fd), buf, 0)
		return rerr != unix.EAGAIN
	})
	if c.closed.Load() {
		return 0, dirSkip, os.ErrClosed
	}
	if err != nil {
		return 0, dirSkip, err
	}
	if rerr != nil {
		return 0, dirSkip, rerr
	}
	ll, ok := from.(*unix.SockaddrLinklayer)
	if !ok || ll.Ifindex != c.ifindex {
		return n, dirSkip, nil
	}
	// sll_protocol is in network byte order; x/sys passes it through as is.
	return n, classifyFrame(htons(ll.Protocol), ll.Pkttype), nil
}

func (c *linkCapture) Close() error {
	if c.closed.Swap(true) {
		return nil
	}
	return c.f.Close()
}
