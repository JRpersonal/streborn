package webui

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
)

// volWorld is a main speaker and its two members, with everything that can go
// wrong between them: frames that are late, missing or doubled, reads that
// hang, and people who turn any of the three at any time. Runs on fake time.
type volWorld struct {
	t    *testing.T
	rng  *rand.Rand
	s    *Server
	fl   *followFleet
	main int
	// permanent: the volume keys move the members too.
	permanent bool
	frames    chan volFrame
	// mu guards everything the speakers' goroutines look at.
	mu sync.Mutex
	// steps is what keys and the Spotify app added up to, lost the most a lost
	// frame can add to a member.
	steps int
	lost  int
	// unseen are the key presses whose frame is still on its way: STR cannot
	// know that they came before a hand on a member.
	unseen, unseenDown, owedDown int
	zero                         bool // Spotify's 0 may still be on its way
	member                       map[string]*volBound
	// known is where STR last had each member, passed when it wrote over which
	// level.
	passed map[string]map[int]time.Time
	known  map[string]int
	trace  []string
}

// volFrame is a volume frame of the main speaker, with the steps that keys made
// for it.
type volFrame struct{ level, up, down int }

// volBound is how loud a member may get: its level at the reference plus what
// the main speaker was turned up since.
type volBound struct {
	ref, from, top int
	// floor is what the bound was before the last rebase.
	floor int
	// silenced: Spotify had the group at 0. dist is the most the member may
	// be above the main speaker on the way back.
	silenced bool
	dist     int
	// before is the main speaker's highest level with the member, before the
	// 0. solo is what it was turned up on its own above that: not the
	// member's. back is the level all this allows on the way back.
	before, solo, back int
	// rising: the group was turned up again, the write can still be on its way.
	rising bool
	// peak is the main speaker's highest level while the member was heard.
	peak int
	// hidden is the distance a hand on a silent member replaced, and when.
	hidden   int
	hiddenAt time.Time
}

func (w *volWorld) note(format string, a ...any) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.trace = append(w.trace, time.Now().Format("05.000 ")+fmt.Sprintf(format, a...))
}

func (w *volWorld) limit(ip string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	b := w.member[ip]
	l := max(b.floor, b.ref+b.top-b.from)
	if b.silenced {
		l = max(l, b.back)
	}
	return l + w.lost
}

func (w *volWorld) setMain(level, up, down int) {
	if level == w.main && w.rng.IntN(2) == 0 {
		return // the firmware need not report a level it already had
	}
	fate := w.rng.IntN(12)
	w.mu.Lock()
	w.main = level
	for ip, b := range w.member {
		if !b.silenced || b.rising || w.fl.level(ip) > 0 {
			b.peak = max(b.peak, level)
		}
	}
	w.unseenDown += down
	down += w.owedDown
	w.owedDown = 0
	if fate == 0 {
		w.owedDown = down // the next frame tells it
		w.lost++          // a key press can then count for one step more, later
	} else {
		w.unseen += up
	}
	w.mu.Unlock()
	switch fate {
	case 0:
		w.note("frame %d is lost", level)
	case 1:
		w.frames <- volFrame{level, up, down}
		w.frames <- volFrame{level: level}
	default:
		w.frames <- volFrame{level, up, down}
	}
}

func (w *volWorld) step(by int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.rebase()
	w.steps += by
	for _, b := range w.member {
		b.top = max(b.top, w.steps)
		if b.silenced && by > 0 {
			b.rising = true
			b.solo += max(0, w.main-b.before-b.solo)
			b.before += max(0, w.main+by-b.before-b.solo)
			b.back = max(b.back, b.dist-b.solo+w.main+by)
		}
	}
}

