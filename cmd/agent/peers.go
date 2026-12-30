// Peer roster: discovery, NAND persistence, and reachability probing
// of other STR speakers on the LAN.

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/JRpersonal/streborn/discovery"
	"github.com/JRpersonal/streborn/internal/atomicfile"
	"github.com/JRpersonal/streborn/internal/webui"
)

// --- Peer discovery for the on-box web UI "Other speakers" section ---

// peerEntry accumulates what we know about one other STR speaker across mDNS
// sweeps, so a peer missed in a single lossy round is not dropped from the list.
type peerEntry struct {
	name string
	// deviceID is the speaker's own identity, which survives an address
	// change. The roster is keyed by IP, so without it a speaker that moves
	// (cable to Wi-Fi, a new DHCP lease) arrives as a brand new entry under a
	// stand-in name while its old entry lingers alongside, and the owner sees
	// both a wrong name and a duplicate until the stale one ages out (#494).
	deviceID string
	// boxDeviceID is the FIRMWARE's own id for the same speaker, announced
	// alongside the agent id over mDNS.
	//
	// On a two-chip chassis the two differ, and both are legitimate names for
	// one speaker. Keeping only the agent id is what killed every group-key
	// press on those boxes: the desktop app deliberately stores the FIRMWARE
	// id in a template member, the guard in groupkeys compared it against the
	// announced id, they never matched, and every press was refused with
	// "another speaker answers at this address now" on a LAN where nothing had
	// moved. Measured 2026-09-26 on three ST10s (sm2, ids differ) against an
	// ST30 and a Portable (scm, ids identical), so the split is the chassis,
	// not the model.
	boxDeviceID string
	port        int // last web port that answered (0 = never reached)
	lastSeen    time.Time
	reachable   bool // answered a web-port probe on the most recent sweep
	// pi marks the STR Raspberry Pi speaker (mDNS TXT piSpeaker=true or a
	// Pi seed). The phone page lists it but never offers to group it.
	pi bool
	// model is the announced model (mDNS TXT model, or an app seed), kept so
	// the phone page knows a CineMate when it offers a group (#2755).
	model string
}

// peerRegistry owns the peer roster: the per-IP map, the lock that guards it,
// the sweep and persistence bookkeeping, and the file it is persisted to.
//
// One instance serves the agent (built in buildStores and carried on the agent
// struct). A struct rather than package-level state so a test builds its own
// roster, pointed at its own file, instead of swapping the one every other
// test in the package shares.
type peerRegistry struct {
	mu       sync.Mutex
	byIP     map[string]*peerEntry
	browseAt time.Time
	probing  bool      // one fallback-probe goroutine at a time
	savedFP  string    // membership fingerprint of the last NAND write
	savedAt  time.Time // last NAND write (rate-limits lastSeen refreshes)
	// storePath is the roster's file on NAND, peersStorePath in production.
	storePath string
}

// isKnownPeer reports whether ip is a speaker in the roster (any entry not yet
// aged out, dimmed or not). POST /api/deezer/kept-login takes a copied login
// only from such a speaker.
func (r *peerRegistry) isKnownPeer(ip string) bool {
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.byIP[ip]
	return e != nil && time.Since(e.lastSeen) <= peerTTL
}

// newPeerRegistry returns an empty roster persisted at storePath.
func newPeerRegistry(storePath string) *peerRegistry {
	return &peerRegistry{byIP: map[string]*peerEntry{}, storePath: storePath}
}

// peersStorePath persists the peer list across reboots so the on-box page's
// speaker picker is complete from the first load. Requirement (Jens,
// 2026-07-26): better one speaker too many than one missing because a single
// mDNS round failed - the list only shrinks after peerTTL, never because of a
// momentary lookup failure or a reboot.
const peersStorePath = "/mnt/nv/streborn/peers.json"

// peerDiskEntry is the JSON shape of one persisted peer.
type peerDiskEntry struct {
	IP       string `json:"ip"`
	Name     string `json:"name"`
	DeviceID string `json:"deviceID,omitempty"`
	// BoxDeviceID persists the firmware id too. Without it the roster loses
	// that half at every reboot and only regains it on the next mDNS sweep, so
	// a group-key press in the boot window would be refused again for exactly
	// the reason this field exists to prevent.
	BoxDeviceID string    `json:"boxDeviceID,omitempty"`
	Port        int       `json:"port"`
	LastSeen    time.Time `json:"lastSeen"`
	PiSpeaker   bool      `json:"piSpeaker,omitempty"`
	Model       string    `json:"model,omitempty"`
}

