package main

import (
	"fmt"
	"strconv"
	"strings"
)

// What the radio sees after a failed attempt to get the Wi-Fi back.
//
// #2879: a SoundTouch 20 stayed without association for half an hour at a time
// at an excellent signal, its supplicant accepted a "reconnect", and the log
// could not say whether the access point was out of reach or the speaker did
// not try. "wpa_cli scan_results" reads the list the supplicant already holds;
// it starts no scan. It is read once per failed attempt. Only whether the
// speaker's own network is in it, on which band and how strong leaves this
// file, never a name or an access point's address.

// wifiSight is one reading of the scan list.
type wifiSight struct {
	Visible bool `json:"visible"`
	// Dbm24 and Dbm5 are the strongest access point of the own network per
	// band, 0 for none.
	Dbm24 int `json:"dbm24GHz,omitempty"`
	Dbm5  int `json:"dbm5GHz,omitempty"`
	// Seen counts everything in the list: 0 means the radio heard nobody, or
	// has not scanned lately. Hidden counts the entries without a name; the
	// own network may be one of them.
	Seen   int `json:"networksSeen"`
	Hidden int `json:"hiddenSeen"`
}

// ownNetworks are the names of the enabled networks in "wpa_cli list_networks"
// output, in the supplicant's own escaping, which scan_results shares. Kept in
// memory for the comparison only.
func ownNetworks(raw string) []string {
	var out []string
	for _, line := range strings.Split(raw, "\n") {
		if enabledNetworks(line) == 0 {
			continue
		}
		if f := strings.Split(strings.TrimRight(line, "\r"), "\t"); f[1] != "" {
			out = append(out, f[1])
		}
	}
	return out
}

// parseWifiSight reads "wpa_cli scan_results": one line per access point with
// its address, frequency, signal level, flags and name, separated by tabs.
func parseWifiSight(raw string, own []string) wifiSight {
	var s wifiSight
	for _, line := range strings.Split(raw, "\n") {
		f := strings.SplitN(strings.TrimRight(line, "\r"), "\t", 5)
		if len(f) < 4 {
			continue
		}
		freq, err1 := strconv.Atoi(f[1])
		dbm, err2 := strconv.Atoi(f[2])
		if err1 != nil || err2 != nil {
			continue
		}
		s.Seen++
		// A hidden network has no name, or one of zero bytes.
		if len(f) < 5 || strings.ReplaceAll(f[4], `\x00`, "") == "" {
			s.Hidden++
			continue
		}
		for _, name := range own {
			if f[4] != name {
				continue
			}
			s.Visible = true
			best := &s.Dbm24
			if freq >= 5000 {
				best = &s.Dbm5
			}
			if *best == 0 || dbm > *best {
				*best = dbm
			}
			break
		}
	}
	return s
}

func (s wifiSight) attrs() []any {
	signal := func(dbm int) string {
		if dbm == 0 {
			return "none"
		}
		return fmt.Sprintf("%d dBm", dbm)
	}
	return []any{"ownNetworkVisible", s.Visible, "on24GHz", signal(s.Dbm24), "on5GHz", signal(s.Dbm5),
		"networksSeen", s.Seen, "hiddenSeen", s.Hidden}
}

// lookAround reads the scan list after an attempt that did not bring the
// association back. Hands off in the same cases as the attempt itself. Caller
// holds r.mu.
func (r *leaseRecovery) lookAround(obs leaseObservation) *wifiSight {
	if len(r.ownNetworks) == 0 || obs.Cable || r.inSetup() || r.wlanBusy() {
		return nil
	}
	raw, err := r.wpa(obs.Iface, "scan_results")
	if err != nil || !strings.HasPrefix(raw, "bssid") {
		return nil
	}
	s := parseWifiSight(raw, r.ownNetworks)
	return &s
}