func (w *volWorld) refer(ip string, level int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	was := *w.member[ip]
	*w.member[ip] = volBound{ref: level, from: w.steps - w.unseen, top: w.steps, peak: w.main + w.unseenDown}
	if w.zero {
		// The 0 is still on its way to this member. It silences this level
		// too, and leads back to it.
		b := w.member[ip]
		main := w.main - w.unseen
		if w.lost > 0 {
			main = 0 // it can still wait for the frame of the 0
		}
		b.silenced, b.dist, b.before = true, level-main, b.peak
	}
	b := w.member[ip]
	b.hidden, b.hiddenAt = was.hidden, was.hiddenAt
	if time.Since(b.hiddenAt) >= 4*time.Second {
		b.hidden = -100
	}
	if was.silenced {
		b.hidden, b.hiddenAt = max(b.hidden, was.dist), time.Now()
	}
	if level == 0 && time.Since(b.hiddenAt) < 4*time.Second {
		// Turned up and back to 0 before STR could look: still the silence
		// from before.
		b.silenced, b.dist, b.before, b.back = true, max(b.dist, b.hidden), max(b.before, was.before), max(b.back, was.back)
	}
}

// rebase is called before every step for the members. Whenever STR begins to
// count anew, it does so from the level a member has then, so one that had run
// into 0 may rise from there by what the main speaker rises.
func (w *volWorld) rebase() {
	for ip, b := range w.member {
		cur := w.fl.level(ip)
		b.floor = max(b.floor, b.ref+b.top-b.from)
		b.ref, b.from, b.top = max(b.ref-b.from+w.steps, cur), w.steps, w.steps
	}
}

// miss is called before STR writes the main speaker's level. A key press whose
// frame has not come by then is not passed on, so the members miss that way
// down.
func (w *volWorld) miss() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.lost += w.unseenDown
	for _, b := range w.member {
		b.dist += w.unseenDown // it comes back from a silence that much higher
		b.back += w.unseenDown
	}
}

// alone is a change that is the main speaker's own. A member that stays where
// it is while the main speaker goes down is that much further above it, and
// comes back from a later silence with that distance.
func (w *volWorld) alone(by int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for ip, b := range w.member {
		if !b.silenced || b.rising || w.fl.level(ip) > 0 {
			b.dist += max(0, -by)
		}
	}
}

// settled forgets what was lost, up to what the next frame still has to tell.
func (w *volWorld) settled() {
	w.s.groupFollow.mu.Lock()
	last := w.s.groupFollow.last
	w.s.groupFollow.mu.Unlock()
	w.mu.Lock()
	defer w.mu.Unlock()
	// A step that went missing before a silence is still in the distance.
	w.lost = max(min(w.lost, 1), w.main-last)
	for ip := range w.member {
		w.known[ip] = w.fl.level(ip)
	}
}

// spotify is one level from the Spotify app, as internal/spotify hands it on.
func (w *volWorld) spotify(to int) {
	from := w.main
	w.note("spotify %d -> %d", from, to)
	w.zero = to == 0
	if to == 0 {
		w.mu.Lock()
		for _, b := range w.member {
			dist := max(b.floor, b.ref+b.top-b.from) + w.lost - from
			if !b.silenced {
				b.dist, b.silenced, b.before = dist, true, b.peak
			}
			b.dist, b.before, b.rising = max(b.dist, dist), max(b.before, b.peak), false
		}
		w.mu.Unlock()
	}
	w.miss()
	w.step(to - from)
	w.s.NoteOwnVolumeWrite(to)
	w.setMain(to, 0, 0)
	if w.rng.IntN(3) == 0 {
		time.Sleep(time.Duration(w.rng.IntN(80)) * time.Millisecond)
	}
	w.s.SpotifyVolumeStep(from, to)
}

func (w *volWorld) act() {
	ip := []string{followKitchen, followBath}[w.rng.IntN(2)]
	switch w.rng.IntN(10) {
	case 0, 1, 2:
		by := 1 - 2*w.rng.IntN(2)
		for range 1 + w.rng.IntN(6) {
			if v := w.main + by; v >= 0 && v <= 100 {
				w.note("key %d -> %d", w.main, v)
				if w.permanent {
					w.step(by)
				} else {
					w.alone(by)
				}
				w.setMain(v, max(0, by), max(0, -by))
			}
			time.Sleep(time.Duration(w.rng.IntN(60)) * time.Millisecond)
		}
	case 3, 4, 5, 6:
		w.spotify(min(100, max(0, w.main-15+w.rng.IntN(31))))
	case 7:
		w.spotify(0)
	case 8:
		v := w.rng.IntN(101)
		w.note("slider in STR %d -> %d", w.main, v)
		w.miss()
		w.alone(v - w.main)
		w.s.noteOwnVolumeWrite(v)
		w.setMain(v, 0, 0)
	case 9:
		// Between two milliseconds, where nothing else happens: of two things
		// in the same instant nobody could tell which was first.
		time.Sleep(time.Millisecond / 2)
		defer time.Sleep(time.Millisecond / 2)
		v := w.rng.IntN(60)
		w.mu.Lock()
		known := w.known[ip] == v || time.Since(w.passed[ip][v]) < 4*time.Second
		w.mu.Unlock()
		if v == w.fl.level(ip) || known {
			// Nobody moved it, or to a level STR has just given it, which can as
			// well be a report that trails (TestPassedLevel has that one).
			return
		}
		w.note("hand on %s: %d", ip, v)
		w.fl.person(ip, v)
		w.refer(ip, v)
	}
}

