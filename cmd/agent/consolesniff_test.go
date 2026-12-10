package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// Test addresses: the link is 203.0.113.0/30 with the module on .1 and the
// console on .2 (testNetView), the home network is 192.0.2.0/24.
var (
	tModule  = [4]byte{203, 0, 113, 1}
	tConsole = [4]byte{203, 0, 113, 2}
	tCloud   = [4]byte{198, 51, 100, 9}
	tLAN     = [4]byte{192, 0, 2, 7}
)

func ipv4Packet(src, dst [4]byte, proto byte, l4 []byte) []byte {
	h := make([]byte, 20, 20+len(l4))
	h[0] = 0x45
	binary.BigEndian.PutUint16(h[2:4], uint16(20+len(l4)))
	h[8] = 64
	h[9] = proto
	copy(h[12:16], src[:])
	copy(h[16:20], dst[:])
	return append(h, l4...)
}

func udpSeg(sport, dport uint16, payload []byte) []byte {
	b := make([]byte, 8, 8+len(payload))
	binary.BigEndian.PutUint16(b[0:2], sport)
	binary.BigEndian.PutUint16(b[2:4], dport)
	binary.BigEndian.PutUint16(b[4:6], uint16(8+len(payload)))
	return append(b, payload...)
}

func tcpSeg(sport, dport uint16, flags byte, payload []byte) []byte {
	b := make([]byte, 20, 20+len(payload))
	binary.BigEndian.PutUint16(b[0:2], sport)
	binary.BigEndian.PutUint16(b[2:4], dport)
	b[12] = 5 << 4
	b[13] = flags
	return append(b, payload...)
}

func dnsQuestion(name string, qtype uint16) []byte {
	var b []byte
	for _, l := range strings.Split(name, ".") {
		b = append(b, byte(len(l)))
		b = append(b, l...)
	}
	b = append(b, 0)
	return binary.BigEndian.AppendUint16(binary.BigEndian.AppendUint16(b, qtype), 1)
}

func dnsQueryMsg(id uint16, name string, qtype uint16) []byte {
	h := make([]byte, 12)
	binary.BigEndian.PutUint16(h[0:2], id)
	binary.BigEndian.PutUint16(h[2:4], 0x0100)
	binary.BigEndian.PutUint16(h[4:6], 1)
	return append(h, dnsQuestion(name, qtype)...)
}

// dnsAnswerMsg answers with A records whose owner is a pointer to the
// question name, the way dnsmasq writes them.
func dnsAnswerMsg(id uint16, name string, qtype uint16, rcode int, as ...[4]byte) []byte {
	h := make([]byte, 12)
	binary.BigEndian.PutUint16(h[0:2], id)
	binary.BigEndian.PutUint16(h[2:4], 0x8180|uint16(rcode))
	binary.BigEndian.PutUint16(h[4:6], 1)
	binary.BigEndian.PutUint16(h[6:8], uint16(len(as)))
	b := append(h, dnsQuestion(name, qtype)...)
	for _, a := range as {
		b = append(b, 0xc0, 0x0c, 0, 1, 0, 1, 0, 0, 0, 60, 0, 4)
		b = append(b, a[:]...)
	}
	return b
}

const (
	tSYN = 0x02
	tRST = 0x04
	tACK = 0x10
)

type recorderRig struct {
	r   *consoleRecorder
	log *bytes.Buffer
	now time.Time
}

func newRig(t *testing.T) *recorderRig {
	t.Helper()
	buf := &bytes.Buffer{}
	r := newConsoleRecorder()
	v := testNetView()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	r.start(v, v.links[0], slog.New(slog.NewTextHandler(buf, nil)), now)
	return &recorderRig{r: r, log: buf, now: now}
}

func (g *recorderRig) feed(pkt []byte, after time.Duration) {
	g.now = g.now.Add(after)
	g.r.observe(pkt, g.now)
}

