// Package anonymise strips personal data out of text that leaves a machine:
// diagnostic bundles, copyable failure reports, and the speaker's own debug
// state when a phone asks for it.
//
// It lives at the top level rather than under internal/ because the desktop app
// is a separate Go module and Go forbids importing another module's internal/.
// discovery/, dlna/ and sticksetup/ are here for the same reason.
//
// One implementation, two callers, on purpose. It used to live in the desktop
// app alone, on the assumption that the app was the only thing that ever
// exported this text. The speaker's phone remote grew a diagnostic button that
// fetches /api/debug/state and saves it directly, that assumption stopped being
// true, and 32 of the 36 files people attached to public issues that way
// carried their real LAN addresses and MAC addresses. Copying the regex list
// into the agent would have set up the next drift; the comment above
// ScrubIdentities already warned about exactly that.
//
// The hashes are SHA256 prefixes over a salt the exporting machine keeps and
// never ships. Within one exporter the old property holds, so the same speaker
// carries the same DEV# across reports months apart. Between the two exporters
// the tokens differ, because the PC and the speaker each hold their own salt,
// and that is the price of the tokens no longer being reversible: a MAC was a
// 24-bit sweep, about 25 seconds, and a list of common room names recovered 14%
// of the speaker names in a 72-bundle corpus (#971).
package anonymise

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// === Sanitization ===

var ipv4Regex = byLine(`\b\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}\b`, 0, anyDigit+"."+anyDigit+"."+anyDigit+"|"+anyDigit+"."+anyDigit+anyDigit+"."+anyDigit+"|"+anyDigit+"."+anyDigit+anyDigit+anyDigit+"."+anyDigit)
var macRegex = byLine(`(?i)\b([0-9A-F]{2}[:-]){5}[0-9A-F]{2}\b`, 0, anyHex+anyHex+anySep+anyHex+anyHex+anySep+anyHex+anyHex+anySep+anyHex+anyHex+anySep+anyHex+anyHex+anySep+anyHex+anyHex)

// hexRunRegex matches a whole run of hex digits and dashes rather than a bare
// 12-hex group, because the group alone cannot see what it is sitting in.
//
// The old pattern was a blind 12-hex match, and a UUID ends in exactly that:
// the last group of 5435f503-c9e0-4ac0-ac67-58d3491f4b1a was cut out and
// replaced with a DEV# token while the rest of the UUID stayed, in two field
// families across the 72-bundle corpus in #971. That destroys the one value the
// media-server analysis is read for (#733, a server that regenerates its UUID)
// and it invents device keys that merge unrelated households.
//
// Matching the run and deciding in Go fixes both directions at once, including
// the case a naive "leave anything with a dash alone" rule would have broken: a
// Bose speaker's UPnP UDN is BO5EBO5E-F00D-F00D-FEED-<the MAC>, so its last
// group must still be hashed, and hashed to the same token as the deviceID
// beside it.
var hexRunRegex = byLine(`(?i)\b[0-9A-F][0-9A-F-]*[0-9A-F]\b`, 0, anyHex+anyHex+anyHex+anyHex+anyHex+anyHex+anyHex+anyHex+anyHex+anyHex+anyHex+anyHex)

// uuidShapeRegex is the 8-4-4-4-12 form.
var uuidShapeRegex = regexp.MustCompile(`(?i)^[0-9A-F]{8}(-[0-9A-F]{4}){3}-[0-9A-F]{12}$`)

// boseUDNPrefix is the fixed head of a SoundTouch speaker's UPnP UDN. What
// follows the last dash is the MAC, so that group is a device identifier and
// nothing else in the UUID is.
const boseUDNPrefix = "BO5EBO5E-F00D-F00D-FEED-"

// scrubHexRuns hashes the hardware identifiers in s and leaves the rest of
// every run it finds intact.
func scrubHexRuns(s string) string {
	return hexRunRegex.ReplaceAllStringFunc(s, func(m string) string {
		if !strings.Contains(m, "-") {
			// A bare 12-hex token is a Bose deviceID, which is the speaker MAC.
			if len(m) == 12 {
				return "DEV#" + hashShort(m)
			}
			return m
		}
		if !uuidShapeRegex.MatchString(m) {
			// Not a UUID, so nothing here says the whole run is one identifier.
			// Any 12-hex GROUP inside it still is one, and the rest of the run
			// survives: that is what the old pattern got right and what a plain
			// "leave anything dashed alone" rule would have thrown away.
			parts := strings.Split(m, "-")
			for i, g := range parts {
				if len(g) == 12 {
					parts[i] = "DEV#" + hashShort(g)
				}
			}
			return strings.Join(parts, "-")
		}
		if strings.EqualFold(m[:len(boseUDNPrefix)], boseUDNPrefix) {
			// Keep the prefix readable and hash the MAC. The token equals the
			// deviceID token elsewhere in the same bundle, which is how a reader
			// sees that the UDN and the device are one speaker.
			return m[:len(boseUDNPrefix)] + "DEV#" + hashShort(m[len(boseUDNPrefix):])
		}
		// Any other UUID belongs to the user's equipment (a media server, a
		// renderer) and is hashed WHOLE, so two bundles can still be compared on
		// it without a fragment of it being published.
		return "UUID#" + hashShort(strings.ToLower(m))
	})
}

// ssidRedactRegex is the SINGLE pass that removes network names and Wi-Fi
// secrets from anything leaving the host. One pass, not three, because the
// marker it writes contains the word "ssid" itself: a second pattern run over
// the result matches its own output and mangles it ("<<SSID-REDACTED>").
//
// Three shapes, in order of specificity:
//
//  1. key="value" - how the firmware echoes a profile back
//     (<profile ssid="Home Network 5G" password="..." />). The bare form below
//     truncates such a value at its first space, so the tail of any network
//     name containing a space used to ship in clear.
//  2. seeding 'value' - the box's boot script logs the Wi-Fi failover seed
//     with the network name in single quotes and no "ssid" token anywhere on
//     the line, so nothing caught it. A real household network name shipped
//     inside a user's bundle that way (found 2026-08-22), against the bundle
//     README's promise that SSIDs and Wi-Fi passwords never leave the host.
//     The boot script no longer logs the name, but a speaker on an older agent
//     already has the line on its NAND and hands it to the next bundle.
//  3. the bare key form, which is what the original pattern covered.
//
// Deliberately narrow: only these shapes. A general "anything in quotes" rule
// would gut radio station names and preset labels, which are what a bundle is
// usually read for.
// The marker is the FIRST alternative on purpose. It contains the word "ssid"
// itself, so without it the bare-key alternative matches INSIDE an already
// redacted marker and grows a "<" on every pass ("<<SSID-REDACTED>"). Text does
// go through this more than once: sanitizeLog and anonymizeText both call
// scrubPII, and nested structures are walked field by field. Matching the
// marker and handing it back untouched is what makes the pass idempotent.
// Every quoted value is bounded to its own LINE, and an unterminated one is
// redacted to the end of that line. Go's negated classes match newlines, so
// `[^"]*` on an unterminated attribute ran to the next quote anywhere later in
// the blob and swallowed whole log lines in between - and the scrub sees the
// box's setup log as one 64 KB blob, where truncation is routine: the boot
// script cuts a profile dump at 300 bytes and the seed response at 200, both of
// which land mid-attribute. Falling through to the bare-key alternative then
// leaked the tail. The seeding value stops at a newline rather than at the
// LAST quote on its line rather than the first, so a network called "Bob's
// WiFi" does not ship its tail; the unterminated case is a separate
// alternative so a terminated value does not greedily eat the rest of the
// line with it.
//
// The alternatives after the marker are things this pass WROTE (or an agent
// wrote) and must hand back untouched for the same reason: an SSID# tag, the
// older agent tag "ssid:<hex>", and the bare field name ssidTag, which the
// bare-key alternative would otherwise read as "ssid" followed by a value.
var ssidRedactRegex = byLine(`(?im)<SSID-REDACTED>|SSID#[0-9a-f]{8}\b|\bssid:[0-9a-f]{8}\b|\bssidTag\b|\b(?:ssid|password|passphrase|psk)\s*=\s*"[^"\n]*(?:"|$)|\bseeding\s+'[^\n]*'|\bseeding\s+'[^\n]*$|\b(?:ssid|ssid_name|wpa-psk\s+\S+|psk=)[^\s]*`, 2, "ssid|password|passphrase|psk|seeding")

