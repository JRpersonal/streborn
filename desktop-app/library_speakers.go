package main

// The media servers the speakers see, for the Library.
//
// SSDP is multicast, and a computer behind a full-tunnel VPN, a strict
// firewall, a guest network or some mesh routers gets no answer to it at all,
// while plain HTTP to the speakers and to the media server works. Every
// speaker keeps its own list of the media servers in the network, found by the
// firmware, with the address of each one's description. So a scan also asks a
// few speakers for that list and reads the descriptions directly.
//
// A speaker's list comes from a cache and may name a server that is long gone,
// so only a server whose description answers in this scan is taken. The
// addresses come from another device and are not trusted, see
// dlna.DescribeLANServer.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/dlna"
)

const (
	// speakerServersAskTimeout bounds one speaker's answer, so a speaker that
	// is off leaves room for the next one.
	speakerServersAskTimeout = 3 * time.Second
	// speakerServersParallel is how many speakers are asked at a time.
	speakerServersParallel = 3
	// speakerServersMaxAsked bounds the requests of one scan in a home with
	// many speakers. All of them are asked, whatever the first ones named: a
	// speaker may list only the router, or servers that are long gone.
	speakerServersMaxAsked = 6
	// speakerServersMaxBody and speakerServersMaxLocations bound what is taken
	// from the speakers' answers: one answer's size, and the descriptions
	// fetched in one scan.
	speakerServersMaxBody      = 1 << 16
	speakerServersMaxLocations = 16
	// speakerServersFetches is how many descriptions are fetched at a time.
	speakerServersFetches = 8
)

// speakerServersBudget is the time this step always gets. The SSDP sweep next
// to it listens for at least 5 s, so a scan takes no longer than before. A
// variable so a test need not wait it out.
var speakerServersBudget = 5 * time.Second

// speakerServerAddrAllowed decides which addresses a media server a speaker
// named may have. A variable so a test can let its loopback servers through.
var speakerServerAddrAllowed = net.IP.IsPrivate

// serversSeenBySpeakers asks the known speakers for the media servers they see
// and returns the ones that answer right now. It ends by itself when all have
// answered, and otherwise once its budget is spent and othersDone is closed:
// while the rest of the scan still runs, a slow server may take that time too.
func (a *App) serversSeenBySpeakers(ctx context.Context, othersDone <-chan struct{}) []dlna.Server {
	boxes := a.speakersToAsk(time.Now())
	if len(boxes) == 0 {
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	budget := time.AfterFunc(speakerServersBudget, func() {
		select {
		case <-othersDone:
		case <-ctx.Done():
		}
		cancel()
	})
	defer budget.Stop()

	var (
		mu              sync.Mutex
		asked, answered int
		locations       = map[string]bool{}
		out             []dlna.Server
		askers, fetches sync.WaitGroup
		slots           = make(chan struct{}, speakerServersFetches)
	)
	describe := func(loc string) {
		defer fetches.Done()
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		case <-ctx.Done():
			return
		}
		s, err := dlna.DescribeLANServer(ctx, loc, speakerServerAddrAllowed)
		if err != nil {
			a.logger.Debug("library: a server a speaker listed does not answer", "location", loc, "err", err.Error())
			return
		}
		mu.Lock()
		out = append(out, s)
		mu.Unlock()
	}

	client := &http.Client{
		Timeout:       speakerServersAskTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	queue := make(chan BoxInfo, len(boxes))
	for _, b := range boxes {
		queue <- b
	}
	close(queue)
	for range min(speakerServersParallel, len(boxes)) {
		askers.Add(1)
		go func() {
			defer askers.Done()
			for b := range queue {
				if ctx.Err() != nil {
					return
				}
				mu.Lock()
				asked++
				mu.Unlock()
				locs, ok := fetchSpeakerServerLocations(ctx, client, b)
				if !ok {
					continue
				}
				mu.Lock()
				answered++
				for _, loc := range locs {
					if locations[loc] || len(locations) >= speakerServersMaxLocations {
						continue
					}
					locations[loc] = true
					fetches.Add(1)
					go describe(loc)
				}
				mu.Unlock()
			}
		}()
	}
	askers.Wait()
	fetches.Wait()
	a.logger.Info("library: media servers named by the speakers",
		"speakersAsked", asked, "speakersAnswered", answered,
		"named", len(locations), "answering", len(out))
	return out
}

// speakersToAsk picks the speakers to ask, no more than speakerServersMaxAsked:
// the ones that answered last time first, then the ones that miss probes since
// a moment ago, then the ones that have not answered in this run of the app,
// since the first search may have missed one that is there. None that went
// silent for longer is asked. It reads the cache entries themselves, because a
// cached record carries no Offline mark. The STR Raspberry Pi speaker has no
// such list.
//
// With more speakers than that, each scan starts further along, so it is not
// always the same ones that are left out.
func (a *App) speakersToAsk(now time.Time) []BoxInfo {
	a.discMu.Lock()
	defer a.discMu.Unlock()
	var groups [3][]BoxInfo
	for _, e := range a.discCache {
		b := e.box
		if b.Kind == "stock" || b.PiSpeaker || b.Host == "" || b.Port == 0 {
			continue
		}
		switch {
		case e.neverAnswered:
			groups[2] = append(groups[2], b)
		case e.offlineAt(now):
		case !e.firstMiss.IsZero():
			groups[1] = append(groups[1], b)
		default:
			groups[0] = append(groups[0], b)
		}
	}
	turn := a.libraryAskTurn
	a.libraryAskTurn++
	var boxes []BoxInfo
	for _, g := range groups {
		sort.Slice(g, func(i, j int) bool {
			if g[i].Host != g[j].Host {
				return g[i].Host < g[j].Host
			}
			return g[i].Port < g[j].Port
		})
		room := speakerServersMaxAsked - len(boxes)
		if len(g) > room {
			g = nextInTurn(g, room, turn)
		}
		boxes = append(boxes, g...)
	}
	return boxes
}

// nextInTurn is the n speakers of g whose turn it is, going round.
func nextInTurn(g []BoxInfo, n, turn int) []BoxInfo {
	out := make([]BoxInfo, 0, n)
	for i := range n {
		out = append(out, g[(turn*n+i)%len(g)])
	}
	return out
}

// fetchSpeakerServerLocations reads the description addresses one speaker
// lists. ok is false when it sent no list: it is off, or its agent is older
// than the endpoint.
func fetchSpeakerServerLocations(ctx context.Context, client *http.Client, b BoxInfo) (locs []string, ok bool) {
	url := fmt.Sprintf("http://%s:%d/api/box/mediaservers", b.Host, b.Port)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, false
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, false
	}
	var list struct {
		Servers []struct {
			Location string `json:"location"`
		} `json:"servers"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, speakerServersMaxBody)).Decode(&list); err != nil {
		return nil, false
	}
	for _, s := range list.Servers {
		// A server the user added that is not in the network right now is
		// listed without an address.
		if loc := strings.TrimSpace(s.Location); loc != "" {
			locs = append(locs, loc)
		}
	}
	return locs, true
}
