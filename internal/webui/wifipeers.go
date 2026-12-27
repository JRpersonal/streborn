package webui

// GET /api/wifi: the Wi-Fi signal of this speaker and of every other one in
// its peer list, for the small symbol on the phone page (discussion #2826).
// It is the symbol the desktop app draws, from the same reading (package
// wifilink) and with the same correction by the speaker's own agent.
//
// Nothing here runs on its own. A speaker is asked only when a phone page
// asks, at most once every wifiPeerMaxAge, one round at a time however many
// pages are open, and only wifiPeerParallel speakers at once. Who is asked
// comes from the peer list alone: the request carries no address, and nothing
// in it is read as one.
//
// Two SoundTouch 10s cannot reach each other's agent, only each other's
// firmware (phonestereo.go). The agent is what says whether a weak reading is
// real: a SoundTouch 10 reads its signal as garbage while it plays (#1587,
// wifiquality.go). So when the agent did not answer and the firmware says
// weak, the reading counts only if the speaker is not playing.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/wifilink"
)

const (
	// wifiPeerMaxAge is how long a reading is reused. Just under the five
	// minutes the page asks at, so its next request finds the reading due and
	// not a few seconds short of it.
	wifiPeerMaxAge = 4*time.Minute + 30*time.Second
	// wifiPeerKeep is how long a reading survives failed re-reads.
	wifiPeerKeep = 15 * time.Minute
	// wifiPeerTimeout bounds one document.
	wifiPeerTimeout = 1500 * time.Millisecond
	// wifiPeerParallel bounds how many speakers are asked at once.
	wifiPeerParallel = 6
	// wifiPeerDocMax is more than any of the documents read here.
	wifiPeerDocMax = 32 << 10
)

// wifiPeerReading is the last reading of one speaker.
type wifiPeerReading struct {
	// deviceID is whose reading this is, so an address that moved to another
	// speaker does not hand it the old one's signal.
	deviceID string
	signal   string
	link     string
	at       time.Time // last asked
	got      time.Time // signal and link last actually read
	// agent is the class the speaker's own agent last reported, agentAt when.
	agent   string
	agentAt time.Time
}

// wifiPeerTarget is one speaker to read. port is the agent port it answered
// on last; self marks this speaker, whose agent class is at hand.
type wifiPeerTarget struct {
	key, host, deviceID string
	port                int
	self                bool
}

// errWifiUnvouched marks a weak reading of a speaker that may be playing and
// whose agent could not be asked.
var errWifiUnvouched = errors.New("weak reading while the speaker may be playing")

// wifiPeerSelf is the cache key of this speaker.
const wifiPeerSelf = "self"

// wifiPeerAnswer is one speaker in the answer. Unknown is left out.
type wifiPeerAnswer struct {
	Signal string `json:"signal,omitempty"`
	Link   string `json:"link,omitempty"`
}

