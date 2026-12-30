package webui

// "Restart speaker" on the phone page (#1893).
//
// The desktop app's Restart button asks the agent for a plain `reboot`
// (/api/box/reboot). On some speakers that is the one thing not to do: an scm
// module with a warm-reset fault hangs in the boot after ANY software reboot,
// STR's, the desktop app's or Bose's own firmware update, and only hours
// without power bring it back (field and bench cases from 2026-10 and 2026-11).
// STR already keeps every reboot it starts on its own off those speakers: the
// update hands over by restarting the agent alone on wlan-mode "bco"
// (otarestart.go), the bootstrap refresh skips its reboot on every
// coprocessor Wi-Fi chassis (cmd/agent maybeRebootAfterBootstrapSync).
//
// This endpoint is the restart the phone page offers, and it makes the same
// call per speaker instead of rebooting blind:
//
//   - A speaker that may have the fault (coprocessor Wi-Fi chassis or scm
//     module) restarts the STR agent only, by the same
//     hand-over the update uses: a helper waits for this agent to exit, starts
//     it again and supervises it. The page says so, and that a full restart
//     there is a power cut, which is the restart such a module survives.
//   - Every other speaker reboots, exactly like the desktop app's button.
//
// GET tells the page which of the two a press will do, so it can say so
// before the press; POST does it.

import (
	"context"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
)

const (
	// restartModeSpeaker reboots the whole speaker.
	restartModeSpeaker = "speaker"
	// restartModeAgent restarts STR's agent alone.
	restartModeAgent = "agent"
)

// speakerRestartPlan is what a restart press does on this speaker.
type speakerRestartPlan struct {
	Mode string `json:"mode"`
	// Battery is set on a Portable: it runs on its battery, so "unplug it"
	// is no advice there.
	Battery bool `json:"battery,omitempty"`
	// Reason is why the speaker does not reboot, for the log.
	Reason string `json:"reason,omitempty"`
}

// planSpeakerRestart decides from run.sh's wlan-mode record and the speaker's
// /info (nil when it never answered). The chassis verdict on the NAND comes
// first because it needs no running Bose firmware, which a speaker someone
// wants to restart may well not have.
func planSpeakerRestart(wlanMode string, info *boxapi.Info) speakerRestartPlan {
	p := speakerRestartPlan{Mode: restartModeSpeaker}
	battery := wlanMode == "taigan-bco" || (info != nil && strings.EqualFold(info.Variant, "taigan"))
	switch {
	case wlanMode == "bco" || wlanMode == "taigan-bco":
		p.Reason = "coprocessor Wi-Fi chassis (wlan-mode " + wlanMode + ")"
	case info != nil && strings.EqualFold(info.ModuleType, "scm"):
		p.Reason = "scm module"
	default:
		// The SMSC bridge alone is no reason: an sm2 SoundTouch 10 (rhino)
		// reports it and has always come back from a software reboot (every
		// update rebooted it until v1.3.0). The warm-reset hang is an
		// scm/coprocessor-Wi-Fi fault (Jens, 2026-12-10, after the first live
		// run showed his three ST10s refusing a real restart).
		return p
	}
	p.Mode, p.Battery = restartModeAgent, battery
	return p
}

// speakerRestart is the endpoint's state on the Server.
type speakerRestart struct {
	mu sync.Mutex
	// info is the first /info answer of this agent's life. The chassis does
	// not change while it runs, and the moment it matters most (a hung
	// firmware) is the moment /info does not answer.
	info *boxapi.Info
	// pending is set once a restart is on its way, so a second press does not
	// start a second one.
	pending bool
	// readInfo replaces the /info read (a test seam).
	readInfo func(ctx context.Context) (boxapi.Info, error)
}

// restartInfoTimeout bounds the /info read a plan takes.
const restartInfoTimeout = 3 * time.Second

// restartPlan is the plan for this speaker now.
func (s *Server) restartPlan(ctx context.Context) speakerRestartPlan {
	s.restart.mu.Lock()
	info, read := s.restart.info, s.restart.readInfo
	s.restart.mu.Unlock()
	if info == nil {
		if read == nil && s.boxHost != "" {
			read = boxapi.New(s.boxHost).GetInfo
		}
		if read != nil {
			ictx, cancel := context.WithTimeout(ctx, restartInfoTimeout)
			got, err := read(ictx)
			cancel()
			if err == nil {
				info = &got
				s.restart.mu.Lock()
				s.restart.info = info
				s.restart.mu.Unlock()
			}
		}
	}
	return planSpeakerRestart(s.otaFx().wlanMode(), info)
}

// handleSpeakerRestart is GET (what a press would do) and POST (do it) on
// /api/box/restart.
func (s *Server) handleSpeakerRestart(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodGet, http.MethodPost) {
		return
	}
	if !isLocalRequest(r) {
		refuseLANOnly(w, r, "restart only allowed from LAN")
		return
	}
	plan := s.restartPlan(r.Context())
	if r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, plan)
		return
	}
	if s.otaSt().updating() {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "updating"})
		return
	}
	if why := rebootUnsafe(s.otaSt(), s.otaFx()); why != "" {
		s.logger.Warn("speaker restart from the app or phone refused", "why", why)
		writeJSON(w, http.StatusConflict, map[string]string{"error": "unsafe", "detail": why})
		return
	}
	bin := s.otaFx().runningBinary()
	if plan.Mode == restartModeAgent && bin == "" {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "no-binary"})
		return
	}
	s.restart.mu.Lock()
	if s.restart.pending {
		s.restart.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]string{"error": "restarting"})
		return
	}
	s.restart.pending = true
	s.restart.mu.Unlock()

	if plan.Mode == restartModeAgent {
		s.logger.Info("speaker restart requested by the app or phone: restarting the agent only, no box reboot (a soft reboot can leave this chassis dark until it is unplugged)",
			"why", plan.Reason)
	} else {
		s.logger.Info("speaker restart requested by the app or phone: rebooting the box")
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "restarting", "mode": plan.Mode, "battery": plan.Battery})
	// The answer has to reach the phone before anything goes down.
	go func() {
		s.otaFx().sleep(time.Second)
		s.doSpeakerRestart(plan, bin)
	}()
}

// doSpeakerRestart carries out a plan once the answer is out.
func (s *Server) doSpeakerRestart(plan speakerRestartPlan, bin string) {
	fx := s.otaFx()
	if plan.Mode == restartModeAgent {
		s.waitOutBootWatchdog()
		pid, err := fx.startDetached(fx.paths.agentRestartScript(os.Getpid(), bin, agentArgs()))
		if err != nil {
			// run.sh's watchdog starts an agent that is gone again, from the
			// same NAND path, within its 90 s cadence.
			s.logger.Error("phone restart: could not start the restart helper, leaving the start to run.sh's watchdog", "err", err)
			s.handOverAndExitFor(0, "a restart from the app or phone", "run.sh's watchdog starts the agent again")
			return
		}
		s.handOverAndExitFor(pid, "a restart from the app or phone", "the restart helper starts the agent again, no box reboot")
		return
	}
	if err := fx.reboot(); err != nil {
		s.logger.Error("phone restart: reboot failed", "err", err)
		s.restart.mu.Lock()
		s.restart.pending = false
		s.restart.mu.Unlock()
	}
}
