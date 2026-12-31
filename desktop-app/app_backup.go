package main

// Backup and restore of the user's STR configuration (#778): the radio
// favorites kept by the desktop app, the preset keys of every speaker and,
// since 2026-12-12, every speaker's settings (backup_settings.go), written to
// one JSON file the user chooses. The point is peace of mind before an update,
// a way back after a mishap, and a way to hand a speaker's setup to the
// speaker that replaces it. The file format is plain JSON a person can read.
//
// Restoring is two steps: OpenBackup reads the file and proposes which
// backed-up speaker goes onto which speaker today (its own one, matched by
// device ID), the user can point a backed-up speaker at another speaker, and
// RestoreBackup writes what the user confirmed and reports every setting.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// backupKind is the file's self-identification; OpenBackup refuses anything
// else so a random JSON file cannot be "restored" into the speakers.
const backupKind = "str-backup"

// backupVersion is bumped only when the format changes incompatibly. Import
// accepts files up to and including this version. The per-speaker settings
// section is additive and carries its own schema (speakerSettingsSchema), so
// an older app keeps restoring favorites and presets from a newer file.
const backupVersion = 1

// backupMaxBytes caps the import read. A real backup is a few hundred KB at
// most (queue presets carry track lists); this is a safety bound, not a limit
// a legitimate file can hit.
const backupMaxBytes = 8 << 20

// backupSpeaker is one speaker's share of a backup: enough identity to find
// the speaker again later (the deviceID is stable, the name is what the user
// recognizes, the host is informational), the preset slots verbatim, and its
// settings.
type backupSpeaker struct {
	Name     string           `json:"name"`
	Model    string           `json:"model,omitempty"`
	DeviceID string           `json:"deviceId,omitempty"`
	Host     string           `json:"host,omitempty"`
	Presets  []Preset         `json:"presets"`
	Settings *speakerSettings `json:"settings,omitempty"`
}

// backupFile is the whole on-disk document. Favorites stay raw JSON on
// purpose: the frontend owns that schema (its localStorage station list), and
// the backup must round-trip it verbatim rather than mirror it in Go and
// silently drop a field the frontend adds later (the queue-preset Items field
// taught that lesson once already).
type backupFile struct {
	Kind       string          `json:"kind"`
	Version    int             `json:"version"`
	CreatedAt  string          `json:"createdAt"`
	AppVersion string          `json:"appVersion"`
	Favorites  json.RawMessage `json:"favorites,omitempty"`
	Speakers   []backupSpeaker `json:"speakers"`
}

// backupBoxes snapshots the discovery cache: the STR speakers a backup can
// cover, offline ones included (the caller decides what reaching out to them
// would mean). Offline is set here: a cached record never carries it, only the
// copies discovery serves do, and without it every backup and restore waited
// out the timeouts of the speakers that are off.
func (a *App) backupBoxes() []BoxInfo {
	now := time.Now()
	a.discMu.Lock()
	defer a.discMu.Unlock()
	var out []BoxInfo
	for _, e := range a.discCache {
		if e.box.Kind == "stock" || e.box.Host == "" {
			continue
		}
		b := e.box
		b.Offline = e.offlineAt(now)
		out = append(out, b)
	}
	return out
}

// backupSearchWait bounds how long a backup waits for the first speaker search.
// A search takes about 16 seconds (4 for mDNS, 12 for the sweep) and some more
// to read the names. A variable so a test need not wait it out.
var backupSearchWait = 30 * time.Second

