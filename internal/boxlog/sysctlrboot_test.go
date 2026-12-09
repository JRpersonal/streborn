package boxlog

import (
	"testing"
	"time"
)

// The stuck lines are the ST10's own from #2396 (2026-12-09, box up 12 days),
// in the bundle's tail form and as logread delivers them; the healthy line is
// an ST30's boot (2026-10-23).
const (
	lineSysCtlrNotReady    = `Dec  9 20:49:32 BoseApp SYSCTRL-BOOTUP-STATE:ERROR EVT_SYSTEM_DEVICE_INFO cannot be processed, sending DEVICE_UNABLE_TO_RESPOND_NOT_READY`
	lineSysCtlrUnhandled   = `Dec  9 20:49:34 BoseApp SYSCTRL-BOOTUP-STATE:WARNING CSysCtlrBootupState - Unhandled message( returning error ) = EVT_CURRENT_SOURCE`
	lineSysCtlrHSMBootup   = `Dec  9 20:49:32 BoseApp HSM:INFO SysCtlr: HandleMessage(EVT_SYSTEM_DEVICE_INFO) >> Bootup`
	lineSysCtlrHSMBootTop  = `Dec  9 20:49:34 BoseApp HSM:INFO SysCtlr: HandleMessage(EVT_CURRENT_SOURCE) >> Bootup > Top`
	lineSysCtlrBootupBase  = `Dec  9 20:49:32 BoseApp SYSCTRL-BOOTUP-STATE:INFO CSysCtlrBootupState(base) - message = EVT_SYSTEM_DEVICE_INFO`
	lineSysCtlrRawNotReady = `Dec  9 20:49:32 rhino local0.err BoseApp[1959]: [(001766):SYSCTRL-BOOTUP-STATE:ERROR]EVT_SYSTEM_DEVICE_INFO cannot be processed, sending DEVICE_UNABLE_TO_RESPOND_NOT_READY`
	lineSysCtlrRawHSM      = `Dec  9 20:49:32 rhino local0.info BoseApp[1959]: [(001766):HSM:INFO]SysCtlr: HandleMessage(EVT_SYSTEM_DEVICE_INFO) >> Bootup`
	lineSysCtlrLeaves      = `Oct 23 19:18:12 BoseApp HSM:INFO SysCtlr: HandleMessage(EVT_SYSTEM_SW_UPDATE_VALIDATE_STATUS) >> Bootup [ChangeState(Bootup >> Standby), Bootup(EXIT)] [StdOp(ENTER), Standby(ENTER), Standby(START)]`
	lineSysCtlrInStandby   = `Oct 23 19:30:00 BoseApp HSM:INFO SysCtlr: HandleMessage(EVT_SYSTEM_DEVICE_INFO) >> Standby > StdOp > Top`
	lineSysCtlrTopState    = `Dec  9 20:49:34 BoseApp SYSCTRL-TOP-STATE:INFO CSysCtlrTopState::HandleMessage() received EVT_CURRENT_SOURCE with unsupported action in top state, so sending UNKNOWN_ACTION_ERROR`
)

func TestSysCtlrBootLine(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		line      string
		stuck, ok bool
	}{
		{"1037 refusal", lineSysCtlrNotReady, true, true},
		{"unhandled message in Bootup", lineSysCtlrUnhandled, true, true},
		{"HSM still in Bootup", lineSysCtlrHSMBootup, true, true},
		{"HSM in Bootup under Top", lineSysCtlrHSMBootTop, true, true},
		{"raw 1037 refusal", lineSysCtlrRawNotReady, true, true},
		{"raw HSM in Bootup", lineSysCtlrRawHSM, true, true},
		{"healthy boot leaves Bootup", lineSysCtlrLeaves, false, true},
		{"standby is past Bootup", lineSysCtlrInStandby, false, true},
		{"the Bootup state's own trace says nothing", lineSysCtlrBootupBase, false, false},
		{"the top state says nothing", lineSysCtlrTopState, false, false},
		{"the display controller is not the system controller", lineDisplayInBootup, false, false},
		{"another HSM ending in SysCtlr", `Oct 23 19:18:10 BoseApp HSM:INFO FooSysCtlr: HandleMessage(X) >> Bootup`, false, false},
		{"unrelated line", "Oct 23 19:18:12 TPDA Network:INFO TcpSocket::Open", false, false},
		{"SysCtlr named but no state", "SysCtlr: HandleMessage(X)", false, false},
	}
	for _, c := range cases {
		stuck, ok := sysCtlrBootLine(c.line)
		if stuck != c.stuck || ok != c.ok {
			t.Errorf("%s: got (%v, %v), want (%v, %v)", c.name, stuck, ok, c.stuck, c.ok)
		}
	}
}

// The reader hands each verdict to the hook, marks a line logread replayed
// from its ring as backlog, and stays silent for everything else.
func TestReaderHandsSysCtlrBootLinesToTheHook(t *testing.T) {
	t.Parallel()
	r := New(nil, nil, nil)
	var got []SysCtlrBoot
	r.SetSysCtlrBootHandler(func(ev SysCtlrBoot) { got = append(got, ev) })
	now := time.Date(time.Now().Year(), 12, 9, 20, 49, 33, 0, time.Local)
	r.InjectLine(lineSysCtlrNotReady, now)
	r.InjectLine(lineSysCtlrBootupBase, now)
	r.InjectLine(lineSysCtlrTopState, now)
	r.InjectLine(lineSysCtlrHSMBootup, now.Add(10*time.Minute))
	later := time.Date(now.Year(), 10, 23, 19, 18, 13, 0, time.Local)
	r.InjectLine(lineSysCtlrLeaves, later)
	if len(got) != 3 {
		t.Fatalf("got %d verdicts, want 3: %+v", len(got), got)
	}
	if !got[0].Stuck || got[0].Backlog {
		t.Errorf("live 1037 line: %+v", got[0])
	}
	if !got[1].Stuck || !got[1].Backlog {
		t.Errorf("a line ten minutes old is a replay: %+v", got[1])
	}
	if got[2].Stuck || got[2].Backlog {
		t.Errorf("live healthy line: %+v", got[2])
	}
}
