package main

// MobileBeta hands the UI the switch for the ST Reborn mobile app beta
// (package mobilebeta): whether the "App (Beta)" tab and the one-time card show,
// and which links they carry. The switch is a file on the website, so the
// invitation appears on launch day without an app release.
//
// Read at most every six hours (half an hour after a failure), with the same
// pure-Go client as the update check (update_tls.go, #102). Anything that goes
// wrong is state "off": the tab and the card stay hidden.

import (
	"context"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/mobilebeta"
)

const (
	mobileBetaTTL     = 6 * time.Hour
	mobileBetaFailTTL = 30 * time.Minute
)

var mobileBetaState struct {
	mu  sync.Mutex
	cfg mobilebeta.Config
	at  time.Time
	ttl time.Duration
}

// MobileBeta returns the checked switch as strings: state ("off", "beta",
// "store") and the links (ios, androidGroup, androidOptIn, feedback, iosStore,
// androidStore), empty where there is none. In state "beta" a store link stands
// in for the beta links of its own platform (package mobilebeta).
func (a *App) MobileBeta() map[string]string {
	// Kill switch shared with the update check: a user who runs with the
	// startup check off gets no website request from this either.
	if strings.TrimSpace(os.Getenv("STR_NO_UPDATE_CHECK")) != "" {
		return mobilebeta.Off().Map()
	}
	s := &mobileBetaState
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.at.IsZero() && time.Since(s.at) < s.ttl {
		return s.cfg.Map()
	}
	ctx, cancel := context.WithTimeout(a.appCtx(), 8*time.Second)
	defer cancel()
	cfg, err := mobilebeta.Fetch(ctx, updateHTTPClient(), "STReborn-Desktop/"+appVersion+" ("+runtime.GOOS+"; "+runtime.GOARCH+")")
	s.cfg, s.at, s.ttl = cfg, time.Now(), mobileBetaTTL
	if err != nil {
		s.ttl = mobileBetaFailTTL
		if a.logger != nil {
			a.logger.Info("mobile app beta: could not read the switch from the website", "err", err)
		}
	}
	return cfg.Map()
}
