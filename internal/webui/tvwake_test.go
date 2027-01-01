package webui

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/boxlog"
	"github.com/JRpersonal/streborn/internal/boxwrites"
	"github.com/JRpersonal/streborn/internal/zones"
)

const (
	tvTestStation = "http://127.0.0.1:8888/orion/station?data=one"
	tvTestOther   = "http://127.0.0.1:8888/orion/station?data=two"
)

// soundbar is the speaker of #3004 and the agent around it, on a fake clock.
type soundbar struct {
	s        *Server
	logs     bytes.Buffer
	mu       sync.Mutex // the fields the decision's goroutine shares with the test
	source   string
	station  string
	selected []string
	key      string    // the newest key the trace reported
	keyAt    time.Time // when it reported it
	noTrace  bool
	frames   []time.Time // the bus's userActivityUpdate frames
	zone     boxapi.Zone
	zoneErr  error
	// reads counts the requests to the speaker.
	reads int
}

func newSoundbar() *soundbar {
	b := &soundbar{source: "STANDBY"}
	b.s = &Server{logger: slog.New(slog.NewTextHandler(&b.logs, nil)), boxHost: "192.0.2.1"}
	b.s.boxNowReadFn = func(context.Context) (*boxapi.NowPlaying, error) {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.reads++
		return boxapi.ParseNowPlaying([]byte(nowPlayingXML(b.source, "PLAY_STATE", b.station, ""))), nil
	}
	b.s.fetchZoneFn = func(context.Context, string) (boxapi.Zone, error) {
		b.reads++
		return b.zone, b.zoneErr
	}
	b.s.consoleIn.selectFn = func(_ context.Context, item string) error {
		b.selected = append(b.selected, item)
		return nil
	}
	b.s.SetKeySinceFn(func(since time.Time) (string, bool) {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.key != "" && !b.keyAt.Before(since) {
			return b.key, true
		}
		return "", !b.noTrace
	})
	b.s.SetActivitySinceFn(func(since time.Time) []time.Time {
		b.mu.Lock()
		defer b.mu.Unlock()
		var out []time.Time
		for _, at := range b.frames {
			if !at.Before(since) {
				out = append(out, at)
			}
		}
		return out
	})
	// The ledger of STR's box writes is shared by the package's tests and runs
	// on the real clock; TestOwnBoxWriteSince covers it.
	b.s.ownWriteFn = func(time.Time, time.Time) string { return "" }
	return b
}

// to is a source change as the bus reports it.
func (b *soundbar) to(src string) {
	b.mu.Lock()
	from, account := b.source, ""
	if from == "PRODUCT" {
		account = "TV"
	}
	b.source = src
	b.mu.Unlock()
	b.s.NoteBoxSourceLeft(from, account, src)
}

// radio is the bus frame of a station that plays: the document, then the change.
func (b *soundbar) radio(station string) {
	b.mu.Lock()
	b.station = station
	change := b.source != "LOCAL_INTERNET_RADIO"
	b.mu.Unlock()
	b.s.NoteBoxNowPlaying([]byte(nowPlayingXML("LOCAL_INTERNET_RADIO", "PLAY_STATE", station, "")))
	if change {
		b.to("LOCAL_INTERNET_RADIO")
	}
}

func (b *soundbar) pressed(key string) {
	b.mu.Lock()
	b.key, b.keyAt = key, time.Now()
	b.mu.Unlock()
}

// frame is a userActivityUpdate on the bus.
func (b *soundbar) frame() {
	b.mu.Lock()
	b.frames = append(b.frames, time.Now())
	b.mu.Unlock()
}

// offLag is how late the trace reports the key that switched the speaker off.
const offLag = 700 * time.Millisecond

// off switches the speaker off on the remote.
func (b *soundbar) off() {
	b.to("STANDBY")
	time.Sleep(offLag)
	b.pressed("POWER")
}

// wakeFrameLag is how long after the wake its own activity frame came.
const wakeFrameLag = 90 * time.Millisecond

