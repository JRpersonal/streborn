package webui

import (
	"context"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
)

type lateRun struct {
	down, fw, end int
	taken         bool
	disturbed     bool // keys on either speaker besides the late steps
	trace         []string
}

// playLate is one main speaker and one member, both the real agent code, on a
// simulated firmware: writes take time and are worked off in order, frames
// trail, and the firmware sets its own level at random moments. With tell false
// the main speaker keeps its steps to itself. The rest of the plan is the same.
func playLate(t *testing.T, seed uint64, tell bool) (r lateRun) {
	rng := rand.New(rand.NewPCG(seed, 77))
	n := rng.IntN
	ms := func(max int) time.Duration { return time.Duration(n(max)) * time.Millisecond }
	remembered := 15 + n(25)
	r.fw = 20 + n(40)
	b := &wakeLevelBox{level: remembered, fwLevel: r.fw}
	m := newLevelServer(t, b)
	if seed%4 != 0 {
		m.newPlayRestoreT = nil // the watch over the restore, as on a speaker
	}
	start, ceiling := "", ""
	if n(2) == 0 {
		start = strconv.Itoa(2 + n(12))
		writeStartVolume(t, m, start)
	}
	if n(4) == 0 {
		ceiling = strconv.Itoa(5 + n(40))
		_ = os.WriteFile(m.maxVolumePath, []byte(ceiling), 0o600)
	}
	frameLag, writeLag, readLag := ms(300), ms(900), ms(400)
	r.trace = append(r.trace, fmt.Sprintf("remembered %d firmware %d start %q ceiling %q lags %v %v", remembered, r.fw, start, ceiling, frameLag, writeLag))
	began := time.Now()
	var logMu sync.Mutex
	log := func(f string, a ...any) {
		logMu.Lock()
		defer logMu.Unlock()
		r.trace = append(r.trace, fmt.Sprintf("%6dms ", time.Since(began).Milliseconds())+fmt.Sprintf(f, a...))
	}

	frames, stop := make(chan int, 1000), make(chan struct{})
	go func() {
		for {
			select {
			case v := <-frames:
				time.Sleep(frameLag)
				m.NoteBoxVolumeLevel(v)
			case <-stop:
				return
			}
		}
	}()
	put := func(level func(was int) int) {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.level = max(0, level(b.level))
		frames <- b.level
	}
	to := func(v int) func(int) int { return func(int) int { return v } }
	writing := make(chan struct{}, 1)
	m.ownLevelSetFn = func(_ context.Context, v int) error {
		writing <- struct{}{}
		time.Sleep(writeLag)
		put(to(v))
		<-writing
		return nil
	}
	m.NoteBoxVolumeLevel(remembered)
	b.sleep()

	s, fl, _, net, form := lateServer(t, followGroup(true, false))
	s.groupFollowT = nil
	fl.dead[followKitchen] = true
	net.agent(followBath, func(w http.ResponseWriter, q *http.Request) {
		time.Sleep(readLag / 4)
		m.handleLateSteps(w, q)
		took := strings.Contains(w.(*httptest.ResponseRecorder).Body.String(), "true")
		if took {
			r.taken = true
		}
		log("told the steps, taken %v", took)
	})
	read := s.readMemberVolumeFn
	s.readMemberVolumeFn = func(ctx context.Context, host string) (boxapi.Volume, error) {
		if host != followBath {
			return read(ctx, host)
		}
		v := b.current()
		time.Sleep(readLag)
		return boxapi.Volume{Target: v, Actual: v}, nil
	}
	s.writeFollowerFn = func(_ context.Context, a netip.Addr, pct int, peer string) (int, error) {
		if a.String() != followBath {
			return 0, context.DeadlineExceeded
		}
		q := httptest.NewRequest(http.MethodPut, "/api/box/volume", strings.NewReader(`{"value":`+strconv.Itoa(pct)+`}`))
		q.Header.Set(stationVolumePeerHeader, peer)
		w := httptest.NewRecorder()
		m.handleBoxVolume(w, q)
		log("the main speaker writes %d", pct)
		return levelTaken(w.Body.Bytes(), pct), nil
	}

	r.down = 1 + n(12)
	for i := range r.down {
		s.NoteBoxVolumeLevel(19 - i)
		time.Sleep(300 * time.Millisecond)
	}
	time.Sleep(4 * time.Second)
	if !tell {
		s.groupFollow.mu.Lock()
		s.groupFollow.late = 0
		s.groupFollow.mu.Unlock()
	}
	main := 20 - r.down
	if err := m.quietWakeFor(context.Background(), true, time.Time{}); err != nil {
		t.Fatal(err)
	}

	joinAt := 1000*time.Millisecond + ms(5000)
	time.AfterFunc(joinAt, func() { log("zone frame"); m.NoteBoxZoneState(groupWakeMaster) })
	for range n(3) {
		time.AfterFunc(max(0, joinAt-2500*time.Millisecond+ms(6000)), func() { log("firmware sets %d", r.fw); put(to(r.fw)) })
	}
	if n(4) == 0 {
		time.AfterFunc(ms(9000), func() { log("frame repeated"); put(func(was int) int { return was }) })
	}
	if n(4) == 0 {
		time.AfterFunc(ms(9000), func() { log("joined once more"); form() })
	}
	if n(3) == 0 {
		keys := -main + n(main+4)
		r.disturbed = true
		time.AfterFunc(ms(12000), func() {
			log("main speaker's keys %d", keys)
			for ; keys != 0; time.Sleep(100 * time.Millisecond) {
				d := max(-1, min(1, keys))
				keys, main = keys-d, main+d
				s.NoteBoxVolumeLevel(main)
			}
		})
	}
	if n(4) == 0 {
		keys, traced := n(13)-6, n(2) == 0
		r.disturbed = true
		time.AfterFunc(ms(12000), func() {
			log("member's keys %d, traced %v", keys, traced)
			for ; keys != 0; time.Sleep(100 * time.Millisecond) {
				d := max(-1, min(1, keys))
				keys -= d
				if traced {
					m.NoteBoxVolumeKey("VOLUME", false, false, time.Now())
				}
				put(func(was int) int { return was + d })
			}
		})
	}
	form()
	time.Sleep(40 * time.Second)
	synctest.Wait()
	close(stop)
	r.end = b.current()
	log("end %d", r.end)
	synctest.Wait()
	return r
}

