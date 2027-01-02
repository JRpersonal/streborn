// The firmware's own preset store gesture, as seen by marge.
//
// Holding a preset key for about two seconds makes the speaker store what it
// is playing on that key ITSELF: the firmware runs HandleUpdatePresetRequest,
// which first DELETEs the slot on the cloud (when it held something) and then
// PUTs the playing ContentItem to
//
//	/streaming/account/<acct>/device/<deviceid>/preset/<N>
//
// The same PUT arrives once per native slot right after boot, when the firmware
// syncs its own preset list up to the cloud. Until now both fell through to the
// generic account answer, and the firmware parsed that as a preset and gave up:
// "EXCEPTION in GetPresetsCB xml parsing: preset expected, but XML was
// 'account'" followed by "UpdatePresetFailureCB Update or Add preset failed"
// (Portable, 2026-09-06). So the hold gesture never worked on an STR box.
//
// marge does not own the preset store, so the item is handed to a keeper the
// agent injects (WithPresetKeeper). The keeper decides whether STR can map the
// item onto one of its own presets and stores it; marge then answers with the
// one <preset> element the firmware's GetPresetsCB parser expects, in the
// dialect of the list STR already serves. When the keeper refuses, the answer
// stays what it was before this file existed (the account document): the
// firmware's handling of that is measured and harmless, an unknown error shape
// is not.

package marge

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/internal/boxwrites"
)

// HeldItem is the ContentItem the firmware asks marge to keep in a preset
// slot. String fields are the raw (unescaped) values from the request.
type HeldItem struct {
	// SourceID is the numeric account source id the firmware quoted, kept so
	// the answer can embed the matching MargeSource element.
	SourceID string

	Slot          int
	Source        string
	Type          string
	Location      string
	SourceAccount string
	ItemName      string
	ContainerArt  string

	// Form is the request dialect the item arrived in: "contentitem" (a
	// ContentItem element) or "flat" (the MargeAddPresetRequest record).
	// Diagnostic only.
	Form string
}

// PresetKeeper stores a HeldItem into the agent's own preset store. A nil
// error means slot item.Slot now holds (or already held) that station; any
// error means STR cannot keep it, and marge answers the firmware with the
// pre-existing failure shape.
type PresetKeeper func(item HeldItem) error

// WithPresetKeeper wires the agent's preset store behind the firmware's own
// hold-to-store gesture. Without a keeper the PUT keeps its old answer.
func WithPresetKeeper(fn PresetKeeper) Option {
	return func(s *Server) { s.presetKeeper = fn }
}

// presetSlotPathRe matches the per-slot preset path the firmware writes to.
// The list path (".../preset" or ".../presets") is deliberately not matched.
var presetSlotPathRe = regexp.MustCompile(`/preset/([1-9][0-9]*)/?$`)

