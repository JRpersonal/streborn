package main

// Per-speaker settings in the backup file (2026-12-12): next to the preset
// keys, the backup now keeps every setting STR can read back from a speaker
// and write again through the same endpoints the app's own settings use, so a
// speaker can get its settings back, and a replacement speaker can take over
// the settings of the one it replaces.
//
// What is deliberately NOT in here, and must never be: Wi-Fi networks and
// passwords, music-service logins and tokens (Spotify, Deezer, Pandora,
// iHeart), the Bose account and device IDs beyond the speaker's own, pairing
// keys, TLS material, SSH access. Those are bound to one device or one
// person's account, and a backup file is something people copy around. The
// readers below take named fields out of each answer instead of storing
// answers whole, so a field an endpoint grows later cannot slip in unnoticed.
// Learned state (station volume offsets, the sleep timer that is counting
// down, the stereo-pair balance) is not a setting and is not kept either.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/speakername"
)

// speakerSettingsSchema versions the settings section on its own, inside a
// backup whose top-level version stays 1: the section is additive, so an
// older app still restores favorites and presets from a newer file and only
// ignores what it does not know. A section with a higher schema than this
// build knows is not applied (backupSettingsUsable).
const speakerSettingsSchema = 1

// rangedValue is a value with the bounds the speaker reported for it, kept so
// a restore onto another model can tell a value the target cannot take.
type rangedValue struct {
	Value int `json:"value"`
	Min   int `json:"min"`
	Max   int `json:"max"`
}

type standbyClockValue struct {
	Enabled       bool   `json:"enabled"`
	Timezone      string `json:"timezone,omitempty"`
	OffsetMinutes int    `json:"offsetMinutes,omitempty"`
	Format24      bool   `json:"format24"`
	Brightness    *int   `json:"brightness,omitempty"`
}

type displayTrackValue struct {
	Enabled bool   `json:"enabled"`
	Mode    string `json:"mode,omitempty"`
	Brief   *bool  `json:"brief,omitempty"`
}

type mediaServerValue struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

type groupMemberValue struct {
	DeviceID string `json:"deviceId"`
	Name     string `json:"name,omitempty"`
}

// permanentGroupValue is the permanent group this speaker leads, as
// information first: it is only defined again when every member still exists.
type permanentGroupValue struct {
	Members []groupMemberValue `json:"members"`
}

// speakerSettings is one speaker's settings section. Every field is optional:
// absent means the speaker (or its agent version) did not report it, and the
// restore leaves that setting alone.
type speakerSettings struct {
	Schema          int                    `json:"schema"`
	Name            *string                `json:"name,omitempty"`
	Region          *string                `json:"region,omitempty"`
	Language        *int                   `json:"language,omitempty"`
	Bass            *rangedValue           `json:"bass,omitempty"`
	SpeakerLevels   map[string]rangedValue `json:"speakerLevels,omitempty"`
	MaxVolume       *int                   `json:"maxVolume,omitempty"`
	StartVolume     *int                   `json:"startVolume,omitempty"`
	StandbyClock    *standbyClockValue     `json:"standbyClock,omitempty"`
	ResumeOnPowerOn *bool                  `json:"resumeOnPowerOn,omitempty"`
	// FolderKeysFromTop: every folder or playlist key starts at track 1
	// (#2488).
	FolderKeysFromTop *bool                `json:"folderKeysFromTop,omitempty"`
	DisplayTrack      *displayTrackValue   `json:"displayTrack,omitempty"`
	DisplayClock      *bool                `json:"displayClock,omitempty"`
	DisplayMessages   *bool                `json:"displayMessages,omitempty"`
	DisplaySplash     *bool                `json:"displaySplash,omitempty"`
	DisplayNotices    *bool                `json:"displayNotices,omitempty"`
	BatteryWarnTone   *bool                `json:"batteryWarnTone,omitempty"`
	SpotifyQuality    *int                 `json:"spotifyQuality,omitempty"`
	USServices        *bool                `json:"usServicesOptIn,omitempty"`
	TitleSwap         []string             `json:"titleSwap,omitempty"`
	MediaServers      []mediaServerValue   `json:"mediaServers,omitempty"`
	Webhooks          json.RawMessage      `json:"webhooks,omitempty"`
	GroupKeys         json.RawMessage      `json:"groupKeys,omitempty"`
	KeyActions        json.RawMessage      `json:"keyActions,omitempty"`
	Alarms            json.RawMessage      `json:"alarms,omitempty"`
	PermanentGroup    *permanentGroupValue `json:"permanentGroup,omitempty"`
	AirplayOpt        *bool                `json:"airplayOpt,omitempty"`
}

