package main

import (
	"context"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/JRpersonal/streborn/internal/hosts"
)

// The Lifestyle console experiment (discussion #2091, maintainer decision
// 2026-12-19, an experiment, not a fix).
//
// A Lifestyle 650 console shows "Loading" on the TV forever. The console
// recorder (consolesniff.go) showed why the screen side gets nowhere: on every
// wake it asks the module's dnsmasq for streaming.bose.com, content.api.bose.io
// and streamingoauth.bose.com (among others), gets the REAL public addresses
// (dnsmasq read /etc/hosts when it started, before STR wrote its block, and was
// never told to read it again), connects to the dead Bose cloud on 443 and gets
// 401 and 404 back.
//
// Whether STR can answer in the cloud's place depends on one thing nobody
// knows: does the console accept the certificate STR presents? It is signed by
// the speaker's own root CA, which sits in the MODULE's trust store, not in
// the console's. The likely answer is no. This experiment finds out:
//
//  1. Only on a speaker whose /info type is a Lifestyle and that has a console
//     link (consoleLinkFrom): nowhere else.
//  2. The three names are pointed at the module's own address on that link
//     (hosts.SetConsoleLink), never at 127.0.0.1, which on the console is the
//     console's own loopback. The module itself still reaches STR there: the
//     address is one of its own (marge's fromLoopback accepts a connection from
//     an own address to itself as the speaker).
//  3. dnsmasq is told once (SIGHUP) to read /etc/hosts again, logged.
//  4. consoletls.go records the console's handshakes and requests.
//
// Worst case the console gets a TLS error from STR instead of the 401 it gets
// from the cloud now: it showed "Loading" either way. If the console link's
// address disappears while the agent runs, the 5-minute health tick puts the
// names back on 127.0.0.1 for the module (check).
//
// Measurement round (maintainer decision 2026-12-20). The v1.20.4 bundle
// showed the console finishing the TLS handshake with STR five times and then
// hanging up within a third of a second without sending a request: most
// likely it refuses STR's certificate after the handshake. Before the
// experiment ends, one release measures the other side: the redirect is OFF
// (consoleMeasurementRound), so the console reaches the real cloud again, and
// the console recorder counts the payload bytes and TLS records per
// destination. A request sent to a certificate the console trusts shows up
// there as application-data records from the console; STR's TLS listeners
// simply see no hellos. dnsmasq is never signalled in this round: the hosts
// block still carries the module's own 127.0.0.1 lines for the two marge
// names, and a re-read would hand those to the console (its own loopback),
// not the cloud's addresses. A dnsmasq this boot already pointed at STR keeps
// that answer until the speaker restarts; the state says so.

// consoleCloudSnapshot is the experiment's part of the console_tls section.
// It names no address.
type consoleCloudSnapshot struct {
	State       string     `json:"state"`
	SpeakerType string     `json:"speakerType,omitempty"`
	Iface       string     `json:"iface,omitempty"`
	Names       []string   `json:"names,omitempty"`
	Strategy    string     `json:"strategy,omitempty"`
	PointedAt   *time.Time `json:"pointedAt,omitempty"`
	DNSReload   string     `json:"dnsReload,omitempty"`
	ReloadedAt  *time.Time `json:"reloadedAt,omitempty"`
}

// consoleHostsWriter is what the experiment needs of the hosts manager.
type consoleHostsWriter interface {
	SetConsoleLink(addr string, keepLoopback bool, written func()) error
	ClearConsoleLink() error
}

// dnsmasqProc is one running dnsmasq.
type dnsmasqProc struct {
	pid     int
	cmdline string
}

// consoleCloud runs the experiment.
type consoleCloud struct {
	mu sync.Mutex

	started     bool
	state       string
	speakerType string
	iface       string
	addr        string
	keep        bool
	strategy    string
	active      bool
	reloaded    bool
	reload      string
	pointedAt   time.Time
	reloadedAt  time.Time
	link        linkNet

	hosts        consoleHostsWriter
	speakerTypes func(context.Context) (string, error)
	dnsmasq      func() []dnsmasqProc
	hup          func(pid int) error
	hasAddr      func(addr string) bool
	tlsRec       *consoleTLSRecorder
	logger       *slog.Logger
	// measure runs the measurement round instead of the redirect.
	measure bool
	// markPath is the tmpfs note of the dnsmasq processes told about the
	// redirect (consoleRedirectMark).
	markPath string
	// typeRetries are the waits before each /info read; a firmware that is
	// still starting gets a few more chances, never a loop.
	typeRetries []time.Duration
	now         func() time.Time
}

