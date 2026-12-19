package hosts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The console link address in these tests is a documentation placeholder.
const tLinkAddr = "203.0.113.1"

func blockLines(t *testing.T, path string) []string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	in := false
	for _, l := range strings.Split(string(b), "\n") {
		switch strings.TrimSpace(l) {
		case beginMarker:
			in = true
			continue
		case endMarker:
			in = false
			continue
		}
		if in {
			out = append(out, l)
		}
	}
	return out
}

func newTestManager(t *testing.T) (*Manager, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hosts")
	if err := os.WriteFile(path, []byte("127.0.0.1\tlocalhost\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return New(path, nil), path
}

func hasLine(lines []string, ip, host string) bool {
	for _, l := range lines {
		if l == ip+"\t"+host {
			return true
		}
	}
	return false
}

// On a Lifestyle module the three console names point at the module's own
// address on the console link, never at 127.0.0.1 (the console's own
// loopback), and the callback that reloads dnsmasq runs once.
func TestConsoleLinkPointsNamesAtTheLinkAddress(t *testing.T) {
	m, path := newTestManager(t)
	if err := m.Apply(DefaultEntries()); err != nil {
		t.Fatal(err)
	}
	calls := 0
	if err := m.SetConsoleLink(tLinkAddr, false, func() { calls++ }); err != nil {
		t.Fatal(err)
	}
	lines := blockLines(t, path)
	for _, n := range ConsoleNames {
		if !hasLine(lines, tLinkAddr, n) {
			t.Fatalf("%s not on the link address:\n%s", n, strings.Join(lines, "\n"))
		}
		if hasLine(lines, "127.0.0.1", n) {
			t.Fatalf("%s still on loopback:\n%s", n, strings.Join(lines, "\n"))
		}
	}
	// Everything else stays where it was.
	for _, h := range []string{"7f5055e9ff15f2a5035a488b81ec10f4.api.radiotime.com", "voice.api.bose.io"} {
		if !hasLine(lines, "127.0.0.1", h) {
			t.Fatalf("%s moved:\n%s", h, strings.Join(lines, "\n"))
		}
	}
	if calls != 1 {
		t.Fatalf("callback ran %d times, want 1", calls)
	}
	// The NTP pinning rewrites the block later: the names stay on the link,
	// the callback does not run again.
	if err := m.Apply(append(DefaultEntries(), Entry{IP: "198.51.100.4", Host: "time.example.com"})); err != nil {
		t.Fatal(err)
	}
	lines = blockLines(t, path)
	if !hasLine(lines, tLinkAddr, "streaming.bose.com") || !hasLine(lines, "198.51.100.4", "time.example.com") {
		t.Fatalf("rewrite lost an entry:\n%s", strings.Join(lines, "\n"))
	}
	if calls != 1 {
		t.Fatalf("callback ran %d times after a rewrite, want 1", calls)
	}
	// Clearing puts them back on loopback and drops the extra name.
	if err := m.ClearConsoleLink(); err != nil {
		t.Fatal(err)
	}
	lines = blockLines(t, path)
	if !hasLine(lines, "127.0.0.1", "streaming.bose.com") || hasLine(lines, tLinkAddr, "streaming.bose.com") {
		t.Fatalf("clear did not restore loopback:\n%s", strings.Join(lines, "\n"))
	}
	for _, l := range lines {
		if strings.Contains(l, "streamingoauth") {
			t.Fatalf("streamingoauth stays after clear:\n%s", strings.Join(lines, "\n"))
		}
	}
}

// With a dnsmasq that answers by interface (--localise-queries), loopback
// stays the first match for the module and the link address follows.
func TestConsoleLinkKeepLoopbackFirst(t *testing.T) {
	m, path := newTestManager(t)
	if err := m.Apply(DefaultEntries()); err != nil {
		t.Fatal(err)
	}
	if err := m.SetConsoleLink(tLinkAddr, true, nil); err != nil {
		t.Fatal(err)
	}
	lines := blockLines(t, path)
	idx := func(ip, host string) int {
		for i, l := range lines {
			if l == ip+"\t"+host {
				return i
			}
		}
		return -1
	}
	for _, n := range []string{"streaming.bose.com", "content.api.bose.io"} {
		lo, link := idx("127.0.0.1", n), idx(tLinkAddr, n)
		if lo < 0 || link < 0 || lo > link {
			t.Fatalf("%s: loopback at %d, link at %d:\n%s", n, lo, link, strings.Join(lines, "\n"))
		}
	}
	if idx(tLinkAddr, "streamingoauth.bose.com") < 0 {
		t.Fatalf("streamingoauth missing:\n%s", strings.Join(lines, "\n"))
	}
}

// A console link found while only the early Alexa entries are written waits
// for the full block: the console is never pointed at the module before
// marge answers, and the callback runs with the write that carries the names.
func TestConsoleLinkWaitsForTheFullBlock(t *testing.T) {
	m, path := newTestManager(t)
	if err := m.Apply(IoTEntries()); err != nil {
		t.Fatal(err)
	}
	calls := 0
	if err := m.SetConsoleLink(tLinkAddr, false, func() { calls++ }); err != nil {
		t.Fatal(err)
	}
	lines := blockLines(t, path)
	if calls != 0 || hasLine(lines, tLinkAddr, "streaming.bose.com") {
		t.Fatalf("console names written early (calls=%d):\n%s", calls, strings.Join(lines, "\n"))
	}
	if err := m.Apply(DefaultEntries()); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || !hasLine(blockLines(t, path), tLinkAddr, "streaming.bose.com") {
		t.Fatalf("full block: calls=%d", calls)
	}
}

// Without a console link nothing changes: the block is exactly the default.
func TestNoConsoleLinkLeavesDefaults(t *testing.T) {
	m, path := newTestManager(t)
	if err := m.Apply(DefaultEntries()); err != nil {
		t.Fatal(err)
	}
	lines := blockLines(t, path)
	if len(lines) != len(DefaultEntries()) {
		t.Fatalf("block has %d lines, want %d", len(lines), len(DefaultEntries()))
	}
	for _, l := range lines {
		if !strings.HasPrefix(l, "127.0.0.1\t") || strings.Contains(l, "streamingoauth") {
			t.Fatalf("unexpected line %q", l)
		}
	}
}
