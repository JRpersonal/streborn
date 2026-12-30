package groupkeys

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
)

// HTTPOptions configures the HTTP client that reaches the main speaker's
// agent.
type HTTPOptions struct {
	// IsSelf reports whether m is THIS speaker. Then the calls loop back to
	// this agent over 127.0.0.1:8888, the address the stream proxy already
	// hands the firmware, instead of going out and back over the LAN (where a
	// whitelisted chassis only reaches itself through the :17008 REDIRECT).
	IsSelf func(m Member) bool
	// PortHint returns the agent port a peer answered on last (0 when
	// unknown), from the peer roster. It is tried first; 17008 and 8888
	// follow, the way the desktop app's port fallback works.
	PortHint func(ip string) int
	// PeerIP returns the address the peer roster currently holds for a
	// speaker's deviceID ("" when the roster has no entry). A template stores
	// the address a speaker had when it was saved; a DHCP renumbering moves
	// the speakers around, and addressing the stored address then reaches a
	// different speaker, which would lead a group of the wrong members. The
	// roster follows a speaker by its id, so the id is resolved through it
	// first and the stored address is only the fallback.
	PeerIP func(deviceID string) string
	// PeerDeviceID returns the deviceID the roster knows the speaker at ip by
	// ("" when unknown). When the roster has no address for a template's id,
	// the stored address is used, unless the roster says another speaker sits
	// there now: then the press is refused rather than sent to the wrong box.
	PeerDeviceID func(ip string) string
	// PeerDeviceIDs returns EVERY id the roster knows the speaker at ip by:
	// the announced agent id and, on a two-chip chassis, the firmware's own.
	//
	// Both name the same speaker, and the desktop app deliberately stores the
	// FIRMWARE id in a template member. Comparing against the announced id
	// alone therefore refused every press on such a chassis, on a LAN where
	// nothing had moved. Optional: when nil, PeerDeviceID is used and the old
	// single-id behaviour applies.
	PeerDeviceIDs func(ip string) []string
	// SelfDeviceID is the id this speaker announces (the one IsSelf matches
	// by). When set and IsSelf matches a member by address only, the member's
	// id is checked against the firmware id over loopback: a two-chip chassis
	// named by its firmware id passes, a stale address that became this
	// speaker's is refused.
	SelfDeviceID string
	// LocalPort is this agent's own listen port for the loopback case.
	// Defaults to 8888.
	LocalPort int
}

// Budgets per call. The form's is the widest: handleZoneForm may spend 8 s
// waking the main speaker before the firmware call starts, and the app gives
// it 45 s for the same reason.
const (
	zoneReadTimeout = 8 * time.Second
	formTimeout     = 45 * time.Second
	dissolveTimeout = 15 * time.Second
	playLastTimeout = 20 * time.Second
	infoTimeout     = 3 * time.Second
)

// httpClient is the MasterClient over the agent's REST API.
type httpClient struct {
	opts HTTPOptions
	// selfIDs caches the firmware deviceID per main-speaker address, so a
	// press costs one /info read the first time and none after that.
	mu      sync.Mutex
	selfIDs map[string]string
}

// NewHTTPClient returns the MasterClient that talks to the main speaker's
// agent over HTTP.
func NewHTTPClient(opts HTTPOptions) MasterClient {
	if opts.LocalPort == 0 {
		opts.LocalPort = 8888
	}
	return &httpClient{opts: opts, selfIDs: map[string]string{}}
}

// isSelf reports whether m is this speaker.
func (c *httpClient) isSelf(m Member) bool {
	return c.opts.IsSelf != nil && c.opts.IsSelf(m)
}

