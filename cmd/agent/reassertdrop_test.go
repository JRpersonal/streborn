package main

import (
	"bufio"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxcli"
	"github.com/JRpersonal/streborn/internal/presets"
)

// fakeDropHost is a loopback address of its own, so the fake speaker can use
// the firmware's fixed ports beside other packages' tests.
const fakeDropHost = "127.0.0.47"

// dropSpeaker is a speaker as far as the key writes see it: :8090 and the TAP
// CLI on :17000. It keeps the firmware's rule from docs/FIRMWARE-NOTES.md: a
// write takes it to the source the write names, a sleeping one too.
type dropSpeaker struct {
	mu               sync.Mutex
	source, status   string
	station          string
	keys             map[int]string
	native, upnp     int
	inStandby        int  // writes that reached it asleep
	refuseNative     bool // answers the native form with an error
	loseNative       bool // accepts the native form and stores nothing
	presetsDown      bool
	listReads, reads int
	onRead           func(n int) // called with the 1-based /now_playing count, under mu
	onWrite          func()      // called after each key write, under mu
}

func newDropSpeaker(t *testing.T) *dropSpeaker {
	t.Helper()
	s := &dropSpeaker{source: "STANDBY", keys: map[int]string{}}
	web, err := net.Listen("tcp", fakeDropHost+":8090")
	if err != nil {
		t.Skipf("no loopback address of its own here: %v", err)
	}
	cli, err := net.Listen("tcp", fakeDropHost+":17000")
	if err != nil {
		web.Close()
		t.Skipf("no loopback address of its own here: %v", err)
	}
	srv := &http.Server{Handler: s, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(web) }()
	go func() {
		for {
			c, err := cli.Accept()
			if err != nil {
				return
			}
			go s.serveCLI(c)
		}
	}()
	t.Cleanup(func() { srv.Close(); cli.Close() })
	return s
}

func (s *dropSpeaker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch r.URL.Path {
	case "/now_playing":
		s.reads++
		if s.onRead != nil {
			s.onRead(s.reads)
		}
		if s.source == "STANDBY" {
			fmt.Fprint(w, `<nowPlaying deviceID="d" source="STANDBY"><ContentItem source="STANDBY" isPresetable="false"/></nowPlaying>`)
			return
		}
		fmt.Fprintf(w, `<nowPlaying deviceID="d" source="%s"><ContentItem source="%s" type="stationurl" location="%s" sourceAccount=""/><playStatus>%s</playStatus></nowPlaying>`,
			s.source, s.source, s.station, s.status)
	case "/presets":
		s.listReads++
		if s.presetsDown {
			http.Error(w, "busy", http.StatusInternalServerError)
			return
		}
		fmt.Fprint(w, `<presets>`)
		for slot := 1; slot <= 6; slot++ {
			if loc, ok := s.keys[slot]; ok {
				fmt.Fprintf(w, `<preset id="%d"><ContentItem source="LOCAL_INTERNET_RADIO" type="stationurl" location="%s" sourceAccount=""><itemName>K</itemName></ContentItem></preset>`, slot, loc)
			}
		}
		fmt.Fprint(w, `</presets>`)
	case "/sources":
		fmt.Fprint(w, `<sources><sourceItem source="LOCAL_INTERNET_RADIO" status="READY"/></sources>`)
	case "/setup":
		fmt.Fprint(w, `<setupStateResponse state="SETUP_INACTIVE"/>`)
	default:
		http.NotFound(w, r)
	}
}

func (s *dropSpeaker) serveCLI(c net.Conn) {
	defer c.Close()
	line, _ := bufio.NewReader(c).ReadString('\n')
	f := strings.Fields(line)
	if len(f) < 6 || f[0] != "ws" || f[1] != "AddPreset" {
		return
	}
	slot, _ := strconv.Atoi(f[len(f)-1])
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.source == "STANDBY" {
		s.inStandby++
	}
	reply := "OK"
	if f[2] == "LOCAL_INTERNET_RADIO" {
		s.native++
		switch {
		case s.refuseNative:
			reply = "error: wrong state"
		case !s.loseNative:
			s.keys[slot] = f[4]
		}
	} else {
		s.upnp++
		s.keys[slot] = f[4]
	}
	if reply == "OK" {
		s.source = f[2]
	}
	if s.onWrite != nil {
		s.onWrite()
	}
	fmt.Fprintln(c, reply)
}