// tvWakes is the whole measured sequence: the radio, off, the TV gap later and
// the switch back to the radio after back (0: it stays on the TV).
func (b *soundbar) tvWakes(gap, back time.Duration) {
	b.radio(tvTestStation)
	time.Sleep(time.Hour)
	b.off()
	time.Sleep(gap - offLag)
	b.to("PRODUCT")
	if back > 0 {
		time.Sleep(wakeFrameLag)
		b.frame()
		time.Sleep(back - wakeFrameLag)
		b.radio(tvTestStation)
	}
}

// The 24 wakes of the three bundles that followed a radio switched off, as
// logged. For the one at 9.1 s the wake line was gone from the log: both values
// come from the firmware's own lines and are good to about 0.1 s.
func TestTVWakeMeasuredCases(t *testing.T) {
	for _, tc := range []struct {
		gap, back time.Duration
	}{
		{3919 * time.Millisecond, 2446 * time.Millisecond},
		{5437 * time.Millisecond, 2397 * time.Millisecond},
		{8910 * time.Millisecond, 2398 * time.Millisecond},
		{9100 * time.Millisecond, 2400 * time.Millisecond},
		{10923 * time.Millisecond, 2390 * time.Millisecond},
		{4911 * time.Millisecond, 2380 * time.Millisecond},
		{7608 * time.Millisecond, 2409 * time.Millisecond},
		{8481 * time.Millisecond, 2403 * time.Millisecond},
		{13762 * time.Millisecond, 2416 * time.Millisecond},
		{3695 * time.Millisecond, 0},
		{5933 * time.Millisecond, 0},
		{6392 * time.Millisecond, 0},
		{6644 * time.Millisecond, 0},
		{7722 * time.Millisecond, 0},
		{29762 * time.Millisecond, 0},
		{4141 * time.Millisecond, 0},
		{4596 * time.Millisecond, 0},
		{9138 * time.Millisecond, 0},
		{10023 * time.Millisecond, 0},
		{11785 * time.Millisecond, 0},
		{11920 * time.Millisecond, 0},
		{20829 * time.Millisecond, 0},
		{23079 * time.Millisecond, 0},
		{30419 * time.Millisecond, 0},
	} {
		t.Run(tc.gap.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				b := newSoundbar()
				b.tvWakes(tc.gap, tc.back)
				time.Sleep(time.Minute)
				synctest.Wait()
				if tc.back == 0 {
					if len(b.selected) != 0 || b.reads != 0 || b.logs.Len() != 0 {
						t.Fatalf("it stayed on the TV: selected %q, %d reads, log:\n%s", b.selected, b.reads, b.logs.String())
					}
					return
				}
				// It takes a picture away that is there (see tvwake.go).
				if len(b.selected) != 0 {
					t.Fatalf("selected %q, want nothing", b.selected)
				}
				if got := b.logs.String(); strings.Count(got, "\n") != 1 || !strings.Contains(got, "by itself") || !strings.Contains(got, "account=TV") {
					t.Fatalf("want one line saying it went by itself and from which input:\n%s", got)
				}
				// Nobody stopped anything: what brings a dropped station back
				// must not be told so.
				if b.s.userStoppedAfter(time.Now().Add(-2 * time.Minute)) {
					t.Fatal("noted a stop nobody asked for")
				}
			})
		})
	}
}

