package webui

// agentport.go: which port another speaker's STR agent is asked on first.
//
// The agent answers on :8888 or behind the :17008 redirect, and the chassis
// decides which (docs/MODEL-VARIANTS.md). The other port may not refuse but
// drop the connection, so asking it first costs the whole timeout, every time:
// a SoundTouch 10 in a group got each volume step more than 3 s late.

import (
	"net/http"
	"net/url"
	"strings"
	"sync"
)

const (
	agentPortRedirect = "17008"
	agentPortDirect   = "8888"
)

// agentPortMemory is the port each speaker's agent answered on last, by
// address. Per agent run.
type agentPortMemory struct {
	mu       sync.Mutex
	answered map[string]string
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

// peerVolumeClient makes the volume writes to other agents. A test installs
// its own on the Server; nil is production.
func (s *Server) peerVolumeClient() *http.Client {
	if s.peerVolumeHTTP != nil {
		return s.peerVolumeHTTP
	}
	return http.DefaultClient
}
