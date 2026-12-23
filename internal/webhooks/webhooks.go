// Package webhooks holds user-configured HTTP requests that STR fires when a
// box trigger occurs. The first use was the remote's thumbs keys: the gabbo bus
// only emits a generic <userActivityUpdate/> for them (no up/down identity), so
// the first release fired one shared "thumb" action off a "lone" user activity
// (see internal/boxws for that heuristic, kept as the fallback). Since the
// speaker's own key trace is read (internal/boxlog), the lower remote keys and
// play/pause are separate triggers with their real identity.
//
// The config is persisted on NAND so it survives a stick removal, the same
// place the agent keeps its other durable state.
package webhooks

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/JRpersonal/streborn/internal/atomicfile"
	"github.com/JRpersonal/streborn/internal/netutil"
)

// ViaHeader is what every outbound webhook request carries. A proxy header
// makes every STR agent treat the request as not coming from the LAN
// directly (internal/webui isLocalRequest), so a webhook pointed at an STR
// speaker reaches only its open endpoints, never a LAN-only one.
const ViaHeader = "1.1 str-webhook"

// Action is one configured trigger action. Type selects the transport: an HTTP
// request (the original and default), a generic UDP packet, or a Wake-on-LAN
// magic packet. Keeping UDP generic (host/port/payload) lets users wire up their
// own UDP integrations (OSC, custom devices, home automation) without STR having
// to add each one; WoL is just the turnkey convenience layered on top (#187).
type Action struct {
	// Enabled gates firing without losing the configuration.
	Enabled bool `json:"enabled"`
	// Type is "http" (default when empty), "udp", or "wol".
	Type string `json:"type,omitempty"`
	// Note is the user's own words for what the action does ("Turns the
	// living-room lamp on"), shown in the app's overview so a speaker with
	// several keys bound stays readable. Plain text, at most NoteMaxRunes;
	// SanitizeNote cleans it on every save. Never sent anywhere.
	Note string `json:"note,omitempty"`

	// --- http ---
	// Method defaults to GET when empty.
	Method string `json:"method,omitempty"`
	// URL is the full request target (http/https). Required for an http action.
	URL string `json:"url,omitempty"`
	// Body is an optional request body (sent for non-GET methods).
	Body string `json:"body,omitempty"`
	// ContentType sets the Content-Type header when a body is sent.
	ContentType string `json:"content_type,omitempty"`

	// --- udp (generic) ---
	// Host/Port are the UDP target. Payload is the data, decoded per PayloadEnc
	// ("text" default, "hex", or "base64") before sending.
	Host       string `json:"host,omitempty"`
	Port       int    `json:"port,omitempty"`
	Payload    string `json:"payload,omitempty"`
	PayloadEnc string `json:"payload_enc,omitempty"`

	// --- wol ---
	// MAC is the target machine's hardware address (any common separator). The
	// magic packet is broadcast to Host:Port, defaulting to 255.255.255.255:9.
	MAC string `json:"mac,omitempty"`
}

// Configured reports whether the action has the fields its Type needs to fire.
// Replaces the old URL-only check so a udp/wol action (no URL) is not treated as
// unconfigured.
func (a Action) Configured() bool {
	switch a.Type {
	case "udp":
		return a.Host != "" && a.Port > 0
	case "wol":
		// A MAC that cannot be parsed never fires, so it does not count as
		// configured: it lit the key on the remote map and made the group-key
		// section warn about a webhook that could not do anything (2026-10-27).
		return ValidWOLMAC(a.MAC)
	default: // "" / "http"
		return a.URL != ""
	}
}

// ValidWOLMAC reports whether mac is a 6-byte hardware address the magic
// packet can carry, in any separator form net.ParseMAC accepts.
func ValidWOLMAC(mac string) bool {
	hw, err := net.ParseMAC(strings.TrimSpace(mac))
	return err == nil && len(hw) == 6
}

// InvalidError is a config Validate refused; the HTTP handler answers it 400.
type InvalidError struct {
	// Entry is the refused entry: "thumb" for the shared thumbs action, else
	// the per-key trigger id.
	Entry string
	MAC   string
}

