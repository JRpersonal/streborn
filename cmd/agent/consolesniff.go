package main

import (
	"context"
	"encoding/binary"
	"errors"
	"log/slog"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// console_traffic: what the screen side of a console looks up and connects to.
//
// A Lifestyle 650 console hangs on its "Loading" page (discussion #2091). Its
// screen computer sits behind the SoundTouch part on a two-address USB network
// (usb0): the SoundTouch part hands it an address and answers its name
// lookups with the firmware's dnsmasq. That dnsmasq reads /etc/hosts once, when
// it starts, which is before STR writes its hosts block, and nothing told it to
// read the file again: so it answered the console with the REAL public
// addresses of the Bose cloud names, never with STR's 127.0.0.1 (which on the
// console would be the console's own loopback anyway). The first recordings
// showed exactly that: the console connects to the dead cloud on 443 and gets
// 401 and 404 back. consolecloud.go is the experiment that follows from it.
// Which names the screen side asks for, and where it then tries to connect, is
// invisible from the home network, because the SoundTouch part masquerades it.
// The connection table (internal_link.flows) turned out not to exist on that
// kernel.
//
// So the agent listens on that one link, passively, with a packet socket:
// nothing is sent, no firewall rule, no dnsmasq setting and no interface flag
// is changed. It keeps, per name and per destination, a counter and the last
// outcome, logs each new one once, and hands the table to the diagnostic.
//
// The socket has to see both directions. The questions and connection
// attempts are frames the module receives from the console; the answers
// (dnsmasq's reply, the SYN-ACK or RST, forwarded from the internet or sent by
// the module itself) are frames the module SENDS on the link. Linux mirrors a
// sent frame only to packet sockets that listen for every protocol, so a
// socket opened for IPv4 alone saw every question and no answer, and marked
// everything "no-answer" (#2091). Each frame therefore carries the direction
// the kernel reports for it, and observe only believes a console-sent packet
// that arrived and a console-bound packet that left: that also keeps a frame
// the kernel reports twice (loopback) from counting twice.
//
// Like internal_link it names every address by its side (module, console,
// lan, internet, loopback), never by its number: the anonymiser folds them all
// onto one placeholder, and "the answer was the console's own loopback" is the
// fact this recorder exists to show.

const (
	// consoleMaxNames and consoleMaxDests bound the tables (256 entries in
	// all). Beyond them new entries are counted, not kept.
	consoleMaxNames = 128
	consoleMaxDests = 128
	// consoleMaxIPNames bounds the address-to-name memory that labels a
	// connection with the name the console looked up before it.
	consoleMaxIPNames = 256
	// consoleNoAnswerAfter is how long a query or a connection attempt may
	// stay unanswered before it counts as "no-answer". It is judged lazily,
	// when the next packet arrives or a diagnostic is taken: no timer.
	consoleNoAnswerAfter = 3 * time.Second
	// consoleLogBurst and consoleLogRefill rate-limit the INFO lines: a burst
	// of 40, then one line per 15 s.
	consoleLogBurst  = 40
	consoleLogRefill = 15 * time.Second
	// consoleBusyBatch packets arriving faster than consoleBusyWindow, for
	// consoleBusyStrikes batches in a row, switch the recorder off: the link
	// carries bulk traffic and copying every packet would cost the weak CPU
	// more than the diagnosis is worth.
	consoleBusyBatch   = 512
	consoleBusyWindow  = time.Second
	consoleBusyStrikes = 10
	// consoleMaxReadErrors in a row (no packet in between) end the recorder.
	consoleMaxReadErrors = 50
)

// consoleNameRow is one name the console looked up, per record type.
type consoleNameRow struct {
	Name      string    `json:"name"`
	Type      string    `json:"type"`
	Queries   int       `json:"queries"`
	Answers   int       `json:"answers"`
	NoAnswer  int       `json:"noAnswer,omitempty"`
	Answer    string    `json:"answer"`
	FirstSeen time.Time `json:"firstSeen"`
	LastSeen  time.Time `json:"lastSeen"`

	seq          int
	pending      bool
	pendingSince time.Time
	logged       string
}

// consoleDestRow is one destination the console started a conversation with:
// a name it looked up before (with the port and protocol), or, when it looked
// up none, an address (side, port, protocol). Keyed by name, a name served by
// a content network from many addresses stays one row instead of filling the
// table with one row per address.
type consoleDestRow struct {
	Proto       string    `json:"proto"`
	To          string    `json:"to"`
	Name        string    `json:"name,omitempty"`
	Port        int       `json:"port"`
	Attempts    int       `json:"attempts"`
	Replies     int       `json:"replies"`
	Resets      int       `json:"resets,omitempty"`
	Unreachable int       `json:"unreachable,omitempty"`
	NoAnswer    int       `json:"noAnswer,omitempty"`
	Result      string    `json:"result"`
	FirstSeen   time.Time `json:"firstSeen"`
	LastSeen    time.Time `json:"lastSeen"`

	// BytesOut and BytesIn are the payload bytes (TCP or UDP, headers not
	// counted) the console sent to this destination and got back from it
	// (#2091 measurement round): whether the console sends a request at all,
	// and how much comes back.
	BytesOut uint64 `json:"bytesOut"`
	BytesIn  uint64 `json:"bytesIn"`
	// TLSAppOut and TLSAppIn count TCP segments that begin with a TLS
	// application-data record (0x17 0x03): after the handshake that is the
	// HTTP request and its answer. The console offers TLS 1.2 only, where
	// the handshake itself never travels in such records. TLSAlertOut and
	// TLSAlertIn count segments that begin with a TLS alert record (0x15
	// 0x03), such as a refused certificate.
	TLSAppOut   int `json:"tlsAppOut,omitempty"`
	TLSAppIn    int `json:"tlsAppIn,omitempty"`
	TLSAlertOut int `json:"tlsAlertOut,omitempty"`
	TLSAlertIn  int `json:"tlsAlertIn,omitempty"`
	// ConnsWithRequest and ConnsNoRequest split the TCP connections seen
	// from their SYN to their FIN or RST: the first carried at least one
	// application-data record from the console, the second ended without
	// one. ConnsOpen are the ones still running when the diagnostic was
	// taken.
	ConnsWithRequest int `json:"connsWithRequest,omitempty"`
	ConnsNoRequest   int `json:"connsNoRequest,omitempty"`
	ConnsOpen        int `json:"connsOpen,omitempty"`

	seq          int
	pending      bool
	pendingSince time.Time
	logged       string
	broadcast    bool
	ip           [4]byte
}

// consoleConnKey names one TCP connection of the console by the console's own
// port and the remote end.
type consoleConnKey struct {
	cport uint16
	ip    [4]byte
	port  uint16
}

// consoleConn is one TCP connection followed from its SYN.
type consoleConn struct {
	row     *consoleDestRow
	request bool
}

// consoleMaxConns bounds the connections followed at once. Beyond it new
// connections still count bytes on their row, but are not split into
// connsWithRequest and connsNoRequest.
const consoleMaxConns = 256

// tlsRecordStart reports which TLS record type a segment's payload begins
// with: 0x17 application data, 0x15 alert, 0 for anything else.
func tlsRecordStart(p []byte) byte {
	if len(p) < 5 || p[1] != 0x03 {
		return 0
	}
	switch p[0] {
	case 0x17, 0x15:
		return p[0]
	}
	return 0
}

// consoleTrafficSnapshot is the console_traffic part of internal_link.
type consoleTrafficSnapshot struct {
	// State says whether the recorder runs, and why not if it does not.
	State      string     `json:"state"`
	Iface      string     `json:"iface,omitempty"`
	Since      *time.Time `json:"since,omitempty"`
	LastPacket *time.Time `json:"lastPacket,omitempty"`
	Packets    uint64     `json:"packets"`
	// PacketsIn and PacketsOut split Packets by direction (received from the
	// console, sent towards it); they compare to the link's rx and tx counts.
	PacketsIn  uint64 `json:"packetsIn"`
	PacketsOut uint64 `json:"packetsOut"`
	// BytesFromConsole and BytesToConsole are the TCP and UDP payload bytes
	// of the console's conversations, all destinations together.
	BytesFromConsole uint64           `json:"bytesFromConsole"`
	BytesToConsole   uint64           `json:"bytesToConsole"`
	ConnsUntracked   uint64           `json:"connsUntracked,omitempty"`
	Dropped          uint64           `json:"droppedFull,omitempty"`
	Names            []consoleNameRow `json:"names"`
	Dests            []consoleDestRow `json:"destinations"`
}

type consoleDestKey struct {
	proto uint8
	ip    [4]byte
	port  uint16
	// name, when set, replaces ip: the row stands for every address the name
	// resolved to.
	name string
}

// consoleMaxDestAliases bounds the address-to-row memory that lets an answer
// from one address find the row of the name it was reached by.
const consoleMaxDestAliases = 512

// consoleRecorder aggregates the packets seen on the console link.
type consoleRecorder struct {
	mu sync.Mutex

	state string
	iface string
	since time.Time
	last  time.Time

	view                 netView
	netw, mask, self, bc uint32
	linkSet              bool

	packets    uint64
	packetsIn  uint64
	packetsOut uint64
	bytesFrom  uint64
	bytesTo    uint64
	dropped    uint64
	conns      map[consoleConnKey]*consoleConn
	connsLost  uint64
	seq        int
	names      map[string]*consoleNameRow
	dests      map[consoleDestKey]*consoleDestRow
	ipNames    map[[4]byte]string
	// destAlias maps the address form of a key to the row the attempt went
	// to, so a reply finds a name-keyed row even when the address has been
	// handed out for another name in between.
	destAlias map[consoleDestKey]*consoleDestRow

	lastSweep time.Time

	logger     *slog.Logger
	tokens     float64
	refilledAt time.Time
	suppressed int

	busyMark    time.Time
	busyCount   int
	busyStrikes int
}

func newConsoleRecorder() *consoleRecorder {
	return &consoleRecorder{
		state:     "not started",
		names:     map[string]*consoleNameRow{},
		dests:     map[consoleDestKey]*consoleDestRow{},
		ipNames:   map[[4]byte]string{},
		destAlias: map[consoleDestKey]*consoleDestRow{},
		conns:     map[consoleConnKey]*consoleConn{},
		tokens:    consoleLogBurst,
	}
}

// consoleRec is the agent's one recorder; internal_link reads it.
var consoleRec = newConsoleRecorder()

func ip4u(ip net.IP) uint32 {
	if v4 := ip.To4(); v4 != nil {
		return binary.BigEndian.Uint32(v4)
	}
	return 0
}

// start points the recorder at one link. view supplies the sides.
func (r *consoleRecorder) start(view netView, link linkNet, logger *slog.Logger, now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.view = view
	r.iface = link.name
	r.mask = binary.BigEndian.Uint32(net.IP(link.ipn.Mask).To4())
	r.netw = ip4u(link.ipn.IP) & r.mask
	r.self = ip4u(link.self)
	r.bc = r.netw | ^r.mask
	r.linkSet = true
	r.logger = logger
	r.since = now
	r.refilledAt = now
	r.state = "recording on " + link.name
}

func (r *consoleRecorder) setState(s string) {
	r.mu.Lock()
	r.state = s
	r.mu.Unlock()
}

// isConsole reports whether a is the console's address on the link: inside
// the link's network, and neither the module, the network nor the broadcast
// address.
func (r *consoleRecorder) isConsole(a uint32) bool {
	return a&r.mask == r.netw && a != r.self && a != r.netw && a != r.bc
}

// side names an address the console talks to.
func (r *consoleRecorder) side(ip [4]byte) string {
	return r.view.whereIP(net.IP(ip[:]))
}

// answerSide names an address a name lookup returned. Loopback is the
// console's OWN loopback here, which is what STR's hosts entries hand out.
func (r *consoleRecorder) answerSide(ip [4]byte) string {
	switch {
	case ip[0] == 127:
		return "loopback"
	case ip == [4]byte{}:
		return "zero"
	}
	s := r.side(ip)
	if strings.HasPrefix(s, "console:") {
		return "console"
	}
	return s
}

// linkDir is the way a frame crossed the console link, seen from the module.
type linkDir uint8

const (
	// dirSkip is a frame the recorder does not look at: not IPv4, or a copy
	// the kernel reports for another reason (another host's frame, a looped
	// multicast).
	dirSkip linkDir = iota
	// dirIn is a frame the module received on the link: the console sent it.
	dirIn
	// dirOut is a frame the module sent on the link: towards the console.
	dirOut
)

// Packet types and the IPv4 protocol number as a Linux packet socket reports
// them in sockaddr_ll (linux/if_packet.h, linux/if_ether.h). They live here,
// not in the Linux file, so the classification is tested on every platform.
const (
	pktHost      = 0 // PACKET_HOST: addressed to the module
	pktBroadcast = 1 // PACKET_BROADCAST
	pktMulticast = 2 // PACKET_MULTICAST
	pktOtherHost = 3 // PACKET_OTHERHOST: only in promiscuous mode
	pktOutgoing  = 4 // PACKET_OUTGOING: the module sent it
	pktLoopback  = 5 // PACKET_LOOPBACK: an own multicast looped back
	ethPIPv4     = 0x0800
)

// classifyFrame maps what the kernel reports for a captured frame (the
// ethertype in host byte order and the packet type) to its direction on the
// link. Only IPv4 is kept. An outgoing frame is the module talking to the
// console: dnsmasq's answers and the SYN-ACK or RST of a connection.
func classifyFrame(proto uint16, pkttype uint8) linkDir {
	if proto != ethPIPv4 {
		return dirSkip
	}
	switch pkttype {
	case pktHost, pktBroadcast, pktMulticast:
		return dirIn
	case pktOutgoing:
		return dirOut
	}
	return dirSkip
}

// observe takes one IPv4 packet seen on the link and the way it went. It
// returns quickly for everything that does not start or answer a
// conversation of the console.
func (r *consoleRecorder) observe(pkt []byte, dir linkDir, now time.Time) {
	if dir != dirIn && dir != dirOut {
		return
	}
	if len(pkt) < 20 || pkt[0]>>4 != 4 {
		return
	}
	proto := pkt[9]
	if proto != 6 && proto != 17 && proto != 1 {
		return
	}
	if binary.BigEndian.Uint16(pkt[6:8])&0x1fff != 0 {
		return // a later fragment carries no header
	}
	if total := int(binary.BigEndian.Uint16(pkt[2:4])); total >= 20 && total < len(pkt) {
		pkt = pkt[:total] // drop link padding
	}
	ihl := int(pkt[0]&0x0f) * 4
	if ihl < 20 || len(pkt) < ihl+8 {
		return
	}
	src := binary.BigEndian.Uint32(pkt[12:16])
	dst := binary.BigEndian.Uint32(pkt[16:20])
	// The L4 length comes from the IP header, so a frame cut short by the
	// read buffer still counts its full payload.
	l4len := int(binary.BigEndian.Uint16(pkt[2:4])) - ihl

	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.linkSet {
		return
	}
	r.packets++
	if dir == dirIn {
		r.packetsIn++
	} else {
		r.packetsOut++
	}
	r.last = now
	// The console's packets arrive, the packets for it leave. A frame seen
	// the other way round is a second copy of one already counted.
	from := dir == dirIn && r.isConsole(src)
	to := dir == dirOut && r.isConsole(dst)
	if !from && !to {
		return
	}
	r.sweepIfDue(now)
	var srcIP, dstIP [4]byte
	copy(srcIP[:], pkt[12:16])
	copy(dstIP[:], pkt[16:20])
	l4 := pkt[ihl:]
	switch proto {
	case 17:
		sport := binary.BigEndian.Uint16(l4[0:2])
		dport := binary.BigEndian.Uint16(l4[2:4])
		payload := l4[8:]
		switch {
		case from && dport == 53:
			if m, ok := parseDNS(payload); ok && !m.response {
				r.dnsQuery(m, now)
			}
		case to && sport == 53:
			if m, ok := parseDNS(payload); ok && m.response {
				r.dnsAnswer(m, now)
			}
		case from && dport <= sport:
			// The console starts a conversation from a port at or above
			// the one it talks to; the reverse is a reply to the module.
			k := consoleDestKey{proto: 17, ip: dstIP, port: dport}
			r.attempt(k, dst == r.bc || dstIP[0] >= 224, now)
			r.countBytes(r.rowFor(k), true, l4len-8)
		case to:
			k := consoleDestKey{proto: 17, ip: srcIP, port: sport}
			r.reply(k, "reply", now)
			r.countBytes(r.rowFor(k), false, l4len-8)
		}
	case 6:
		if len(l4) < 20 {
			return
		}
		sport := binary.BigEndian.Uint16(l4[0:2])
		dport := binary.BigEndian.Uint16(l4[2:4])
		flags := l4[13]
		const syn, rst, ack = 0x02, 0x04, 0x10
		off := int(l4[12]>>4) * 4
		var payload []byte
		if off >= 20 && off <= len(l4) {
			payload = l4[off:]
		}
		plen := l4len - off
		if from {
			if flags&syn != 0 && flags&ack == 0 {
				r.attempt(consoleDestKey{proto: 6, ip: dstIP, port: dport}, false, now)
				r.connOpen(consoleConnKey{cport: sport, ip: dstIP, port: dport}, consoleDestKey{proto: 6, ip: dstIP, port: dport})
			}
			if dport != 53 {
				r.tcpData(consoleConnKey{cport: sport, ip: dstIP, port: dport}, consoleDestKey{proto: 6, ip: dstIP, port: dport}, true, flags, payload, plen)
			}
			if dport == 53 {
				if m, ok := parseDNSTCP(payload); ok && !m.response {
					r.dnsQuery(m, now)
				}
			}
			return
		}
		switch {
		case flags&syn != 0 && flags&ack != 0:
			r.reply(consoleDestKey{proto: 6, ip: srcIP, port: sport}, "syn-ack", now)
		case flags&rst != 0:
			r.reply(consoleDestKey{proto: 6, ip: srcIP, port: sport}, "rst", now)
		}
		if sport != 53 {
			r.tcpData(consoleConnKey{cport: dport, ip: srcIP, port: sport}, consoleDestKey{proto: 6, ip: srcIP, port: sport}, false, flags, payload, plen)
		}
		if sport == 53 {
			if m, ok := parseDNSTCP(payload); ok && m.response {
				r.dnsAnswer(m, now)
			}
		}
	case 1:
		// Destination unreachable (3) or time exceeded (11) for something the
		// console sent: the quoted header names the destination it tried.
		if !to || (l4[0] != 3 && l4[0] != 11) {
			return
		}
		inner := l4[8:]
		if len(inner) < 20 || inner[0]>>4 != 4 {
			return
		}
		iihl := int(inner[0]&0x0f) * 4
		if iihl < 20 || len(inner) < iihl+4 {
			return
		}
		var ip [4]byte
		copy(ip[:], inner[16:20])
		dport := binary.BigEndian.Uint16(inner[iihl+2 : iihl+4])
		r.reply(consoleDestKey{proto: inner[9], ip: ip, port: dport}, "unreachable", now)
	}
}

func (r *consoleRecorder) dnsQuery(m dnsMsg, now time.Time) {
	key := m.qname + "/" + m.qtype
	row := r.names[key]
	if row == nil {
		if len(r.names) >= consoleMaxNames {
			r.dropped++
			return
		}
		r.seq++
		row = &consoleNameRow{Name: r.nameLabel(m), Type: m.qtype, FirstSeen: now, seq: r.seq}
		r.names[key] = row
	}
	row.Queries++
	row.LastSeen = now
	if !row.pending {
		row.pending, row.pendingSince = true, now
	}
}

func (r *consoleRecorder) dnsAnswer(m dnsMsg, now time.Time) {
	key := m.qname + "/" + m.qtype
	row := r.names[key]
	if row == nil {
		if len(r.names) >= consoleMaxNames {
			r.dropped++
			return
		}
		r.seq++
		row = &consoleNameRow{Name: r.nameLabel(m), Type: m.qtype, FirstSeen: now, seq: r.seq}
		r.names[key] = row
	}
	row.Answers++
	row.LastSeen = now
	row.pending = false
	row.Name = r.nameLabel(m)
	row.Answer = r.summariseAnswer(m)
	for _, a := range m.a {
		if _, ok := r.ipNames[a]; ok || len(r.ipNames) < consoleMaxIPNames {
			r.ipNames[a] = row.Name
		}
	}
	r.logName(row, now)
}

// nameLabel is the name as the table shows it. A reverse lookup is shown by
// the side of the address it asks about, and a name that resolves into the
// home network is not shown at all: both would carry the household's own
// addresses or machine names.
func (r *consoleRecorder) nameLabel(m dnsMsg) string {
	if ip, ok := reverseName(m.qname); ok {
		return "reverse lookup of " + r.answerSide(ip)
	}
	if strings.HasSuffix(m.qname, ".in-addr.arpa") {
		return "reverse lookup"
	}
	for _, a := range m.a {
		if r.answerSide(a) == "lan" {
			return "(a home-network name)"
		}
	}
	if !strings.Contains(m.qname, ".") && m.qname != "" {
		return "(a single-label name)"
	}
	if len(m.qname) > 100 {
		return m.qname[:100] + "..."
	}
	return m.qname
}

func (r *consoleRecorder) summariseAnswer(m dnsMsg) string {
	if m.rcode != 0 {
		return rcodeName(m.rcode)
	}
	sides := map[string]bool{}
	for _, a := range m.a {
		sides[r.answerSide(a)] = true
	}
	var parts []string
	if len(sides) > 0 {
		list := make([]string, 0, len(sides))
		for s := range sides {
			list = append(list, s)
		}
		sort.Strings(list)
		parts = append(parts, "A:"+strings.Join(list, "+"))
	}
	if m.aaaa > 0 {
		parts = append(parts, "AAAA")
	}
	if m.cname > 0 {
		parts = append(parts, "CNAME")
	}
	if m.other > 0 {
		parts = append(parts, "other")
	}
	if len(parts) == 0 {
		return "empty"
	}
	return strings.Join(parts, " ")
}

// destKey turns the address form of a key into the one the table uses: by
// name when the console looked one up that resolved to this address.
func (r *consoleRecorder) destKey(k consoleDestKey) consoleDestKey {
	if name := r.ipNames[k.ip]; name != "" {
		return consoleDestKey{proto: k.proto, port: k.port, name: name}
	}
	return k
}

func (r *consoleRecorder) attempt(ipKey consoleDestKey, broadcast bool, now time.Time) {
	k := ipKey
	if !broadcast {
		k = r.destKey(ipKey)
	}
	row := r.dests[k]
	if row == nil {
		if len(r.dests) >= consoleMaxDests {
			r.dropped++
			return
		}
		r.seq++
		proto := "tcp"
		if k.proto == 17 {
			proto = "udp"
		}
		row = &consoleDestRow{Proto: proto, To: r.side(ipKey.ip), Name: k.name, Port: int(k.port), FirstSeen: now, seq: r.seq, broadcast: broadcast, ip: ipKey.ip}
		switch {
		case broadcast:
			row.To = "broadcast"
		case strings.HasPrefix(row.To, "console:"):
			row.To = "console"
		}
		r.dests[k] = row
	}
	if _, ok := r.destAlias[ipKey]; ok || len(r.destAlias) < consoleMaxDestAliases {
		r.destAlias[ipKey] = row
	}
	if row.Name == "" {
		row.Name = r.ipNames[ipKey.ip]
	}
	row.Attempts++
	row.LastSeen = now
	if broadcast {
		row.Result = "sent"
		r.logDest(row, now)
		return
	}
	if !row.pending {
		row.pending, row.pendingSince = true, now
	}
}

// reply records what came back from a destination. A reset or an
// unreachable only counts against an attempt still waiting, so the RST that
// ends a finished connection does not turn a working destination red.
func (r *consoleRecorder) reply(k consoleDestKey, outcome string, now time.Time) {
	row := r.destAlias[k]
	if row == nil {
		row = r.dests[r.destKey(k)]
	}
	if row == nil {
		return
	}
	switch outcome {
	case "rst", "unreachable":
		if !row.pending {
			return
		}
		if outcome == "rst" {
			row.Resets++
		} else {
			row.Unreachable++
		}
	default:
		row.Replies++
	}
	row.pending = false
	row.Result = outcome
	row.LastSeen = now
	r.logDest(row, now)
}

// rowFor finds the destination row a packet belongs to, by the address it
// went to or came from.
func (r *consoleRecorder) rowFor(k consoleDestKey) *consoleDestRow {
	if row := r.destAlias[k]; row != nil {
		return row
	}
	return r.dests[r.destKey(k)]
}

// countBytes adds payload bytes to a row and the totals. out is the console
// sending.
func (r *consoleRecorder) countBytes(row *consoleDestRow, out bool, n int) {
	if n <= 0 {
		return
	}
	if out {
		r.bytesFrom += uint64(n)
	} else {
		r.bytesTo += uint64(n)
	}
	if row == nil {
		return
	}
	if out {
		row.BytesOut += uint64(n)
	} else {
		row.BytesIn += uint64(n)
	}
}

// connOpen starts following a TCP connection at the console's SYN.
func (r *consoleRecorder) connOpen(ck consoleConnKey, dk consoleDestKey) {
	if _, ok := r.conns[ck]; ok {
		return // a retransmitted SYN
	}
	if len(r.conns) >= consoleMaxConns {
		r.connsLost++
		return
	}
	row := r.rowFor(dk)
	if row == nil {
		return
	}
	row.ConnsOpen++
	r.conns[ck] = &consoleConn{row: row}
}

// tcpData counts one TCP segment of a console conversation: its payload, a
// TLS application-data or alert record at its start, and the end of the
// connection on FIN or RST. out is the console sending.
func (r *consoleRecorder) tcpData(ck consoleConnKey, dk consoleDestKey, out bool, flags byte, payload []byte, plen int) {
	const fin, rst = 0x01, 0x04
	c := r.conns[ck]
	var row *consoleDestRow
	if c != nil {
		row = c.row
	} else {
		row = r.rowFor(dk)
	}
	r.countBytes(row, out, plen)
	if row != nil && plen > 0 {
		switch tlsRecordStart(payload) {
		case 0x17:
			if out {
				row.TLSAppOut++
				if c != nil {
					c.request = true
				}
			} else {
				row.TLSAppIn++
			}
		case 0x15:
			if out {
				row.TLSAlertOut++
			} else {
				row.TLSAlertIn++
			}
		}
	}
	if c != nil && flags&(fin|rst) != 0 {
		c.row.ConnsOpen--
		if c.request {
			c.row.ConnsWithRequest++
		} else {
			c.row.ConnsNoRequest++
		}
		delete(r.conns, ck)
	}
}

func (r *consoleRecorder) sweepIfDue(now time.Time) {
	if now.Sub(r.lastSweep) < time.Second {
		return
	}
	r.sweep(now)
}

// sweep turns what waited longer than consoleNoAnswerAfter into "no-answer".
func (r *consoleRecorder) sweep(now time.Time) {
	r.lastSweep = now
	for _, row := range r.names {
		if row.pending && now.Sub(row.pendingSince) >= consoleNoAnswerAfter {
			row.pending = false
			row.NoAnswer++
			if row.Answer == "" {
				row.Answer = "no-answer"
			}
			r.logName(row, now)
		}
	}
	for _, row := range r.dests {
		if row.pending && now.Sub(row.pendingSince) >= consoleNoAnswerAfter {
			row.pending = false
			row.NoAnswer++
			row.Result = "no-answer"
			r.logDest(row, now)
		}
	}
}

// allowLog spends one token of the INFO budget.
func (r *consoleRecorder) allowLog(now time.Time) bool {
	if el := now.Sub(r.refilledAt); el > 0 {
		r.tokens += float64(el) / float64(consoleLogRefill)
		if r.tokens > consoleLogBurst {
			r.tokens = consoleLogBurst
		}
		r.refilledAt = now
	}
	if r.tokens < 1 {
		r.suppressed++
		return false
	}
	r.tokens--
	return true
}

func (r *consoleRecorder) logArgs(args ...any) []any {
	if r.suppressed > 0 {
		args = append(args, "suppressed", r.suppressed)
		r.suppressed = 0
	}
	return args
}

// logName logs a name the first time it gets an outcome, and again only
// when that outcome changes.
func (r *consoleRecorder) logName(row *consoleNameRow, now time.Time) {
	if row.Answer == row.logged || r.logger == nil {
		return
	}
	if !r.allowLog(now) {
		return
	}
	row.logged = row.Answer
	r.logger.Info("console asked", r.logArgs("name", row.Name, "type", row.Type, "answer", row.Answer, "queries", row.Queries)...)
}

func (r *consoleRecorder) logDest(row *consoleDestRow, now time.Time) {
	if row.Result == row.logged || r.logger == nil {
		return
	}
	if !r.allowLog(now) {
		return
	}
	row.logged = row.Result
	name := row.Name
	if name == "" {
		name = "-"
	}
	r.logger.Info("console connects", r.logArgs("proto", row.Proto, "dst", row.To, "name", name, "port", row.Port, "result", row.Result, "attempts", row.Attempts)...)
}

// busy is called once per packet with the packet's time and reports whether
// the link has carried more than consoleBusyBatch packets per
// consoleBusyWindow for consoleBusyStrikes batches in a row.
func (r *consoleRecorder) busy(now time.Time) bool {
	r.busyCount++
	if r.busyCount < consoleBusyBatch {
		return false
	}
	r.busyCount = 0
	if !r.busyMark.IsZero() && now.Sub(r.busyMark) < consoleBusyWindow {
		r.busyStrikes++
	} else {
		r.busyStrikes = 0
	}
	r.busyMark = now
	return r.busyStrikes >= consoleBusyStrikes
}

func (r *consoleRecorder) snapshot(now time.Time) consoleTrafficSnapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.linkSet {
		r.sweep(now)
	}
	s := consoleTrafficSnapshot{
		State:      r.state,
		Iface:      r.iface,
		Packets:    r.packets,
		PacketsIn:  r.packetsIn,
		PacketsOut: r.packetsOut,
		Dropped:    r.dropped,

		BytesFromConsole: r.bytesFrom,
		BytesToConsole:   r.bytesTo,
		ConnsUntracked:   r.connsLost,
		Names:            make([]consoleNameRow, 0, len(r.names)),
		Dests:            make([]consoleDestRow, 0, len(r.dests)),
	}
	if !r.since.IsZero() {
		t := r.since
		s.Since = &t
	}
	if !r.last.IsZero() {
		t := r.last
		s.LastPacket = &t
	}
	for _, row := range r.names {
		s.Names = append(s.Names, *row)
	}
	for _, row := range r.dests {
		c := *row
		if c.Name == "" {
			c.Name = r.ipNames[row.ip]
		}
		s.Dests = append(s.Dests, c)
	}
	sort.Slice(s.Names, func(i, j int) bool { return s.Names[i].seq < s.Names[j].seq })
	sort.Slice(s.Dests, func(i, j int) bool { return s.Dests[i].seq < s.Dests[j].seq })
	return s
}