// The same evening with the late steps and without them. Where nobody pressed
// another key the member never ends louder with them, and it ends lower by just
// those steps, or a level the firmware set stands in one of the two.
//
// With more keys it can, about once in a thousand of these evenings, which are
// far rougher than a real one. A lower member reaches 0 a key earlier, so the
// write is missing that would have covered a level the firmware sets in that
// very second. It does the same today to a member that starts lower.
//
// STR_LATE_SEEDS sets how many evenings.
func TestLateStepsNeverMakeAMemberLouder(t *testing.T) {
	t.Parallel()
	seeds := 100
	if v, err := strconv.Atoi(os.Getenv("STR_LATE_SEEDS")); err == nil {
		seeds = v
	}
	kinds := map[string]int{}
	for seed := range uint64(seeds) {
		var with, without lateRun
		synctest.Test(t, func(t *testing.T) { with = playLate(t, seed, true) })
		synctest.Test(t, func(t *testing.T) { without = playLate(t, seed, false) })
		kind := ""
		switch {
		case with.end > without.end && with.disturbed:
			kind = "louder after other keys"
			t.Logf("seed %d: %d with, %d without", seed, with.end, without.end)
		case with.end > without.end:
		case with.disturbed:
			kind = "other keys too"
		case with.taken && with.end == max(1, without.end-with.down):
			kind = "lower by the steps"
		case with.end == with.fw || without.end == with.fw || with.end == without.end && !strings.Contains(with.trace[0], `ceiling ""`):
			kind = "the firmware's level or the ceiling stands"
		}
		if kinds[kind]++; kind == "" {
			t.Errorf("seed %d, %d down: %d with, %d without\n%s\nWITHOUT\n%s", seed, with.down, with.end, without.end,
				strings.Join(with.trace, "\n"), strings.Join(without.trace, "\n"))
		}
	}
	t.Log(kinds)
	if n := kinds["louder after other keys"]; n > 1+seeds/300 {
		t.Errorf("%d of %d evenings ended louder", n, seeds)
	}
}