func TestParseDNSQueryAndAnswer(t *testing.T) {
	q, ok := parseDNS(dnsQueryMsg(7, "Streaming.Bose.com", 1))
	if !ok || q.response || q.qname != "streaming.bose.com" || q.qtype != "A" {
		t.Fatalf("query: %+v ok=%v", q, ok)
	}
	a, ok := parseDNS(dnsAnswerMsg(7, "streaming.bose.com", 1, 0, [4]byte{127, 0, 0, 1}, tCloud))
	if !ok || !a.response || a.rcode != 0 || len(a.a) != 2 || a.a[0] != [4]byte{127, 0, 0, 1} || a.a[1] != tCloud {
		t.Fatalf("answer: %+v ok=%v", a, ok)
	}
	nx, ok := parseDNS(dnsAnswerMsg(8, "voice.api.bose.io", 28, 3))
	if !ok || nx.rcode != 3 || nx.qtype != "AAAA" {
		t.Fatalf("nxdomain: %+v ok=%v", nx, ok)
	}
	// Over TCP the message comes behind a two-byte length.
	msg := dnsQueryMsg(9, "content.api.bose.io", 65)
	tcp := append(binary.BigEndian.AppendUint16(nil, uint16(len(msg))), msg...)
	if m, ok := parseDNSTCP(tcp); !ok || m.qname != "content.api.bose.io" || m.qtype != "HTTPS" {
		t.Fatalf("tcp: %+v ok=%v", m, ok)
	}
	if _, ok := parseDNSTCP(tcp[:len(tcp)-1]); ok {
		t.Fatal("a split TCP message must not parse")
	}
}

// Short, looping and hostile input never panics and never parses as a name.
func TestParseDNSHostileInput(t *testing.T) {
	loop := dnsQueryMsg(1, "a.b", 1)[:12]
	loop = append(loop, 0xc0, 0x0c) // a pointer to itself
	full := dnsAnswerMsg(1, "streaming.bose.com", 1, 0, tCloud)
	inputs := [][]byte{nil, {1, 2, 3}, loop, {0, 0, 0x81, 0x80, 0, 1, 0, 1, 0, 0, 0, 0, 0x7f}}
	for i := range full {
		inputs = append(inputs, full[:i])
	}
	for _, in := range inputs {
		m, _ := parseDNS(in)
		if len(m.a) > 1 {
			t.Fatalf("garbage produced records: %+v", m)
		}
	}
	if _, ok := parseDNS(loop); ok {
		t.Fatal("a self-pointing name parsed")
	}
}

func TestReverseName(t *testing.T) {
	ip, ok := reverseName("2.113.0.203.in-addr.arpa")
	if !ok || ip != tConsole {
		t.Fatalf("got %v %v", ip, ok)
	}
	for _, bad := range []string{"113.0.203.in-addr.arpa", "x.113.0.203.in-addr.arpa", "streaming.bose.com"} {
		if _, ok := reverseName(bad); ok {
			t.Fatalf("%q parsed", bad)
		}
	}
}

// The hypothesis of #2091 in one test: the console asks for a Bose name, the
// module answers with the loopback address from STR's hosts entries, and the
// console's connection to it is refused.
func TestRecorderNameAnswerAndConnection(t *testing.T) {
	g := newRig(t)
	g.feed(ipv4Packet(tConsole, tModule, 17, udpSeg(40000, 53, dnsQueryMsg(1, "streaming.bose.com", 1))), 0)
	g.feed(ipv4Packet(tModule, tConsole, 17, udpSeg(53, 40000, dnsAnswerMsg(1, "streaming.bose.com", 1, 0, tCloud))), 10*time.Millisecond)
	g.feed(ipv4Packet(tConsole, tModule, 17, udpSeg(40001, 53, dnsQueryMsg(2, "voice.api.bose.io", 1))), 0)
	g.feed(ipv4Packet(tModule, tConsole, 17, udpSeg(53, 40001, dnsAnswerMsg(2, "voice.api.bose.io", 1, 0, [4]byte{127, 0, 0, 1}))), 0)
	// A repeat of the same question with the same answer adds counts only.
	g.feed(ipv4Packet(tConsole, tModule, 17, udpSeg(40002, 53, dnsQueryMsg(3, "voice.api.bose.io", 1))), time.Second)
	g.feed(ipv4Packet(tModule, tConsole, 17, udpSeg(53, 40002, dnsAnswerMsg(3, "voice.api.bose.io", 1, 0, [4]byte{127, 0, 0, 1}))), 0)

	g.feed(ipv4Packet(tConsole, tCloud, 6, tcpSeg(50000, 443, tSYN, nil)), 0)
	g.feed(ipv4Packet(tCloud, tConsole, 6, tcpSeg(443, 50000, tSYN|tACK, nil)), 50*time.Millisecond)
	g.feed(ipv4Packet(tConsole, tModule, 6, tcpSeg(50001, 8090, tSYN, nil)), 0)
	g.feed(ipv4Packet(tModule, tConsole, 6, tcpSeg(8090, 50001, tRST|tACK, nil)), 0)
	// A reset that ends an established connection is not an outcome.
	g.feed(ipv4Packet(tCloud, tConsole, 6, tcpSeg(443, 50000, tRST, nil)), 0)

	s := g.r.snapshot(g.now)
	if len(s.Names) != 2 {
		t.Fatalf("names: %+v", s.Names)
	}
	if n := s.Names[0]; n.Name != "streaming.bose.com" || n.Answer != "A:internet" || n.Queries != 1 || n.Answers != 1 {
		t.Fatalf("first name: %+v", n)
	}
	if n := s.Names[1]; n.Name != "voice.api.bose.io" || n.Answer != "A:loopback" || n.Queries != 2 || n.Answers != 2 {
		t.Fatalf("second name: %+v", n)
	}
	if len(s.Dests) != 2 {
		t.Fatalf("dests: %+v", s.Dests)
	}
	if d := s.Dests[0]; d.Proto != "tcp" || d.To != "internet" || d.Name != "streaming.bose.com" || d.Port != 443 || d.Result != "syn-ack" || d.Resets != 0 {
		t.Fatalf("cloud dest: %+v", d)
	}
	if d := s.Dests[1]; d.To != "module" || d.Port != 8090 || d.Result != "rst" || d.Resets != 1 {
		t.Fatalf("module dest: %+v", d)
	}
	logs := g.log.String()
	if strings.Count(logs, `msg="console asked"`) != 2 || strings.Count(logs, `msg="console connects"`) != 2 {
		t.Fatalf("each new name and destination is logged once:\n%s", logs)
	}
	for _, want := range []string{"name=voice.api.bose.io type=A answer=A:loopback", "dst=internet name=streaming.bose.com port=443 result=syn-ack", "dst=module name=- port=8090 result=rst"} {
		if !strings.Contains(logs, want) {
			t.Fatalf("log lacks %q:\n%s", want, logs)
		}
	}
}