// packetSource delivers the frames seen on one interface, both the ones it
// receives and the ones it sends, each with its direction. A frame the
// recorder does not look at comes back as dirSkip, so the busy valve still
// counts it.
type packetSource interface {
	Read(buf []byte) (int, linkDir, error)
	Close() error
}

// errCaptureUnsupported is what openLinkCapture returns off Linux.
var errCaptureUnsupported = errors.New("packet capture needs Linux")

// run reads packets until the source fails, ctx ends, or the link turns out
// too busy to watch cheaply.
func (r *consoleRecorder) run(ctx context.Context, src packetSource, now func() time.Time) string {
	buf := make([]byte, 2048)
	errs := 0
	for {
		n, dir, err := src.Read(buf)
		if err != nil {
			if ctx.Err() != nil {
				return "stopped: agent shutting down"
			}
			if errors.Is(err, os.ErrClosed) {
				return "stopped: capture closed"
			}
			errs++
			if errs >= consoleMaxReadErrors {
				return "stopped: " + strconv.Itoa(errs) + " read errors in a row, last " + err.Error()
			}
			continue
		}
		errs = 0
		t := now()
		r.observe(buf[:n], dir, t)
		if r.busy(t) {
			return "stopped: the link carries more than " + strconv.Itoa(consoleBusyBatch) + " packets per second, recording switched itself off"
		}
	}
}

