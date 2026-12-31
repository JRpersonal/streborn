package mobilebeta

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const (
	tf    = "https://testflight.apple.com/join/AbCdEf12"
	grp   = "https://groups.google.com/g/st-reborn-beta"
	optIn = "https://play.google.com/apps/testing/de.streborn.app"
	fb    = "https://github.com/JRpersonal/streborn/discussions/9999"
	ios   = "https://apps.apple.com/app/id123456789"
	play  = "https://play.google.com/store/apps/details?id=de.streborn.app"
)

func TestParseBetaKeepsTheLinksOnTheirHosts(t *testing.T) {
	c := Parse([]byte(`{"state":"beta","ios":"` + tf + `","androidGroup":"` + grp + `","androidOptIn":"` + optIn + `","feedback":"` + fb + `"}`))
	want := Config{State: StateBeta, IOS: tf, AndroidGroup: grp, AndroidOptIn: optIn, Feedback: fb}
	if c != want {
		t.Fatalf("got %+v, want %+v", c, want)
	}
	if !c.Open() {
		t.Fatal("a beta with links is open")
	}
}

func TestParseBetaWithOneStoreLinkMovesOnlyThatPlatform(t *testing.T) {
	links := `"ios":"` + tf + `","androidGroup":"` + grp + `","androidOptIn":"` + optIn + `","feedback":"` + fb + `"`
	for name, tc := range map[string]struct {
		store string
		want  Config
	}{
		"iPhone in the App Store": {
			`"iosStore":"` + ios + `","androidStore":""`,
			Config{State: StateBeta, IOSStore: ios, AndroidGroup: grp, AndroidOptIn: optIn, Feedback: fb},
		},
		"Android in Google Play": {
			`"androidStore":"` + play + `"`,
			Config{State: StateBeta, IOS: tf, AndroidStore: play, Feedback: fb},
		},
		"both": {
			`"iosStore":"` + ios + `","androidStore":"` + play + `"`,
			Config{State: StateStore, IOSStore: ios, AndroidStore: play, Feedback: fb},
		},
		"a link on another host leaves the beta way": {
			`"iosStore":"https://example.com/app/id1"`,
			Config{State: StateBeta, IOS: tf, AndroidGroup: grp, AndroidOptIn: optIn, Feedback: fb},
		},
	} {
		if c := Parse([]byte(`{"state":"beta",` + links + `,` + tc.store + `}`)); c != tc.want {
			t.Errorf("%s: got %+v, want %+v", name, c, tc.want)
		}
	}
}

func TestParseReadsTheObjectUnderMobileBeta(t *testing.T) {
	c := Parse([]byte(`{"version":"v1.21.0","mobileBeta":{"state":"beta","ios":"` + tf + `"}}`))
	if c.State != StateBeta || c.IOS != tf {
		t.Fatalf("got %+v", c)
	}
}

func TestParseStoreDropsTheBetaLinks(t *testing.T) {
	c := Parse([]byte(`{"state":"store","ios":"` + tf + `","iosStore":"` + ios + `","androidStore":"` + play + `"}`))
	want := Config{State: StateStore, IOSStore: ios, AndroidStore: play, Feedback: DefaultFeedback}
	if c != want {
		t.Fatalf("got %+v, want %+v", c, want)
	}
}

func TestParseIsOffUnlessTheStateSaysOtherwise(t *testing.T) {
	cases := map[string]string{
		"empty":                 ``,
		"not json":              `<html>`,
		"array":                 `[1,2]`,
		"update.json today":     `{"version":"v1.20.5","notes":"..."}`,
		"no state":              `{"ios":"` + tf + `"}`,
		"off":                   `{"state":"off","ios":"` + tf + `"}`,
		"unknown state":         `{"state":"open","ios":"` + tf + `"}`,
		"state not a string":    `{"state":1}`,
		"mobileBeta not object": `{"mobileBeta":"beta"}`,
	}
	for name, in := range cases {
		if c := Parse([]byte(in)); c != Off() {
			t.Errorf("%s: got %+v, want Off", name, c)
		}
	}
}

func TestParseDropsEveryLinkThatIsNotItsOwnStoreLink(t *testing.T) {
	for _, bad := range []string{
		"http://testflight.apple.com/join/x",
		"https://testflight.apple.com.evil.example/join/x",
		"https://example.com/join/x",
		"https://testflight.apple.com:8443/join/x",
		"https://user@testflight.apple.com/join/x",
		"javascript:alert(1)",
		optIn,
	} {
		c := Parse([]byte(`{"mobileBeta":{"state":"beta","ios":"` + bad + `"}}`))
		if c.State != StateBeta || c.IOS != "" {
			t.Errorf("%s: got %+v (the step stays, its button waits for a real link)", bad, c)
		}
	}
	if c := Parse([]byte(`{"state":"beta","ios":5}`)); c.State != StateBeta || c.IOS != "" {
		t.Errorf("a number is no link: %+v", c)
	}
}

func TestParseSendsFeedbackOutsideTheRepoToTheDiscussions(t *testing.T) {
	for _, bad := range []string{
		"",
		"https://github.com/someone/else/discussions/1",
		"https://github.com/JRpersonal/streborn-evil/issues/1",
		"https://gist.github.com/JRpersonal/streborn",
	} {
		c := Parse([]byte(`{"state":"beta","ios":"` + tf + `","feedback":"` + bad + `"}`))
		if c.Feedback != DefaultFeedback || c.State != StateBeta {
			t.Errorf("%q: got %+v", bad, c)
		}
	}
}

func TestParseABetaWithoutLinksYetStillOpens(t *testing.T) {
	// Launch day order on the website: the state goes to "beta" while a link
	// may still follow; the step then says the link follows shortly.
	c := Parse([]byte(`{"mobileBeta":{"state":"beta","ios":"","androidGroup":"` + grp + `","androidOptIn":""}}`))
	want := Config{State: StateBeta, AndroidGroup: grp, Feedback: DefaultFeedback}
	if c != want {
		t.Fatalf("got %+v, want %+v", c, want)
	}
}

func TestFetch(t *testing.T) {
	body := `{"version":"v1.21.0","mobileBeta":{"state":"beta","ios":"` + tf + `"}}`
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ua := r.Header.Get("User-Agent"); !strings.HasPrefix(ua, "STReborn") {
			t.Errorf("user agent %q", ua)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	client := srv.Client()
	client.Transport = rewrite{srv.URL, client.Transport}

	c, err := Fetch(context.Background(), client, "STReborn-Test")
	if err != nil || c.IOS != tf {
		t.Fatalf("got %+v, %v", c, err)
	}
	status = http.StatusNotFound
	if c, err := Fetch(context.Background(), client, "STReborn-Test"); err != nil || c != Off() {
		t.Fatalf("404: got %+v, %v (no file yet means off, not an error)", c, err)
	}
	status = http.StatusInternalServerError
	if c, err := Fetch(context.Background(), client, "STReborn-Test"); err == nil || c != Off() {
		t.Fatalf("500: got %+v, %v", c, err)
	}
}

// rewrite sends every request to the test server.
type rewrite struct {
	base string
	next http.RoundTripper
}

func (r rewrite) RoundTrip(req *http.Request) (*http.Response, error) {
	u := *req.URL
	u.Scheme = "http"
	u.Host = strings.TrimPrefix(r.base, "http://")
	req2 := req.Clone(req.Context())
	req2.URL = &u
	return r.next.RoundTrip(req2)
}