const ssidRedacted = "<SSID-REDACTED>"

// ssidTagRegex is the exact shape of a tag SSIDTag writes.
var ssidTagRegex = regexp.MustCompile(`^SSID#[0-9a-f]{8}$`)

// SSIDTag is the stable pseudonym for a network NAME: "SSID#" and the salted
// hash, the same scheme as the NAME# and DEV# tags.
//
// Network names used to be replaced by one literal marker, every one of them,
// so a bundle could not say which of a speaker's four stored networks was the
// live one, or whether two speakers shared a network: the field case of
// 2026-10-14 (five speakers falling back to a public hotspot) needed exactly
// that and could not get it. A tag keeps networks apart without naming any of
// them, and stays meaningless to anybody without this machine's salt.
//
// Passwords are NOT tagged: a stable token for a secret says whether two
// speakers share a key, which is nobody's business.
func SSIDTag(name string) string {
	if name == "" {
		return ""
	}
	if isSSIDMarker(name) {
		return name
	}
	return "SSID#" + hashShort(name)
}

// isSSIDMarker reports whether v is already the output of a redaction (or an
// agent tag), so a second pass never hashes a tag into a new tag.
func isSSIDMarker(v string) bool {
	v = strings.TrimSpace(v)
	switch {
	case v == "", v == ssidRedacted, v == "<REDACTED>":
		return true
	case ssidTagRegex.MatchString(v):
		return true
	case len(v) == 13 && strings.HasPrefix(v, "ssid:"):
		return true
	}
	return false
}

// ssidKeyFold reports whether key names a network (not a secret).
func ssidKeyFold(key string) bool {
	key = strings.TrimSpace(key)
	return strings.EqualFold(key, "ssid") || strings.EqualFold(key, "ssid_name")
}

// redactSSIDs applies ssidRedactRegex: network names become SSID# tags,
// secrets become the redaction marker, and the "seeding" verb is kept so the
// line still reads as an event.
func redactSSIDs(s string) string {
	return ssidRedactRegex.ReplaceAllStringFunc(s, func(m string) string {
		if strings.EqualFold(m, ssidRedacted) || isSSIDMarker(m) || strings.EqualFold(m, "ssidTag") {
			return m // already redacted, or a tag: leave it exactly as it is
		}
		if len(m) >= 8 && strings.EqualFold(m[:8], "seeding ") {
			val := strings.TrimSpace(m[8:])
			val = strings.TrimPrefix(val, "'")
			val = strings.TrimSuffix(val, "'")
			if isSSIDMarker(val) {
				return "seeding '" + val + "'"
			}
			return "seeding '" + SSIDTag(val) + "'"
		}
		// key="value" or key=value / key:value. Only a NETWORK key keeps its
		// value as a tag; every secret goes to the marker as before.
		sep := strings.IndexAny(m, "=:")
		if sep > 0 && ssidKeyFold(m[:sep]) {
			key := strings.TrimSpace(m[:sep])
			val := strings.TrimSpace(m[sep+1:])
			quoted := strings.HasPrefix(val, `"`)
			val = strings.Trim(val, `"`)
			if val == "" {
				return m
			}
			tag := SSIDTag(val)
			if quoted {
				return key + m[sep:sep+1] + `"` + tag + `"`
			}
			return key + m[sep:sep+1] + tag
		}
		return ssidRedacted
	})
}

// nameTagRegex catches the speaker's user-chosen friendly name as it appears in
// gabbo frame bodies captured in the box debug state / agent log
// (<nameUpdated>Living Room</nameUpdated>) and in any <name>...</name> a box
// log echoes. A friendly name is a personal identifier (CLAUDE.md), so it must
// be hashed even though it is free-form text with no fixed value shape.
var nameTagRegex = regexp.MustCompile(`<(name|nameUpdated)>([^<]+)</(?:name|nameUpdated)>`)

// friendlyNameJSONRegex catches the friendly name as a JSON value, e.g. the
// /api/agent/version payload ("friendlyName":"Bose Wit") and any status JSON
// that carries it. Keyed on the field name so radio/preset display names (also
// "name") are not over-scrubbed.
var friendlyNameJSONRegex = regexp.MustCompile(`(?i)("friendlyName"\s*:\s*")([^"]*)(")`)

// friendlyNameJSONHint is the cheap first look: the value may run over several
// lines, so the pattern itself needs the whole text.
var friendlyNameJSONHint = byLine(`(?i)"friendlyName"`, 0, `"friendlyname"`)

// userPathRegex masks the account segment of user-home paths in bundled logs:
// macOS /Users/<name>/, Windows C:\Users\<name>\ (also the JSON-escaped \\
// form), Linux /home/<name>/. The OS account name is often the user's real
// first name, and it shipped verbatim in public bundles via lines like
// "logFile=/Users/<name>/Library/..." until v0.9.7.
var userPathRegex = byLine(`(?i)([/\\]+(?:Users|home)[/\\]+)([^/\\\s"',;]+)`, 0, "users|home")

// userPathSpacedRegex is the same segment when the account name contains a
// space, which the pattern above truncates at that space: 9 of the 72 bundles
// in #971 shipped a surname that way, and one household was confirmed twice
// because the same name was also its DNS search domain.
//
// A name with a space is only accepted when a path separator follows it, so a
// match cannot run off into the rest of a log line, and at most two spaces are
// allowed: enough for "First Last" or "First Middle Last", not a sentence.
var userPathSpacedRegex = byLine(`(?i)([/\\]+(?:Users|home)[/\\]+)([^/\\\s"',;]+(?: [^/\\\s"',;]+){1,2})([/\\])`, 0, "users|home")

// localNames are the strings this machine knows identify its own owner: the OS
// account name and the name of the home directory.
//
// They exist because every pattern in this file anchors on something the text
// has to provide, and a first name in a path with no /Users/ or /home/ in it
// provides nothing to anchor on. Six of the 72 bundles in #971 carried one that
// way, in a stick or library path on another drive. The exporting machine does
// not have to guess: it knows its own account name, so it can strike that exact
// string wherever it appears.
var localNames []string

// genericAccountNames are names too common to strike. Replacing "root", "user"
// or "bose" everywhere would gut a log rather than anonymise it, and none of
// them identifies a person.
var genericAccountNames = map[string]bool{
	"root": true, "user": true, "users": true, "admin": true, "administrator": true,
	"guest": true, "default": true, "public": true, "home": true, "media": true,
	"bose": true, "pi": true, "nobody": true, "shared": true, "owner": true,
}

// SetLocalNames installs the account names of the machine that exports. Each is
// struck from every text that leaves, wherever it appears. Names shorter than
// four characters and names on the generic list are ignored, because striking
// those does more damage to the diagnostic than the leak they prevent.
func SetLocalNames(names ...string) {
	localNames = nil
	for _, n := range names {
		n = strings.TrimSpace(n)
		if i := strings.LastIndexAny(n, "/\\"); i >= 0 {
			n = n[i+1:]
		}
		if len(n) < 4 || genericAccountNames[strings.ToLower(n)] {
			continue
		}
		if !slices.Contains(localNames, n) {
			localNames = append(localNames, n)
		}
	}
	// Longest first, so a name that contains another is struck whole.
	slices.SortFunc(localNames, func(a, b string) int { return len(b) - len(a) })
}

// scrubLocalNames strikes the exporting account name wherever it appears,
// case-insensitively, without needing a path around it.
func scrubLocalNames(s string) string {
	for _, n := range localNames {
		if !containsFold(s, n) {
			continue
		}
		s = replaceFold(s, n, "<user>")
	}
	return s
}