func (e *InvalidError) Error() string {
	name := e.Entry
	if name == "thumb" {
		name = "thumbs keys"
	}
	return fmt.Sprintf("%s: %q is not a valid Wake-on-LAN address (six pairs like AA:BB:CC:DD:EE:FF)", name, e.MAC)
}

// Validate refuses an ENABLED Wake-on-LAN action whose address cannot be
// parsed, so the mistake shows when saving instead of as a silent failure on
// every key press. A disabled one passes: switching a broken entry off must
// always be possible.
func (c Config) Validate() error { return c.ValidateChanges(Config{}) }

// ValidateChanges is Validate for the entries that differ from prev only. The
// app saves the whole config at once, so a broken entry stored before
// validation existed would otherwise block saving every other key until the
// user found and fixed it (2026-10-27).
func (c Config) ValidateChanges(prev Config) error {
	same := func(a, b Action) bool { return a.Enabled == b.Enabled && a.Type == b.Type && a.MAC == b.MAC }
	check := func(name string, a, old Action) error {
		if same(a, old) {
			return nil
		}
		if a.Enabled && a.Type == "wol" && strings.TrimSpace(a.MAC) != "" && !ValidWOLMAC(a.MAC) {
			return &InvalidError{Entry: name, MAC: a.MAC}
		}
		return nil
	}
	if err := check("thumb", c.Thumb, prev.Thumb); err != nil {
		return err
	}
	for id, t := range c.Buttons {
		if err := check(id, t.Action, prev.Buttons[id].Action); err != nil {
			return err
		}
	}
	return nil
}

// Webhook interaction modes for the per-remote-key buttons.
const (
	// ModeAdditional: the box's normal reaction still happens (preset plays, AUX
	// switches input, power toggles) AND the webhook fires. The default.
	ModeAdditional = "additional"
	// ModeReplace: only the webhook fires, not the box's normal reaction.
	// Honored ONLY for preset keys 1-6, where STR drives the playback and can
	// withhold it (the user also clears the STR preset for that slot). For aux
	// and power the firmware switches input / toggles power regardless of STR,
	// so replace degrades to additional there.
	ModeReplace = "replace"
)

// Trigger is one configured action plus how it interacts with the box's own
// reaction to the key press. Used for the per-remote-key buttons.
type Trigger struct {
	Action
	Mode string `json:"mode,omitempty"`
}

// Per-key trigger ids fed by the speaker's own key trace (internal/boxlog).
// Unlike the preset/aux/power buttons these are additional-only: STR cannot
// withhold the firmware's reaction to a transport key, and in standby there is
// none to withhold.
const (
	KeyPrev       = "prev"
	KeyNext       = "next"
	KeyThumbsUp   = "thumbsUp"
	KeyThumbsDown = "thumbsDown"
	KeyPlayPause  = "playPause"
)

// keyTriggerByName maps the firmware's KEY_VAL_* names onto trigger ids. Play
// and Pause fold into playPause: the SoundTouch remote has a single key for
// both, and a network client sending a bare PLAY means the same intent.
var keyTriggerByName = map[string]string{
	"PREV_TRACK":  KeyPrev,
	"NEXT_TRACK":  KeyNext,
	"THUMBS_UP":   KeyThumbsUp,
	"THUMBS_DOWN": KeyThumbsDown,
	"PLAY_PAUSE":  KeyPlayPause,
	"PLAY":        KeyPlayPause,
	"PAUSE":       KeyPlayPause,
}

// KeyTriggerID returns the trigger id for a firmware key name, or "" for a
// key that has no webhook trigger (volume, presets, power and aux keep their
// own paths).
func KeyTriggerID(keyName string) string {
	return keyTriggerByName[keyName]
}

// Config is the full webhook configuration. Thumb is a dedicated field for
// on-disk back-compat with the first release, which only had the thumbs trigger.
// Buttons holds the per-remote-key triggers added later, keyed by id:
// "preset1".."preset6", "aux", "power", and since the key trace also "prev",
// "next", "thumbsUp", "thumbsDown", "playPause".
type Config struct {
	Thumb   Action             `json:"thumb"`
	Buttons map[string]Trigger `json:"buttons,omitempty"`
}

