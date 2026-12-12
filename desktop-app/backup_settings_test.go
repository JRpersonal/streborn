package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// fakeSpeaker is a speaker's agent as the backup sees it: canned GET answers
// by path and a log of every write.
type fakeSpeaker struct {
	gets   map[string]string
	writes []fakeWrite
	bose   []string
	groups []ZoneSpec
	fail   map[string]error
}

type fakeWrite struct {
	Method, Path, Body string
}

func (f *fakeSpeaker) getJSON(path string, out any) error {
	body, ok := f.gets[path]
	if !ok {
		return fmt.Errorf("status 404: not found")
	}
	return json.Unmarshal([]byte(body), out)
}

func (f *fakeSpeaker) send(method, path string, body any) ([]byte, error) {
	var raw []byte
	if r, ok := body.(json.RawMessage); ok {
		raw = r
	} else {
		raw, _ = json.Marshal(body)
	}
	if err := f.fail[path]; err != nil {
		return nil, err
	}
	f.writes = append(f.writes, fakeWrite{method, path, string(raw)})
	if path == "/api/box/airplay-opt" {
		return []byte(`{"ok":true,"rebooting":true}`), nil
	}
	return []byte(`{"ok":true}`), nil
}

func (f *fakeSpeaker) bosePost(path, xml string) error {
	f.bose = append(f.bose, path+" "+xml)
	return nil
}

func (f *fakeSpeaker) definePermanentGroup(spec ZoneSpec) error {
	f.groups = append(f.groups, spec)
	return nil
}

// writesTo returns the bodies written to path, decoded.
func (f *fakeSpeaker) writesTo(path string) []map[string]any {
	var out []map[string]any
	for _, w := range f.writes {
		if w.Path != path {
			continue
		}
		var m map[string]any
		_ = json.Unmarshal([]byte(w.Body), &m)
		out = append(out, m)
	}
	return out
}

const (
	idKitchen = "AABBCCDDEE01"
	idBedroom = "AABBCCDDEE02"
	idNew     = "AABBCCDDEE09"
)

// fullSpeaker answers like a current agent on a speaker that has every
// setting, with the values a backup should carry. Secrets sit in the answers
// the way the real endpoints carry them (the Bose account in the settings
// info, the Wi-Fi in the network block, masked music-service accounts), so
// the secret test can prove the reader never copies them.
func fullSpeaker() *fakeSpeaker {
	return &fakeSpeaker{gets: map[string]string{
		"/api/box/settings": `{"info":{"deviceID":"` + idKitchen + `","name":"Küche","margeAccountUUID":"SECRET-ACCOUNT-UUID","margeURL":"https://example.invalid"},
			"volume":{"actual":22},"bass":{"target":-3,"actual":-3,"min":-9,"max":0,"available":true},
			"network":{"interfaces":[{"ssid":"SECRET-SSID","ip":"192.0.2.10","mac":"AA:BB:CC:DD:EE:FF"}]}}`,
		"/api/region":                 `{"country":"de","language":"de"}`,
		"/api/box/language":           `{"sysLanguage":3}`,
		"/api/box/levels":             `{"supported":true,"frontCenter":{"value":2,"min":-6,"max":6,"available":true},"rearSurrounds":{"value":-1,"min":-6,"max":6,"available":true}}`,
		"/api/box/max-volume":         `{"supported":true,"volume":60}`,
		"/api/box/start-volume":       `{"supported":true,"volume":25}`,
		"/api/box/standby-clock":      `{"supported":true,"brightnessSupported":true,"hasClock":true,"stored":{"enabled":true,"timezone":"Europe/Berlin","format24":true,"brightness":40},"firmware":{"enabled":false,"format24":false}}`,
		"/api/box/resume-on-power-on": `{"supported":true,"enabled":false}`,
		// Library keys from track 1 (#2488), switched on: off is the default.
		"/api/box/folder-keys-from-top": `{"supported":true,"enabled":true}`,
		"/api/box/display-track":        `{"supported":true,"enabled":true,"mode":"title","brief":true,"onPanel":true}`,
		"/api/box/display-clock":        `{"supported":true,"enabled":true}`,
		"/api/box/display-messages":     `{"enabled":false,"hasDisplay":true,"lastShown":"x"}`,
		"/api/box/display-splash":       `{"supported":true,"enabled":false}`,
		"/api/box/display-notices":      `{"supported":true,"enabled":true}`,
		"/api/box/battery":              `{"supported":true,"known":true,"percent":80,"warnTone":false}`,
		"/api/box/airplay-opt":          `{"supported":true,"enabled":true}`,
		"/spotify/quality":              `{"ok":true,"bitrate":320,"choice":320,"applied":true}`,
		"/api/us-services":              `{"region":{"country":"DE"},"standIn":{"region":"DE","us":false,"optIn":true,"services":[{"type":"PANDORA","username":"u***@example.com","credentialType":"token","hasCredential":true}]}}`,
		"/api/stream/title-swap":        `{"stations":["http://radio.example/stream"],"swapped":false}`,
		"/api/box/mediaservers":         `{"servers":[{"id":"uuid:server-1","friendlyName":"NAS","enabled":true},{"id":"uuid:server-2","friendlyName":"PC","enabled":false}]}`,
		"/api/webhooks":                 `{"thumb":{"enabled":true,"method":"POST","url":"http://192.0.2.50/hook"}}`,
		"/api/groupkeys":                `{"templates":[{"name":"Downstairs","master":{"deviceID":"` + idKitchen + `","ip":"192.0.2.10","name":"Küche"},"members":[{"deviceID":"` + idBedroom + `","ip":"192.0.2.11","name":"Schlafzimmer"}]}],"bindings":{"thumbsUp":"Downstairs"}}`,
		"/api/keyactions":               `{"keys":{"thumbsDown":"sleep"}}`,
		"/api/alarms":                   `{"zone":"Europe/Berlin","alarms":[{"id":"a1","time":"06:30","days":["mon"],"key":1,"enabled":true}],"skipDates":["2027-01-01"],"rev":7,"status":{"clockTrusted":true}}`,
		"/api/box/zone":                 `{"master":"` + idKitchen + `","members":[{"deviceID":"` + idKitchen + `","ip":"192.0.2.10"},{"deviceID":"` + idBedroom + `","ip":"192.0.2.11"}],"permanent":true}`,
		// Endpoints the reader must never touch: a credential and the Wi-Fi.
		"/api/spotify/credential": `{"credential":"SECRET-SPOTIFY-BLOB"}`,
		"/api/box/wlan":           `{"ssid":"SECRET-SSID","password":"SECRET-WIFI-PASSWORD"}`,
		"/api/deezer/account":     `{"arl":"SECRET-DEEZER-ARL"}`,
	}}
}

