package marge

import (
	"strconv"
	"strings"
)

// XML templates and constants for Marge responses.
//
// Source: docs/probe-api-ST10.txt, pulled from the real BoseApp HTTP API
// on 8090. These responses show which state the box derives from Marge data.
// We build our responses so that the box can derive the same
// (or a richer) configuration in the end.
//
// The list and account answers are rendered by hand-written functions, not
// text/template: text/template calls reflect's MethodByName, and a single such
// call disables the linker's dead-method elimination for the WHOLE agent
// binary (about 1.8 MB on armv7l), which matters on speakers whose NAND has
// only a few MB left. Field values are inserted VERBATIM, exactly as the old
// templates did (text/template does not escape); callers escape, see the
// Preset escaping contract. testdata/golden pins the exact bytes.

// accountConfiguredXML describes the skeleton of a response that signals to
// the box "You are connected to a Bose account".
//
// We do not yet know which concrete endpoint of the box returns this
// information. Guess based on the BoseApp API:
//   - /info shows margeAccountUUID
//   - /soundTouchConfigurationStatus switches to SOUNDTOUCH_CONFIGURED
//
// Once spy mode reveals the real requests, this will become concrete here.
func accountConfiguredXML(acc *AccountInfo) string {
	var b strings.Builder
	b.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<MargeAccount>\n  <accountUUID>")
	b.WriteString(acc.AccountUUID)
	b.WriteString("</accountUUID>\n  <accountEmail>")
	b.WriteString(acc.AccountEmail)
	b.WriteString("</accountEmail>\n  <token>")
	b.WriteString(acc.AuthToken)
	b.WriteString("</token>\n  <status>ACTIVE</status>\n  <created>")
	b.WriteString(acc.CreatedAt)
	b.WriteString("</created>\n</MargeAccount>")
	return b.String()
}

// EmptyPresetsXML is the response when the account has no presets yet.
// Matches the /presets response of the box in factory state.
const EmptyPresetsXML = `<?xml version="1.0" encoding="UTF-8"?>
<presets/>`

// presetsXML is the response when the account has presets.
// Each preset contains a ContentItem which in turn carries source, sourceAccount
// and source-specific fields.
func presetsXML(presets []Preset) string {
	var b strings.Builder
	b.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<presets>")
	for _, p := range presets {
		b.WriteString("\n  <preset id=\"")
		b.WriteString(strconv.Itoa(p.ID))
		b.WriteString("\" createdOn=\"")
		b.WriteString(strconv.FormatInt(p.CreatedOn, 10))
		b.WriteString("\" updatedOn=\"")
		b.WriteString(strconv.FormatInt(p.UpdatedOn, 10))
		b.WriteString("\">\n    <ContentItem source=\"")
		b.WriteString(p.Source)
		b.WriteString("\" type=\"")
		b.WriteString(p.Type)
		b.WriteString("\" location=\"")
		b.WriteString(p.Location)
		b.WriteString("\" sourceAccount=\"")
		b.WriteString(p.SourceAccount)
		b.WriteString("\" isPresetable=\"true\">\n      <itemName>")
		b.WriteString(p.ItemName)
		b.WriteString("</itemName>\n      <containerArt>")
		b.WriteString(p.ContainerArt)
		b.WriteString("</containerArt>\n    </ContentItem>\n  </preset>")
	}
	b.WriteString("\n</presets>")
	return b.String()
}

// EmptyRecentsXML when no recents are present.
const EmptyRecentsXML = `<?xml version="1.0" encoding="UTF-8"?>
<recents/>`

// serviceAvailabilityXML lists which streaming providers are available.
// Observation from the box: PANDORA has a geo restriction reason,
// AMAZON/DEEZER/SPOTIFY/AIRPLAY/LOCAL_MUSIC are available.
func serviceAvailabilityXML(services []ServiceAvailability) string {
	var b strings.Builder
	b.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<serviceAvailability>\n  <services>")
	for _, sv := range services {
		b.WriteString("\n    <service type=\"")
		b.WriteString(sv.Type)
		b.WriteString("\" isAvailable=\"")
		b.WriteString(strconv.FormatBool(sv.Available))
		b.WriteString("\"")
		if sv.Reason != "" {
			b.WriteString(" reason=\"")
			b.WriteString(sv.Reason)
			b.WriteString("\"")
		}
		b.WriteString("/>")
	}
	b.WriteString("\n  </services>\n</serviceAvailability>")
	return b.String()
}