func containsFold(s, sub string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(sub))
}

// replaceFold replaces every case-insensitive occurrence of old in s.
func replaceFold(s, old, new string) string {
	ls, lo := strings.ToLower(s), strings.ToLower(old)
	var b strings.Builder
	for {
		i := strings.Index(ls, lo)
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:i])
		b.WriteString(new)
		s, ls = s[i+len(old):], ls[i+len(lo):]
	}
}

// spotifyUserRegex catches the account inside a Spotify URI. Seven of the 72
// bundles in #971 carried a Spotify identity in clear, one of them a
// spotify:user: URI in firstname.lastname shape, because the /sources pass that
// judges account fields never runs over log text.
var spotifyUserRegex = byLine(`(?i)(spotify:user:)([A-Z0-9._%+#-]+)`, 0, "spotify:user:")

// accountLogRegex catches an account id written as a log attribute, which is
// the shape the structured passes cannot see: account=..., username=...,
// "account":"...". The value ends at a quote, at the next attribute, or at the
// end of the line, so a match cannot swallow the rest of a log entry.
// Two families, because they carry different risks. account / sourceAccount
// also hold a physical socket label (AUX, TV, CBL-Sat) that the bundle is read
// for, and owner / canonical / loggedIn are plain words that also turn up in
// prose. The second family is never anything but an identity, so it is masked
// whatever it holds.
// The KEY only: the value is read by maskAttrValues, which stops at the next
// attribute without swallowing it.
//
// The first family is masked by KEY too, not by the shape of the value, and
// only a closed list of impersonal values survives (socket labels, firmware
// placeholders, the shape words STR logs instead of an account). It used to be
// the other way round: a value was masked only when LooksLikeAccountIdentity
// said it was one, and that rule cannot see a legacy Spotify username. Those
// are short lower-case handles with no dot, no '@' and no digits-only form,
// exactly the shape of a socket label to a value-only judgement, so
//
//	spotify preset save: stored host=... slot=2 name="X" account=<handle>
//
// shipped the handle in clear, twice, in a bundle exported with
// "Anonymized: true" (#2451). The shape rule still runs where the key is
// written as prose ("no account: ...") rather than as an attribute, because
// there the "value" is the rest of a sentence.
//
// The opening quote after the separator may be escaped (\" or \\\"): a
// forwarded engine line is a quoted slog value, so its own attributes arrive
// as username=\"...\". The key used to stop before the backslash, the value
// was then read as that lone backslash, and the account id went out with only
// the backslash masked and its escape broken (#1314). The escape now belongs
// to the key, and maskAttrValues leaves the closing one in place.
var accountLogKeyRegex = byLine(`(?im)"?\b(?:account|sourceAccount|owner|canonical|loggedIn)"?\s*[:=]\s*(?:\\*")?`, 2, "account|owner|canonical|loggedin")

// The second family. Every name here is one the code actually emits, and the
// list is the whole protection: a key that is not in it is not masked, however
// personal its value.
//
// That is how a Spotify account identity reached a public bundle. The comment
// above used to claim "username / login / a user id" were covered while the
// alternation listed neither `user` nor `sessionUser` nor `wantAccount`, and
// the Spotify code logs exactly those three: accounts.go emits "user" on every
// credential capture and account switch, recall.go emits "wantAccount" and
// "sessionUser" on every recall. So a bundle in which the IP addresses, the
// device IDs and the speaker names were all masked correctly still carried the
// owner's canonical Spotify user id in clear, which resolves to a public
// profile page. Found 2026-10-02 in an attachment that was already public.
//
// Checked against the emitters rather than guessed: `grep '"user",'` over the
// whole tree returns three lines, all three of them a Spotify identity, so
// masking unconditionally costs no debug value. Keep this list and the
// emitters in step; anonymise_spotify_test.go pins each name.
//
// The names after `user` are the ones the Spotify and Deezer code uses for an
// account under a more specific key (keyaccount.go: keyAccount, playsAs), plus
// the service-prefixed spellings, so a new emitter that picks the obvious name
// is covered before anybody remembers this list.
var userNameLogKeyRegex = byLine(`(?im)"?\b(?:username|userName|user_name|userId|user_id|canonicalUsername|canonical_username|canonical_user_name|sessionUser|wantAccount|login|user|keyAccount|playsAs|spotifyUser|spotifyUsername|spotify_user|spotifyAccount|deezerUser|deezerAccount|accountName|account_name)"?\s*[:=]\s*(?:\\*")?`, 2, "user|canonical|account|login|playsas")

// labelAccountKeys and identityAccountKeys are the same two families for a
// STRUCTURED document, where the key is a JSON field name rather than text in
// front of an '=' (lower-cased). The debug-state walker and the desktop app's
// snapshot pass use them, so a log line and a JSON field holding the same
// account are judged by one rule and come out as one token.
var (
	labelAccountKeys = map[string]bool{
		"account": true, "sourceaccount": true, "owner": true, "canonical": true, "loggedin": true,
	}
	identityAccountKeys = map[string]bool{
		"username": true, "user_name": true, "userid": true, "user_id": true,
		"canonicalusername": true, "canonical_username": true, "canonical_user_name": true,
		"sessionuser": true, "wantaccount": true, "login": true, "user": true,
		"keyaccount": true, "playsas": true, "spotifyuser": true, "spotifyusername": true,
		"spotify_user": true, "spotifyaccount": true, "deezeruser": true, "deezeraccount": true,
		"accountname": true, "account_name": true,
	}
)

// impersonalAccountValues are the values an account key carries when it names
// nobody: empty and boolean values, the shape and origin words STR logs in
// place of an account (boxsources.AccountShape, usservices.go), and the
// placeholders for "no account". Lower-case.
var impersonalAccountValues = map[string]bool{
	"true": true, "false": true, "null": true, "(null)": true, "nil": true, "<nil>": true,
	"none": true, "(none)": true, "unknown": true, "<unknown>": true, "-": true, "n/a": true,
	"empty": true, "email": true, "digits": true, "text": true,
	"registration": true, "sources": true, "carried-over": true,
}

// socketLabelRegex is a physical input's own label as a speaker or soundbar
// reports it for sourceAccount: AUX, AUX1, TV, CBL-Sat, HDMI_1 and their kin.
// Case-sensitive on purpose: the labels are upper case (CBL-Sat aside), and a
// legacy Spotify username is lower case, so the two can never be confused. An
// unknown label is masked, which costs a little readability and nothing else.
var socketLabelRegex = regexp.MustCompile(`^(?:AUX[0-9]?|TV|CBL-Sat|CBL-SAT|BD-DVD|GAME|HDMI(?:[_ -]?(?:[0-9]|ARC))?|SLOT[_ ]?[0-9]|OPTICAL|COAXIAL|ANALOG|PRODUCT|BLUETOOTH)$`)

// otherTokenPrefixes are the pseudonyms the other passes write. A value that is
// already one of them was masked by the pass that knows what it is (a media
// server's UUID, a device id), so the account pass leaves it to that pass.
var otherTokenPrefixes = []string{"NAME#", "UUID#", "DEV#", "MAC#", "HOST#", "SSID#", "SERIAL#", "MARGE#"}

// isImpersonalAccountValue reports whether v, held under an account key, names
// nobody and so stays readable.
func isImpersonalAccountValue(v string) bool {
	t := strings.TrimSpace(v)
	if t == "" || t == ssidRedacted || t == "<REDACTED>" || t == "<user>" {
		return true
	}
	lt := strings.ToLower(t)
	if impersonalAccountValues[lt] || genericAccountNames[lt] {
		return true
	}
	// Firmware placeholders for an unlinked slot (SpotifyConnectUserName).
	if strings.HasSuffix(t, "UserName") {
		return true
	}
	for _, p := range otherTokenPrefixes {
		if strings.HasPrefix(t, p) {
			return true
		}
	}
	// A component's own partial mask (usservices.go maskForLog: "li***"). Two
	// letters are what it was designed to show. Anything longer is hashed: with
	// an '@' the domain is still there, and the Spotify engine's own mask
	// ("31****...ui") keeps both ends of the id.
	return partialMaskRegex.MatchString(t)
}

