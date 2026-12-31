//go:build !race

// These tests spend their time in sh and gzip, where the race detector sees
// nothing and Go's 10 minutes per package run out. The Test job runs them.

package webui

// The script in front of a packed agent is what a speaker runs when nothing
// else is left, so these tests run it for real: with the system sh and, where
// installed (CI is), with BusyBox, whose ash and tools are the speaker's kind.

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// testAgent is a real ELF for this host that records its PID, flags and open
// files, and stays when told to.
var testAgent = sync.OnceValues(func() ([]byte, error) {
	d, err := os.MkdirTemp("", "str-agent")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(d) }()
	src := `package main

import ("fmt"; "os"; "strings"; "time")

func main() {
	fds := ""
	ents, _ := os.ReadDir("/proc/self/fd")
	for _, e := range ents {
		l, _ := os.Readlink("/proc/self/fd/" + e.Name())
		fds += l + ","
	}
	f, _ := os.OpenFile(os.Getenv("RAN"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	fmt.Fprintf(f, "%d|%s|%s|%s\n", os.Getpid(), os.Args[0], strings.Join(os.Args[1:], " "), fds)
	f.Close()
	if os.Getenv("STAY") != "" { time.Sleep(time.Minute) }
}`
	if err := os.WriteFile(filepath.Join(d, "main.go"), []byte(src), 0o600); err != nil {
		return nil, err
	}
	cmd := exec.Command("go", "build", "-ldflags=-s -w", "-o", filepath.Join(d, "a"), filepath.Join(d, "main.go"))
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("%w: %s", err, out)
	}
	return os.ReadFile(filepath.Join(d, "a"))
})

type packedShell struct {
	dir, bin, dst, ram, ran, calls, stubs string
	body, file                            []byte
	env                                   []string
}

// eachShell runs f with the system sh and with BusyBox: the #! line names it, so
// it is also the shell of every copy the script makes of itself.
func eachShell(t *testing.T, f func(t *testing.T, shell string)) {
	t.Run("sh", func(t *testing.T) { t.Parallel(); f(t, "/bin/sh") })
	t.Run("busybox", func(t *testing.T) {
		t.Parallel()
		bb, err := exec.LookPath("busybox")
		if err != nil {
			t.Skip("no busybox")
		}
		f(t, bb+" sh")
	})
}

func newPackedShell(t *testing.T, shell string) *packedShell {
	t.Helper()
	body, err := testAgent()
	if err != nil {
		t.Fatal(err)
	}
	d := t.TempDir()
	r := &packedShell{dir: d, bin: filepath.Join(d, "nv", "bin"), ram: filepath.Join(d, "shm"),
		ran: filepath.Join(d, "ran"), calls: filepath.Join(d, "calls"), stubs: filepath.Join(d, "stubs"),
		body: body}
	r.dst = filepath.Join(r.bin, "streborn-armv7l")
	for _, p := range []string{r.bin, r.stubs, r.ram, filepath.Join(d, "lock")} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	gz, p := gzPack(t, body)
	// The speaker's fixed paths, moved into the temp dir.
	h := strings.TrimRight(string(packedHeader(p.sum)), "\n") + "\n"
	for from, to := range map[string]string{
		"#!/bin/sh\n": "#!" + shell + "\n", "/dev/shm/streborn-wait": filepath.Join(d, "w", "wait"),
		"/dev/shm/streborn-packed": filepath.Join(r.ram, "p"), "/tmp/streborn-unpack.pid": filepath.Join(d, "lock", "pid"),
		"/proc/sys/vm/drop_caches": "/dev/null",
	} {
		if !strings.Contains(h, from) {
			t.Fatalf("the script no longer names %s", from)
		}
		h = strings.ReplaceAll(h, from, to)
	}
	r.file = append([]byte(h+strings.Repeat("\n", packedHeaderSize-len(h))), gz...)
	mustWrite(t, r.dst, r.file, 0o755)
	mustWrite(t, filepath.Join(r.bin, "go-librespot"), []byte("engine"), 0o755)
	r.env = append(os.Environ(), "RAN="+r.ran)
	return r
}

// start runs dst the way run.sh does.
func (r *packedShell) start(t *testing.T, env []string, args ...string) *exec.Cmd {
	t.Helper()
	argv := append([]string{r.dst}, args...)
	for tries := 0; ; tries++ {
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Env = append(append([]string{}, r.env...), env...)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		err := cmd.Start()
		if errors.Is(err, syscall.ETXTBSY) && tries < 50 {
			// Another test's fork still holds the handle this file was written by.
			time.Sleep(20 * time.Millisecond)
			continue
		}
		if err != nil {
			t.Fatalf("dst does not start: %v", err)
		}
		return cmd
	}
}

func (r *packedShell) runs() []string {
	b, _ := os.ReadFile(r.ran)
	return strings.Fields(strings.ReplaceAll(string(b), " ", "_"))
}