// currentBackupBoxes is backupBoxes with marks that are true now. A mark comes
// from the last search or refresh, and those pause while the computer sleeps or
// an update runs, and miss a speaker now and then: a speaker that is running
// was then left out of the backup or refused in the restore. So when one is
// marked as off, the known speakers are asked once more. Speakers that answer
// lose the mark, and those that are really off cost this one bounded round.
//
// The first search puts its speakers on the list when it ends. A backup made
// before that knew none and held only the favorites, without a word about it,
// so it waits for that search.
func (a *App) currentBackupBoxes() []BoxInfo {
	a.discMu.Lock()
	first := a.firstSearch
	a.discMu.Unlock()
	if first != nil {
		wait := time.NewTimer(backupSearchWait)
		defer wait.Stop()
		select {
		case <-first:
		case <-wait.C:
			a.logger.Warn("backup: the first speaker search is still running, going on with the speakers known so far")
		case <-a.appCtx().Done():
		}
	}
	boxes := a.backupBoxes()
	off := countOffline(boxes)
	if off == 0 {
		return boxes
	}
	if _, err := a.RefreshKnownBoxes(); err != nil {
		a.logger.Warn("backup: asking the speakers again failed", "err", err)
	}
	boxes = a.backupBoxes()
	a.logger.Info("backup: asked the known speakers again", "markedOff", off, "stillOff", countOffline(boxes))
	return boxes
}

func countOffline(boxes []BoxInfo) int {
	n := 0
	for _, b := range boxes {
		if b.Offline {
			n++
		}
	}
	return n
}

// backupReader is what building a backup needs from one speaker.
type backupReader struct {
	presets  func(b BoxInfo) ([]Preset, error)
	settings func(b BoxInfo, household []BoxInfo) *speakerSettings
}

// buildBackup assembles the document from the speakers known now. Speakers
// are read at the same time, each on its own: one slow speaker costs its own
// time, not everybody's. Offline speakers and speakers whose keys cannot be
// read are returned by name rather than silently left out: a backup whose
// gaps are invisible is worse than none.
func buildBackup(favoritesJSON string, boxes []BoxInfo, rd backupReader) (backupFile, int, []string, error) {
	doc := backupFile{
		Kind:       backupKind,
		Version:    backupVersion,
		CreatedAt:  time.Now().UTC().Format(time.RFC3339),
		AppVersion: appVersion,
	}
	favCount := 0
	if s := strings.TrimSpace(favoritesJSON); s != "" {
		var favs []json.RawMessage
		if err := json.Unmarshal([]byte(s), &favs); err != nil {
			return doc, 0, nil, fmt.Errorf("favorites payload is not a JSON list: %w", err)
		}
		favCount = len(favs)
		doc.Favorites = json.RawMessage(s)
	}
	type slot struct {
		sp *backupSpeaker
	}
	slots := make([]slot, len(boxes))
	var wg sync.WaitGroup
	for i, b := range boxes {
		// An offline speaker cannot be asked, and waiting for its transport
		// timeouts would stall the whole export (one unplugged box, field
		// 2026-08-29).
		if b.Offline {
			continue
		}
		wg.Add(1)
		go func(i int, b BoxInfo) {
			defer wg.Done()
			presets, err := rd.presets(b)
			if err != nil {
				return
			}
			sp := &backupSpeaker{
				Name:     boxLabel(b),
				Model:    b.Model,
				DeviceID: b.DeviceID,
				Host:     b.Host,
				Presets:  presets,
			}
			if rd.settings != nil {
				sp.Settings = rd.settings(b, boxes)
			}
			slots[i].sp = sp
		}(i, b)
	}
	wg.Wait()
	var skipped []string
	for i, b := range boxes {
		if slots[i].sp == nil {
			skipped = append(skipped, boxLabel(b))
			continue
		}
		doc.Speakers = append(doc.Speakers, *slots[i].sp)
	}
	if favCount == 0 && len(doc.Speakers) == 0 {
		return doc, 0, skipped, fmt.Errorf("nothing to back up: no favorites and no reachable speaker")
	}
	return doc, favCount, skipped, nil
}

