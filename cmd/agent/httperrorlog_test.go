// Regression tests for the http.Server ErrorLog bridge that keeps the Bose
// firmware's per-minute TLS-handshake probe out of the NAND log at the default
// info level (see httpErrorLogWriter).

package main

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// levelCapture records the level of the most recent record so a test can assert
// where a given http.Server error line was routed.
type levelCapture struct {
	buf   *bytes.Buffer
	level slog.Level
}

func (c *levelCapture) Enabled(context.Context, slog.Level) bool { return true }
func (c *levelCapture) Handle(_ context.Context, r slog.Record) error {
	c.level = r.Level
	c.buf.WriteString(r.Message)
	return nil
}
func (c *levelCapture) WithAttrs([]slog.Attr) slog.Handler { return c }
func (c *levelCapture) WithGroup(string) slog.Handler      { return c }

func TestHTTPErrorLogRoutesHandshakeNoiseToDebug(t *testing.T) {
	cases := []struct {
		name string
		line string
		want slog.Level
	}{
		{
			// The exact line net/http emits for the box's :443 connect-and-drop
			// probe; this is the per-minute noise we must keep below info.
			name: "tls handshake eof -> debug",
			line: "http: TLS handshake error from 192.0.2.1:43566: EOF",
			want: slog.LevelDebug,
		},
		{
			name: "tls handshake reset -> debug",
			line: "http: TLS handshake error from 192.0.2.1:5001: read tcp: connection reset by peer",
			want: slog.LevelDebug,
		},
		{
			// Anything that is not a handshake error (a recovered handler panic
			// reaches ErrorLog too) must stay visible in a diagnostic bundle.
			name: "genuine server error -> warn",
			line: "http: panic serving 192.0.2.1: runtime error",
			want: slog.LevelWarn,
		},
		{
			// The box actively refusing our certificate is field evidence (a
			// 2015 clock after a plug-pull boot, #419 Finding 4, or a stale
			// root CA after a bundle regen) and must reach a bundle - it was
			// previously demoted to DEBUG together with the probe noise.
			name: "tls bad certificate -> warn",
			line: "http: TLS handshake error from 127.0.0.1:43566: remote error: tls: bad certificate",
			want: slog.LevelWarn,
		},
		{
			name: "tls unknown authority -> warn",
			line: "http: TLS handshake error from 127.0.0.1:43567: remote error: tls: unknown certificate authority",
			want: slog.LevelWarn,
		},
		{
			name: "tls expired certificate alert -> warn",
			line: "http: TLS handshake error from 127.0.0.1:43568: remote error: tls: expired certificate",
			want: slog.LevelWarn,
		},
		{
			// Another device on the LAN refusing our certificate (#841: six
			// Amazon Echos, about 150 lines a day) says nothing about the box.
			name: "foreign peer refusal -> debug",
			line: "http: TLS handshake error from 192.0.2.53:51234: remote error: tls: unknown certificate",
			want: slog.LevelDebug,
		},
		{
			name: "foreign ipv6 peer refusal -> debug",
			line: "http: TLS handshake error from [2001:db8::5]:51234: remote error: tls: unknown certificate authority",
			want: slog.LevelDebug,
		},
		{
			// A peer the parser cannot read is treated as the box, so a
			// changed stdlib format never hides the clock evidence.
			name: "unparseable peer refusal -> warn",
			line: "http: TLS handshake error from somewhere: remote error: tls: bad certificate",
			want: slog.LevelWarn,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cap := &levelCapture{buf: &bytes.Buffer{}}
			lg := newHTTPErrorLog(slog.New(cap), "marge-tls")
			lg.Print(tc.line)
			if cap.level != tc.want {
				t.Fatalf("line %q routed to %v, want %v", tc.line, cap.level, tc.want)
			}
			if !strings.Contains(cap.buf.String(), "http server error") {
				t.Fatalf("expected the bridged message, got %q", cap.buf.String())
			}
		})
	}
}

// TestHTTPErrorLogIgnoresEmptyLines guards against a bare newline (the stdlib
// logger appends one) producing an empty slog record.
func TestHTTPErrorLogIgnoresEmptyLines(t *testing.T) {
	cap := &levelCapture{buf: &bytes.Buffer{}}
	w := httpErrorLogWriter{logger: slog.New(cap), name: "marge-tls"}
	n, err := w.Write([]byte("\n"))
	if err != nil || n != 1 {
		t.Fatalf("Write returned n=%d err=%v, want n=1 err=nil", n, err)
	}
	if cap.buf.Len() != 0 {
		t.Fatalf("empty line produced a record: %q", cap.buf.String())
	}
}

// On a Lifestyle module whose console names point at its console-link
// address, the firmware's own refusals arrive from that address: they still
// count as the speaker's, while the console's are taken by the console
// recorder.
func TestTLSHandshakeFromModuleLinkAddress(t *testing.T) {
	saved := consoleTLSRec
	t.Cleanup(func() { consoleTLSRec = saved })
	consoleTLSRec = newConsoleTLSRecorder()
	consoleTLSRec.watch(testNetView().links[0], nil, time.Now())
	if !tlsHandshakeFromLoopback("http: TLS handshake error from 203.0.113.1:43566: remote error: tls: bad certificate") {
		t.Fatal("the module's own link address is not the speaker")
	}
	if tlsHandshakeFromLoopback("http: TLS handshake error from 203.0.113.2:43566: remote error: tls: bad certificate") {
		t.Fatal("the console counted as the speaker")
	}
	var buf bytes.Buffer
	w := httpErrorLogWriter{logger: slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})), name: "marge-tls"}
	_, _ = w.Write([]byte("http: TLS handshake error from 203.0.113.2:43566: remote error: tls: unknown certificate authority\n"))
	if strings.Contains(buf.String(), "level=WARN") || !strings.Contains(buf.String(), "level=DEBUG") {
		t.Fatalf("the console's error must stay at DEBUG here (the recorder logs it):\n%s", buf.String())
	}
	if consoleTLSRec.snapshot().HandshakeErrors != 1 {
		t.Fatal("the console's error was not recorded")
	}
}