// targetSpeaker answers like a fresh speaker that has every setting but at
// its defaults, and no permanent group.
func targetSpeaker(name string) *fakeSpeaker {
	f := fullSpeaker()
	f.gets["/api/box/settings"] = `{"info":{"name":"` + name + `"},"bass":{"target":0,"min":-9,"max":0,"available":true}}`
	f.gets["/api/box/language"] = `{"sysLanguage":1}`
	f.gets["/api/box/airplay-opt"] = `{"supported":true,"enabled":false}`
	f.gets["/api/box/folder-keys-from-top"] = `{"supported":true,"enabled":false}`
	f.gets["/api/us-services"] = `{"standIn":{"optIn":false}}`
	f.gets["/api/stream/title-swap"] = `{"stations":[]}`
	f.gets["/api/box/mediaservers"] = `{"servers":[]}`
	f.gets["/api/box/zone"] = `{"members":[]}`
	return f
}

func household() []BoxInfo {
	return []BoxInfo{
		{Host: "192.0.2.10", Port: 8888, DeviceID: idKitchen, FriendlyName: "Küche", Model: "SoundTouch 30"},
		{Host: "192.0.2.11", Port: 8888, DeviceID: idBedroom, FriendlyName: "Schlafzimmer", Model: "SoundTouch 10"},
	}
}

func testPresets() []Preset {
	return []Preset{
		{Slot: 1, Name: "Radio One", StreamURL: "http://radio.example/one", Type: "radio"},
		{Slot: 2, Name: "Radio Two", StreamURL: "http://radio.example/two", Type: "radio"},
		{Slot: 8, Name: "Row two", StreamURL: "http://radio.example/eight", Type: "radio"},
	}
}

// exportWith builds a backup the way ExportBackup does, against fakes, and
// returns the file's bytes.
func exportWith(t *testing.T, boxes []BoxInfo, speakers map[string]*fakeSpeaker) []byte {
	t.Helper()
	rd := backupReader{
		presets: func(b BoxInfo) ([]Preset, error) {
			if speakers[b.Host] == nil {
				return nil, errors.New("unreachable")
			}
			return testPresets(), nil
		},
		settings: func(b BoxInfo, hh []BoxInfo) *speakerSettings {
			return readSpeakerSettings(speakers[b.Host], b, hh)
		},
	}
	doc, favs, skipped, err := buildBackup(`[{"name":"Fav","url":"http://radio.example/fav"}]`, boxes, rd)
	if err != nil {
		t.Fatalf("buildBackup: %v", err)
	}
	if favs != 1 || len(skipped) != 0 {
		t.Fatalf("favs=%d skipped=%v, want 1 and none", favs, skipped)
	}
	blob, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return blob
}