// ExportBackup gathers the favorites (handed in by the frontend, which owns
// them), every reachable speaker's presets and settings, then writes the
// backup file wherever the user points the save dialog.
func (a *App) ExportBackup(favoritesJSON string) (map[string]any, error) {
	doc, favCount, skipped, err := a.gatherBackup(favoritesJSON)
	if err != nil {
		return nil, err
	}
	path, err := wailsruntime.SaveFileDialog(a.ctx, wailsruntime.SaveDialogOptions{
		DefaultFilename: "str-backup-" + time.Now().Format("2006-01-02") + ".json",
		Title:           "Save STR backup",
		Filters: []wailsruntime.FileFilter{
			{DisplayName: "STR backup (*.json)", Pattern: "*.json"},
		},
	})
	if err != nil {
		return nil, err
	}
	if path == "" {
		return map[string]any{"canceled": true}, nil
	}
	blob, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, blob, 0o600); err != nil {
		return nil, err
	}
	presetCount, withSettings, withWebhooks := 0, 0, backupWebhookSpeakers(doc)
	for _, s := range doc.Speakers {
		presetCount += len(s.Presets)
		if len(s.Settings.keys()) > 0 {
			withSettings++
		}
	}
	a.logger.Info("backup: written", "path", path, "favorites", favCount, "speakers", len(doc.Speakers),
		"presets", presetCount, "withSettings", withSettings, "withWebhooks", withWebhooks, "skipped", len(skipped))
	return map[string]any{
		"path":      path,
		"favorites": favCount,
		"speakers":  len(doc.Speakers),
		"presets":   presetCount,
		"settings":  withSettings,
		"webhooks":  withWebhooks,
		"skipped":   skipped,
	}, nil
}

// gatherBackup is ExportBackup without the save dialog: the document, how many
// favorites it holds, and the speakers left out, by name.
func (a *App) gatherBackup(favoritesJSON string) (backupFile, int, []string, error) {
	rd := backupReader{
		presets: func(b BoxInfo) ([]Preset, error) {
			ps, err := a.GetPresets(b.Host, b.Port)
			if err != nil {
				a.logger.Warn("backup: reading presets failed", "host", b.Host, "err", err)
			}
			return ps, err
		},
		settings: func(b BoxInfo, household []BoxInfo) *speakerSettings {
			return readSpeakerSettings(appSettingsIO{a: a, host: b.Host, port: b.Port}, b, household)
		},
	}
	return buildBackup(favoritesJSON, a.currentBackupBoxes(), rd)
}

// backupWebhookSpeakers counts the speakers whose webhooks went into the
// file. Their addresses are kept verbatim (a Home Assistant webhook URL holds
// its webhook ID, which works like a password), so the card tells the user to
// keep such a file private.
func backupWebhookSpeakers(doc backupFile) int {
	n := 0
	for _, s := range doc.Speakers {
		if s.Settings != nil && len(s.Settings.Webhooks) > 0 {
			n++
		}
	}
	return n
}

// parseBackup checks and decodes a backup file's bytes.
func parseBackup(blob []byte) (backupFile, error) {
	var doc backupFile
	if len(blob) > backupMaxBytes {
		return doc, fmt.Errorf("this file is too large to be an STR backup")
	}
	if err := json.Unmarshal(blob, &doc); err != nil || doc.Kind != backupKind {
		return backupFile{}, fmt.Errorf("this is not an STR backup file")
	}
	if doc.Version > backupVersion {
		return backupFile{}, fmt.Errorf("this backup was written by a newer STR version; update the app first")
	}
	return doc, nil
}

// backupMatchTarget finds the current speaker a backed-up entry belongs to:
// the stable deviceID decides when it is known, the display name is the
// fallback (a reinstalled agent can change how the id was recorded, but the
// user keeps calling the kitchen speaker "Küche").
func backupMatchTarget(s backupSpeaker, boxes []BoxInfo) *BoxInfo {
	if b := boxByDeviceID(boxes, s.DeviceID); b != nil {
		return b
	}
	name := strings.TrimSpace(strings.ToLower(s.Name))
	if name == "" {
		return nil
	}
	for i := range boxes {
		if strings.TrimSpace(strings.ToLower(boxLabel(boxes[i]))) == name {
			return &boxes[i]
		}
	}
	return nil
}

// backupBoxView is a speaker as the restore dialog shows it.
type backupBoxView struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Name     string `json:"name"`
	Model    string `json:"model,omitempty"`
	DeviceID string `json:"deviceId,omitempty"`
	Offline  bool   `json:"offline,omitempty"`
}