func (s *dropSpeaker) set(f func()) { s.mu.Lock(); f(); s.mu.Unlock() }

// nowReads is how many /now_playing reads the speaker has answered.
func (s *dropSpeaker) nowReads() int { s.mu.Lock(); defer s.mu.Unlock(); return s.reads }

func (s *dropSpeaker) play(station string) {
	s.set(func() { s.source, s.status, s.station = "LOCAL_INTERNET_RADIO", "PLAY_STATE", station })
}

// dropRig is a reconciler on a fake speaker with every seam at its real
// function, and a clock its sleeps move. It starts like the Wave of discussion
// #2829: six radio keys in the store, none on the speaker, STR's re-assert
// four minutes back and no key write since, the forced pass held.
type dropRig struct {
	r        *reconciler
	box      *dropSpeaker
	g        *reonboardRig
	userPlay time.Time
	passes   []bool
}

func newDropRig(t *testing.T) *dropRig {
	t.Helper()
	d := &dropRig{box: newDropSpeaker(t), g: newReonboardRig(t)}
	keepLateAccountRead(t)
	fetchBoxPresetsFullFn = fetchBoxPresetsFull // the rig above stubs it
	d.g.now = time.Now()
	d.g.assertedAgo(4*time.Minute, time.Second)

	oldGap, oldRetry := boxcli.WriteGap, nativeRetryWait
	boxcli.WriteGap, nativeRetryWait = 0, 0
	nativeReady.Lock()
	checked, ok, disabled, failures := nativeReady.checked, nativeReady.ok, nativeReady.disabled, nativeReady.failures
	nativeReady.checked, nativeReady.disabled = time.Time{}, false
	nativeReady.Unlock()
	t.Cleanup(func() {
		boxcli.WriteGap, nativeRetryWait = oldGap, oldRetry
		nativeReady.Lock()
		nativeReady.checked, nativeReady.ok, nativeReady.disabled, nativeReady.failures = checked, ok, disabled, failures
		nativeReady.Unlock()
	})

	r := newTestReconciler(t)
	r.boxHost = fakeDropHost
	r.store = presets.New()
	d.r = r
	for slot := 1; slot <= 6; slot++ {
		d.setKey(slot, "radio")
	}
	real := newReconciler(r.store, r.boxHost, r.logger, nil)
	r.nowPlayingSource, r.isPlaying, r.sourcePlayState = real.nowPlayingSource, real.isPlaying, real.sourcePlayState
	r.nativeStationNow, r.keysMissing = real.nativeStationNow, r.keysMissingOnBox
	r.setGrouped(func() bool { return false })
	r.fullDone, r.everFullDone, r.forceHeld = true, true, true
	r.fullPresetWriteAt.Store(d.g.sent.Add(-6 * time.Minute).Unix())
	r.sleep = func(dt time.Duration) { d.g.now = d.g.now.Add(dt) }
	r.pass = func(force bool) bool { d.passes = append(d.passes, force); return r.reconcileOnce(force) }
	r.setLastUserPlayStart(func() time.Time { // compared with the wall clock
		if d.userPlay.IsZero() {
			return time.Time{}
		}
		return time.Now().Add(-d.g.now.Sub(d.userPlay))
	})
	return d
}

func (d *dropRig) setKey(slot int, typ string) {
	// A pathless store keeps the key in memory and only refuses the save.
	_ = d.r.store.SetSlot(presets.Preset{Slot: slot, Name: fmt.Sprint("Key ", slot), Type: typ,
		StreamURL: fmt.Sprint("http://radio.example/", slot), URI: "spotify:playlist:x"})
}

