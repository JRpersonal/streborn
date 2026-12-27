package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/hosts"
)

func TestStatsHostAllowedOnlyOnSM2(t *testing.T) {
	for module, want := range map[string]bool{"sm2": true, " SM2\n": true, "scm": false, "": false, "sm3": false} {
		if got := statsHostAllowed(module); got != want {
			t.Errorf("statsHostAllowed(%q) = %v, want %v", module, got, want)
		}
	}
}

func TestPinStatsHost(t *testing.T) {
	const name = "events.api.bosecm.com"
	cases := []struct {
		label, cached string
		answers       []string // "" = the firmware does not answer yet
		wantPinned    bool
		wantCache     string
	}{
		{"sm2 after a slow start", "", []string{"", "", "sm2"}, true, "sm2"},
		{"scm is left alone", "", []string{"scm"}, false, "scm"},
		{"remembered from the last boot", "sm2\n", nil, true, "sm2"},
		{"remembered scm", "scm\n", nil, false, "scm"},
	}
	for _, c := range cases {
		t.Run(c.label, func(t *testing.T) {
			dir := t.TempDir()
			hostsPath, cache := filepath.Join(dir, "hosts"), filepath.Join(dir, "module-type.txt")
			if err := os.WriteFile(hostsPath, []byte("127.0.0.1\tlocalhost\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if c.cached != "" {
				if err := os.WriteFile(cache, []byte(c.cached), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			mgr := hosts.New(hostsPath, nil)
			if err := mgr.Apply(hosts.DefaultEntries()); err != nil {
				t.Fatal(err)
			}
			asked := 0
			read := func(context.Context) (string, error) {
				if asked >= len(c.answers) {
					t.Fatal("asked the firmware more often than needed")
				}
				a := c.answers[asked]
				asked++
				if a == "" {
					return "", errors.New("connection refused")
				}
				return a, nil
			}
			var state statsHostState
			pinStatsHost(context.Background(), mgr, read, cache, time.Millisecond, &state,
				slog.New(slog.NewTextHandler(io.Discard, nil)))

			b, _ := os.ReadFile(hostsPath)
			if got := strings.Contains(string(b), "127.0.0.1\t"+name+"\n"); got != c.wantPinned {
				t.Errorf("pinned = %v, want %v:\n%s", got, c.wantPinned, b)
			}
			if _, pinned := state.get(); pinned != c.wantPinned {
				t.Errorf("state pinned = %v, want %v", pinned, c.wantPinned)
			}
			got, _ := os.ReadFile(cache)
			if strings.TrimSpace(string(got)) != c.wantCache {
				t.Errorf("cache = %q, want %q", got, c.wantCache)
			}
		})
	}
}

func TestPinStatsHostEndsWithContext(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	mgr := hosts.New(filepath.Join(dir, "hosts"), nil)
	var state statsHostState
	pinStatsHost(ctx, mgr, func(context.Context) (string, error) { return "", errors.New("down") },
		filepath.Join(dir, "m"), time.Hour, &state, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, pinned := state.get(); pinned {
		t.Fatal("pinned without knowing the chassis")
	}
}
