// Package boxapi is a thin client for the Bose BoseApp REST API
// on port 8090. The box itself hosts it — we proxy it via the stick
// so the desktop app has a simple JSON interface.
//
// Most endpoints are XML (format: <field>value</field>); we
// parse that into Go structs and return JSON to the outside.
package boxapi

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/JRpersonal/streborn/netstats"
	"github.com/JRpersonal/streborn/speakername"
)

// Client wraps http.Client + box host.
type Client struct {
	Host string // e.g. "127.0.0.1" or the box IP
	HTTP *http.Client
	// Log receives the client's diagnostics (currently the 2xx error-envelope
	// detection). A field rather than a constructor argument so the many
	// boxapi.New call sites stay as they are; nil falls back to the process
	// default logger.
	Log *slog.Logger
}

// logger returns the client's log destination, defaulting to slog.Default().
func (c *Client) logger() *slog.Logger {
	if c.Log != nil {
		return c.Log
	}
	return slog.Default()
}

// New creates a client with defaults.
//
// The client deliberately carries NO http.Client Timeout: that field caps the
// whole request regardless of any context deadline, which silently defeated
// every deliberately longer budget a caller passed (the stereo /addGroup
// patience of 20 s died at exactly 6 s in every field bundle, 2026-08-18 —
// the firmware spends ~20 s on a pairing op before it answers). The deadline
// comes from the caller's context instead; callCtx supplies the old 6 s
// default for callers that set none, so nothing can hang forever.
func New(host string) *Client {
	return &Client{
		Host: host,
		HTTP: &http.Client{},
	}
}

// defaultCallTimeout bounds a boxapi call whose caller passed a context
// without a deadline. See New for why the bound lives here and not on the
// http.Client.
const defaultCallTimeout = 6 * time.Second

// callCtx returns ctx unchanged when it already carries a deadline, and a
// defaultCallTimeout-bounded child otherwise.
func callCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, defaultCallTimeout)
}

// ---------- Data model ----------

// Info contains the static description of the box.
type Info struct {
	DeviceID         string `json:"deviceID"`
	Name             string `json:"name"`
	Type             string `json:"type"`
	Version          string `json:"version"`
	Variant          string `json:"variant"`
	ModuleType       string `json:"moduleType"`
	MargeAccountUUID string `json:"margeAccountUUID"`
	// MargeURL is the cloud host the firmware ITSELF says it is using for the
	// marge account/preset service. STR redirects only the stock hostname to
	// its own listeners via /etc/hosts, so a box reporting anything else here
	// can never reach STR's stub: #986's ST30 reported an OpenCloudTouch host
	// and answered 1036 for every preset for three days while looking healthy
	// everywhere else.
	MargeURL    string `json:"margeURL,omitempty"`
	IP          string `json:"ipAddress"`
	CountryCode string `json:"countryCode"`
	// NameNotUTF8 is set when /info was not valid UTF-8 and had to be read as
	// Latin-1 (see ensureUTF8). The name is the only free text in /info, so
	// the firmware then stores the speaker's name as invalid UTF-8, which
	// breaks its UPnP renderer just like an "&" does (#1582). Name carries the
	// Latin-1 reading, which is what a rename should write back.
	NameNotUTF8 bool `json:"nameNotUTF8,omitempty"`
	// SMSC is set when /info lists the SMSC2014 USB-Ethernet bridge, as a
	// component (the scm chassis) or as a second networkInfo entry (some
	// SoundTouch 10 and Lifestyle units). docs/MODEL-VARIANTS.md.
	SMSC bool `json:"smsc,omitempty"`
}

// SetupStatus is the response from /setup. State is e.g. "SETUP_AP_OOB"
// (box opens the Bose setup AP) or "SETUP_INACTIVE" (setup finished);
// SystemState e.g. "SETUP_LANG_NOT_SET" / "SETUP_LANG_SET".
type SetupStatus struct {
	State       string `json:"state"`
	SystemState string `json:"systemState"`
}

// Volume is the current volume state.
type Volume struct {
	Target int  `json:"target"`
	Actual int  `json:"actual"`
	Muted  bool `json:"muted"`
}

// Bass + capabilities combined.
type Bass struct {
	Target  int `json:"target"`
	Actual  int `json:"actual"`
	Min     int `json:"min"`
	Max     int `json:"max"`
	Default int `json:"default"`
	// Step is the granularity the firmware imposes on a bass write. The
	// classic /bass route reports none (0; the app's slider treats that as
	// 1). The capability-gated tone-controls route of home-theater systems
	// reports it explicitly and it can exceed 1, and a write off the grid is
	// the firmware's to refuse, so the slider must honor it.
	Step  int  `json:"step"`
	Avail bool `json:"available"`
}

// Network is the active Wi-Fi state.
type Network struct {
	WifiProfileCount int                `json:"wifiProfileCount"`
	Interfaces       []NetworkInterface `json:"interfaces"`
}

// NetworkInterface is a Wi-Fi adapter.
type NetworkInterface struct {
	Type      string `json:"type"`
	Name      string `json:"name"`
	MAC       string `json:"macAddress"`
	IP        string `json:"ipAddress"`
	SSID      string `json:"ssid"`
	Frequency int    `json:"frequencyKHz"`
	State     string `json:"state"`
	Signal    string `json:"signal"`
	Mode      string `json:"mode"`
	// SSIDSource and STRSSID are filled by the agent, never by the box.
	// SSIDSource says where SSID came from: "box" (the firmware's own
	// /networkInfo) or "live" (wpa_supplicant's current association). Empty
	// when SSID is empty. STRSSID is the network STR itself last set for this
	// speaker, shown for context only: it is NOT the network the speaker is
	// on, which the scm chassis never reports.
	SSIDSource string `json:"ssidSource,omitempty"`
	STRSSID    string `json:"strSSID,omitempty"`
	// Link is how a coprocessor speaker's eth0 is really connected, from the
	// firmware's /netStats: "wifi" (the Wi-Fi chip presented as eth0) or
	// "wired" (a cable). Empty when unknown, and on every other interface.
	// Filled by the agent, never by the box's /networkInfo.
	Link string `json:"link,omitempty"`
}