// Unanswered questions and connection attempts turn into "no-answer" once
// they have waited long enough, judged when the next packet arrives or the
// diagnostic is taken.
func TestRecorderNoAnswer(t *testing.T) {
	g := newRig(t)
	g.feed(ipv4Packet(tConsole, tModule, 17, udpSeg(40000, 53, dnsQueryMsg(1, "content.api.bose.io", 1))), 0)
	g.feed(ipv4Packet(tConsole, tCloud, 6, tcpSeg(50000, 443, tSYN, nil)), 0)
	g.feed(ipv4Packet(tConsole, tCloud, 6, tcpSeg(50000, 443, tSYN, nil)), time.Second)
	if s := g.r.snapshot(g.now); s.Dests[0].Result != "" || s.Names[0].Answer != "" {
		t.Fatalf("judged too early: %+v", s)
	}
	s := g.r.snapshot(g.now.Add(5 * time.Second))
	if s.Names[0].Answer != "no-answer" || s.Names[0].NoAnswer != 1 {
		t.Fatalf("name: %+v", s.Names[0])
	}
	if d := s.Dests[0]; d.Result != "no-answer" || d.Attempts != 2 || d.NoAnswer != 1 {
		t.Fatalf("dest: %+v", d)
	}
	if !strings.Contains(g.log.String(), "result=no-answer") {
		t.Fatalf("no-answer not logged:\n%s", g.log.String())
	}
}

func TestRecorderICMPUnreachableAndDNSErrors(t *testing.T) {
	g := newRig(t)
	syn := ipv4Packet(tConsole, tCloud, 6, tcpSeg(50000, 443, tSYN, nil))
	g.feed(syn, 0)
	icmp := append([]byte{3, 1, 0, 0, 0, 0, 0, 0}, syn[:28]...)
	g.feed(ipv4Packet(tModule, tConsole, 1, icmp), 0)
	g.feed(ipv4Packet(tConsole, tModule, 17, udpSeg(40000, 53, dnsQueryMsg(1, "gone.bose.io", 1))), 0)
	g.feed(ipv4Packet(tModule, tConsole, 17, udpSeg(53, 40000, dnsAnswerMsg(1, "gone.bose.io", 1, 3))), 0)
	s := g.r.snapshot(g.now)
	if d := s.Dests[0]; d.Result != "unreachable" || d.Unreachable != 1 {
		t.Fatalf("dest: %+v", d)
	}
	if n := s.Names[0]; n.Answer != "NXDOMAIN" {
		t.Fatalf("name: %+v", n)
	}
}