type restoreHarness struct {
	speakers map[string]*fakeSpeaker
	written  map[string][]Preset
	maxSlot  int
}

func (h *restoreHarness) deps() restoreDeps {
	if h.written == nil {
		h.written = map[string][]Preset{}
	}
	return restoreDeps{
		maxSlot: func(BoxInfo) int {
			if h.maxSlot > 0 {
				return h.maxSlot
			}
			return 12
		},
		writePresets: func(b BoxInfo, ps []Preset) (int, error) {
			h.written[b.Host] = append(h.written[b.Host], ps...)
			return len(ps), nil
		},
		io: func(b BoxInfo) settingsIO { return h.speakers[b.Host] },
	}
}

func outcomes(res speakerRestoreResult) map[string]settingOutcome {
	m := map[string]settingOutcome{}
	for _, o := range res.Settings {
		m[o.Key] = o
	}
	return m
}

func TestBackupRoundTripRestoresEverySettingOntoTheSameSpeaker(t *testing.T) {
	boxes := household()[:1]
	blob := exportWith(t, boxes, map[string]*fakeSpeaker{"192.0.2.10": fullSpeaker()})

	doc, err := parseBackup(blob)
	if err != nil {
		t.Fatalf("parseBackup: %v", err)
	}
	s := doc.Speakers[0].Settings
	want := []string{setName, setRegion, setLanguage, setBass, setSpeakerLevels, setMaxVolume, setStartVolume,
		setStandbyClock, setResumeOnPowerOn, setFolderKeysFromTop, setDisplayTrack, setDisplayClock, setDisplayMessages, setDisplaySplash,
		setDisplayNotices, setBatteryWarnTone, setSpotifyQuality, setUSServices, setTitleSwap, setMediaServers,
		setWebhooks, setGroupKeys, setKeyActions, setAlarms, setPermanentGroup, setAirplayOpt}
	if got := s.keys(); !reflect.DeepEqual(got, want) {
		t.Fatalf("settings in the file:\n got %v\nwant %v", got, want)
	}

	// The speaker is back under a new address: the device ID still finds it.
	now := household()
	now[0].Host = "192.0.2.20"
	prev := backupPreview(doc, now)
	views := prev["speakers"].([]backupSpeakerView)
	if views[0].Match == nil || views[0].Match.Host != "192.0.2.20" {
		t.Fatalf("preview match = %+v, want the speaker at its new address", views[0].Match)
	}

	tgt := targetSpeaker("Küche")
	h := &restoreHarness{speakers: map[string]*fakeSpeaker{"192.0.2.20": tgt, "192.0.2.11": targetSpeaker("Schlafzimmer")}}
	res := restoreBackup(doc, []restoreRow{{Index: 0, Host: "192.0.2.20", Presets: true, Settings: true, Name: true}}, now, h.deps())
	if len(res) != 1 {
		t.Fatalf("results = %d, want 1", len(res))
	}
	r := res[0]
	if r.Transfer || r.ModelDiffers {
		t.Errorf("own speaker read as transfer=%v modelDiffers=%v", r.Transfer, r.ModelDiffers)
	}
	if r.PresetsWritten != 3 || len(h.written["192.0.2.20"]) != 3 {
		t.Errorf("presets written = %d, want all three incl. the second row", r.PresetsWritten)
	}
	oc := outcomes(r)
	for _, k := range want {
		o, ok := oc[k]
		if !ok {
			t.Errorf("%s: no outcome", k)
			continue
		}
		if k == setName {
			if o.Status != settingUnchanged {
				t.Errorf("name: %+v, want unchanged (same name)", o)
			}
			continue
		}
		if o.Status != settingApplied {
			t.Errorf("%s: %+v, want applied", k, o)
		}
	}

	// The values that went out are the backed-up ones.
	check := func(path string, wantBody map[string]any) {
		t.Helper()
		got := tgt.writesTo(path)
		if len(got) == 0 {
			t.Errorf("%s: nothing written", path)
			return
		}
		if !reflect.DeepEqual(got[0], wantBody) {
			t.Errorf("%s: wrote %v, want %v", path, got[0], wantBody)
		}
	}
	check("/api/region", map[string]any{"country": "DE"})
	check("/api/box/bass", map[string]any{"value": float64(-3)})
	check("/api/box/max-volume", map[string]any{"volume": float64(60)})
	check("/api/box/start-volume", map[string]any{"volume": float64(25)})
	check("/api/box/standby-clock", map[string]any{"enabled": true, "timezone": "Europe/Berlin", "offsetMinutes": float64(0), "format24": true, "brightness": float64(40)})
	check("/api/box/resume-on-power-on", map[string]any{"enabled": false})
	check("/api/box/folder-keys-from-top", map[string]any{"enabled": true})
	check("/api/box/display-messages", map[string]any{"enabled": false})
	check("/api/box/battery", map[string]any{"warnTone": false})
	check("/spotify/quality", map[string]any{"bitrate": float64(320)})
	check("/api/us-services", map[string]any{"enabled": true})
	check("/api/stream/title-swap", map[string]any{"station": "http://radio.example/stream", "swap": true})
	check("/api/box/mediaservers", map[string]any{"id": "uuid:server-1", "name": "NAS"})
	check("/api/keyactions", map[string]any{"keys": map[string]any{"thumbsDown": "sleep"}})
	check("/api/box/airplay-opt", map[string]any{"enabled": true})
	if dt := tgt.writesTo("/api/box/display-track"); len(dt) != 2 || dt[0]["mode"] != "title" || dt[1]["brief"] != true {
		t.Errorf("display track writes = %v, want mode then brief", dt)
	}
	if lv := tgt.writesTo("/api/box/levels"); len(lv) != 2 {
		t.Errorf("speaker level writes = %v, want both levels", lv)
	}
	if len(tgt.bose) != 1 || !strings.Contains(tgt.bose[0], "<sysLanguage>3</sysLanguage>") {
		t.Errorf("language write = %v, want sysLanguage 3 on :8090", tgt.bose)
	}
	al := tgt.writesTo("/api/alarms")
	if len(al) != 1 || al[0]["zone"] != "Europe/Berlin" || al[0]["rev"] != nil || al[0]["status"] != nil {
		t.Errorf("alarms write = %v, want the document without rev and status", al)
	}
	gk := tgt.writesTo("/api/groupkeys")
	if len(gk) != 1 || !strings.Contains(fmt.Sprint(gk[0]), "192.0.2.20") {
		t.Errorf("group keys = %v, want the speaker's own entry at its new address", gk)
	}
	if len(tgt.groups) != 1 || tgt.groups[0].Master.DeviceID != idKitchen || !tgt.groups[0].DefineOnly ||
		len(tgt.groups[0].Slaves) != 1 || tgt.groups[0].Slaves[0].DeviceID != idBedroom {
		t.Errorf("permanent group = %+v, want Küche leading Schlafzimmer, defined only", tgt.groups)
	}
	// The AirPlay switch restarts the speaker, so it is the very last write.
	if last := tgt.writes[len(tgt.writes)-1]; last.Path != "/api/box/airplay-opt" {
		t.Errorf("last write = %s, want the AirPlay switch", last.Path)
	}
	// Presets go before the alarms that ring them; the presets are written
	// through writePresets, so here it is enough that alarms come after the
	// settings that do not depend on them.
	if oc[setAirplayOpt].Detail != "restart" {
		t.Errorf("airplay outcome = %+v, want the restart noted", oc[setAirplayOpt])
	}
}

