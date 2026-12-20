package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/hosts"
)

// cloudRig is a console experiment with every outside effect stubbed: a real
// hosts manager on a temp file, a recorded SIGHUP, a fixed speaker type.
type cloudRig struct {
	c       *consoleCloud
	mgr     *hosts.Manager
	path    string
	hups    []int
	addrUp  bool
	log     *bytes.Buffer
	tlsRec  *consoleTLSRecorder
	typeErr error
}

func newCloudRig(t *testing.T, speakerType string, procs []dnsmasqProc) *cloudRig {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hosts")
	if err := os.WriteFile(path, []byte("127.0.0.1\tlocalhost\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	g := &cloudRig{path: path, addrUp: true, log: &bytes.Buffer{}, tlsRec: newConsoleTLSRecorder()}
	g.mgr = hosts.New(path, nil)
	logger := slog.New(slog.NewTextHandler(g.log, nil))
	g.c = &consoleCloud{
		state:       "not started",
		dnsmasq:     func() []dnsmasqProc { return procs },
		hup:         func(pid int) error { g.hups = append(g.hups, pid); return nil },
		hasAddr:     func(string) bool { return g.addrUp },
		tlsRec:      g.tlsRec,
		typeRetries: []time.Duration{0},
		markPath:    filepath.Join(filepath.Dir(path), "redirect-mark"),
	}
	g.c.configure(g.mgr, func(context.Context) (string, error) { return speakerType, g.typeErr }, logger)
	return g
}

func (g *cloudRig) hostsText(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(g.path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The link the console recorder hands over: module 203.0.113.1, console .2.
func testLink() linkNet { return testNetView().links[0] }

const tLifestyleDnsmasq = "/usr/sbin/dnsmasq -k -i usb0 --dhcp-range=203.0.113.2,203.0.113.2"

// On a Lifestyle module the three names point at the module's link address
// (not 127.0.0.1), dnsmasq gets exactly one SIGHUP, and the TLS recorder
// starts watching the console.
func TestConsoleCloudPointsNamesOnLifestyle(t *testing.T) {
	g := newCloudRig(t, "Lifestyle", []dnsmasqProc{{pid: 42, cmdline: tLifestyleDnsmasq}, {pid: 7, cmdline: "dnsmasq -i wlan1"}})
	if err := g.mgr.Apply(hosts.DefaultEntries()); err != nil {
		t.Fatal(err)
	}
	g.c.linkFound(context.Background(), testLink())

	text := g.hostsText(t)
	for _, n := range hosts.ConsoleNames {
		if !strings.Contains(text, "203.0.113.1\t"+n+"\n") {
			t.Fatalf("%s not on the link address:\n%s", n, text)
		}
		if strings.Contains(text, "127.0.0.1\t"+n+"\n") {
			t.Fatalf("%s still on loopback:\n%s", n, text)
		}
	}
	if len(g.hups) != 1 || g.hups[0] != 42 {
		t.Fatalf("SIGHUPs %v, want exactly one to the dnsmasq serving usb0", g.hups)
	}
	if !g.tlsRec.isPeer("203.0.113.2:40000") || g.tlsRec.isPeer("203.0.113.1:40000") {
		t.Fatal("TLS recorder does not watch the console (and only the console)")
	}
	s := g.c.snapshot()
	if !strings.HasPrefix(s.State, "active") || !strings.Contains(s.DNSReload, "SIGHUP sent to 1") || s.ReloadedAt == nil {
		t.Fatalf("snapshot: %+v", s)
	}
	for _, want := range []string{"the console's Bose names point at STR", "dnsmasq told to read the hosts file again"} {
		if !strings.Contains(g.log.String(), want) {
			t.Fatalf("log lacks %q:\n%s", want, g.log.String())
		}
	}

	// A second link report, a later rewrite and the health tick never signal again.
	g.c.linkFound(context.Background(), testLink())
	if err := g.mgr.Apply(hosts.DefaultEntries()); err != nil {
		t.Fatal(err)
	}
	g.c.check()
	if len(g.hups) != 1 {
		t.Fatalf("SIGHUPs %v after repeats, want one", g.hups)
	}
}

// Anything that is not a Lifestyle module is left alone: no hosts change, no
// signal, no TLS watching.
func TestConsoleCloudOffElsewhere(t *testing.T) {
	for _, typ := range []string{"SoundTouch 300", "SoundTouch 20", "Cinemate", ""} {
		g := newCloudRig(t, typ, []dnsmasqProc{{pid: 42, cmdline: tLifestyleDnsmasq}})
		if err := g.mgr.Apply(hosts.DefaultEntries()); err != nil {
			t.Fatal(err)
		}
		before := g.hostsText(t)
		g.c.linkFound(context.Background(), testLink())
		if g.hostsText(t) != before || len(g.hups) != 0 || g.tlsRec.isPeer("203.0.113.2:1") {
			t.Fatalf("type %q: the experiment acted", typ)
		}
		if s := g.c.snapshot(); !strings.HasPrefix(s.State, "off") {
			t.Fatalf("type %q: state %q", typ, s.State)
		}
	}
	// An unreadable type is off too.
	g := newCloudRig(t, "", []dnsmasqProc{{pid: 42, cmdline: tLifestyleDnsmasq}})
	g.typeErr = errors.New("connection refused")
	g.c.linkFound(context.Background(), testLink())
	if len(g.hups) != 0 || !strings.HasPrefix(g.c.snapshot().State, "off") {
		t.Fatalf("unknown type acted: %+v", g.c.snapshot())
	}
	// A Lifestyle whose dnsmasq ignores /etc/hosts is left alone.
	g = newCloudRig(t, "Lifestyle", []dnsmasqProc{{pid: 42, cmdline: tLifestyleDnsmasq + " --no-hosts"}})
	if err := g.mgr.Apply(hosts.DefaultEntries()); err != nil {
		t.Fatal(err)
	}
	g.c.linkFound(context.Background(), testLink())
	if len(g.hups) != 0 || strings.Contains(g.hostsText(t), "203.0.113.1") {
		t.Fatal("--no-hosts dnsmasq: the experiment acted")
	}
}

// A dnsmasq with --localise-queries keeps 127.0.0.1 first for the module.
func TestConsoleCloudKeepsLoopbackWithLocaliseQueries(t *testing.T) {
	g := newCloudRig(t, "Lifestyle", []dnsmasqProc{{pid: 42, cmdline: tLifestyleDnsmasq + " --localise-queries"}})
	if err := g.mgr.Apply(hosts.DefaultEntries()); err != nil {
		t.Fatal(err)
	}
	g.c.linkFound(context.Background(), testLink())
	text := g.hostsText(t)
	lo := strings.Index(text, "127.0.0.1\tstreaming.bose.com\n")
	link := strings.Index(text, "203.0.113.1\tstreaming.bose.com\n")
	if lo < 0 || link < 0 || lo > link {
		t.Fatalf("loopback not first:\n%s", text)
	}
}

// A link found before marge answers (only the Alexa entries written) waits:
// the SIGHUP goes out with the write of the full block, once.
func TestConsoleCloudReloadWaitsForFullBlock(t *testing.T) {
	g := newCloudRig(t, "Lifestyle", []dnsmasqProc{{pid: 42, cmdline: tLifestyleDnsmasq}})
	if err := g.mgr.Apply(hosts.IoTEntries()); err != nil {
		t.Fatal(err)
	}
	g.c.linkFound(context.Background(), testLink())
	if len(g.hups) != 0 {
		t.Fatalf("SIGHUP before the names were written: %v", g.hups)
	}
	if err := g.mgr.Apply(hosts.DefaultEntries()); err != nil {
		t.Fatal(err)
	}
	if len(g.hups) != 1 {
		t.Fatalf("SIGHUPs %v after the full block, want one", g.hups)
	}
}

// When the link address disappears the names go back on loopback for the
// module, and come back when it returns, without a second SIGHUP.
func TestConsoleCloudCheckPausesWhenLinkGone(t *testing.T) {
	g := newCloudRig(t, "Lifestyle", []dnsmasqProc{{pid: 42, cmdline: tLifestyleDnsmasq}})
	if err := g.mgr.Apply(hosts.DefaultEntries()); err != nil {
		t.Fatal(err)
	}
	g.c.linkFound(context.Background(), testLink())
	g.addrUp = false
	g.c.check()
	text := g.hostsText(t)
	if !strings.Contains(text, "127.0.0.1\tstreaming.bose.com\n") || strings.Contains(text, "203.0.113.1") {
		t.Fatalf("names not back on loopback:\n%s", text)
	}
	if !strings.HasPrefix(g.c.snapshot().State, "paused") {
		t.Fatalf("state %q", g.c.snapshot().State)
	}
	g.addrUp = true
	g.c.check()
	if !strings.Contains(g.hostsText(t), "203.0.113.1\tstreaming.bose.com\n") {
		t.Fatal("names not pointed again after the link came back")
	}
	if len(g.hups) != 1 {
		t.Fatalf("SIGHUPs %v, want one", g.hups)
	}
}

// The console_tls section: what the console did, without an address.
func TestConsoleTLSSectionShowsHandshakesAndPaths(t *testing.T) {
	g := newCloudRig(t, "Lifestyle", []dnsmasqProc{{pid: 42, cmdline: tLifestyleDnsmasq}})
	if err := g.mgr.Apply(hosts.DefaultEntries()); err != nil {
		t.Fatal(err)
	}
	g.c.linkFound(context.Background(), testLink())
	rec := g.tlsRec
	now := time.Date(2026, 12, 19, 20, 0, 0, 0, time.UTC)

	// A refused handshake, as net/http reports it.
	rec.hello("203.0.113.2:41000", "streaming.bose.com")
	if !rec.noteErrorLine("http: TLS handshake error from 203.0.113.2:41000: remote error: tls: unknown certificate authority", now) {
		t.Fatal("console handshake error not taken")
	}
	// A LAN device's error is not the console's.
	if rec.noteErrorLine("http: TLS handshake error from 192.0.2.7:5000: EOF", now) {
		t.Fatal("LAN error taken as the console's")
	}
	// An accepted handshake and two requests.
	h := withConsoleTLS(rec, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	for _, p := range []string{"/streaming/account/1234567/device/A0B1C2D3E4F5/presets?token=secret", "/missing", "/missing"} {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		req.RemoteAddr = "203.0.113.2:41001"
		req.TLS = &tls.ConnectionState{ServerName: "content.api.bose.io", Version: tls.VersionTLS12}
		h.ServeHTTP(httptest.NewRecorder(), req)
	}
	// The module's own request is not recorded.
	req := httptest.NewRequest(http.MethodGet, "/own", nil)
	req.RemoteAddr = "203.0.113.1:41002"
	h.ServeHTTP(httptest.NewRecorder(), req)

	b, err := json.Marshal(consoleTLSDebugSectionFor(g.c, rec))
	if err != nil {
		t.Fatal(err)
	}
	js := string(b)
	for _, want := range []string{
		`"handshakesAccepted":1`, `"handshakeErrors":1`,
		`"outcome":"error","sni":"streaming.bose.com"`, `"error":"remote error: tls: unknown certificate authority"`,
		`"outcome":"accepted","sni":"content.api.bose.io","version":"TLS 1.2"`,
		`"path":"/streaming/account/{id}/device/{id}/presets","status":200`,
		`"path":"/missing","status":404,"tls":true,"sni":"content.api.bose.io","count":2`,
		`"state":"active`,
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("section lacks %s:\n%s", want, js)
		}
	}
	for _, leak := range []string{"203.0.113", "192.0.2", "secret", "token", "/own"} {
		if strings.Contains(js, leak) {
			t.Fatalf("section carries %q:\n%s", leak, js)
		}
	}
	logs := g.log.String()
	for _, want := range []string{`msg="console TLS handshake failed" sni=streaming.bose.com err="remote error: tls: unknown certificate authority"`,
		`msg="console TLS handshake accepted" sni=content.api.bose.io`, `msg="console asked STR" method=GET path=/missing status=404`} {
		if !strings.Contains(logs, want) {
			t.Fatalf("log lacks %s:\n%s", want, logs)
		}
	}
	if strings.Count(logs, `path=/missing`) != 1 {
		t.Fatalf("a repeated request is logged again:\n%s", logs)
	}
}

// The recorder's INFO lines are rate-limited.
func TestConsoleTLSLogBudget(t *testing.T) {
	rec := newConsoleTLSRecorder()
	buf := &bytes.Buffer{}
	now := time.Date(2026, 12, 19, 20, 0, 0, 0, time.UTC)
	rec.watch(testLink(), slog.New(slog.NewTextHandler(buf, nil)), now)
	for i := 0; i < 100; i++ {
		rec.noteErrorLine(fmt.Sprintf("http: TLS handshake error from 203.0.113.2:%d: EOF", 40000+i), now)
	}
	if n := strings.Count(buf.String(), "\n"); n != consoleTLSLogBurst {
		t.Fatalf("logged %d lines, budget %d", n, consoleTLSLogBurst)
	}
	rec.noteErrorLine("http: TLS handshake error from 203.0.113.2:5000: EOF", now.Add(time.Minute))
	if !strings.Contains(buf.String(), "suppressed=") {
		t.Fatalf("suppressed count missing:\n%s", buf.String())
	}
	if s := rec.snapshot(); s.HandshakeErrors != 101 || len(s.Recent) != consoleTLSMaxEvents {
		t.Fatalf("errors=%d recent=%d", s.HandshakeErrors, len(s.Recent))
	}
}

func TestConsolePathLabel(t *testing.T) {
	cases := map[string]string{
		"":                                 "/",
		"/":                                "/",
		"/marge/streaming/sourceproviders": "/marge/streaming/sourceproviders",
		"/v1/accounts/1234567/devices":     "/v1/accounts/{id}/devices",
		"/device/A0B1C2D3E4F5/x":           "/device/{id}/x",
		"/u/someone@example.com/p":         "/u/{email}/p",
		"/u/someone%40example.com/p":       "/u/{email}/p",
		"/oauth/device/0a1b2c3d-1111-2222-3333-444455556666/music": "/oauth/device/{id}/music",
		"/x/" + strings.Repeat("a", 50):                            "/x/{long}",
		"/feed/beef":                                               "/feed/beef",
	}
	for in, want := range cases {
		if got := consolePathLabel(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

// Every other client of marge passes the wrapper untouched.
func TestWithConsoleTLSPassesOthers(t *testing.T) {
	rec := newConsoleTLSRecorder()
	rec.watch(testLink(), nil, time.Now())
	called := 0
	h := withConsoleTLS(rec, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called++
		if _, ok := w.(*consoleStatusWriter); ok {
			t.Fatal("a non-console request got the wrapped writer")
		}
	}))
	for _, remote := range []string{"127.0.0.1:1", "192.0.2.7:1", "203.0.113.1:1"} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = remote
		h.ServeHTTP(httptest.NewRecorder(), req)
	}
	if called != 3 || len(rec.snapshot().Requests) != 0 {
		t.Fatalf("called=%d requests=%d", called, len(rec.snapshot().Requests))
	}
}

// The handshake hook leaves the TLS config as it is for the handshake.
func TestWithConsoleHelloReturnsNoConfig(t *testing.T) {
	cfg := withConsoleHello(newConsoleTLSRecorder(), &tls.Config{MinVersion: tls.VersionTLS12})
	got, err := cfg.GetConfigForClient(&tls.ClientHelloInfo{ServerName: "streaming.bose.com"})
	if got != nil || err != nil {
		t.Fatalf("hook changed the handshake: %v %v", got, err)
	}
}

func TestDnsmasqFlags(t *testing.T) {
	if !servesIface("dnsmasq -k -i usb0", "usb0") || !servesIface("dnsmasq --interface=usb0", "usb0") ||
		!servesIface("dnsmasq --interface usb0", "usb0") || !servesIface("dnsmasq -iusb0", "usb0") ||
		servesIface("dnsmasq -i usb1", "usb0") || servesIface("dnsmasq -i usb0", "") {
		t.Fatal("servesIface")
	}
	if !dnsmasqIgnoresHosts("dnsmasq -h") || !dnsmasqIgnoresHosts("dnsmasq --no-hosts") || dnsmasqIgnoresHosts("dnsmasq -k") {
		t.Fatal("dnsmasqIgnoresHosts")
	}
	if !dnsmasqLocalises("dnsmasq -y") || !dnsmasqLocalises("dnsmasq --localise-queries") || dnsmasqLocalises("dnsmasq -k") {
		t.Fatal("dnsmasqLocalises")
	}
	if !isLifestyleType("Lifestyle") || !isLifestyleType("Lifestyle 650") || isLifestyleType("SoundTouch 20") {
		t.Fatal("isLifestyleType")
	}
}

// The measurement round (#2091): on a Lifestyle the names stay on the plain
// block (127.0.0.1 for the module, nothing for the console), dnsmasq gets no
// signal, the TLS recorder still watches, and the state says so.
func TestConsoleMeasurementRoundLeavesNamesAlone(t *testing.T) {
	g := newCloudRig(t, "Lifestyle", []dnsmasqProc{{pid: 42, cmdline: tLifestyleDnsmasq}})
	g.c.measure = true
	if err := g.mgr.Apply(hosts.DefaultEntries()); err != nil {
		t.Fatal(err)
	}
	g.c.linkFound(context.Background(), testLink())

	text := g.hostsText(t)
	if strings.Contains(text, "203.0.113.1") || !strings.Contains(text, "127.0.0.1\tstreaming.bose.com\n") {
		t.Fatalf("hosts changed in the measurement round:\n%s", text)
	}
	if len(g.hups) != 0 {
		t.Fatalf("SIGHUPs %v in the measurement round, want none", g.hups)
	}
	if !g.tlsRec.isPeer("203.0.113.2:40000") {
		t.Fatal("TLS recorder stopped watching the console")
	}
	s := g.c.snapshot()
	if s.State != consoleStateMeasuring || !strings.Contains(s.Strategy, "measurement round") {
		t.Fatalf("snapshot: %+v", s)
	}
	g.c.check()
	if len(g.hups) != 0 || strings.Contains(g.hostsText(t), "203.0.113.1") {
		t.Fatal("the health tick pointed the names after all")
	}
}

// A speaker whose earlier agent run (same boot) had pointed the names: the
// first Apply of the new run takes the link lines out of the file, and the
// state says when the running dnsmasq is the one that was told about them.
func TestConsoleMeasurementRestoresAnEarlierRun(t *testing.T) {
	procs := []dnsmasqProc{{pid: 42, cmdline: tLifestyleDnsmasq}}
	old := newCloudRig(t, "Lifestyle", procs)
	if err := old.mgr.Apply(hosts.DefaultEntries()); err != nil {
		t.Fatal(err)
	}
	old.c.linkFound(context.Background(), testLink())
	if len(old.hups) != 1 || !strings.Contains(old.hostsText(t), "203.0.113.1\tstreaming.bose.com\n") {
		t.Fatal("the earlier run did not point the names")
	}

	for _, tc := range []struct {
		name  string
		procs []dnsmasqProc
		want  string
	}{
		{"same dnsmasq", procs, consoleStateHeld},
		{"dnsmasq restarted", []dnsmasqProc{{pid: 43, cmdline: tLifestyleDnsmasq}}, consoleStateMeasuring},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hups []int
			mgr := hosts.New(old.path, nil)
			c := &consoleCloud{
				state:       "not started",
				measure:     true,
				dnsmasq:     func() []dnsmasqProc { return tc.procs },
				hup:         func(pid int) error { hups = append(hups, pid); return nil },
				hasAddr:     func(string) bool { return true },
				tlsRec:      newConsoleTLSRecorder(),
				typeRetries: []time.Duration{0},
				markPath:    old.c.markPath,
			}
			c.configure(mgr, func(context.Context) (string, error) { return "Lifestyle", nil }, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
			if err := mgr.Apply(hosts.DefaultEntries()); err != nil {
				t.Fatal(err)
			}
			c.linkFound(context.Background(), testLink())
			text := old.hostsText(t)
			if strings.Contains(text, "203.0.113.1") {
				t.Fatalf("link lines left in the file:\n%s", text)
			}
			for _, n := range []string{"streaming.bose.com", "content.api.bose.io"} {
				if !strings.Contains(text, "127.0.0.1\t"+n+"\n") {
					t.Fatalf("%s not back on loopback:\n%s", n, text)
				}
			}
			if len(hups) != 0 {
				t.Fatalf("SIGHUPs %v, want none", hups)
			}
			if got := c.snapshot().State; got != tc.want {
				t.Fatalf("state %q, want %q", got, tc.want)
			}
		})
	}
}