// partialMaskRegex is the two-letter partial mask STR's own components write.
var partialMaskRegex = regexp.MustCompile(`^[^*@\s]{0,2}\*{3}$`)

// IsAccountKey reports whether a structured field named key holds an account
// identity (either family).
func IsAccountKey(key string) bool {
	k := strings.ToLower(key)
	return labelAccountKeys[k] || identityAccountKeys[k]
}

// AccountValueIsPersonal reports whether v, held under key, names a person.
//
// An account key decides by the KEY: everything is personal except a closed
// list of impersonal values, and for the label family a socket label. Any
// other key falls back to the value-shape judgement, the second net.
func AccountValueIsPersonal(key, v string) bool {
	k := strings.ToLower(key)
	switch {
	case identityAccountKeys[k]:
		return !isImpersonalAccountValue(v)
	case labelAccountKeys[k]:
		return !isImpersonalAccountValue(v) && !socketLabelRegex.MatchString(strings.TrimSpace(v))
	}
	return LooksLikeAccountIdentity(v)
}

// keyIsProse reports whether a key match from accountLogKeyRegex is a word in a
// sentence ("no account: the speaker refused") rather than an attribute
// (account=x, "account":"x", Account:x from a %+v struct): a colon followed by
// whitespace, with neither the key nor the value quoted.
func keyIsProse(keyMatch string) bool {
	if strings.HasPrefix(keyMatch, `"`) || strings.HasSuffix(keyMatch, `"`) || strings.Contains(keyMatch, "=") {
		return false
	}
	i := strings.LastIndex(keyMatch, ":")
	return i >= 0 && i < len(keyMatch)-1
}

// firmwareReturnedAccountRegex catches an account identity in the shape the
// speaker FIRMWARE logs it, which is neither an attribute nor a URI: its
// native Spotify library traces every API call with the call's result,
//
//	SpotifyLibrary ... SpGetCanonicalUsername [returned value: <username>]
//
// and that line reaches box_syslog_tail unchanged. Nothing above matched it,
// so a bundle exported with anonymize on carried the owner's canonical Spotify
// user id in clear while every attribute-shaped copy of the same id was masked.
//
// Keyed on the GETTER's name, not on "returned value" alone: the same trace
// wraps every call (volumes, states, bitrates), and those values are what the
// tail is read for. Any getter whose name says it returns a user, an account,
// a login or a mail address is masked, whichever service logs it.
// Group 1 is everything up to the value, group 2 an optional opening quote,
// group 3 the value, which ends at the closing quote, bracket or line end.
var firmwareReturnedAccountRegex = byLine(`(?i)(\b[A-Za-z_]*(?:user_?name|user_?id|account|login|e_?mail)[A-Za-z_]*\b[^\[\n]{0,80}\[\s*returned value\s*[:=]\s*)("?)([^"\]\n]*)`, 3, "user|account|login|mail")

// firmwareEmptyReturns are results that name nobody. They stay readable, since
// "no account linked" is exactly what a reader wants to learn from the line.
var firmwareEmptyReturns = map[string]bool{"": true, "(null)": true, "null": true, "nil": true, "none": true, "(none)": true}

// firmwareLoginPasswordRegex catches the password in the line BoseApp writes
// when it links a music service,
//
//	STSServiceProxy::SendCreateAccountRequest(usr:<mail>, pw:<password>*DEEZER), resp:...
//
// Speakers on v1.9.0 hand that line to the bundle unmasked (#2040), so the app
// masks it too and a bundle exported with a newer app is clean even when the
// speaker is not. Everything after the separator goes, up to the end of the
// line or of the JSON string holding it (a quote or a backslash): a password
// may contain a comma or a bracket, so there is no safer place to stop, and
// running on past a quote would eat the rest of a document
// (project_scrub_encoded_json_trap).
var firmwareLoginPasswordRegex = byLine(`(?i)(\bpwd?\s*[:=]\s*)[^\s"\\][^"\\\n]*`, 2, "pw")

// firmwareServiceSecretRegex catches the login token of a music service in the
// line STSCertified writes for every account it knows,
//
//	STSServer::OnMargeSourceList() source:DEEZER name:<id> secret:<token> secretType:token
//
// The live syslog sections are masked on the speaker (boxlog.Redact), but
// run.sh also copies the syslog ring into setup.log as it stands, and that file
// reached a public bundle on v1.26.2 (#2895). Only a value of eight characters
// or more goes, so "token: missing" stays readable, and <secret-redacted>
// starts with a bracket and is left alone.
var firmwareServiceSecretRegex = byLine(`(?i)((?:\b|\\[nrt])(?:secret|token|access_?token|refresh_?token|arl)\s*[:=]\s*)[A-Za-z0-9+/_.~|%=-]{8,}`, 2, "secret|token|arl")

// MaskServiceSecrets drops the login tokens of music services from a log.
func MaskServiceSecrets(s string) string {
	return firmwareServiceSecretRegex.ReplaceAllString(s, "${1}<secret-redacted>")
}

// firmwareReturnHint is the cheap first look; few texts hold a traced call.
var firmwareReturnHint = byLine(`(?i)returned value`, 0, "returned value")

func scrubFirmwareReturnedAccounts(s string) string {
	if !firmwareReturnHint.MatchString(s) {
		return s
	}
	return firmwareReturnedAccountRegex.ReplaceAllStringFunc(s, func(m string) string {
		sub := firmwareReturnedAccountRegex.FindStringSubmatch(m)
		val := strings.TrimSpace(sub[3])
		if firmwareEmptyReturns[strings.ToLower(val)] {
			return m
		}
		return sub[1] + sub[2] + maskAccountValue(val)
	})
}

// attrBoundary is where a log attribute's value ends because the NEXT attribute
// begins. Values may contain spaces, so whitespace alone cannot end one.
var attrBoundary = regexp.MustCompile(`\s+[A-Za-z][A-Za-z0-9_]*\s*[:=]`)

// bareJSONKeyRegex is a key match that is a quoted JSON field name with no
// opening quote after it, i.e. a field whose value is not a string.
var bareJSONKeyRegex = regexp.MustCompile(`^"[A-Za-z_]+"\s*:\s*$`)