// Source is an entry from /sources (Spotify, AirPlay etc).
type Source struct {
	Source        string `json:"source"`
	SourceAccount string `json:"sourceAccount"`
	Status        string `json:"status"`
	IsLocal       bool   `json:"isLocal"`
	Multiroom     bool   `json:"multiroomallowed"`
	DisplayName   string `json:"displayName"`
	// Role is set by the agent, never by the speaker: "tv" marks a home
	// theater console's own input (a CineMate's LOCAL), which the phone
	// page labels as the TV. The agent adds that entry itself when the
	// speaker plays the input but leaves it out of /sources, as the
	// SoundTouch adapter of a CineMate does (#577, #2591).
	Role string `json:"role,omitempty"`
}

// Settings is the combined response for the box settings tab.
type Settings struct {
	Info    Info     `json:"info"`
	Volume  Volume   `json:"volume"`
	Bass    Bass     `json:"bass"`
	Network Network  `json:"network"`
	Sources []Source `json:"sources"`
}

// ---------- Read ----------

// LoadSettings fetches all relevant states in parallel with one call.
// On errors from individual endpoints the fields are left empty.
func (c *Client) LoadSettings(ctx context.Context) (Settings, error) {
	var s Settings
	type result struct{ err error }
	get := func(path string, dst any) error {
		return c.getXML(ctx, path, dst)
	}

	// Info
	if info, err := c.GetInfo(ctx); err == nil {
		s.Info = info
	}

	// Volume
	{
		var raw struct {
			Target int    `xml:"targetvolume"`
			Actual int    `xml:"actualvolume"`
			Mute   string `xml:"muteenabled"`
		}
		if err := get("/volume", &raw); err == nil {
			s.Volume = Volume{
				Target: raw.Target,
				Actual: raw.Actual,
				Muted:  strings.EqualFold(raw.Mute, "true"),
			}
		}
	}

	// Bass + Capabilities
	if b, err := c.GetBass(ctx); err == nil {
		s.Bass = b
	}

	// Network
	if net, err := c.GetNetwork(ctx); err == nil {
		s.Network = net
	}

	// Sources
	if srcs, err := c.GetSources(ctx); err == nil {
		s.Sources = srcs
	}

	return s, nil
}

// GetSources reads /sources: every input and service slot the box has.
//
// Remember that `status` is a CONNECTION indicator, not a capability. A
// SoundTouch 10's Bluetooth reports UNAVAILABLE simply because nothing is
// paired to it, and UPNP reports UNAVAILABLE even while it is the actively
// playing source. Never diagnose a source as unusable from this field alone.
func (c *Client) GetSources(ctx context.Context) ([]Source, error) {
	var raw struct {
		Items []struct {
			Source        string `xml:"source,attr"`
			SourceAccount string `xml:"sourceAccount,attr"`
			Status        string `xml:"status,attr"`
			IsLocal       string `xml:"isLocal,attr"`
			Multiroom     string `xml:"multiroomallowed,attr"`
			Name          string `xml:",chardata"`
		} `xml:"sourceItem"`
	}
	if err := c.getXML(ctx, "/sources", &raw); err != nil {
		return nil, err
	}
	out := make([]Source, 0, len(raw.Items))
	for _, it := range raw.Items {
		out = append(out, Source{
			Source:        it.Source,
			SourceAccount: it.SourceAccount,
			Status:        it.Status,
			IsLocal:       strings.EqualFold(it.IsLocal, "true"),
			Multiroom:     strings.EqualFold(it.Multiroom, "true"),
			DisplayName:   strings.TrimSpace(it.Name),
		})
	}
	return out, nil
}

// GetInfo reads /info and returns the static box description incl.
// margeAccountUUID (empty = not paired / after factory reset),
// moduleType/variant (taigan/scm/...) and the LAN IP from the
// networkInfo block (prefers a real address over "0.0.0.0").
func (c *Client) GetInfo(ctx context.Context) (Info, error) {
	var raw struct {
		DeviceID         string `xml:"deviceID,attr"`
		Name             string `xml:"name"`
		Type             string `xml:"type"`
		MargeAccountUUID string `xml:"margeAccountUUID"`
		MargeURL         string `xml:"margeURL"`
		ModuleType       string `xml:"moduleType"`
		Variant          string `xml:"variant"`
		CountryCode      string `xml:"countryCode"`
		Components       []struct {
			Category string `xml:"componentCategory"`
			SwVer    string `xml:"softwareVersion"`
		} `xml:"components>component"`
		NetworkInfo []struct {
			Type string `xml:"type,attr"`
			IP   string `xml:"ipAddress"`
		} `xml:"networkInfo"`
	}
	widened, err := c.getXMLReport(ctx, "/info", &raw)
	if err != nil {
		return Info{}, err
	}
	info := Info{
		NameNotUTF8:      widened,
		DeviceID:         strings.TrimSpace(raw.DeviceID),
		Name:             strings.TrimSpace(raw.Name),
		Type:             strings.TrimSpace(raw.Type),
		MargeAccountUUID: strings.TrimSpace(raw.MargeAccountUUID),
		MargeURL:         strings.TrimSpace(raw.MargeURL),
		ModuleType:       strings.TrimSpace(raw.ModuleType),
		Variant:          strings.TrimSpace(raw.Variant),
		CountryCode:      strings.TrimSpace(raw.CountryCode),
	}
	for _, comp := range raw.Components {
		if comp.Category == "SMSC" {
			info.SMSC = true
		}
		if comp.Category == "SCM" || info.Version == "" {
			// Software version often has trailing build info —
			// keep only the leading numbers.dots.numbers.
			info.Version = stripBuildSuffix(comp.SwVer)
		}
	}
	for _, n := range raw.NetworkInfo {
		if n.Type == "SMSC" {
			info.SMSC = true
		}
	}
	for _, n := range raw.NetworkInfo {
		ip := strings.TrimSpace(n.IP)
		if ip != "" && ip != "0.0.0.0" {
			info.IP = ip
			if n.Type == "SCM" {
				break // SCM is the authoritative address
			}
		}
	}
	return info, nil
}

// GetNetwork reads /networkInfo (interface state, IP, profile count).
func (c *Client) GetNetwork(ctx context.Context) (Network, error) {
	var raw struct {
		Count      int `xml:"wifiProfileCount,attr"`
		Interfaces []struct {
			Type      string `xml:"type,attr"`
			Name      string `xml:"name,attr"`
			MAC       string `xml:"macAddress,attr"`
			IP        string `xml:"ipAddress,attr"`
			SSID      string `xml:"ssid,attr"`
			Frequency int    `xml:"frequencyKHz,attr"`
			State     string `xml:"state,attr"`
			Signal    string `xml:"signal,attr"`
			Mode      string `xml:"mode,attr"`
		} `xml:"interfaces>interface"`
	}
	if err := c.getXML(ctx, "/networkInfo", &raw); err != nil {
		return Network{}, err
	}
	net := Network{WifiProfileCount: raw.Count}
	for _, i := range raw.Interfaces {
		net.Interfaces = append(net.Interfaces, NetworkInterface{
			Type: i.Type, Name: i.Name, MAC: i.MAC, IP: i.IP,
			SSID: i.SSID, Frequency: i.Frequency,
			State: i.State, Signal: i.Signal, Mode: i.Mode,
		})
	}
	return net, nil
}