// consoleLinkFrom picks the internal link a console sits on: one whose name
// dnsmasq serves (-i usb0, --interface=usb0), or a usb link with a neighbour
// in the ARP table. Empty when there is none.
func consoleLinkFrom(v netView, helpers []string, arp string) (linkNet, bool) {
	for _, l := range v.links {
		for _, h := range helpers {
			if servesIface(h, l.name) {
				return l, true
			}
		}
	}
	for _, l := range v.links {
		if !strings.HasPrefix(l.name, "usb") {
			continue
		}
		for _, line := range strings.Split(arp, "\n") {
			if f := strings.Fields(line); len(f) >= 6 && f[5] == l.name && f[2] != "0x0" {
				return l, true
			}
		}
	}
	return linkNet{}, false
}

// consoleRecheck are the one-shot moments after agent start at which the
// recorder looks for a console link. A console's screen side may come up
// after the agent; after the last check the recorder gives up for this run.
var consoleRecheck = []time.Duration{20 * time.Second, 2 * time.Minute, 8 * time.Minute}

// runConsoleRecorder finds the console link and records on it until the
// agent stops. On a speaker without a console it looks three times and then
// does nothing more.
func runConsoleRecorder(ctx context.Context, logger *slog.Logger) {
	r := consoleRec
	for _, wait := range consoleRecheck {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		v := readNetView()
		if len(v.links) == 0 {
			r.setState("waiting: no internal link")
			continue
		}
		arp, _ := os.ReadFile("/proc/net/arp")
		link, ok := consoleLinkFrom(v, addressHelpers(), string(arp))
		if !ok {
			r.setState("waiting: internal link without a console")
			continue
		}
		// The Lifestyle experiment (consolecloud.go) checks the speaker type
		// itself and does nothing on any other speaker.
		go consoleCloudExp.linkFound(ctx, link)
		src, err := openLinkCapture(link.name)
		if err != nil {
			r.setState("unavailable: " + err.Error())
			logger.Info("console traffic recorder unavailable", "iface", link.name, "err", err)
			return
		}
		r.start(v, link, logger, time.Now())
		logger.Info("console traffic recorder started", "iface", link.name)
		go func() {
			<-ctx.Done()
			_ = src.Close()
		}()
		why := r.run(ctx, src, time.Now)
		_ = src.Close()
		r.setState(why)
		logger.Info("console traffic recorder ended", "iface", link.name, "why", why)
		return
	}
	r.setState("off: no console link on this speaker")
}

