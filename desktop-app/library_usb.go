package main

// Music sticks plugged into the speakers (Ideas #1136).
//
// A speaker's agent serves a FAT32 music stick as a small media server under
// :8888/usb/, but does not announce it over SSDP. The Library finds it the way
// the phone page does: every STR speaker lists its stick in
// /api/library/servers (kind "usb"), with the address of its device
// description, or with the reason it is not served. A served stick is then
// described and browsed like any other server; a refused one becomes one line
// in the Library ("format the stick as FAT32", "this is the install stick").
//
// Nothing here is remembered: a stick is in the list exactly while it is in a
// speaker, so a pulled stick never lingers as a "not answering" entry.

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

// LibraryUSBNotice is a stick in a speaker that is not served, and why.
// Code is the agent's refusal: unsupported-model, install-stick, not-fat32,
// big-clusters or unreadable. The frontend shows one translated line per code.
type LibraryUSBNotice struct {
	Speaker string `json:"speaker"`
	Code    string `json:"code"`
}

// usbStick is a served stick, described.
type usbStick struct {
	Server  dlna.Server
	Speaker string
	// Label is the stick's volume label, "" when it has none (or the agent
	// is older than the field).
	Label string
}

// usbAgentEntry is one entry in an agent's /api/library/servers: the stick's,
// or (without a kind) a media server the user added to that speaker.
type usbAgentEntry struct {
	UDN      string `json:"udn"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Location string `json:"location"`
	Refusal  string `json:"refusal"`
	// Speaker is the name the speaker gives itself, Label the stick's volume
	// label; an agent from before these fields sends neither.
	Speaker string `json:"speaker"`
	Label   string `json:"label"`
}

// usbSpeakerName is the name a stick is listed under: the speaker's name as
// this app shows it, else the name the speaker's agent gives itself, else the
// discovery name unless it is only the "str-<ip>" placeholder, else the
// address. The placeholder is what a speaker found by probing its address is
// called until its name is read (discovery_probe.go), and an ST20 owner saw
// his stick listed as "USB stick (str-192.168.1.213)" for it (discussion
// #1136, 2026-11-22).
func usbSpeakerName(b BoxInfo, agentName string) string {
	if n := strings.TrimSpace(b.FriendlyName); n != "" {
		return n
	}
	if n := strings.TrimSpace(agentName); n != "" {
		return n
	}
	if n := strings.TrimSpace(b.Name); n != "" && !isPlaceholderBoxName(n) {
		return n
	}
	return b.Host
}

// isPlaceholderBoxName reports whether name is a stand-in rather than a
// speaker's name: "str-<ip>" from an address probe, or "STR-<hex>" (the tail of
// the device id) from an mDNS announce made before the name was known.
func isPlaceholderBoxName(name string) bool {
	if len(name) < 4 || !strings.EqualFold(name[:4], "str-") {
		return false
	}
	rest := name[4:]
	if net.ParseIP(rest) != nil {
		return true
	}
	if len(rest) < 4 {
		return false
	}
	for _, r := range rest {
		if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
			return false
		}
	}
	return true
}

// usbAskTimeout bounds one speaker's answer. The Library scan itself listens
// for at least 5 s, so a speaker that is off costs nothing extra.
const usbAskTimeout = 4 * time.Second

// speakerLibraries asks every STR speaker this app knows for its library list,
// in parallel: its music stick, and the media servers the user added to it.
// The stick joins the Library; the added servers tell the Library which of its
// servers is on no speaker yet. answered counts the speakers that sent a list,
// so "on none of them" is only ever said when at least one could be asked.
func (a *App) speakerLibraries(ctx context.Context) (sticks []usbStick, notices []LibraryUSBNotice, onSpeakers map[string]bool, answered int) {
	boxes := a.backupBoxes()
	var (
		mu sync.Mutex
		wg sync.WaitGroup
	)
	onSpeakers = map[string]bool{}
	client := &http.Client{Timeout: usbAskTimeout}
	for _, b := range boxes {
		if b.Host == "" || b.Port == 0 {
			continue
		}
		wg.Add(1)
		go func(b BoxInfo) {
			defer wg.Done()
			l := fetchSpeakerLibrary(ctx, client, b)
			mu.Lock()
			sticks = append(sticks, l.Sticks...)
			notices = append(notices, l.Notices...)
			for _, id := range l.Registered {
				onSpeakers[mediaServerKey(id)] = true
			}
			if l.Answered {
				answered++
			}
			mu.Unlock()
		}(b)
	}
	wg.Wait()
	return sticks, notices, onSpeakers, answered
}

// speakerLibrary is one speaker's /api/library/servers, read once per scan.
type speakerLibrary struct {
	Sticks  []usbStick
	Notices []LibraryUSBNotice
	// Registered holds the ids of the media servers added to this speaker
	// ("Add to speakers" here, or on the phone page): exactly the servers its
	// phone page lists.
	Registered []string
	// Answered is true when the speaker sent a list at all, even an empty one.
	Answered bool
}

// mediaServerKey is the form two media server ids are compared in. The PC's
// discovery reports a UDN as "uuid:...", the speakers keep it without the
// prefix, and the case is not reliable either.
func mediaServerKey(id string) string {
	id = strings.TrimSpace(id)
	if len(id) >= 5 && strings.EqualFold(id[:5], "uuid:") {
		id = id[5:]
	}
	return strings.ToUpper(id)
}

// fetchSpeakerLibrary reads one speaker's library list and describes a served
// stick. An older agent lists no stick entry, which simply yields no stick.
func fetchSpeakerLibrary(ctx context.Context, client *http.Client, b BoxInfo) speakerLibrary {
	var out speakerLibrary
	cctx, cancel := context.WithTimeout(ctx, usbAskTimeout)
	defer cancel()
	url := fmt.Sprintf("http://%s:%d/api/library/servers", b.Host, b.Port)
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, url, nil)
	if err != nil {
		return out
	}
	resp, err := client.Do(req)
	if err != nil {
		return out
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return out
	}
	var entries []usbAgentEntry
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&entries); err != nil {
		return out
	}
	out.Answered = true
	for _, e := range entries {
		if e.Kind != "usb" {
			if strings.TrimSpace(e.UDN) != "" {
				out.Registered = append(out.Registered, e.UDN)
			}
			continue
		}
		speaker := usbSpeakerName(b, e.Speaker)
		if e.Refusal != "" {
			out.Notices = append(out.Notices, LibraryUSBNotice{Speaker: speaker, Code: e.Refusal})
			continue
		}
		if e.UDN == "" || e.Location == "" {
			continue
		}
		srv, err := dlna.DescribeServer(cctx, e.Location)
		if err != nil || srv.UDN == "" {
			continue
		}
		out.Sticks = append(out.Sticks, usbStick{Server: srv, Speaker: speaker, Label: strings.TrimSpace(e.Label)})
	}
	return out
}

// LibraryUSBNotices lists the sticks the last Library scan found in a speaker
// but could not offer, so the Library can say what to do about each.
func (a *App) LibraryUSBNotices() []LibraryUSBNotice {
	a.libraryMu.Lock()
	defer a.libraryMu.Unlock()
	return append([]LibraryUSBNotice{}, a.usbNotices...)
}
