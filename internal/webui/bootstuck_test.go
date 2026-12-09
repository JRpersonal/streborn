package webui

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/boxlog"
)

// The ST10 of #2396: /info answers 1037 and the ring repeats the Bootup
// state's refusals, days after the power-on. The device id is a placeholder.
const (
	bootStuckInfo   = `<?xml version="1.0" encoding="UTF-8" ?><errors deviceID="device-id-here"><error value="1037" name="DEVICE_UNABLE_TO_RESPOND_NOT_READY" severity="Unknown">Device not ready</error></errors>`
	bootStuckHealth = `<?xml version="1.0" encoding="UTF-8" ?><info deviceID="device-id-here"><name>Kitchen</name></info>`

	bootStuckLineNotReady  = `Dec  9 20:49:32 BoseApp SYSCTRL-BOOTUP-STATE:ERROR EVT_SYSTEM_DEVICE_INFO cannot be processed, sending DEVICE_UNABLE_TO_RESPOND_NOT_READY`
	bootStuckLineUnhandled = `Dec  9 20:49:34 BoseApp SYSCTRL-BOOTUP-STATE:WARNING CSysCtlrBootupState - Unhandled message( returning error ) = EVT_CURRENT_SOURCE`
	bootStuckLineHSM       = `Dec  9 20:49:32 BoseApp HSM:INFO SysCtlr: HandleMessage(EVT_SYSTEM_DEVICE_INFO) >> Bootup`
	bootStuckLineLeaves    = `Dec  9 20:51:12 BoseApp HSM:INFO SysCtlr: HandleMessage(EVT_SYSTEM_SW_UPDATE_VALIDATE_STATUS) >> Bootup [ChangeState(Bootup >> Standby), Bootup(EXIT)] [StdOp(ENTER), Standby(ENTER), Standby(START)]`
)

// bootStuckRig is a speaker on a clock the test moves, its uptime counted
// from bootAt, its /info answers read the way boxapi reads them and its
// syslog lines the way boxlog reads them.
type bootStuckRig struct {
	t      *testing.T
	s      *Server
	now    time.Time
	bootAt time.Time
	log    *bytes.Buffer
}

func newBootStuckRig(t *testing.T, upFor time.Duration) *bootStuckRig {
	t.Helper()
	buf := &bytes.Buffer{}
	now := time.Date(2026, 12, 9, 19, 49, 32, 0, time.UTC)
	r := &bootStuckRig{
		t:      t,
		s:      &Server{logger: slog.New(slog.NewTextHandler(buf, nil))},
		now:    now,
		bootAt: now.Add(-upFor),
		log:    buf,
	}
	oldClock, oldUp := faultClock, bootStuckUptime
	faultClock = func() time.Time { return r.now }
	bootStuckUptime = func() time.Duration { return r.now.Sub(r.bootAt) }
	t.Cleanup(func() {
		faultClock = oldClock
		bootStuckUptime = oldUp
	})
	return r
}

func (r *bootStuckRig) wait(d time.Duration) { r.now = r.now.Add(d) }

// info feeds one /info answer.
func (r *bootStuckRig) info(body string) {
	ready, notReady := boxapi.InfoReadiness(200, []byte(body))
	if notReady || ready {
		r.s.NoteBoseInfoReady(ready)
	}
}

// line feeds one syslog line as boxlog's reader hands it over, live: its
// stamp is moved to the moment it is read, as logread -f delivers it.
func (r *bootStuckRig) line(l string) {
	rd := boxlog.New(slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)), nil, nil)
	rd.SetSysCtlrBootHandler(func(ev boxlog.SysCtlrBoot) { r.s.NoteSysCtlrBoot(ev.Stuck, ev.Backlog) })
	read := time.Now()
	rd.InjectLine(read.Format(time.Stamp)+l[15:], read)
}

func (r *bootStuckRig) fault() (SpeakerFault, bool) {
	for _, f := range r.s.SpeakerFaults() {
		if f.Code == FaultBoseNotStarted {
			return f, true
		}
	}
	return SpeakerFault{}, false
}