// assertStarts starts dst and wants the new agent to run and to be in place.
func (r *packedShell) assertStarts(t *testing.T, when string) {
	t.Helper()
	_ = os.Remove(r.ran)
	if err := r.start(t, nil, "--listen-webui", ":8888").Wait(); err != nil {
		t.Errorf("%s: dst ended with %v", when, err)
	}
	if got := r.runs(); len(got) != 1 || !strings.Contains(got[0], "|--listen-webui_:8888|") {
		t.Fatalf("%s: the new agent did not run with its flags: %q", when, got)
	}
	if on, _ := os.ReadFile(r.dst); !bytes.Equal(on, r.body) {
		t.Errorf("%s: the unpacked agent is not in place", when)
	}
	assertGone(t, when+": dst.new", r.dst+".new")
}

func TestPackedScriptUnpacksAndStarts(t *testing.T) {
	eachShell(t, func(t *testing.T, shell string) {
		r := newPackedShell(t, shell)
		if err := r.start(t, nil, "str-check").Wait(); err != nil {
			t.Fatalf("str-check: %v", err)
		}
		if on, _ := os.ReadFile(r.dst); !bytes.Equal(on, r.file) || len(r.runs()) != 0 {
			t.Fatal("str-check must change nothing and start nothing")
		}
		cmd := r.start(t, nil, "--name", "it's")
		_ = cmd.Wait()
		got := r.runs()
		if len(got) != 1 || !strings.HasPrefix(got[0], fmt.Sprintf("%d|%s|--name_it's|", cmd.Process.Pid, r.dst)) {
			t.Fatalf("want the same PID, its own path and the flags, got %q", got)
		}
		// An open handle on the packed file would keep its 8 MB on the flash
		// for as long as the agent runs.
		if strings.Contains(got[0], "deleted") {
			t.Errorf("the agent inherited the packed file: %s", got[0])
		}
		if _, err := os.Stat(filepath.Join(r.bin, "go-librespot")); err != nil {
			t.Error("the engine must stay when there is room")
		}

		r = newPackedShell(t, shell)
		if err := r.start(t, nil, "str-unpack").Wait(); err != nil {
			t.Fatalf("str-unpack: %v", err)
		}
		if on, _ := os.ReadFile(r.dst); !bytes.Equal(on, r.body) || len(r.runs()) != 0 {
			t.Error("str-unpack must put the agent in place and not start it")
		}
	})
}

func TestPackedScriptRefusesADamagedCopy(t *testing.T) {
	eachShell(t, func(t *testing.T, shell string) {
		r := newPackedShell(t, shell)
		bad := append([]byte(nil), r.file...)
		bad[len(bad)/2] ^= 1
		mustWrite(t, r.dst, bad, 0o755)
		if r.start(t, nil, "str-check").Wait() == nil {
			t.Error("str-check passed a damaged file")
		}
		if r.start(t, nil).Wait() == nil || len(r.runs()) != 0 {
			t.Error("a damaged agent was started")
		}
	})
}

// A flash that took the write without an error and holds something else: only
// the hash can tell.
func TestPackedScriptChecksWhatTheFlashHolds(t *testing.T) {
	t.Parallel()
	r := newPackedShell(t, "/bin/sh")
	r.stub(t, fmt.Sprintf(`if [ $tool = gzip ] && [ $(grep -c gzip %s) -le 2 ]; then
  "$real" "$@" | tr '\000' '\377'; exit 0
fi
exec "$real" "$@"`, r.calls))
	if err := r.start(t, []string{"PATH=" + r.stubs + ":" + os.Getenv("PATH")}).Wait(); err != nil {
		t.Fatal(err)
	}
	if on, _ := os.ReadFile(r.dst); !bytes.Equal(on, r.file) || len(r.runs()) != 1 {
		t.Errorf("the packed agent must stay in place and the good copy run from RAM, ran %q", r.runs())
	}
	r.assertStarts(t, "next start")
}

// Whatever an interrupted unpack left next to the packed file, the next start
// clears it up.
func TestPackedScriptStartsFromEveryLeftover(t *testing.T) {
	eachShell(t, func(t *testing.T, shell string) {
		for name, left := range map[string]func(r *packedShell){
			"empty":       func(r *packedShell) { mustWrite(t, r.dst+".new", nil, 0o644) },
			"half":        func(r *packedShell) { mustWrite(t, r.dst+".new", r.body[:len(r.body)/2], 0o644) },
			"no x bit":    func(r *packedShell) { mustWrite(t, r.dst+".new", r.body, 0o644) },
			"complete":    func(r *packedShell) { mustWrite(t, r.dst+".new", r.body, 0o755) },
			"zeros":       func(r *packedShell) { mustWrite(t, r.dst+".new", make([]byte, len(r.body)), 0o755) },
			"in place":    func(r *packedShell) { mustWrite(t, r.dst, r.body, 0o755) },
			"stale PID":   func(r *packedShell) { mustWrite(t, filepath.Join(r.dir, "lock", "pid"), []byte("1\n"), 0o644) },
			"no PID file": func(r *packedShell) { _ = os.RemoveAll(filepath.Join(r.dir, "lock")) },
		} {
			r := newPackedShell(t, shell)
			left(r)
			r.assertStarts(t, name)
		}
	})
}