// presetSlotFromPath returns the slot of a per-slot preset path, ok=false for
// any other path or a slot outside 1..6.
func presetSlotFromPath(path string) (int, bool) {
	m := presetSlotPathRe.FindStringSubmatch(path)
	if m == nil {
		return 0, false
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n < 1 || n > 6 {
		return 0, false
	}
	return n, true
}

// parseHeldItem pulls the ContentItem out of the firmware's PUT body.
//
// Tolerant on purpose: the element may come bare or wrapped in a <preset>
// element, with or without an XML declaration, and the two child strings may
// be absent. Only the ContentItem element itself is required.
func parseHeldItem(body []byte) (HeldItem, bool) {
	var item HeldItem
	dec := xml.NewDecoder(bytes.NewReader(body))
	// The firmware declares UTF-8; anything else would need a charset reader,
	// and the values are ASCII plus escaped entities anyway.
	dec.Strict = false
	found := false
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok || !strings.EqualFold(se.Name.Local, "ContentItem") {
			continue
		}
		for _, a := range se.Attr {
			switch strings.ToLower(a.Name.Local) {
			case "source":
				item.Source = strings.TrimSpace(a.Value)
			case "type":
				item.Type = strings.TrimSpace(a.Value)
			case "location":
				item.Location = strings.TrimSpace(a.Value)
			case "sourceaccount":
				item.SourceAccount = strings.TrimSpace(a.Value)
			}
		}
		var children struct {
			ItemName     string `xml:"itemName"`
			ContainerArt string `xml:"containerArt"`
		}
		if err := dec.DecodeElement(&children, &se); err == nil {
			item.ItemName = strings.TrimSpace(children.ItemName)
			item.ContainerArt = strings.TrimSpace(children.ContainerArt)
		}
		found = true
		break
	}
	if !found || item.Source == "" || item.Location == "" {
		// Not the ContentItem dialect: the firmware's real store body is the
		// flat MargeAddPresetRequest form measured live on the Portable
		// (2026-09-06):
		//   <preset buttonNumber="6"><sourceid>3</sourceid><name>..</name>
		//   <username>..</username><location>/station?data=..</location>
		//   <contentItemType>stationurl</contentItemType>
		//   <containerArt></containerArt></preset>
		//
		// <username> is NOT the account: it is the preset's label, a copy of
		// <name> in every body seen so far (the Portable's radio store above,
		// and the ST20's Pandora and iHeartRadio stores of #1101). The record
		// names its account only through <sourceid>, so SourceAccount stays
		// empty here and the speaker's own account is looked up where the
		// item is played or written back (presets.ResolveNativeAccount).
		rec, ok := parseFlatRecord(body, "preset")
		if !ok || rec.location == "" {
			return HeldItem{}, false
		}
		return HeldItem{
			Source:       sourceNameForAccountID(rec.sourceID),
			SourceID:     rec.sourceID,
			Type:         rec.contentItemType,
			Location:     rec.location,
			ItemName:     rec.name,
			ContainerArt: rec.containerArt,
			Form:         "flat",
		}, true
	}
	item.Form = "contentitem"
	return item, true
}

// flatRecord is the firmware's own request shape for a preset or a recent:
// a root element with one child element per field (MargeAddPresetRequest /
// MargeAddRecentRequest in the firmware's proto table).
type flatRecord struct {
	sourceID, name, username, location, contentItemType, containerArt, lastPlayedAt string
}

// parseFlatRecord reads the child strings of the first element named root.
func parseFlatRecord(body []byte, root string) (flatRecord, bool) {
	var rec flatRecord
	dec := xml.NewDecoder(bytes.NewReader(body))
	dec.Strict = false
	for {
		tok, err := dec.Token()
		if err != nil {
			return rec, false
		}
		se, ok := tok.(xml.StartElement)
		if !ok || !strings.EqualFold(se.Name.Local, root) {
			continue
		}
		var children struct {
			SourceID        string `xml:"sourceid"`
			Name            string `xml:"name"`
			Username        string `xml:"username"`
			Location        string `xml:"location"`
			ContentItemType string `xml:"contentItemType"`
			ContainerArt    string `xml:"containerArt"`
			LastPlayedAt    string `xml:"lastplayedat"`
		}
		if err := dec.DecodeElement(&children, &se); err != nil {
			return rec, false
		}
		rec = flatRecord{
			sourceID:        strings.TrimSpace(children.SourceID),
			name:            strings.TrimSpace(children.Name),
			username:        strings.TrimSpace(children.Username),
			location:        strings.TrimSpace(children.Location),
			contentItemType: strings.TrimSpace(children.ContentItemType),
			containerArt:    strings.TrimSpace(children.ContainerArt),
			lastPlayedAt:    strings.TrimSpace(children.LastPlayedAt),
		}
		return rec, true
	}
}

// sourceNameForAccountID maps the <sourceid> the firmware quotes (the id of
// a <source> in STR's account document) back to the source enum: 3 is the
// static radio source (staticRadioSourceXML), 10 and up are media servers,
// 100 and up the reflected cloud sources. Anything else is handed on as an
// opaque id so the keeper refuses it instead of guessing.
func sourceNameForAccountID(id string) string {
	n, err := strconv.Atoi(id)
	if err != nil {
		return "SOURCE#" + id
	}
	switch {
	case n == 3:
		return "LOCAL_INTERNET_RADIO"
	case n >= 10 && n < 100:
		return "STORED_MUSIC"
	}
	// The firmware's own Pandora and iHeartRadio, registered with the stand-in
	// under fixed ids (usservices.go).
	for _, ns := range nativeServices {
		if ns.SourceID == id {
			return ns.Type
		}
	}
	return "SOURCE#" + id
}