// GetNetStats reads /netStats, the firmware's per-interface link kind and
// signal word. It is the only live Wi-Fi signal a coprocessor speaker (scm
// ST20, ST30, Portable) reports; see package netstats.
func (c *Client) GetNetStats(ctx context.Context) (netstats.Doc, error) {
	var d netstats.Doc
	if err := c.getXML(ctx, "/netStats", &d); err != nil {
		return netstats.Doc{}, err
	}
	return d, nil
}

// GetSetupStatus reads /setup. On a box in factory state this
// returns e.g. state="SETUP_AP_OOB" systemstate="SETUP_LANG_NOT_SET".
func (c *Client) GetSetupStatus(ctx context.Context) (SetupStatus, error) {
	var raw struct {
		State       string `xml:"state,attr"`
		SystemState string `xml:"systemstate,attr"`
	}
	if err := c.getXML(ctx, "/setup", &raw); err != nil {
		return SetupStatus{}, err
	}
	return SetupStatus{
		State:       strings.TrimSpace(raw.State),
		SystemState: strings.TrimSpace(raw.SystemState),
	}, nil
}

// GetActiveWirelessProfile reads /getActiveWirelessProfile and returns
// the SSID of the stored Wi-Fi profile ("" if none is set).
// Caution: a set profile does NOT mean the box is also
// associated (on BCO/taigan a profile can be persisted
// without the AP->STA switch ever being completed).
func (c *Client) GetActiveWirelessProfile(ctx context.Context) (string, error) {
	var raw struct {
		SSID string `xml:"ssid"`
	}
	if err := c.getXML(ctx, "/getActiveWirelessProfile", &raw); err != nil {
		return "", err
	}
	return strings.TrimSpace(raw.SSID), nil
}

// ---------- Write ----------

// ---------- Multiroom (read-only) ----------

// ZoneMember describes a slave in a SoundTouch zone.
// The Bose firmware returns per member the deviceID as element text
// and the LAN IP as an attribute.
type ZoneMember struct {
	DeviceID string `json:"deviceID"`
	IP       string `json:"ip"`
	Role     string `json:"role,omitempty"`
}

// Zone is the state of the classic SoundTouch multiroom group.
// Master is the deviceID of the box that broadcasts the stream; Members
// are all boxes that follow the stream. SenderIP is the LAN IP of the
// master. For a standalone box the firmware returns an
// empty `<zone />` element — then Master and Members are empty.
type Zone struct {
	Master   string       `json:"master,omitempty"`
	SenderIP string       `json:"senderIP,omitempty"`
	Members  []ZoneMember `json:"members"`
}

// Group is the state of the stereo-pair group concept (two ST10 as an L/R
// pair). For a single, unpaired box the firmware returns an
// empty body (live verified: NOT `<group />`); getXML catches that
// and then returns an empty Group without error.
//
// Only the SoundTouch 10 supports real stereo pairs. All models list
// /addGroup in /supportedURLs (live verified on taigan), so that does
// NOT work as a gate; the box firmware is the final authority.
type Group struct {
	ID             string       `json:"id,omitempty"`
	Name           string       `json:"name,omitempty"`
	MasterDeviceID string       `json:"masterDeviceID,omitempty"`
	Members        []ZoneMember `json:"members"`
	// Status is the firmware's own verdict on the pair, e.g. GROUP_OK or
	// GROUP_ERROR. A pair whose other half let go keeps the document on the
	// half that still holds it, with GROUP_ERROR here (measured 2026-08-10 on
	// two SoundTouch 10s). That half refuses every source activation, so this
	// field is what lets the app and the play path name the real reason.
	Status string `json:"status,omitempty"`
}

// GetZone reads /getZone and returns the current multiroom zone.
// For a standalone box the zone is empty (Master == "").
func (c *Client) GetZone(ctx context.Context) (Zone, error) {
	var raw struct {
		Master   string `xml:"master,attr"`
		SenderIP string `xml:"senderIPAddress,attr"`
		Members  []struct {
			DeviceID string `xml:",chardata"`
			IP       string `xml:"ipaddress,attr"`
			Role     string `xml:"role,attr"`
		} `xml:"member"`
	}
	if err := c.getXML(ctx, "/getZone", &raw); err != nil {
		return Zone{}, err
	}
	z := Zone{
		Master:   strings.TrimSpace(raw.Master),
		SenderIP: strings.TrimSpace(raw.SenderIP),
		Members:  make([]ZoneMember, 0, len(raw.Members)),
	}
	for _, m := range raw.Members {
		dev := strings.TrimSpace(m.DeviceID)
		// The firmware /getZone body lists the master as a member too. STR's own
		// /setZone body does NOT: it sends the slaves only, because the
		// master-in-members shape was silently rejected fleet-wide (df7764a,
		// reverted in 7e58171; see SetZone). Members here means the SLAVES, so drop
		// the master entry: keeps len(Members)==len(slaves) for every consumer (the
		// reconcile guard, the "main of {n}" label, the box-selector group count),
		// regardless of whether a given model echoes the master back.
		if z.Master != "" && strings.EqualFold(dev, z.Master) {
			continue
		}
		z.Members = append(z.Members, ZoneMember{
			DeviceID: dev,
			IP:       strings.TrimSpace(m.IP),
			Role:     strings.TrimSpace(m.Role),
		})
	}
	return z, nil
}