// Traffic that does not involve the console, later fragments and non-IPv4
// frames are passed over; the console's DHCP broadcast is recorded as sent.
func TestRecorderIgnoresWhatIsNotTheConsoles(t *testing.T) {
	g := newRig(t)
	g.feed(ipv4Packet(tModule, tCloud, 6, tcpSeg(50000, 443, tSYN, nil)), 0)
	frag := ipv4Packet(tConsole, tCloud, 6, tcpSeg(50000, 443, tSYN, nil))
	frag[7] = 10
	g.feed(frag, 0)
	g.feed([]byte{0x60, 0, 0, 0}, 0)
	g.feed(ipv4Packet(tConsole, tModule, 47, []byte{0, 0, 0, 0, 0, 0, 0, 0}), 0)
	if s := g.r.snapshot(g.now); len(s.Dests) != 0 || len(s.Names) != 0 {
		t.Fatalf("recorded: %+v", s)
	}
	g.feed(ipv4Packet(tConsole, [4]byte{255, 255, 255, 255}, 17, udpSeg(68, 67, make([]byte, 240))), 0)
	s := g.r.snapshot(g.now)
	if len(s.Dests) != 1 || s.Dests[0].To != "broadcast" || s.Dests[0].Result != "sent" || s.Dests[0].Port != 67 {
		t.Fatalf("dhcp: %+v", s.Dests)
	}
	// A module-started UDP conversation (console answers from the lower
	// port) is not the console's.
	g.feed(ipv4Packet(tConsole, tModule, 17, udpSeg(1900, 45000, []byte("x"))), 0)
	if s := g.r.snapshot(g.now); len(s.Dests) != 1 {
		t.Fatalf("reply recorded as a destination: %+v", s.Dests)
	}
}

// The tables stay bounded, and the log stays within its budget.
func TestRecorderBoundsAndLogBudget(t *testing.T) {
	g := newRig(t)
	for i := 0; i < 300; i++ {
		name := fmt.Sprintf("n%d.example.com", i)
		g.feed(ipv4Packet(tConsole, tModule, 17, udpSeg(40000, 53, dnsQueryMsg(uint16(i), name, 1))), 0)
		g.feed(ipv4Packet(tModule, tConsole, 17, udpSeg(53, 40000, dnsAnswerMsg(uint16(i), name, 1, 0, tCloud))), 0)
		g.feed(ipv4Packet(tConsole, [4]byte{198, 51, 100, byte(i)}, 6, tcpSeg(50000, uint16(1000+i), tSYN, nil)), 0)
	}
	s := g.r.snapshot(g.now)
	if len(s.Names) != consoleMaxNames || len(s.Dests) != consoleMaxDests || s.Dropped == 0 {
		t.Fatalf("names=%d dests=%d dropped=%d", len(s.Names), len(s.Dests), s.Dropped)
	}
	if n := strings.Count(g.log.String(), "\n"); n != consoleLogBurst {
		t.Fatalf("logged %d lines, budget %d", n, consoleLogBurst)
	}
	// After a quiet minute a few more lines are allowed, and the next one
	// says how many were held back.
	g.feed(ipv4Packet(tConsole, tModule, 17, udpSeg(40000, 53, dnsQueryMsg(1, "n0.example.com", 1))), time.Minute)
	g.feed(ipv4Packet(tModule, tConsole, 17, udpSeg(53, 40000, dnsAnswerMsg(1, "n0.example.com", 1, 3))), 0)
	if !strings.Contains(g.log.String(), "suppressed=") {
		t.Fatalf("suppressed count missing:\n%s", g.log.String())
	}
}