// sourceNameForID is sourceNameForAccountID plus the reflected (carried-over)
// sources, whose ids depend on what this speaker's account document lists:
// a preset stored from a Pandora account the speaker brought along quotes
// the reflected id (100 and up), not the registered one.
func (s *Server) sourceNameForID(id string) string {
	name := sourceNameForAccountID(id)
	if !strings.HasPrefix(name, "SOURCE#") {
		return name
	}
	for _, r := range s.reflectedAccountSources() {
		if r.id == id {
			return r.typ
		}
	}
	return name
}

// presetElementXML renders the single <preset> element the firmware expects
// back from a preset PUT, in the same dialect as presetsXML (which the
// firmware provably parses on the list read). The item is echoed as sent, so a
// firmware that compares the answer with its request sees its own item.
func presetElementXML(item HeldItem, now time.Time) string {
	return presetElementXMLWithSource(item, margeSourceElementXML(item.SourceID, item.Source), now)
}

// presetElementXMLFor is presetElementXML with the MargeSource element this
// stand-in actually serves for the item's source. For the firmware's own
// Pandora and iHeartRadio that is the registered source exactly as /full
// carries it (same id, provider, account and credential), so the record the
// firmware gets back names a source it knows; reveal follows the /full rule
// (only the speaker itself sees the credential).
func (s *Server) presetElementXMLFor(item HeldItem, reveal bool, now time.Time) string {
	if n, ok := nativeByType(item.Source); ok && (item.SourceID == "" || item.SourceID == n.SourceID) {
		if rec, ok := s.nativeRecordFor(n.Type, reveal); ok {
			return presetElementXMLWithSource(item, nativeSourceXML(n, rec, true), now)
		}
	}
	return presetElementXML(item, now)
}

// presetElementXMLWithSource renders the <preset> answer around a ready-made
// MargeSource element.
func presetElementXMLWithSource(item HeldItem, sourceElement string, now time.Time) string {
	// The firmware's MargePB.preset (its proto table): buttonNumber as the
	// attribute it sent, then name, location, a full MargeSource element,
	// createdOn, updatedOn, contentItemType and containerArt as child
	// elements. Attributes for the timestamps are refused ("createdon -
	// element was encoded as attribute", Portable 2026-09-06), and the
	// ContentItem dialect of the list read is not what this parser wants.
	ts := margeTimestamp(now)
	return `<?xml version="1.0" encoding="UTF-8"?>` +
		`<preset buttonNumber="` + strconv.Itoa(item.Slot) + `">` +
		`<name>` + xmlEscapeText(item.ItemName) + `</name>` +
		`<location>` + xmlEscapeText(item.Location) + `</location>` +
		sourceElement +
		`<createdOn>` + ts + `</createdOn><updatedOn>` + ts + `</updatedOn>` +
		`<contentItemType>` + xmlEscapeText(item.Type) + `</contentItemType>` +
		`<containerArt>` + xmlEscapeText(item.ContainerArt) + `</containerArt>` +
		`</preset>`
}

// margeTimestamp renders a time the way the account document does.
func margeTimestamp(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000+00:00")
}

// margeSourceElementXML renders the MargeSource element a preset or recent
// record embeds: the static radio source for LOCAL_INTERNET_RADIO (the same
// element the account document carries), a minimal one for anything else.
func margeSourceElementXML(id, sourceName string) string {
	if sourceName == "LOCAL_INTERNET_RADIO" {
		return staticRadioSourceXML()
	}
	const ts = "2020-01-01T00:00:00.000+00:00"
	if id == "" {
		id = "0"
	}
	return `<source id="` + xmlEscapeText(id) + `" type="Audio">` +
		`<createdOn>` + ts + `</createdOn><credential type="token"></credential>` +
		`<name>` + xmlEscapeText(sourceName) + `</name>` +
		`<sourceproviderid>` + xmlEscapeText(numericProviderID[sourceName]) + `</sourceproviderid>` +
		`<sourcename>` + xmlEscapeText(sourceName) + `</sourcename>` +
		`<sourceSettings/><updatedOn>` + ts + `</updatedOn><username></username></source>`
}