// GetGroup reads /getGroup (stereo pair). For an unpaired box the
// response is empty and an empty Group is returned (no error).
//
// Schema (derived live from the firmware docs, NOT the earlier guessed
// <groupMember>): the members are <roles><groupRole> with deviceId/role/
// ipAddress as child elements, plus <masterDeviceId> at the group level.
func (c *Client) GetGroup(ctx context.Context) (Group, error) {
	var raw struct {
		ID             string `xml:"id,attr"`
		Name           string `xml:"name"`
		MasterDeviceID string `xml:"masterDeviceId"`
		Status         string `xml:"status"`
		Roles          []struct {
			DeviceID string `xml:"deviceId"`
			Role     string `xml:"role"`
			IP       string `xml:"ipAddress"`
		} `xml:"roles>groupRole"`
	}
	if err := c.getXML(ctx, "/getGroup", &raw); err != nil {
		return Group{}, err
	}
	g := Group{
		ID:             strings.TrimSpace(raw.ID),
		Name:           strings.TrimSpace(raw.Name),
		MasterDeviceID: strings.TrimSpace(raw.MasterDeviceID),
		Members:        make([]ZoneMember, 0, len(raw.Roles)),
		Status:         strings.TrimSpace(raw.Status),
	}
	for _, m := range raw.Roles {
		g.Members = append(g.Members, ZoneMember{
			DeviceID: strings.TrimSpace(m.DeviceID),
			IP:       strings.TrimSpace(m.IP),
			Role:     strings.TrimSpace(m.Role),
		})
	}
	return g, nil
}

// groupXML builds the <group> request body for AddGroup. masterDeviceID is the
// deviceID of the master speaker (by Bose convention typically the LEFT one); members
// lists both speakers with deviceId/role(LEFT|RIGHT)/ipAddress each. Schema live
// from the firmware docs:
//
//	<group><name>..</name><masterDeviceId>..</masterDeviceId>
//	  <roles>
//	    <groupRole><deviceId>..</deviceId><role>LEFT</role><ipAddress>..</ipAddress></groupRole>
//	    <groupRole><deviceId>..</deviceId><role>RIGHT</role><ipAddress>..</ipAddress></groupRole>
//	  </roles></group>
func groupXML(name, masterDeviceID string, members []ZoneMember) string {
	return groupDocXML("", name, masterDeviceID, members)
}

// groupDocXML is groupXML with the pair's id as an attribute, which
// /updateGroup needs to know which pair it is changing. An empty id renders the
// bare <group> that /addGroup takes.
func groupDocXML(id, name, masterDeviceID string, members []ZoneMember) string {
	var b strings.Builder
	if id == "" {
		b.WriteString(`<group><name>`)
	} else {
		b.WriteString(`<group id="`)
		b.WriteString(xmlEscape(id))
		b.WriteString(`"><name>`)
	}
	b.WriteString(xmlEscape(name))
	b.WriteString(`</name><masterDeviceId>`)
	b.WriteString(xmlEscape(masterDeviceID))
	b.WriteString(`</masterDeviceId><roles>`)
	for _, m := range members {
		b.WriteString(`<groupRole><deviceId>`)
		b.WriteString(xmlEscape(m.DeviceID))
		b.WriteString(`</deviceId><role>`)
		b.WriteString(xmlEscape(m.Role))
		b.WriteString(`</role><ipAddress>`)
		b.WriteString(xmlEscape(m.IP))
		b.WriteString(`</ipAddress></groupRole>`)
	}
	b.WriteString(`</roles></group>`)
	return b.String()
}

// AddGroup creates a real L/R stereo pair (POST /addGroup to the master).
// name is a display label; masterDeviceID the deviceID of the master; members
// MUST contain exactly two speakers, each with role "LEFT" or "RIGHT",
// deviceID and LAN IP. Only the ST10 actually pairs; on other models
// the firmware responds with an error, which the caller passes through to the app.
func (c *Client) AddGroup(ctx context.Context, name, masterDeviceID string, members []ZoneMember) error {
	return c.postXML(ctx, "/addGroup", groupXML(name, masterDeviceID, members))
}

// UpdateGroup changes an existing stereo pair, in practice its name (POST
// /updateGroup to the master). The firmware wants the whole document, id and
// roles included, not just the changed field, so callers read /getGroup, change
// the name and send it back.
//
// This is the firmware's own rename path, the one the Bose app used, and it is
// what moves the speaker's native Spotify entry ("<pair name> (L+R)") to the
// new name. Writing the name into the marge record alone leaves that entry on
// the old name (#1752, measured on two SoundTouch 10s on 2026-11-05).
func (c *Client) UpdateGroup(ctx context.Context, g Group) error {
	return c.postXML(ctx, "/updateGroup", groupDocXML(g.ID, g.Name, g.MasterDeviceID, g.Members))
}

// RemoveGroup dissolves the stereo pair of this box. The firmware documents
// this as a GET (response is the now-empty Group); directed at the master.
func (c *Client) RemoveGroup(ctx context.Context) error {
	var ignore struct{}
	return c.getXML(ctx, "/removeGroup", &ignore)
}

// ---------- Multiroom (write) ----------

// zoneXML builds the <zone> request body shared by SetZone / AddZoneSlave /
// RemoveZoneSlave. master is the device that leads (and streams to) the zone:
// the call must be POSTed to that box. Each slave contributes one
// <member ipaddress="..">deviceID</member> line. senderIPAddress is the
// master's LAN IP, which the firmware uses as the stream source address;
// omitted when empty (the firmware fills it in for add/remove).
func zoneXML(master ZoneMember, slaves []ZoneMember) string {
	var b strings.Builder
	b.WriteString(`<zone master="`)
	b.WriteString(xmlEscape(master.DeviceID))
	b.WriteString(`"`)
	if master.IP != "" {
		b.WriteString(` senderIPAddress="`)
		b.WriteString(xmlEscape(master.IP))
		b.WriteString(`"`)
	}
	b.WriteString(`>`)
	for _, s := range slaves {
		b.WriteString(`<member ipaddress="`)
		b.WriteString(xmlEscape(s.IP))
		b.WriteString(`"`)
		// Preserve the L/R role for a stereo pair so the firmware re-forms it with
		// the correct channels; GetZone/GetGroup parse role, so round-trip it.
		if s.Role != "" {
			b.WriteString(` role="`)
			b.WriteString(xmlEscape(s.Role))
			b.WriteString(`"`)
		}
		b.WriteString(`>`)
		b.WriteString(xmlEscape(s.DeviceID))
		b.WriteString(`</member>`)
	}
	b.WriteString(`</zone>`)
	return b.String()
}