// sourcesXML is the format the box emits via /sources.
// We return the same structure when Marge pushes the source list.
func sourcesXML(deviceID string, items []SourceItem) string {
	var b strings.Builder
	b.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<sources deviceID=\"")
	b.WriteString(deviceID)
	b.WriteString("\">")
	for _, it := range items {
		b.WriteString("\n  <sourceItem source=\"")
		b.WriteString(it.Source)
		b.WriteString("\"")
		if it.Account != "" {
			b.WriteString(" sourceAccount=\"")
			b.WriteString(it.Account)
			b.WriteString("\"")
		}
		b.WriteString(" status=\"")
		b.WriteString(it.Status)
		b.WriteString("\" isLocal=\"")
		b.WriteString(strconv.FormatBool(it.IsLocal))
		b.WriteString("\" multiroomallowed=\"")
		b.WriteString(strconv.FormatBool(it.MultiroomAllowed))
		b.WriteString("\">")
		b.WriteString(it.DisplayName)
		b.WriteString("</sourceItem>")
	}
	b.WriteString("\n</sources>")
	return b.String()
}

// SoundTouchConfiguredXML signals a successfully configured box.
const SoundTouchConfiguredXML = `<?xml version="1.0" encoding="UTF-8"?>
<SoundTouchConfigurationStatus status="SOUNDTOUCH_CONFIGURED"/>`

// SoundTouchNotConfiguredXML is the default state.
const SoundTouchNotConfiguredXML = `<?xml version="1.0" encoding="UTF-8"?>
<SoundTouchConfigurationStatus status="SOUNDTOUCH_NOT_CONFIGURED"/>`

// DefaultServices is the list of streaming providers we report as available.
// Geo restriction reasons are taken from the real ST10 probe.
var DefaultServices = []ServiceAvailability{
	{Type: "PANDORA", Available: false, Reason: "PANDORA_GEO_RESTRICTION_ERROR"},
	{Type: "AIRPLAY", Available: true},
	{Type: "AMAZON", Available: true},
	{Type: "BLUETOOTH", Available: false, Reason: "INVALID_SOURCE_TYPE"},
	{Type: "BMX", Available: false},
	{Type: "DEEZER", Available: true},
	{Type: "LOCAL_MUSIC", Available: true},
	{Type: "NOTIFICATION", Available: false},
	{Type: "QPLAY", Available: false},
	{Type: "SPOTIFY", Available: true},
	{Type: "STORED_MUSIC_MEDIA_RENDERER", Available: false},
	{Type: "UPNP", Available: false},
}

// ServiceAvailability is a single streaming provider entry.
type ServiceAvailability struct {
	Type      string
	Available bool
	Reason    string
}

// Preset represents a single preset entry.
//
// Escaping contract: every string field is inserted VERBATIM into the presets
// XML (see presetsXML) - the caller must XML-escape user-controlled values
// (station names, art URLs) before handing them over. The agent's preset
// source does this via its margeXMLEscape helper; keep any new producer to the
// same rule or a station name containing '&' breaks the box's preset parse.
type Preset struct {
	ID            int
	CreatedOn     int64
	UpdatedOn     int64
	Source        string
	Type          string
	Location      string
	SourceAccount string
	ItemName      string
	ContainerArt  string
}

// SourceItem represents a streaming source.
type SourceItem struct {
	Source           string
	Account          string
	Status           string
	IsLocal          bool
	MultiroomAllowed bool
	DisplayName      string
}

// AccountInfo contains the data of the Marge account.
type AccountInfo struct {
	AccountUUID  string
	AccountEmail string
	AuthToken    string
	CreatedAt    string
}