// consoleMeasurementRound switches the redirect off for the #2091
// measurement round (see the header). Set it back to false to point the
// names at STR again.
const consoleMeasurementRound = true

// consoleRedirectMark is where reloadDNS notes the dnsmasq processes it told
// about the redirect. It lives on tmpfs, so it is gone after a restart, which
// is also when dnsmasq forgets the redirect.
const consoleRedirectMark = "/tmp/streborn-console-dns-redirect"

// Experiment states the measurement round reports.
const (
	consoleStateMeasuring = "paused-for-measurement: the console's Bose names are not redirected, the console reaches the public cloud; console_traffic counts what it sends"
	consoleStateHeld      = "paused-for-measurement, but dnsmasq still answers the console with STR's address from earlier in this boot: restart the speaker once for the measurement"
)

// consoleCloudExp is the agent's one experiment; buildMarge wires it.
var consoleCloudExp = &consoleCloud{state: "not started", measure: consoleMeasurementRound}

// configure sets the dependencies the agent provides.
func (c *consoleCloud) configure(h consoleHostsWriter, speakerTypes func(context.Context) (string, error), logger *slog.Logger) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if h != nil {
		c.hosts = h
	}
	c.speakerTypes = speakerTypes
	c.logger = logger
}

func (c *consoleCloud) deps() {
	if c.dnsmasq == nil {
		c.dnsmasq = findDnsmasq
	}
	if c.hup == nil {
		c.hup = signalHUP
	}
	if c.hasAddr == nil {
		c.hasAddr = hasLocalAddr
	}
	if c.tlsRec == nil {
		c.tlsRec = consoleTLSRec
	}
	if c.typeRetries == nil {
		c.typeRetries = []time.Duration{0, 30 * time.Second, 2 * time.Minute}
	}
	if c.now == nil {
		c.now = time.Now
	}
	if c.markPath == "" {
		c.markPath = consoleRedirectMark
	}
	if c.logger == nil {
		c.logger = slog.Default()
	}
}

func (c *consoleCloud) setState(s string) {
	c.mu.Lock()
	c.state = s
	c.mu.Unlock()
}

// isLifestyleType reports whether a speaker's /info type names a Lifestyle
// console module ("Lifestyle" on both variants, docs/MODEL-VARIANTS.md).
func isLifestyleType(t string) bool {
	return strings.Contains(strings.ToLower(t), "lifestyle")
}

// linkFound runs the experiment once per agent run, for the console link the
// recorder found. It blocks for the /info reads at most, so the recorder runs
// it on its own goroutine.
func (c *consoleCloud) linkFound(ctx context.Context, link linkNet) {
	c.mu.Lock()
	if c.started {
		c.mu.Unlock()
		return
	}
	c.started = true
	c.deps()
	c.iface = link.name
	c.link = link
	c.state = "checking the speaker type"
	types, h, logger := c.speakerTypes, c.hosts, c.logger
	c.mu.Unlock()

	if h == nil {
		c.setState("off: the agent does not manage the hosts file on this speaker")
		return
	}
	if types == nil {
		c.setState("off: the speaker type cannot be read")
		return
	}
	var t string
	var err error
	for _, wait := range c.typeRetries {
		if wait > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
		}
		rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		t, err = types(rctx)
		cancel()
		if err == nil {
			break
		}
	}
	if err != nil {
		c.setState("off: the speaker type could not be read (" + err.Error() + ")")
		logger.Info("console cloud experiment off: speaker type unknown", "err", err)
		return
	}
	c.mu.Lock()
	c.speakerType = t
	c.mu.Unlock()
	if !isLifestyleType(t) {
		c.setState("off: not a Lifestyle console module")
		return
	}

	procs := c.dnsmasq()
	if len(procs) == 0 {
		c.setState("off: no dnsmasq answers the console's lookups")
		logger.Info("console cloud experiment off: no dnsmasq running", "iface", link.name)
		return
	}
	keep := false
	for _, p := range procs {
		if dnsmasqIgnoresHosts(p.cmdline) {
			c.setState("off: dnsmasq runs with --no-hosts, /etc/hosts does not reach the console")
			logger.Info("console cloud experiment off: dnsmasq ignores /etc/hosts", "iface", link.name)
			return
		}
		if dnsmasqLocalises(p.cmdline) {
			keep = true
		}
	}
	if c.measure {
		c.pauseForMeasurement(link, procs)
		return
	}
	c.point(link, keep)
}