// maskAttrValues masks the value of every attribute whose key matches keyRe,
// and is the reason this is not one regular expression any more.
//
// A single pattern that spells the value's end as "a quote, the next attribute,
// or the line end" has to CONSUME that next attribute to recognise it, and
// ReplaceAll then resumes after what it consumed. So the second of two maskable
// attributes standing side by side was never examined. Live on 2026-10-02:
//
//	wantAccount=<spotify id> sessionUser=<spotify id>
//
// masked the first and shipped the second in clear, and the same hole applied
// to account= followed by sourceAccount=. Looping the replacement does not help
// either, because the already-masked first attribute still matches and still
// eats its neighbour's key, so the text reaches a fixed point with the leak in
// it. That is what makes this class quiet: every pass looks like it worked.
//
// Finding the keys first and reading each value up to the next boundary removes
// the question. Nothing is consumed that was not masked.
//
// mask gets the key as matched (with its quotes and separator) as well as the
// value, because whether the key was written as an attribute or as prose
// decides how the value is judged.
//
// A quoted JSON key whose value is NOT a string ("account":12345) is a bare
// literal: it ends at the next , } ] or whitespace, and a masked one is written
// back as a quoted string, so the document stays valid JSON: a scrub over
// encoded JSON must never cost the document its syntax. Objects, arrays,
// booleans and null are handed back as they are.
func maskAttrValues(s string, keyRe *lineRegexp, mask func(key, val string) string) string {
	locs := keyRe.findAll(s)
	if len(locs) == 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 16*len(locs))
	prev := 0
	for _, loc := range locs {
		// A key that fell inside the previous attribute's value is not a key.
		if loc[0] < prev {
			continue
		}
		key := s[loc[0]:loc[1]]
		b.WriteString(s[prev:loc[1]])
		rest := s[loc[1]:]
		if bareJSONKeyRegex.MatchString(key) {
			end := len(rest)
			if i := strings.IndexAny(rest, ",}] \t\r\n"); i >= 0 {
				end = i
			}
			val := rest[:end]
			out := val
			if val != "" && !strings.ContainsAny(val[:1], `{["\`) {
				if m := mask(key, val); m != val {
					out = `"` + m + `"`
				}
			}
			b.WriteString(out)
			prev = loc[1] + end
			continue
		}
		end := len(rest)
		if i := strings.IndexAny(rest, "\"\n"); i >= 0 && i < end {
			end = i
		}
		if m := attrBoundary.FindStringIndex(rest); m != nil && m[0] < end {
			end = m[0]
		}
		// Backslashes right before the closing quote escape that quote; they
		// are not part of the value, and masking them would break the escape.
		val := rest[:end]
		if end < len(rest) && rest[end] == '"' {
			val = strings.TrimRight(val, `\`)
		}
		// An unquoted value inside a %+v struct or a bracketed list ends
		// before the closing brackets: {Slot:2 Account:x} masked "x}" and
		// took the struct's brace with it.
		if !strings.HasSuffix(key, `"`) {
			val = strings.TrimRight(val, "})],;")
		}
		b.WriteString(mask(key, val))
		b.WriteString(rest[len(val):end])
		prev = loc[1] + end
	}
	b.WriteString(s[prev:])
	return b.String()
}

// friendlyNameLogRegex catches the speaker name as a log attribute. The JSON and
// XML forms are covered above; this is the third, and it is how a default name
// shipped in clear: the firmware writes friendlyName=Bose SoundTouch FD438B into
// a state-change line, and those last six hex are half the MAC.
//
// The leading word boundary is load-bearing, and leaving it out was a
// regression of mine on the day this line was written: a bare `pair`
// alternative matches INSIDE `repair:`, so every log message whose prefix
// ends in those five letters had its text replaced by a hash. "trust store
// repair:", "wrong-state repair:", "resume repair:", "autopair:", "unpair:"
// -- over twenty messages across four files, and exactly the ones that say
// whether a repair worked. Caught the same evening, in a bundle whose erased
// ERROR was the line reporting that the CA store could NOT be repaired.
//
// The optional quote after the separator is load-bearing. slog quotes any
// value containing a space, so friendlyName=Kitchen was struck while
// friendlyName="Living Room" was not: the pattern matched an empty value up
// to the opening quote and left the name itself standing. Measured in a real
// bundle on 2026-09-29. pair= carries a speaker name the same way.
var friendlyNameLogRegex = byLine(`(?im)(\b(?:friendlyName|pair)[:=]"?)([^"\n]*?)("|\s+[A-Za-z][A-Za-z0-9_]*[:=]|$)`, 1, "friendlyname|pair")

// friendlyNameChangeLineRegex catches the agent's network-name log lines, where
// the speaker name rides under a generic key the pattern above cannot key on:
//
//	msg="mDNS FriendlyName updated" name=Kitchen
//	msg="mDNS phase: re-announce trigger" reason="friendlyName change" old=Kitchen new="Living Room"
//
// Both shipped room names in clear in an anonymised bundle. Generic name=,
// old= and new= cannot be hashed everywhere (old=/new= also carry models,
// states and ids worth reading), so the match is anchored on the
// friendly-name phrase and covers only the key=value attributes that follow it
// on the same line; friendlyNameAttrRegex then hashes the name-bearing ones.
//
// The value shapes allow the JSON-escaped quote (\") as well as the plain one,
// and the replacement keeps whatever delimiters were there and adds no quote or
// backslash, so a log line embedded in a JSON string stays valid JSON.
//
// The same holds for the other agent lines that log the name under name=,
// old= or new= (#1582 found the Spotify ones in a bundle):
//
//	msg="spotify: refreshed config from box" name=Kitchen vol=30 restart=true
//	msg="spotify: device name changed, restarting go-librespot" name=Kitchen
//	msg="setup wizard box name applied" name=Kitchen
//	msg="speaker name contains a character ..." name="Test&B" suggested="Test+B"
//	msg="speaker name repaired on the user's request, ..." old="Test&B" new="Test+B"
//
// Those phrases can sit anywhere in the message, so the anchor may be followed
// by the rest of it before the closing quote.
var friendlyNameChangeLineRegex = byLine(`(?i)((?:friendly ?name (?:updated|change)|refreshed config from box|device name changed|box name applied|speaker name)[^"\\\n]*\\?"?)((?:[ \t]+[A-Za-z_][A-Za-z0-9_.]*=(?:\\?"[^"\\\n]*\\?"|[^\s"\\]+))+)`, 0, "friendly|refreshed config from box|device name changed|box name applied|speaker name")

// friendlyNameAttrRegex is one name-bearing attribute inside the tail that
// friendlyNameChangeLineRegex isolated.
// Quoted (plain or JSON-escaped) or bare value.
var friendlyNameAttrRegex = regexp.MustCompile(`(?i)(\b(?:name|old|new|suggested)=)(?:(\\?")([^"\\\n]*)(\\?")|([^\s"\\]+))`)

// scrubFriendlyNameChanges hashes the speaker names in the agent's
// network-name log lines (see friendlyNameChangeLineRegex).
func scrubFriendlyNameChanges(s string) string {
	return friendlyNameChangeLineRegex.ReplaceAllStringFunc(s, func(m string) string {
		sub := friendlyNameChangeLineRegex.FindStringSubmatch(m)
		tail := friendlyNameAttrRegex.ReplaceAllStringFunc(sub[2], func(a string) string {
			p := friendlyNameAttrRegex.FindStringSubmatch(a)
			open, val, closing := p[2], p[3], p[4]
			if open == "" {
				val = p[5]
			}
			if strings.TrimSpace(val) == "" || strings.HasPrefix(val, "NAME#") || val == ssidRedacted {
				return a
			}
			return p[1] + open + "NAME#" + hashShort(strings.TrimSpace(val)) + closing
		})
		return sub[1] + tail
	})
}

// spotifyPeerDeviceRegex catches the name of the OTHER Spotify device in the
// Spotify engine's own log lines, which the agent forwards verbatim:
//
//	msg="playback was transferred to Kim's MacBook Pro"
//	msg="accepted zeroconf from Kim's iPhone" username=...
//
// That name is whatever the owner called their phone or laptop, often with
// their first name in it, and an anonymised bundle on a public issue shipped
// it in clear (#1314). The engine writes it into the message text, not under
// a key, so none of the attribute passes see it.
//
// The name ends at the closing quote (plain or JSON-escaped) or the line end.
// A JSON unicode escape (\u0026 for an ampersand) is part of the name, so a
// line still inside encoded JSON text is masked whole. The replacement adds no
// quote or backslash, so a log line embedded in a JSON string stays valid.
var spotifyPeerDeviceRegex = byLine(`(?i)(\b(?:playback was transferred to|accepted zeroconf from|refused zeroconf from|failed creating new session from) )((?:[^"\\\n]|\\u[0-9a-f]{4})+)`, 0, "playback was transferred to |zeroconf from |failed creating new session from ")

// scrubSpotifyPeerDevices hashes the device names spotifyPeerDeviceRegex
// isolates. The engine's own placeholder for a nameless device stays readable.
func scrubSpotifyPeerDevices(s string) string {
	return spotifyPeerDeviceRegex.ReplaceAllStringFunc(s, func(m string) string {
		sub := spotifyPeerDeviceRegex.FindStringSubmatch(m)
		val := strings.TrimSpace(sub[2])
		switch {
		case val == "", strings.HasPrefix(val, "DEVICE#"),
			strings.EqualFold(val, "<unknown>"), strings.EqualFold(val, `\u003cunknown\u003e`):
			return m
		}
		return sub[1] + "DEVICE#" + hashShort(val)
	})
}