// stub puts a wrapper in front of every tool the script uses. body sees the
// call's number in $n and the real tool in $real.
func (r *packedShell) stub(t *testing.T, body string) {
	t.Helper()
	for _, tool := range []string{"rm", "dd", "gzip", "chmod", "sync", "sha256sum", "mv"} {
		real, err := exec.LookPath(tool)
		if err != nil {
			t.Fatal(err)
		}
		mustWrite(t, filepath.Join(r.stubs, tool), []byte("#!/bin/sh\ntool="+tool+"\nreal="+real+
			"\necho $tool $$ >> "+r.calls+"\nn=$(grep -n \"^$tool $$\\$\" "+r.calls+" | cut -d: -f1)\n"+body+"\n"), 0o755)
	}
}

// The power goes at every single call of a tool, before it, after it, and with
// half of the unpacked agent written. The speaker then starts from what the
// flash may hold: everything done so far, only what was synced, or the renames
// without the data written since the last sync. The new agent must start from
// each. (BusyBox may run its own applets past the stubs, so this is the system
// sh's test; the leftovers above cover BusyBox.)
func TestPackedScriptPowerCutAtEveryStep(t *testing.T) {
	t.Parallel()
	for _, when := range []string{"before", "after", "half"} {
		cuts := 0
		for cut := 1; ; cut++ {
			r := newPackedShell(t, "/bin/sh")
			snap := filepath.Join(r.dir, "synced")
			r.stub(t, fmt.Sprintf(`if [ $n = %d ]; then
  case %s in
    after) "$real" "$@" ;;
    half) if [ $tool = gzip ]; then "$real" "$@" | head -c 400000; else "$real" "$@"; fi ;;
  esac
  kill -9 0
fi
"$real" "$@"
ec=$?
[ $tool = sync ] && { /bin/rm -rf %[3]s; /bin/cp -a %[4]s %[3]s; }
exit $ec`, cut, when, snap, r.bin))
			first := filepath.Join(r.dir, "first")
			copyTree(t, r.bin, first)
			err := r.start(t, []string{"PATH=" + r.stubs + ":" + os.Getenv("PATH")}).Wait()
			calls, _ := os.ReadFile(r.calls)
			if err == nil {
				if n := bytes.Count(calls, []byte("\n")); n >= cut {
					t.Fatalf("%s: the cut at call %d of %d did not happen", when, cut, n)
				}
				if len(r.runs()) != 1 {
					t.Fatalf("%s: the uncut run did not start the agent", when)
				}
				break
			}
			cuts++
			if _, serr := os.Stat(snap); serr != nil {
				snap = first
			}
			live := filepath.Join(r.dir, "live")
			copyTree(t, r.bin, live)
			for _, state := range []string{"all written", "only synced", "renamed, data lost"} {
				_ = os.RemoveAll(r.bin)
				from := live
				if state == "only synced" {
					from = snap
				}
				copyTree(t, from, r.bin)
				if state == "renamed, data lost" {
					loseUnsynced(t, r.bin, snap)
				}
				r.assertStarts(t, fmt.Sprintf("cut %s call %d (%s), %s", when, cut, strings.Join(strings.Fields(string(calls)), " "), state))
			}
		}
		if cuts < 8 {
			t.Errorf("%s: only %d cuts, the stubs were not used", when, cuts)
		}
		t.Logf("%s: %d cuts, 3 flash states each", when, cuts)
	}
}

func copyTree(t *testing.T, from, to string) {
	t.Helper()
	if out, err := exec.Command("cp", "-a", from, to).CombinedOutput(); err != nil {
		t.Fatalf("cp: %v %s", err, out)
	}
}