// adoptPeerEntryLocked returns the roster entry for ip, moving an existing
// entry over when the SAME speaker has simply changed address.
//
// The roster is keyed by IP, so without this a speaker that moves (cable to
// Wi-Fi, a fresh DHCP lease) arrives as a brand new entry: it shows up under
// the stand-in name it announces until its real name is fetched, while its old
// entry lingers beside it as a stale twin. The owner sees a wrong name and a
// duplicate for as long as that takes (#494, reported again on v0.9.25 after
// the stand-in names themselves were fixed). The device ID survives the
// address change, so the entry follows the speaker and keeps the name that was
// already known.
//
// Caller holds r.mu.
func (r *peerRegistry) adoptPeerEntryLocked(ip, deviceID, boxDeviceID string) *peerEntry {
	e := r.byIP[ip]
	if e == nil {
		if deviceID != "" {
			for oldIP, old := range r.byIP {
				if old.deviceID == deviceID && oldIP != ip {
					e = old
					delete(r.byIP, oldIP)
					break
				}
			}
		}
		if e == nil {
			e = &peerEntry{}
		}
		r.byIP[ip] = e
	}
	// A different speaker can take over an old address. The Pi flag belongs
	// and the model belong to the speaker, not to the IP, so clear them when
	// the identity changes. The browse loop then sets them again from the
	// fresh report.
	identityChanged := false
	if deviceID != "" {
		if e.deviceID != "" && !strings.EqualFold(e.deviceID, deviceID) {
			identityChanged = true
		}
		e.deviceID = deviceID
	}
	if boxDeviceID != "" {
		if e.boxDeviceID != "" && !strings.EqualFold(e.boxDeviceID, boxDeviceID) {
			identityChanged = true
		}
		e.boxDeviceID = boxDeviceID
	}
	if identityChanged {
		e.pi = false
		e.model = ""
	}
	return e
}

// peerWebPort returns the agent port a listed peer answered on last, or 0
// when it is unknown or the address is not in the roster. The group-key
// toggle uses it as the first port to try for the main speaker's agent.
func (r *peerRegistry) peerWebPort(ip string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e := r.byIP[ip]; e != nil {
		return e.port
	}
	return 0
}

// peerIPByDeviceID returns the address the roster currently holds for a
// peer's deviceID, or "" when no peer carries that id. A reachable entry wins
// over a dimmed one should the same id ever sit under two addresses. The
// group-key toggle resolves a template's speakers through it, because the
// template stores the addresses of the day it was saved and a DHCP
// renumbering hands those to other speakers.
func (r *peerRegistry) peerIPByDeviceID(deviceID string) string {
	deviceID = strings.TrimSpace(deviceID)
	if deviceID == "" {
		return ""
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	best := ""
	for ip, e := range r.byIP {
		// Either id names the speaker. A template member carries the FIRMWARE
		// id, so matching only the announced one meant a speaker that moved
		// could never be found again on a two-chip chassis.
		if !strings.EqualFold(e.deviceID, deviceID) &&
			!strings.EqualFold(e.boxDeviceID, deviceID) {
			continue
		}
		if e.reachable {
			return ip
		}
		if best == "" || ip < best {
			best = ip
		}
	}
	return best
}

// peerDeviceIDAt returns the deviceID the roster knows the peer at ip by, or
// "" when the address is not listed or its id is unknown.
func (r *peerRegistry) peerDeviceIDAt(ip string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e := r.byIP[strings.TrimSpace(ip)]; e != nil {
		return e.deviceID
	}
	return ""
}

// peerDeviceIDsAt returns every id the roster knows the speaker at ip by: the
// announced agent id and, on a two-chip chassis, the firmware's own id.
//
// Both are the same speaker. A caller that holds one of them must be able to
// recognise the other, which is exactly what the group-key guard could not do.
func (r *peerRegistry) peerDeviceIDsAt(ip string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.byIP[strings.TrimSpace(ip)]
	if e == nil {
		return nil
	}
	out := make([]string, 0, 2)
	if e.deviceID != "" {
		out = append(out, e.deviceID)
	}
	if e.boxDeviceID != "" && !strings.EqualFold(e.boxDeviceID, e.deviceID) {
		out = append(out, e.boxDeviceID)
	}
	return out
}

// ownLANIPv4 returns this speaker's own LAN address: the lowest non-loopback
// IPv4 it holds, "" when it has none. The group-key toggle puts it on this
// speaker when it is a member of the template being formed, so the main
// speaker enrols it at the address it has now and not at the stored one.
func ownLANIPv4() string {
	best := ""
	for ip := range ownIPv4s() {
		if strings.HasPrefix(ip, "127.") {
			continue
		}
		if best == "" || ip < best {
			best = ip
		}
	}
	return best
}

// loadPersistedPeers seeds r.byIP from NAND at agent start. Entries come
// back dimmed (reachable=false); the browse sweep's fallback probe promotes
// the ones that actually answer within about a minute.
func (r *peerRegistry) loadPersistedPeers(logger *slog.Logger) {
	b, err := os.ReadFile(r.storePath)
	if err != nil {
		return
	}
	var list []peerDiskEntry
	if json.Unmarshal(b, &list) != nil || len(list) == 0 {
		return
	}
	now := time.Now()
	r.mu.Lock()
	n := 0
	for _, d := range list {
		if d.IP == "" || now.Sub(d.LastSeen) > peerTTL {
			continue
		}
		r.byIP[d.IP] = &peerEntry{name: d.Name, deviceID: d.DeviceID, boxDeviceID: d.BoxDeviceID, port: d.Port, lastSeen: d.LastSeen, pi: d.PiSpeaker, model: d.Model}
		n++
	}
	r.mu.Unlock()
	if n > 0 {
		logger.Info("peer list restored from NAND", "count", n)
	}
}

// savePersistedPeersLocked writes the peer list to NAND when its membership
// (IPs, names, ports) changed, or at most every 6 h to refresh lastSeen
// stamps. Rate-limited on purpose: lastSeen moves on every sweep and NAND
// writes are precious. Caller holds r.mu.
func (r *peerRegistry) savePersistedPeersLocked(logger *slog.Logger) {
	list := make([]peerDiskEntry, 0, len(r.byIP))
	fp := ""
	for ip, e := range r.byIP {
		list = append(list, peerDiskEntry{IP: ip, Name: e.name, DeviceID: e.deviceID, BoxDeviceID: e.boxDeviceID, Port: e.port, LastSeen: e.lastSeen, PiSpeaker: e.pi, Model: e.model})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].IP < list[j].IP })
	for _, d := range list {
		fp += d.IP + "|" + d.Name + "|" + d.DeviceID + "|" + d.BoxDeviceID + "|" + strconv.Itoa(d.Port) + "|" + strconv.FormatBool(d.PiSpeaker) + "|" + d.Model + ";"
	}
	if fp == r.savedFP && time.Since(r.savedAt) < 6*time.Hour {
		return
	}
	b, err := json.MarshalIndent(list, "", " ")
	if err != nil {
		return
	}
	// Durable, not merely atomic: the speaker cuts power at standby, and a
	// plain write-then-rename comes back as a zero-byte file when the rename
	// reached flash before the data did (see the atomicfile package). An empty
	// peers.json restores nothing, so the picker started from scratch.
	if err := atomicfile.WriteFile(r.storePath, b, 0o644); err != nil {
		logger.Debug("peer list persist failed", "err", err)
		return
	}
	r.savedFP = fp
	r.savedAt = time.Now()
}

