// Package mobilebeta reads the switch for the ST Reborn mobile app beta.
//
// STR's own app for iPhone and Android goes through a public beta first
// (TestFlight on iOS, a Google Play closed test on Android), and then into the
// stores. The desktop app and the phone page invite people to it, but only
// once the beta is actually open: the links come from a small file on the
// website, so the invitation appears on launch day without an STR release, and
// turns into "Get the app" the day the apps are in the stores (discussion
// #1123, Jens 2026-12-20).
//
// The switch is the "mobileBeta" object in the website's update manifest
// (URL below, built by the streborn-website repo):
//
//	"mobileBeta": {
//	  "state":        "off" | "beta" | "store",
//	  "ios":          "https://testflight.apple.com/join/...",      // beta, iPhone
//	  "androidGroup": "https://groups.google.com/g/...",            // beta, Android step 1
//	  "androidOptIn": "https://play.google.com/apps/testing/...",   // beta, Android step 2
//	  "feedback":     "https://github.com/JRpersonal/streborn/discussions/...",
//	  "iosStore":     "https://apps.apple.com/app/...",             // store, or beta with only the iPhone app out
//	  "androidStore": "https://play.google.com/store/apps/details?id=de.streborn.app"
//	}
//
// The two platforms need not reach their stores together. In state "beta" a
// store link moves its own platform to its store way and drops that platform's
// beta links, while the other platform keeps its beta steps ("beta" with
// iosStore: the iPhone app comes from the App Store, Android stays in the
// closed test). With both store links set, "beta" reads as "store". STR
// versions up to v1.26.3 ignore the store links in state "beta" and go on
// showing the beta links, so the file keeps "ios" filled next to "iosStore" for
// them, and no new state value may be invented: they would read it as "off".
//
// A bare object of that shape (no "mobileBeta" key around it) is read too.
// update-check.php, which the desktop app's update banner asks, passes only its
// own fields on, so this reads update.json itself.
//
// Everything is checked before anything is shown, because the links end up as
// buttons and QR codes: only https, and every field only on the host it belongs
// to. A link that fails, or is empty, is "" and the step shows "The link
// follows shortly" instead of a button. An empty feedback link is the STR
// Discussions. A missing file, an unknown state or anything unparsable is
// "off", so the invitation can only ever appear on purpose.
//
// It lives outside internal/ because the desktop app is its own Go module and
// imports it too (the same rule as versioncmp).
package mobilebeta

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// URL is the website manifest the switch lives in (repo streborn-website).
const URL = "https://st-reborn.de/api/update.json"

// DefaultFeedback is where feedback goes when the switch names no thread.
const DefaultFeedback = "https://github.com/JRpersonal/streborn/discussions"

// States.
const (
	StateOff   = "off"
	StateBeta  = "beta"
	StateStore = "store"
)

// Config is the checked switch. The JSON names are the file's and the ones the
// desktop app and the phone page read.
type Config struct {
	State        string `json:"state"`
	IOS          string `json:"ios,omitempty"`
	AndroidGroup string `json:"androidGroup,omitempty"`
	AndroidOptIn string `json:"androidOptIn,omitempty"`
	Feedback     string `json:"feedback,omitempty"`
	IOSStore     string `json:"iosStore,omitempty"`
	AndroidStore string `json:"androidStore,omitempty"`
}

// Off is the answer whenever there is nothing to show.
func Off() Config { return Config{State: StateOff} }

// Open reports whether the invitation shows at all.
func (c Config) Open() bool { return c.State == StateBeta || c.State == StateStore }

// Map is the config as strings, the shape the desktop binding hands to the UI.
func (c Config) Map() map[string]string {
	return map[string]string{
		"state":        c.State,
		"ios":          c.IOS,
		"androidGroup": c.AndroidGroup,
		"androidOptIn": c.AndroidOptIn,
		"feedback":     c.Feedback,
		"iosStore":     c.IOSStore,
		"androidStore": c.AndroidStore,
	}
}

// Parse checks a file's bytes. It never fails: what it cannot use reads as Off.
func Parse(b []byte) Config {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(b, &top); err != nil {
		return Off()
	}
	raw := b
	if inner, ok := top["mobileBeta"]; ok {
		raw = inner
	}
	var in map[string]any
	if err := json.Unmarshal(raw, &in); err != nil {
		return Off()
	}
	str := func(k string) string {
		v, _ := in[k].(string)
		return strings.TrimSpace(v)
	}
	c := Config{
		State:        strings.ToLower(str("state")),
		IOS:          checkURL(str("ios"), "testflight.apple.com", ""),
		AndroidGroup: checkURL(str("androidGroup"), "groups.google.com", ""),
		AndroidOptIn: checkURL(str("androidOptIn"), "play.google.com", ""),
		Feedback:     checkURL(str("feedback"), "github.com", "/JRpersonal/streborn"),
		IOSStore:     checkURL(str("iosStore"), "apps.apple.com", ""),
		AndroidStore: checkURL(str("androidStore"), "play.google.com", ""),
	}
	if c.State == StateBeta && c.IOSStore != "" && c.AndroidStore != "" {
		c.State = StateStore
	}
	switch c.State {
	case StateBeta:
		if c.IOSStore != "" {
			c.IOS = ""
		}
		if c.AndroidStore != "" {
			c.AndroidGroup, c.AndroidOptIn = "", ""
		}
	case StateStore:
		c.IOS, c.AndroidGroup, c.AndroidOptIn = "", "", ""
	default:
		return Off()
	}
	if c.Feedback == "" {
		c.Feedback = DefaultFeedback
	}
	return c
}

// checkURL keeps raw when it is an https link on host (no other port, no user
// info) and, when pathPrefix is set, under that path. Anything else is "".
func checkURL(raw, host, pathPrefix string) string {
	if raw == "" || len(raw) > 512 {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Opaque != "" {
		return ""
	}
	if !strings.EqualFold(u.Host, host) {
		return ""
	}
	if pathPrefix != "" && u.Path != pathPrefix && !strings.HasPrefix(u.Path, pathPrefix+"/") {
		return ""
	}
	return u.String()
}

// Fetch reads the switch with client. A failure is an error AND Off, so a
// caller that only wants something to show can ignore the error.
func Fetch(ctx context.Context, client *http.Client, userAgent string) (Config, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, URL, nil)
	if err != nil {
		return Off(), err
	}
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return Off(), err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		// No file yet: the beta has not started. Not an error worth a log line.
		return Off(), nil
	}
	if resp.StatusCode != http.StatusOK {
		return Off(), fmt.Errorf("mobile beta switch: status %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	if err != nil {
		return Off(), err
	}
	return Parse(b), nil
}