// SetZone creates (or replaces) the multiroom zone led by master with the
// given slaves. POST it to the master box; any existing zone on the master is
// replaced. The master must be actively playing a source for the slaves to
// produce sound (see #70 design notes), so callers should start playback on
// the master first.
func (c *Client) SetZone(ctx context.Context, master ZoneMember, slaves []ZoneMember) error {
	// /setZone on SoundTouch 10 (rhino) and 20 (spotty) takes the master ONLY in
	// the master="" attribute; the <member> list carries just the SLAVES. Listing
	// the master as its own <member> (the "documented" body from the Bose API doc /
	// thlucas1 / Home Assistant / gesellix) made the firmware SILENTLY reject the
	// zone: every native formation across a live 2x ST10 + 2x ST20 fleet read back
	// liveMaster="" liveMembers=0 (multiroom regression v0.8.0..v0.8.2, commit
	// df7764a). The slaves-only body of v0.7.29 is what actually works on the
	// hardware, so we send that. addZoneSlave/removeZoneSlave already list only the
	// affected slaves. (#70)
	return c.postXML(ctx, "/setZone", zoneXML(master, slaves))
}

// AddZoneSlave adds slaves to the zone already led by master. The master must
// already lead a zone (call SetZone first); the firmware rejects an add to a
// box that is not yet a master.
func (c *Client) AddZoneSlave(ctx context.Context, master ZoneMember, slaves []ZoneMember) error {
	return c.postXML(ctx, "/addZoneSlave", zoneXML(master, slaves))
}

// RemoveZoneSlave drops slaves from the zone led by master. Removing the last
// remaining slave dissolves the zone; re-form it with SetZone.
func (c *Client) RemoveZoneSlave(ctx context.Context, master ZoneMember, slaves []ZoneMember) error {
	return c.postXML(ctx, "/removeZoneSlave", zoneXML(master, slaves))
}

// SetName changes the display name of the box. Caution: Bose also resets
// the margeURL in the box state to the default update server in the
// process. Our autoPair re-attaches it on the next tick.
//
// The name goes through speakername.Sanitise first: the firmware's UPnP
// renderer pastes it unescaped into its device description, and a name with
// "&", "<", ">" or invalid UTF-8 takes the renderer down on the next boot, and
// Spotify and the music library with it (#1582). A caller that echoes the
// stored name back sanitises it the same way.
func (c *Client) SetName(ctx context.Context, name string) error {
	body := fmt.Sprintf(`<name>%s</name>`, xmlEscape(speakername.Sanitise(name)))
	return c.postXML(ctx, "/name", body)
}

// LeaveSetup tells the firmware to leave its out-of-box SETUP source. A box
// that finished install but never completed Bose's app-driven onboarding keeps
// the SETUP source active: the display shows "follow the SoundTouch app
// instructions" and every play is refused, even though the box is otherwise
// configured and on the network (live: SoundTouch 300 and scm-ST30, 2026-07-09,
// now_playing source="SETUP"). A single POST /setup state="SETUP_LEAVE" clears
// it to INVALID_SOURCE, after which UPnP radio plays normally. Verified live on
// an scm-ST30. Harmless when the box is not in setup (the firmware just echoes
// the state back), so it is safe to call unconditionally as a repair.
func (c *Client) LeaveSetup(ctx context.Context) error {
	return c.postXML(ctx, "/setup", `<setupState state="SETUP_LEAVE" />`)
}

// Key sends one Bose remote key to the speaker: a press followed by a release,
// which is what the firmware expects and what the physical remote does.
//
// This is the only way to control playback the speaker runs ITSELF. STR's
// transport controls drive the UPnP renderer, which is correct while STR pushes
// the audio and does nothing at all once the box plays a native radio station
// on its own: that is the box's own player, not the UPnP one.
func (c *Client) Key(ctx context.Context, key string) error {
	for _, state := range []string{"press", "release"} {
		body := fmt.Sprintf(`<key state="%s" sender="Gabbo">%s</key>`, state, xmlEscape(key))
		if err := c.postXML(ctx, "/key", body); err != nil {
			return err
		}
	}
	return nil
}

// Standby puts the speaker into Bose standby, the real power-off rather than a
// transport stop.
//
// GET, not POST: the firmware answers /standby with 400 on a POST. That is the
// same call the webui's power-off makes, lifted here so it can also be aimed at
// ANOTHER speaker, which is what a sleep timer covering a whole group needs.
//
// Idempotent from the caller's side: a speaker already in standby answers 200
// and stays where it is. The caller still has to check first, because on some
// chassis a request into a sleeping box is what wakes it.
func (c *Client) Standby(ctx context.Context) error {
	ctx, cancel := callCtx(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url("/standby"), nil)
	if err != nil {
		return err
	}
	resp, err := c.do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("box /standby: %d: %s", resp.StatusCode, string(b))
	}
	return nil
}

// SetVolume sets the target volume (0-100).
func (c *Client) SetVolume(ctx context.Context, v int) error {
	if v < 0 {
		v = 0
	}
	if v > 100 {
		v = 100
	}
	body := fmt.Sprintf(`<volume>%d</volume>`, v)
	return c.postXML(ctx, "/volume", body)
}

// GetVolume reads the box's current volume state (0-100 target/actual plus
// mute). Lets a caller read the level for a relative adjustment or a status
// display without loading the full /volume+bass+network settings blob.
func (c *Client) GetVolume(ctx context.Context) (Volume, error) {
	var raw struct {
		Target int    `xml:"targetvolume"`
		Actual int    `xml:"actualvolume"`
		Mute   string `xml:"muteenabled"`
	}
	if err := c.getXML(ctx, "/volume", &raw); err != nil {
		return Volume{}, err
	}
	return Volume{
		Target: raw.Target,
		Actual: raw.Actual,
		Muted:  strings.EqualFold(raw.Mute, "true"),
	}, nil
}

// errNoBass is GetBass's answer when neither bass route could be read.
var errNoBass = errors.New("bass: neither /bass nor the tone controls could be read")