func boxView(b BoxInfo) backupBoxView {
	return backupBoxView{Host: b.Host, Port: b.Port, Name: boxLabel(b), Model: b.Model, DeviceID: b.DeviceID, Offline: b.Offline}
}

// backupSpeakerView is one backed-up speaker in the restore dialog: what is in
// the file for it, and the speaker it goes to unless the user picks another.
type backupSpeakerView struct {
	Index    int            `json:"index"`
	Name     string         `json:"name"`
	Model    string         `json:"model,omitempty"`
	DeviceID string         `json:"deviceId,omitempty"`
	Presets  int            `json:"presets"`
	Settings []string       `json:"settings"`
	Newer    bool           `json:"newer,omitempty"`
	Match    *backupBoxView `json:"match,omitempty"`
}

// backupPreview describes an opened backup for the restore dialog.
func backupPreview(doc backupFile, boxes []BoxInfo) map[string]any {
	favCount := 0
	if len(doc.Favorites) > 0 {
		var favs []json.RawMessage
		if json.Unmarshal(doc.Favorites, &favs) == nil {
			favCount = len(favs)
		}
	}
	speakers := make([]backupSpeakerView, 0, len(doc.Speakers))
	for i, s := range doc.Speakers {
		v := backupSpeakerView{
			Index:    i,
			Name:     s.Name,
			Model:    s.Model,
			DeviceID: s.DeviceID,
			Presets:  len(presetsUpTo(s.Presets, presetRowSize*2)),
			Settings: s.Settings.keys(),
		}
		if v.Settings == nil {
			v.Settings = []string{}
		}
		if s.Settings != nil && !backupSettingsUsable(s.Settings) {
			v.Newer = true
		}
		if m := backupMatchTarget(s, boxes); m != nil {
			bv := boxView(*m)
			v.Match = &bv
		}
		speakers = append(speakers, v)
	}
	views := make([]backupBoxView, 0, len(boxes))
	for _, b := range boxes {
		views = append(views, boxView(b))
	}
	return map[string]any{
		"createdAt":  doc.CreatedAt,
		"appVersion": doc.AppVersion,
		"favorites":  string(doc.Favorites),
		"favCount":   favCount,
		"speakers":   speakers,
		"boxes":      views,
	}
}

// openedBackup is the backup the restore dialog is showing. Kept here rather
// than sent through the frontend and back, so what is restored is exactly the
// file the user opened.
var openedBackup struct {
	mu   sync.Mutex
	doc  *backupFile
	path string
}

// OpenBackup lets the user pick a backup file and describes it for the
// restore dialog. Nothing is written to any speaker yet.
func (a *App) OpenBackup() (map[string]any, error) {
	path, err := wailsruntime.OpenFileDialog(a.ctx, wailsruntime.OpenDialogOptions{
		Title: "Open STR backup",
		Filters: []wailsruntime.FileFilter{
			{DisplayName: "STR backup (*.json)", Pattern: "*.json"},
		},
	})
	if err != nil {
		return nil, err
	}
	if path == "" {
		return map[string]any{"canceled": true}, nil
	}
	return a.openBackupFile(path)
}

// openBackupFile is OpenBackup without the file dialog.
func (a *App) openBackupFile(path string) (map[string]any, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if fi.Size() > backupMaxBytes {
		return nil, fmt.Errorf("this file is too large to be an STR backup")
	}
	blob, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	doc, err := parseBackup(blob)
	if err != nil {
		return nil, err
	}
	openedBackup.mu.Lock()
	openedBackup.doc, openedBackup.path = &doc, path
	openedBackup.mu.Unlock()
	a.logger.Info("backup: opened for restore", "path", path, "speakers", len(doc.Speakers), "created", doc.CreatedAt)
	return backupPreview(doc, a.currentBackupBoxes()), nil
}

// restoreRow is one line of the user's restore choice: which backed-up speaker
// goes onto which speaker, and what of it. DeviceID is the id of the speaker
// the user picked, empty when it has none: the address alone may belong to
// another speaker by the time the user presses Restore.
type restoreRow struct {
	Index    int    `json:"index"`
	Host     string `json:"host"`
	DeviceID string `json:"deviceId"`
	Presets  bool   `json:"presets"`
	Settings bool   `json:"settings"`
	Name     bool   `json:"name"`
}