func (d *dropRig) steps(n int) {
	for range n {
		d.r.step()
	}
}

// expect checks what reached the speaker. Nothing may ever reach it asleep.
func (d *dropRig) expect(t *testing.T, native, upnp int) {
	t.Helper()
	d.box.mu.Lock()
	defer d.box.mu.Unlock()
	if d.box.inStandby != 0 {
		t.Errorf("%d key writes reached the sleeping speaker (#119)", d.box.inStandby)
	}
	if d.box.native != native || d.box.upnp != upnp {
		t.Errorf("key writes: %d native, %d UPnP, want %d and %d", d.box.native, d.box.upnp, native, upnp)
	}
}

// The reporter's timeline. A play from the app wakes the speaker before its
// keys are back, and all six are there within a minute, with the station still
// playing and no full pass into it afterwards.
func TestDroppedKeysComeBackSoonAfterTheWake(t *testing.T) {
	d := newDropRig(t)
	woke := d.g.now
	d.userPlay = woke
	d.g.now = woke.Add(12 * time.Second)
	d.box.play("/station?data=a")
	d.r.asks.noteSourceChange()
	d.r.asks.request(nil, "standby-exit")
	d.r.step()
	d.expect(t, 0, 0) // the play has only just started
	d.r.step()
	d.expect(t, 6, 0)
	if took := d.g.now.Sub(woke); took > time.Minute {
		t.Errorf("the keys came back %v after the wake", took)
	}
	if d.r.forceHeld || d.r.nativePlay != (nativeStation{}) {
		t.Error("the writes answer the held pass")
	}
	d.steps(8)
	d.expect(t, 6, 0)
	d.box.set(func() {
		if d.box.source != "LOCAL_INTERNET_RADIO" || len(d.box.keys) != 6 {
			t.Errorf("source %s, %d keys", d.box.source, len(d.box.keys))
		}
	})
}

// Switched off between the look that saw it playing and the writes, or between
// two of them: the writes stop there, and the sleeping speaker gets the rest
// once (asleepWriteDue).
func TestDroppedKeysStopWhenTheSpeakerIsSwitchedOff(t *testing.T) {
	for written := range 6 {
		t.Run(fmt.Sprint(written, " written"), func(t *testing.T) {
			d := newDropRig(t)
			d.box.play("/station?data=a")
			d.r.step()
			// The next look reads three times (standby gate, hold, station);
			// then one read goes before each write.
			d.box.set(func() {
				off := d.box.reads + 4 + written
				d.box.onRead = func(n int) {
					if n == off {
						d.box.source = "STANDBY"
					}
				}
			})
			d.r.step()
			d.expect(t, written, 0)
			if !d.r.forceHeld || d.r.fullPresetWriteAt.Load() > d.g.sent.Unix() {
				t.Error("the pass must stay held and the drop unanswered")
			}
			d.staysAsleep()
			d.steps(12)
			if n := d.writes(); n != 6 || d.keysListed() != 6 {
				t.Errorf("asleep: %d keys after %d writes, want 6 and one each", d.keysListed(), n)
			}
		})
	}
}

// A speaker whose station each write does disturb gets one key, not one a
// minute: the early writes are over for this re-assert.
func TestDroppedKeysDisturbedStationIsNotTriedAgain(t *testing.T) {
	d := newDropRig(t)
	d.box.play("/station?data=a")
	d.box.set(func() { d.box.onWrite = d.r.asks.noteSourceChange }) // away and back
	d.steps(10)
	d.expect(t, 1, 0)
	if !d.r.forceHeld || !d.r.dropSettled.Equal(d.g.sent) {
		t.Error("want the ordinary hold and the early writes over")
	}
}