// respondPresetStore answers the firmware's per-slot preset PUT/POST. It
// reports whether it wrote a response; false means the caller must fall back
// to the pre-existing answer for this path.
func (s *Server) respondPresetStore(w http.ResponseWriter, r *http.Request) bool {
	slot, ok := presetSlotFromPath(r.URL.Path)
	if !ok {
		return false
	}
	s.mu.RLock()
	keeper := s.presetKeeper
	s.mu.RUnlock()
	if keeper == nil {
		return false
	}
	// The spy middleware already buffered and restored the body.
	body, err := io.ReadAll(io.LimitReader(r.Body, 16<<10))
	if err != nil {
		return false
	}
	item, ok := parseHeldItem(body)
	if !ok {
		s.logger.Warn("marge preset store: the box sent a preset body without a readable ContentItem, keeping the old answer",
			slog.String("comp", "marge"), slog.Int("slot", slot), slog.Int("bytes", len(body)))
		return false
	}
	item.Slot = slot
	// A flat record names its source by account id. The reflected ids depend
	// on this speaker's account document, so they are resolved here, where
	// that document is known.
	if strings.HasPrefix(item.Source, "SOURCE#") && item.SourceID != "" {
		item.Source = s.sourceNameForID(item.SourceID)
	}
	// Anything other than STR's own radio source is logged in full (account
	// masked): the exact item the firmware stores for a Pandora or iHeartRadio
	// station has never been observed, and the next bundle has to show it.
	if item.Source != "LOCAL_INTERNET_RADIO" {
		s.logger.Info("marge preset store: the box asked to keep a non-radio item",
			slog.String("comp", "marge"), slog.Int("slot", slot), slog.String("form", item.Form),
			slog.String("source", item.Source), slog.String("sourceID", item.SourceID),
			slog.String("type", item.Type), slog.String("location", item.Location),
			slog.String("sourceAccount", maskAccount(item.SourceAccount)),
			slog.String("name", item.ItemName), slog.String("containerArt", item.ContainerArt),
			slog.Int("bytes", len(body)))
	}
	if err := keeper(item); err != nil {
		// The boot-time sync and a retried gesture can repeat this for the
		// same slot; one line per slot and minute is plenty for a bundle.
		// Remembered, not only logged. A long press on a key while Spotify
		// plays lands here: STR has no preset form for it, so the firmware
		// keeps the old station and the owner sees the key snap back with no
		// explanation anywhere. It was in the log all along and nowhere a user
		// would look (reported 2026-09-25 as "presets barely savable").
		//
		// Except when the PUT is only the firmware echoing STR's own AddPreset
		// on this slot: every write STR makes comes back here, and a stale
		// re-write the keeper rightly refuses is not a long press of the
		// owner's. Recording it raised a "could not be kept" banner for an
		// hour on a speaker whose every user save had succeeded (#1217).
		//
		// Nor is a store the keeper declines on purpose because the gesture
		// saved somewhere else (ErrHeldStoreHandled): the owner's save worked,
		// and the banner said the opposite (tap+hold onto row 2, 2026-10-30).
		ownEcho := ownSlotWriteFn(slot)
		handled := errors.Is(err, ErrHeldStoreHandled)
		if !ownEcho && !handled {
			s.noteHeldRefusal(slot, item.Source, item.ItemName, heldOnKey(err))
		}
		if s.presetRefusalLogAllowed(slot) {
			s.logger.Warn("marge preset store: the box asked to keep an item STR cannot map onto a preset, keeping the old answer",
				slog.String("comp", "marge"), slog.Int("slot", slot),
				slog.String("source", item.Source), slog.String("name", item.ItemName),
				slog.Bool("ownWriteEcho", ownEcho), slog.Bool("handledElsewhere", handled),
				slog.String("reason", err.Error()))
		}
		return false
	}
	// The slot holds what the box asked for now, so an earlier refusal on it
	// is no longer the key's state.
	s.clearOwnHeldRefusal(slot)
	s.logger.Info("marge preset store: answered the box's own preset store with the slot's preset element",
		slog.String("comp", "marge"), slog.Int("slot", slot), slog.String("name", item.ItemName))
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(s.presetElementXMLFor(item, fromLoopback(r), time.Now())))
	return true
}