// dnsMsg is the part of a DNS message the recorder keeps.
type dnsMsg struct {
	response bool
	rcode    int
	qname    string
	qtype    string
	a        [][4]byte
	aaaa     int
	cname    int
	other    int
}

// parseDNSTCP parses a DNS message carried over TCP (two-byte length first),
// only when the whole message sits in this one segment.
func parseDNSTCP(b []byte) (dnsMsg, bool) {
	if len(b) < 2 {
		return dnsMsg{}, false
	}
	n := int(binary.BigEndian.Uint16(b))
	if n == 0 || len(b) < 2+n {
		return dnsMsg{}, false
	}
	return parseDNS(b[2 : 2+n])
}

// parseDNS reads the first question and the answer records of a DNS
// message. It never panics on short or hostile input.
func parseDNS(b []byte) (dnsMsg, bool) {
	var m dnsMsg
	if len(b) < 12 {
		return m, false
	}
	flags := binary.BigEndian.Uint16(b[2:4])
	m.response = flags&0x8000 != 0
	if op := (flags >> 11) & 0x0f; op != 0 {
		return m, false // not a standard query
	}
	m.rcode = int(flags & 0x0f)
	qd := int(binary.BigEndian.Uint16(b[4:6]))
	an := int(binary.BigEndian.Uint16(b[6:8]))
	if qd < 1 {
		return m, false
	}
	name, off, ok := dnsName(b, 12)
	if !ok || off+4 > len(b) {
		return m, false
	}
	m.qname = name
	m.qtype = dnsTypeName(binary.BigEndian.Uint16(b[off : off+2]))
	off += 4
	for i := 1; i < qd; i++ {
		if _, off, ok = dnsName(b, off); !ok || off+4 > len(b) {
			return m, true
		}
		off += 4
	}
	if !m.response {
		return m, true
	}
	for i := 0; i < an && i < 32; i++ {
		_, next, ok := dnsName(b, off)
		if !ok || next+10 > len(b) {
			break
		}
		typ := binary.BigEndian.Uint16(b[next : next+2])
		rdlen := int(binary.BigEndian.Uint16(b[next+8 : next+10]))
		rd := next + 10
		if rd+rdlen > len(b) {
			break
		}
		switch {
		case typ == 1 && rdlen == 4:
			var ip [4]byte
			copy(ip[:], b[rd:rd+4])
			m.a = append(m.a, ip)
		case typ == 28:
			m.aaaa++
		case typ == 5:
			m.cname++
		default:
			m.other++
		}
		off = rd + rdlen
	}
	return m, true
}