// Store is a NAND-persisted Config with a mutex and an HTTP client for firing.
type Store struct {
	path   string
	logger *slog.Logger

	mu  sync.RWMutex
	cfg Config

	client *http.Client

	// fireMu serializes fires and enforces a minimum gap PER trigger id so a
	// burst on one key fires the target once, while different keys stay
	// independent.
	fireMu     sync.Mutex
	lastFireAt map[string]time.Time
}

// Load reads the config from path (missing file is fine: empty config).
func Load(path string, logger *slog.Logger) (*Store, error) {
	if logger == nil {
		logger = slog.Default()
	}
	s := &Store{
		path:       path,
		logger:     logger,
		client:     netutil.OutboundClient(8 * time.Second),
		lastFireAt: make(map[string]time.Time),
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return s, fmt.Errorf("read webhooks config: %w", err)
	}
	if len(b) == 0 {
		return s, nil
	}
	if err := json.Unmarshal(b, &s.cfg); err != nil {
		return s, fmt.Errorf("parse webhooks config: %w", err)
	}
	return s, nil
}

// SetHTTPClient replaces the client webhooks are fired with. For tests whose
// target listens on loopback, which the default client refuses.
func (s *Store) SetHTTPClient(c *http.Client) {
	s.client = c
}

// Get returns a copy of the current config.
func (s *Store) Get() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

// Set replaces the config and persists it atomically.
// Only entries that changed are validated (see ValidateChanges); a refusal is
// an *InvalidError. Notes are cleaned (SanitizeNote) before they are kept.
func (s *Store) Set(c Config) error {
	s.mu.Lock()
	return s.setLocked(c)
}

// setLocked is Set with s.mu already held; it releases it.
func (s *Store) setLocked(c Config) error {
	c = c.withCleanNotes()
	if err := c.ValidateChanges(s.cfg); err != nil {
		s.mu.Unlock()
		return err
	}
	s.cfg = c
	s.mu.Unlock()
	return s.save(c)
}

// SetJSON replaces the config with the JSON document body, the way the PUT
// handler receives it. An entry that comes without a "note" field keeps the
// note it has now: an app or integration from before notes existed writes
// the whole document back without them, and that must not wipe what the
// user wrote. A present "note" (also an empty one) replaces it. An entry left
// out altogether is removed as before, its note with it.
func (s *Store) SetJSON(body []byte) error {
	var c Config
	if err := json.Unmarshal(body, &c); err != nil {
		return &DecodeError{Err: err}
	}
	// Which entries carry a "note" field. The shape was already accepted
	// above, so this second read only looks at field names.
	var raw struct {
		Thumb   map[string]json.RawMessage            `json:"thumb"`
		Buttons map[string]map[string]json.RawMessage `json:"buttons"`
	}
	_ = json.Unmarshal(body, &raw)
	s.mu.Lock()
	prev := s.cfg
	if raw.Thumb != nil {
		if _, ok := raw.Thumb["note"]; !ok {
			c.Thumb.Note = prev.Thumb.Note
		}
	}
	for id, t := range c.Buttons {
		if _, ok := raw.Buttons[id]["note"]; ok {
			continue
		}
		if old, had := prev.Buttons[id]; had && old.Note != "" {
			t.Note = old.Note
			c.Buttons[id] = t
		}
	}
	return s.setLocked(c)
}

// DecodeError is a body SetJSON could not read as a webhook config; the HTTP
// handler answers it 400.
type DecodeError struct{ Err error }

func (e *DecodeError) Error() string { return "invalid json: " + e.Err.Error() }

func (e *DecodeError) Unwrap() error { return e.Err }

// NoteMaxRunes is the longest note kept, in characters: one line in the
// app's overview.
const NoteMaxRunes = 120