// Setting keys, shared with the frontend (backup.setting.<key> labels). The
// order is the restore order: the keys first (alarms need them), the volume
// ceiling before the start volume, documents after the scalars, and the
// AirPlay switch last because it restarts the speaker.
const (
	setName              = "name"
	setRegion            = "region"
	setLanguage          = "language"
	setBass              = "bass"
	setSpeakerLevels     = "speakerLevels"
	setMaxVolume         = "maxVolume"
	setStartVolume       = "startVolume"
	setStandbyClock      = "standbyClock"
	setResumeOnPowerOn   = "resumeOnPowerOn"
	setFolderKeysFromTop = "folderKeysFromTop"
	setDisplayTrack      = "displayTrack"
	setDisplayClock      = "displayClock"
	setDisplayMessages   = "displayMessages"
	setDisplaySplash     = "displaySplash"
	setDisplayNotices    = "displayNotices"
	setBatteryWarnTone   = "batteryWarnTone"
	setSpotifyQuality    = "spotifyQuality"
	setUSServices        = "usServices"
	setTitleSwap         = "titleSwap"
	setMediaServers      = "mediaServers"
	setWebhooks          = "webhooks"
	setGroupKeys         = "groupKeys"
	setKeyActions        = "keyActions"
	setAlarms            = "alarms"
	setPermanentGroup    = "permanentGroup"
	setAirplayOpt        = "airplayOpt"
)

// Skip reasons, shared with the frontend (backup.reason.<code>).
const (
	reasonUnsupported     = "unsupported"     // the target speaker does not have this setting
	reasonOutOfRange      = "outOfRange"      // the target cannot take the backed-up value
	reasonMissingSpeakers = "missingSpeakers" // a speaker the setting names is not in the household
	reasonOtherGroup      = "otherGroup"      // the target already leads a different permanent group
	reasonNewerSchema     = "newerSchema"     // written by a newer STR, not understood here
)

// keys lists the settings present in s, in restore order.
func (s *speakerSettings) keys() []string {
	if s == nil {
		return nil
	}
	var out []string
	add := func(present bool, k string) {
		if present {
			out = append(out, k)
		}
	}
	add(s.Name != nil, setName)
	add(s.Region != nil, setRegion)
	add(s.Language != nil, setLanguage)
	add(s.Bass != nil, setBass)
	add(len(s.SpeakerLevels) > 0, setSpeakerLevels)
	add(s.MaxVolume != nil, setMaxVolume)
	add(s.StartVolume != nil, setStartVolume)
	add(s.StandbyClock != nil, setStandbyClock)
	add(s.ResumeOnPowerOn != nil, setResumeOnPowerOn)
	add(s.FolderKeysFromTop != nil, setFolderKeysFromTop)
	add(s.DisplayTrack != nil, setDisplayTrack)
	add(s.DisplayClock != nil, setDisplayClock)
	add(s.DisplayMessages != nil, setDisplayMessages)
	add(s.DisplaySplash != nil, setDisplaySplash)
	add(s.DisplayNotices != nil, setDisplayNotices)
	add(s.BatteryWarnTone != nil, setBatteryWarnTone)
	add(s.SpotifyQuality != nil, setSpotifyQuality)
	add(s.USServices != nil, setUSServices)
	add(len(s.TitleSwap) > 0, setTitleSwap)
	add(len(s.MediaServers) > 0, setMediaServers)
	add(len(s.Webhooks) > 0, setWebhooks)
	add(len(s.GroupKeys) > 0, setGroupKeys)
	add(len(s.KeyActions) > 0, setKeyActions)
	add(len(s.Alarms) > 0, setAlarms)
	add(s.PermanentGroup != nil, setPermanentGroup)
	add(s.AirplayOpt != nil, setAirplayOpt)
	return out
}

// backupSettingsUsable says whether this build can apply a settings section.
func backupSettingsUsable(s *speakerSettings) bool {
	return s != nil && s.Schema >= 1 && s.Schema <= speakerSettingsSchema
}

// settingsIO is the speaker I/O the settings reader and the restore need:
// the agent's JSON endpoints, the speaker's own :8090 API (the language has
// no agent write), and the permanent-group definition, which goes through the
// app's FormZone. Behind an interface so the whole read/restore logic is
// tested against a fake speaker.
type settingsIO interface {
	// getJSON GETs an agent path and decodes a 200 answer into out.
	getJSON(path string, out any) error
	// send writes body (JSON, or raw when it is a json.RawMessage) to an
	// agent path and returns the answer body; status >= 400 is an error.
	send(method, path string, body any) ([]byte, error)
	// bosePost POSTs XML to the speaker's own :8090 API.
	bosePost(path, xml string) error
	// definePermanentGroup stores a permanent group on the speaker without
	// forming it (no wake, no playback).
	definePermanentGroup(spec ZoneSpec) error
}

// appSettingsIO is the real settingsIO: one speaker, through boxDo.
type appSettingsIO struct {
	a    *App
	host string
	port int
}

func (x appSettingsIO) getJSON(path string, out any) error {
	timeout := settingsReadTimeout(path)
	resp, err := x.a.boxDoTimeout(x.host, x.port, http.MethodGet, path, "", "", timeout)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return readHTTPError(resp)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// settingsReadTimeout gives the media-server list its own budget: the
// firmware answers it from a discovery cache a just-woken speaker is slow to
// fill. 0 is the shared default.
func settingsReadTimeout(path string) time.Duration {
	if path == "/api/box/mediaservers" {
		return mediaServerCallTimeout
	}
	return 0
}

func (x appSettingsIO) send(method, path string, body any) ([]byte, error) {
	var payload string
	switch b := body.(type) {
	case json.RawMessage:
		payload = string(b)
	case nil:
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			return nil, err
		}
		payload = string(raw)
	}
	timeout := settingsReadTimeout(path)
	resp, err := x.a.boxDoTimeout(x.host, x.port, method, path, "application/json", payload, timeout)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, readHTTPError(resp)
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	return b, nil
}

