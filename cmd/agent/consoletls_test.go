package main

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/tlsgen"
)

// loopbackConsoleLink is a console link on loopback: the module is
// 127.0.0.2, so a test client dialling from 127.0.0.1 is the console.
func loopbackConsoleLink() linkNet {
	_, ipn, _ := net.ParseCIDR("127.0.0.0/30")
	return linkNet{name: "usb0", self: net.ParseIP("127.0.0.2").To4(), ipn: ipn}
}

// startConsoleTLSServer runs the marge-tls server as startHTTPS builds it
// (stubHTTPServer, the console hooks, ServeTLS) on a loopback port. The
// returned channel gets one value per closed connection, after the recorder
// has seen the close.
func startConsoleTLSServer(t *testing.T, rec *consoleTLSRecorder) (string, <-chan struct{}) {
	t.Helper()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	b, _, err := tlsgen.New(t.TempDir(), []string{"streaming.bose.com"}, quiet).EnsureBundle()
	if err != nil {
		t.Fatal(err)
	}
	cert, err := b.TLSCert()
	if err != nil {
		t.Fatal(err)
	}
	cfg := withConsoleHello(rec, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
	h := withConsoleTLS(rec, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	srv := stubHTTPServer("127.0.0.1:0", h, cfg, quiet, "marge-tls")
	withConsoleConnState(rec)(srv)
	hook := srv.ConnState
	if hook == nil {
		t.Fatal("withConsoleConnState set no hook")
	}
	closed := make(chan struct{}, 16)
	srv.ConnState = func(c net.Conn, st http.ConnState) {
		hook(c, st)
		if st == http.StateClosed {
			select {
			case closed <- struct{}{}:
			default:
			}
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.ServeTLS(ln, "", "") }()
	t.Cleanup(func() { _ = srv.Close() })
	return ln.Addr().String(), closed
}

func waitClosed(t *testing.T, closed <-chan struct{}) {
	t.Helper()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("server never closed the connection")
	}
}

func consoleClientTLS() *tls.Config {
	// The test talks to its own throwaway CA, so the chain is not checked.
	return &tls.Config{ServerName: "streaming.bose.com", InsecureSkipVerify: true, NextProtos: []string{"http/1.1"}} //nolint:gosec // test-only self-signed server
}

// A console that completes the handshake and hangs up without a request is
// recorded with what was negotiated, and counts as having accepted the cert.
func TestConsoleConnClosedAfterHandshakeNoRequest(t *testing.T) {
	rec := newConsoleTLSRecorder()
	logBuf := &bytes.Buffer{}
	rec.watch(loopbackConsoleLink(), slog.New(slog.NewTextHandler(logBuf, nil)), time.Now())
	addr, closed := startConsoleTLSServer(t, rec)

	conn, err := tls.Dial("tcp", addr, consoleClientTLS())
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.Handshake(); err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	waitClosed(t, closed)

	s := rec.snapshot()
	if s.Hellos != 1 || s.HandshakesCompleted != 1 || s.HandshakesOK != 1 || s.ClosedWithoutRequest != 1 ||
		s.ClosedBeforeHandshake != 0 || s.OpenConns != 0 || len(s.Requests) != 0 {
		t.Fatalf("counters: %+v", s)
	}
	if len(s.Recent) != 1 {
		t.Fatalf("events: %+v", s.Recent)
	}
	ev := s.Recent[0]
	if ev.Outcome != "closed-after-handshake-no-request" || ev.SNI != "streaming.bose.com" ||
		ev.Version != "TLS 1.3" || ev.ALPN != "http/1.1" || ev.Cipher == "" || ev.Requests != 0 || ev.ClientSent {
		t.Fatalf("event: %+v", ev)
	}
	if len(s.RecentHellos) != 1 || s.RecentHellos[0].SNI != "streaming.bose.com" ||
		s.RecentHellos[0].MaxVersion != "TLS 1.3" || strings.Join(s.RecentHellos[0].ALPN, ",") != "http/1.1" {
		t.Fatalf("hellos: %+v", s.RecentHellos)
	}
	js, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"handshakesAccepted":1`, `"handshakesCompleted":1`, `"closedWithoutRequest":1`,
		`"closedBeforeHandshake":0`, `"openConns":0`, `"recentHellos":[{`, `"alpnOffered":["http/1.1"]`,
		`"outcome":"closed-after-handshake-no-request","sni":"streaming.bose.com","version":"TLS 1.3"`, `"alpn":"http/1.1"`} {
		if !strings.Contains(string(js), want) {
			t.Fatalf("snapshot lacks %s:\n%s", want, js)
		}
	}
	if strings.Contains(string(js), "127.0.0.1") {
		t.Fatalf("snapshot carries the peer address:\n%s", js)
	}
	if !strings.Contains(logBuf.String(), `msg="console TLS connection closed" outcome=closed-after-handshake-no-request sni=streaming.bose.com version="TLS 1.3"`) {
		t.Fatalf("no INFO line for the close:\n%s", logBuf.String())
	}
}

// A connection that carried a request is counted once as accepted and its
// close names the request count.
func TestConsoleConnClosedAfterRequest(t *testing.T) {
	rec := newConsoleTLSRecorder()
	rec.watch(loopbackConsoleLink(), nil, time.Now())
	addr, closed := startConsoleTLSServer(t, rec)

	client := &http.Client{Transport: &http.Transport{TLSClientConfig: consoleClientTLS(), DisableKeepAlives: true}, Timeout: 5 * time.Second}
	resp, err := client.Get("https://" + addr + "/marge/streaming/sourceproviders")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	waitClosed(t, closed)

	s := rec.snapshot()
	if s.HandshakesOK != 1 || s.HandshakesCompleted != 1 || s.ClosedWithoutRequest != 0 || len(s.Requests) != 1 || s.OpenConns != 0 {
		t.Fatalf("counters: %+v", s)
	}
	if len(s.Recent) != 2 || s.Recent[0].Outcome != "accepted" {
		t.Fatalf("events: %+v", s.Recent)
	}
	ev := s.Recent[1]
	if ev.Outcome != "closed-after-handshake" || ev.Requests != 1 || !ev.ClientSent || ev.ALPN != "http/1.1" || ev.SNI != "streaming.bose.com" {
		t.Fatalf("close event: %+v", ev)
	}
}

// Clients other than the console leave no trace.
func TestConsoleConnIgnoresOthers(t *testing.T) {
	rec := newConsoleTLSRecorder()
	rec.watch(testLink(), nil, time.Now()) // loopback is not on this link
	addr, closed := startConsoleTLSServer(t, rec)

	conn, err := tls.Dial("tcp", addr, consoleClientTLS())
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	waitClosed(t, closed)
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: consoleClientTLS(), DisableKeepAlives: true}, Timeout: 5 * time.Second}
	resp, err := client.Get("https://" + addr + "/")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	waitClosed(t, closed)

	s := rec.snapshot()
	if s.Hellos != 0 || s.HandshakesOK != 0 || s.HandshakesCompleted != 0 || len(s.Recent) != 0 ||
		len(s.RecentHellos) != 0 || len(s.Requests) != 0 || s.OpenConns != 0 {
		t.Fatalf("a non-console client was recorded: %+v", s)
	}
}

// A connection whose handshake failed keeps the one error event net/http's
// log gave it; one that closed before any handshake gets its own event.
func TestConsoleConnClosedBeforeHandshake(t *testing.T) {
	rec := newConsoleTLSRecorder()
	now := time.Date(2026, 12, 19, 20, 0, 0, 0, time.UTC)
	rec.watch(testLink(), nil, now)
	incomplete := &tls.ConnectionState{}

	rec.connStateAt("203.0.113.2:41000", http.StateNew, nil, now)
	rec.hello("203.0.113.2:41000", "streaming.bose.com")
	rec.noteErrorLine("http: TLS handshake error from 203.0.113.2:41000: remote error: tls: unknown certificate authority", now)
	rec.connStateAt("203.0.113.2:41000", http.StateClosed, incomplete, now.Add(time.Second))

	rec.connStateAt("203.0.113.2:41001", http.StateNew, nil, now)
	rec.connStateAt("203.0.113.2:41001", http.StateClosed, incomplete, now.Add(10*time.Second))

	// Not the console: nothing.
	rec.connStateAt("203.0.113.1:41002", http.StateNew, nil, now)
	rec.connStateAt("203.0.113.1:41002", http.StateClosed, incomplete, now.Add(time.Second))

	s := rec.snapshot()
	if s.HandshakeErrors != 1 || s.ClosedBeforeHandshake != 1 || s.HandshakesCompleted != 0 || s.HandshakesOK != 0 || len(s.Recent) != 2 {
		t.Fatalf("snapshot: %+v", s)
	}
	if s.Recent[0].Outcome != "error" {
		t.Fatalf("first event: %+v", s.Recent[0])
	}
	ev := s.Recent[1]
	if ev.Outcome != "closed-before-handshake" || ev.SNI != "(no hello)" || ev.LifetimeMs != 10000 || ev.Version != "" {
		t.Fatalf("close event: %+v", ev)
	}
}