// dnsName decodes a (possibly compressed) name at off. It returns the name in
// lower case without the trailing dot, and the offset just past the name as
// it is written at off.
func dnsName(b []byte, off int) (string, int, bool) {
	var sb strings.Builder
	end := -1
	for jumps := 0; jumps < 16; {
		if off >= len(b) {
			return "", 0, false
		}
		l := int(b[off])
		switch {
		case l == 0:
			if end < 0 {
				end = off + 1
			}
			return sb.String(), end, true
		case l&0xc0 == 0xc0:
			if off+1 >= len(b) {
				return "", 0, false
			}
			if end < 0 {
				end = off + 2
			}
			off = int(binary.BigEndian.Uint16(b[off:off+2]) & 0x3fff)
			jumps++
		case l&0xc0 != 0:
			return "", 0, false
		default:
			if off+1+l > len(b) || sb.Len()+l+1 > 255 {
				return "", 0, false
			}
			if sb.Len() > 0 {
				sb.WriteByte('.')
			}
			sb.WriteString(strings.ToLower(string(b[off+1 : off+1+l])))
			off += 1 + l
		}
	}
	return "", 0, false
}

func dnsTypeName(t uint16) string {
	switch t {
	case 1:
		return "A"
	case 2:
		return "NS"
	case 5:
		return "CNAME"
	case 6:
		return "SOA"
	case 12:
		return "PTR"
	case 15:
		return "MX"
	case 16:
		return "TXT"
	case 28:
		return "AAAA"
	case 33:
		return "SRV"
	case 64:
		return "SVCB"
	case 65:
		return "HTTPS"
	case 255:
		return "ANY"
	}
	return "TYPE" + strconv.Itoa(int(t))
}

func rcodeName(c int) string {
	switch c {
	case 1:
		return "FORMERR"
	case 2:
		return "SERVFAIL"
	case 3:
		return "NXDOMAIN"
	case 4:
		return "NOTIMP"
	case 5:
		return "REFUSED"
	}
	return "RCODE" + strconv.Itoa(c)
}

// reverseName reads "d.c.b.a.in-addr.arpa" back into a.b.c.d.
func reverseName(name string) ([4]byte, bool) {
	var ip [4]byte
	rest, ok := strings.CutSuffix(name, ".in-addr.arpa")
	if !ok {
		return ip, false
	}
	parts := strings.Split(rest, ".")
	if len(parts) != 4 {
		return ip, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || n > 255 {
			return ip, false
		}
		ip[3-i] = byte(n)
	}
	return ip, true
}