// The heartbeat's /info every minute or so: 1037 for five minutes on a
// speaker up for twelve days raises the fault, and not before.
func TestBootStuckRaisesAfterMinutesOfNotReady(t *testing.T) {
	r := newBootStuckRig(t, 12*24*time.Hour)
	for i := 0; i < 5; i++ {
		r.info(bootStuckInfo)
		if _, on := r.fault(); on {
			t.Fatalf("raised after %d readings in %v", i+1, time.Duration(i)*time.Minute)
		}
		r.wait(time.Minute)
	}
	r.info(bootStuckInfo)
	f, on := r.fault()
	if !on {
		t.Fatal("not raised after five minutes of 1037")
	}
	if f.Evidence["infoNotReady"] != 6 || f.Evidence["minutesStuck"] != 5 {
		t.Errorf("evidence = %v", f.Evidence)
	}
	if !strings.Contains(f.Rule, "1037") {
		t.Errorf("rule does not say what it read: %q", f.Rule)
	}
	if got := r.s.speakerFaultCodes(); got != FaultBoseNotStarted {
		t.Errorf("speakerFaults = %q", got)
	}
	// Logged once at WARN, however long it lasts.
	r.wait(time.Minute)
	r.info(bootStuckInfo)
	if n := strings.Count(r.log.String(), "speaker fault: raised"); n != 1 {
		t.Errorf("raised logged %d times:\n%s", n, r.log.String())
	}
	if !strings.Contains(r.log.String(), "level=WARN") {
		t.Errorf("the raise is not a warning:\n%s", r.log.String())
	}
}

// The syslog alone is enough: the Bootup state's refusals of #2396.
func TestBootStuckRaisesFromTheSyslog(t *testing.T) {
	r := newBootStuckRig(t, 12*24*time.Hour)
	for i := 0; i < 6; i++ {
		r.line(bootStuckLineNotReady)
		r.line(bootStuckLineHSM)
		r.line(bootStuckLineUnhandled)
		r.wait(time.Minute)
	}
	f, on := r.fault()
	if !on {
		t.Fatal("not raised from five minutes of Bootup lines")
	}
	if f.Evidence["syslogBootup"] != 18 || f.Evidence["infoNotReady"] != 0 {
		t.Errorf("evidence = %v", f.Evidence)
	}
}

// A normal answer clears it at once, from either source.
func TestBootStuckClearsOnANormalAnswer(t *testing.T) {
	for _, c := range []struct {
		name  string
		clear func(r *bootStuckRig)
	}{
		{"normal /info", func(r *bootStuckRig) { r.info(bootStuckHealth) }},
		{"SysCtlr leaves Bootup", func(r *bootStuckRig) { r.line(bootStuckLineLeaves) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newBootStuckRig(t, 2*time.Hour)
			for i := 0; i < 7; i++ {
				r.info(bootStuckInfo)
				r.wait(time.Minute)
			}
			if _, on := r.fault(); !on {
				t.Fatal("not raised")
			}
			c.clear(r)
			if _, on := r.fault(); on {
				t.Fatal("still raised after a normal answer")
			}
			snap, _ := r.s.SpeakerFaultsSnapshot().(map[string]any)
			if cl, _ := snap["cleared"].(map[string]clearedFault); cl[FaultBoseNotStarted].Why == "" {
				t.Errorf("the clear is not recorded: %v", snap)
			}
			if !strings.Contains(r.log.String(), "speaker fault: cleared") {
				t.Errorf("the clear is not logged:\n%s", r.log.String())
			}
		})
	}
}

// A normal power-on: the Bootup lines and 1037 answers of the first minutes
// never count, and the controller leaving Bootup ends it.
func TestBootStuckIgnoresANormalBoot(t *testing.T) {
	r := newBootStuckRig(t, 20*time.Second)
	for i := 0; i < 8; i++ {
		r.info(bootStuckInfo)
		r.line(bootStuckLineNotReady)
		r.wait(30 * time.Second)
	}
	r.line(bootStuckLineLeaves)
	r.info(bootStuckHealth)
	r.wait(20 * time.Minute)
	r.info(bootStuckHealth)
	if _, on := r.fault(); on {
		t.Fatal("a normal boot raised the fault")
	}
	if run := r.s.bootStuckRun(r.now); run != nil {
		t.Errorf("a normal boot left a run: %v", run)
	}
}

