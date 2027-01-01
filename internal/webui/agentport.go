package webui

// agentport.go: which port an STR agent is reached on from the LAN: another
// speaker's, and this one's own as the others see it.
//
// The agent answers on :8888 or behind the :17008 redirect, and the chassis
// decides which (docs/MODEL-VARIANTS.md). The other port may not refuse but
// drop the connection, so asking it first costs the whole timeout, every time:
// a SoundTouch 10 in a group got each volume step more than 3 s late.

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
)

const (
	agentPortRedirect = "17008"
	agentPortDirect   = "8888"

	// agentPortHeadStart is what the likelier port gets before the other one
	// is asked as well: an open LAN port answers within milliseconds, a
	// dropped one never does.
	agentPortHeadStart = 300 * time.Millisecond
	// agentPortBudget bounds the whole question, for a speaker that answers
	// on neither port.
	agentPortBudget = 2 * time.Second
)

// agentPortMemory is the port each speaker's agent answered on last, by
// address, and the one this speaker's own agent is reached on. Per agent run.
type agentPortMemory struct {
	mu       sync.Mutex
	answered map[string]string
	own      string
}

// agentPorts returns both agent ports of the speaker at ip, the likelier one
// first: the one that answered last, else the one the peer list has. The other
// one stays the fallback, so a speaker whose port changed is still reached.
func (s *Server) agentPorts(ip string) []string {
	s.agentPort.mu.Lock()
	port := s.agentPort.answered[ip]
	s.agentPort.mu.Unlock()
	if port == "" && s.cachedPeersFn != nil {
		for _, p := range s.cachedPeersFn() {
			if u, err := url.Parse(strings.TrimSpace(p.URL)); err == nil && u.Hostname() == ip {
				port = u.Port()
				break
			}
		}
	}
	if port == agentPortDirect {
		return []string{agentPortDirect, agentPortRedirect}
	}
	return []string{agentPortRedirect, agentPortDirect}
}

// noteAgentPort remembers the port the agent at ip answered a request on. Only
// for an answer that can only be the agent's: Bose's own update page can sit
// on :17008.
func (s *Server) noteAgentPort(ip, port string) {
	s.agentPort.mu.Lock()
	defer s.agentPort.mu.Unlock()
	if s.agentPort.answered == nil {
		s.agentPort.answered = map[string]string{}
	}
	s.agentPort.answered[ip] = port
}

// forgetAgentPort drops what is remembered for ip, once its agent answers on
// neither port.
func (s *Server) forgetAgentPort(ip string) {
	s.agentPort.mu.Lock()
	defer s.agentPort.mu.Unlock()
	delete(s.agentPort.answered, ip)
}

// reachableAgentPort returns the port the agent at ip answers on right now.
// It is for an address that is handed to a speaker: the speaker fetches it on
// its own and nobody hears about a dead port, so the port is asked before, not
// after. The likelier one goes first and the other one joins when that one
// refuses or stays silent. With no answer on either, the likelier one is as
// good a guess as there is.
func (s *Server) reachableAgentPort(ctx context.Context, ip string) string {
	ports := s.agentPorts(ip)
	if !isLANPeer(ip) {
		return ports[0]
	}
	ctx, cancel := context.WithTimeout(ctx, agentPortBudget)
	defer cancel()
	answers := make(chan string, len(ports)) // "" is a port without an agent
	ask := func(port string) {
		if !s.agentAnswersOn(ctx, ip, port) {
			port = ""
		}
		answers <- port
	}
	headStart := time.NewTimer(agentPortHeadStart)
	defer headStart.Stop()
	go ask(ports[0])
	asked, waiting := 1, 1
	for waiting > 0 {
		select {
		case port := <-answers:
			waiting--
			if port != "" {
				s.noteAgentPort(ip, port)
				return port
			}
		case <-headStart.C:
		}
		if asked < len(ports) {
			go ask(ports[asked])
			asked++
			waiting++
		}
	}
	s.forgetAgentPort(ip)
	s.logger.Warn("agent port: the speaker's agent answers on neither port, guessing", "ip", ip, "port", ports[0])
	return ports[0]
}

// agentAnswersOn reports whether an STR agent answers at ip:port. An accepted
// connection is not enough: Bose's own update page can sit on :17008.
func (s *Server) agentAnswersOn(ctx context.Context, ip, port string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"http://"+net.JoinHostPort(ip, port)+"/api/agent/version", nil)
	if err != nil {
		return false
	}
	resp, err := s.peerVolumeClient().Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var v struct {
		Version string `json:"version"`
	}
	return resp.StatusCode == http.StatusOK &&
		json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&v) == nil && v.Version != ""
}

// ownAgentPort returns the port OTHER speakers reach this agent on. This
// speaker cannot try it out: the redirect does not apply to its own
// connections. So the chassis decides, and since that never changes one
// answered /info is enough. Until there is one it is the redirect, the only
// way in on the chassis that need it.
func (s *Server) ownAgentPort(ctx context.Context) string {
	s.agentPort.mu.Lock()
	own := s.agentPort.own
	s.agentPort.mu.Unlock()
	if own != "" {
		return own
	}
	readInfo := s.ownInfoFn
	if readInfo == nil {
		readInfo = boxapi.New(s.boxHost).GetInfo
	}
	info, err := readInfo(ctx)
	if err != nil || info.ModuleType == "" {
		return agentPortRedirect
	}
	own = agentPortDirect
	if chassisRedirectsAgentPort(info, readWlanMode()) {
		own = agentPortRedirect
	}
	s.agentPort.mu.Lock()
	s.agentPort.own = own
	s.agentPort.mu.Unlock()
	return own
}

// chassisRedirectsAgentPort reports whether run.sh installs the :17008
// redirect on this chassis (REDIRECT_ELIGIBLE there, keep the two in step).
// Everywhere else :17008 is Bose's own, and a SoundTouch 10 drops it.
func chassisRedirectsAgentPort(info boxapi.Info, wlanMode string) bool {
	return info.SMSC || info.ModuleType == "scm" ||
		info.Variant == "taigan" || info.Variant == "spotty" ||
		wlanMode == "bco" || wlanMode == "taigan-bco"
}

// agentAddr maps both agent ports of a host:port onto one, so that two
// addresses of the same agent compare equal whichever port they name. Any
// other address comes back unchanged.
func agentAddr(hostPort string) string {
	if host, port, err := net.SplitHostPort(hostPort); err == nil && port == agentPortRedirect {
		return net.JoinHostPort(host, agentPortDirect)
	}
	return hostPort
}

// sameAgentURL reports whether two URLs name the same thing on the same agent,
// whichever agent port each one names.
func sameAgentURL(a, b string) bool {
	if a == b {
		return true
	}
	ua, errA := url.Parse(a)
	ub, errB := url.Parse(b)
	if errA != nil || errB != nil || ua.Host == "" {
		return false
	}
	ua.Host, ub.Host = agentAddr(ua.Host), agentAddr(ub.Host)
	return ua.String() == ub.String()
}

// peerVolumeClient makes the volume writes and the port question to other
// agents. A test installs its own on the Server; nil is production.
func (s *Server) peerVolumeClient() *http.Client {
	if s.peerVolumeHTTP != nil {
		return s.peerVolumeHTTP
	}
	return http.DefaultClient
}