func (w *volWorld) fail(format string, a ...any) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.t.Errorf(format+"\n%s", append(a, strings.Join(w.trace, "\n"))...)
}

func newVolWorld(t *testing.T, seed uint64) *volWorld {
	s, fl := followServer(t, followGroup(seed%2 == 0, false))
	s.groupFollowT = nil // the real waits
	w := &volWorld{t: t, rng: rand.New(rand.NewPCG(seed, 2929)), s: s, fl: fl, main: 20, permanent: seed%2 == 0,
		frames: make(chan volFrame, 1000), member: map[string]*volBound{followKitchen: {}, followBath: {}},
		known:  map[string]int{followKitchen: 10, followBath: 30},
		passed: map[string]map[int]time.Time{followKitchen: {}, followBath: {}}}
	// The speakers answer on their own goroutines: their dice are their own.
	dice := rand.New(rand.NewPCG(seed, 7))
	roll := func(n int) int {
		fl.mu.Lock()
		defer fl.mu.Unlock()
		return dice.IntN(n)
	}
	hang := func(ctx context.Context, most int) error {
		if roll(8) != 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(750*time.Millisecond + time.Duration(roll(most))*time.Millisecond):
			return nil
		}
	}
	read, zone := s.readMemberVolumeFn, s.rejoinLiveZoneFn
	s.readMemberVolumeFn = func(ctx context.Context, host string) (boxapi.Volume, error) {
		if host == followMasterIP {
			w.mu.Lock()
			defer w.mu.Unlock()
			return boxapi.Volume{Target: w.main}, nil
		}
		if err := hang(ctx, 1000); err != nil {
			return boxapi.Volume{}, err
		}
		return read(ctx, host)
	}
	s.rejoinLiveZoneFn = func(ctx context.Context, host string) (boxapi.Zone, error) {
		if err := hang(ctx, 4000); err != nil {
			return boxapi.Zone{}, err
		}
		return zone(ctx, host)
	}
	s.writeFollowerFn = func(_ context.Context, addr netip.Addr, pct int, _ string) (int, error) {
		ip := addr.String()
		was := fl.level(ip)
		w.note("STR writes %s: %d -> %d", ip, was, pct)
		if pct > was && pct > w.limit(ip) {
			w.fail("seed %d: %s goes from %d to %d, louder than %d", seed, ip, was, pct, w.limit(ip))
		}
		fl.person(ip, pct)
		w.mu.Lock()
		w.known[ip] = pct
		w.passed[ip][was] = time.Now()
		w.mu.Unlock()
		time.Sleep(time.Duration(roll(120)) * time.Millisecond)
		if roll(25) == 0 {
			return 0, errors.New("the answer got lost")
		}
		return pct, nil
	}
	go func() {
		for fr := range w.frames {
			time.Sleep(time.Duration(roll(250)) * time.Millisecond)
			w.note("frame %d", fr.level)
			w.mu.Lock()
			w.unseen -= fr.up
			w.unseenDown -= fr.down
			w.mu.Unlock()
			s.NoteBoxVolumeLevel(fr.level)
		}
	}()
	w.frames <- volFrame{level: 20}
	return w
}