// A BoseApp that restarts on a long-running speaker passes through Bootup
// again for a minute or two: no fault.
func TestBootStuckIgnoresABoseAppRestart(t *testing.T) {
	r := newBootStuckRig(t, 3*24*time.Hour)
	for i := 0; i < 4; i++ {
		r.info(bootStuckInfo)
		r.wait(30 * time.Second)
	}
	r.line(bootStuckLineLeaves)
	for i := 0; i < 4; i++ {
		r.wait(2 * time.Minute)
		r.info(bootStuckHealth)
	}
	if _, on := r.fault(); on {
		t.Fatal("a BoseApp restart raised the fault")
	}
}

// Counting starts once the speaker is up five minutes, so the earliest
// verdict is ten minutes after a power-on that never finished.
func TestBootStuckCountsOnlyAfterTheBoxSettled(t *testing.T) {
	r := newBootStuckRig(t, 0)
	for r.now.Sub(r.bootAt) < 10*time.Minute {
		r.info(bootStuckInfo)
		if _, on := r.fault(); on {
			t.Fatalf("raised at uptime %v", r.now.Sub(r.bootAt))
		}
		r.wait(time.Minute)
	}
	r.info(bootStuckInfo)
	if _, on := r.fault(); !on {
		t.Fatalf("not raised at uptime %v", r.now.Sub(r.bootAt))
	}
}

// An uptime that cannot be read (a dev host) never judges.
func TestBootStuckNeedsAKnownUptime(t *testing.T) {
	r := newBootStuckRig(t, time.Hour)
	bootStuckUptime = func() time.Duration { return -1 }
	for i := 0; i < 10; i++ {
		r.info(bootStuckInfo)
		r.wait(time.Minute)
	}
	if _, on := r.fault(); on {
		t.Fatal("raised without a known uptime")
	}
}

// Not while a Bose firmware image is being flashed: its software is down on
// purpose, and pulling the plug then is the one thing never to suggest.
func TestBootStuckQuietDuringAFirmwareFlash(t *testing.T) {
	r := newBootStuckRig(t, time.Hour)
	r.s.boseapp.firmwareHandoverAt = r.now
	for i := 0; i < 10; i++ {
		r.info(bootStuckInfo)
		r.wait(time.Minute)
	}
	if _, on := r.fault(); on {
		t.Fatal("raised during a firmware flash")
	}
}

// Readings from replayed history never count.
func TestBootStuckIgnoresBacklog(t *testing.T) {
	r := newBootStuckRig(t, time.Hour)
	for i := 0; i < 10; i++ {
		r.s.NoteSysCtlrBoot(true, true)
		r.wait(time.Minute)
	}
	if _, on := r.fault(); on {
		t.Fatal("backlog lines raised the fault")
	}
}

// A run whose readings stop is not kept alive: a gap restarts it, and a
// raised fault without a reading for eleven minutes clears when read.
func TestBootStuckStaleReadings(t *testing.T) {
	r := newBootStuckRig(t, time.Hour)
	r.info(bootStuckInfo)
	r.wait(3 * time.Minute)
	r.info(bootStuckInfo)
	r.wait(12 * time.Minute)
	r.info(bootStuckInfo)
	if _, on := r.fault(); on {
		t.Fatal("a gap of 12 minutes counted as one run")
	}
	for i := 0; i < 5; i++ {
		r.wait(time.Minute)
		r.info(bootStuckInfo)
	}
	if _, on := r.fault(); !on {
		t.Fatal("not raised after the run restarted and lasted five minutes")
	}
	r.wait(11 * time.Minute)
	if _, on := r.fault(); on {
		t.Fatal("still raised eleven minutes after the last reading")
	}
}

// Another firmware error on /info, or an answer that says nothing, does not
// touch the run.
func TestBootStuckOtherAnswersSayNothing(t *testing.T) {
	r := newBootStuckRig(t, time.Hour)
	for i := 0; i < 6; i++ {
		r.info(bootStuckInfo)
		r.info(`<errors><error value="1045" name="SELECT_ITEM_IN_WRONG_STATE">x</error></errors>`)
		r.wait(time.Minute)
	}
	if _, on := r.fault(); !on {
		t.Fatal("another error broke the run")
	}
}