// seedPeers merges a speaker list pushed by the desktop app (POST
// /api/peers/seed) into the peer map, so speakers the local mDNS never
// managed to see still appear in the on-box picker. A seed counts as a
// sighting (the app just saw that speaker); reachability is then confirmed by
// the same async probe the browse sweep uses.
// peerSelfNameFn reports this speaker's own display name, so the roster can
// recognise an entry that is really us. Wired at startup from the mDNS
// announcer (setPeerSelfNameFn), which is the same source the version envelope
// uses. Atomic because the peer sweep and the web UI's peer handlers start
// before the announcer it reads from exists.
var peerSelfNameFn atomic.Pointer[func() string]

func setPeerSelfNameFn(fn func() string) {
	if fn == nil {
		peerSelfNameFn.Store(nil)
		return
	}
	peerSelfNameFn.Store(&fn)
}

// peerSelfName is this speaker's own display name, trimmed, or "" while the
// seam is not wired or the announcer has no name yet.
func peerSelfName() string {
	fn := peerSelfNameFn.Load()
	if fn == nil {
		return ""
	}
	return strings.TrimSpace((*fn)())
}

// peerSelfDeviceIDsFn reports every id this speaker answers under: the one
// signal that survives BOTH an address change and a placeholder name. The
// name-based self-purge below missed exactly that combination after a live
// subnet move (#697): the box's own stale announcement came back with the old
// IP and the "str-<ip>" placeholder, so the roster adopted the box as its own
// peer and dialed the dead address every sweep. Wired at startup from the
// announcer itself (see announcerSelfDeviceIDs), so the comparison is against
// what our announcement actually carries and cannot drift away from it.
//
// A LIST, not one id, because this speaker has more than one legitimate
// identity: the agent's own deviceID and the firmware's SoundTouch id, and
// those can be different values for the same box. Whichever of them a record
// names, it names us.
//
// Wired by setPeerSelfDeviceIDsFn; atomic for the same reason as the name.
var peerSelfDeviceIDsFn atomic.Pointer[func() []string]

func setPeerSelfDeviceIDsFn(fn func() []string) {
	if fn == nil {
		peerSelfDeviceIDsFn.Store(nil)
		return
	}
	peerSelfDeviceIDsFn.Store(&fn)
}