// ErrHeldStoreHandled is what a preset keeper wraps when it declines the
// firmware's store on purpose because the same gesture was saved elsewhere
// (a tap+hold saves onto the key's second row). The firmware keeps its key as
// it was, which is the intent, so it is not recorded as a refused long press.
var ErrHeldStoreHandled = errors.New("the gesture was saved elsewhere")

// HeldRefusal is the last hold-to-store gesture STR could not keep.
type HeldRefusal struct {
	At     time.Time
	Slot   int
	Source string
	Name   string
	// OnKey is the key that already holds the item, when that is why it was
	// refused; 0 for any other reason.
	OnKey int
}

// heldOnKey is the key a keeper's refusal names as already holding the item,
// 0 when it refused for another reason.
func heldOnKey(err error) int {
	var on interface{ HeldOnKey() int }
	if errors.As(err, &on) {
		return on.HeldOnKey()
	}
	return 0
}

// noteHeldRefusal records the most recent refusal for the agent to report.
func (s *Server) noteHeldRefusal(slot int, source, name string, onKey int) {
	s.mu.Lock()
	s.lastHeldRefusal = HeldRefusal{At: time.Now(), Slot: slot, Source: source, Name: name, OnKey: onKey}
	s.mu.Unlock()
}

// ownWriteEchoWindow is how long after STR's own AddPreset on a slot a
// refused preset PUT for that slot is taken as the firmware's echo of it
// rather than an owner's long press. The echo follows the write within a
// second or two; ten seconds leaves room for a slow chassis.
const ownWriteEchoWindow = 10 * time.Second

// ownSlotWriteFn reports whether STR itself wrote the slot within
// ownWriteEchoWindow. A variable so a test can stand in for the ledger.
var ownSlotWriteFn = func(slot int) bool {
	return boxwrites.SlotWrittenWithin(slot, ownWriteEchoWindow)
}

// ClearHeldRefusal forgets the recorded refusal when it was for this slot:
// the key has since been stored or deleted, so the refusal no longer
// describes it. A refusal on another slot is kept, but not with "already on
// this key" as its reason: this key may hold something else now.
func (s *Server) ClearHeldRefusal(slot int) {
	if s == nil {
		return
	}
	s.clearOwnHeldRefusal(slot)
	s.mu.Lock()
	if s.lastHeldRefusal.OnKey == slot {
		s.lastHeldRefusal.OnKey = 0
	}
	s.mu.Unlock()
}

// clearOwnHeldRefusal is the part for the refused slot alone. The firmware's
// own store uses it: its key sync stores every key again unchanged, which says
// nothing new about the key a refusal names.
func (s *Server) clearOwnHeldRefusal(slot int) {
	s.mu.Lock()
	if s.lastHeldRefusal.Slot == slot {
		s.lastHeldRefusal = HeldRefusal{}
	}
	s.mu.Unlock()
}

// LastHeldRefusal returns the most recent hold-to-store gesture STR could not
// keep, ok=false when there has been none.
func (s *Server) LastHeldRefusal() (HeldRefusal, bool) {
	if s == nil {
		return HeldRefusal{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.lastHeldRefusal.At.IsZero() {
		return HeldRefusal{}, false
	}
	return s.lastHeldRefusal, true
}

// presetRefusalLogAllowed rate-limits the refusal WARN to one per slot and
// minute. Under the lock because the firmware can PUT several slots in a
// burst (the boot-time sync writes all native slots a second apart).
func (s *Server) presetRefusalLogAllowed(slot int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.presetRefusalLogged == nil {
		s.presetRefusalLogged = map[int]time.Time{}
	}
	now := time.Now()
	if last, ok := s.presetRefusalLogged[slot]; ok && now.Sub(last) < time.Minute {
		return false
	}
	s.presetRefusalLogged[slot] = now
	return true
}