// loseUnsynced empties every file whose content no sync had seen.
func loseUnsynced(t *testing.T, dir, synced string) {
	t.Helper()
	known := map[string]bool{}
	ents, _ := os.ReadDir(synced)
	for _, e := range ents {
		b, _ := os.ReadFile(filepath.Join(synced, e.Name()))
		known[sumHex(b)] = true
	}
	ents, _ = os.ReadDir(dir)
	for _, e := range ents {
		p := filepath.Join(dir, e.Name())
		if b, _ := os.ReadFile(p); !known[sumHex(b)] {
			if err := os.Truncate(p, 0); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// A full flash: the engine goes first, then the agent runs from RAM and the
// packed one stays in place, whole, for the next start.
func TestPackedScriptOnAFullFlash(t *testing.T) {
	t.Parallel()
	for fails := 1; fails <= 3; fails++ {
		for _, step := range []string{"gzip", "chmod", "sync", "mv"} {
			r := newPackedShell(t, "/bin/sh")
			r.stub(t, fmt.Sprintf(`if [ $tool = %s ] && [ $(grep -c %s %s) -le %d ]; then
  [ $tool = gzip ] && "$real" "$@" | head -c 400000
  echo "No space left on device" >&2; exit 1
fi
exec "$real" "$@"`, step, step, r.calls, fails))
			what := fmt.Sprintf("%s fails %d times", step, fails)
			err := r.start(t, []string{"PATH=" + r.stubs + ":" + os.Getenv("PATH")}, "--x").Wait()
			_, engineErr := os.Stat(filepath.Join(r.bin, "go-librespot"))
			// The first sync only commits a deletion, so one that fails once is no
			// failed attempt.
			dropped := step != "sync" || fails > 1
			if dropped && engineErr == nil {
				t.Errorf("%s: the engine still holds its room", what)
			}
			for _, f := range []string{"engine-dropped-for-update", "setup.log"} {
				if fi, err := os.Stat(filepath.Join(r.dir, "nv", f)); dropped && (err != nil || fi.Size() == 0) {
					t.Errorf("%s: %s does not say so", what, f)
				}
			}
			on, _ := os.ReadFile(r.dst)
			ran := r.runs()
			if step == "sync" {
				// Also called outside put, so the count is not the attempt.
				if len(ran) != 1 && err == nil {
					t.Errorf("%s: nothing runs", what)
				}
			} else if fails == 1 && (len(ran) != 1 || !bytes.Equal(on, r.body)) {
				t.Errorf("%s: the second try must install the agent, ran %q", what, ran)
			} else if fails == 2 && (len(ran) != 1 || !strings.Contains(ran[0], "|"+filepath.Join(r.ram, "p", "streborn-armv7l")+"|--x|") || !bytes.Equal(on, r.file)) {
				t.Errorf("%s: want the agent from RAM and the packed one in place, ran %q", what, ran)
			} else if fails == 3 && (err == nil || !bytes.Equal(on, r.file)) {
				t.Errorf("%s: want an error and the packed one in place, got %v", what, err)
			}
			r.assertStarts(t, what+", next start")
			if ents, _ := os.ReadDir(r.ram); len(ents) != 0 && fails < 3 && step != "sync" && fails != 2 {
				t.Errorf("%s: RAM copy left behind", what)
			}
		}
	}
}

// Read-only flash: the agent runs from RAM.
func TestPackedScriptOnReadOnlyFlash(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root writes anywhere")
	}
	r := newPackedShell(t, "/bin/sh")
	if err := os.Chmod(r.bin, 0o555); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(r.bin, 0o755) }()
	if err := r.start(t, nil).Wait(); err != nil || len(r.runs()) != 1 {
		t.Fatalf("%v, ran %q", err, r.runs())
	}
	if on, _ := os.ReadFile(r.dst); !bytes.Equal(on, r.file) {
		t.Error("the packed agent must stay")
	}
}

// run.sh's boot watchdog starts a second agent when the first takes long. It
// must wait, and take over when the first one ends.
func TestPackedScriptStartedTwice(t *testing.T) {
	eachShell(t, func(t *testing.T, shell string) {
		r := newPackedShell(t, shell)
		stay := []string{"STAY=1"}
		a := r.start(t, stay)
		time.Sleep(20 * time.Millisecond)
		// The second is started from the packed file as well, whatever a has done.
		second := filepath.Join(r.bin, "second")
		mustWrite(t, second, r.file, 0o755)
		saved := r.dst
		r.dst = second
		b := r.start(t, stay)
		r.dst = saved
		defer func() { _ = syscall.Kill(-b.Process.Pid, syscall.SIGKILL); _ = b.Wait() }()
		waitRuns := func(n int) []string {
			for range 100 {
				if got := r.runs(); len(got) >= n {
					return got
				}
				time.Sleep(100 * time.Millisecond)
			}
			return r.runs()
		}
		if got := waitRuns(1); len(got) != 1 || !strings.HasPrefix(got[0], fmt.Sprintf("%d|", a.Process.Pid)) {
			t.Fatalf("want the first one running, got %q", got)
		}
		time.Sleep(2500 * time.Millisecond)
		if got := r.runs(); len(got) != 1 {
			t.Fatalf("two agents run: %q", got)
		}
		if syscall.Kill(b.Process.Pid, 0) != nil {
			t.Fatal("the second must stay, it is the PID run.sh watches")
		}
		_ = a.Process.Kill()
		_ = a.Wait()
		if got := waitRuns(2); len(got) != 2 || !strings.HasPrefix(got[1], fmt.Sprintf("%d|", b.Process.Pid)) {
			t.Fatalf("the second must take over, got %q", got)
		}
	})
}

// The same for the agent's half: the flash as it is at the engine drop, with
// half a file written, with all of it written, and after the rename. Whatever
// is at the agent's path must start.
func TestPackedUpdatePowerCutWhileTheAgentWrites(t *testing.T) {
	t.Parallel()
	body, err := testAgent()
	if err != nil {
		t.Fatal(err)
	}
	for _, avail := range []int64{tightAvail, roomyAvail} {
		r := newPackedRig(t, avail, true)
		r.fx.packedRuns = packedRuns // the host's own tools, as on a speaker
		r.body, r.old = body, append(append([]byte(nil), body...), 0)
		r.gz, r.p = gzPack(t, body)
		mustWrite(t, r.dst, r.old, 0o755)
		snaps, names := t.TempDir(), []string{}
		snap := func(name string) {
			names = append(names, name)
			copyTree(t, filepath.Dir(r.dst), filepath.Join(snaps, name))
		}
		drop := r.s.spotifyStop
		r.s.spotifyStop = func() bool { snap("engine drop"); return drop() }
		half := func(tmp string) {
			all, _ := os.ReadFile(tmp)
			mustWrite(t, tmp, all[:len(all)/2], 0o755)
			snap("half written")
			mustWrite(t, tmp, all, 0o755)
			snap("written")
		}
		r.fx.stageToNAND = func(stage string, out *os.File, buf []byte) error {
			err := copyStageToNAND(stage, out, buf)
			half(out.Name())
			return err
		}
		r.fx.unpackToNAND = func(stage string, out *os.File, p *packedAgent, buf []byte) error {
			err := unpackToNAND(stage, out, p, buf)
			half(out.Name())
			return err
		}
		got, err := r.receive(bytes.NewReader(r.gz))
		if err != nil {
			t.Fatal(err)
		}
		r.s.ota.releaseRAMFirstStage(got.ramFirstStage)
		snap("renamed")
		if len(names) != 4 {
			t.Fatalf("snapshots: %v", names)
		}
		for _, name := range names {
			dst := filepath.Join(snaps, name, filepath.Base(r.dst))
			ran := filepath.Join(t.TempDir(), "ran")
			cmd := exec.Command(dst, "--x")
			cmd.Env = append(os.Environ(), "RAN="+ran)
			if err := cmd.Run(); err != nil {
				t.Errorf("avail %d, %s: dst does not start: %v", avail, name, err)
			}
			if b, _ := os.ReadFile(ran); !strings.Contains(string(b), "|--x|") {
				t.Errorf("avail %d, %s: no agent ran", avail, name)
			}
			want := r.old
			if name == "renamed" {
				want = r.body
			}
			if on, _ := os.ReadFile(dst); !bytes.Equal(on, want) {
				t.Errorf("avail %d, %s: another agent than expected is in place", avail, name)
			}
		}
	}
}

// inNamespace is the command prefix for a mount namespace of its own: as a
// plain user, or with sudo where that is closed (the CI runners).
func inNamespace(t *testing.T) []string {
	t.Helper()
	for _, c := range [][]string{{"unshare", "-rm"}, {"sudo", "-n", "unshare", "-m"}} {
		if exec.Command(c[0], append(c[1:len(c):len(c)], "true")...).Run() == nil {
			return c
		}
	}
	if os.Getenv("CI") != "" {
		t.Fatal("no mount namespace: CI must run this test")
	}
	t.Skip("no mount namespaces here")
	return nil
}

// A volume that is really full, not a stub: a small tmpfs. The notes about the
// dropped engine must fit once the half-written agent is gone, and the app
// needs the marker to send the engine again.
func TestPackedScriptOnAVolumeThatIsFull(t *testing.T) {
	t.Parallel()
	ns := inNamespace(t)
	r := newPackedShell(t, "/bin/sh")
	nv := filepath.Dir(r.bin)
	// Room for the packed agent and most of the unpacked one; the rest has to
	// come from the engine.
	size := len(r.file) + len(r.body) + 256<<10
	script := fmt.Sprintf(`set -e
cp -a %[1]s %[2]s/keep
trap 'rm -rf %[2]s/keep' EXIT
mount -t tmpfs -o size=%[3]d tmpfs %[1]s
cp -a %[2]s/keep/. %[1]s/
dd if=/dev/zero of=%[1]s/bin/go-librespot bs=1024 count=600 2>/dev/null
%[4]s str-unpack
sha256sum < %[4]s
[ ! -e %[1]s/bin/go-librespot ]
[ -s %[1]s/engine-dropped-for-update ]
[ -s %[1]s/setup.log ]
`, nv, r.dir, size, r.dst)
	out, err := exec.Command(ns[0], append(ns[1:len(ns):len(ns)], "sh", "-c", script)...).CombinedOutput()
	if err != nil || !strings.Contains(string(out), sumHex(r.body)) {
		t.Errorf("%v\n%s", err, out)
	}
}

// The whole update on size-limited volumes, run by TestPackedOnATightVolume in
// a mount namespace.
func TestPackedOnATightVolume(t *testing.T) {
	t.Parallel()
	if os.Getenv("STR_TIGHT_VOLUME") != "" {
		t.Skip("this is the inner run")
	}
	ns := inNamespace(t)
	body, err := testAgent()
	if err != nil {
		t.Fatal(err)
	}
	agent := filepath.Join(t.TempDir(), "agent")
	mustWrite(t, agent, body, 0o755)
	args := append(ns[1:len(ns):len(ns)], "env", "STR_TIGHT_VOLUME="+agent, os.Args[0], "-test.run=^TestTightVolumeInner$", "-test.v")
	out, err := exec.Command(ns[0], args...).CombinedOutput()
	if err != nil || bytes.Count(out, []byte("--- PASS: TestTightVolumeInner/")) != 2 {
		t.Errorf("%v\n%s", err, out)
	}
}

func TestTightVolumeInner(t *testing.T) {
	agent := os.Getenv("STR_TIGHT_VOLUME")
	if agent == "" {
		t.Skip("started by TestPackedOnATightVolume")
	}
	body, err := os.ReadFile(agent)
	if err != nil {
		t.Fatal(err)
	}
	starts := func(t *testing.T, r *packedRig) {
		t.Helper()
		if on, _ := os.ReadFile(r.dst); !bytes.Equal(on, body) {
			t.Fatalf("the new agent is not in place (packed: %v)", isPackedFile(r.dst))
		}
		ran := filepath.Join(t.TempDir(), "ran")
		cmd := exec.Command(r.dst, "--x")
		cmd.Env = append(os.Environ(), "RAN="+ran)
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(ran); !strings.Contains(string(b), "|"+r.dst+"|--x|") {
			t.Errorf("want the agent running from the flash, got %s", b)
		}
	}
	newRig := func(t *testing.T, spare int) *packedRig {
		r := newPackedRig(t, 0, true)
		r.body, r.old = body, append(append([]byte(nil), body...), 0)
		r.gz, r.p = gzPack(t, body)
		size := len(r.old) + len(r.gz) + packedHeaderSize + spare
		dir := filepath.Dir(r.dst)
		if err := syscall.Mount("tmpfs", dir, "tmpfs", 0, fmt.Sprintf("size=%d", size)); err != nil {
			t.Fatal(err)
		}
		// Something can still hold the volume when the test ends (the sleep of
		// the script's sync loop, a second long), as this handle does for sure.
		held, err := os.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = held.Close() })
		t.Cleanup(func() {
			if err := syscall.Unmount(dir, syscall.MNT_DETACH); err != nil {
				t.Error(err)
			}
		})
		mustWrite(t, r.dst, r.old, 0o755)
		r.fx.packedRuns = packedRuns
		r.fx.nandAvail = diskFree
		r.fx.nandHasRoom = func(string, int64) bool { return false }
		return r
	}

	// One agent fits next to the packed one: installed, then unpacked by the
	// hand-over.
	t.Run("packed fits", func(t *testing.T) {
		r := newRig(t, 128<<10)
		got, err := r.receive(bytes.NewReader(r.gz))
		if err != nil || got.ramStaged || !isPackedFile(r.dst) {
			t.Fatalf("got %+v, %v", got, err)
		}
		script := strings.ReplaceAll(unpackThenReboot(r.dst), "reboot", "echo rebooted")
		if out, err := exec.Command("sh", "-c", script).CombinedOutput(); err != nil || string(out) != "rebooted\n" {
			t.Fatalf("%v %s", err, out)
		}
		starts(t, r)
	})

	// Neither fits. A packed file in the tier-3 swap would never unpack here
	// and run from RAM for good, deleting the engine at every start. So it is
	// refused, and the plain binary that follows takes the swap.
	t.Run("nothing fits", func(t *testing.T) {
		r := newRig(t, -128<<10)
		got, err := r.receive(bytes.NewReader(r.gz))
		if !errors.Is(err, errInsufficientNAND) || nandWriteHTTPStatus(err) != 507 || got.ramStaged {
			t.Fatalf("want a 507, got %+v, %v", got, err)
		}
		r.assertDst(t, r.old)
		assertNoRAMFirstStages(t, r.stageDir)
		assertGone(t, "the swap stage", r.stage)

		got, err = r.s.receiveAgent(r.dst, bytes.NewReader(body), int64(len(body)), 30<<20, nil)
		if err != nil || !got.ramStaged {
			t.Fatalf("the plain binary must take the swap, got %+v, %v", got, err)
		}
		d := t.TempDir()
		p := &r.fx.paths
		p.swapFailMarker, p.agentPIDFile, p.agentHandOverMarker = filepath.Join(d, "fail"), filepath.Join(d, "pid"), filepath.Join(d, "ho")
		p.agentLogPath, p.agentSetupLogPath, p.agentCrashLogPath = filepath.Join(d, "log"), filepath.Join(d, "setup"), filepath.Join(d, "crash")
		r.fx.wlanMode = func() string { return "wpa" }
		r.s.logger = discardLogger()
		script := ""
		r.fx.startDetached = func(s string) (int, error) { script = s; return 77, nil }
		if _, _, err := r.s.armRAMStagedSwap(r.dst, got.size, got.sum); err != nil {
			t.Fatal(err)
		}
		// Not this process, and no reboot of this machine.
		script = strings.ReplaceAll(script, fmt.Sprint(os.Getpid()), fmt.Sprint(noSuchPID))
		if err := os.Mkdir(filepath.Join(d, "bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		mustWrite(t, filepath.Join(d, "bin", "reboot"), []byte("#!/bin/sh\necho rebooted\n"), 0o755)
		mustWrite(t, filepath.Join(d, "bin", "killall"), []byte("#!/bin/sh\n"), 0o755)
		cmd := exec.Command("sh", "-c", script)
		cmd.Env = append(os.Environ(), "PATH="+filepath.Join(d, "bin")+":"+os.Getenv("PATH"))
		if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "rebooted") {
			t.Fatalf("%v %s", err, out)
		}
		starts(t, r)
	})
}

