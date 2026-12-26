package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Copying every Spotify login to every speaker (Jens, 2026-12-20: "lassen sich
// nicht mehr als 1 Spotify-Account auf die Lautsprecher kopieren, bei mir wird
// immer nur einer angezeigt, nachdem ich einen der beiden auf alle kopiert
// habe").
//
// The copy used to take the login one speaker plays with and make it the one
// every other speaker plays with, so copying a second account replaced the
// first one in front everywhere. SyncAllSpotifyLogins gathers every login any
// speaker holds and stores each on every speaker that lacks it, as a stored
// copy: what a speaker plays with stays as it is, and a key of any of those
// accounts can switch to its login on any speaker. A speaker whose agent is too
// old for stored copies gets today's copy of one login and is named as such.

// spotifyLoginToCopy is one account's login on its way to the other speakers.
type spotifyLoginToCopy struct {
	id     string
	name   string
	plan   string // the plan that speaker knows for it, "" from an older agent
	blob   []byte // {"username","data"(,"name","plan")} as the agent stores it
	active bool   // read from a speaker that plays with it (freshest copy)
}

// spotifyLoginsOn is what one speaker answered: every login it holds on a new
// agent (all), or its one active login on an older one.
type spotifyLoginsOn struct {
	box    SpotifySyncTarget
	all    bool
	held   map[string]bool
	logins []spotifyLoginToCopy
	ok     bool
}

// SpotifyLoginCopyResult is what happened to one account on one speaker:
// "copied", "active" (the speaker had no login and now plays with it), "held"
// (it already had one, nothing written), "refused" (Spotify already rejected
// that login there) or "failed".
type SpotifyLoginCopyResult struct {
	Account string `json:"account"`
	Name    string `json:"name,omitempty"`
	Result  string `json:"result"`
	Detail  string `json:"detail,omitempty"`
}

// SpotifyLoginCopyTarget is one speaker's part of the copy. TooOld marks a
// speaker whose agent keeps only the login it plays with: it got one login the
// old way and needs the update for the others.
type SpotifyLoginCopyTarget struct {
	Speaker string                   `json:"speaker"`
	Host    string                   `json:"host"`
	TooOld  bool                     `json:"tooOld,omitempty"`
	Results []SpotifyLoginCopyResult `json:"results"`
}

// SyncAllSpotifyLogins copies every Spotify login any of boxes holds to every
// other speaker of boxes that lacks it. sourceHost, when set, names the speaker
// whose active login an older agent receives (the one login it can keep); ""
// means the first speaker that plays with one.
func (a *App) SyncAllSpotifyLogins(sourceHost string, boxes []SpotifySyncTarget) (map[string]any, error) {
	sourceHost = strings.TrimSpace(sourceHost)
	read := make([]spotifyLoginsOn, 0, len(boxes))
	for _, b := range boxes {
		if strings.TrimSpace(b.Host) == "" {
			continue
		}
		read = append(read, a.readSpotifyLogins(b))
	}
	// Every account once, the copy from a speaker that plays with it first.
	order := []string{}
	pool := map[string]spotifyLoginToCopy{}
	for _, r := range read {
		for _, l := range r.logins {
			key := strings.ToLower(l.id)
			cur, seen := pool[key]
			if !seen {
				order = append(order, key)
			}
			if !seen || (l.active && !cur.active) {
				if l.name == "" {
					l.name = cur.name
				}
				if l.plan == "" {
					l.plan = cur.plan
				}
				pool[key] = l
			} else {
				if cur.name == "" {
					cur.name = l.name
				}
				if cur.plan == "" {
					cur.plan = l.plan
				}
				pool[key] = cur
			}
		}
	}
	if len(pool) == 0 {
		return nil, fmt.Errorf("no speaker is logged into Spotify yet. Log one speaker into Spotify first (pick it in the Spotify app and play a track), then sync")
	}
	// The one login an older agent can take: the chosen speaker's, else the
	// first speaker that plays with one.
	var single *spotifyLoginToCopy
	singleFrom := -1
	for i, r := range read {
		if sourceHost != "" && r.box.Host != sourceHost {
			continue
		}
		for _, l := range r.logins {
			if l.active {
				c := l
				single, singleFrom = &c, i
				break
			}
		}
		if single != nil {
			break
		}
	}
	if single == nil {
		for _, key := range order {
			c := pool[key]
			single = &c
			break
		}
	}

	targets := []SpotifyLoginCopyTarget{}
	synced := []string{}
	failed := map[string]string{}
	copies := 0
	for i, r := range read {
		label := r.box.Name
		if label == "" {
			label = r.box.Host
		}
		if !r.ok {
			failed[label] = "the speaker did not answer"
			continue
		}
		t := SpotifyLoginCopyTarget{Speaker: label, Host: r.box.Host, Results: []SpotifyLoginCopyResult{}}
		gotOne := false
		if !r.all {
			t.TooOld = true
			if single == nil || i == singleFrom || r.held[strings.ToLower(single.id)] {
				targets = append(targets, t)
				continue
			}
			res := SpotifyLoginCopyResult{Account: single.id, Name: single.name, Result: "copied"}
			if err := a.postSpotifyLogin(r.box, "/spotify/credential", single.blob); err != nil {
				res.Result, res.Detail = "failed", err.Error()
				failed[label] = err.Error()
			} else {
				gotOne = true
				copies++
			}
			t.Results = append(t.Results, res)
		} else {
			for _, key := range order {
				l := pool[key]
				if r.held[key] {
					continue
				}
				res := SpotifyLoginCopyResult{Account: l.id, Name: l.name}
				res.Result, res.Detail = a.storeSpotifyLogin(r.box, l)
				switch res.Result {
				case "copied", "active":
					gotOne = true
					copies++
				case "failed":
					failed[label] = res.Detail
				}
				t.Results = append(t.Results, res)
			}
		}
		if gotOne {
			synced = append(synced, label)
		}
		targets = append(targets, t)
	}
	// Counts only: which accounts they were is nobody's business in a log.
	a.logger.Info("spotify: copied every login to the speakers", "accounts", len(pool), "copies", copies, "speakers", len(synced), "failed", len(failed))
	return map[string]any{"accounts": len(pool), "copies": copies, "targets": targets, "synced": synced, "failed": failed}, nil
}

// readSpotifyLogins asks one speaker for every login it holds (?all=1). An
// older agent ignores the query and answers its active login alone.
func (a *App) readSpotifyLogins(b SpotifySyncTarget) spotifyLoginsOn {
	out := spotifyLoginsOn{box: b, held: map[string]bool{}}
	resp, err := a.boxDo(b.Host, b.Port, http.MethodGet, "/spotify/credential?all=1", "", "")
	if err != nil {
		return out
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
	out.ok = true // it answered; a 404 is a speaker that holds no login
	if resp.StatusCode != http.StatusOK || len(data) == 0 {
		return out
	}
	var reply struct {
		Username string `json:"username"`
		All      bool   `json:"all"`
		Accounts []struct {
			Username string `json:"username"`
			Data     []byte `json:"data"`
			Active   bool   `json:"active"`
			Name     string `json:"name"`
			Plan     string `json:"plan"`
		} `json:"accounts"`
	}
	if json.Unmarshal(data, &reply) != nil {
		return out
	}
	if !reply.All {
		if id := strings.TrimSpace(reply.Username); id != "" {
			out.held[strings.ToLower(id)] = true
			out.logins = append(out.logins, spotifyLoginToCopy{id: id, blob: data, active: true})
		}
		return out
	}
	out.all = true
	for _, l := range reply.Accounts {
		id := strings.TrimSpace(l.Username)
		if id == "" || len(l.Data) == 0 {
			continue
		}
		blob, err := json.Marshal(map[string]any{"username": id, "data": l.Data})
		if err != nil {
			continue
		}
		out.held[strings.ToLower(id)] = true
		out.logins = append(out.logins, spotifyLoginToCopy{id: id, name: strings.TrimSpace(l.Name), plan: strings.TrimSpace(l.Plan), blob: blob, active: l.Active})
	}
	return out
}

// storeSpotifyLogin stores one login on a speaker as a stored copy (?store=1).
func (a *App) storeSpotifyLogin(b SpotifySyncTarget, l spotifyLoginToCopy) (result, detail string) {
	var cred map[string]any
	if json.Unmarshal(l.blob, &cred) != nil {
		return "failed", "the login could not be read"
	}
	if l.name != "" {
		cred["name"] = l.name
	}
	if l.plan != "" {
		cred["plan"] = l.plan // an agent that does not know the field ignores it
	}
	body, err := json.Marshal(cred)
	if err != nil {
		return "failed", err.Error()
	}
	resp, err := a.boxDo(b.Host, b.Port, http.MethodPost, "/spotify/credential?store=1", "application/json", string(body))
	if err != nil {
		return "failed", err.Error()
	}
	defer resp.Body.Close()
	var reply struct {
		Active bool `json:"active"`
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	switch resp.StatusCode {
	case http.StatusOK:
		if json.Unmarshal(raw, &reply) == nil && reply.Active {
			return "active", ""
		}
		return "copied", ""
	case http.StatusConflict:
		return "refused", ""
	default:
		return "failed", resp.Status
	}
}

// postSpotifyLogin is the older copy: the speaker plays with what it receives.
func (a *App) postSpotifyLogin(b SpotifySyncTarget, path string, blob []byte) error {
	resp, err := a.boxDo(b.Host, b.Port, http.MethodPost, path, "application/octet-stream", string(blob))
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s", resp.Status)
	}
	return nil
}

// spotifyAccountsOf is every account the Spotify keys among presets were saved
// with, once each, in key order; a key saved without one adds nothing.
func spotifyAccountsOf(presets []Preset) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range presets {
		id := strings.TrimSpace(p.Account)
		if p.Type != "spotify" || id == "" || seen[strings.ToLower(id)] {
			continue
		}
		seen[strings.ToLower(id)] = true
		out = append(out, id)
	}
	return out
}

// transferSpotifyLogins carries the Spotify login a copied key needs to the
// speaker it was copied to: the login of each account the keys were saved with
// (accounts), stored beside the one the target plays with, so the key plays
// there and nothing else on the target changes. A key saved without an account
// takes the source's active login, also as a stored copy. The copy of keys and
// the key share used to send the source's ACTIVE login and make it the one the
// target plays with, whatever account the key belonged to (Jens, 2026-12-20).
//
// An older agent on either side keeps today's transfer (transferSpotifyCredential).
// Best-effort like that one: every failure is logged and swallowed, the keys
// themselves have landed.
func (a *App) transferSpotifyLogins(srcHost string, srcPort int, dstHost string, dstPort int, accounts []string) {
	src := a.readSpotifyLogins(SpotifySyncTarget{Host: srcHost, Port: srcPort})
	if !src.ok {
		a.logger.Warn("copy presets: source Spotify logins not readable", "src", srcHost)
		return
	}
	if !src.all {
		a.transferSpotifyCredential(srcHost, srcPort, dstHost, dstPort)
		return
	}
	if len(src.logins) == 0 {
		a.logger.Info("copy presets: source has no stored Spotify login, skipping credential transfer", "src", srcHost)
		return
	}
	all, held, ok := a.heldSpotifyLogins(SpotifySyncTarget{Host: dstHost, Port: dstPort})
	if !ok {
		a.logger.Warn("copy presets: target did not say which Spotify logins it keeps", "dst", dstHost)
		return
	}
	if !all {
		a.transferSpotifyCredential(srcHost, srcPort, dstHost, dstPort)
		return
	}
	want := map[string]bool{}
	for _, id := range accounts {
		want[strings.ToLower(id)] = true
	}
	stored, already, missing := 0, 0, 0
	found := map[string]bool{}
	for _, l := range src.logins {
		key := strings.ToLower(l.id)
		if (len(want) > 0 && !want[key]) || (len(want) == 0 && !l.active) {
			continue
		}
		found[key] = true
		if held[key] {
			already++
			continue
		}
		res, detail := a.storeSpotifyLogin(SpotifySyncTarget{Host: dstHost, Port: dstPort}, l)
		if res == "copied" || res == "active" {
			stored++
			continue
		}
		a.logger.Warn("copy presets: target did not keep a Spotify login", "dst", dstHost, "result", res, "detail", detail)
	}
	for key := range want {
		if !found[key] {
			missing++
		}
	}
	// Counts only: which accounts they were is nobody's business in a log.
	a.logger.Info("copy presets: Spotify logins stored with the keys", "src", srcHost, "dst", dstHost,
		"stored", stored, "alreadyThere", already, "notOnSource", missing)
}

// heldSpotifyLogins asks a speaker which logins it keeps (?accounts=1). all is
// false for an agent that keeps only the one it plays with.
func (a *App) heldSpotifyLogins(b SpotifySyncTarget) (all bool, held map[string]bool, ok bool) {
	held = map[string]bool{}
	resp, err := a.boxDo(b.Host, b.Port, http.MethodGet, "/spotify/credential?accounts=1", "", "")
	if err != nil {
		return false, held, false
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	var reply struct {
		All      bool `json:"all"`
		Accounts []struct {
			Username string `json:"username"`
		} `json:"accounts"`
	}
	if resp.StatusCode == http.StatusOK && json.Unmarshal(data, &reply) == nil && reply.All {
		for _, l := range reply.Accounts {
			if id := strings.TrimSpace(l.Username); id != "" {
				held[strings.ToLower(id)] = true
			}
		}
		return true, held, true
	}
	return false, held, true
}
