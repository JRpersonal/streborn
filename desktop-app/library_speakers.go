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
	"strings"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/dlna"
)

const (
	// speakerServersBudget bounds the whole step. The SSDP sweep next to it
	// listens for at least 5 s, so a scan takes no longer than before.
	speakerServersBudget = 5 * time.Second
	// speakerServersAskTimeout bounds one speaker's answer, so a speaker that
	// is off leaves room for the next one.
	speakerServersAskTimeout = 3 * time.Second
	// speakerServersEnough is how many speakers have to name a server before no
	// further one is asked. They all sit in the same network; the second is
	// there because one that just started knows only part of it.
	speakerServersEnough = 2
	// speakerServersParallel is how many speakers are asked at a time.
	speakerServersParallel = 2
	// speakerServersMaxAsked bounds the requests in a home with many speakers
	// and no media server.
	speakerServersMaxAsked = 6
	// speakerServersMaxBody and speakerServersMaxLocations bound what is taken
	// from the speakers' answers: one answer's size, and the descriptions
	// fetched in one scan.
	speakerServersMaxBody      = 1 << 16
	speakerServersMaxLocations = 16
	// speakerServersFetches is how many descriptions are fetched at a time.
	speakerServersFetches = 4
)

// speakerServerAddrAllowed decides which addresses a media server a speaker
// named may have. A variable so a test can let its loopback servers through.
var speakerServerAddrAllowed = net.IP.IsPrivate

// serversSeenBySpeakers asks the known speakers for the media servers they see
// and returns the ones that answer right now.
func (a *App) serversSeenBySpeakers(ctx context.Context) []dlna.Server {
	boxes := speakersToAsk(a.backupBoxes())
	if len(boxes) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, speakerServersBudget)
	defer cancel()
	// Cancelled as soon as enough speakers named their servers.
	askCtx, stopAsking := context.WithCancel(ctx)
	defer stopAsking()

	var (
		mu                     sync.Mutex
		asked, answered, named int
		locations              = map[string]bool{}
		out                    []dlna.Server
		askers, fetches        sync.WaitGroup
		slots                  = make(chan struct{}, speakerServersFetches)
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
				if askCtx.Err() != nil {
					return
				}
				mu.Lock()
				asked++
				mu.Unlock()
				locs, ok := fetchSpeakerServerLocations(askCtx, client, b)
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
				if len(locs) > 0 {
					named++
				}
				if named >= speakerServersEnough {
					stopAsking()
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

// speakersToAsk picks the speakers to ask: none that is offline, the ones that
// missed the last refresh last, and no more than speakerServersMaxAsked. The
// STR Raspberry Pi speaker has no such list.
func speakersToAsk(boxes []BoxInfo) []BoxInfo {
	var ready, doubtful []BoxInfo
	for _, b := range boxes {
		switch {
		case b.Host == "" || b.Port == 0 || b.Offline || b.PiSpeaker:
		case b.Unreachable:
			doubtful = append(doubtful, b)
		default:
			ready = append(ready, b)
		}
	}
	ready = append(ready, doubtful...)
	return ready[:min(len(ready), speakerServersMaxAsked)]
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