// A power cut must not find the rename or the freed blocks of the old agent
// still waiting in memory: both are synced at once.
func TestPackedScriptSyncsEveryChange(t *testing.T) {
	t.Parallel()
	r := newPackedShell(t, "/bin/sh")
	r.stub(t, `exec "$real" "$@"`)
	if err := r.start(t, []string{"PATH=" + r.stubs + ":" + os.Getenv("PATH")}).Wait(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(r.calls)
	var tools []string
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		tools = append(tools, strings.Fields(l)[0])
	}
	got := strings.Join(tools, " ")
	if !strings.HasSuffix(got, "chmod sync sha256sum mv sync") || !strings.Contains(got, "rm sync dd gzip") && !strings.Contains(got, "rm sync gzip dd") {
		t.Errorf("calls: %s", got)
	}
}

// While a second copy waits, another update can have replaced its file. That
// one is started as it is; the engine stays.
func TestPackedScriptWaitsForAnotherUpdate(t *testing.T) {
	eachShell(t, func(t *testing.T, shell string) {
		for _, mode := range []string{"plain", "packed"} {
			r := newPackedShell(t, shell)
			first := startAgent(t, r.body)
			mustWrite(t, filepath.Join(r.dir, "lock", "pid"), []byte(fmt.Sprintln(first.Process.Pid)), 0o644)
			second := r.start(t, nil, "--x")
			time.Sleep(300 * time.Millisecond)
			next := r.body
			if mode == "packed" {
				// The same agent packed under another hash: a comment in its ELF.
				other := append(append([]byte(nil), r.body...), "another build"...)
				gz, _ := gzPack(t, other)
				next = append(bytes.Replace(r.file[:packedHeaderSize:packedHeaderSize], []byte(sumHex(r.body)), []byte(sumHex(other)), 1), gz...)
				r.body = other
			}
			mustWrite(t, r.dst+".up", next, 0o755)
			if err := os.Rename(r.dst+".up", r.dst); err != nil {
				t.Fatal(err)
			}
			endAgent(first)
			if err := second.Wait(); err != nil || len(r.runs()) != 1 {
				t.Errorf("%s: %v, ran %q", mode, err, r.runs())
			}
			if on, _ := os.ReadFile(r.dst); !bytes.Equal(on, r.body) {
				t.Errorf("%s: the other update is not in place", mode)
			}
			if _, err := os.Stat(filepath.Join(r.bin, "go-librespot")); err != nil {
				t.Errorf("%s: the engine was deleted", mode)
			}
		}
	})
}