func (x appSettingsIO) bosePost(path, xml string) error { return x.a.bosePostXML(x.host, path, xml) }

func (x appSettingsIO) definePermanentGroup(spec ZoneSpec) error {
	_, err := x.a.FormZone(x.host, x.port, spec)
	return err
}

// readSpeakerSettings collects one speaker's settings. Every read is on its
// own: a speaker or an agent version without an endpoint simply contributes
// nothing for it. self is the speaker as discovery knows it (its device ID
// decides which group it leads), household names the other speakers.
func readSpeakerSettings(sio settingsIO, self BoxInfo, household []BoxInfo) *speakerSettings {
	s := &speakerSettings{Schema: speakerSettingsSchema}

	var bs struct {
		Info struct {
			Name string `json:"name"`
		} `json:"info"`
		Bass struct {
			Target int  `json:"target"`
			Min    int  `json:"min"`
			Max    int  `json:"max"`
			Avail  bool `json:"available"`
		} `json:"bass"`
	}
	if sio.getJSON("/api/box/settings", &bs) == nil {
		if n := strings.TrimSpace(bs.Info.Name); n != "" {
			s.Name = &n
		}
		if bs.Bass.Avail {
			s.Bass = &rangedValue{Value: bs.Bass.Target, Min: bs.Bass.Min, Max: bs.Bass.Max}
		}
	}

	var region struct {
		Country string `json:"country"`
	}
	if sio.getJSON("/api/region", &region) == nil && len(strings.TrimSpace(region.Country)) == 2 {
		cc := strings.ToUpper(strings.TrimSpace(region.Country))
		s.Region = &cc
	}

	var lang struct {
		SysLanguage int `json:"sysLanguage"`
	}
	if sio.getJSON("/api/box/language", &lang) == nil && lang.SysLanguage > 0 {
		v := lang.SysLanguage
		s.Language = &v
	}

	var levels map[string]any
	if sio.getJSON("/api/box/levels", &levels) == nil && levels["supported"] == true {
		for _, k := range []string{"frontCenter", "rearSurrounds"} {
			m, _ := levels[k].(map[string]any)
			if m == nil || m["available"] != true {
				continue
			}
			if s.SpeakerLevels == nil {
				s.SpeakerLevels = map[string]rangedValue{}
			}
			s.SpeakerLevels[k] = rangedValue{Value: jsonInt(m["value"]), Min: jsonInt(m["min"]), Max: jsonInt(m["max"])}
		}
	}

	var vol struct {
		Supported bool `json:"supported"`
		Volume    int  `json:"volume"`
	}
	if sio.getJSON("/api/box/max-volume", &vol) == nil && vol.Supported {
		v := vol.Volume
		s.MaxVolume = &v
	}
	vol.Supported, vol.Volume = false, 0
	if sio.getJSON("/api/box/start-volume", &vol) == nil && vol.Supported {
		v := vol.Volume
		s.StartVolume = &v
	}

	var clock struct {
		Supported bool               `json:"supported"`
		HasClock  *bool              `json:"hasClock"`
		Stored    *standbyClockValue `json:"stored"`
		Firmware  *standbyClockValue `json:"firmware"`
	}
	if sio.getJSON("/api/box/standby-clock", &clock) == nil && clock.Supported && (clock.HasClock == nil || *clock.HasClock) {
		switch {
		case clock.Stored != nil:
			s.StandbyClock = clock.Stored
		case clock.Firmware != nil:
			s.StandbyClock = clock.Firmware
		}
	}

	s.ResumeOnPowerOn = readSupportedBool(sio, "/api/box/resume-on-power-on", "supported", "enabled")
	s.FolderKeysFromTop = readSupportedBool(sio, "/api/box/folder-keys-from-top", "supported", "enabled")

	var dt struct {
		Supported bool   `json:"supported"`
		Enabled   bool   `json:"enabled"`
		Mode      string `json:"mode"`
		Brief     *bool  `json:"brief"`
	}
	if sio.getJSON("/api/box/display-track", &dt) == nil && dt.Supported {
		s.DisplayTrack = &displayTrackValue{Enabled: dt.Enabled, Mode: dt.Mode, Brief: dt.Brief}
	}
	s.DisplayClock = readSupportedBool(sio, "/api/box/display-clock", "supported", "enabled")
	s.DisplayMessages = readSupportedBool(sio, "/api/box/display-messages", "hasDisplay", "enabled")
	s.DisplaySplash = readSupportedBool(sio, "/api/box/display-splash", "supported", "enabled")
	s.DisplayNotices = readSupportedBool(sio, "/api/box/display-notices", "supported", "enabled")
	s.BatteryWarnTone = readSupportedBool(sio, "/api/box/battery", "supported", "warnTone")
	s.AirplayOpt = readSupportedBool(sio, "/api/box/airplay-opt", "supported", "enabled")

	var q struct {
		OK      bool `json:"ok"`
		Bitrate int  `json:"bitrate"`
		Choice  *int `json:"choice"`
	}
	if sio.getJSON("/spotify/quality", &q) == nil {
		switch {
		case q.Choice != nil:
			v := *q.Choice
			s.SpotifyQuality = &v
		case q.Bitrate > 0:
			v := q.Bitrate
			s.SpotifyQuality = &v
		}
	}

	var us struct {
		StandIn *struct {
			OptIn bool `json:"optIn"`
		} `json:"standIn"`
	}
	if sio.getJSON("/api/us-services", &us) == nil && us.StandIn != nil {
		v := us.StandIn.OptIn
		s.USServices = &v
	}

	var swap struct {
		Stations []string `json:"stations"`
	}
	if sio.getJSON("/api/stream/title-swap", &swap) == nil && len(swap.Stations) > 0 {
		s.TitleSwap = append([]string(nil), swap.Stations...)
	}

	var ms struct {
		Servers []struct {
			ID           string `json:"id"`
			FriendlyName string `json:"friendlyName"`
			Enabled      bool   `json:"enabled"`
		} `json:"servers"`
	}
	if sio.getJSON("/api/box/mediaservers", &ms) == nil {
		for _, srv := range ms.Servers {
			if srv.Enabled && strings.TrimSpace(srv.ID) != "" {
				s.MediaServers = append(s.MediaServers, mediaServerValue{ID: srv.ID, Name: srv.FriendlyName})
			}
		}
	}

	s.Webhooks = readWebhooksDoc(sio)
	s.GroupKeys = readGroupKeysDoc(sio)
	s.KeyActions = readKeyActionsDoc(sio)
	s.Alarms = readAlarmsDoc(sio)
	s.PermanentGroup = readPermanentGroup(sio, self, household)
	return s
}

