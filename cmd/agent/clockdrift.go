package main

// Keeping the speaker's clock on time while it runs (#2289).
//
// The firmware syncs over NTP by itself, but a display clock minutes behind
// after some days says it does not do that often enough. This checks the
// offset against a time server a few times a day and steps the clock when it
// is off by DriftThreshold or more. The rules a step has to pass live in
// internal/clocksync/sntp.go; this file only schedules the checks and keeps
// what they found for the clock_drift debug section.
//
// The cost is a handful of UDP packets every few hours and nothing on the
// NAND: no file is written, and a check that changes nothing logs at Debug.

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/clocksync"
	"github.com/JRpersonal/streborn/internal/hosts"
)

const (
	// clockDriftFirstCheck is how long after the clock became plausible the
	// first check runs, so the network, the DNS repair and the NTP host pins
	// have settled.
	clockDriftFirstCheck = 2 * time.Minute
	// clockDriftInterval is the time between checks that got an answer.
	clockDriftInterval = 6 * time.Hour
	// clockDriftRetry is the time to the next check after one with no usable
	// answer (network not up yet, servers unreachable).
	clockDriftRetry = 30 * time.Minute
)

// clockDriftState is what the checks found, for the debug section.
var clockDriftState struct {
	mu             sync.Mutex
	checks         int
	lastCheck      time.Time
	lastReason     string
	lastOffset     time.Duration
	lastServer     string
	lastErrors     []string
	corrections    int
	lastCorrection time.Time
	lastCorrOffset time.Duration
	lastStepError  string
	nextCheck      time.Time
}

// clockDriftServers is the order a check asks in: the first two servers of
// the firmware's own NTP list, then the public pool, then the rest of the
// list. A check asks at most clocksync.SNTPServerLimit (three) of them, so the
// pool is always among them, also when the firmware's names are dead or the
// list is missing.
func clockDriftServers(fromFirmware []string) []string {
	head := fromFirmware[:min(2, len(fromFirmware))]
	order := append(append(append([]string(nil), head...), clocksync.FallbackNTPServer), fromFirmware[len(head):]...)
	out := make([]string, 0, len(order))
	seen := map[string]bool{}
	for _, s := range order {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// keepClockOnTime runs the drift checks until ctx ends. It waits for a
// plausible clock first: an unset clock is RunUntilSynced's job.
func keepClockOnTime(ctx context.Context, logger *slog.Logger) {
	servers := clockDriftServers(hosts.NTPServers(hosts.NTPServersPath))
	wait := clockDriftFirstCheck
	for {
		clockDriftState.mu.Lock()
		clockDriftState.nextCheck = time.Now().Add(wait)
		clockDriftState.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if clocksync.Implausible(time.Now()) {
			wait = clockDriftRetry
			continue
		}
		if runClockDriftCheck(ctx, servers, clocksync.StepClock, logger) {
			wait = clockDriftInterval
		} else {
			wait = clockDriftRetry
		}
	}
}

// runClockDriftCheck does one check and, when the verdict says so, steps the
// clock with step. It reports whether a server answered.
func runClockDriftCheck(ctx context.Context, servers []string, step func(time.Duration) error, logger *slog.Logger) bool {
	v, errs := clocksync.CheckDrift(ctx, nil, servers, clocksync.DriftThreshold)
	if ctx.Err() != nil {
		return false
	}
	var errText []string
	for _, e := range errs {
		errText = append(errText, e.Server+": "+describeDriftErr(e.Err))
	}
	var stepErr error
	if v.Step {
		stepErr = step(v.Offset)
	}
	now := time.Now()
	clockDriftState.mu.Lock()
	clockDriftState.checks++
	clockDriftState.lastCheck = now
	clockDriftState.lastReason = v.Reason
	clockDriftState.lastOffset = v.Offset
	clockDriftState.lastServer = v.Server
	clockDriftState.lastErrors = errText
	if v.Step {
		if stepErr == nil {
			clockDriftState.corrections++
			clockDriftState.lastCorrection = now
			clockDriftState.lastCorrOffset = v.Offset
			clockDriftState.lastStepError = ""
		} else {
			clockDriftState.lastStepError = stepErr.Error()
		}
	}
	clockDriftState.mu.Unlock()

	switch {
	case v.Step && stepErr == nil:
		logger.Info("clock drift: system clock corrected from a time server",
			"offsetMs", v.Offset.Milliseconds(), "server", v.Server, "now", now.UTC().Format(time.RFC3339))
	case v.Step:
		logger.Warn("clock drift: could not set the system clock", "offsetMs", v.Offset.Milliseconds(), "err", stepErr)
	case v.Reason == clocksync.ReasonDisagree || v.Reason == clocksync.ReasonImplausible:
		logger.Warn("clock drift: answer not trusted, clock left alone",
			"reason", v.Reason, "offsetMs", v.Offset.Milliseconds(), "server", v.Server)
	default:
		logger.Debug("clock drift: checked", "reason", v.Reason, "offsetMs", v.Offset.Milliseconds(),
			"server", v.Server, "errors", errText)
	}
	return v.Reason != clocksync.ReasonNoAnswer
}

// clockDriftSnapshot is the clock_drift debug section.
func clockDriftSnapshot() any {
	clockDriftState.mu.Lock()
	defer clockDriftState.mu.Unlock()
	st := &clockDriftState
	out := map[string]any{
		"checks":       st.checks,
		"corrections":  st.corrections,
		"threshold_ms": clocksync.DriftThreshold.Milliseconds(),
	}
	stamp := func(t time.Time) string { return t.UTC().Format(time.RFC3339) }
	if !st.nextCheck.IsZero() {
		out["next_check"] = stamp(st.nextCheck)
	}
	if !st.lastCheck.IsZero() {
		out["last_check"] = stamp(st.lastCheck)
		out["last_result"] = st.lastReason
		out["last_offset_ms"] = st.lastOffset.Milliseconds()
		if st.lastServer != "" {
			out["last_server"] = st.lastServer
		}
		if len(st.lastErrors) > 0 {
			out["last_errors"] = append([]string(nil), st.lastErrors...)
		}
	}
	if !st.lastCorrection.IsZero() {
		out["last_correction"] = stamp(st.lastCorrection)
		out["last_correction_offset_ms"] = st.lastCorrOffset.Milliseconds()
	}
	if st.lastStepError != "" {
		out["last_step_error"] = st.lastStepError
	}
	return out
}

// describeDriftErr names why a server gave no usable answer, in words that
// carry no address: a raw dial or lookup error names the resolver, which is
// the household router's LAN address, and this text goes into the debug
// section and so into diagnostic bundles.
func describeDriftErr(err error) string {
	var dnsErr *net.DNSError
	var netErr net.Error
	switch {
	case errors.As(err, &dnsErr):
		return "name lookup failed"
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return "no answer (timeout)"
	case errors.As(err, &netErr) && netErr.Timeout():
		return "no answer (timeout)"
	}
	if msg := err.Error(); strings.HasPrefix(msg, "sntp: ") {
		return strings.TrimPrefix(msg, "sntp: ")
	}
	return "network error"
}