// A power-off whose source frame comes before now_playing says STANDBY is
// still a power-off: the drop is not settled, and the rest follows.
func TestDroppedKeysPowerOffFrameFirstIsNoDisturbance(t *testing.T) {
	d := newDropRig(t)
	d.box.play("/station?data=a")
	d.box.set(func() { d.box.onWrite = d.r.asks.noteSourceChange })
	sleep := d.r.sleep
	d.r.sleep = func(dt time.Duration) {
		sleep(dt)
		if dt == disturbedCheckDelay {
			d.box.set(func() { d.box.source = "STANDBY" })
		}
	}
	d.steps(2)
	d.expect(t, 1, 0)
	if d.r.dropSettled.Equal(d.g.sent) {
		t.Error("the power-off was taken for a disturbed station")
	}
	d.staysAsleep()
	d.steps(2)
	if n := d.writes(); n != 6 || d.keysListed() != 6 {
		t.Errorf("%d keys after %d writes, want 6 and one each", d.keysListed(), n)
	}
}

// Somebody starts another station while the keys are written: stop, and write
// the rest once that one has settled.
func TestDroppedKeysStopForANewPlay(t *testing.T) {
	d := newDropRig(t)
	d.box.play("/station?data=a")
	var fresh atomic.Bool
	d.r.setLastUserPlayStart(func() time.Time {
		if fresh.Load() {
			return time.Now()
		}
		return time.Time{}
	})
	d.box.set(func() { d.box.onWrite = func() { fresh.Store(d.box.native == 2) } })
	d.steps(2)
	d.expect(t, 2, 0)
	if !d.r.dropSettled.IsZero() {
		t.Error("a new play is no disturbed station")
	}
	fresh.Store(false)
	d.box.play("/station?data=b")
	d.steps(2)
	d.expect(t, 6, 0)
}

// Evidence of dead keys the list still shows is not used up by writing only
// the missing ones.
func TestDroppedKeysKeepDeadKeyEvidence(t *testing.T) {
	d := newDropRig(t)
	d.box.play("/station?data=a")
	d.box.set(func() { d.box.keys[1] = "/station?data=x" })
	d.r.forceKeysDead = true
	d.steps(4)
	d.expect(t, 0, 0)
	if !d.r.forceKeysDead || !d.r.forceHeld {
		t.Error("the held pass and its evidence must stay")
	}
}

// The gabbo frame of a power-off counts too, before now_playing follows.
func TestDroppedKeysStopOnASourceFrame(t *testing.T) {
	d := newDropRig(t)
	d.box.play("/station?data=a")
	d.r.step()
	h := &presetWsHandler{resync: d.r.asks}
	reads := d.box.nowReads()
	d.box.set(func() {
		d.box.onRead = func(n int) {
			if n == reads+4 {
				h.resync.noteSourceChange()
			}
		}
	})
	d.r.step()
	d.expect(t, 0, 0)
}

// A native write that is refused or does not stick is never replaced by the
// UPnP form, which would take the speaker off the station. One try, then the
// ordinary hold.
func TestDroppedKeysNeverGoOutInTheUPnPForm(t *testing.T) {
	for name, tc := range map[string]struct {
		set    func(s *dropSpeaker)
		native int
	}{
		"refused":        {func(s *dropSpeaker) { s.refuseNative = true }, 1},
		"did not stick":  {func(s *dropSpeaker) { s.loseNative = true }, 6},
		"list went away": {func(s *dropSpeaker) { s.onRead = func(int) { s.presetsDown = s.native > 0 } }, 6},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDropRig(t)
			d.box.play("/station?data=a")
			d.box.set(func() { tc.set(d.box) })
			d.steps(6)
			d.expect(t, tc.native, 0)
			if !d.r.forceHeld || len(d.passes) != 0 || d.r.fullPresetWriteAt.Load() > d.g.sent.Unix() {
				t.Errorf("held=%v passes=%v, want the ordinary hold", d.r.forceHeld, d.passes)
			}
		})
	}
}

