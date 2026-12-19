package main

// Carrier changes of the Wi-Fi interface, as the kernel reports them.
//
// The Wi-Fi lease recovery (wifilease.go) looks at the interface on the
// 5-minute network forensics tick, so on its own it can only say that the
// carrier was missing on one tick and back on the next. Field case (ST10 +
// ST30, agent v1.16.0, 2026-12-12): it logged "associated again,
// noCarrierFor=5m0s" while the firmware's own log showed the speaker
// associated again about a minute after it dropped, four minutes before that
// line. The 5 minutes were the tick spacing, not the outage.
//
// So the agent listens for the kernel's link notifications (rtnetlink,
// RTMGRP_LINK) and records when each interface lost and regained carrier. A
// blocked read costs nothing while the link is quiet; there is no timer and
// nothing is written to NAND. Where the listener cannot be opened (not Linux,
// or a refused socket), the lease recovery falls back to the bounds the ticks
// give and says that it is a 5-minute check.

import (
	"encoding/binary"
	"sync"
	"time"
)

// carrierOutageKeep bounds the ended outages kept per interface.
const carrierOutageKeep = 8

// carrierOutage is one stretch without carrier that has ended.
type carrierOutage struct {
	From time.Time
	To   time.Time
	// FromStart is set when the interface had no carrier already when the
	// listener started: the outage began at From or earlier.
	FromStart bool
}

// carrierView is what the listener knows about one interface.
type carrierView struct {
	// Known is false when no listener runs or it has never seen the
	// interface; the rest is then empty.
	Known bool
	Up    bool
	// DownSince is when the current outage began (Up false), FromStart as in
	// carrierOutage.
	DownSince     time.Time
	DownFromStart bool
	// Outages are the ended ones, oldest first.
	Outages []carrierOutage
}

// carrierLog is the listener's record. The zero value knows nothing.
type carrierLog struct {
	mu      sync.Mutex
	running bool
	ifs     map[string]*carrierState
}

type carrierState struct {
	up            bool
	downSince     time.Time
	downFromStart bool
	outages       []carrierOutage
}

// seed records the state an interface was in when the listener started.
func (c *carrierLog) seed(iface string, up bool, at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ifs == nil {
		c.ifs = map[string]*carrierState{}
	}
	if _, ok := c.ifs[iface]; ok {
		return
	}
	st := &carrierState{up: up}
	if !up {
		st.downSince, st.downFromStart = at, true
	}
	c.ifs[iface] = st
}

// note records one kernel report of the interface's carrier. Repeats of the
// same state change nothing: the kernel sends a link message for every flag
// change and, with wireless extensions, for scan events too.
func (c *carrierLog) note(iface string, up bool, at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ifs == nil {
		c.ifs = map[string]*carrierState{}
	}
	st, ok := c.ifs[iface]
	if !ok {
		st = &carrierState{up: true}
		c.ifs[iface] = st
		if !up {
			st.up, st.downSince = false, at
		}
		return
	}
	switch {
	case st.up && !up:
		st.up, st.downSince, st.downFromStart = false, at, false
	case !st.up && up:
		st.outages = append(st.outages, carrierOutage{From: st.downSince, To: at, FromStart: st.downFromStart})
		if len(st.outages) > carrierOutageKeep {
			st.outages = st.outages[len(st.outages)-carrierOutageKeep:]
		}
		st.up, st.downSince, st.downFromStart = true, time.Time{}, false
	}
}

// view returns what is known about iface.
func (c *carrierLog) view(iface string) carrierView {
	if c == nil {
		return carrierView{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	st, ok := c.ifs[iface]
	if !c.running || !ok {
		return carrierView{}
	}
	return carrierView{
		Known: true, Up: st.up, DownSince: st.downSince, DownFromStart: st.downFromStart,
		Outages: append([]carrierOutage(nil), st.outages...),
	}
}

// lastCarrierChange is when the interface last lost or regained its carrier:
// now while it has none, the end of the newest outage otherwise, zero when
// nothing is known or it never changed.
func lastCarrierChange(v carrierView, now time.Time) time.Time {
	if !v.Known {
		return time.Time{}
	}
	if !v.Up {
		return now
	}
	if n := len(v.Outages); n > 0 {
		return v.Outages[n-1].To
	}
	return time.Time{}
}

// Link message parsing. Netlink speaks the host's byte order.
const (
	nlmsgHdrLen   = 16
	ifinfomsgLen  = 16
	rtmNewLink    = 16
	rtmDelLink    = 17
	iflaIfname    = 3
	iffUp         = 0x1
	iffRunning    = 0x40
	nlmsgAlignTo  = 4
	rtaHdrLen     = 4
	rtaAlignTo    = 4
	nlmsgDoneType = 3
)

// linkEvent is one interface's carrier state from one link message.
type linkEvent struct {
	Iface string
	Up    bool
}

func nlAlign(n, to int) int { return (n + to - 1) &^ (to - 1) }

// parseLinkMessages reads the RTM_NEWLINK / RTM_DELLINK messages in one
// netlink datagram. Carrier is IFF_UP and IFF_RUNNING, the same test the
// lease observation makes; a removed interface has none. Anything malformed
// ends the parse; what was read before it is kept.
func parseLinkMessages(b []byte) []linkEvent {
	var out []linkEvent
	ne := binary.NativeEndian
	for len(b) >= nlmsgHdrLen {
		msgLen := int(ne.Uint32(b[0:4]))
		typ := ne.Uint16(b[4:6])
		if msgLen < nlmsgHdrLen || msgLen > len(b) {
			break
		}
		if typ == nlmsgDoneType {
			break
		}
		if (typ == rtmNewLink || typ == rtmDelLink) && msgLen >= nlmsgHdrLen+ifinfomsgLen {
			body := b[nlmsgHdrLen:msgLen]
			flags := ne.Uint32(body[8:12])
			name := ""
			attrs := body[ifinfomsgLen:]
			for len(attrs) >= rtaHdrLen {
				aLen := int(ne.Uint16(attrs[0:2]))
				aType := ne.Uint16(attrs[2:4])
				if aLen < rtaHdrLen || aLen > len(attrs) {
					break
				}
				if aType == iflaIfname {
					v := attrs[rtaHdrLen:aLen]
					for i, ch := range v {
						if ch == 0 {
							v = v[:i]
							break
						}
					}
					name = string(v)
				}
				next := nlAlign(aLen, rtaAlignTo)
				if next >= len(attrs) {
					break
				}
				attrs = attrs[next:]
			}
			if name != "" {
				up := typ == rtmNewLink && flags&iffUp != 0 && flags&iffRunning != 0
				out = append(out, linkEvent{Iface: name, Up: up})
			}
		}
		next := nlAlign(msgLen, nlmsgAlignTo)
		if next >= len(b) {
			break
		}
		b = b[next:]
	}
	return out
}