// selfDeviceIDs builds that list from the announcer's live TXT values plus the
// id this agent booted with, in that order, without empties or duplicates.
// Live, not a snapshot: a frozen boot value would silently stop matching the
// announcement the day anything re-announces a different id, and the self-check
// is the only #697 backstop that works when both the address and the name are
// useless. The boot id is kept as a second identity so an entry adopted from an
// EARLIER announcement is still recognised as us.
func selfDeviceIDs(bootID string, announced ...func() string) []string {
	out := make([]string, 0, len(announced)+1)
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" {
			return
		}
		for _, have := range out {
			if strings.EqualFold(have, id) {
				return
			}
		}
		out = append(out, id)
	}
	for _, fn := range announced {
		if fn != nil {
			add(fn())
		}
	}
	add(bootID)
	return out
}

// announcerSelfDeviceIDs is what main.go wires into the seam: the two ids this
// speaker publishes plus the one it booted with. A named function rather than a
// closure at the wiring site so a test can check the actual composition instead
// of a copy of it (the seam tests below set the list themselves and therefore
// only prove the comparison). Nil-safe: the announcer is created seconds after
// the seam is wired.
//
// confirmedID is the id the box confirmed on an earlier boot (see
// startupIdentity): the announcer carries it as the firmware id until the box
// answers, and it stays in the list as one more of this speaker's own ids.
func announcerSelfDeviceIDs(ann *discovery.Announcer, bootID, confirmedID string) []string {
	return selfDeviceIDs(bootID, ann.DeviceID, ann.BoxDeviceID, func() string { return confirmedID })
}

func peerSelfDeviceIDs() []string {
	fn := peerSelfDeviceIDsFn.Load()
	if fn == nil {
		return nil
	}
	return (*fn)()
}

// matchesSelfDeviceID reports whether id names THIS speaker. Case-insensitive:
// the ids reach us from an mDNS TXT record, from the desktop app and from the
// firmware, and only one of those three is guaranteed to be uppercase.
func matchesSelfDeviceID(id string) bool {
	id = strings.TrimSpace(id)
	if id == "" {
		return false
	}
	for _, self := range peerSelfDeviceIDs() {
		if strings.EqualFold(self, id) {
			return true
		}
	}
	return false
}

// purgeSelfPeers drops every roster entry that is really this speaker (by
// announced deviceID or display name), persists immediately, and forces the
// next browse to run a fresh mDNS sweep. Called from the post-switch network
// refresh: the entry for the address the box just left would otherwise be
// re-dialed every sweep until its 12 h TTL.
func (r *peerRegistry) purgeSelfPeers(logger *slog.Logger) {
	selfName := peerSelfName()
	r.mu.Lock()
	defer r.mu.Unlock()
	removed := 0
	for ip, e := range r.byIP {
		if matchesSelfDeviceID(e.deviceID) ||
			(selfName != "" && strings.EqualFold(e.name, selfName)) {
			delete(r.byIP, ip)
			removed++
		}
	}
	if removed > 0 {
		r.savePersistedPeersLocked(logger)
		logger.Info("peers: dropped stale entries for this speaker itself", "removed", removed)
	}
	r.browseAt = time.Time{} // next browsePeers call sweeps fresh
}

func (r *peerRegistry) seedPeers(seeds []webui.PeerSeed, logger *slog.Logger) {
	if len(seeds) == 0 {
		return
	}
	mine := ownIPv4s()
	selfName := peerSelfName()
	now := time.Now()
	r.mu.Lock()
	added := 0
	for _, s := range seeds {
		ip := strings.TrimSpace(s.Host)
		if ip == "" || mine[ip] {
			continue
		}
		// A seed can be this box ITSELF at an address it no longer holds: right
		// after a live network switch the app's roster still carries the old IP
		// for a moment, and a seed re-created exactly the stale self-entry the
		// switch refresh had just purged, with reachable forced true and no
		// deviceID for the other guards to catch (#697). The identity check
		// mirrors the browse path: any id this speaker answers under first,
		// display name as the fallback for apps that send no deviceID yet. The
		// app resolves a speaker's id from the FIRMWARE where it can, so a seed
		// for this very box can name it by an id its own mDNS record does not
		// carry - which is why the check is against every self identity and not
		// against the announced one alone.
		if matchesSelfDeviceID(s.DeviceID) ||
			(selfName != "" && strings.EqualFold(strings.TrimSpace(s.Name), selfName)) {
			continue
		}
		e := r.byIP[ip]
		if e == nil {
			e = &peerEntry{}
			r.byIP[ip] = e
			added++
		}
		if s.DeviceID != "" {
			if e.deviceID == "" {
				e.deviceID = s.DeviceID
			} else if !strings.EqualFold(e.deviceID, s.DeviceID) {
				// The address now belongs to another speaker: do not carry
				// the Pi flag or the model over to it.
				e.pi = false
				e.model = ""
			}
		}
		// Same guard as the mDNS merge: a placeholder seed must never clobber a
		// real name (#494 by the back door).
		if s.Name != "" && (!placeholderPeerName(s.Name) || e.name == "" || placeholderPeerName(e.name)) {
			e.name = s.Name
		}
		if s.Port != 0 && e.port == 0 {
			e.port = s.Port
		}
		if s.PiSpeaker {
			e.pi = true
		}
		if s.Model != "" {
			e.model = s.Model
		}
		if e.lastSeen.Before(now) {
			e.lastSeen = now
		}
		// The app reached this speaker moments ago, or it would not be in the
		// seed. That sighting outranks our own dial probe: two rhino ST10s
		// cannot reach each other's web port at all (live 2026-07-31, every
		// other pairing works), so their sister entries sat dimmed as
		// "str-<ip>" forever even though the PHONE reading the picker reaches
		// both speakers fine. Reachability for the picker means "a client can
		// open this link", and the app just proved that.
		e.reachable = true
	}
	r.savePersistedPeersLocked(logger)
	r.mu.Unlock()
	if added > 0 {
		logger.Info("peer list seeded by the app", "added", added, "total", len(seeds))
	}
	r.probeStalePeers(logger)
}