// pauseForMeasurement runs the measurement round: no redirect, no SIGHUP,
// the TLS recorder still watching (it sees no hellos while the console
// talks to the cloud), and a state that says whether this boot's dnsmasq
// still holds an earlier redirect.
func (c *consoleCloud) pauseForMeasurement(link linkNet, procs []dnsmasqProc) {
	c.mu.Lock()
	h, logger, rec, mark := c.hosts, c.logger, c.tlsRec, c.markPath
	c.strategy = "redirect off for one measurement round (#2091): the console talks to the Bose cloud itself"
	c.mu.Unlock()

	rec.watch(link, logger, c.now())
	// Names set earlier in this run go back to the plain block. The lines an
	// earlier agent run of this boot left in the file are gone with the
	// first Apply of this run, which rewrites the whole block.
	if err := h.ClearConsoleLink(); err != nil {
		logger.Warn("console measurement: hosts block not restored", "err", err)
	}
	held := redirectHeld(mark, procs)
	state := consoleStateMeasuring
	if held {
		state = consoleStateHeld
	}
	c.setState(state)
	logger.Info("console measurement round: the console's Bose names are not redirected",
		"iface", link.name, "dnsmasqHoldsRedirect", held)
}

// redirectHeld reports whether a dnsmasq that runs now is one reloadDNS told
// about the redirect earlier in this boot.
func redirectHeld(mark string, procs []dnsmasqProc) bool {
	b, err := os.ReadFile(mark)
	if err != nil {
		return false
	}
	told := map[int]bool{}
	for _, f := range strings.Fields(string(b)) {
		if pid, err := strconv.Atoi(f); err == nil {
			told[pid] = true
		}
	}
	for _, p := range procs {
		if told[p.pid] {
			return true
		}
	}
	return false
}

// point writes the console names at the link address.
func (c *consoleCloud) point(link linkNet, keep bool) {
	addr := link.self.String()
	strategy := "the names point at the module's console-link address only; the module reaches its own listeners there"
	if keep {
		strategy = "127.0.0.1 first for the module, the console-link address for the console (dnsmasq --localise-queries)"
	}
	c.mu.Lock()
	c.addr, c.keep, c.strategy = addr, keep, strategy
	h, logger, rec := c.hosts, c.logger, c.tlsRec
	var written func()
	if !c.reloaded {
		written = c.reloadDNS
	}
	c.mu.Unlock()

	// Watch first, so the console's first handshake after the reload is seen.
	rec.watch(link, logger, c.now())
	if err := h.SetConsoleLink(addr, keep, written); err != nil {
		c.setState("failed: the hosts file could not be written (" + err.Error() + ")")
		logger.Warn("console cloud experiment: hosts file not written", "err", err)
		return
	}
	c.mu.Lock()
	c.active = true
	c.pointedAt = c.now()
	if c.reloaded {
		c.state = "active: the console's Bose names point at STR, dnsmasq reloaded"
	} else {
		c.state = "active: names set, waiting for the full hosts block before dnsmasq is reloaded"
	}
	c.mu.Unlock()
	logger.Info("console cloud experiment: the console's Bose names point at STR on the console link",
		"iface", link.name, "names", strings.Join(hosts.ConsoleNames, ","), "keepLoopback", keep)
}

// reloadDNS tells dnsmasq once to read /etc/hosts again. The hosts manager
// calls it after the first write that carries the console names.
func (c *consoleCloud) reloadDNS() {
	c.mu.Lock()
	if c.reloaded {
		c.mu.Unlock()
		return
	}
	c.reloaded = true
	iface, logger := c.iface, c.logger
	c.mu.Unlock()

	procs := c.dnsmasq()
	var targets []dnsmasqProc
	for _, p := range procs {
		if servesIface(p.cmdline, iface) {
			targets = append(targets, p)
		}
	}
	if len(targets) == 0 {
		targets = procs
	}
	sent, failed := 0, 0
	var lastErr error
	var told []string
	for _, p := range targets {
		if err := c.hup(p.pid); err != nil {
			failed++
			lastErr = err
			continue
		}
		sent++
		told = append(told, strconv.Itoa(p.pid))
	}
	if len(told) > 0 {
		c.mu.Lock()
		mark := c.markPath
		c.mu.Unlock()
		_ = os.WriteFile(mark, []byte(strings.Join(told, "\n")+"\n"), 0o644)
	}
	result := "SIGHUP sent to " + strconv.Itoa(sent) + " dnsmasq process(es)"
	switch {
	case len(targets) == 0:
		result = "no dnsmasq running at reload time"
	case failed > 0:
		result += ", " + strconv.Itoa(failed) + " failed: " + lastErr.Error()
	}
	c.mu.Lock()
	c.reload = result
	c.reloadedAt = c.now()
	if c.active {
		c.state = "active: the console's Bose names point at STR, dnsmasq reloaded"
	}
	c.mu.Unlock()
	logger.Info("console cloud experiment: dnsmasq told to read the hosts file again",
		"iface", iface, "sent", sent, "failed", failed, "targets", len(targets))
}