// resolve returns m with the address the speaker has NOW: the roster's
// address for its deviceID when the roster knows it, the stored address
// otherwise. It refuses a stored address that belongs to a different speaker
// by now, so a renumbered LAN cannot make the press form or dissolve the
// wrong group: for a LAN address the roster's id for it is the witness, for
// this speaker's own address (matched by IsSelf without an id match) the
// firmware id its own agent reports over loopback is.
func (c *httpClient) resolve(ctx context.Context, m Member) (Member, error) {
	m.DeviceID = strings.TrimSpace(m.DeviceID)
	m.IP = strings.TrimSpace(m.IP)
	if m.DeviceID == "" {
		return m, nil
	}
	if c.opts.PeerIP != nil {
		if ip := strings.TrimSpace(c.opts.PeerIP(m.DeviceID)); ip != "" {
			m.IP = ip
			return m, nil
		}
	}
	if c.isSelf(m) {
		if c.opts.SelfDeviceID != "" && !strings.EqualFold(m.DeviceID, c.opts.SelfDeviceID) {
			// Matched by address only. A two-chip chassis is legitimately
			// named by its firmware id, which differs from the announced one;
			// another speaker's stale address that became ours is not.
			if fw := c.firmwareID(ctx, "127.0.0.1"); fw != "" && !strings.EqualFold(fw, m.DeviceID) {
				return m, fmt.Errorf("the saved address %s is this speaker's now, not %s's (addresses changed?), save the group again", m.IP, m.DeviceID)
			}
		}
		return m, nil
	}
	// The address is checked against every id the roster holds for that
	// speaker, not just the announced one. A two-chip chassis answers to two,
	// and the member almost certainly carries the firmware one: the guard a
	// few lines up already makes that allowance for THIS speaker, and its
	// absence here is what made the whole feature dead on those boxes.
	if m.IP != "" {
		if known := c.peerIDsAt(m.IP); len(known) > 0 && !idIn(known, m.DeviceID) {
			return m, fmt.Errorf("another speaker answers at %s now (addresses changed?), save the group again", m.IP)
		}
	}
	return m, nil
}

// peerIDsAt returns the ids the roster holds for ip, preferring the multi-id
// lookup and falling back to the single-id one so an older wiring still works.
func (c *httpClient) peerIDsAt(ip string) []string {
	if c.opts.PeerDeviceIDs != nil {
		out := make([]string, 0, 2)
		for _, id := range c.opts.PeerDeviceIDs(ip) {
			if id = strings.TrimSpace(id); id != "" {
				out = append(out, id)
			}
		}
		return out
	}
	if c.opts.PeerDeviceID == nil {
		return nil
	}
	if id := strings.TrimSpace(c.opts.PeerDeviceID(ip)); id != "" {
		return []string{id}
	}
	return nil
}

// idIn reports whether want is one of ids, case-insensitively.
func idIn(ids []string, want string) bool {
	want = strings.TrimSpace(want)
	if want == "" {
		return false
	}
	for _, id := range ids {
		if strings.EqualFold(id, want) {
			return true
		}
	}
	return false
}

// bases lists the base URLs to try for master, in order.
func (c *httpClient) bases(ctx context.Context, master Member) ([]string, error) {
	master, err := c.resolve(ctx, master)
	if err != nil {
		// The stored address now belongs to another speaker (or none): a
		// retry never helps, saving the group again does.
		return nil, withKind(KindMemberUnresolved, err)
	}
	if c.isSelf(master) {
		return []string{fmt.Sprintf("http://127.0.0.1:%d", c.opts.LocalPort)}, nil
	}
	ip := master.IP
	if ip == "" {
		return nil, withKind(KindMemberUnresolved, errors.New("the main speaker has no address"))
	}
	ports := []string{"17008", "8888"}
	if c.opts.PortHint != nil {
		if p := c.opts.PortHint(ip); p > 0 {
			hint := fmt.Sprint(p)
			ports = append([]string{hint}, ports...)
		}
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(ports))
	for _, p := range ports {
		if seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, "http://"+net.JoinHostPort(ip, p))
	}
	return out, nil
}

// do sends one request to the first base that answers with a non-404 status
// (a stock Bose web server on :8888 answers 404 for every agent path). The
// response body is read in full, capped, and returned with the status.
func (c *httpClient) do(ctx context.Context, master Member, method, path, body string, timeout time.Duration) (int, []byte, error) {
	code, b, _, err := c.doH(ctx, master, method, path, body, timeout)
	return code, b, err
}