// A second upload can put a plain agent there while the helper waits. The
// helper must not start it.
func TestUnpackHelperLeavesAPlainAgentAlone(t *testing.T) {
	t.Parallel()
	r := newPackedShell(t, "/bin/sh")
	mustWrite(t, r.dst, r.body, 0o755)
	cmd := exec.Command("sh", "-c", strings.ReplaceAll(unpackThenReboot(r.dst), "reboot", "echo rebooted"))
	cmd.Env = r.env
	if out, err := cmd.CombinedOutput(); err != nil || string(out) != "rebooted\n" || len(r.runs()) != 0 {
		t.Errorf("%v %q, ran %q", err, out, r.runs())
	}
}

// startAgent runs an agent of its own path, as an earlier copy of the script
// that has become the agent.
func startAgent(t *testing.T, body []byte) *exec.Cmd {
	t.Helper()
	p := filepath.Join(t.TempDir(), "streborn-armv7l")
	mustWrite(t, p, body, 0o755)
	for tries := 0; ; tries++ {
		cmd := exec.Command(p)
		cmd.Env = append(os.Environ(), "RAN=/dev/null", "STAY=1")
		err := cmd.Start()
		if errors.Is(err, syscall.ETXTBSY) && tries < 50 {
			time.Sleep(20 * time.Millisecond)
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { endAgent(cmd) })
		return cmd
	}
}