// speakerRestoreResult is one speaker's outcome, for the result list.
type speakerRestoreResult struct {
	Source         string           `json:"source"`
	SourceModel    string           `json:"sourceModel,omitempty"`
	Target         string           `json:"target"`
	TargetModel    string           `json:"targetModel,omitempty"`
	Transfer       bool             `json:"transfer"`
	ModelDiffers   bool             `json:"modelDiffers"`
	PresetsWritten int              `json:"presetsWritten"`
	PresetsSkipped int              `json:"presetsSkipped"`
	PresetsError   string           `json:"presetsError,omitempty"`
	Settings       []settingOutcome `json:"settings"`
	Error          string           `json:"error,omitempty"`
}

// restoreDeps is what writing a restore needs from the app: the preset keys
// and the per-speaker settings I/O. Behind functions so the whole restore is
// tested against fake speakers.
type restoreDeps struct {
	maxSlot      func(b BoxInfo) int
	writePresets func(b BoxInfo, ps []Preset) (int, error)
	io           func(b BoxInfo) settingsIO
	// ask asks the speaker at b's address who it is.
	ask func(b BoxInfo) whoAnswer
	// refresh asks the known speakers where they are now.
	refresh func() []BoxInfo
}

// The reasons restoreBackup gives when it wrote nothing to a speaker.
const (
	restoreNotFound = "not found"
	restoreOffline  = "offline"
	// STR answers there, but nothing says which speaker it is.
	restoreNoAnswer = "no answer"
)

// readSpeakerID reads the id from the speaker's own firmware, twice when the
// first try gets no answer. A variable so a test can stand in for it.
var readSpeakerID = func(ctx context.Context, host string) string {
	for range 2 {
		if b, ok := probeStock(ctx, host); ok && b.DeviceID != "" {
			return b.DeviceID
		}
	}
	return ""
}

// restoreAskBudget is how long a speaker gets to say who it is. A healthy one
// needs milliseconds.
var restoreAskBudget = 3 * time.Second

// restoreAnswerFresh is how long an answer counts. Addresses can change while
// other speakers are being written, so an older one is asked for again.
var restoreAnswerFresh = 5 * time.Second

// whoAnswer is who a speaker says it is: every id it gives (a speaker with
// two network chips has two), and whether it answered at all.
type whoAnswer struct {
	ids      []string
	answered bool
	onlyID   bool // firmware and agent agree on one id, so it has no other
	pi       bool // the Raspberry Pi speaker, whose agent gives no id
}

func (s whoAnswer) is(id string) bool { return id != "" && overlapIDs(s.ids, []string{id}) }

// askWhoItIs asks the speaker at b's address for its ids: its firmware and
// STR's agent at the same time, since either may hang and only the agent knows
// the ids of both chips.
func (a *App) askWhoItIs(b BoxInfo) whoAnswer {
	ctx, cancel := context.WithTimeout(a.appCtx(), restoreAskBudget)
	defer cancel()
	fw := make(chan string, 1)
	go func() { fw <- readSpeakerID(ctx, b.Host) }()
	v := a.agentVersionWithin(ctx, b)
	id := <-fw
	ans := whoAnswer{ids: appendIDs(nil, id, v["deviceID"], v["boxDeviceID"]), answered: id != "" || v != nil,
		onlyID: id != "" && strings.EqualFold(id, v["deviceID"]) && v["boxDeviceID"] == "", pi: v["piSpeaker"] == "true"}
	if id == "" || v == nil {
		a.logger.Info("backup: a speaker did not fully say who it is", "host", b.Host, "firmwareAnswered", id != "", "agentAnswered", v != nil, "ids", len(ans.ids))
	}
	return ans
}