// readSupportedBool reads {gate: bool, field: bool} answers, the shape most
// of the agent's switches share. nil when the gate is false or absent.
func readSupportedBool(sio settingsIO, path, gate, field string) *bool {
	var m map[string]any
	if sio.getJSON(path, &m) != nil || m[gate] != true {
		return nil
	}
	v, ok := m[field].(bool)
	if !ok {
		return nil
	}
	return &v
}

func jsonInt(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	}
	return 0
}

// readWebhooksDoc keeps the speaker's key actions to other devices (HTTP,
// UDP, Wake-on-LAN) when any is configured. The schema has no credential
// fields; what the user typed into a URL is theirs to back up.
func readWebhooksDoc(sio settingsIO) json.RawMessage {
	var doc struct {
		Thumb   map[string]any            `json:"thumb"`
		Buttons map[string]map[string]any `json:"buttons"`
	}
	if sio.getJSON("/api/webhooks", &doc) != nil {
		return nil
	}
	configured := func(a map[string]any) bool {
		for _, k := range []string{"url", "host", "mac"} {
			if s, _ := a[k].(string); strings.TrimSpace(s) != "" {
				return true
			}
		}
		return false
	}
	if !configured(doc.Thumb) && len(doc.Buttons) == 0 {
		return nil
	}
	raw, _ := json.Marshal(doc)
	return raw
}

func readGroupKeysDoc(sio settingsIO) json.RawMessage {
	var doc struct {
		Templates []json.RawMessage `json:"templates"`
		Bindings  map[string]string `json:"bindings,omitempty"`
	}
	if sio.getJSON("/api/groupkeys", &doc) != nil || len(doc.Templates) == 0 {
		return nil
	}
	raw, _ := json.Marshal(doc)
	return raw
}

func readKeyActionsDoc(sio settingsIO) json.RawMessage {
	var doc struct {
		Keys map[string]string `json:"keys"`
	}
	if sio.getJSON("/api/keyactions", &doc) != nil || len(doc.Keys) == 0 {
		return nil
	}
	raw, _ := json.Marshal(doc)
	return raw
}

// readAlarmsDoc keeps the alarm document without the agent's view extras
// (revision, ring state, next fire): only what a PUT takes back.
func readAlarmsDoc(sio settingsIO) json.RawMessage {
	var doc struct {
		Zone      string            `json:"zone"`
		Alarms    []json.RawMessage `json:"alarms"`
		SkipDates []string          `json:"skipDates"`
	}
	if sio.getJSON("/api/alarms", &doc) != nil || (len(doc.Alarms) == 0 && len(doc.SkipDates) == 0) {
		return nil
	}
	if doc.Alarms == nil {
		doc.Alarms = []json.RawMessage{}
	}
	if doc.SkipDates == nil {
		doc.SkipDates = []string{}
	}
	raw, _ := json.Marshal(doc)
	return raw
}

// readPermanentGroup records the permanent group this speaker leads: the live
// members when it leads the live group, the remembered ones otherwise.
func readPermanentGroup(sio settingsIO, self BoxInfo, household []BoxInfo) *permanentGroupValue {
	var z struct {
		Master    string `json:"master"`
		Permanent bool   `json:"permanent"`
		Members   []struct {
			DeviceID string `json:"deviceID"`
		} `json:"members"`
		Remembered []struct {
			DeviceID string `json:"deviceID"`
			Name     string `json:"name"`
		} `json:"remembered"`
	}
	if sio.getJSON("/api/box/zone", &z) != nil || !z.Permanent || self.DeviceID == "" {
		return nil
	}
	var out permanentGroupValue
	add := func(id, name string) {
		id = strings.TrimSpace(id)
		if id == "" || strings.EqualFold(id, self.DeviceID) {
			return
		}
		if name == "" {
			if b := boxByDeviceID(household, id); b != nil {
				name = boxLabel(*b)
			}
		}
		out.Members = append(out.Members, groupMemberValue{DeviceID: id, Name: name})
	}
	switch {
	case len(z.Members) > 0 && strings.EqualFold(z.Master, self.DeviceID):
		for _, m := range z.Members {
			add(m.DeviceID, "")
		}
	case len(z.Members) == 0:
		for _, m := range z.Remembered {
			add(m.DeviceID, m.Name)
		}
	}
	if len(out.Members) == 0 {
		return nil
	}
	return &out
}