// Anything a person or STR may be behind is not taken for the speaker's own
// switch, with one line saying why.
func TestTVWakeNamesTheDoubt(t *testing.T) {
	// fits is the speaker's own sequence, with one thing that happens
	// while the speaker is on the TV.
	fits := func(onTV func(t *testing.T, b *soundbar)) func(*testing.T, *soundbar) {
		return func(t *testing.T, b *soundbar) {
			b.tvWakes(5*time.Second, 0)
			onTV(t, b)
			time.Sleep(2400 * time.Millisecond)
			b.radio(tvTestStation)
		}
	}
	for _, tc := range []struct {
		name string
		run  func(t *testing.T, b *soundbar)
		want string // the reason; "" for no line at all
	}{
		{"off for too long", func(_ *testing.T, b *soundbar) { b.tvWakes(16*time.Second, 2400*time.Millisecond) }, "off for longer"},
		{"switch too early", func(_ *testing.T, b *soundbar) { b.tvWakes(5*time.Second, time.Second) }, "did not come when"},
		{"switch too late", func(_ *testing.T, b *soundbar) { b.tvWakes(5*time.Second, 4*time.Second) }, "did not come when"},
		{"a station chosen later", func(_ *testing.T, b *soundbar) { b.tvWakes(5*time.Second, 11*time.Second) }, ""},
		{"no radio before", func(_ *testing.T, b *soundbar) {
			b.source = "PRODUCT"
			b.to("STANDBY")
			time.Sleep(5 * time.Second)
			b.to("PRODUCT")
			time.Sleep(2400 * time.Millisecond)
			b.radio(tvTestStation)
		}, "no radio station is known"},
		{"the radio was stopped long before", func(_ *testing.T, b *soundbar) {
			b.radio(tvTestStation)
			b.s.NoteBoxNowPlaying([]byte(nowPlayingXML("LOCAL_INTERNET_RADIO", "STOP_STATE", tvTestStation, "")))
			time.Sleep(time.Minute)
			b.to("STANDBY")
			time.Sleep(5 * time.Second)
			b.to("PRODUCT")
			time.Sleep(2400 * time.Millisecond)
			b.radio(tvTestStation)
		}, "no radio station is known"},
		{"power-off not seen", func(_ *testing.T, b *soundbar) {
			b.to("PRODUCT")
			time.Sleep(2400 * time.Millisecond)
			b.radio(tvTestStation)
		}, "did not see"},
		{"another station", func(_ *testing.T, b *soundbar) {
			b.tvWakes(5*time.Second, 0)
			time.Sleep(2400 * time.Millisecond)
			b.radio(tvTestOther)
		}, "not the station"},
		{"a key on the TV", fits(func(_ *testing.T, b *soundbar) { b.pressed("POWER") }), "a key was reported: POWER"},
		{"a key reported late", func(_ *testing.T, b *soundbar) {
			b.tvWakes(5*time.Second, 2400*time.Millisecond)
			time.Sleep(700 * time.Millisecond)
			b.pressed("PRESET_1")
		}, "a key was reported: PRESET_1"},
		{"a preset key the trace left out", func(_ *testing.T, b *soundbar) {
			b.tvWakes(5*time.Second, 2400*time.Millisecond)
			time.Sleep(94 * time.Millisecond)
			b.frame()
		}, "94 ms after the switch"},
		{"activity while it was off", func(_ *testing.T, b *soundbar) {
			b.radio(tvTestStation)
			b.off()
			time.Sleep(2 * time.Second)
			b.frame()
			time.Sleep(2 * time.Second)
			b.to("PRODUCT")
			b.frame()
			time.Sleep(2400 * time.Millisecond)
			b.radio(tvTestStation)
		}, "activity frame"},
		{"a second frame at the wake", fits(func(_ *testing.T, b *soundbar) { b.frame(); b.frame() }), "activity frame"},
		{"no activity frames wired", fits(func(_ *testing.T, b *soundbar) { b.s.activitySinceFn = nil }), "activity frames cannot be read"},
		{"no key trace", fits(func(_ *testing.T, b *soundbar) { b.noTrace = true }), "keys cannot be read"},
		{"no key trace wired", fits(func(_ *testing.T, b *soundbar) { b.s.keySinceFn = nil }), "keys cannot be read"},
		{"a play asked for while it was off", func(_ *testing.T, b *soundbar) {
			b.radio(tvTestStation)
			b.off()
			b.s.noteRequestedPlay()
			time.Sleep(4300 * time.Millisecond)
			b.to("PRODUCT")
			time.Sleep(2400 * time.Millisecond)
			b.radio(tvTestStation)
		}, "a play was asked for"},
		{"a key in the app", fits(func(_ *testing.T, b *soundbar) { b.s.noteSlotPress() }), "a play was asked for"},
		{"a play STR recorded", fits(func(_ *testing.T, b *soundbar) { b.s.play.record(&lastPlayInfo{boxURL: "x", ts: time.Now()}) }), "a play was asked for"},
		{"a pause in the app", fits(func(_ *testing.T, b *soundbar) {
			b.s.lastExplicitStop = time.Now()
		}), "a stop or pause"},
		{"a playback command of STR's", fits(func(_ *testing.T, b *soundbar) {
			at := time.Now()
			b.s.SetOwnTransportCmdFn(func() time.Time { return at })
		}), "playback command"},
		{"a selection of STR's", fits(func(_ *testing.T, b *soundbar) {
			b.s.ownWriteFn = func(time.Time, time.Time) string { return "STR selected something" }
		}), "STR selected something"},
		{"a group wake", fits(func(_ *testing.T, b *soundbar) { b.s.groupWake.episodeUntil = time.Now().Add(time.Minute) }), "STR is waking"},
		{"a muted wake", fits(func(_ *testing.T, b *soundbar) { b.s.newPlayLevel.muting = true }), "STR is waking"},
		{"a folder", fits(func(_ *testing.T, b *soundbar) { b.s.queue = &playQueue{active: true} }), "a folder plays"},
		{"a stored group", fits(func(t *testing.T, b *soundbar) {
			store, err := zones.Load(t.TempDir() + "/zone.json")
			if err != nil {
				t.Fatal(err)
			}
			if err := store.Set(zones.Zone{Master: "device-id-here", Slaves: []zones.Member{{DeviceID: "AABBCCDDEEFF", IP: "192.0.2.2"}}}); err != nil {
				t.Fatal(err)
			}
			b.s.zones = store
		}), "belongs to a group"},
		{"a live group", fits(func(_ *testing.T, b *soundbar) { b.zone.Master = "device-id-here" }), "is in a group"},
		{"group unreadable", fits(func(_ *testing.T, b *soundbar) { b.zoneErr = errors.New("timeout") }), "cannot be read"},
		{"a group that just changed", fits(func(_ *testing.T, b *soundbar) { b.s.noteZoneChanged() }), "group changed"},
		{"another source since", func(_ *testing.T, b *soundbar) {
			b.tvWakes(5*time.Second, 2400*time.Millisecond)
			time.Sleep(300 * time.Millisecond)
			b.to("BLUETOOTH")
		}, "source changed again"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				b := newSoundbar()
				tc.run(t, b)
				time.Sleep(time.Minute)
				synctest.Wait()
				if len(b.selected) != 0 {
					t.Fatalf("selected %q; log:\n%s", b.selected, b.logs.String())
				}
				got := b.logs.String()
				if tc.want == "" {
					if got != "" {
						t.Fatalf("want no line:\n%s", got)
					}
					return
				}
				if strings.Count(got, "\n") != 1 || strings.Contains(got, "by itself") || !strings.Contains(got, tc.want) {
					t.Fatalf("want one line with %q:\n%s", tc.want, got)
				}
			})
		})
	}
}