// A dead key pressed during the hold is answered by the writes: no second full
// write at the ceiling. A press that comes while they run stays.
func TestDroppedKeysAnswerADeadKeyAsk(t *testing.T) {
	for _, during := range []bool{false, true} {
		t.Run(fmt.Sprint("while writing: ", during), func(t *testing.T) {
			d := newDropRig(t)
			d.box.play("/station?data=a")
			d.r.step()
			if during {
				reads := d.box.nowReads()
				d.box.set(func() {
					d.box.onRead = func(n int) {
						if n == reads+4 {
							d.r.asks.requestDeadKey(nil, 2, "LOCAL_INTERNET_RADIO")
						}
					}
				})
			} else {
				d.r.asks.requestDeadKey(nil, 2, "LOCAL_INTERNET_RADIO")
			}
			d.r.step()
			d.expect(t, 6, 0)
			if got := d.r.asks.ask.Load(); got != during {
				t.Errorf("ask pending = %v, want %v", got, during)
			}
			if d.r.forceKeysDead {
				t.Error("the evidence is used up")
			}
		})
	}
}

// Everything that could interrupt the music, or is not this case, writes
// nothing before the ceiling.
func TestDroppedKeysKeepTheHold(t *testing.T) {
	for name, set := range map[string]func(d *dropRig){
		"STR's own UPnP stream": func(d *dropRig) { d.box.source = "UPNP" },
		"paused":                func(d *dropRig) { d.box.status = "PAUSE_STATE" },
		"buffering":             func(d *dropRig) { d.box.status = "BUFFERING_STATE" },
		"AirPlay":               func(d *dropRig) { d.box.source = "AIRPLAY" },
		"play state unknown": func(d *dropRig) {
			d.r.sourcePlayState = func(string) (string, bool, bool, bool) { return "LOCAL_INTERNET_RADIO", true, false, false }
		},
		"a Spotify key":                nil,
		"a folder key":                 nil,
		"a double press on key 3 only": nil,
		"no re-assert":                 func(d *dropRig) { d.g.sent, d.g.done = time.Time{}, time.Time{} },
		"already written since":        func(d *dropRig) { d.r.fullPresetWriteAt.Store(d.g.sent.Unix() + 20) },
		"in a group":                   func(d *dropRig) { d.r.setGrouped(func() bool { return true }) },
		"group state unknown":          func(d *dropRig) { d.r.setGrouped(nil) },
		"STR's library queue plays":    func(d *dropRig) { d.r.setLibraryQueueBusy(func() bool { return true }) },
		"another station every look": func(d *dropRig) {
			d.box.onRead = func(n int) { d.box.station = fmt.Sprint("/station?data=", n/2) }
		},
		"another station just picked": func(d *dropRig) {
			d.r.setLastUserPlayStart(func() time.Time { return time.Now().Add(-5 * time.Second) })
		},
		"the source changed between the looks": func(d *dropRig) {
			sleep := d.r.sleep
			d.r.sleep = func(dt time.Duration) { sleep(dt); d.r.asks.noteSourceChange() }
		},
		"every key listed": func(d *dropRig) {
			for slot := 1; slot <= 6; slot++ {
				d.box.keys[slot] = "/station?data=x"
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDropRig(t)
			d.box.play("/station?data=a")
			switch name {
			case "a Spotify key":
				d.setKey(4, "spotify")
			case "a folder key":
				d.setKey(4, presets.TypeQueue)
			case "a double press on key 3 only":
				_ = d.r.store.RemoveSlot(3)
				d.setKey(9, "radio")
			default:
				d.box.set(func() { set(d) })
			}
			d.steps(6)
			d.expect(t, 0, 0)
			if !d.r.forceHeld || len(d.passes) != 0 {
				t.Errorf("held=%v passes=%v, want the pass held", d.r.forceHeld, d.passes)
			}
			want := 0
			if name == "every key listed" {
				want = 1 // settled by one read, however long the play goes on
			}
			d.box.set(func() {
				if d.box.listReads != want {
					t.Errorf("list reads = %d, want %d", d.box.listReads, want)
				}
			})
		})
	}
}