// The main speaker is switched on, turned up and down while the members wake,
// and they join. Real waits, reads that hang, members that are silent at first,
// more keys right after the join. Every step down counts once, a step up from
// before the join never.
func TestLateStepsWhateverTheOrder(t *testing.T) {
	for seed := range uint64(300) {
		synctest.Test(t, func(t *testing.T) {
			rng := rand.New(rand.NewPCG(seed, 26))
			s, fl, _, form := lateServer(t, followGroup(true, false))
			s.groupFollowT, s.zoneTiming = nil, nil // the real waits
			var mu sync.Mutex
			dice := func(n int) int {
				mu.Lock()
				defer mu.Unlock()
				return rng.IntN(n)
			}
			read := s.readMemberVolumeFn
			s.readMemberVolumeFn = func(ctx context.Context, host string) (boxapi.Volume, error) {
				time.Sleep(time.Duration(dice(400)) * time.Millisecond)
				return read(ctx, host)
			}
			var trace []string
			main, up, late, after := 20, 0, 0, 0
			keys := func(n int) (sum int) {
				for range n {
					by := 1 - 2*dice(2)
					main += by
					sum += by
					up = max(up, sum)
					s.NoteBoxVolumeLevel(main)
					time.Sleep(time.Duration(dice(1500)) * time.Millisecond)
				}
				trace = append(trace, fmt.Sprintf("%d keys: %d", n, sum))
				return sum
			}
			late = keys(dice(9))
			time.Sleep(5 * time.Second) // no step is under way at the join
			kitchen, bath := 1+dice(40), 1+dice(40)
			fl.person(followKitchen, kitchen)
			fl.person(followBath, bath)
			if dice(3) == 0 {
				fl.person(followBath, 0)
				time.AfterFunc(time.Duration(dice(3000))*time.Millisecond, func() { fl.person(followBath, bath) })
			}
			form()
			if dice(2) == 0 {
				time.Sleep(3 * time.Second)
				up = 0
				after = keys(dice(5))
			}
			time.Sleep(20 * time.Second)
			synctest.Wait()
			for ip, was := range map[string]int{followKitchen: kitchen, followBath: bath} {
				got := fl.level(ip)
				if most := was + max(0, up); got > most && after != 0 || after == 0 && got > was {
					t.Errorf("seed %d: %s from %d to %d is too loud (late %d, after %d, %v)", seed, ip, was, got, late, after, trace)
				}
				if want := max(1, was+min(0, late)); after == 0 && len(trace) == 1 && got != want {
					t.Errorf("seed %d: %s from %d to %d, want %d (late %d, %v)", seed, ip, was, got, want, late, trace)
				}
			}
		})
		if t.Failed() {
			return
		}
	}
}

// Whatever happens in whatever order: no member gets louder than the main
// speaker was turned up, and Spotify's 0 ends in silence.
func TestGroupVolumeNeverLouderWhateverTheOrder(t *testing.T) {
	seeds := []uint64{5520, 23230, 128438} // each found a mistake once
	for seed := range uint64(250) {
		seeds = append(seeds, seed)
	}
	for _, seed := range seeds {
		synctest.Test(t, func(t *testing.T) {
			w := newVolWorld(t, seed)
			defer close(w.frames)
			time.Sleep(time.Second)
			gaps := []time.Duration{0, 20 * time.Millisecond, 200 * time.Millisecond, time.Second, 3500 * time.Millisecond}
			for range 5 {
				for ip := range w.member {
					if b := w.member[ip]; !b.silenced || w.fl.level(ip) != 0 {
						w.refer(ip, w.fl.level(ip))
					} else {
						b.ref, b.floor, b.from, b.top = 0, 0, w.steps, w.steps
					}
				}
				for range 1 + w.rng.IntN(8) {
					w.act()
					time.Sleep(gaps[w.rng.IntN(len(gaps))])
				}
				zero := w.rng.IntN(3) == 0
				if zero {
					w.spotify(0)
				}
				time.Sleep(30 * time.Second)
				synctest.Wait()
				w.zero = false
				w.settled()
				if k, b := w.fl.level(followKitchen), w.fl.level(followBath); zero && k+b != 0 {
					w.fail("seed %d: Spotify is at 0 and the members at %d and %d", seed, k, b)
				}
				if t.Failed() {
					return
				}
				w.note("-- settled, main %d, members %d and %d", w.main, w.fl.level(followKitchen), w.fl.level(followBath))
			}
		})
		if t.Failed() {
			return
		}
	}
}