// check rides the 5-minute health tick: when the console link's address is
// gone the names go back on 127.0.0.1, so the module keeps reaching STR; when
// it is back they point at it again. dnsmasq is not signalled again.
func (c *consoleCloud) check() {
	c.mu.Lock()
	if c.addr == "" || c.hosts == nil {
		c.mu.Unlock()
		return
	}
	addr, active, h, logger, link, keep := c.addr, c.active, c.hosts, c.logger, c.link, c.keep
	present := c.hasAddr(addr)
	c.mu.Unlock()
	switch {
	case active && !present:
		if err := h.ClearConsoleLink(); err != nil {
			logger.Warn("console cloud experiment: could not put the names back on loopback", "err", err)
			return
		}
		c.mu.Lock()
		c.active = false
		c.state = "paused: the console link address is gone, the names are back on 127.0.0.1"
		c.mu.Unlock()
		logger.Info("console cloud experiment paused: console link address gone, names back on loopback", "iface", link.name)
	case !active && present:
		c.point(link, keep)
	}
}

func (c *consoleCloud) snapshot() consoleCloudSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := consoleCloudSnapshot{
		State:       c.state,
		SpeakerType: c.speakerType,
		Iface:       c.iface,
		Strategy:    c.strategy,
		DNSReload:   c.reload,
	}
	if c.strategy != "" {
		s.Names = append([]string(nil), hosts.ConsoleNames...)
	}
	if !c.pointedAt.IsZero() {
		t := c.pointedAt
		s.PointedAt = &t
	}
	if !c.reloadedAt.IsZero() {
		t := c.reloadedAt
		s.ReloadedAt = &t
	}
	return s
}

// consoleTLSDebugSection is the console_tls section of a diagnostic: the
// experiment's state and what the console did on STR's listeners.
func consoleTLSDebugSection() any {
	return consoleTLSDebugSectionFor(consoleCloudExp, consoleTLSRec)
}

func consoleTLSDebugSectionFor(c *consoleCloud, rec *consoleTLSRecorder) any {
	return map[string]any{
		"experiment": c.snapshot(),
		"console":    rec.snapshot(),
	}
}

// servesIface reports whether a dnsmasq (or other helper) command line names
// iface as one it serves: -i usb0, -iusb0, --interface=usb0, --interface usb0.
func servesIface(cmd, iface string) bool {
	if iface == "" {
		return false
	}
	f := strings.Fields(cmd)
	for i, tok := range f {
		if tok == "--interface="+iface || tok == "-i"+iface ||
			(tok == "-i" || tok == "--interface") && i+1 < len(f) && f[i+1] == iface {
			return true
		}
	}
	return false
}

// dnsmasqIgnoresHosts reports a dnsmasq that does not read /etc/hosts.
func dnsmasqIgnoresHosts(cmd string) bool {
	for _, tok := range strings.Fields(cmd) {
		if tok == "-h" || tok == "--no-hosts" {
			return true
		}
	}
	return false
}

// dnsmasqLocalises reports a dnsmasq that answers a name with several hosts
// addresses only with the one on the asking interface's subnet.
func dnsmasqLocalises(cmd string) bool {
	for _, tok := range strings.Fields(cmd) {
		if tok == "-y" || tok == "--localise-queries" {
			return true
		}
	}
	return false
}

// signalHUP sends SIGHUP to pid: dnsmasq reads its hosts files again and
// clears its cache, nothing else (it keeps its configuration and leases).
func signalHUP(pid int) error {
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return p.Signal(syscall.SIGHUP)
}

// findDnsmasq lists the running dnsmasq processes.
func findDnsmasq() []dnsmasqProc {
	var out []dnsmasqProc
	matches, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	for _, p := range matches {
		b, err := os.ReadFile(p)
		if err != nil || len(b) == 0 {
			continue
		}
		cmd := strings.TrimSpace(strings.ReplaceAll(string(b), "\x00", " "))
		f := strings.Fields(cmd)
		if len(f) == 0 || filepath.Base(f[0]) != "dnsmasq" {
			continue
		}
		pid, err := strconv.Atoi(filepath.Base(filepath.Dir(p)))
		if err != nil {
			continue
		}
		out = append(out, dnsmasqProc{pid: pid, cmdline: cmd})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].pid < out[j].pid })
	return out
}

// hasLocalAddr reports whether addr is one of this machine's addresses.
func hasLocalAddr(addr string) bool {
	ip := net.ParseIP(addr)
	if ip == nil {
		return false
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip) {
			return true
		}
	}
	return false
}