// agentVersionWithin reads b's /api/agent/version on every port the agent may
// be on at once, nil when none answers before ctx ends.
func (a *App) agentVersionWithin(ctx context.Context, b BoxInfo) map[string]string {
	ports := a.candidatePorts(b.Host, b.Port)
	got := make(chan map[string]string, len(ports))
	for _, p := range ports {
		go func() {
			body, err := httpGetSmall(ctx, fmt.Sprintf("http://%s:%d/api/agent/version", b.Host, p), restoreAskBudget, 8192)
			var v map[string]string
			if err != nil || !agentVersionAnswered(body) || json.Unmarshal(body, &v) != nil {
				v = nil
			}
			got <- v
		}()
	}
	for range ports {
		if v := <-got; v != nil {
			return v
		}
	}
	return nil
}

// whoMemo remembers what each speaker answered during one restore, so that a
// silent one costs its wait once and not for every row.
type whoMemo struct {
	ask func(b BoxInfo) whoAnswer
	mu  sync.Mutex
	got map[string]whoEntry
}

type whoEntry struct {
	ans whoAnswer
	at  time.Time
}

func (m *whoMemo) forget() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.got = map[string]whoEntry{}
}

func (m *whoMemo) who(b BoxInfo) whoAnswer {
	key := fmt.Sprintf("%s:%d", b.Host, b.Port)
	m.mu.Lock()
	e, ok := m.got[key]
	m.mu.Unlock()
	if ok && (!e.ans.answered || time.Since(e.at) < restoreAnswerFresh) {
		return e.ans
	}
	ans := m.ask(b)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.got[key] = whoEntry{ans, time.Now()}
	return ans
}

// askAll asks every listed speaker that is not off, all at the same time.
func (m *whoMemo) askAll(boxes []*BoxInfo) {
	var wg sync.WaitGroup
	for _, b := range boxes {
		if !b.Offline {
			wg.Go(func() { m.who(*b) })
		}
	}
	wg.Wait()
}

// restoreTarget finds the speaker a row names among boxes and asks it who it
// is, so that nothing is written onto the speaker that has its address now. A
// row without an id, for a speaker that has none, goes by the address alone.
// The answer is what the speaker said, for a caller that compares ids.
func restoreTarget(r restoreRow, boxes []BoxInfo, memo *whoMemo) (*BoxInfo, whoAnswer, string) {
	// The records at the picked address first.
	order := make([]*BoxInfo, 0, len(boxes))
	for _, atHost := range []bool{true, false} {
		for i := range boxes {
			if (boxes[i].Host == r.Host) == atHost {
				order = append(order, &boxes[i])
			}
		}
	}
	if r.DeviceID == "" {
		if len(order) == 0 || order[0].Host != r.Host {
			return nil, whoAnswer{}, restoreNotFound
		}
		return order[0], whoAnswer{}, ""
	}
	var target *BoxInfo
	var others []*BoxInfo
	why := restoreNotFound
	for _, b := range order {
		if !boxIsDevice(*b, r.DeviceID) {
			others = append(others, b)
			continue
		}
		ans, no := whoAnswer{}, restoreOffline
		if !b.Offline {
			ans = memo.who(*b)
			no = answerRefusal(*b, r.DeviceID, ans)
		}
		if no == "" {
			return confirmedRecord(*b, r.DeviceID, ans), ans, ""
		}
		if target == nil {
			target, why = b, no
		}
	}
	// A speaker with two ids may be on the list under the one the row does not
	// have. Its own record must fit the answer too: one that names another
	// speaker is out of date, and the refresh sorts that out.
	memo.askAll(others)
	for _, b := range others {
		if b.Offline {
			continue
		}
		ans := memo.who(*b)
		if ans.is(r.DeviceID) && (b.DeviceID == "" || ans.is(b.DeviceID) || ans.is(b.BoxDeviceID)) {
			return confirmedRecord(*b, r.DeviceID, ans), ans, ""
		}
	}
	return target, whoAnswer{}, why
}