// GetBass reads the box's bass state and range: the classic /bass and
// /bassCapabilities routes, and the capability-gated tone controls of a
// home-theater system when the classic route reports nothing adjustable. It
// is the bass block of LoadSettings on its own, for a caller that needs the
// level fresh (a remote key stepping it) without the rest of the settings.
// The error is set only when nothing at all could be read; a box without
// adjustable bass answers Avail=false and no error.
func (c *Client) GetBass(ctx context.Context) (Bass, error) {
	var out Bass
	var bass struct {
		Target int `xml:"targetbass"`
		Actual int `xml:"actualbass"`
	}
	bassRead := c.getXML(ctx, "/bass", &bass) == nil
	if bassRead {
		out.Target = bass.Target
		out.Actual = bass.Actual
	}
	var caps struct {
		Available string `xml:"bassAvailable"`
		Min       int    `xml:"bassMin"`
		Max       int    `xml:"bassMax"`
		Default   int    `xml:"bassDefault"`
	}
	capsRead := c.getXML(ctx, "/bassCapabilities", &caps) == nil
	if capsRead {
		out.Min = caps.Min
		out.Max = caps.Max
		out.Default = caps.Default
		out.Avail = strings.EqualFold(caps.Available, "true")
	}
	// Home-theater systems keep their adjustable bass behind the
	// /capabilities gate instead: a Lifestyle 650 answers
	// bassAvailable=false and its slider sat greyed at 0..0 (support mail
	// with photo, 2026-08-22) while the documented tone-controls route was
	// never asked. Probe that route only when the classic one reported
	// nothing, so the one-piece boxes never pay the extra request.
	if !out.Avail || !bassRead {
		if tc, ok := c.toneControlsBass(ctx); ok {
			return tc, nil
		}
	}
	if !bassRead && !capsRead {
		return Bass{}, errNoBass
	}
	return out, nil
}

// toneControlsHosts remembers, per box host, the verdict of the
// /capabilities probe for audioproducttonecontrols. The capability set is a
// firmware property of the box, so a process-lifetime cache is safe. It
// exists for two reasons: LoadSettings runs on the agent's 30 s pollBoxInfo
// ticker and a box without the capability must not be re-probed every cycle,
// and SetBass runs on a FRESH Client per webui request and needs the routing
// verdict without a probe of its own on the hot slider path. Only a definite
// verdict is stored; a transport error stores nothing so a later call may
// probe again.
var toneControlsHosts sync.Map // host string -> bool

// toneBassSeen keeps, per box host, the bass the tone controls last reported.
// SetBass needs its range and step to stay on the grid, and a read that
// differs from it is logged, so a bundle shows what the speaker made of a
// write without an extra request.
var toneBassSeen sync.Map // host string -> Bass

// snapToStep moves v to the nearest level the speaker accepts: inside
// b.Min..b.Max and a whole number of steps above b.Min. A step larger than
// the whole range says nothing usable, so only the range counts then.
func snapToStep(v int, b Bass) int {
	if b.Max <= b.Min {
		return v
	}
	step := max(1, b.Step)
	v = max(b.Min, min(b.Max, v))
	if step > b.Max-b.Min {
		return v
	}
	n := (v - b.Min + step/2) / step
	return b.Min + min(n, (b.Max-b.Min)/step)*step
}

// toneControlsBass reads the bass block of the capability-gated
// /audioproducttonecontrols route (home-theater systems; the Lifestyle 650
// mail of 2026-08-22 is the field case). ok is false when the box does not
// advertise the capability or the read fails, so the caller keeps the classic
// bass state byte for byte, greyed slider included.
//
// The gate comes first because that is the doc's contract for these URLs:
// access them only when /capabilities lists them. Its verdict is cached per
// host (toneControlsHosts); the value read itself is not, values change.
func (c *Client) toneControlsBass(ctx context.Context) (Bass, bool) {
	verdict, cached := toneControlsHosts.Load(c.Host)
	if cached && !verdict.(bool) {
		return Bass{}, false
	}
	if !cached {
		var caps struct {
			Capabilities []struct {
				Name string `xml:"name,attr"`
			} `xml:"capability"`
		}
		// Any failed probe stores no verdict, an HTTP error status included:
		// the box web server answers errors while the firmware is still
		// booting, and caching one stray boot-window reply would misroute the
		// box for the whole process lifetime. Do not "optimize" a 404 into a
		// cached negative; the retry costs one GET inside a poll cycle that
		// already runs, and only on boxes whose classic bass route reported
		// nothing.
		if err := c.getXML(ctx, "/capabilities", &caps); err != nil {
			return Bass{}, false
		}
		advertised := false
		for _, entry := range caps.Capabilities {
			if strings.EqualFold(strings.TrimSpace(entry.Name), "audioproducttonecontrols") {
				advertised = true
				break
			}
		}
		toneControlsHosts.Store(c.Host, advertised)
		if !advertised {
			return Bass{}, false
		}
	}
	var tc struct {
		Bass *struct {
			Value int `xml:"value,attr"`
			Min   int `xml:"minValue,attr"`
			Max   int `xml:"maxValue,attr"`
			Step  int `xml:"step,attr"`
		} `xml:"bass"`
	}
	// A missing <bass> element (a system with only treble) or a collapsed
	// range means there is nothing to adjust; reporting Avail=true there
	// would un-grey a slider that cannot move.
	if err := c.getXML(ctx, "/audioproducttonecontrols", &tc); err != nil || tc.Bass == nil || tc.Bass.Min == tc.Bass.Max {
		return Bass{}, false
	}
	step := tc.Bass.Step
	if step < 1 {
		step = 1
	}
	// This route has no bassDefault; 0 is its neutral point, so mapping the
	// default to 0 keeps the app's relative slider (0 = default) honest and
	// makes relative equal to absolute here.
	out := Bass{
		Target: tc.Bass.Value, Actual: tc.Bass.Value,
		Min: tc.Bass.Min, Max: tc.Bass.Max,
		Default: 0, Step: step, Avail: true,
	}
	if prev, had := toneBassSeen.Swap(c.Host, out); !had || prev.(Bass) != out {
		c.logger().Info("tone controls: the speaker reports its bass",
			"level", out.Actual, "min", out.Min, "max", out.Max, "step", tc.Bass.Step)
	}
	return out, true
}

// SetBass sets the bass value (range from bassCapabilities — typical
// ST10 range -9..0).
//
// On a box whose /capabilities probe advertised audioproducttonecontrols
// (see toneControlsBass) the value goes through that route's POST instead;
// omitting <treble> there leaves the treble untouched, which is that route's
// partial-update contract. The verdict comes from the per-host cache because
// this Client is constructed fresh for every webui request and must not
// probe on the hot slider path; a cache miss means the classic route,
// exactly today's behavior.
//
// The documented contract of that route is that minValue, maxValue and step
// restrict the POST value, so a level between two steps is moved to the
// nearest one before it is sent. The phone page sent every level in between
// until 2027-01 and a SoundTouch 300 owner found only the two ends working
// (support mail); a page still open in a browser, and a level copied from
// another speaker's backup, go through here too.
//
// It returns the level that was sent. Logging a write is the caller's job: a
// dragged slider makes several per second.
func (c *Client) SetBass(ctx context.Context, b int) (int, error) {
	if verdict, ok := toneControlsHosts.Load(c.Host); ok && verdict.(bool) {
		level := b
		if seen, ok := toneBassSeen.Load(c.Host); ok {
			level = snapToStep(b, seen.(Bass))
		}
		body := fmt.Sprintf(`<audioproducttonecontrols><bass value="%d" /></audioproducttonecontrols>`, level)
		return level, c.postXML(ctx, "/audioproducttonecontrols", body)
	}
	body := fmt.Sprintf(`<bass>%d</bass>`, b)
	return b, c.postXML(ctx, "/bass", body)
}