// boseHostnameRegex catches the speaker name inside the firmware's own
// hostname. The firmware builds it as SoundTouch-<the name the owner chose>,
// and it appears in syslog lines no other pattern touches, so a bundle
// attached to a public issue shipped "hostname:SoundTouch-Kitchen" in clear
// (2026-09-29). The vendor default is SoundTouch-<6 hex of the MAC>, which is
// an identifier too, so both shapes are masked.
var boseHostnameRegex = byLine(`(?i)(SoundTouch-)([A-Za-z0-9_][A-Za-z0-9_-]{1,40})`, 0, "soundtouch-")

// scrubAccounts hashes the account identities that only appear as free text.
// allDigitsRegex is a numeric service id (Deezer reports one).
var allDigitsRegex = regexp.MustCompile(`^[0-9]+$`)

// LooksLikeAccountIdentity decides whether a value identifies a person rather
// than a socket. Getting it wrong has a cost in both directions, so the rule is
// written around what real boxes report:
//
//   - Names ending in "UserName" are firmware placeholders for an unlinked slot
//     (QPlay1UserName, SpotifyConnectUserName, StoredMusicUserName,
//     AirPlay2DefaultUserName). They name nobody and must survive, because the
//     input filter keys on exactly this suffix.
//   - A linked service reports the real account: a Deezer numeric id, a Spotify
//     user id, a firstname.lastname handle, or an address. Those are hashed.
//   - A physical socket's account is its own short label (AUX, AUX1, TV,
//     CBL-Sat). Those survive, and they are the reason to capture /sources at
//     all: hashing them would leave the bundle unable to answer which inputs a
//     soundbar has.
//
// It lived in the desktop app, where only the structured /sources passes could
// reach it. The same judgement is needed over log TEXT, where an account id is
// written as an attribute and nothing structured ever sees it: that is hole 4 of
// #971, 7 of 72 bundles. One predicate, two callers, for the same reason the
// rest of this package exists.
//
// Since #2451 it is the SECOND net. A value under a known account key is
// masked by the key (AccountValueIsPersonal), because a legacy Spotify
// username is a short lower-case handle this predicate cannot tell from a
// socket label. It still decides where no key says what a value is: prose,
// display names, keys nobody listed.
func LooksLikeAccountIdentity(v string) bool {
	v = strings.TrimSpace(v)
	if v == "" || strings.HasSuffix(v, "UserName") {
		return false
	}
	// An already masked value still IS an identity. Saying otherwise would tell
	// the /sources pass that the object beside it is impersonal, and the
	// nickname next to a masked id would then survive.
	if strings.HasPrefix(v, "ACCT#") {
		return true
	}
	if strings.Contains(v, "@") || allDigitsRegex.MatchString(v) {
		return true
	}
	// A dot between words is a handle (firstname.lastname), which is the shape
	// the leaked Spotify identity in #971 had. No socket label carries one.
	if strings.Contains(v, ".") && !strings.ContainsAny(v, " \t") {
		return true
	}
	// Opaque service ids are long and unbroken; socket labels are short.
	return len(v) >= 16 && !strings.ContainsAny(v, " \t")
}

// MaskAccount hashes an account identity, and hands back anything already
// masked, so a value can pass through more than one anonymising pass.
func MaskAccount(v string) string { return maskAccountValue(v) }

// maskAccountValue hashes one attribute value, and hands back anything that is
// empty or already masked exactly as it was, so the passes stay idempotent.
// isVendorBuildAddress recognises the one address family that is not personal
// data: the build host inside the kernel banner
// ("Linux version 3.14.43+ (epdbuild@hepdswbld04.bose.com)"). Found by running
// the new pass over real bundles, where it hashed that string and took the
// firmware fingerprint with it - docs/MODEL-VARIANTS.md matches incoming
// diagnostics on the exact kernel line.
func isVendorBuildAddress(addr string) bool {
	return strings.HasSuffix(strings.ToLower(addr), ".bose.com")
}

func maskAccountValue(v string) string {
	trimmed := strings.TrimSpace(v)
	if trimmed == "" || trimmed == ssidRedacted || trimmed == "<REDACTED>" || trimmed == "<user>" {
		return v
	}
	// A value that is already a token stays that token. Hashing it again would
	// both break idempotence and cut a link a reader needs: a media server
	// reports its UUID as its username, and masking that a second time left
	// id=UUID#... and username=ACCT#... looking like two different things
	// (seen in a real bundle while this was being written).
	for _, p := range []string{"ACCT#", "NAME#", "UUID#", "DEV#", "MAC#", "HOST#"} {
		if strings.HasPrefix(trimmed, p) {
			return v
		}
	}
	return "ACCT#" + hashShort(strings.ToLower(trimmed))
}

func scrubAccounts(s string) string {
	s = spotifyUserRegex.ReplaceAllStringFunc(s, func(m string) string {
		sub := spotifyUserRegex.FindStringSubmatch(m)
		return sub[1] + maskAccountValue(sub[2])
	})
	// A mail address is a personal identifier (CLAUDE.md) and the commonest
	// shape of a streaming account id, so it is hashed as an account.
	s = scrubMails(s)
	s = scrubFirmwareAccounts(s)
	s = maskAttrValues(s, accountLogKeyRegex, func(key, v string) string {
		personal := AccountValueIsPersonal("account", v)
		if keyIsProse(key) {
			personal = LooksLikeAccountIdentity(v)
		}
		if !personal {
			return v
		}
		return maskAccountValue(v)
	})
	s = maskAttrValues(s, userNameLogKeyRegex, func(_, v string) string {
		if !AccountValueIsPersonal("user", v) {
			return v
		}
		return maskAccountValue(v)
	})
	s = scrubFirmwareReturnedAccounts(s)
	s = firmwareLoginPasswordRegex.ReplaceAllString(s, "${1}<secret-redacted>")
	s = MaskServiceSecrets(s)
	s = boseHostnameRegex.ReplaceAllStringFunc(s, func(m string) string {
		sub := boseHostnameRegex.FindStringSubmatch(m)
		return sub[1] + "NAME#" + hashShort(sub[2])
	})
	return s
}

// scrubPII is the single sanitization pass shared by every text blob that can
// leave the host (the app log, box-side logs pulled over SSH, the /api/debug
// state, /api/status). Keeping one function means a field added to the bundle
// cannot accidentally skip a scrub the other paths already do — the exact hole
// that leaked real device IDs and friendly names through anonymizeText while
// sanitizeLog scrubbed them (see #187/#197 diagnostic bundles).
// proxyPayloadRegex finds the base64 upstream STR's stream proxy carries in its
// own URLs, /stream/raw?u=<payload>. Both encodings appear in the field, and a
// payload can itself wrap another proxy URL, so the unwrapper below loops.
// The second shape is /playback/container/<base64 spotify URI>, which has the
// same hole one level down and was not unwrapped: a container key can carry a
// spotify:user:<name> URI, so an account identity survived inside it. Third
// time an encoded value has got out this way (#971, hole 6).
var proxyPayloadRegex = byLine(`(/stream/raw\?u=|/playback/container/)([A-Za-z0-9+/_-]+={0,2})`, 0, "/stream/raw?u=|/playback/container/")