// doH is do that also hands back the response headers (nil on error).
func (c *httpClient) doH(ctx context.Context, master Member, method, path, body string, timeout time.Duration) (int, []byte, http.Header, error) {
	bases, err := c.bases(ctx, master)
	if err != nil {
		return 0, nil, nil, err
	}
	client := &http.Client{Timeout: timeout}
	var lastErr error
	for _, base := range bases {
		var rdr io.Reader
		if body != "" {
			rdr = bytes.NewReader([]byte(body))
		}
		req, rerr := http.NewRequestWithContext(ctx, method, base+path, rdr)
		if rerr != nil {
			lastErr = rerr
			continue
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, derr := client.Do(req)
		if derr != nil {
			lastErr = derr
			if ctx.Err() != nil {
				break
			}
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			lastErr = fmt.Errorf("%s: 404", base)
			continue
		}
		return resp.StatusCode, b, resp.Header, nil
	}
	if lastErr == nil {
		lastErr = errors.New("no agent port answered")
	}
	return 0, nil, nil, lastErr
}

// IsSelf reports whether m is this speaker, so a press can tell a main speaker
// it reaches over loopback from one on the LAN (see Store.act).
func (c *httpClient) IsSelf(m Member) bool { return c.isSelf(m) }

// zoneAnswer is the subset of GET /api/box/zone the toggle needs.
type zoneAnswer struct {
	Master  string `json:"master"`
	Members []struct {
		DeviceID string `json:"deviceID"`
		IP       string `json:"ip"`
	} `json:"members"`
}

// liveZoneRetryDelay is the pause before the one retry of a zone read that
// timed out or came back as a gateway error. A var so tests need not wait.
var liveZoneRetryDelay = 1500 * time.Millisecond

// retryableZoneRead reports whether a failed zone read is worth one more try:
// the agent answered, but the firmware behind it did not (502/503/504). An
// agent that cannot be reached at all is not retried: every port was already
// tried, each with its full budget, and the press would only hang longer.
func retryableZoneRead(code int, err error) bool {
	if err != nil {
		return false
	}
	return code == http.StatusBadGateway || code == http.StatusServiceUnavailable || code == http.StatusGatewayTimeout
}

func (c *httpClient) LiveZone(ctx context.Context, master Member) (LiveZone, error) {
	code, b, err := c.do(ctx, master, http.MethodGet, "/api/box/zone", "", zoneReadTimeout)
	if (err != nil || code != http.StatusOK) && retryableZoneRead(code, err) && ctx.Err() == nil {
		// The Bose web server behind the agent stalls for seconds at a time
		// (a fleet-wide :8090 stall on several ST20s, 2026-10-27): one more
		// read after a short pause turns many of those presses into a group.
		select {
		case <-ctx.Done():
		case <-time.After(liveZoneRetryDelay):
			code, b, err = c.do(ctx, master, http.MethodGet, "/api/box/zone", "", zoneReadTimeout)
		}
	}
	if err != nil {
		return LiveZone{}, err
	}
	if code != http.StatusOK {
		return LiveZone{}, httpErr(code, b)
	}
	var za zoneAnswer
	if err := json.Unmarshal(b, &za); err != nil {
		return LiveZone{}, fmt.Errorf("zone answer: %w", err)
	}
	lz := LiveZone{Master: strings.TrimSpace(za.Master)}
	for _, m := range za.Members {
		lz.Members = append(lz.Members, Member{DeviceID: strings.TrimSpace(m.DeviceID), IP: strings.TrimSpace(m.IP)})
	}
	if lz.Master != "" {
		lz.SelfID = c.selfID(ctx, master)
	}
	return lz, nil
}

// selfID is the deviceID the main speaker's own firmware reports, read once
// per address and cached. "" when it cannot be read; the caller then relies
// on the template's id alone.
func (c *httpClient) selfID(ctx context.Context, master Member) string {
	master, err := c.resolve(ctx, master)
	if err != nil {
		return ""
	}
	host := master.IP
	if c.isSelf(master) {
		host = "127.0.0.1"
	}
	return c.firmwareID(ctx, host)
}

// firmwareID reads the deviceID the firmware at host reports (GET /info),
// once per host: the answer is cached, so a press costs one read the first
// time and none after that. "" when it cannot be read.
func (c *httpClient) firmwareID(ctx context.Context, host string) string {
	if host == "" {
		return ""
	}
	c.mu.Lock()
	id, ok := c.selfIDs[host]
	c.mu.Unlock()
	if ok {
		return id
	}
	ictx, cancel := context.WithTimeout(ctx, infoTimeout)
	defer cancel()
	info, err := boxapi.New(host).GetInfo(ictx)
	if err != nil {
		return ""
	}
	id = strings.TrimSpace(info.DeviceID)
	if id != "" {
		c.mu.Lock()
		c.selfIDs[host] = id
		c.mu.Unlock()
	}
	return id
}

// formBody mirrors the desktop app's ZoneSpec: the agent resolves the real
// deviceIDs itself, and mode is native (the mirror switch is gone from the
// app).
type formBody struct {
	Master    wireMember   `json:"master"`
	Slaves    []wireMember `json:"slaves"`
	Name      string       `json:"name"`
	Stereo    bool         `json:"stereo"`
	Mode      string       `json:"mode"`
	Permanent bool         `json:"permanent"`
	// DefineOnly stores a permanent group without forming it now.
	DefineOnly bool `json:"defineOnly,omitempty"`
}

type wireMember struct {
	DeviceID string `json:"deviceID"`
	IP       string `json:"ip"`
}

func (c *httpClient) Form(ctx context.Context, tpl Template) (bool, error) {
	return c.form(ctx, tpl, false)
}

// Define stores tpl as the main speaker's permanent group (see MasterClient).
func (c *httpClient) Define(ctx context.Context, tpl Template) error {
	tpl.Permanent = true
	_, err := c.form(ctx, tpl, true)
	return err
}

// Undefine deletes the main speaker's saved permanent group and leaves the
// speakers playing. The name goes along so that a permanent group set up in
// the app since then, under another name, is not the one deleted.
func (c *httpClient) Undefine(ctx context.Context, tpl Template) error {
	q := url.Values{"forget": {"1"}, "keep": {"1"}, "name": {tpl.Name}}
	code, rb, err := c.do(ctx, tpl.Master, http.MethodDelete, "/api/box/zone?"+q.Encode(), "", dissolveTimeout)
	if err != nil {
		return err
	}
	if code != http.StatusOK {
		return httpErr(code, rb)
	}
	return okOrError(rb)
}

func (c *httpClient) form(ctx context.Context, tpl Template, defineOnly bool) (bool, error) {
	// The main speaker enrols each member from whatever box answers at the
	// member's address, so the members are resolved to their current
	// addresses the same way the main speaker is, and a member whose stored
	// address now belongs to another speaker stops the form.
	master, err := c.resolve(ctx, tpl.Master)
	if err != nil {
		return false, withKind(KindMemberUnresolved, fmt.Errorf("main speaker: %w", err))
	}
	body := formBody{
		Master:    wireMember{DeviceID: master.DeviceID, IP: master.IP},
		Name:      tpl.Name,
		Mode:      "native",
		Permanent: tpl.Permanent,

		DefineOnly: defineOnly,
	}
	for _, m := range tpl.Members {
		rm, err := c.resolve(ctx, m)
		if err != nil {
			// The commonest way a press does nothing at all, and the one that
			// leaves dissolving working: dissolve never resolves a member.
			return false, withKind(KindMemberUnresolved, fmt.Errorf("member %s: %w", memberLabel(m), err))
		}
		body.Slaves = append(body.Slaves, wireMember{DeviceID: rm.DeviceID, IP: rm.IP})
	}
	b, _ := json.Marshal(body)
	code, rb, err := c.do(ctx, tpl.Master, http.MethodPost, "/api/box/zone", string(b), formTimeout)
	if err != nil {
		return false, withKind(KindMasterUnresponsive, fmt.Errorf("reaching the main speaker: %w", err))
	}
	if code != http.StatusOK {
		return false, httpErr(code, rb)
	}
	return formAnswer(rb)
}

// memberLabel names a member the way a reader can match it to the app: its
// name when the template carries one, its address otherwise.
func memberLabel(m Member) string {
	switch {
	case strings.TrimSpace(m.Name) != "":
		return strings.TrimSpace(m.Name)
	case m.IP != "":
		return m.IP
	default:
		return m.DeviceID
	}
}

func (c *httpClient) Dissolve(ctx context.Context, master Member) error {
	code, rb, err := c.do(ctx, master, http.MethodDelete, "/api/box/zone", "", dissolveTimeout)
	if err != nil {
		return err
	}
	if code != http.StatusOK {
		return httpErr(code, rb)
	}
	return okOrError(rb)
}

// Idle reads the main speaker's now-playing (GET /api/status proxies the
// firmware's XML) and reports true unless it is playing or buffering. A
// paused speaker counts as idle: the press is meant to end in music.
//
// While the firmware does not answer, the agent serves the last now-playing it
// had and marks it X-STR-Status-Stale. A stale body that says the speaker
// plays is still the best estimate: read as idle, the press re-pushed the last
// STR station over whatever the speaker was playing (Bluetooth, AUX, Spotify).
// A stale body that does not say it plays proves nothing either way, so that
// one counts as unknown, which the caller treats as idle.
func (c *httpClient) Idle(ctx context.Context, master Member) (bool, error) {
	code, b, hdr, err := c.doH(ctx, master, http.MethodGet, "/api/status", "", zoneReadTimeout)
	if err != nil {
		return true, err
	}
	if code != http.StatusOK {
		return true, httpErr(code, b)
	}
	s := string(b)
	busy := strings.Contains(s, "PLAY_STATE") || strings.Contains(s, "BUFFERING_STATE")
	if !busy && hdr.Get("X-STR-Status-Stale") == "1" {
		return true, errors.New("the speaker's now-playing is stale (its web server is not answering)")
	}
	return !busy, nil
}

func (c *httpClient) PlayLast(ctx context.Context, master Member) error {
	code, rb, err := c.do(ctx, master, http.MethodPost, "/api/box/power", `{"on":true}`, playLastTimeout)
	if err != nil {
		return err
	}
	if code != http.StatusOK {
		return httpErr(code, rb)
	}
	return nil
}

// formAnswer is okOrError plus the one extra field the form answer carries:
// "deferred", set when a permanent template was stored for the next play
// rather than wired now. Same parse, so a failure still reads identically.
func formAnswer(b []byte) (bool, error) {
	if err := okOrError(b); err != nil {
		return false, err
	}
	var r struct {
		Deferred bool `json:"deferred"`
	}
	_ = json.Unmarshal(b, &r)
	return r.Deferred, nil
}

// okOrError turns the zone endpoints' {"ok":false,"error":"..."} answers into
// an error; any other JSON answer is success. A body that is not JSON is an
// error too: an agent that predates an endpoint answers its index page with
// 200, which must not pass as a formed group.
func okOrError(b []byte) error {
	var r struct {
		OK          *bool  `json:"ok"`
		Error       string `json:"error"`
		SwitchedOff bool   `json:"switchedOff"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return errors.New("the main speaker's agent gave an unexpected answer (older STR version?)")
	}
	if r.OK == nil || *r.OK {
		return nil
	}
	if r.Error == "" {
		r.Error = "the speaker reported failure"
	}
	if r.SwitchedOff {
		return withKind(KindSwitchedOff, errors.New(r.Error))
	}
	return errors.New(r.Error)
}

func httpErr(code int, b []byte) error {
	msg := strings.TrimSpace(string(b))
	if len(msg) > 200 {
		msg = msg[:200]
	}
	if msg == "" {
		return fmt.Errorf("http %d", code)
	}
	return fmt.Errorf("http %d: %s", code, msg)
}