// SanitizeNote makes a user's note safe to keep and show anywhere: plain
// text on one line. Control characters (line breaks included) become spaces,
// angle brackets go (so no markup survives even where a page forgets to
// escape), runs of white space shrink to one, and the result is trimmed and
// cut to NoteMaxRunes characters.
func SanitizeNote(s string) string {
	if s == "" {
		return ""
	}
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}
	var b strings.Builder
	space := false
	n := 0
	for _, r := range s {
		if r == '<' || r == '>' {
			continue
		}
		if unicode.IsSpace(r) || unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			space = true
			continue
		}
		if unicode.Is(unicode.Cf, r) {
			// Invisible format characters (bidi overrides, zero-width
			// joiners used to spoof text) have no place in a label.
			continue
		}
		if space && n > 0 {
			if n+1 >= NoteMaxRunes {
				break
			}
			b.WriteByte(' ')
			n++
		}
		space = false
		if n >= NoteMaxRunes {
			break
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}

// withCleanNotes is c with every note passed through SanitizeNote. The
// Buttons map is copied, never changed in place: it may be the caller's.
func (c Config) withCleanNotes() Config {
	c.Thumb.Note = SanitizeNote(c.Thumb.Note)
	if c.Buttons != nil {
		out := make(map[string]Trigger, len(c.Buttons))
		for id, t := range c.Buttons {
			t.Note = SanitizeNote(t.Note)
			out[id] = t
		}
		c.Buttons = out
	}
	return c
}