func boxByDeviceID(boxes []BoxInfo, id string) *BoxInfo {
	if id == "" {
		return nil
	}
	for i := range boxes {
		if strings.EqualFold(boxes[i].DeviceID, id) {
			return &boxes[i]
		}
	}
	return nil
}

func boxLabel(b BoxInfo) string {
	if b.FriendlyName != "" {
		return b.FriendlyName
	}
	return b.Name
}

// settingOutcome is one setting's line in the restore result.
type settingOutcome struct {
	Key    string `json:"key"`
	Status string `json:"status"` // applied | unchanged | skipped | failed
	Reason string `json:"reason,omitempty"`
	Detail string `json:"detail,omitempty"`
}

const (
	settingApplied   = "applied"
	settingUnchanged = "unchanged"
	settingSkipped   = "skipped"
	settingFailed    = "failed"
)

// settingsTransfer says how a restore relates source and target.
type settingsTransfer struct {
	// Source is the backed-up speaker, Target the speaker written to.
	SourceID string
	Target   BoxInfo
	// Household is every speaker known now, for the settings that name other
	// speakers (group keys, the permanent group).
	Household []BoxInfo
	// WithName writes the backed-up name too.
	WithName bool
}

// applySpeakerSettings writes a backed-up settings section onto one speaker
// and reports every setting's outcome. Each setting checks the target first,
// so a setting the target model does not have is skipped and named instead
// of failing (a SoundTouch 10 has no surround levels, only a Portable has a
// battery chime, the bass ranges differ between models).
func applySpeakerSettings(sio settingsIO, s *speakerSettings, tr settingsTransfer) []settingOutcome {
	if s == nil {
		return nil
	}
	if !backupSettingsUsable(s) {
		return []settingOutcome{{Key: "settings", Status: settingSkipped, Reason: reasonNewerSchema}}
	}
	var out []settingOutcome
	done := func(key string, err error) {
		if err != nil {
			out = append(out, settingOutcome{Key: key, Status: settingFailed, Detail: settingErrLine(err)})
			return
		}
		out = append(out, settingOutcome{Key: key, Status: settingApplied})
	}
	skip := func(key, reason, detail string) {
		out = append(out, settingOutcome{Key: key, Status: settingSkipped, Reason: reason, Detail: detail})
	}
	same := func(key string) { out = append(out, settingOutcome{Key: key, Status: settingUnchanged}) }

	// One read of the target's basics serves the name and the bass.
	var cur struct {
		Info struct {
			Name string `json:"name"`
		} `json:"info"`
		Bass struct {
			Min   int  `json:"min"`
			Max   int  `json:"max"`
			Avail bool `json:"available"`
		} `json:"bass"`
	}
	curErr := sio.getJSON("/api/box/settings", &cur)

	if s.Name != nil && tr.WithName {
		name := speakername.Sanitise(transferName(*s.Name, tr.SourceID, tr.Target.DeviceID))
		switch {
		case curErr == nil && cur.Info.Name == name:
			same(setName)
		default:
			_, err := sio.send(http.MethodPut, "/api/box/name", map[string]string{"name": name})
			done(setName, err)
		}
	}

	if s.Region != nil {
		_, err := sio.send(http.MethodPut, "/api/region", map[string]string{"country": *s.Region})
		done(setRegion, err)
	}

	if s.Language != nil {
		var lang struct {
			SysLanguage int `json:"sysLanguage"`
		}
		switch {
		case sio.getJSON("/api/box/language", &lang) != nil || lang.SysLanguage <= 0:
			skip(setLanguage, reasonUnsupported, "")
		case lang.SysLanguage == *s.Language:
			same(setLanguage)
		default:
			done(setLanguage, sio.bosePost("/language", fmt.Sprintf(`<sysLanguage>%d</sysLanguage>`, *s.Language)))
		}
	}

	if s.Bass != nil {
		v := s.Bass.Value
		switch {
		case curErr != nil || !cur.Bass.Avail:
			skip(setBass, reasonUnsupported, "")
		case v < cur.Bass.Min || v > cur.Bass.Max:
			skip(setBass, reasonOutOfRange, fmt.Sprintf("%d (%d..%d)", v, cur.Bass.Min, cur.Bass.Max))
		default:
			_, err := sio.send(http.MethodPut, "/api/box/bass", map[string]int{"value": v})
			done(setBass, err)
		}
	}

	if len(s.SpeakerLevels) > 0 {
		applyLevels(sio, s.SpeakerLevels, done, skip)
	}

	applyVolume := func(key, path string, v *int) {
		if v == nil {
			return
		}
		var st struct {
			Supported bool `json:"supported"`
		}
		if sio.getJSON(path, &st) != nil || !st.Supported {
			skip(key, reasonUnsupported, "")
			return
		}
		_, err := sio.send(http.MethodPost, path, map[string]int{"volume": *v})
		done(key, err)
	}
	applyVolume(setMaxVolume, "/api/box/max-volume", s.MaxVolume)
	applyVolume(setStartVolume, "/api/box/start-volume", s.StartVolume)

	if c := s.StandbyClock; c != nil {
		var st struct {
			Supported           bool  `json:"supported"`
			BrightnessSupported bool  `json:"brightnessSupported"`
			HasClock            *bool `json:"hasClock"`
		}
		if sio.getJSON("/api/box/standby-clock", &st) != nil || !st.Supported || (st.HasClock != nil && !*st.HasClock) {
			skip(setStandbyClock, reasonUnsupported, "")
		} else {
			body := map[string]any{"enabled": c.Enabled, "timezone": c.Timezone, "offsetMinutes": c.OffsetMinutes, "format24": c.Format24}
			if c.Timezone != "" {
				body["offsetMinutes"] = 0
			}
			if c.Brightness != nil && st.BrightnessSupported {
				body["brightness"] = *c.Brightness
			}
			_, err := sio.send(http.MethodPost, "/api/box/standby-clock", body)
			done(setStandbyClock, err)
		}
	}

	applySwitch := func(key, path, gate, field string, v *bool) {
		if v == nil {
			return
		}
		if readSupportedBool(sio, path, gate, field) == nil {
			skip(key, reasonUnsupported, "")
			return
		}
		_, err := sio.send(http.MethodPost, path, map[string]bool{field: *v})
		done(key, err)
	}
	applySwitch(setResumeOnPowerOn, "/api/box/resume-on-power-on", "supported", "enabled", s.ResumeOnPowerOn)
	applySwitch(setFolderKeysFromTop, "/api/box/folder-keys-from-top", "supported", "enabled", s.FolderKeysFromTop)

	if d := s.DisplayTrack; d != nil {
		var st map[string]any
		if sio.getJSON("/api/box/display-track", &st) != nil || st["supported"] != true {
			skip(setDisplayTrack, reasonUnsupported, "")
		} else {
			mode := d.Mode
			if mode == "" {
				mode = "both"
			}
			_, err := sio.send(http.MethodPost, "/api/box/display-track", map[string]any{"enabled": d.Enabled, "mode": mode})
			if err == nil && d.Brief != nil {
				// Only an agent that reports the choice takes it.
				if _, has := st["brief"]; has {
					_, err = sio.send(http.MethodPost, "/api/box/display-track", map[string]any{"brief": *d.Brief})
				}
			}
			done(setDisplayTrack, err)
		}
	}
	applySwitch(setDisplayClock, "/api/box/display-clock", "supported", "enabled", s.DisplayClock)
	applySwitch(setDisplayMessages, "/api/box/display-messages", "hasDisplay", "enabled", s.DisplayMessages)
	applySwitch(setDisplaySplash, "/api/box/display-splash", "supported", "enabled", s.DisplaySplash)
	applySwitch(setDisplayNotices, "/api/box/display-notices", "supported", "enabled", s.DisplayNotices)
	applySwitch(setBatteryWarnTone, "/api/box/battery", "supported", "warnTone", s.BatteryWarnTone)

	if s.SpotifyQuality != nil {
		var q struct {
			Choice *int `json:"choice"`
		}
		switch {
		case sio.getJSON("/spotify/quality", &q) != nil:
			skip(setSpotifyQuality, reasonUnsupported, "")
		case *s.SpotifyQuality == 0 && q.Choice == nil:
			// "Automatic" needs an agent that knows it.
			skip(setSpotifyQuality, reasonUnsupported, "")
		default:
			raw, err := sio.send(http.MethodPost, "/spotify/quality", map[string]int{"bitrate": *s.SpotifyQuality})
			if err == nil {
				var ans struct {
					OK     bool   `json:"ok"`
					Reason string `json:"reason"`
				}
				if json.Unmarshal(raw, &ans) == nil && !ans.OK && ans.Reason != "" {
					err = fmt.Errorf("%s", ans.Reason)
				}
			}
			done(setSpotifyQuality, err)
		}
	}

	if s.USServices != nil {
		var us struct {
			StandIn *struct {
				OptIn bool `json:"optIn"`
			} `json:"standIn"`
		}
		switch {
		case sio.getJSON("/api/us-services", &us) != nil || us.StandIn == nil:
			skip(setUSServices, reasonUnsupported, "")
		case us.StandIn.OptIn == *s.USServices:
			same(setUSServices)
		default:
			_, err := sio.send(http.MethodPost, "/api/us-services", map[string]bool{"enabled": *s.USServices})
			done(setUSServices, err)
		}
	}

	if len(s.TitleSwap) > 0 {
		var swap struct {
			Stations []string `json:"stations"`
		}
		if sio.getJSON("/api/stream/title-swap", &swap) != nil {
			skip(setTitleSwap, reasonUnsupported, "")
		} else {
			have := map[string]bool{}
			for _, st := range swap.Stations {
				have[st] = true
			}
			var err error
			wrote := 0
			for _, st := range s.TitleSwap {
				if have[st] {
					continue
				}
				if _, e := sio.send(http.MethodPost, "/api/stream/title-swap", map[string]any{"station": st, "swap": true}); e != nil {
					err = e
					continue
				}
				wrote++
			}
			if err == nil && wrote == 0 {
				same(setTitleSwap)
			} else {
				done(setTitleSwap, err)
			}
		}
	}

	if len(s.MediaServers) > 0 {
		var ms struct {
			Servers []struct {
				ID      string `json:"id"`
				Enabled bool   `json:"enabled"`
			} `json:"servers"`
		}
		if sio.getJSON("/api/box/mediaservers", &ms) != nil {
			skip(setMediaServers, reasonUnsupported, "")
		} else {
			on := map[string]bool{}
			for _, srv := range ms.Servers {
				if srv.Enabled {
					on[srv.ID] = true
				}
			}
			var err error
			wrote := 0
			for _, srv := range s.MediaServers {
				if on[srv.ID] {
					continue
				}
				if _, e := sio.send(http.MethodPost, "/api/box/mediaservers", map[string]string{"id": srv.ID, "name": srv.Name}); e != nil {
					err = e
					continue
				}
				wrote++
			}
			if err == nil && wrote == 0 {
				same(setMediaServers)
			} else {
				done(setMediaServers, err)
			}
		}
	}

	applyDoc := func(key, path string, doc json.RawMessage) {
		if len(doc) == 0 {
			return
		}
		var probe map[string]any
		if sio.getJSON(path, &probe) != nil {
			skip(key, reasonUnsupported, "")
			return
		}
		_, err := sio.send(http.MethodPut, path, doc)
		done(key, err)
	}
	applyDoc(setWebhooks, "/api/webhooks", s.Webhooks)

	// Group keys before the key actions: a thumbs key carries a group or the
	// sleep timer, and the backup came from a speaker where both agreed.
	if len(s.GroupKeys) > 0 {
		doc, missing, err := remapGroupKeys(s.GroupKeys, tr)
		switch {
		case err != nil:
			done(setGroupKeys, err)
		case len(missing) > 0:
			skip(setGroupKeys, reasonMissingSpeakers, strings.Join(missing, ", "))
		default:
			applyDoc(setGroupKeys, "/api/groupkeys", doc)
		}
	}
	applyDoc(setKeyActions, "/api/keyactions", s.KeyActions)
	applyDoc(setAlarms, "/api/alarms", s.Alarms)

	if g := s.PermanentGroup; g != nil {
		out = append(out, applyPermanentGroup(sio, g, tr))
	}

	// Last: the AirPlay switch restarts the speaker (or asks for a power
	// cycle), so only when it really differs, and after everything else.
	if s.AirplayOpt != nil {
		cur := readSupportedBool(sio, "/api/box/airplay-opt", "supported", "enabled")
		switch {
		case cur == nil:
			skip(setAirplayOpt, reasonUnsupported, "")
		case *cur == *s.AirplayOpt:
			same(setAirplayOpt)
		default:
			raw, err := sio.send(http.MethodPost, "/api/box/airplay-opt", map[string]bool{"enabled": *s.AirplayOpt})
			if err != nil {
				done(setAirplayOpt, err)
				break
			}
			o := settingOutcome{Key: setAirplayOpt, Status: settingApplied, Detail: "restart"}
			var ans map[string]any
			if json.Unmarshal(raw, &ans) == nil && ans["unplug"] == true {
				o.Detail = "unplug"
			}
			out = append(out, o)
		}
	}
	return out
}