// answerRefusal is why nothing may be written to b, on the list as the speaker
// id, after its answer; "" when it is the one. Only the answer counts: the
// record may mix the ids of two speakers that had this address one after the
// other.
func answerRefusal(b BoxInfo, id string, ans whoAnswer) string {
	switch {
	case !ans.answered:
		return restoreOffline
	case ans.is(id):
		return ""
	case len(ans.ids) == 0:
		if b.PiSpeaker && ans.pi {
			return "" // it has no id to give
		}
		return restoreNoAnswer
	case len(ans.ids) == 1 && !ans.onlyID && boxIsDevice(b, ans.ids[0]):
		// The list has both ids for it: one speaker with two chips, or two
		// speakers mixed up. Only an agent that gives both can tell.
		return restoreNoAnswer
	}
	return restoreNotFound
}

// confirmedRecord is b without an id its speaker did not confirm, for the
// settings that name the target by id.
func confirmedRecord(b BoxInfo, id string, ans whoAnswer) *BoxInfo {
	if len(ans.ids) > 0 {
		if !ans.is(b.DeviceID) {
			b.DeviceID = id
		}
		if !ans.is(b.BoxDeviceID) {
			b.BoxDeviceID = ""
		}
	}
	return &b
}

// validateRestoreRows refuses a choice that would write two backed-up
// speakers onto the same speaker: the second would silently undo the first.
func validateRestoreRows(rows []restoreRow, doc backupFile) error {
	seen := map[string]bool{}
	for _, r := range rows {
		if r.Index < 0 || r.Index >= len(doc.Speakers) {
			return fmt.Errorf("the restore names a speaker that is not in the backup")
		}
		if r.Host == "" {
			continue
		}
		if seen[r.Host] {
			return fmt.Errorf("two backed-up speakers point at the same speaker; pick one for each")
		}
		seen[r.Host] = true
	}
	return nil
}

// restoreBackup writes the chosen rows. Presets first (alarms need their
// keys), then the settings; every speaker reports on its own, and one that
// is offline or gone is reported, not guessed at. A speaker that does not
// answer where the list has it is looked for once more after a refresh.
func restoreBackup(doc backupFile, rows []restoreRow, boxes []BoxInfo, deps restoreDeps) []speakerRestoreResult {
	var out []speakerRestoreResult
	refreshed := false
	used := map[string]bool{}
	var written []string // the ids of the speakers written to
	memo := &whoMemo{ask: deps.ask}
	// Everybody is asked at once, so that however many are silent, waiting for
	// them takes one round and not one after the other.
	askEverybody := func() {
		memo.forget()
		all := make([]*BoxInfo, len(boxes))
		for i := range boxes {
			all[i] = &boxes[i]
		}
		memo.askAll(all)
	}
	for _, r := range rows {
		if r.DeviceID != "" {
			askEverybody()
			break
		}
	}
	for _, r := range rows {
		if r.Host == "" || (!r.Presets && !r.Settings && !r.Name) {
			continue
		}
		src := doc.Speakers[r.Index]
		res := speakerRestoreResult{Source: src.Name, SourceModel: src.Model, Settings: []settingOutcome{}}
		target, ans, why := restoreTarget(r, boxes, memo)
		if why != "" && r.DeviceID != "" && !refreshed {
			refreshed = true
			boxes = deps.refresh()
			askEverybody()
			target, ans, why = restoreTarget(r, boxes, memo)
		}
		if target == nil {
			res.Target, res.Error = r.Host, restoreNotFound
			out = append(out, res)
			continue
		}
		// Two rows never share an address (validateRestoreRows), but one that
		// moved may have ended up on the address another row went by, and one
		// speaker may be on the list with two addresses.
		ids := appendIDs(nil, append([]string{target.DeviceID, target.BoxDeviceID}, ans.ids...)...)
		if why == "" && (used[target.Host] || overlapIDs(written, ids)) {
			why = restoreNotFound
		}
		res.Target, res.TargetModel = boxLabel(*target), target.Model
		res.Transfer = src.DeviceID == "" || (!boxIsDevice(*target, src.DeviceID) && !ans.is(src.DeviceID))
		res.ModelDiffers = src.Model != "" && target.Model != "" && !strings.EqualFold(src.Model, target.Model)
		if why == "" && target.Offline {
			why = restoreOffline
		}
		if why != "" {
			res.Error = why
			out = append(out, res)
			continue
		}
		used[target.Host] = true
		written = append(written, ids...)
		if r.Presets && len(src.Presets) > 0 {
			all := presetsUpTo(src.Presets, presetRowSize*2)
			fit := presetsUpTo(src.Presets, deps.maxSlot(*target))
			res.PresetsSkipped = len(all) - len(fit)
			n, err := deps.writePresets(*target, fit)
			res.PresetsWritten = n
			if err != nil {
				res.PresetsError = settingErrLine(err)
			}
		}
		if (r.Settings || r.Name) && src.Settings != nil {
			s := *src.Settings
			if !r.Settings {
				// Only the name: everything else stays as the target has it.
				s = speakerSettings{Schema: src.Settings.Schema, Name: src.Settings.Name}
			}
			tr := settingsTransfer{SourceID: src.DeviceID, Target: *target, Household: boxes, WithName: r.Name}
			res.Settings = applySpeakerSettings(deps.io(*target), &s, tr)
		}
		out = append(out, res)
	}
	return out
}