func TestBackupOldFormatWithoutSettingsStillRestoresPresets(t *testing.T) {
	// A file written before settings existed (version 1, no settings).
	old := `{"kind":"str-backup","version":1,"createdAt":"2026-09-01T10:00:00Z","appVersion":"1.10.0",
		"favorites":[{"name":"Fav"}],
		"speakers":[{"name":"Küche","model":"SoundTouch 30","deviceId":"` + idKitchen + `","host":"192.0.2.10",
		"presets":[{"slot":1,"name":"Radio One","stream_url":"http://radio.example/one","type":"radio"}]}]}`
	doc, err := parseBackup([]byte(old))
	if err != nil {
		t.Fatalf("an old backup must still open: %v", err)
	}
	prev := backupPreview(doc, household())
	v := prev["speakers"].([]backupSpeakerView)[0]
	if len(v.Settings) != 0 || v.Presets != 1 || v.Match == nil || prev["favCount"] != 1 {
		t.Fatalf("preview = %+v favCount=%v", v, prev["favCount"])
	}
	tgt := targetSpeaker("Küche")
	h := &restoreHarness{speakers: map[string]*fakeSpeaker{"192.0.2.10": tgt}}
	res := restoreBackup(doc, []restoreRow{{Index: 0, Host: "192.0.2.10", Presets: true, Settings: true, Name: true}}, household(), h.deps())
	if len(res) != 1 || res[0].PresetsWritten != 1 || len(res[0].Settings) != 0 {
		t.Fatalf("result = %+v, want one preset and no settings", res)
	}
	if len(tgt.writes) != 0 || len(tgt.bose) != 0 {
		t.Fatalf("an old backup wrote settings: %v %v", tgt.writes, tgt.bose)
	}
}

