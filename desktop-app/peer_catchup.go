package main

import (
	"context"
	"encoding/json"
	"net"
	"strconv"
	"sync"
	"time"
)

// A speaker the search at the start missed (one slow answer over Wi-Fi is
// enough) stayed missing for the whole session: the minute refresh only asks
// the speakers already on the list, and the remembered list is rewritten
// without it, so the next start does not ask it directly either. The other
// speakers know it, though. Every few minutes one of them is asked for its
// list, and who is not on ours and answers joins it.

const (
	peerCatchupEvery = 5 * time.Minute
	peerCatchupMax   = 16
	// The list of a speaker that has to search first, then the answers.
	peerCatchupBudget = 15 * time.Second
)

// startPeerCatchup takes the look when it is due. In the background: a speaker
// asked for the first time in a while searches the network itself and needs
// some four seconds, which the refresh must not wait for. Who joins shows up
// with the next refresh.
func (a *App) startPeerCatchup(known []BoxInfo) {
	a.peerCatchupMu.Lock()
	due := a.peerCatchupAt.IsZero() || time.Since(a.peerCatchupAt) >= peerCatchupEvery
	turn := a.peerCatchupTurn
	if due {
		a.peerCatchupAt = time.Now()
		a.peerCatchupTurn++
	}
	a.peerCatchupMu.Unlock()
	if !due {
		return
	}
	probe := a.probeSTRFn
	if probe == nil {
		probe = probeSTR
	}
	ctx, cancel := context.WithTimeout(a.appCtx(), peerCatchupBudget)
	go func() {
		defer cancel()
		if a.joinFound(peerCatchup(ctx, known, turn, probe)) > 0 {
			a.persistKnownSpeakers()
		}
	}()
}

// joinFound puts speakers on the list that are not on it by now.
func (a *App) joinFound(found []BoxInfo) int {
	a.discMu.Lock()
	defer a.discMu.Unlock()
	joined := 0
next:
	for _, b := range found {
		if _, reset := a.resetTombstones[b.Host]; reset || b.Host == "" {
			continue
		}
		for host, e := range a.discCache {
			if host == b.Host || (b.DeviceID != "" && e.box.DeviceID == b.DeviceID) {
				continue next
			}
		}
		if a.discCache == nil {
			a.discCache = map[string]discEntry{}
		}
		a.discCache[b.Host] = discEntry{box: b, seen: time.Now()}
		joined++
		a.logger.Info("discovery: another speaker named one the search had missed", "host", b.Host, "name", b.FriendlyName)
	}
	return joined
}

// peerCatchup returns the STR speakers another speaker lists and known lacks,
// each confirmed by an answer of its own.
func peerCatchup(ctx context.Context, known []BoxInfo, turn int, probe func(context.Context, string) (BoxInfo, bool)) []BoxInfo {
	listed := map[string]bool{}
	var ask []BoxInfo
	for _, b := range known {
		listed[b.Host] = true
		for _, alt := range splitAddrList(b.LANAddrs) {
			listed[alt] = true
		}
		if b.Kind == "str" && b.PortVerified && !b.Offline && b.Port > 0 {
			ask = append(ask, b)
		}
	}
	if len(ask) == 0 {
		return nil
	}
	hosts := speakerPeers(ctx, ask[turn%len(ask)])

	var out []BoxInfo
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, host := range hosts {
		if listed[host] {
			continue
		}
		listed[host] = true
		wg.Add(1)
		go func() {
			defer wg.Done()
			b, ok := probe(ctx, host)
			if !ok {
				return
			}
			mu.Lock()
			out = append(out, b)
			mu.Unlock()
		}()
	}
	wg.Wait()
	return out
}

// speakerPeers asks one speaker which other speakers it can reach right now.
func speakerPeers(ctx context.Context, b BoxInfo) []string {
	url := "http://" + net.JoinHostPort(b.Host, strconv.Itoa(b.Port)) + "/api/peers"
	body, err := httpGetSmall(ctx, url, 8*time.Second, 64<<10)
	if err != nil {
		return nil
	}
	var peers []struct {
		IP        string `json:"ip"`
		Reachable bool   `json:"reachable"`
	}
	if json.Unmarshal(body, &peers) != nil {
		return nil
	}
	var hosts []string
	for _, p := range peers {
		ip := net.ParseIP(p.IP)
		if !p.Reachable || ip == nil || !ip.IsGlobalUnicast() || len(hosts) == peerCatchupMax {
			continue
		}
		hosts = append(hosts, ip.String())
	}
	return hosts
}
