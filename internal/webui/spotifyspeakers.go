// spotifyspeakers.go asks the other STR speakers of the household about their
// Spotify accounts: which plan each account is on, and which one a speaker is
// playing right now (internal/spotify/householdspeakers.go says what for).
//
// Two reads per speaker, both answered from what its agent holds: GET
// /spotify/info (the account it is logged in as, its plan, whether it plays) and
// GET /spotify/credential?accounts=1 (every account it stores, with plans, never
// a login). Neither wakes the speaker or touches what it plays. An older agent
// leaves out what it does not know.

package webui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/netutil"
)

// SpotifySpeakerAccount is what one other speaker says about one account.
type SpotifySpeakerAccount struct {
	Account string
	Plan    string
	Active  bool // the account that speaker is logged in as
	Playing bool // it plays it right now
}

// SpotifySpeakers is what the other speakers said. Asked and Answered count
// speakers.
type SpotifySpeakers struct {
	Asked, Answered int
	Accounts        []SpotifySpeakerAccount
}

// spotifySpeakerAllowed is the LAN check on an address of the peer list; a
// variable only because the tests' speakers sit on loopback.
var spotifySpeakerAllowed = isLANPeer

// spotifySpeakerClient makes the calls. The caller's context sets the time;
// nothing is followed anywhere else.
var spotifySpeakerClient = func() *http.Client {
	c := netutil.GuardedClient(4 * time.Second)
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c
}()

// SpotifyOnOtherSpeakers asks every speaker of the peer list at once and returns
// what was said by the time ctx ends. The list is taken as it stands: no browse.
func (s *Server) SpotifyOnOtherSpeakers(ctx context.Context) SpotifySpeakers {
	if s.cachedPeersFn == nil {
		return SpotifySpeakers{}
	}
	var (
		mu   sync.Mutex
		out  SpotifySpeakers
		wg   sync.WaitGroup
		seen = map[string]bool{}
	)
	for _, p := range s.cachedPeersFn() {
		ip, port := fleetPeerAddr(p)
		if ip == "" || seen[ip] || !spotifySpeakerAllowed(ip) || (s.boxHost != "" && ip == s.boxHost) {
			continue
		}
		seen[ip] = true
		wg.Add(1)
		go func() {
			defer wg.Done()
			askSpotifySpeaker(ctx, ip, port, func(first bool, accounts []SpotifySpeakerAccount) {
				mu.Lock()
				defer mu.Unlock()
				if first {
					out.Answered++
				}
				out.Accounts = append(out.Accounts, accounts...)
			})
		}()
		if len(seen) == fleetMaxPeers {
			break
		}
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
	}
	mu.Lock()
	defer mu.Unlock()
	return SpotifySpeakers{Asked: len(seen), Answered: out.Answered, Accounts: append([]SpotifySpeakerAccount(nil), out.Accounts...)}
}

// askSpotifySpeaker asks one speaker. Both agent ports are tried at the same
// time, because the wrong one for its chassis swallows the connection instead of
// refusing it, which would use up a key press's second. said is called with each
// answer as it comes.
func askSpotifySpeaker(ctx context.Context, ip string, port int, said func(first bool, accounts []SpotifySpeakerAccount)) {
	type info struct {
		Account string `json:"account"`
		Product string `json:"product"`
		Playing bool   `json:"playing"`
	}
	type answer struct {
		base string
		info info
		err  error
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ports := fleetPorts(port)
	answers := make(chan answer, len(ports))
	for _, p := range ports {
		go func() {
			a := answer{base: "http://" + net.JoinHostPort(ip, strconv.Itoa(p))}
			a.err = spotifySpeakerJSON(ctx, a.base+"/spotify/info", &a.info)
			answers <- a
		}()
	}
	for range ports {
		a := <-answers
		if a.err != nil {
			continue
		}
		var active []SpotifySpeakerAccount
		if id := strings.TrimSpace(a.info.Account); id != "" {
			active = append(active, SpotifySpeakerAccount{Account: id, Plan: a.info.Product, Active: true, Playing: a.info.Playing})
		}
		said(true, active)
		var list struct {
			All      bool                  `json:"all"`
			Accounts []SpotifyAccountLogin `json:"accounts"`
		}
		if spotifySpeakerJSON(ctx, a.base+"/spotify/credential?accounts=1", &list) != nil || !list.All {
			return
		}
		var stored []SpotifySpeakerAccount
		for _, l := range list.Accounts {
			stored = append(stored, SpotifySpeakerAccount{Account: l.Username, Plan: l.Plan})
		}
		said(false, stored)
		return
	}
}

// spotifySpeakerJSON reads one JSON answer. Anything of another type is dropped
// unread: an agent from before the account list answers ?accounts=1 with its
// login (application/octet-stream), which is not asked for here.
func spotifySpeakerJSON(ctx context.Context, url string, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Close = true // asked rarely: no idle connection stays open
	resp, err := spotifySpeakerClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	if t, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); t != "application/json" {
		return errors.New("not JSON")
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 256<<10)).Decode(into)
}