// RestoreBackup writes the opened backup as the user chose in the restore
// dialog (rowsJSON: a list of restoreRow) and answers every speaker's result.
func (a *App) RestoreBackup(rowsJSON string) (map[string]any, error) {
	openedBackup.mu.Lock()
	doc, path := openedBackup.doc, openedBackup.path
	openedBackup.mu.Unlock()
	if doc == nil {
		return nil, fmt.Errorf("open the backup file again")
	}
	var rows []restoreRow
	if err := json.Unmarshal([]byte(rowsJSON), &rows); err != nil {
		return nil, fmt.Errorf("restore choice unreadable: %w", err)
	}
	if err := validateRestoreRows(rows, *doc); err != nil {
		return nil, err
	}
	deps := restoreDeps{
		maxSlot: func(b BoxInfo) int { return a.boxPresetMaxSlot(b.Host, b.Port) },
		writePresets: func(b BoxInfo, ps []Preset) (int, error) {
			wrote := 0
			var slotErr error
			for _, p := range ps {
				if err := a.boxPut(b.Host, b.Port, fmt.Sprintf("%s/%d", presetAPIPath, p.Slot), p); err != nil {
					a.logger.Warn("backup: restoring a preset failed", "host", b.Host, "slot", p.Slot, "err", err)
					slotErr = err
					continue
				}
				wrote++
			}
			if wrote > 0 {
				// Hardware keys 1-6 must match what was just written, same step
				// as the box-to-box copy. Best effort: the presets landed.
				if _, err := a.SyncBoxPresets(b.Host, b.Port); err != nil {
					a.logger.Warn("backup: hardware key sync failed", "host", b.Host, "err", err)
				}
			}
			return wrote, slotErr
		},
		io:  func(b BoxInfo) settingsIO { return appSettingsIO{a: a, host: b.Host, port: b.Port} },
		ask: a.askWhoItIs,
		refresh: func() []BoxInfo {
			a.logger.Info("backup: a speaker chosen for the restore does not answer at its address, asking the known speakers again")
			if _, err := a.RefreshKnownBoxes(); err != nil {
				a.logger.Warn("backup: asking the speakers again failed", "err", err)
			}
			return a.backupBoxes()
		},
	}
	results := restoreBackup(*doc, rows, a.currentBackupBoxes(), deps)
	for _, r := range results {
		counts := map[string]int{}
		for _, s := range r.Settings {
			counts[s.Status]++
		}
		a.logger.Info("backup: restored onto a speaker", "path", path, "source", r.Source, "target", r.Target,
			"transfer", r.Transfer, "modelDiffers", r.ModelDiffers, "presets", r.PresetsWritten,
			"presetsSkipped", r.PresetsSkipped, "applied", counts[settingApplied], "unchanged", counts[settingUnchanged],
			"skipped", counts[settingSkipped], "failed", counts[settingFailed], "err", r.Error)
	}
	return map[string]any{"results": results}, nil
}