func endAgent(cmd *exec.Cmd) {
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
}

// eventually waits until ok, 20 s at most.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 400 {
		if ok() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%s: not after 20 s", what)
}

func openFiles(pid int) string {
	d := fmt.Sprintf("/proc/%d/fd", pid)
	ents, _ := os.ReadDir(d)
	var s []string
	for _, e := range ents {
		l, _ := os.Readlink(filepath.Join(d, e.Name()))
		s = append(s, l)
	}
	return strings.Join(s, " ")
}

// The later copies can wait as long as the speaker runs. They must not hold the
// packed file, 8 MB of a small flash. Whoever stops the agent by its name must
// find them. And one takes over when the running one ends, not two.
func TestPackedScriptWaitsWithoutThePackedFile(t *testing.T) {
	eachShell(t, func(t *testing.T, shell string) {
		r := newPackedShell(t, shell)
		a := startAgent(t, r.body)
		mustWrite(t, filepath.Join(r.dir, "lock", "pid"), []byte(fmt.Sprintln(a.Process.Pid)), 0o644)
		stay := []string{"STAY=1"}
		waiting := func(c *exec.Cmd) func() bool {
			return func() bool {
				b, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", c.Process.Pid))
				return bytes.Contains(b, []byte("str-wait"))
			}
		}
		start := func() *exec.Cmd {
			c := r.start(t, stay, "--x", "it's")
			t.Cleanup(func() { _ = syscall.Kill(-c.Process.Pid, syscall.SIGKILL); _ = c.Wait() })
			eventually(t, "a copy that waits in RAM", waiting(c))
			return c
		}
		b := start()
		c := start()
		for _, w := range []*exec.Cmd{b, c} {
			if open := openFiles(w.Process.Pid); strings.Contains(open, r.bin) {
				t.Errorf("a waiting copy holds the packed file: %s", open)
			}
			if comm, _ := os.ReadFile(fmt.Sprintf("/proc/%d/comm", w.Process.Pid)); string(comm) != "streborn-armv7l\n" {
				t.Errorf("killall and pidof look for streborn-armv7l, the waiting copy is %q", comm)
			}
		}
		endAgent(a)
		eventually(t, "the second takes over", func() bool { return len(r.runs()) == 1 })
		time.Sleep(6 * time.Second) // longer than one round of the wait
		if got := r.runs(); len(got) != 1 || !strings.HasPrefix(got[0], fmt.Sprintf("%d|%s|--x_it's|", b.Process.Pid, r.dst)) {
			t.Fatalf("want the second alone, with its PID and flags, got %q", got)
		}
		if on, _ := os.ReadFile(r.dst); !bytes.Equal(on, r.body) || !waiting(c)() {
			t.Error("the second must unpack, the third must go on waiting")
		}
		endAgent(b)
		eventually(t, "the third takes over", func() bool { return len(r.runs()) == 2 })
		if ents, _ := os.ReadDir(filepath.Join(r.dir, "w")); len(ents) != 0 {
			t.Errorf("left in RAM: %v", ents)
		}
	})
}

