package main

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// internal_link: what talks to the SoundTouch part over a network that is
// neither the home network nor loopback.
//
// A Lifestyle 650 console draws its TV page with a second computer, joined to
// the SoundTouch part by a two-address USB network (usb0). Discussion #2091:
// that page stopped naming the station, and three diagnostic files could not
// say whether the screen side is connected to the SoundTouch part at all, or
// what it asks for, because nothing in them looked at that link.
//
// The section is built only when a diagnostic is taken. Everything it derives
// is said without addresses ("console", "module", "internet", a port), because
// the anonymiser folds loopback, the link and the home gateway onto the same
// placeholder and a masked address could no longer tell them apart.

// linkNet is one interface that is up, carries IPv4 and is not the home
// network or loopback.
type linkNet struct {
	name string
	self net.IP
	ipn  *net.IPNet
}

// netView is the speaker's own addressing, enough to say where a peer sits.
type netView struct {
	links []linkNet
	// own holds every address of the speaker itself, loopback included.
	own []net.IP
	// lan holds the home networks (Ethernet, Wi-Fi).
	lan []*net.IPNet
}

// homeIface reports whether name is one of the speaker's home-network
// interfaces. Everything else that carries IPv4 counts as an internal link.
func homeIface(name string) bool {
	return strings.HasPrefix(name, "eth") || strings.HasPrefix(name, "wlan")
}

func readNetView() netView {
	var v netView
	ifaces, err := net.Interfaces()
	if err != nil {
		return v
	}
	for _, ifc := range ifaces {
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok || ipn.IP.To4() == nil {
				continue
			}
			ip := ipn.IP.To4()
			v.own = append(v.own, ip)
			if ifc.Flags&net.FlagLoopback != 0 || ifc.Flags&net.FlagUp == 0 {
				continue
			}
			masked := &net.IPNet{IP: ip.Mask(ipn.Mask), Mask: ipn.Mask}
			if homeIface(ifc.Name) {
				v.lan = append(v.lan, masked)
				continue
			}
			v.links = append(v.links, linkNet{name: ifc.Name, self: ip, ipn: masked})
		}
	}
	return v
}

// where names the side an address belongs to: module (the speaker itself),
// console:<iface> (the other end of an internal link), lan, multicast or
// internet. An unparsable address is "unknown".
func (v netView) where(addr string) string {
	ip := net.ParseIP(strings.TrimPrefix(addr, "::ffff:"))
	if ip == nil || ip.To4() == nil {
		return "unknown"
	}
	return v.whereIP(ip.To4())
}

// whereIP is where for an address that is already parsed.
func (v netView) whereIP(ip net.IP) string {
	if ip.IsUnspecified() {
		return "any"
	}
	if ip.IsLoopback() {
		return "module"
	}
	for _, o := range v.own {
		if o.Equal(ip) {
			return "module"
		}
	}
	if ip.IsMulticast() || ip.Equal(net.IPv4bcast) {
		return "multicast"
	}
	for _, l := range v.links {
		if l.ipn.Contains(ip) {
			return "console:" + l.name
		}
	}
	for _, n := range v.lan {
		if n.Contains(ip) {
			return "lan"
		}
	}
	return "internet"
}

func isConsole(where string) bool { return strings.HasPrefix(where, "console:") }

// splitHostPort splits netstat's "address:port" at the last colon.
func splitHostPort(s string) (host, port string) {
	i := strings.LastIndex(s, ":")
	if i < 0 {
		return s, ""
	}
	return s[:i], s[i+1:]
}

// linkTCP reads `netstat -tn` and keeps the connections whose other end sits
// on an internal link, as "modulePort=8090 peer=console:usb0 peerPort=51234
// state=ESTABLISHED". Capped, sorted by module port.
func linkTCP(v netView, netstat string, max int) []string {
	var out []string
	for _, line := range strings.Split(netstat, "\n") {
		f := strings.Fields(line)
		if len(f) < 6 || !strings.HasPrefix(f[0], "tcp") {
			continue
		}
		_, lport := splitHostPort(f[3])
		rhost, rport := splitHostPort(f[4])
		peer := v.where(rhost)
		if !isConsole(peer) {
			continue
		}
		out = append(out, "modulePort="+lport+" peer="+peer+" peerPort="+rport+" state="+f[5])
	}
	sort.Strings(out)
	if len(out) > max {
		out = append(out[:max], "(more: "+strconv.Itoa(len(out)-max)+")")
	}
	return out
}

// linkListeners reads `netstat -ltn` and names the ports bound to an internal
// link's own address, which only the other end of that link can reach.
func linkListeners(v netView, netstat string) []string {
	var out []string
	for _, line := range strings.Split(netstat, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 || !strings.HasPrefix(f[0], "tcp") && !strings.HasPrefix(f[0], "udp") {
			continue
		}
		host, port := splitHostPort(f[3])
		ip := net.ParseIP(host)
		if ip == nil {
			continue
		}
		for _, l := range v.links {
			if l.self.Equal(ip) {
				out = append(out, f[0]+" "+port+" on "+l.name)
			}
		}
	}
	sort.Strings(out)
	return out
}

