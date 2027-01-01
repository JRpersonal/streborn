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
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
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

// forgetAgentPort drops what is remembered for ip, once neither port leads
// to its agent.
func (s *Server) forgetAgentPort(ip string) {
	s.agentPort.mu.Lock()
	defer s.agentPort.mu.Unlock()
	delete(s.agentPort.answered, ip)
}

// agentPortAnswer is what asking one agent port came to.
type agentPortAnswer int

const (
	agentPortDead  agentPortAnswer = iota // no connection, or something else answers
	agentPortTaken                        // took the request, no answer in time
	agentPortAgent                        // an STR agent answered
)

// reachableAgentPort returns the port the agent at ip answers on right now.
// It is for an address that is handed to a speaker: the speaker fetches it on
// its own and nobody hears about a dead port, so the port is asked before, not
// after. The likelier one goes first and the other one joins when that one
// refuses or stays silent.
//
// An agent that just started can be too busy to answer in time. The port that
// took the request is the better guess then, and what is remembered stays.
// With no connection on either, the likelier one is as good a guess as any.
func (s *Server) reachableAgentPort(ctx context.Context, ip string) string {
	ports := s.agentPorts(ip)
	if !isLANPeer(ip) {
		return ports[0]
	}
	ctx, cancel := context.WithTimeout(ctx, agentPortBudget)
	defer cancel()
	type result struct {
		port   string
		answer agentPortAnswer
	}
	results := make(chan result, len(ports))
	ask := func(port string) { results <- result{port, s.askAgentPort(ctx, ip, port)} }
	headStart := time.NewTimer(agentPortHeadStart)
	defer headStart.Stop()
	go ask(ports[0])
	asked, waiting := 1, 1
	taken := map[string]bool{}
	for waiting > 0 {
		select {
		case r := <-results:
			waiting--
			if r.answer == agentPortAgent {
				s.noteAgentPort(ip, r.port)
				return r.port
			}
			taken[r.port] = r.answer == agentPortTaken
		case <-headStart.C:
		}
		if asked < len(ports) {
			go ask(ports[asked])
			asked++
			waiting++
		}
	}
	for _, port := range ports {
		if taken[port] {
			s.logger.Warn("agent port: a port took the question but did not answer in time, using it", "ip", ip, "port", port)
			return port
		}
	}
	s.forgetAgentPort(ip)
	s.logger.Warn("agent port: no agent on either port, guessing", "ip", ip, "port", ports[0])
	return ports[0]
}

// askAgentPort asks ip:port whether an STR agent is there. An accepted
// connection is not enough, because Bose's own update page can sit on :17008.
// The question is /healthz: every release answers it with a plain "ok" and no
// work, while the first /api/agent/version after a start hashes the agent's
// file on NAND and takes seconds.
func (s *Server) askAgentPort(ctx context.Context, ip, port string) agentPortAnswer {
	var sent atomic.Bool
	trace := &httptrace.ClientTrace{WroteRequest: func(i httptrace.WroteRequestInfo) { sent.Store(i.Err == nil) }}
	req, err := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), http.MethodGet,
		"http://"+net.JoinHostPort(ip, port)+"/healthz", nil)
	if err != nil {
		return agentPortDead
	}
	resp, err := s.peerVolumeClient().Do(req)
	var body []byte
	if err == nil {
		defer resp.Body.Close()
		body, err = io.ReadAll(io.LimitReader(resp.Body, 64))
	}
	switch {
	case err != nil && ctx.Err() != nil && sent.Load():
		return agentPortTaken
	case err == nil && resp.StatusCode == http.StatusOK && strings.TrimSpace(string(body)) == "ok":
		return agentPortAgent
	}
	return agentPortDead
}

// ownInfo reads this speaker's own /info.
func (s *Server) ownInfo(ctx context.Context) (boxapi.Info, error) {
	if s.ownInfoFn != nil {
		return s.ownInfoFn(ctx)
	}
	return boxapi.New(s.boxHost).GetInfo(ctx)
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
	info, err := s.ownInfo(ctx)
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