// AddWirelessProfile writes SSID/password into NetManager's OWN profile store,
// the list the firmware picks from at boot before STR's agent is even running.
//
// This is the ONLY channel that can author an entry there. NetworkProfiles.xml
// keeps its passphrases AES-encrypted, so STR can read that file but can never
// create an entry in it, and the firmware exposes no per-profile delete at all
// (/supportedURLs carries addWirelessProfile, getActiveWirelessProfile,
// performWirelessSiteSurvey, setWiFiRadio and networkInfo, and nothing that
// removes one). So this call adds; it never replaces.
//
// The body is the shape proven on live hardware by run.sh's M1 approach
// (usb-stick/run.sh:2515), timeout attribute included: that number is the
// firmware's own budget for the operation, not the caller's, which comes from
// ctx.
//
// Known to be refused on the taigan chassis (HTTP 500 regardless of the body,
// see run.sh's M1 notes), so callers must treat an error as "this chassis
// cannot", never as fatal.
func (c *Client) AddWirelessProfile(ctx context.Context, ssid, password string) error {
	body := `<AddWirelessProfile timeout="30"><profile ssid="` + xmlEscape(ssid) +
		`" password="` + xmlEscape(password) + `" securityType="wpa_or_wpa2" /></AddWirelessProfile>`
	return c.postXML(ctx, "/addWirelessProfile", body)
}

// ---------- helpers ----------

// url builds a request URL for the speaker this client talks to.
//
// The host is JOINED, never interpolated, and that is the whole point. Several
// callers get their host from a request body on the agent's unauthenticated LAN
// port (a zone member list, for one), and string interpolation let such a host
// carry its own port, path and query: a "member address" of
// "192.0.2.9:80/removeGroup?x=" turned this into a request to /removeGroup on
// port 80 of a host of the caller's choosing. Verified by running it on
// 2026-09-26. This client also POSTs, so that was a write primitive, not only a
// read.
//
// A host that is not a bare address yields an empty URL, and every caller of
// url() treats that as a request it cannot build.
func (c *Client) url(path string) string {
	if !isBareHost(c.Host) {
		return ""
	}
	return "http://" + net.JoinHostPort(c.Host, "8090") + path
}

// isBareHost reports whether host is JUST an address: an IP literal, or a name
// with nothing in it that a URL parser would read as a separator. Anything
// carrying / : ? # @ or whitespace is refused, because those are exactly the
// characters that let a host field become a whole URL.
func isBareHost(host string) bool {
	if host == "" {
		return false
	}
	if net.ParseIP(host) != nil {
		return true
	}
	return !strings.ContainsAny(host, "/:?#@ \t\r\n[]")
}

// SiteSurvey kicks the box radio into a ~5 s scan via /performWirelessSiteSurvey
// and returns the SSIDs the box can actually SEE. A network the box's own radio
// cannot pick up never appears here. STR uses this as a pre-flight
// before a Wi-Fi change so it never strands the box on a network it cannot join
// (the box would otherwise leave its current network and fail to join the new
// one, forcing a Bose-app re-pair).
func (c *Client) SiteSurvey(ctx context.Context) ([]string, error) {
	ctx, cancel := callCtx(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url("/performWirelessSiteSurvey"), strings.NewReader(`<PerformWirelessSiteSurvey timeout="5"/>`))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "text/xml; charset=utf-8")
	resp, err := c.do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("box site survey: %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return nil, err
	}
	var raw struct {
		Items []struct {
			SSID string `xml:"ssid,attr"`
		} `xml:"items>item"`
	}
	if err := xml.Unmarshal(ensureUTF8(body), &raw); err != nil {
		return nil, err
	}
	// The survey lists one item per access point, not per network: a mesh
	// system, a repeater or a router sending the same name on 2.4 and 5 GHz
	// shows up two or three times (issue #2238). The user picks a network by
	// name, so keep each name once, in the order the speaker reported it.
	out := make([]string, 0, len(raw.Items))
	seen := make(map[string]bool, len(raw.Items))
	for _, it := range raw.Items {
		s := strings.TrimSpace(it.SSID)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out, nil
}

func (c *Client) getXML(ctx context.Context, path string, dst any) error {
	_, err := c.getXMLReport(ctx, path, dst)
	return err
}

// getXMLReport is getXML that also says whether the body was not valid UTF-8
// and had to be widened from Latin-1 by ensureUTF8.
func (c *Client) getXMLReport(ctx context.Context, path string, dst any) (widened bool, err error) {
	ctx, cancel := callCtx(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url(path), nil)
	if err != nil {
		return false, err
	}
	resp, err := c.do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("box %s: %d", path, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return false, err
	}
	// An empty (or whitespace-only) 200 body means "no state" on several
	// firmware reads: a standalone box returns an empty body from /getGroup
	// (live verified on taigan, NOT `<group/>`). xml.Unmarshal would fail that
	// with io.EOF, so leave dst zero-valued and report success instead.
	if len(bytes.TrimSpace(body)) == 0 {
		return false, nil
	}
	widened = !utf8.Valid(body)
	return widened, xml.Unmarshal(ensureUTF8(body), dst)
}

// ensureUTF8 returns b unchanged when it is already valid UTF-8, otherwise it
// reinterprets the bytes as Latin-1 (ISO-8859-1) and re-encodes them as UTF-8.
// The SoundTouch firmware labels /info as UTF-8 but sometimes emits an umlaut
// box name as a lone Latin-1 byte ("ü" = 0xFC). xml.Unmarshal then rejects the
// whole document as invalid UTF-8, so GetInfo loses the deviceID + name (which
// would also defeat the zone master-id resolution in webui.localDeviceID), and
// the name renders garbled as "K�che" downstream (#70, Albrecht). Latin-1 maps
// 1:1 to the first 256 code points, so ASCII is untouched and only high bytes
// are widened; a body that is already valid UTF-8 is returned as-is.
func ensureUTF8(b []byte) []byte {
	if utf8.Valid(b) {
		return b
	}
	out := make([]byte, 0, len(b)+8)
	for _, c := range b {
		out = utf8.AppendRune(out, rune(c))
	}
	return out
}