// Addresses never reach the diagnostic: a home-network name and a reverse
// lookup are shown by their side, and the JSON carries no address.
func TestRecorderSnapshotCarriesNoAddresses(t *testing.T) {
	g := newRig(t)
	g.feed(ipv4Packet(tConsole, tModule, 17, udpSeg(40000, 53, dnsQueryMsg(1, "alexs-nas.fritz.box", 1))), 0)
	g.feed(ipv4Packet(tModule, tConsole, 17, udpSeg(53, 40000, dnsAnswerMsg(1, "alexs-nas.fritz.box", 1, 0, tLAN))), 0)
	g.feed(ipv4Packet(tConsole, tModule, 17, udpSeg(40001, 53, dnsQueryMsg(2, "7.2.0.192.in-addr.arpa", 12))), 0)
	g.feed(ipv4Packet(tConsole, tLAN, 6, tcpSeg(50000, 445, tSYN, nil)), 0)
	b, err := json.Marshal(g.r.snapshot(g.now))
	if err != nil {
		t.Fatal(err)
	}
	out := string(b)
	for _, leak := range []string{"203.0.113", "192.0.2", "198.51.100", "alexs-nas", "in-addr"} {
		if strings.Contains(out, leak) {
			t.Fatalf("%q leaked into %s", leak, out)
		}
	}
	for _, want := range []string{`"(a home-network name)"`, `"reverse lookup of lan"`, `"to":"lan"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %s in %s", want, out)
		}
	}
	if strings.Contains(g.log.String(), "alexs-nas") {
		t.Fatalf("home-network name logged:\n%s", g.log.String())
	}
}

func TestRecorderBusyValve(t *testing.T) {
	r := newConsoleRecorder()
	now := time.Unix(0, 0)
	stopped := false
	// 2000 packets per second for twelve seconds: switched off.
	for i := 0; i < 24000 && !stopped; i++ {
		now = now.Add(500 * time.Microsecond)
		stopped = r.busy(now)
	}
	if !stopped {
		t.Fatal("a busy link did not switch the recorder off")
	}
	// 200 packets per second for a minute: keeps going.
	r = newConsoleRecorder()
	for i := 0; i < 12000; i++ {
		now = now.Add(5 * time.Millisecond)
		if r.busy(now) {
			t.Fatal("a quiet link switched the recorder off")
		}
	}
}

type fakeSource struct {
	pkts [][]byte
	errs int
}

func (f *fakeSource) Read(buf []byte) (int, error) {
	if len(f.pkts) > 0 {
		n := copy(buf, f.pkts[0])
		f.pkts = f.pkts[1:]
		return n, nil
	}
	if f.errs > 0 {
		f.errs--
		return 0, errors.New("network is down")
	}
	return 0, errors.New("gone")
}

func (f *fakeSource) Close() error { return nil }

func TestRecorderRunEndsOnRepeatedErrors(t *testing.T) {
	g := newRig(t)
	src := &fakeSource{pkts: [][]byte{ipv4Packet(tConsole, tCloud, 6, tcpSeg(50000, 443, tSYN, nil))}}
	why := g.r.run(context.Background(), src, func() time.Time { return g.now })
	if !strings.Contains(why, "read errors in a row") {
		t.Fatalf("why = %q", why)
	}
	if s := g.r.snapshot(g.now); s.Packets != 1 || len(s.Dests) != 1 {
		t.Fatalf("snapshot: %+v", s)
	}
}

func TestConsoleLinkFrom(t *testing.T) {
	v := testNetView()
	dnsmasq := "/usr/sbin/dnsmasq -k -i usb0 -I wlan1,lo -a 203.0.113.1 -F 203.0.113.2"
	if l, ok := consoleLinkFrom(v, []string{dnsmasq}, ""); !ok || l.name != "usb0" {
		t.Fatalf("dnsmasq: %v %v", l, ok)
	}
	if _, ok := consoleLinkFrom(v, []string{"/usr/sbin/dnsmasq -i wlan1"}, ""); ok {
		t.Fatal("a dnsmasq for another interface counted")
	}
	arp := "IP address       HW type     Flags       HW address            Mask     Device\n" +
		"203.0.113.2      0x1         0x2         aa:bb:cc:dd:ee:ff     *        usb0\n"
	if l, ok := consoleLinkFrom(v, nil, arp); !ok || l.name != "usb0" {
		t.Fatalf("arp: %v %v", l, ok)
	}
	if _, ok := consoleLinkFrom(v, nil, strings.Replace(arp, "0x2", "0x0", 1)); ok {
		t.Fatal("an incomplete neighbour counted")
	}
	if _, ok := consoleLinkFrom(netView{}, []string{dnsmasq}, arp); ok {
		t.Fatal("no link, but a console was found")
	}
}

// No truncation or corruption of a packet makes observe panic.
func TestRecorderSurvivesBrokenPackets(t *testing.T) {
	g := newRig(t)
	syn := ipv4Packet(tConsole, tCloud, 6, tcpSeg(50000, 443, tSYN, nil))
	pkts := [][]byte{
		ipv4Packet(tModule, tConsole, 17, udpSeg(53, 40000, dnsAnswerMsg(1, "streaming.bose.com", 1, 0, tCloud))),
		ipv4Packet(tModule, tConsole, 6, tcpSeg(53, 40000, tACK, dnsAnswerMsg(1, "a.b", 1, 0, tCloud))),
		ipv4Packet(tModule, tConsole, 1, append([]byte{3, 1, 0, 0, 0, 0, 0, 0}, syn[:28]...)),
		syn,
	}
	for _, p := range pkts {
		for i := 0; i <= len(p); i++ {
			g.feed(p[:i], 0)
			c := append([]byte(nil), p[:i]...)
			for j := range c {
				c[j] ^= 0xff
				g.feed(c, 0)
				c[j] ^= 0xff
			}
		}
	}
}