// Stop hands back the input STR's playback took the speaker away from. The
// speaker's own switch is not that: Stop would select the TV, unasked.
func TestTVWakeLeavesStopNoInputToHandBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newSoundbar()
		b.tvWakes(5*time.Second, 2400*time.Millisecond)
		b.s.handBackConsoleInput()
		time.Sleep(time.Minute)
		b.s.handBackConsoleInput()
		time.Sleep(time.Minute)
		synctest.Wait()
		if len(b.selected) != 0 {
			t.Fatalf("Stop selected %q", b.selected)
		}
	})
	// A station somebody starts later on the TV still is.
	synctest.Test(t, func(t *testing.T) {
		b := newSoundbar()
		b.tvWakes(5*time.Second, time.Minute)
		b.s.handBackConsoleInput()
		time.Sleep(time.Minute)
		synctest.Wait()
		if len(b.selected) != 1 {
			t.Fatalf("selected %q, want the TV handed back once", b.selected)
		}
	})
}

// Which switches to the radio after a wake leave Stop an input to hand back.
func TestTVWakeWhatStopHandsBack(t *testing.T) {
	const back = 2400 * time.Millisecond
	// unseen is a wake whose power-off the agent did not see: it restarted.
	unseen := func(b *soundbar, back time.Duration) {
		b.to("PRODUCT")
		time.Sleep(back)
		b.radio(tvTestStation)
	}
	offThenWake := func(b *soundbar, back time.Duration) {
		b.to("STANDBY")
		time.Sleep(5 * time.Second)
		unseen(b, back)
	}
	// viaInvalid passes a moment without a source on the way to next.
	viaInvalid := func(b *soundbar, next string) {
		time.Sleep(2 * time.Second)
		b.to("INVALID_SOURCE")
		time.Sleep(time.Second)
		b.to(next)
	}
	for _, tc := range []struct {
		name string
		run  func(b *soundbar)
		want int    // how often Stop selects the TV
		line string // the reason in the log
	}{
		{"by itself, then the radio by way of no source", func(b *soundbar) {
			b.tvWakes(5*time.Second, back)
			viaInvalid(b, "LOCAL_INTERNET_RADIO")
		}, 0, ""},
		{"by itself, then a stream by way of no source", func(b *soundbar) {
			b.tvWakes(5*time.Second, back)
			viaInvalid(b, "UPNP")
		}, 0, ""},
		{"off for long", func(b *soundbar) { b.tvWakes(20*time.Second, back) }, 0, "off for longer"},
		{"off for long, then by way of no source", func(b *soundbar) {
			b.tvWakes(20*time.Second, back)
			viaInvalid(b, "UPNP")
		}, 0, "off for longer"},
		{"power-off not seen", func(b *soundbar) { unseen(b, back) }, 0, "did not see"},
		// Outside the gap it is a takeover like any other.
		{"off for long, too early", func(b *soundbar) { b.tvWakes(20*time.Second, time.Second) }, 1, "off for longer"},
		{"off for long, too late", func(b *soundbar) { b.tvWakes(20*time.Second, 4*time.Second) }, 1, "off for longer"},
		{"power-off not seen, too early", func(b *soundbar) { unseen(b, time.Second) }, 1, "did not see"},
		{"power-off not seen, too late", func(b *soundbar) { unseen(b, 4*time.Second) }, 1, "did not see"},
		{"too late", func(b *soundbar) { b.tvWakes(5*time.Second, 4*time.Second) }, 1, "did not come when"},
		// No station known at the power-off: it may have been the speaker all
		// the same.
		{"no radio before", func(b *soundbar) {
			b.source = "PRODUCT"
			offThenWake(b, back)
		}, 0, "no radio station is known"},
		{"agent restarted while the radio played", func(b *soundbar) {
			// The bus is seeded with the source alone, no radio document.
			b.source = "LOCAL_INTERNET_RADIO"
			offThenWake(b, back)
		}, 0, "no radio station is known"},
		{"the radio was stopped before the power-off", func(b *soundbar) {
			b.radio(tvTestStation)
			b.s.NoteBoxNowPlaying([]byte(nowPlayingXML("LOCAL_INTERNET_RADIO", "STOP_STATE", tvTestStation, "")))
			time.Sleep(3 * time.Second)
			offThenWake(b, back)
		}, 0, "no radio station is known"},
		{"the radio played over UPnP", func(b *soundbar) {
			b.source = "UPNP"
			offThenWake(b, back)
		}, 0, "no radio station is known"},
		{"no source for a moment before the power-off", func(b *soundbar) {
			b.radio(tvTestStation)
			time.Sleep(time.Minute)
			b.to("INVALID_SOURCE")
			offThenWake(b, back)
		}, 0, "no radio station is known"},
		{"no station known, too late", func(b *soundbar) {
			b.source = "LOCAL_INTERNET_RADIO"
			offThenWake(b, 4*time.Second)
		}, 1, "no radio station is known"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				b := newSoundbar()
				tc.run(b)
				b.s.handBackConsoleInput()
				time.Sleep(time.Minute)
				synctest.Wait()
				if len(b.selected) != tc.want {
					t.Fatalf("Stop selected %q, want %d; log:\n%s", b.selected, tc.want, b.logs.String())
				}
				if !strings.Contains(b.logs.String(), tc.line) {
					t.Fatalf("want a line with %q:\n%s", tc.line, b.logs.String())
				}
			})
		})
	}
}