// forgetPeer removes one entry from the sticky picker (POST /api/peers/forget):
// the manual way out for an entry that does not belong there (a mistyped seed,
// a speaker that moved households) without waiting out the 12 h TTL.
func (r *peerRegistry) forgetPeer(host string, logger *slog.Logger) bool {
	ip := strings.TrimSpace(host)
	if ip == "" {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.byIP[ip]; !ok {
		return false
	}
	delete(r.byIP, ip)
	r.savePersistedPeersLocked(logger)
	logger.Info("peer removed from the sticky picker", "host", ip)
	return true
}

// probeStalePeers re-checks up to eight longest-unseen listed peers over plain
// TCP. This is what keeps the list honest INDEPENDENTLY of mDNS: a speaker
// whose announcements get lost (the exact "missing because one lookup failed"
// complaint) is still confirmed alive by its web port and stays listed and
// clickable; a genuinely gone one stays dimmed until peerTTL expires it. One
// goroutine at a time, a few 300 ms dials per round.
func (r *peerRegistry) probeStalePeers(logger *slog.Logger) {
	r.mu.Lock()
	if r.probing {
		r.mu.Unlock()
		return
	}
	r.probing = true
	stale := r.probeCandidatesLocked()
	r.mu.Unlock()
	go func() {
		defer func() {
			r.mu.Lock()
			r.probing = false
			r.mu.Unlock()
		}()
		for _, c := range stale {
			port := reachableWebPort(c)
			if port == 0 {
				continue
			}
			// While we have the speaker on the line anyway, turn a placeholder
			// name into the real one. A roster entry restored from NAND, or one
			// seeded by the app before the speaker was identified, keeps the
			// "str-<ip>" stand-in forever otherwise: the mDNS path never revisits
			// a name it did not just receive, so the owner kept seeing an address
			// where a name belongs (#494, seen live 2026-07-28).
			var friendly string
			r.mu.Lock()
			// An EMPTY name counts too, and used to be the worse case of the
			// two: a nameless entry is skipped by the listing further down, so
			// the speaker was not merely shown badly, it was not shown at all,
			// and nothing ever came back to fix it. Live on 2026-08-15: after a
			// reboot one speaker restored five peers from NAND and offered four,
			// and the missing one was up, reachable and named the whole time.
			if e := r.byIP[c]; e != nil && (e.name == "" || placeholderPeerName(e.name)) {
				r.mu.Unlock()
				friendly = peerFriendlyName(c)
				r.mu.Lock()
			}
			if e := r.byIP[c]; e != nil {
				e.lastSeen = time.Now()
				e.reachable = true
				e.port = port
				if friendly != "" {
					e.name = friendly
				}
			}
			r.mu.Unlock()
		}
		if logger != nil {
			logger.Debug("peer fallback probe done", "checked", len(stale))
		}
	}()
}

// browsePeers discovers the other STR speakers on the LAN over mDNS and returns a
// link to each one's web UI, so a phone on the on-box page can hop between
// speakers without re-typing an address.
//
// A single 2.5s mDNS window plus a drop-on-unreachable filter and a 45s wholesale
// cache made each speaker show a DIFFERENT, often incomplete subset (8-box fleets
// saw 5-6; a box that failed one probe vanished for 45s): #404 / disc-381 /
// disc-385. Now the results MERGE into a longer-lived per-IP map: each sweep
// refreshes the peers it sees, a peer stays listed for peerTTL after it was last
// seen (marked offline if it is not currently reachable, so the page can dim it
// rather than drop it), and sweeps are throttled to rebrowseEvery so repeated page
// loads stay cheap. The browse window is widened so more peers answer per round.
// peerTTL is how long a speaker stays in the picker after it was last
// confirmed (mDNS, HTTP fallback probe, or an app seed). Hours on purpose
// (Jens, 2026-07-26): a box in overnight deep standby or behind a flaky mDNS
// round must not vanish; it is shown dimmed until it answers again, and only
// a box unseen for a full peerTTL is dropped.
const peerTTL = 12 * time.Hour

// peerDimAfter is how long after the last confirmation a listed peer renders
// dimmed/non-clickable. Sized against the confirmation cadence (60 s background
// tick, probes in batches of 8) so a live box is always re-confirmed well
// inside the window even in a large fleet, and only genuinely silent boxes dim.
const peerDimAfter = 3 * time.Minute

func (r *peerRegistry) browsePeers(ctx context.Context, logger *slog.Logger) []webui.PeerLink {
	const (
		rebrowseEvery = 15 * time.Second
		browseWindow  = 3500 * time.Millisecond
	)
	r.mu.Lock()
	needBrowse := r.browseAt.IsZero() || time.Since(r.browseAt) >= rebrowseEvery
	r.mu.Unlock()

	if needBrowse {
		bctx, cancel := context.WithTimeout(ctx, browseWindow)
		// STR service types only: asking for the stock Bose ones made the
		// firmware on every SoundTouch on the network answer each round,
		// and the loop below drops stock speakers anyway.
		ch, err := discovery.BrowseSTR(bctx, logger)
		mine := ownIPv4s()
		type found struct {
			ip, name, deviceID, boxDeviceID, model string
			port                                   int
			pi                                     bool
		}
		var fresh []found
		if err == nil {
			for inst := range ch {
				if inst.Kind != discovery.KindSTR {
					continue // only STR speakers, not stock Bose
				}
				ip, self := "", false
				for _, a := range inst.IPv4 {
					if mine[a] {
						self = true
						break
					}
					if ip == "" {
						ip = a
					}
				}
				// The current-address check cannot recognise our own STALE
				// announcement: after a live subnet move the multicast caches
				// (and our own frozen registration, until the re-announce
				// lands) still carry the OLD address, which is no longer
				// "mine", so the box adopted itself as a peer and dialed the
				// dead address every sweep (#697). Our own id is ours no matter
				// which address the record carries.
				if matchesSelfDeviceID(inst.DeviceID) || matchesSelfDeviceID(inst.BoxDeviceID) {
					self = true
				}
				if self || ip == "" {
					continue
				}
				// A speaker on the cable and on Wi-Fi announces both addresses
				// (#165). Taking the first one every time could pick the other
				// address than the one the roster already holds (the app seeds
				// the cable one), and adopt a second entry for the same speaker.
				// Keep the known address while the record still carries it.
				if len(inst.IPv4) > 1 {
					r.mu.Lock()
					for _, a := range inst.IPv4 {
						if _, known := r.byIP[a]; known && !mine[a] {
							ip = a
							break
						}
					}
					r.mu.Unlock()
				}
				name := inst.FriendlyName
				if name == "" {
					name = inst.Name
				}
				if placeholderPeerName(name) {
					// mDNS sometimes carries only the instance name, which is the
					// "str-<ip>" placeholder the app also uses before a speaker is
					// identified. Rendering that in the picker is the same defect as
					// rendering a bare address (#494): the owner sees an address where
					// a name belongs. The speaker knows its own name, so ask it.
					if friendly := peerFriendlyName(ip); friendly != "" {
						name = friendly
					}
				}
				fresh = append(fresh, found{ip: ip, name: name, deviceID: inst.DeviceID, boxDeviceID: inst.BoxDeviceID, model: inst.Model, port: reachableWebPort(ip), pi: inst.PiSpeaker})
			}
		} else {
			logger.Debug("peers browse failed", "err", err)
		}
		cancel()

		r.mu.Lock()
		now := time.Now()
		for _, f := range fresh {
			e := r.adoptPeerEntryLocked(f.ip, f.deviceID, f.boxDeviceID)
			// Never let a placeholder overwrite a name we already know: mDNS can
			// answer with the instance name only, and replacing "Kitchen" with
			// "str-192.0.2.5" is the #494 defect arriving by the back door.
			if f.name != "" && (!placeholderPeerName(f.name) || e.name == "" || placeholderPeerName(e.name)) {
				e.name = f.name
			}
			e.lastSeen = now
			e.reachable = f.port != 0
			// Follow the browse report in both directions: false clears a
			// flag left on this IP by a speaker that has moved away.
			e.pi = f.pi
			if f.model != "" {
				e.model = f.model
			}
			if f.port != 0 {
				e.port = f.port
			}
		}
		r.browseAt = now
		r.savePersistedPeersLocked(logger)
		r.mu.Unlock()
		// Independently of mDNS, re-confirm the longest-unseen listed peers over
		// TCP so a speaker with lost announcements stays in the picker (async).
		r.probeStalePeers(logger)
	}
	return r.cachedPeerLinks()
}

// cachedPeerLinks renders the peer map as it stands, without a browse or a
// probe. browsePeers ends with it; the stereo follower refusal calls it alone,
// because it runs under the play lock and must not start a sweep.
func (r *peerRegistry) cachedPeerLinks() []webui.PeerLink {
	selfName := peerSelfName()
	mineNow := ownIPv4s()
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	// One physical speaker can sit in the map under two addresses after a DHCP
	// lease change: the sticky roster keeps the old entry until its TTL while
	// the new one is already live, so the phone page listed the same speaker
	// twice, once of them nameless (#494). Keep only the freshest entry per
	// name, and prefer a reachable one over a dimmed one.
	//
	// The same holds per device id (#165): a speaker on the cable AND on Wi-Fi
	// sits here under both addresses (mDNS reports one, the app's seed the
	// other), and the two can carry different names while one is still a
	// "str-<ip>" placeholder. Either id the speaker answers under ties them.
	bestByName := map[string]string{} // display name -> ip of the entry to keep
	bestByID := map[string]string{}   // lower-cased device id -> ip of the entry to keep
	// peerBeats: reachable beats dimmed, then the fresher sighting; the address
	// breaks a full tie so the pick does not depend on map order.
	peerBeats := func(ip string, e *peerEntry, curIP string) bool {
		prev := r.byIP[curIP]
		if e.reachable != prev.reachable {
			return e.reachable
		}
		if !e.lastSeen.Equal(prev.lastSeen) {
			return e.lastSeen.After(prev.lastSeen)
		}
		return ip < curIP
	}
	for ip, e := range r.byIP {
		if e.name == "" || now.Sub(e.lastSeen) > peerTTL {
			continue
		}
		if cur, ok := bestByName[e.name]; !ok || peerBeats(ip, e, cur) {
			bestByName[e.name] = ip
		}
		for _, id := range peerEntryIDs(e) {
			if cur, ok := bestByID[id]; !ok || peerBeats(ip, e, cur) {
				bestByID[id] = ip
			}
		}
	}
	out := make([]webui.PeerLink, 0, len(r.byIP))
	for ip, e := range r.byIP {
		if now.Sub(e.lastSeen) > peerTTL {
			delete(r.byIP, ip)
			continue
		}
		if mineNow[ip] {
			delete(r.byIP, ip) // one of our own current addresses
			continue
		}
		// A speaker whose name we never learned would render as its bare IP
		// address, which reads like a broken entry next to the named ones
		// (#494). Skip it: mDNS or the next app seed supplies the name shortly,
		// and an unnamed duplicate helps nobody.
		if e.name == "" {
			continue
		}
		// Never list ourselves. The mDNS and seed paths already compare against
		// our CURRENT addresses, but neither can catch an entry left behind at an
		// address we used to have: after a new DHCP lease the old one is no longer
		// "ours", so the speaker kept offering a link to itself under its own name
		// until the entry aged out (seen live on an ST30, 2026-07-28). Our own
		// name is the one signal that survives an address change.
		if selfName != "" && strings.EqualFold(e.name, selfName) {
			delete(r.byIP, ip)
			continue
		}
		// And by deviceID, which also survives a PLACEHOLDER name: the stale
		// self-entry after a live subnet move carried "str-<old-ip>" and sailed
		// past the name check above (#697).
		if matchesSelfDeviceID(e.deviceID) {
			delete(r.byIP, ip)
			continue
		}
		if keep, ok := bestByName[e.name]; ok && keep != ip {
			continue // an entry for the same speaker at a fresher address wins
		}
		lost := false
		for _, id := range peerEntryIDs(e) {
			if keep, ok := bestByID[id]; ok && keep != ip {
				lost = true
				break
			}
		}
		if lost {
			continue // the same device answers at a better address
		}
		port := e.port
		if port == 0 {
			port = 8888 // never reached yet: best-effort URL so the entry still resolves once it comes up
		}
		out = append(out, webui.PeerLink{
			Name: e.name,
			URL:  fmt.Sprintf("http://%s:%d/", ip, port),
			// Carried so the phone can put this speaker into a group: the
			// firmware names zone members by device, and this entry already
			// holds the id from the speaker's mDNS record.
			DeviceID: e.deviceID,
			IP:       ip,
			// A peer confirmed within peerDimAfter is clickable; anything older
			// stays listed (sticky by design) but dims until it answers again.
			Reachable: e.reachable && now.Sub(e.lastSeen) <= peerDimAfter,
			// A Raspberry Pi speaker is listed for switching to it, never for
			// grouping: the phone page hides its join control on this flag.
			PiSpeaker: e.pi,
			Model:     e.model,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].URL < out[j].URL
	})
	return out
}

// peerEntryIDs returns every device id a roster entry is known by, lower-cased,
// for the per-device collapse in cachedPeerLinks.
func peerEntryIDs(e *peerEntry) []string {
	var out []string
	for _, id := range []string{e.deviceID, e.boxDeviceID} {
		if id = strings.ToLower(strings.TrimSpace(id)); id != "" {
			out = append(out, id)
		}
	}
	return out
}

// ownIPv4s returns this speaker's own LAN IPv4 addresses, used to drop the
// speaker itself from the discovered peer list.
func ownIPv4s() map[string]bool {
	m := map[string]bool{}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok {
			if v4 := ipn.IP.To4(); v4 != nil {
				m[v4.String()] = true
			}
		}
	}
	return m
}