// handleWifi serves GET /api/wifi.
func (s *Server) handleWifi(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodGet) {
		return
	}
	targets := s.wifiPeerTargets()
	// Detached: a phone that locks its screen halfway must not throw away the
	// round another page is waiting for.
	s.refreshWifiPeers(context.WithoutCancel(r.Context()), targets)

	out := struct {
		Self  wifiPeerAnswer            `json:"self"`
		Peers map[string]wifiPeerAnswer `json:"peers"`
	}{Peers: map[string]wifiPeerAnswer{}}
	now := time.Now()
	s.wifiPeersMu.Lock()
	defer s.wifiPeersMu.Unlock()
	for _, t := range targets {
		rd, ok := s.wifiPeers[t.key]
		if !ok || rd.deviceID != t.deviceID {
			continue
		}
		if t.self {
			rd.agent, rd.agentAt = s.WifiSignalClass(), now
		}
		a, ok := rd.answer(now)
		switch {
		case !ok:
		case t.self:
			out.Self = a
		default:
			out.Peers[t.key] = a
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// answer is what the page may draw from the reading, ok=false for unknown.
func (rd wifiPeerReading) answer(now time.Time) (wifiPeerAnswer, bool) {
	if rd.got.IsZero() || now.Sub(rd.got) >= wifiPeerKeep {
		return wifiPeerAnswer{}, false
	}
	signal := rd.signal
	if now.Sub(rd.agentAt) < wifiPeerKeep {
		signal = wifilink.ApplyAgentClass(signal, rd.link, rd.agent)
	}
	switch {
	case rd.link == wifilink.LinkWired:
		return wifiPeerAnswer{Link: rd.link}, true
	case rd.link == wifilink.LinkWifi && wifiClassRank(signal) > 0:
		return wifiPeerAnswer{Signal: signal, Link: rd.link}, true
	}
	return wifiPeerAnswer{}, false
}

// wifiPeerTargets lists this speaker and the reachable ones of the peer list
// as the agent holds it, without a browse.
func (s *Server) wifiPeerTargets() []wifiPeerTarget {
	var out []wifiPeerTarget
	if s.boxHost != "" {
		out = append(out, wifiPeerTarget{key: wifiPeerSelf, host: s.boxHost, self: true})
	}
	if s.cachedPeersFn == nil {
		return out
	}
	n := 0
	for _, p := range s.cachedPeersFn() {
		ip, port := fleetPeerAddr(p)
		if !p.Reachable || !isLANPeer(ip) {
			continue
		}
		if n++; n > fleetMaxPeers {
			break
		}
		out = append(out, wifiPeerTarget{key: ip, host: ip, deviceID: p.DeviceID, port: port})
	}
	return out
}

// refreshWifiPeers reads every target whose reading is due. One round at a
// time: a second caller waits for the first and then finds the readings fresh.
func (s *Server) refreshWifiPeers(ctx context.Context, targets []wifiPeerTarget) {
	s.wifiPeersFlight.Lock()
	defer s.wifiPeersFlight.Unlock()

	now := time.Now()
	var due []wifiPeerTarget
	s.wifiPeersMu.Lock()
	for k, rd := range s.wifiPeers {
		if now.Sub(rd.at) >= wifiPeerKeep {
			delete(s.wifiPeers, k)
		}
	}
	for _, t := range targets {
		if rd, ok := s.wifiPeers[t.key]; !ok || rd.deviceID != t.deviceID || now.Sub(rd.at) >= wifiPeerMaxAge {
			due = append(due, t)
		}
	}
	s.wifiPeersMu.Unlock()

	slots := make(chan struct{}, wifiPeerParallel)
	var wg sync.WaitGroup
	for _, t := range due {
		wg.Add(1)
		slots <- struct{}{}
		go func(t wifiPeerTarget) {
			defer wg.Done()
			defer func() { <-slots }()
			s.readWifiPeer(ctx, t, now)
		}(t)
	}
	wg.Wait()
}

// readWifiPeer takes one reading and files it. A failed one keeps what was
// known before, for as long as wifiPeerKeep allows.
func (s *Server) readWifiPeer(ctx context.Context, t wifiPeerTarget, now time.Time) {
	s.wifiPeersMu.Lock()
	rd := s.wifiPeers[t.key]
	s.wifiPeersMu.Unlock()
	if rd.deviceID != t.deviceID {
		rd = wifiPeerReading{deviceID: t.deviceID}
	}
	rd.at = now

	fetch := func(ctx context.Context, path string) ([]byte, error) {
		return s.fetchWifiDoc(ctx, t, "http://"+t.host+":8090"+path)
	}
	agentCh := make(chan string, 1)
	answered := false
	if t.self {
		agentCh <- ""
	} else {
		go func() {
			class, ok := s.askPeerWifiClass(ctx, t)
			answered = ok
			agentCh <- class
		}()
	}
	signal, link, err := wifilink.Read(ctx, fetch)
	class := <-agentCh // answered is settled once this returns
	if answered {
		rd.agent, rd.agentAt = class, now
	}
	if err == nil {
		agentKnown := t.self || answered || (rd.agent != "" && now.Sub(rd.agentAt) < wifiPeerKeep)
		if signal == "POOR_SIGNAL" && !agentKnown && !firmwareIdle(ctx, fetch) {
			// Nobody vouches for this one: like a failed read, it leaves the
			// last good reading standing.
			err = errWifiUnvouched
		}
	}
	if err == nil {
		rd.signal, rd.link, rd.got = signal, link, now
	}

	s.wifiPeersMu.Lock()
	defer s.wifiPeersMu.Unlock()
	if s.wifiPeers == nil {
		s.wifiPeers = map[string]wifiPeerReading{}
	}
	s.wifiPeers[t.key] = rd
}

// askPeerWifiClass reads the class a peer's own agent stands behind. ok is
// false when the agent did not answer; "" with ok means it has no reading, or
// is too old to have one, and the firmware's class counts.
func (s *Server) askPeerWifiClass(ctx context.Context, t wifiPeerTarget) (class string, ok bool) {
	for _, port := range fleetPorts(t.port) {
		b, err := s.fetchWifiDoc(ctx, t, fleetPeerBase(t.host, port)+"/api/agent/version")
		if err != nil {
			continue
		}
		var v struct {
			WifiSignal string `json:"wifiSignal"`
		}
		if json.Unmarshal(b, &v) != nil {
			continue
		}
		return strings.ToUpper(strings.TrimSpace(v.WifiSignal)), true
	}
	return "", false
}

// firmwareIdle reports whether the speaker's firmware says it is not playing.
// No answer is not an idle speaker.
func firmwareIdle(ctx context.Context, fetch wifilink.Fetch) bool {
	b, err := fetch(ctx, "/now_playing")
	if err != nil {
		return false
	}
	np := boxapi.ParseNowPlaying(b)
	if np == nil || np.Source == "" {
		return false
	}
	return np.PlayStatus != "PLAY_STATE" && np.PlayStatus != "BUFFERING_STATE"
}

// fetchWifiDoc GETs one small document of a speaker. A peer is dialled through
// the guarded client, which refuses loopback and link-local addresses.
func (s *Server) fetchWifiDoc(ctx context.Context, t wifiPeerTarget, u string) ([]byte, error) {
	if s.wifiDocFn != nil {
		return s.wifiDocFn(ctx, u)
	}
	ctx, cancel := context.WithTimeout(ctx, wifiPeerTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Close = true // one document every few minutes, no connection to keep
	client := &http.Client{Timeout: wifiPeerTimeout}
	if !t.self {
		client = fleetClient(wifiPeerTimeout)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, wifiPeerDocMax+1))
	if err == nil && len(b) > wifiPeerDocMax {
		return nil, errors.New("answer too large")
	}
	return b, err
}