// linkFlows reads the kernel's connection table (/proc/net/nf_conntrack or
// ip_conntrack) and counts the flows that start or end on an internal link,
// as "from=console:usb0 to=internet proto=tcp dport=443 state=SYN_SENT
// unreplied x3". This is the one place that shows what the screen side asks
// for beyond the SoundTouch part.
func linkFlows(v netView, table string, max int) []string {
	counts := map[string]int{}
	for _, line := range strings.Split(table, "\n") {
		f := strings.Fields(line)
		var proto, state, src, dst, dport string
		for _, tok := range f {
			switch {
			case proto == "" && (tok == "tcp" || tok == "udp" || tok == "icmp"):
				proto = tok
			case src == "" && strings.HasPrefix(tok, "src="):
				src = tok[4:]
			case dst == "" && strings.HasPrefix(tok, "dst="):
				dst = tok[4:]
			case dport == "" && strings.HasPrefix(tok, "dport="):
				dport = tok[6:]
			case state == "" && proto == "tcp" && tok == strings.ToUpper(tok) &&
				strings.Trim(tok, "ABCDEFGHIJKLMNOPQRSTUVWXYZ_") == "" && len(tok) > 3:
				state = tok
			}
		}
		if proto == "" || src == "" || dst == "" {
			continue
		}
		from, to := v.where(src), v.where(dst)
		if !isConsole(from) && !isConsole(to) {
			continue
		}
		key := "from=" + from + " to=" + to + " proto=" + proto
		if dport != "" {
			key += " dport=" + dport
		}
		if state != "" {
			key += " state=" + state
		}
		if strings.Contains(line, "[UNREPLIED]") {
			key += " unreplied"
		}
		counts[key]++
	}
	out := make([]string, 0, len(counts))
	for k, n := range counts {
		out = append(out, k+" x"+strconv.Itoa(n))
	}
	sort.Strings(out)
	if len(out) > max {
		out = append(out[:max], "(more: "+strconv.Itoa(len(out)-max)+")")
	}
	return out
}

// ifacePackets reads one interface's received and sent packet counters from
// /proc/net/dev content.
func ifacePackets(procNetDev, name string) (rx, tx int64, ok bool) {
	for _, line := range strings.Split(procNetDev, "\n") {
		i := strings.Index(line, ":")
		if i < 0 || strings.TrimSpace(line[:i]) != name {
			continue
		}
		f := strings.Fields(line[i+1:])
		if len(f) < 10 {
			return 0, 0, false
		}
		rx, _ = strconv.ParseInt(f[1], 10, 64)
		tx, _ = strconv.ParseInt(f[9], 10, 64)
		return rx, tx, true
	}
	return 0, 0, false
}

// addressHelpers lists the running processes that hand out addresses or
// answer names (dnsmasq, udhcpd, dhcpd), by their command line: whether the
// screen side resolves names through the SoundTouch part decides whether it
// reaches STR's stand-in or the real, switched-off servers.
func addressHelpers() []string {
	var out []string
	matches, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	for _, p := range matches {
		b, err := os.ReadFile(p)
		if err != nil || len(b) == 0 {
			continue
		}
		cmd := strings.TrimSpace(strings.ReplaceAll(string(b), "\x00", " "))
		base := filepath.Base(strings.Fields(cmd)[0])
		if base == "dnsmasq" || base == "udhcpd" || base == "dhcpd" {
			if len(cmd) > 300 {
				cmd = cmd[:300]
			}
			out = append(out, cmd)
		}
	}
	sort.Strings(out)
	return out
}

func internalLinkDebugSection() any {
	v := readNetView()
	if len(v.links) == 0 {
		return map[string]any{"links": []any{}, "console_traffic": consoleRec.snapshot(time.Now())}
	}
	run := func(name string, args ...string) string {
		out, err := exec.Command(name, args...).CombinedOutput()
		if err != nil && len(out) == 0 {
			return "(" + name + ": " + err.Error() + ")"
		}
		return strings.TrimRight(string(out), "\n")
	}
	readFile := func(p string) (string, bool) {
		b, err := os.ReadFile(p)
		return string(b), err == nil
	}
	dev, _ := readFile("/proc/net/dev")
	arp, _ := readFile("/proc/net/arp")
	links := make([]map[string]any, 0, len(v.links))
	for _, l := range v.links {
		ones, _ := l.ipn.Mask.Size()
		m := map[string]any{"iface": l.name, "prefixBits": ones}
		if rx, tx, ok := ifacePackets(dev, l.name); ok {
			m["rxPackets"], m["txPackets"] = rx, tx
		}
		n := 0
		for _, line := range strings.Split(arp, "\n") {
			if f := strings.Fields(line); len(f) >= 6 && f[5] == l.name && f[2] != "0x0" {
				n++
			}
		}
		m["neighbours"] = n
		links = append(links, m)
	}
	flowsFrom := "(no connection table on this speaker)"
	var flows []string
	for _, p := range []string{"/proc/net/nf_conntrack", "/proc/net/ip_conntrack"} {
		if table, ok := readFile(p); ok {
			flowsFrom, flows = p, linkFlows(v, table, 80)
			break
		}
	}
	forward, _ := readFile("/proc/sys/net/ipv4/ip_forward")
	return map[string]any{
		"links":                    links,
		"tcp":                      linkTCP(v, run("netstat", "-tn"), 60),
		"listeners_on_link":        linkListeners(v, run("netstat", "-ltnu")),
		"flows":                    flows,
		"flows_source":             flowsFrom,
		"ip_forward":               strings.TrimSpace(forward),
		"iptables_forward":         run("iptables", "-w", "-S", "FORWARD"),
		"iptables_nat_postrouting": run("iptables", "-w", "-t", "nat", "-S", "POSTROUTING"),
		"address_helpers":          addressHelpers(),
		// console_traffic: the names the console looked up and the places
		// it tried to reach, recorded passively on the link (consolesniff.go).
		"console_traffic": consoleRec.snapshot(time.Now()),
	}
}