func applyLevels(sio settingsIO, want map[string]rangedValue, done func(string, error), skip func(string, string, string)) {
	var cur map[string]any
	if sio.getJSON("/api/box/levels", &cur) != nil || cur["supported"] != true {
		skip(setSpeakerLevels, reasonUnsupported, "")
		return
	}
	names := make([]string, 0, len(want))
	for k := range want {
		names = append(names, k)
	}
	sort.Strings(names)
	var err error
	var outside []string
	wrote := 0
	for _, k := range names {
		m, _ := cur[k].(map[string]any)
		if m == nil || m["available"] != true {
			outside = append(outside, k)
			continue
		}
		v := want[k].Value
		if v < jsonInt(m["min"]) || v > jsonInt(m["max"]) {
			outside = append(outside, k)
			continue
		}
		if _, e := sio.send(http.MethodPut, "/api/box/levels", map[string]any{"level": k, "value": v}); e != nil {
			err = e
			continue
		}
		wrote++
	}
	switch {
	case err != nil:
		done(setSpeakerLevels, err)
	case wrote == 0:
		skip(setSpeakerLevels, reasonUnsupported, strings.Join(outside, ", "))
	default:
		done(setSpeakerLevels, nil)
	}
}

// remapGroupKeys points a group-key document at today's household: the
// backed-up speaker itself becomes the target (a transfer), every other
// member is looked up by device ID and gets its current address. A member
// that no longer exists makes the document unusable; its name is returned.
func remapGroupKeys(raw json.RawMessage, tr settingsTransfer) (json.RawMessage, []string, error) {
	var doc struct {
		Templates []struct {
			Name      string           `json:"name"`
			Master    ZoneMemberName   `json:"master"`
			Members   []ZoneMemberName `json:"members"`
			Permanent bool             `json:"permanent,omitempty"`
		} `json:"templates"`
		Bindings map[string]string `json:"bindings,omitempty"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, nil, fmt.Errorf("group keys in the backup are unreadable: %w", err)
	}
	var missing []string
	seen := map[string]bool{}
	fix := func(m *ZoneMemberName) {
		if tr.SourceID != "" && strings.EqualFold(m.DeviceID, tr.SourceID) {
			m.DeviceID, m.IP, m.Name = tr.Target.DeviceID, tr.Target.Host, boxLabel(tr.Target)
			return
		}
		b := boxByDeviceID(tr.Household, m.DeviceID)
		if b == nil {
			label := m.Name
			if label == "" {
				label = m.DeviceID
			}
			if !seen[label] {
				seen[label] = true
				missing = append(missing, label)
			}
			return
		}
		m.IP = b.Host
		if n := boxLabel(*b); n != "" {
			m.Name = n
		}
	}
	for i := range doc.Templates {
		fix(&doc.Templates[i].Master)
		for j := range doc.Templates[i].Members {
			fix(&doc.Templates[i].Members[j])
		}
	}
	out, err := json.Marshal(doc)
	return out, missing, err
}

// ZoneMemberName is a group-key member as the agent stores it.
type ZoneMemberName struct {
	DeviceID string `json:"deviceID"`
	IP       string `json:"ip,omitempty"`
	Name     string `json:"name,omitempty"`
}

// applyPermanentGroup defines the backed-up permanent group again with the
// target leading it, only when every member is still in the household and the
// target does not already lead another permanent group.
func applyPermanentGroup(sio settingsIO, g *permanentGroupValue, tr settingsTransfer) settingOutcome {
	var missing []string
	var slaves []ZoneMember
	want := map[string]bool{}
	for _, m := range g.Members {
		b := boxByDeviceID(tr.Household, m.DeviceID)
		if b == nil || strings.EqualFold(b.DeviceID, tr.Target.DeviceID) {
			if b == nil {
				label := m.Name
				if label == "" {
					label = m.DeviceID
				}
				missing = append(missing, label)
			}
			continue
		}
		want[strings.ToUpper(b.DeviceID)] = true
		slaves = append(slaves, ZoneMember{DeviceID: b.DeviceID, IP: b.Host})
	}
	if len(missing) > 0 {
		return settingOutcome{Key: setPermanentGroup, Status: settingSkipped, Reason: reasonMissingSpeakers, Detail: strings.Join(missing, ", ")}
	}
	if len(slaves) == 0 || tr.Target.DeviceID == "" {
		return settingOutcome{Key: setPermanentGroup, Status: settingSkipped, Reason: reasonMissingSpeakers}
	}
	var z struct {
		Master    string `json:"master"`
		Permanent bool   `json:"permanent"`
		Members   []struct {
			DeviceID string `json:"deviceID"`
		} `json:"members"`
		Remembered []struct {
			DeviceID string `json:"deviceID"`
		} `json:"remembered"`
	}
	if sio.getJSON("/api/box/zone", &z) == nil && z.Permanent {
		have := map[string]bool{}
		for _, m := range z.Members {
			if !strings.EqualFold(m.DeviceID, tr.Target.DeviceID) {
				have[strings.ToUpper(m.DeviceID)] = true
			}
		}
		if len(z.Members) == 0 {
			for _, m := range z.Remembered {
				have[strings.ToUpper(m.DeviceID)] = true
			}
		}
		if sameIDSet(have, want) {
			return settingOutcome{Key: setPermanentGroup, Status: settingUnchanged}
		}
		return settingOutcome{Key: setPermanentGroup, Status: settingSkipped, Reason: reasonOtherGroup}
	}
	spec := ZoneSpec{
		Master:     ZoneMember{DeviceID: tr.Target.DeviceID, IP: tr.Target.Host},
		Slaves:     slaves,
		Permanent:  true,
		DefineOnly: true,
	}
	if err := sio.definePermanentGroup(spec); err != nil {
		return settingOutcome{Key: setPermanentGroup, Status: settingFailed, Detail: settingErrLine(err)}
	}
	return settingOutcome{Key: setPermanentGroup, Status: settingApplied}
}

func sameIDSet(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

// transferName carries a name onto another speaker. A name that ends in the
// old speaker's four-character ID suffix (the app adds it when two speakers
// would share a name) gets the new speaker's suffix instead, so the copy does
// not claim to be the old device.
func transferName(name, sourceID, targetID string) string {
	name = strings.TrimSpace(name)
	if len(sourceID) < 4 || len(targetID) < 4 || strings.EqualFold(sourceID, targetID) {
		return name
	}
	oldSuffix := " " + strings.ToUpper(sourceID[len(sourceID)-4:])
	if strings.HasSuffix(strings.ToUpper(name), oldSuffix) {
		return name[:len(name)-len(oldSuffix)] + " " + strings.ToUpper(targetID[len(targetID)-4:])
	}
	return name
}

// settingErrLine keeps an error to one readable line for the result list.
func settingErrLine(err error) string {
	s := strings.TrimSpace(err.Error())
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 200 {
		s = s[:200] + "..."
	}
	return s
}