// One wake, one line: a speaker that goes to the TV and the radio again after it
// is somebody at the keys.
func TestTVWakeJudgedOncePerWake(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newSoundbar()
		b.tvWakes(5*time.Second, 2400*time.Millisecond)
		time.Sleep(2 * time.Second)
		b.to("PRODUCT")
		time.Sleep(time.Second)
		b.radio(tvTestStation)
		time.Sleep(time.Minute)
		synctest.Wait()
		if got := b.logs.String(); strings.Count(got, "\n") != 1 || len(b.selected) != 0 {
			t.Fatalf("selected %q, want one line and nothing selected:\n%s", b.selected, got)
		}
	})
}

// The speaker's own log lines through the real reader: the POWER key of the
// remote that switched it off is let through, a key Home Assistant sends over
// /key is not.
func TestTVWakeWithTheRealKeyTrace(t *testing.T) {
	const (
		power  = `Sep  6 18:50:36 ginger local0.info BoseApp[1943]: [(002164):StatsDataCaptureClient:INFO]buildJson(), power-pressed, POWER, ir-remote`
		webKey = `Oct 10 12:59:32 ginger local0.info BoseApp[1943]: [(002170):WebClientTO:INFO]ProcessKey: key = 12 state = 0`
	)
	for _, tc := range []struct {
		name string
		web  bool
		want string
	}{
		{"nobody pressed", false, "by itself"},
		{"a key over /key", true, "a key was reported: PRESET_1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				b := newSoundbar()
				r := boxlog.New(b.s.logger, nil, nil)
				r.InjectRunning()
				b.s.SetKeySinceFn(r.KeySince)
				b.radio(tvTestStation)
				time.Sleep(time.Minute)
				b.to("STANDBY")
				time.Sleep(offLag)
				r.InjectLine(power, time.Now())
				time.Sleep(5*time.Second - offLag)
				b.to("PRODUCT")
				time.Sleep(2400 * time.Millisecond)
				if tc.web {
					r.InjectLine(webKey, time.Now())
				}
				b.radio(tvTestStation)
				time.Sleep(time.Minute)
				synctest.Wait()
				if len(b.selected) != 0 || !strings.Contains(b.logs.String(), tc.want) {
					t.Fatalf("selected %q, want nothing and %q:\n%s", b.selected, tc.want, b.logs.String())
				}
			})
		})
	}
}

func TestOwnBoxWriteSince(t *testing.T) {
	ago := func(d time.Duration) time.Time { return time.Now().Add(-d) }
	boxwrites.NoteSlot("select", 0)
	if got := ownBoxWriteSince(ago(time.Second), ago(time.Second)); !strings.Contains(got, "selected") {
		t.Fatalf("a /select of STR's went unnoticed: %q", got)
	}
	// From a moment no write can be newer than.
	if got := ownBoxWriteSince(time.Now().Add(time.Hour), time.Now().Add(time.Hour)); got != "" {
		t.Fatalf("an older write counted: %q", got)
	}
}
