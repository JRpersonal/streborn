//go:build linux

package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// startCarrierWatch opens the rtnetlink link listener and records every
// carrier change until ctx ends. A socket that cannot be opened leaves a log
// that knows nothing, and the lease recovery falls back to its ticks.
func startCarrierWatch(ctx context.Context, logger *slog.Logger) *carrierLog {
	c := &carrierLog{}
	fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_RAW|unix.SOCK_NONBLOCK|unix.SOCK_CLOEXEC, unix.NETLINK_ROUTE)
	if err != nil {
		logger.Info("wifi carrier watch: no link listener, outages are measured on the 5-minute check", "err", err)
		return c
	}
	if err := unix.Bind(fd, &unix.SockaddrNetlink{Family: unix.AF_NETLINK, Groups: unix.RTMGRP_LINK}); err != nil {
		_ = unix.Close(fd)
		logger.Info("wifi carrier watch: no link listener, outages are measured on the 5-minute check", "err", err)
		return c
	}
	// A non-blocking descriptor goes through the runtime poller, so the read
	// below parks the goroutine without a thread and Close wakes it.
	f := os.NewFile(uintptr(fd), "rtnetlink")
	seedCarrier(c, time.Now())
	c.mu.Lock()
	c.running = true
	c.mu.Unlock()
	go func() {
		<-ctx.Done()
		_ = f.Close()
	}()
	go func() {
		buf := make([]byte, 16<<10)
		for {
			n, err := f.Read(buf)
			if err != nil {
				if errors.Is(err, os.ErrClosed) || ctx.Err() != nil {
					return
				}
				if errors.Is(err, syscall.ENOBUFS) {
					// The kernel dropped messages: the next one carries the
					// current flags again, so nothing is stuck.
					continue
				}
				logger.Info("wifi carrier watch: link listener stopped, outages are measured on the 5-minute check", "err", err)
				c.mu.Lock()
				c.running = false
				c.mu.Unlock()
				_ = f.Close()
				return
			}
			now := time.Now()
			for _, ev := range parseLinkMessages(buf[:n]) {
				c.note(ev.Iface, ev.Up, now)
			}
		}
	}()
	return c
}

// seedCarrier records the state every interface is in right now.
func seedCarrier(c *carrierLog, now time.Time) {
	ifs, err := net.Interfaces()
	if err != nil {
		return
	}
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		c.seed(ifc.Name, ifc.Flags&net.FlagUp != 0 && ifc.Flags&net.FlagRunning != 0, now)
	}
}