// scrubProxyPayloads rewrites the addresses hidden INSIDE those payloads.
//
// It has to run before the text passes, because a base64 blob is opaque to every
// regex in this file: on issue #844 the log line's proxy host was correctly
// masked to 192.0.2.1 while the payload beside it still decoded to the
// reporter's real media server, and that bundle is public. Same shape as the
// device-ID and SSID holes this file already carries comments about, one level
// further down.
//
// A payload that does not decode, or decodes to something that is not a URL, is
// left exactly as it was: a bundle is diagnostic evidence and mangling a value
// nobody can read is worse than leaving it.
func scrubProxyPayloads(s string) string {
	return proxyPayloadRegex.ReplaceAllStringFunc(s, func(m string) string {
		sub := proxyPayloadRegex.FindStringSubmatch(m)
		prefix, payload := sub[1], sub[2]
		dec, enc, ok := decodeProxyPayload(payload)
		if !ok {
			return m
		}
		// Recurse first, so a doubly wrapped upstream is reached as well.
		cleaned := scrubPII(scrubProxyPayloads(dec))
		if cleaned == dec {
			return m
		}
		return prefix + enc.EncodeToString([]byte(cleaned))
	})
}

// decodeProxyPayload tries the encodings the proxy has used, and reports which
// one worked so the value can be put back the way it was found.
func decodeProxyPayload(payload string) (string, *base64.Encoding, bool) {
	for _, enc := range []*base64.Encoding{
		base64.RawURLEncoding, base64.URLEncoding,
		base64.RawStdEncoding, base64.StdEncoding,
	} {
		if dec, err := enc.DecodeString(payload); err == nil {
			s := string(dec)
			if !utf8.ValidString(s) {
				continue
			}
			// A URL, a Spotify URI, or anything carrying an address. Everything
			// else is left byte for byte: a bundle is evidence, and mangling a
			// value nobody can read is worse than leaving it.
			switch {
			case strings.HasPrefix(s, "http://"), strings.HasPrefix(s, "https://"),
				strings.HasPrefix(s, "spotify:"), ipv4Regex.MatchString(s):
				return s, enc, true
			}
		}
	}
	return "", nil, false
}

func scrubPII(s string) string { return guarded(s, scrubPIIUnguarded) }

func scrubPIIUnguarded(s string) string {
	// Encoded first: an address inside a base64 payload is invisible to every
	// regex below it (#844, a public bundle).
	s = scrubProxyPayloads(s)
	s = ipv4Regex.ReplaceAllStringFunc(s, func(ip string) string { return maskIP(ip) })
	return scrubIdentitiesUnguarded(s)
}

// scrubIdentities is every pass scrubPII makes EXCEPT the IP masking, in the
// same order, so the two can never drift apart.
//
// It exists for the one text blob that must keep its addresses: the copyable
// failure report (updatereport.go). That report is shown to the user about
// their OWN equipment and the real IPs are the whole point of it, so maskIP
// would blank exactly the values it was written to display. Everything else
// scrubPII removes still has to go, and until 2026-08-23 none of it did: the
// report pasted an app-log tail through redactSSIDs alone, which left the
// Windows account name (userPathRegex), the speaker's MAC and its Bose
// deviceID, and the user-chosen friendly name in a text meant to be mailed.
// The report masks the ARP hardware address down to its vendor prefix for
// exactly that reason and then carried the same address unmasked two sections
// further down. That is the hole the comment above scrubPII warns about, so
// the fix is a shared pass rather than a second copy of the regex list.
func scrubIdentities(s string) string { return guarded(s, scrubIdentitiesUnguarded) }

func scrubIdentitiesUnguarded(s string) string {
	// First, while a user document's values are still what the service sent.
	s = scrubUserInfo(s)
	s = macRegex.ReplaceAllStringFunc(s, func(m string) string { return "MAC#" + hashShort(m) })
	s = scrubHexRuns(s)
	s = nameTagRegex.ReplaceAllStringFunc(s, func(m string) string {
		sub := nameTagRegex.FindStringSubmatch(m)
		return "<" + sub[1] + ">NAME#" + hashShort(sub[2]) + "</" + sub[1] + ">"
	})
	if friendlyNameJSONHint.MatchString(s) {
		s = friendlyNameJSONRegex.ReplaceAllStringFunc(s, func(m string) string {
			sub := friendlyNameJSONRegex.FindStringSubmatch(m)
			return sub[1] + "NAME#" + hashShort(sub[2]) + sub[3]
		})
	}
	s = friendlyNameLogRegex.ReplaceAllStringFunc(s, func(m string) string {
		sub := friendlyNameLogRegex.FindStringSubmatch(m)
		val := strings.TrimSpace(sub[2])
		if val == "" || strings.HasPrefix(val, "NAME#") || val == ssidRedacted {
			return m
		}
		return sub[1] + "NAME#" + hashShort(val) + sub[3]
	})
	s = scrubFriendlyNameChanges(s)
	s = scrubSpotifyPeerDevices(s)
	s = scrubAccounts(s)
	// After scrubAccounts, so the firmware's own SoundTouch-<name> host and any
	// user@host.local address are already tokens and are not hashed twice.
	s = scrubMediaServerAttrs(s)
	s = scrubInterfaceNames(s)
	s = scrubMediaServerNames(s)
	s = scrubLocalHosts(s)
	s = scrubURLCredentials(s)
	s = redactSSIDs(s)
	// Spaced first: the narrower pattern below would otherwise cut the name at
	// its space and leave the surname standing.
	s = userPathSpacedRegex.ReplaceAllString(s, "${1}<user>${3}")
	s = userPathRegex.ReplaceAllString(s, "${1}<user>")
	// Last, and not anchored on anything: the account name of the machine that
	// exports, wherever it sits.
	s = scrubLocalNames(s)
	return s
}

// Credentials inside URLs: a stream URL a user saved on a preset can carry
// its login, either as user:password@host or as query parameters
// (?username=...&password=...). Found in a public bundle on 2026-10-06, the
// station URL of a preset with both in the clear. The value is replaced, the
// parameter name stays, so the bundle still shows that the stream needs a
// login. The separator may be a plain ampersand, its JSON escape (backslash
// u0026) or the HTML entity.
var (
	urlUserinfoRegex  = byLine(`(?i)\b((?:https?|rtsp|rtmp|mms|icy)://)[^\s/@"'<>\\]+@`, 0, "@")
	urlCredParamRegex = byLine(`(?i)([?&;]|\\u0026|&amp;)(password|passwd|pass|pwd|passcode|token|access_token|auth|authkey|auth_token|apikey|api_key|secret|username|user|login|email|sid)=([^&\s"'<>\\#]+)`, 0, "pass|pwd|token|auth|apikey|api_key|secret|user|login|email|sid")
)

// Webhook addresses: the path or query of one is its password (Home
// Assistant's /api/webhook/<id>, a Nabu Casa cloud hook reachable from
// anywhere). Agents up to v1.22.2 logged the whole address on every press, so
// it sat in the public diagnostic files of everybody who uses webhooks. Found
// on 2026-12-23. The server stays, it says where the call went.
var (
	webhookLogRegex = byLine(`(\bcomp=webhooks target=\\*"?https?://[^\s/"\\?]+)(?:[/?](?:[^\s"\\]|\\u[0-9a-fA-F]{4})*)?(\\*"?)(?:( err=\\*"[A-Za-z]+ \\*"https?://[^\s/"\\?]+)(?:[/?](?:[^\s"\\]|\\u[0-9a-fA-F]{4})*)?)?`, 0, "comp=webhooks target=")
	webhookIDRegex  = byLine(`(?i)(/api/webhook/|\bhooks\.nabu\.casa/)[^\s"'<>\\?&]+`, 0, "/api/webhook/|hooks.nabu.casa/")
)

func scrubURLCredentials(s string) string {
	s = webhookLogRegex.ReplaceAllString(s, "${1}${2}${3}")
	s = webhookIDRegex.ReplaceAllString(s, "${1}***")
	s = urlUserinfoRegex.ReplaceAllString(s, "${1}***@")
	return urlCredParamRegex.ReplaceAllString(s, "${1}${2}=***")
}