// Right after the POST the speaker is still reading its account: no write, and
// the steady time only starts afterwards.
func TestDroppedKeysWaitOutTheReonboarding(t *testing.T) {
	d := newDropRig(t)
	d.g.assertedAgo(3*time.Second, time.Second)
	d.box.play("/station?data=a")
	d.r.step()
	if d.r.nativePlay != (nativeStation{}) {
		t.Fatal("the steady time must not start while the speaker re-reads its account")
	}
	d.r.step()
	d.expect(t, 0, 0)
	d.r.step()
	d.expect(t, 6, 0)
}

// A group wake between two looks starts the steady time over.
func TestDroppedKeysGroupWakeStartsOver(t *testing.T) {
	d := newDropRig(t)
	d.box.play("/station?data=a")
	d.r.step()
	d.r.setQuietWakeEpisodeActive(func() bool { return true })
	d.r.step()
	if d.r.nativePlay != (nativeStation{}) {
		t.Fatal("the group wake must reset the station seen playing")
	}
	d.r.setQuietWakeEpisodeActive(nil)
	d.r.step()
	d.expect(t, 0, 0)
	d.r.step()
	d.expect(t, 6, 0)
}

// An unreadable list says nothing: hold, and look again at the next retry.
func TestDroppedKeysUnreadableListIsAskedAgain(t *testing.T) {
	d := newDropRig(t)
	d.box.play("/station?data=a")
	d.box.set(func() { d.box.presetsDown = true })
	d.steps(3)
	d.expect(t, 0, 0)
	d.box.set(func() { d.box.presetsDown = false })
	d.r.step()
	d.expect(t, 6, 0)
}

// Both hooks the speaker's reports come in through count as a source change.
func TestSourceFramesAreCounted(t *testing.T) {
	h := &presetWsHandler{resync: newResyncAsks(), logger: newTestReconciler(t).logger}
	h.standbyExit()
	h.OnSourceChanged(t.Context(), "LOCAL_INTERNET_RADIO", "AUX")
	if n := h.resync.sourceChanges.Load(); n != 2 {
		t.Errorf("counted %d, want the standby exit and the source change", n)
	}
}

// Switched off in the middle of the writes and on again before the sleeping
// speaker got the rest: the wake writes it.
func TestDroppedKeysFollowAQuickWake(t *testing.T) {
	for written := range 6 {
		t.Run(fmt.Sprint(written, " written"), func(t *testing.T) {
			d := newDropRig(t)
			d.box.play("/station?data=a")
			d.r.step()
			d.box.set(func() {
				off := d.box.reads + 4 + written // see TestDroppedKeysStopWhenTheSpeakerIsSwitchedOff
				d.box.onRead = func(n int) {
					if n == off {
						d.box.source = "STANDBY"
					}
				}
			})
			d.r.step()
			d.expect(t, written, 0)

			d.box.play("/station?data=a")
			d.r.asks.noteSourceChange()
			d.r.asks.request(nil, "standby-exit")
			d.steps(2)
			d.expect(t, 6, 0)
			if d.keysListed() != 6 {
				t.Errorf("%d keys, want 6", d.keysListed())
			}
		})
	}
}

// Asleep after STR's own re-assert, with the ask that re-assert sends: the
// keys are back at the first look, and the night stays quiet.
func TestDroppedKeysComeBackOnceAfterAReassertAsleep(t *testing.T) {
	for name, up := range map[string]time.Duration{"just booted": time.Minute, "up for hours": 5 * time.Hour} {
		t.Run(name, func(t *testing.T) {
			d := newDropRig(t)
			d.r.started = d.g.now.Add(-up)
			d.staysAsleep()
			d.r.asks.requestUrgent(nil, "paired")
			d.r.step()
			if n := d.writes(); n != 6 || d.keysListed() != 6 {
				t.Fatalf("%d keys after %d writes, want 6 and one each", d.keysListed(), n)
			}
			for start := d.g.now; d.g.now.Sub(start) < 8*time.Hour; {
				d.r.step()
			}
			if n := d.writes(); n != 6 {
				t.Errorf("%d key writes by the morning, want 6", n)
			}
		})
	}
}