// The helper's str-unpack is followed by the reboot. When another copy was
// first and has become the agent, there is nothing left to wait for: that
// agent runs until the reboot.
func TestPackedUnpackEndsWhenAnotherCopyWasFirst(t *testing.T) {
	eachShell(t, func(t *testing.T, shell string) {
		for _, plainOnly := range []bool{false, true} { // an older agent does not know str-unpack and would start
			r := newPackedShell(t, shell)
			a := startAgent(t, r.body)
			mustWrite(t, filepath.Join(r.dir, "lock", "pid"), []byte(fmt.Sprintln(a.Process.Pid)), 0o644)
			b := r.start(t, nil, "str-unpack")
			time.Sleep(300 * time.Millisecond)
			mustWrite(t, r.dst+".up", r.body, 0o755)
			if err := os.Rename(r.dst+".up", r.dst); err != nil {
				t.Fatal(err)
			}
			if plainOnly {
				endAgent(a)
			}
			ended := make(chan struct{})
			go func() { _ = b.Wait(); close(ended) }()
			select {
			case <-ended:
			case <-time.After(15 * time.Second):
				_ = syscall.Kill(-b.Process.Pid, syscall.SIGKILL)
				<-ended
				t.Error("str-unpack goes on waiting, the reboot never comes")
			}
			if len(r.runs()) != 0 {
				t.Errorf("str-unpack started an agent: %q", r.runs())
			}
		}
	})
}

// The first copy found no room and runs the agent from RAM: the packed file
// stays as it is, so only the time ends the wait.
func TestPackedUnpackDoesNotWaitForever(t *testing.T) {
	t.Parallel()
	r := newPackedShell(t, "/bin/sh")
	a := startAgent(t, r.body)
	mustWrite(t, filepath.Join(r.dir, "lock", "pid"), []byte(fmt.Sprintln(a.Process.Pid)), 0o644)
	slept := filepath.Join(r.dir, "slept")
	mustWrite(t, filepath.Join(r.stubs, "sleep"), []byte("#!/bin/sh\necho $1 >> "+slept+"\n"), 0o755)
	b := r.start(t, []string{"PATH=" + r.stubs + ":" + os.Getenv("PATH")}, "str-unpack")
	ended := make(chan struct{})
	go func() { _ = b.Wait(); close(ended) }()
	select {
	case <-ended:
	case <-time.After(20 * time.Second):
		_ = syscall.Kill(-b.Process.Pid, syscall.SIGKILL)
		<-ended
		t.Fatal("str-unpack waits forever")
	}
	if n, _ := os.ReadFile(slept); string(n) != strings.Repeat("5\n", 24) {
		t.Errorf("want two minutes of waiting, slept %q", n)
	}
	if on, _ := os.ReadFile(r.dst); !bytes.Equal(on, r.file) || len(r.runs()) != 0 {
		t.Error("the packed agent must stay for the next start")
	}
}

// A speaker whose shell does not get out of the script's wait must fail
// str-check: BusyBox 1.19.0 loops forever in "while a && b". A grep that finds
// the agent everywhere stands in for it.
func TestPackedCheckGoesThroughTheWait(t *testing.T) {
	t.Parallel()
	r := newPackedShell(t, "/bin/sh")
	mustWrite(t, filepath.Join(r.stubs, "grep"), []byte("#!/bin/sh\nexit 0\n"), 0o755)
	b := r.start(t, []string{"PATH=" + r.stubs + ":" + os.Getenv("PATH")}, "str-check")
	ended := make(chan error, 1)
	go func() { ended <- b.Wait() }()
	select {
	case err := <-ended:
		t.Errorf("str-check ended with %v and never saw the wait", err)
	case <-time.After(4 * time.Second):
		_ = syscall.Kill(-b.Process.Pid, syscall.SIGKILL)
		<-ended
	}
	for _, l := range strings.Split(string(packedHeader(strings.Repeat("a", 64))), "\n") {
		if f := strings.Fields(l); len(f) > 0 && f[0] == "while" && strings.Contains(l[:strings.Index(l+"; do", "; do")], "&&") {
			t.Errorf("BusyBox 1.19.0 never leaves this loop: %s", l)
		}
	}
}
