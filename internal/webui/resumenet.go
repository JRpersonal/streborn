package webui

import (
	"context"
	"encoding/base64"
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// The automatic resumes wait for the network.
//
// Field case (ST10 + ST30, agent v1.16.0, 2026-12-12): after a power cut the
// speaker came back, and STR's power-on resume of the last radio station ran
// about 4 s after the agent started. The Wi-Fi had no carrier yet and no name
// could be resolved, so the stream proxy could not reach the station, the
// speaker reported a decoder error and a 502 for the URL, and the owner was
// left with an error on the display and no music. A minute later the network
// was there and the same station would have played.
//
// So the power-on resume and the reconnect recovery first make sure the
// speaker has a usable address on an interface with carrier and, when the
// station has a host name, that the name resolves. On a speaker whose network
// is already up that costs one interface walk and one DNS lookup and no
// waiting. Otherwise it logs one line, looks again every few seconds, and
// goes ahead after resumeNetWaitCap at the latest: a speaker whose network
// never comes up is no worse off than before, and a check that is wrong about
// a working network costs a delay, never the resume.

// resumeNetProbeFunc reports whether the network is ready for a stream from
// host ("" when the resume target has no upstream host of its own) and, when
// it is not, why.
type resumeNetProbeFunc func(ctx context.Context, host string) (ready bool, why string)

// defaultResumeNetProbe is the production probe. TestMain replaces it with an
// always-ready one, so no resume test depends on the test machine's network;
// a test that exercises the wait sets Server.resumeNetProbeFn.
var defaultResumeNetProbe resumeNetProbeFunc = probeResumeNetwork

// resumeNetLookupTimeout bounds one DNS lookup of the station host.
const resumeNetLookupTimeout = 3 * time.Second

func (s *Server) resumeNetProbe() resumeNetProbeFunc {
	if s.resumeNetProbeFn != nil {
		return s.resumeNetProbeFn
	}
	return defaultResumeNetProbe
}

// waitResumeNetwork blocks until the network is ready for boxURL's stream or
// the cap has passed. It returns how long it waited (zero when the network was
// ready at once) and whether the network turned out ready.
func (s *Server) waitResumeNetwork(label, boxURL string) (time.Duration, bool) {
	host := s.resumeStreamHost(boxURL)
	probe := s.resumeNetProbe()
	t := s.resumeTimes()
	start := time.Now()
	ready, why := probe(context.Background(), host)
	if ready {
		return 0, true
	}
	s.logger.Info(label+": the network is not up yet, waiting for it before resuming",
		"why", why, "streamHost", host, "maxWait", t.netWaitCap.String())
	for time.Since(start) < t.netWaitCap {
		time.Sleep(t.netWaitStep)
		if ready, why = probe(context.Background(), host); ready {
			waited := time.Since(start)
			s.logger.Info(label+": the network is up, resuming", "waited", waited.Round(100*time.Millisecond).String())
			return waited, true
		}
	}
	waited := time.Since(start)
	s.logger.Warn(label+": the network is still not ready, resuming anyway",
		"why", why, "streamHost", host, "waited", waited.Round(time.Second).String())
	return waited, false
}

// resumeOvertakenWhileWaiting re-asks, after a network wait that began at
// since, the guards that time can change: the listener stopped or switched
// the speaker off meanwhile. A newer play is caught later by resumeIsStale
// under the command lock, as without a wait.
func (s *Server) resumeOvertakenWhileWaiting(label string, since time.Time) bool {
	if s.userStoppedAfter(since) || s.standbyStoppedRecently() {
		s.logger.Info(label + ": the speaker was stopped while the resume waited for the network, not resuming")
		return true
	}
	if standby, busy := s.boxPlayState(); standby && !busy {
		s.logger.Info(label + ": the speaker went to standby while the resume waited for the network, not resuming")
		return true
	}
	return false
}

// resumeStreamHost names the upstream host a resume of boxURL depends on: the
// station behind a preset slot, the URL inside a raw proxy route, or the
// host of a direct URL. "" when there is none worth resolving (a library
// file, Spotify, an address literal, the agent itself).
func (s *Server) resumeStreamHost(boxURL string) string {
	u, err := url.Parse(boxURL)
	if err != nil {
		return ""
	}
	upstream := ""
	switch {
	case u.Path == "/stream/raw":
		enc := u.Query().Get("u")
		if b, err := base64.RawURLEncoding.DecodeString(enc); err == nil {
			upstream = string(b)
		} else {
			upstream = enc
		}
	case strings.HasPrefix(u.Path, "/stream/"):
		n, err := strconv.Atoi(strings.TrimPrefix(u.Path, "/stream/"))
		if err != nil || s.presets == nil {
			return ""
		}
		if p, ok := s.presets.Get(n); ok {
			upstream = p.StreamURL
		}
	default:
		h := u.Hostname()
		if h == "" || h == "localhost" || h == s.boxHost || net.ParseIP(h) != nil {
			return ""
		}
		return h
	}
	if upstream == "" {
		return ""
	}
	uu, err := url.Parse(upstream)
	if err != nil {
		return ""
	}
	h := uu.Hostname()
	if h == "" || h == "localhost" || net.ParseIP(h) != nil {
		return ""
	}
	return h
}

// probeResumeNetwork is the production readiness check: an interface that is
// up with carrier and a usable IPv4 address, and, for a named host, a DNS
// answer. "No such host" is an answer too: a resolver that says so is
// working, and whether the station exists is the stream proxy's business.
func probeResumeNetwork(ctx context.Context, host string) (bool, string) {
	ifs, err := net.Interfaces()
	if err != nil {
		return false, "cannot list network interfaces: " + err.Error()
	}
	if !anyInterfaceWithLease(ifs) {
		return false, "no network interface with carrier and an address yet (Wi-Fi not associated or no DHCP lease)"
	}
	if host == "" {
		return true, ""
	}
	lctx, cancel := context.WithTimeout(ctx, resumeNetLookupTimeout)
	defer cancel()
	if _, err := net.DefaultResolver.LookupHost(lctx, host); err != nil {
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
			return true, ""
		}
		return false, "the station host does not resolve yet (DNS not ready): " + err.Error()
	}
	return true, ""
}

// anyInterfaceWithLease reports whether a non-loopback interface is up, has
// carrier and carries a usable IPv4 address (not link-local, the "no DHCP"
// fallback).
func anyInterfaceWithLease(ifs []net.Interface) bool {
	for i := range ifs {
		ifc := &ifs[i]
		if ifc.Flags&net.FlagLoopback != 0 || ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagRunning == 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipn.IP.To4()
			if ip == nil || ip.IsUnspecified() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				continue
			}
			return true
		}
	}
	return false
}
