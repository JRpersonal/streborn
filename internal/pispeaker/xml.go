package pispeaker

import (
	"fmt"
	"strings"
)

// xmlEscape escapes the five XML predefined entities. The app's status parser
// reads the now_playing document as XML-ish text with regexes too, but the
// boxapi XML decoder and any other client need well-formed XML, and station
// names do carry '&' (which speakername turns into '+' for the speaker name,
// not for stream metadata).
var xmlEscaper = strings.NewReplacer(
	"&", "&amp;",
	"<", "&lt;",
	">", "&gt;",
	`"`, "&quot;",
	"'", "&apos;",
)

func xmlEscape(s string) string { return xmlEscaper.Replace(s) }

// NowPlayingXML renders the speaker's now_playing document in the shape the
// Bose firmware uses (<nowPlaying deviceID source><ContentItem .../><track/>
// <artist/><album/><stationName/><art/><time total>pos</time><playStatus/>),
// which is what the desktop app, the phone page and GET /api/status all parse.
//
// A radio station is reported as <track> and <stationName> both carrying the
// station name, so whatever the client prefers to show is there. The elapsed
// time comes from the player when it can report one (mpv does; ffplay does
// not, and then the clock stays at 0).
func (s *Speaker) NowPlayingXML() string {
	snap := s.Snapshot()
	pos, dur, _ := s.Position()

	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" ?>`)
	dev := xmlEscape(snap.DeviceID)
	if snap.Track == nil || snap.Standby || snap.Source == SourceInvalid || snap.Source == SourceStandby {
		src := snap.Source
		if src == "" {
			src = SourceInvalid
		}
		fmt.Fprintf(&b, `<nowPlaying deviceID="%s" source="%s"><playStatus>%s</playStatus></nowPlaying>`,
			dev, xmlEscape(src), StopState)
		return b.String()
	}
	t := snap.Track
	art := t.Art
	fmt.Fprintf(&b, `<nowPlaying deviceID="%s" source="%s">`, dev, xmlEscape(snap.Source))
	fmt.Fprintf(&b, `<ContentItem source="%s" sourceAccount="UpnPUserName" location="%s" isPresetable="true"><itemName>%s</itemName><containerArt>%s</containerArt></ContentItem>`,
		xmlEscape(snap.Source), xmlEscape(t.URL), xmlEscape(t.Title), xmlEscape(art))
	fmt.Fprintf(&b, `<track>%s</track><artist>%s</artist><album>%s</album><stationName>%s</stationName>`,
		xmlEscape(t.Title), xmlEscape(t.Artist), xmlEscape(t.Album), xmlEscape(t.Title))
	if art != "" {
		fmt.Fprintf(&b, `<art artImageStatus="IMAGE_PRESENT">%s</art>`, xmlEscape(art))
	} else {
		b.WriteString(`<art artImageStatus="NO_IMAGE"></art>`)
	}
	fmt.Fprintf(&b, `<playStatus>%s</playStatus>`, xmlEscape(snap.PlayStatus))
	total := t.DurationSec
	if total <= 0 && dur > 0 {
		total = dur
	}
	if snap.PlayStatus == PlayState || snap.PlayStatus == PauseState {
		fmt.Fprintf(&b, `<time total="%d">%d</time>`, total, pos)
	} else {
		fmt.Fprintf(&b, `<time total="%d">0</time>`, total)
	}
	b.WriteString(`</nowPlaying>`)
	return b.String()
}

// InfoXML renders the Bose-style /info document the app reads from :8090 to
// enrich a discovered speaker (name, deviceID, model type). The Raspberry Pi
// speaker is not a Bose box, so the component list is one synthetic software
// component instead of the firmware's SCM/updater list.
func (s *Speaker) InfoXML(ip string) string {
	snap := s.Snapshot()
	if ip == "" {
		ip = "127.0.0.1"
	}
	cc := xmlEscape(snap.Region)
	return `<?xml version="1.0" encoding="UTF-8" ?>` +
		fmt.Sprintf(`<info deviceID="%s">`, xmlEscape(snap.DeviceID)) +
		fmt.Sprintf(`<name>%s</name>`, xmlEscape(snap.Name)) +
		`<type>SoundTouch</type>` +
		`<margeAccountUUID></margeAccountUUID>` +
		`<components><component><componentCategory>SCM</componentCategory>` +
		fmt.Sprintf(`<softwareVersion>%s</softwareVersion>`, xmlEscape(s.version)) +
		`<serialNumber></serialNumber></component></components>` +
		`<margeURL></margeURL>` +
		fmt.Sprintf(`<networkInfo type="SCM"><macAddress>%s</macAddress><ipAddress>%s</ipAddress></networkInfo>`, xmlEscape(snap.DeviceID), xmlEscape(ip)) +
		`<variant>PI</variant><variantMode>normal</variantMode>` +
		fmt.Sprintf(`<countryCode>%s</countryCode><regionCode>%s</regionCode>`, cc, cc) +
		`</info>`
}

// nowPlayingDoc is the JSON shape of GET /api/nowplaying, mirroring the
// agent's webui nowplaying_json.go (the fields the desktop app and phone page
// read).
type nowPlayingDoc struct {
	Source      string `json:"source,omitempty"`
	PlayStatus  string `json:"playStatus,omitempty"`
	Title       string `json:"title,omitempty"`
	Artist      string `json:"artist,omitempty"`
	Album       string `json:"album,omitempty"`
	Station     string `json:"station,omitempty"`
	ItemName    string `json:"itemName,omitempty"`
	Art         string `json:"art,omitempty"`
	Location    string `json:"location,omitempty"`
	PositionSec *int   `json:"positionSec,omitempty"`
	DurationSec *int   `json:"durationSec,omitempty"`
	Muted       *bool  `json:"muted,omitempty"`
}