func TestBackupRefusesWhatIsNotABackup(t *testing.T) {
	for name, blob := range map[string]string{
		"random json": `{"hello":"world"}`,
		"not json":    `<xml/>`,
		"newer":       `{"kind":"str-backup","version":99,"speakers":[]}`,
	} {
		if _, err := parseBackup([]byte(blob)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestBackupTransferToAnotherSpeaker(t *testing.T) {
	blob := exportWith(t, household()[:1], map[string]*fakeSpeaker{"192.0.2.10": fullSpeaker()})
	doc, err := parseBackup(blob)
	if err != nil {
		t.Fatal(err)
	}
	// The old kitchen speaker is gone; a replacement (same model) and the
	// bedroom speaker are there.
	now := []BoxInfo{
		{Host: "192.0.2.30", Port: 8888, DeviceID: idNew, FriendlyName: "SoundTouch", Model: "SoundTouch 30"},
		household()[1],
	}
	prev := backupPreview(doc, now)
	if v := prev["speakers"].([]backupSpeakerView)[0]; v.Match != nil {
		t.Fatalf("a different speaker must not be matched on its own, got %+v", v.Match)
	}

	t.Run("name stays when not asked for", func(t *testing.T) {
		tgt := targetSpeaker("SoundTouch")
		h := &restoreHarness{speakers: map[string]*fakeSpeaker{"192.0.2.30": tgt}}
		res := restoreBackup(doc, []restoreRow{{Index: 0, Host: "192.0.2.30", Presets: true, Settings: true}}, now, h.deps())
		r := res[0]
		if !r.Transfer || r.ModelDiffers {
			t.Errorf("transfer=%v modelDiffers=%v, want a transfer of the same model", r.Transfer, r.ModelDiffers)
		}
		if _, ok := outcomes(r)[setName]; ok || len(tgt.writesTo("/api/box/name")) != 0 {
			t.Errorf("the name was written on a transfer without being asked for")
		}
		if outcomes(r)[setStartVolume].Status != settingApplied {
			t.Errorf("start volume not applied: %+v", outcomes(r)[setStartVolume])
		}
		// The group keys and the permanent group now name the new speaker.
		gk := tgt.writesTo("/api/groupkeys")
		if len(gk) != 1 || !strings.Contains(fmt.Sprint(gk[0]), idNew) || strings.Contains(fmt.Sprint(gk[0]), idKitchen) {
			t.Errorf("group keys = %v, want the new speaker in place of the old one", gk)
		}
		if len(tgt.groups) != 1 || tgt.groups[0].Master.DeviceID != idNew || tgt.groups[0].Master.IP != "192.0.2.30" {
			t.Errorf("permanent group = %+v, want the new speaker leading", tgt.groups)
		}
	})

	t.Run("name on request, with the new speaker's suffix", func(t *testing.T) {
		d := doc
		sp := d.Speakers[0]
		s := *sp.Settings
		n := "Küche EE01"
		s.Name = &n
		sp.Settings = &s
		d.Speakers = []backupSpeaker{sp}
		tgt := targetSpeaker("SoundTouch")
		h := &restoreHarness{speakers: map[string]*fakeSpeaker{"192.0.2.30": tgt}}
		restoreBackup(d, []restoreRow{{Index: 0, Host: "192.0.2.30", Name: true}}, now, h.deps())
		got := tgt.writesTo("/api/box/name")
		if len(got) != 1 || got[0]["name"] != "Küche EE09" {
			t.Errorf("name write = %v, want the new speaker's suffix", got)
		}
		// Name only: nothing else was touched.
		if len(tgt.writes) != 1 || len(tgt.bose) != 0 || len(h.written) != 0 {
			t.Errorf("name-only restore wrote more: %v %v %v", tgt.writes, tgt.bose, h.written)
		}
	})
}

func TestBackupModelMismatchSkipsWhatTheTargetLacks(t *testing.T) {
	blob := exportWith(t, household()[:1], map[string]*fakeSpeaker{"192.0.2.10": fullSpeaker()})
	doc, _ := parseBackup(blob)
	now := []BoxInfo{{Host: "192.0.2.31", Port: 8888, DeviceID: idNew, FriendlyName: "Bad", Model: "SoundTouch 10"}}
	// A SoundTouch 10 with an older agent: no surround levels, no battery,
	// no display, a bass range that stops at -1, no Spotify engine, and the
	// bedroom speaker of the group keys is not in this household.
	tgt := &fakeSpeaker{gets: map[string]string{
		"/api/box/settings":           `{"info":{"name":"Bad"},"bass":{"min":-9,"max":-4,"available":true}}`,
		"/api/region":                 `{"country":"DE"}`,
		"/api/box/language":           `{"sysLanguage":3}`,
		"/api/box/levels":             `{"supported":false}`,
		"/api/box/max-volume":         `{"supported":true,"volume":0}`,
		"/api/box/start-volume":       `{"supported":true,"volume":0}`,
		"/api/box/standby-clock":      `{"supported":true,"hasClock":false}`,
		"/api/box/resume-on-power-on": `{"supported":true,"enabled":true}`,
		"/api/box/display-track":      `{"supported":false}`,
		"/api/box/display-clock":      `{"supported":false,"enabled":false}`,
		"/api/box/display-messages":   `{"enabled":true,"hasDisplay":false}`,
		"/api/box/display-splash":     `{"supported":false,"enabled":true}`,
		"/api/box/display-notices":    `{"supported":false,"enabled":true}`,
		"/api/box/battery":            `{"supported":false}`,
		"/api/box/airplay-opt":        `{"supported":false,"enabled":false}`,
		"/api/webhooks":               `{"thumb":{"enabled":false}}`,
		"/api/groupkeys":              `{"templates":[]}`,
		"/api/keyactions":             `{"keys":{}}`,
		"/api/alarms":                 `{"zone":"","alarms":[]}`,
		"/api/box/zone":               `{"members":[]}`,
	}}
	h := &restoreHarness{speakers: map[string]*fakeSpeaker{"192.0.2.31": tgt}, maxSlot: 6}
	res := restoreBackup(doc, []restoreRow{{Index: 0, Host: "192.0.2.31", Presets: true, Settings: true}}, now, h.deps())
	r := res[0]
	if !r.ModelDiffers || !r.Transfer {
		t.Errorf("modelDiffers=%v transfer=%v, want both", r.ModelDiffers, r.Transfer)
	}
	if r.PresetsWritten != 2 || r.PresetsSkipped != 1 {
		t.Errorf("presets written=%d skipped=%d, want the second-row key skipped on a one-row speaker", r.PresetsWritten, r.PresetsSkipped)
	}
	oc := outcomes(r)
	wantSkipped := map[string]string{
		setBass:            reasonOutOfRange,
		setSpeakerLevels:   reasonUnsupported,
		setStandbyClock:    reasonUnsupported,
		setDisplayTrack:    reasonUnsupported,
		setDisplayClock:    reasonUnsupported,
		setDisplayMessages: reasonUnsupported,
		setDisplaySplash:   reasonUnsupported,
		setDisplayNotices:  reasonUnsupported,
		// An agent from before the setting answers 404.
		setFolderKeysFromTop: reasonUnsupported,
		setBatteryWarnTone:   reasonUnsupported,
		setSpotifyQuality:    reasonUnsupported,
		setUSServices:        reasonUnsupported,
		setTitleSwap:         reasonUnsupported,
		setMediaServers:      reasonUnsupported,
		setGroupKeys:         reasonMissingSpeakers,
		setPermanentGroup:    reasonMissingSpeakers,
		setAirplayOpt:        reasonUnsupported,
	}
	for k, reason := range wantSkipped {
		if o := oc[k]; o.Status != settingSkipped || o.Reason != reason {
			t.Errorf("%s: %+v, want skipped (%s)", k, o, reason)
		}
	}
	if !strings.Contains(oc[setGroupKeys].Detail, "Schlafzimmer") {
		t.Errorf("group keys skip should name the missing speaker, got %q", oc[setGroupKeys].Detail)
	}
	for _, k := range []string{setRegion, setLanguage, setMaxVolume, setStartVolume, setResumeOnPowerOn, setWebhooks, setKeyActions, setAlarms} {
		if oc[k].Status != settingApplied && oc[k].Status != settingUnchanged {
			t.Errorf("%s: %+v, want applied", k, oc[k])
		}
	}
	// Nothing was written for a skipped setting.
	for _, w := range tgt.writes {
		for _, p := range []string{"/api/box/bass", "/api/box/levels", "/api/box/battery", "/api/box/airplay-opt", "/api/groupkeys", "/api/box/display-track"} {
			if w.Path == p {
				t.Errorf("wrote %s although the target lacks it", p)
			}
		}
	}
	if len(tgt.groups) != 0 {
		t.Errorf("a permanent group was defined with a member missing: %+v", tgt.groups)
	}
}

func TestBackupNeverStoresSecrets(t *testing.T) {
	blob := exportWith(t, household(), map[string]*fakeSpeaker{"192.0.2.10": fullSpeaker(), "192.0.2.11": fullSpeaker()})
	for _, secret := range []string{"SECRET-ACCOUNT-UUID", "SECRET-SSID", "SECRET-WIFI-PASSWORD", "SECRET-SPOTIFY-BLOB",
		"SECRET-DEEZER-ARL", "u***@example.com", "margeAccountUUID", "credential", "password", "AA:BB:CC:DD:EE:FF"} {
		if strings.Contains(string(blob), secret) {
			t.Errorf("the backup file contains %q", secret)
		}
	}
	// Every key of a settings section is one the restore knows: a field an
	// endpoint grows later cannot ride along unnoticed.
	var doc struct {
		Speakers []struct {
			Settings map[string]json.RawMessage `json:"settings"`
		} `json:"speakers"`
	}
	if err := json.Unmarshal(blob, &doc); err != nil {
		t.Fatal(err)
	}
	known := map[string]bool{"schema": true}
	ty := reflect.TypeOf(speakerSettings{})
	for i := 0; i < ty.NumField(); i++ {
		known[strings.Split(ty.Field(i).Tag.Get("json"), ",")[0]] = true
	}
	for _, sp := range doc.Speakers {
		var keys []string
		for k := range sp.Settings {
			keys = append(keys, k)
			if !known[k] {
				t.Errorf("unexpected settings key %q", k)
			}
		}
		sort.Strings(keys)
		if len(keys) < 20 {
			t.Errorf("settings section too small: %v", keys)
		}
	}
}

func TestBackupOfflineAndUnreadableSpeakersAreNamed(t *testing.T) {
	boxes := household()
	boxes[1].Offline = true
	boxes = append(boxes, BoxInfo{Host: "192.0.2.12", DeviceID: "AABBCCDDEE03", FriendlyName: "Bad"})
	rd := backupReader{
		presets: func(b BoxInfo) ([]Preset, error) {
			if b.Host == "192.0.2.12" {
				return nil, errors.New("timeout")
			}
			return testPresets(), nil
		},
		settings: func(b BoxInfo, hh []BoxInfo) *speakerSettings { return readSpeakerSettings(fullSpeaker(), b, hh) },
	}
	doc, _, skipped, err := buildBackup("", boxes, rd)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Speakers) != 1 || !reflect.DeepEqual(skipped, []string{"Schlafzimmer", "Bad"}) {
		t.Fatalf("speakers=%d skipped=%v", len(doc.Speakers), skipped)
	}
}

func TestBackupRestoreRowsMustNotShareATarget(t *testing.T) {
	doc := backupFile{Speakers: []backupSpeaker{{Name: "A"}, {Name: "B"}}}
	if err := validateRestoreRows([]restoreRow{{Index: 0, Host: "192.0.2.10"}, {Index: 1, Host: "192.0.2.10"}}, doc); err == nil {
		t.Error("two backed-up speakers onto one speaker was accepted")
	}
	if err := validateRestoreRows([]restoreRow{{Index: 0, Host: "192.0.2.10"}, {Index: 1, Host: ""}}, doc); err != nil {
		t.Errorf("a row left out must not count: %v", err)
	}
	if err := validateRestoreRows([]restoreRow{{Index: 5, Host: "192.0.2.10"}}, doc); err == nil {
		t.Error("an index outside the backup was accepted")
	}
}

func TestBackupRestoreReportsOfflineTarget(t *testing.T) {
	doc := backupFile{Speakers: []backupSpeaker{{Name: "Küche", DeviceID: idKitchen, Presets: testPresets()}}}
	boxes := household()
	boxes[0].Offline = true
	h := &restoreHarness{speakers: map[string]*fakeSpeaker{}}
	res := restoreBackup(doc, []restoreRow{{Index: 0, Host: "192.0.2.10", Presets: true}}, boxes, h.deps())
	if len(res) != 1 || res[0].Error != "offline" || len(h.written) != 0 {
		t.Fatalf("result = %+v written=%v", res, h.written)
	}
}

func TestBackupSettingsFromANewerSchemaAreNotApplied(t *testing.T) {
	v := 30
	s := &speakerSettings{Schema: speakerSettingsSchema + 1, StartVolume: &v}
	tgt := targetSpeaker("X")
	got := applySpeakerSettings(tgt, s, settingsTransfer{Target: household()[0]})
	if len(got) != 1 || got[0].Reason != reasonNewerSchema || len(tgt.writes) != 0 {
		t.Fatalf("outcome = %+v writes=%v", got, tgt.writes)
	}
}

func TestBackupSettingFailureIsReportedAndTheRestGoesOn(t *testing.T) {
	v, w := 30, 70
	s := &speakerSettings{Schema: 1, StartVolume: &v, MaxVolume: &w}
	tgt := targetSpeaker("X")
	tgt.fail = map[string]error{"/api/box/max-volume": errors.New("status 500: disk full\nmore")}
	got := applySpeakerSettings(tgt, s, settingsTransfer{Target: household()[0]})
	oc := map[string]settingOutcome{}
	for _, o := range got {
		oc[o.Key] = o
	}
	if oc[setMaxVolume].Status != settingFailed || oc[setMaxVolume].Detail != "status 500: disk full" {
		t.Errorf("max volume = %+v, want failed with the first line", oc[setMaxVolume])
	}
	if oc[setStartVolume].Status != settingApplied {
		t.Errorf("start volume = %+v, want applied after the failure", oc[setStartVolume])
	}
}

func TestTransferName(t *testing.T) {
	cases := []struct{ name, src, dst, want string }{
		{"Küche EE01", idKitchen, idNew, "Küche EE09"},
		{"Küche ee01", idKitchen, idNew, "Küche EE09"},
		{"Küche", idKitchen, idNew, "Küche"},
		{"Küche EE01", idKitchen, idKitchen, "Küche EE01"},
		{"  Küche  ", "", idNew, "Küche"},
	}
	for _, c := range cases {
		if got := transferName(c.name, c.src, c.dst); got != c.want {
			t.Errorf("transferName(%q, %s, %s) = %q, want %q", c.name, c.src, c.dst, got, c.want)
		}
	}
}

// The App's speaker I/O goes to the agent's real paths, with the JSON body
// and the status check every other settings call has.
func TestAppSettingsIOSpeaksToTheAgent(t *testing.T) {
	var gotMethod, gotPath, gotBody string
	srv := newSettingsAgent(t, func(method, path, body string) (int, string) {
		gotMethod, gotPath, gotBody = method, path, body
		if path == "/api/box/start-volume" && method == http.MethodGet {
			return 200, `{"supported":true,"volume":12}`
		}
		if path == "/api/box/max-volume" {
			return 400, "volume out of range"
		}
		return 200, `{"ok":true}`
	})
	a := newTestApp()
	x := appSettingsIO{a: a, host: "127.0.0.1", port: srv}
	var st struct {
		Volume int `json:"volume"`
	}
	if err := x.getJSON("/api/box/start-volume", &st); err != nil || st.Volume != 12 {
		t.Fatalf("getJSON = %v, %+v", err, st)
	}
	if _, err := x.send(http.MethodPost, "/api/box/start-volume", map[string]int{"volume": 30}); err != nil {
		t.Fatal(err)
	}
	if gotMethod != http.MethodPost || gotPath != "/api/box/start-volume" || gotBody != `{"volume":30}` {
		t.Errorf("request = %s %s %s", gotMethod, gotPath, gotBody)
	}
	if _, err := x.send(http.MethodPut, "/api/alarms", json.RawMessage(`{"zone":"UTC","alarms":[]}`)); err != nil || gotBody != `{"zone":"UTC","alarms":[]}` {
		t.Errorf("raw document went out as %q (%v)", gotBody, err)
	}
	if _, err := x.send(http.MethodPost, "/api/box/max-volume", map[string]int{"volume": 300}); err == nil || !strings.Contains(err.Error(), "400") {
		t.Errorf("a refused write must be an error, got %v", err)
	}
}

// newSettingsAgent starts a fake agent and returns its port.
func newSettingsAgent(t *testing.T, h func(method, path, body string) (int, string)) int {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		code, body := h(r.Method, r.URL.Path, string(b))
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return listenPort(t, srv)
}

// The card tells the user to keep the file private when webhook addresses are
// in it, so ExportBackup reports how many speakers' webhooks went in.
func TestBackupWebhookSpeakers(t *testing.T) {
	withHooks := fullSpeaker()
	noHooks := fullSpeaker()
	noHooks.gets["/api/webhooks"] = `{"thumb":{"enabled":false}}`
	blob := exportWith(t, household(), map[string]*fakeSpeaker{"192.0.2.10": withHooks, "192.0.2.11": noHooks})
	doc, err := parseBackup(blob)
	if err != nil {
		t.Fatal(err)
	}
	if n := backupWebhookSpeakers(doc); n != 1 {
		t.Errorf("webhook speakers = %d, want 1", n)
	}
	if n := backupWebhookSpeakers(backupFile{Speakers: []backupSpeaker{{Name: "old, no settings"}}}); n != 0 {
		t.Errorf("an old-format speaker counted as having webhooks: %d", n)
	}
}