func (c *Client) postXML(ctx context.Context, path, body string) error {
	ctx, cancel := callCtx(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url(path), strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "text/xml; charset=utf-8")
	resp, err := c.do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return newBoxError(path, resp.StatusCode, b)
	}
	// The 2xx body used to be dropped unread. Read it and flag an error
	// envelope hiding in it (see noteErrorEnvelope): the firmware can answer
	// 200 while refusing the call, and until the fleet survey settles what
	// each chassis puts into these bodies, detection stays log-only and the
	// call still reports success.
	if b, rerr := io.ReadAll(io.LimitReader(resp.Body, 64*1024)); rerr == nil {
		c.noteErrorEnvelope(path, b)
	}
	return nil
}

// postXMLInto POSTs body and decodes the XML reply into dst. Same contract as
// postXML otherwise: a >=400 status carries the box's own error text, which is
// where the firmware puts its "field not found" parse complaints.
func (c *Client) postXMLInto(ctx context.Context, path, body string, dst any) error {
	ctx, cancel := callCtx(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url(path), strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "text/xml; charset=utf-8")
	resp, err := c.do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return newBoxError(path, resp.StatusCode, b)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	// Log-only, like postXML: a 2xx error envelope is flagged for the fleet
	// survey but the reply is still decoded into dst as it always was.
	c.noteErrorEnvelope(path, raw)
	return xml.Unmarshal(ensureUTF8(raw), dst)
}

func xmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", `'`, "&apos;")
	return r.Replace(s)
}

// stripBuildSuffix shortens "27.0.6.46330.5043500 epdbuild.trunk..." to
// "27.0.6.46330.5043500".
func stripBuildSuffix(s string) string {
	if i := strings.Index(s, " "); i >= 0 {
		return s[:i]
	}
	return s
}

// Balance is the left/right offset of a stereo pair. It exists only while two
// speakers are paired: an unpaired speaker reports Available == false.
//
// Measured live on two SoundTouch 10s (2026-08-04): Min -7, Max +7, Default 0,
// negative to the left. Note that a widely-referenced community implementation
// assumes -50..+50; the firmware itself does not agree, so use the Min/Max the
// speaker reports rather than a constant.
//
// This comment used to say that only the master carries a balance and that the
// RIGHT-hand member reports Available == false. Re-measured on 2026-09-10 with
// a live pair, that is wrong: BOTH members report the same document, including
// the same targetBalance, and either one accepts a write that both then report.
// The pair, not the speaker, owns the value. The desktop app still addresses the
// master (see groups.balanceSourceBox), because reading and writing one known
// end of the pair is one behaviour instead of two.
type Balance struct {
	Available bool `json:"available"`
	Min       int  `json:"min"`
	Max       int  `json:"max"`
	Default   int  `json:"default"`
	Target    int  `json:"target"`
	Actual    int  `json:"actual"`
}

// GetBalance reads /balance.
//
// CAUTION: this endpoint does NOT answer while the speaker is in deep standby.
// It does not refuse, it hangs until the caller gives up (12 s and counting,
// live). Never put it on a polled path, and always give it its own short
// budget. Reading it after a wake works normally.
func (c *Client) GetBalance(ctx context.Context) (Balance, error) {
	var raw struct {
		Available string `xml:"balanceAvailable"`
		Min       int    `xml:"balanceMin"`
		Max       int    `xml:"balanceMax"`
		Default   int    `xml:"balanceDefault"`
		Target    int    `xml:"targetBalance"`
		Actual    int    `xml:"actualBalance"`
	}
	if err := c.getXML(ctx, "/balance", &raw); err != nil {
		return Balance{}, err
	}
	return Balance{
		Available: strings.EqualFold(strings.TrimSpace(raw.Available), "true"),
		Min:       raw.Min, Max: raw.Max, Default: raw.Default,
		Target: raw.Target, Actual: raw.Actual,
	}, nil
}

// GetSysLanguage reads the speaker's display language as the firmware's own
// integer (2 = German, 3 = English, and so on; the full table lives in the
// desktop app's settings view).
//
// It exists so the phone remote can speak the language the OWNER set on the
// speaker. Until now that page took its language from the browser alone, so a
// household that had set the speaker to German still got an English remote if
// the phone was English, with no way to change it (support mail 2026-08-16).
func (c *Client) GetSysLanguage(ctx context.Context) (int, error) {
	var raw struct {
		Sys int `xml:",chardata"`
	}
	if err := c.getXML(ctx, "/language", &raw); err != nil {
		return 0, err
	}
	return raw.Sys, nil
}

// SetSysLanguage writes the speaker's display language (POST /language). Any
// value from 1 to 25 except 14 also opens the firmware's out-of-box language
// gate (systemstate SETUP_LANG_NOT_SET -> SETUP_LANG_SET); 0 is the factory
// "unset" value and leaves the gate closed. The caller validates n.
func (c *Client) SetSysLanguage(ctx context.Context, n int) error {
	return c.postXML(ctx, "/language", fmt.Sprintf("<sysLanguage>%d</sysLanguage>", n))
}

// displayHosts caches, per box host, whether the speaker has a display. A
// definite answer only: a failed read stores nothing, so a box that was still
// booting is asked again next time.
var displayHosts sync.Map // host string -> bool

// HasDisplay reports whether the speaker has a screen that shows text, read
// from the firmware's own /capabilities answer: a box with a display advertises
// <clockDisplay>true</clockDisplay> (it can show the clock), and one without a
// screen says false. Measured on FW 27.0.6: a Portable (taigan) answers true, an
// ST10 (rhino, LEDs only) answers false. ok is false when the box did not give
// a definite answer, so the caller can fall back to the model name.
func (c *Client) HasDisplay(ctx context.Context) (has, ok bool) {
	if v, cached := displayHosts.Load(c.Host); cached {
		return v.(bool), true
	}
	var caps struct {
		ClockDisplay *string `xml:"clockDisplay"`
	}
	if err := c.getXML(ctx, "/capabilities", &caps); err != nil || caps.ClockDisplay == nil {
		return false, false
	}
	has = strings.EqualFold(strings.TrimSpace(*caps.ClockDisplay), "true")
	displayHosts.Store(c.Host, has)
	return has, true
}