func (s *Store) save(c Config) error {
	if s.path == "" {
		return nil
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	// Durable write (fsync + rename): a plain write+rename can leave the file at
	// 0 bytes after a speaker's standby power-cut.
	if err := atomicfile.WriteFile(s.path, b, 0o644); err != nil {
		return err
	}
	return nil
}

// rateLimited reports whether id fired within the last 2s, recording now as the
// last fire when it returns false. Per-id so a burst on one key fires once while
// different keys stay independent.
func (s *Store) rateLimited(id string) bool {
	s.fireMu.Lock()
	defer s.fireMu.Unlock()
	if last, ok := s.lastFireAt[id]; ok && time.Since(last) < 2*time.Second {
		return true
	}
	s.lastFireAt[id] = time.Now()
	return false
}

// FireThumb fires the configured thumb action if enabled. Rate-limited per id.
// Runs the request in the caller's context; errors are logged, not returned,
// because the caller is an event handler with nowhere to surface them.
func (s *Store) FireThumb(ctx context.Context) {
	s.mu.RLock()
	a := s.cfg.Thumb
	s.mu.RUnlock()
	if !a.Enabled || !a.Configured() {
		return
	}
	if s.rateLimited("thumb") {
		s.logger.Debug("webhook thumb: suppressed (rate limit)")
		return
	}
	s.fire(ctx, a)
}

// Button returns the configured trigger for id ("preset1".."preset6", "aux",
// "power") only when it exists, is enabled, and has a URL.
func (s *Store) Button(id string) (Trigger, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	t, ok := s.cfg.Buttons[id]
	if !ok || !t.Enabled || !t.Configured() {
		return Trigger{}, false
	}
	return t, true
}

// ButtonReplaceEnabled reports whether id has an enabled webhook in replace
// mode, i.e. the caller should withhold the box's normal reaction. Only
// meaningful for preset keys; aux/power callers ignore it.
func (s *Store) ButtonReplaceEnabled(id string) bool {
	t, ok := s.Button(id)
	return ok && t.Mode == ModeReplace
}

// ReplacePresetSlots returns the preset key slots (1..6) that carry an enabled
// webhook in replace mode, ascending. The preset reconcile needs the whole set
// at once to decide which keys must hold a placeholder so the box reports their
// press at all (#536); asking per slot would mean six lock round-trips per pass.
// A nil Store answers nil, so a caller that has no webhook config stays simple.
func (s *Store) ReplacePresetSlots() []int {
	if s == nil {
		return nil
	}
	var slots []int
	for slot := 1; slot <= 6; slot++ {
		if s.ButtonReplaceEnabled(fmt.Sprintf("preset%d", slot)) {
			slots = append(slots, slot)
		}
	}
	return slots
}

// PresetSlots returns the preset key slots (1..6) that carry an enabled
// webhook in ANY mode, ascending. A key with nothing on it is refused by the
// speaker and never reports its press, so the reconcile keeps a placeholder on
// every such key that has a webhook behind it, additional mode included
// (#536, #1910). A nil Store answers nil.
func (s *Store) PresetSlots() []int {
	if s == nil {
		return nil
	}
	var slots []int
	for slot := 1; slot <= 6; slot++ {
		if _, ok := s.Button(fmt.Sprintf("preset%d", slot)); ok {
			slots = append(slots, slot)
		}
	}
	return slots
}

// FireButton fires the webhook configured for id if enabled. Rate-limited per
// id. Returns whether a configured+enabled action existed, so the caller can
// log a press even when it was rate-limited.
func (s *Store) FireButton(ctx context.Context, id string) bool {
	t, ok := s.Button(id)
	if !ok {
		return false
	}
	if s.rateLimited(id) {
		s.logger.Debug("webhook button: suppressed (rate limit)", "id", id)
		return true
	}
	s.fire(ctx, t.Action)
	return true
}

// FireKey fires the trigger for a per-key id from the speaker's key trace.
// A thumbs key without its own trigger falls back to the legacy shared thumbs
// action, so a setup made before the keys were distinguishable keeps working.
// Returns the id that fired ("" when nothing was configured); a rate-limited
// press still reports its id so the caller can log the press.
func (s *Store) FireKey(ctx context.Context, id string) string {
	if s == nil {
		return ""
	}
	if s.FireButton(ctx, id) {
		return id
	}
	if id == KeyThumbsUp || id == KeyThumbsDown {
		s.mu.RLock()
		a := s.cfg.Thumb
		s.mu.RUnlock()
		if a.Enabled && a.Configured() {
			s.FireThumb(ctx)
			return "thumb"
		}
	}
	return ""
}

// KeyConfigured reports whether a press of the per-key id would fire a
// webhook: the key's own trigger, or for a thumbs key the legacy shared
// thumbs action. nil-safe.
func (s *Store) KeyConfigured(id string) bool {
	if s == nil {
		return false
	}
	if _, ok := s.Button(id); ok {
		return true
	}
	if id != KeyThumbsUp && id != KeyThumbsDown {
		return false
	}
	s.mu.RLock()
	a := s.cfg.Thumb
	s.mu.RUnlock()
	return a.Enabled && a.Configured()
}

// Fire runs a single action immediately (used by the manual test endpoint).
func (s *Store) Fire(ctx context.Context, a Action) (int, error) {
	return s.fireOnce(ctx, a)
}

// target returns a short human label for the action's destination, for logging.
// Of a web address only the server: the path or the query of a webhook is its
// password (Home Assistant's /api/webhook/<id>), and the log goes into
// diagnostic files people post in public.
func (a Action) target() string {
	switch a.Type {
	case "udp":
		return fmt.Sprintf("udp %s:%d", a.Host, a.Port)
	case "wol":
		return "wol " + a.MAC
	default:
		u, err := url.Parse(a.URL)
		if err != nil || u.Host == "" {
			return "http (address not readable)"
		}
		return u.Scheme + "://" + u.Host
	}
}

// logError is err without the full address net/http puts in front of it.
func logError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

func (s *Store) fire(ctx context.Context, a Action) {
	code, err := s.fireOnce(ctx, a)
	if err != nil {
		s.logger.Warn("webhook fire failed", "target", a.target(), "err", logError(err))
		return
	}
	s.logger.Info("webhook fired", "target", a.target(), "status", code)
}

// fireOnce dispatches on the action transport and returns a result code (the
// HTTP status for http; the bytes sent for udp/wol) plus an error.
func (s *Store) fireOnce(ctx context.Context, a Action) (int, error) {
	switch a.Type {
	case "udp":
		return fireUDP(a)
	case "wol":
		return fireWOL(a)
	default: // "" / "http"
		return s.fireHTTP(ctx, a)
	}
}

func (s *Store) fireHTTP(ctx context.Context, a Action) (int, error) {
	method := a.Method
	if method == "" {
		method = http.MethodGet
	}
	var body io.Reader
	if a.Body != "" && method != http.MethodGet {
		body = bytes.NewReader([]byte(a.Body))
	}
	req, err := http.NewRequestWithContext(ctx, method, a.URL, body)
	if err != nil {
		return 0, err
	}
	if a.Body != "" && method != http.MethodGet {
		ct := a.ContentType
		if ct == "" {
			ct = "application/json"
		}
		req.Header.Set("Content-Type", ct)
	}
	req.Header.Set("Via", ViaHeader)
	resp, err := s.client.Do(req)
	if err != nil {
		var b *netutil.BlockedTargetError
		if errors.As(err, &b) {
			return 0, fmt.Errorf("webhook target %s refused: a webhook may not call this speaker itself or a loopback, link-local or multicast address", b.IP)
		}
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return resp.StatusCode, nil
}

// fireUDP sends a single generic UDP packet to Host:Port. Payload is decoded per
// PayloadEnc so users can send text, hex, or base64. Returns bytes sent.
func fireUDP(a Action) (int, error) {
	if a.Host == "" || a.Port <= 0 {
		return 0, fmt.Errorf("udp: host and port required")
	}
	payload, err := decodePayload(a.Payload, a.PayloadEnc)
	if err != nil {
		return 0, err
	}
	return sendUDPPacket(a.Host, a.Port, payload)
}

// checkUDPTarget refuses a UDP or Wake-on-LAN destination that is the speaker
// itself: loopback, the unspecified address, a link-local unicast address, or
// one of its own interface addresses. Broadcast (255.255.255.255 or the
// subnet's), multicast and every other device on the LAN stay allowed, so a
// Wake-on-LAN broadcast keeps working.
func checkUDPTarget(ip net.IP) error {
	if ip == nil {
		return fmt.Errorf("udp: no target address")
	}
	if ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || netutil.IsOwnAddress(ip) {
		return fmt.Errorf("udp: target %s refused: a webhook may not send to this speaker itself", ip)
	}
	return nil
}

// fireWOL sends a Wake-on-LAN magic packet (6x 0xFF then the MAC repeated 16
// times) to the target, broadcast to 255.255.255.255:9 by default. Returns bytes
// sent. The speaker is on the LAN, so it is the right place to emit it (#187).
func fireWOL(a Action) (int, error) {
	mac, err := net.ParseMAC(strings.TrimSpace(a.MAC))
	if err != nil {
		return 0, fmt.Errorf("wol: invalid MAC %q", a.MAC)
	}
	packet, err := buildMagicPacket(mac)
	if err != nil {
		return 0, fmt.Errorf("wol: invalid MAC %q", a.MAC)
	}
	host := a.Host
	if host == "" {
		host = "255.255.255.255"
	}
	port := a.Port
	if port <= 0 {
		port = 9
	}
	return sendUDPPacket(host, port, packet)
}

// buildMagicPacket builds the 102-byte Wake-on-LAN magic packet: 6 bytes of
// 0xFF followed by the 6-byte MAC repeated 16 times. A MAC that is not exactly
// 6 bytes is rejected (net.ParseMAC also accepts 8- and 20-byte forms, which
// have no WoL meaning).
func buildMagicPacket(mac net.HardwareAddr) ([]byte, error) {
	if len(mac) != 6 {
		return nil, fmt.Errorf("wol: MAC must be 6 bytes, got %d", len(mac))
	}
	packet := make([]byte, 0, 102)
	for i := 0; i < 6; i++ {
		packet = append(packet, 0xFF)
	}
	for i := 0; i < 16; i++ {
		packet = append(packet, mac...)
	}
	return packet, nil
}

// decodePayload turns the configured payload string into bytes per enc:
// "" / "text" = literal UTF-8, "hex" = hex digits (whitespace/colons ignored),
// "base64" = standard base64.
func decodePayload(payload, enc string) ([]byte, error) {
	switch strings.ToLower(strings.TrimSpace(enc)) {
	case "hex":
		clean := strings.NewReplacer(" ", "", "\t", "", "\n", "", ":", "", "-", "").Replace(payload)
		return hex.DecodeString(clean)
	case "base64":
		return base64.StdEncoding.DecodeString(strings.TrimSpace(payload))
	default:
		return []byte(payload), nil
	}
}
