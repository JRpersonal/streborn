package main

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/atomicfile"
	"github.com/JRpersonal/streborn/internal/hosts"
)

const (
	// moduleTypePath remembers the speaker's moduleType, so from the second
	// boot on the entry is in place before the firmware has started to ask.
	// It lives in STR's own folder and goes with it on "Remove STR".
	moduleTypePath = "/mnt/nv/streborn/module-type.txt"
	// statsModuleRetry is how soon /info is asked again while the firmware is
	// still starting. The loop ends with the first usable answer.
	statsModuleRetry = 5 * time.Second
)

// statsHostAllowed reports whether the firmware's statistics server may be
// pointed at STR on this chassis. Only sm2: that is where the local answer has
// been seen working (hosts.StatsEntries). An scm SoundTouch 20 once lost its
// Wi-Fi with this name redirected (#302), so scm, and anything not recognised,
// keeps asking DNS as before.
func statsHostAllowed(moduleType string) bool {
	return strings.EqualFold(strings.TrimSpace(moduleType), "sm2")
}

// statsHostState is what the diagnostic bundle says about the redirect.
type statsHostState struct {
	mu         sync.Mutex
	moduleType string
	pinned     bool
}

func (s *statsHostState) set(moduleType string, pinned bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.moduleType, s.pinned = moduleType, pinned
}

func (s *statsHostState) get() (moduleType string, pinned bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.moduleType, s.pinned
}

// pinStatsHost adds the statistics server to STR's hosts block on a chassis
// where that is safe, so the firmware stops asking the household's DNS for a
// server that no longer exists (#2781). Call it only once marge's TLS listener
// answers. readModule returns the firmware's moduleType; cachePath keeps it
// for the next boot. It returns when the chassis is known or ctx ends.
func pinStatsHost(ctx context.Context, mgr *hosts.Manager, readModule func(context.Context) (string, error),
	cachePath string, retry time.Duration, state *statsHostState, logger *slog.Logger) {
	var module string
	if b, err := os.ReadFile(cachePath); err == nil {
		module = strings.TrimSpace(string(b))
	}
	for module == "" {
		m, err := readModule(ctx)
		if module = strings.TrimSpace(m); err == nil && module != "" {
			if werr := atomicfile.WriteFile(cachePath, []byte(module+"\n"), 0o644); werr != nil {
				logger.Warn("could not store the module type for the next boot", "err", werr)
			}
			break
		}
		module = ""
		select {
		case <-ctx.Done():
			return
		case <-time.After(retry):
		}
	}
	if !statsHostAllowed(module) {
		state.set(module, false)
		logger.Info("statistics server left to DNS on this chassis", "moduleType", module)
		return
	}
	if err := mgr.Extend(hosts.StatsEntries()); err != nil {
		state.set(module, false)
		logger.Warn("statistics server could not be added to the hosts file", "err", err)
		return
	}
	state.set(module, true)
	logger.Info("statistics server answered on the speaker, so the firmware stops asking DNS for it", "moduleType", module)
}