// salt is mixed into every pseudonym. It is set once by the program that
// exports a bundle and never appears in one.
//
// It exists because the unsalted form was a pseudonym in name only. A MAC is a
// 24-bit sweep once the vendor prefix is known, which is about 25 seconds of
// plain Python, and a 306-word list of common room names recovered 14% of the
// speaker names in one corpus in under a millisecond. Measured over 72 real
// bundles in #971, all of them carrying "Anonymized: true".
//
// The property the unsalted hash was chosen for is kept: the same speaker still
// carries the same token across reports months apart, because the salt belongs
// to the machine that exports, not to the moment. What goes away is a stranger
// being able to turn that token back into an address, or to join two households
// who happen to have a speaker called Kitchen.
var salt []byte

// SetSalt installs the per-installation salt. Call it once at startup with a
// value that is stored locally and never exported.
func SetSalt(b []byte) { salt = append([]byte(nil), b...) }

func hashShort(s string) string {
	if s == "" {
		return ""
	}
	h := sha256.New()
	h.Write(salt)
	h.Write([]byte(s))
	return hex.EncodeToString(h.Sum(nil))[:8]
}

func maskIP(ip string) string {
	parts := strings.Split(ip, ".")
	if len(parts) != 4 {
		return ip
	}
	// Keep last octet so the same host stays recognisable across
	// references but the network identity is hidden.
	return "192.0.2." + parts[3]
}

// sensitiveValueKeyRegex names the JSON keys whose VALUE is personal even though
// the value itself carries no hint of what it is.
//
// scrubPII can only work on the string in front of it, and a bare "MyHomeNet"
// looks like nothing: the SSID hint pattern needs the word "ssid" to be IN the
// text, which is true for a config FILE and false for structured JSON, where
// "ssid" is the key and the network name is a plain value one level down. So
// debugState.wlan_configured.networks[].ssid walked straight through a scrub the
// bundle README promises ("SSIDs and Wi-Fi passwords never leave the host"), and
// a reporter's four household network names ended up in a bundle attached to a
// public issue (2026-08-11, #592). Keying the scrub on the FIELD closes that,
// and it closes it for any future field with the same shape.
var sensitiveValueKeyRegex = regexp.MustCompile(`(?i)^(ssid|ssid_name|psk|passphrase|password|passwd|pwd|wifi_?password|pre_?shared_?key)$`)

// anonymizeDebugState walks the /api/debug/state map and scrubs
// every string value. Nested maps and slices are walked
// recursively. Non-string leaves are untouched (booleans, numbers).
// A string sitting under a sensitive key is dropped entirely rather than
// scrubbed, because its value IS the secret.
func anonymizeDebugState(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		if s, ok := v.(string); ok && s != "" && sensitiveValueKeyRegex.MatchString(k) {
			out[k] = redactKeyedValue(k, s)
			continue
		}
		out[k] = anonymizeAny(v)
	}
	return out
}

// redactKeyedValue is what a value under a sensitive key becomes: a network
// name turns into its SSID# tag (so two networks stay apart), a secret into
// the plain marker. A value that is already a marker stays as it is.
func redactKeyedValue(key, val string) string {
	if ssidKeyFold(key) {
		if isSSIDMarker(val) {
			return val
		}
		return SSIDTag(val)
	}
	return "<REDACTED>"
}

func anonymizeAny(v any) any {
	switch t := v.(type) {
	case string:
		return scrubPII(t)
	case []any:
		for i, item := range t {
			t[i] = anonymizeAny(item)
		}
		return t
	case map[string]any:
		return DebugState(t)
	default:
		return v
	}
}

// speakerNameKeys are the keys whose value is a speaker's own name.
// Hashed rather than kept, the same way the bundle hashes it.
var speakerNameKeys = map[string]bool{"name": true, "friendlyName": true, "friendlyname": true}

// speakerSiblingKeys mark an object as describing a SPEAKER. Only then is a
// "name" next to them a speaker name.
//
// The distinction is the whole difference between anonymising and
// vandalising: "name" is also the station on a preset, the folder in a media
// library and the section in a log. Hashing all of them would leave a
// diagnostic nobody can read, which is why the desktop bundle runs its
// blanket name pass over the zone document alone and nowhere else.
var speakerSiblingKeys = []string{"deviceID", "deviceId", "mac", "macAddress", "ip", "host", "master", "members", "slaves", "port"}

func looksLikeSpeaker(m map[string]any) bool {
	for _, k := range speakerSiblingKeys {
		if _, ok := m[k]; ok {
			return true
		}
	}
	return false
}

// ObjectNamesAccount reports whether a decoded JSON object describes a linked
// account: one of its account fields holds a personal value, or it says
// hasAccount. Its displayName is then the account's nickname, which belongs to
// the same person and no pattern recognises on its own ("DeezerUser").
func ObjectNamesAccount(m map[string]any) bool {
	for k, v := range m {
		if !IsAccountKey(k) {
			continue
		}
		if s, ok := v.(string); ok && AccountValueIsPersonal(k, s) {
			return true
		}
	}
	switch h := m["hasAccount"].(type) {
	case bool:
		return h
	case string:
		return strings.EqualFold(h, "true")
	}
	return false
}

// DebugState anonymises a speaker's /api/debug/state in place of the flat
// text scrub, which cannot see a secret that sits as a bare value under a
// key. Nested maps and slices are walked; numbers and booleans are left
// alone, except a number under an account key, which is an account id.
//
// An account field is masked by its KEY (AccountValueIsPersonal), the same
// rule the text pass applies to account=..., and with the same token, so a
// log line and a JSON field naming one account agree within a bundle.
func DebugState(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	speaker := looksLikeSpeaker(in)
	namesAccount := ObjectNamesAccount(in)
	for k, v := range in {
		if str, ok := v.(string); ok && str != "" {
			switch {
			case sensitiveValueKeyRegex.MatchString(k):
				out[k] = redactKeyedValue(k, str)
				continue
			case speaker && speakerNameKeys[k]:
				out[k] = "NAME#" + hashShort(str)
				continue
			case IsAccountKey(k) && AccountValueIsPersonal(k, str):
				out[k] = maskAccountValue(str)
				continue
			case namesAccount && strings.EqualFold(k, "displayName"):
				out[k] = maskAccountValue(str)
				continue
			case personalKeyRegex.MatchString(k):
				out[k] = maskPersonalValue(k, str)
				continue
			}
		}
		if _, ok := v.(float64); ok && personalKeyRegex.MatchString(k) {
			out[k] = personalMark
			continue
		}
		if f, ok := v.(float64); ok && IsAccountKey(k) {
			out[k] = maskAccountValue(strconv.FormatFloat(f, 'f', -1, 64))
			continue
		}
		out[k] = anonymizeAny(v)
	}
	return out
}

// ScrubPII removes every personal identifier from s: addresses, hardware
// addresses, device ids, speaker names, network names and Wi-Fi secrets, and
// the account segment of user-home paths. Use it for anything that leaves the
// machine and is not shown back to its own owner.
func ScrubPII(s string) string { return scrubPII(s) }

// ScrubIdentities is ScrubPII without the address masking, for the one text
// that must keep its addresses: a failure report shown to the user about their
// own equipment, where the real addresses are the point.
func ScrubIdentities(s string) string { return scrubIdentities(s) }

// RedactSSIDs removes network names and Wi-Fi secrets only.
func RedactSSIDs(s string) string { return redactSSIDs(s) }

// MaskIP rewrites an address into the documentation range, keeping the last
// octet so the same host stays recognisable across references.
func MaskIP(ip string) string { return maskIP(ip) }

// MaskIPs masks every address in s and changes nothing else. For callers
// that anonymise a structured document themselves and only need this one
// pass at the end.
func MaskIPs(s string) string {
	return ipv4Regex.ReplaceAllStringFunc(s, func(ip string) string { return maskIP(ip) })
}

// HashShort is the stable pseudonym for an identifier: the first 8 hex chars of
// a salted SHA256. Stable for as long as the exporting machine keeps its salt,
// so the same speaker is recognisable across two reports months apart, and
// meaningless to anybody who does not have that salt.
func HashShort(s string) string { return hashShort(s) }