// reachableWebPort returns a peer's externally reachable web port: STR's direct
// webui port (8888 on sm2/rhino/mojo) or the BCO REDIRECT port (17008 on
// taigan/scm), whichever accepts a connection; 0 when neither answers. This
// probe is why no per-model port has to be carried in mDNS.
// placeholderPeerName reports whether a discovered name is the "str-<ip>"
// stand-in rather than something a person chose.
func placeholderPeerName(name string) bool {
	rest, ok := cutPrefixFold(name, "str-")
	if !ok {
		return false
	}
	// "str-<ip>" is what the app calls a speaker it has not identified yet.
	if net.ParseIP(rest) != nil {
		return true
	}
	// "STR-3E6CE1" is what a speaker announces over mDNS when its friendly name
	// is not available: the tail of its device ID, which is its MAC. Users read
	// that as gibberish, and one reported seeing "part of their MAC addresses"
	// in the picker (#494, 2026-07-28). Hex-only and at least four characters,
	// so a real name that merely starts with "str-" is left alone.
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

// cutPrefixFold is strings.CutPrefix, case-insensitively: the placeholder
// arrives as "str-" from the app and "STR-" from mDNS.
func cutPrefixFold(s, prefix string) (string, bool) {
	if len(s) < len(prefix) || !strings.EqualFold(s[:len(prefix)], prefix) {
		return "", false
	}
	return s[len(prefix):], true
}

// peerFriendlyName asks a peer what it calls itself. The agent's version
// envelope carries friendlyName, so one short request turns a placeholder into
// the name on the speaker. Best effort and tightly bounded: this runs inside a
// discovery sweep, and a silent peer must not hold it up.
func peerFriendlyName(ip string) string {
	port := reachableWebPort(ip)
	if port == 0 {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		fmt.Sprintf("http://%s:%d/api/agent/version", ip, port), nil)
	if err != nil {
		return ""
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	var out struct {
		FriendlyName string `json:"friendlyName"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&out); err != nil {
		return ""
	}
	return strings.TrimSpace(out.FriendlyName)
}

func reachableWebPort(ip string) int {
	for _, p := range []int{8888, 17008} {
		if dialable(ip, p) {
			return p
		}
	}
	return 0
}

func dialable(ip string, port int) bool {
	// One fast attempt, then one patient retry. A speaker in Wi-Fi power save
	// (an idle rhino ST10 wakes its radio per DTIM beacon) can take longer
	// than 300 ms to move a first SYN in either direction, and a single tight
	// attempt then reads a healthy speaker as permanently unreachable
	// (fleet comparison 2026-07-31). The slow retry only runs when the fast
	// path failed, so the common case stays cheap.
	for _, tmo := range []time.Duration{300 * time.Millisecond, 1200 * time.Millisecond} {
		c, err := net.DialTimeout("tcp", fmt.Sprintf("%s:%d", ip, port), tmo)
		if err == nil {
			_ = c.Close()
			return true
		}
	}
	return false
}

// probeCandidates picks the peers worth asking. A nameless one is included
// whatever its age: the listing skips an entry with no name, and this is the
// only path that ever learns one, so leaving it out hides the speaker for good.
// Capped, because this runs on a speaker with 120 MB of RAM.
func (r *peerRegistry) probeCandidates() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.probeCandidatesLocked()
}

func (r *peerRegistry) probeCandidatesLocked() []string {
	type cand struct {
		ip   string
		seen time.Time
	}
	var out []cand
	now := time.Now()
	for ip, e := range r.byIP {
		if e.name == "" || now.Sub(e.lastSeen) > 30*time.Second {
			out = append(out, cand{ip: ip, seen: e.lastSeen})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].seen.Before(out[j].seen) })
	if len(out) > 8 {
		out = out[:8]
	}
	ips := make([]string, 0, len(out))
	for _, c := range out {
		ips = append(ips, c.ip)
	}
	return ips
}
