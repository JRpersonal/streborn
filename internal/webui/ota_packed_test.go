package webui

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// gzPack packs body the way the apps do and describes it.
func gzPack(t *testing.T, body []byte) ([]byte, packedAgent) {
	t.Helper()
	var b bytes.Buffer
	zw, err := gzip.NewWriterLevel(&b, gzip.BestCompression)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = zw.Write(body)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	gz := b.Bytes()
	return gz, packedAgent{gzSum: sumHex(gz), sum: sumHex(body), gzSize: int64(len(gz)), size: int64(len(body))}
}

// wantPackedFile is what the speaker installs when it installs the packed file.
func wantPackedFile(gz []byte, p packedAgent) []byte {
	return append(packedHeader(p.sum), gz...)
}

func TestUnpackerAcceptsOnlyTheAnnouncedAgent(t *testing.T) {
	t.Parallel()
	body := patternBytes(300 << 10)
	gz, p := gzPack(t, body)
	got, err := io.ReadAll(newUnpacker(bytes.NewReader(gz), &p))
	if err != nil || !bytes.Equal(got, body) {
		t.Fatalf("a good upload must unpack: %d bytes, %v", len(got), err)
	}

	mod := func(f func(gz []byte, p packedAgent) ([]byte, packedAgent)) ([]byte, packedAgent) {
		return f(append([]byte(nil), gz...), p)
	}
	bomb, bp := gzPack(t, make([]byte, 40<<20))
	bp.size = 1 << 20
	second, _ := gzPack(t, []byte("second member"))
	cases := map[string]func() ([]byte, packedAgent){
		"bomb": func() ([]byte, packedAgent) { return bomb, bp },
		"truncated": func() ([]byte, packedAgent) {
			return mod(func(g []byte, p packedAgent) ([]byte, packedAgent) { return g[:len(g)/2], p })
		},
		"trailer cut off": func() ([]byte, packedAgent) {
			return mod(func(g []byte, p packedAgent) ([]byte, packedAgent) { return g[:len(g)-1], p })
		},
		"trailing data": func() ([]byte, packedAgent) {
			return mod(func(g []byte, p packedAgent) ([]byte, packedAgent) { return append(g, 'x'), p })
		},
		"second gzip member": func() ([]byte, packedAgent) {
			return mod(func(g []byte, p packedAgent) ([]byte, packedAgent) {
				g = append(g, second...)
				p.gzSum, p.gzSize = sumHex(g), int64(len(g))
				return g, p
			})
		},
		"flipped bit": func() ([]byte, packedAgent) {
			return mod(func(g []byte, p packedAgent) ([]byte, packedAgent) { g[len(g)/2] ^= 4; return g, p })
		},
		"other packed hash": func() ([]byte, packedAgent) {
			return mod(func(g []byte, p packedAgent) ([]byte, packedAgent) { p.gzSum = p.sum; return g, p })
		},
		"other agent hash": func() ([]byte, packedAgent) {
			return mod(func(g []byte, p packedAgent) ([]byte, packedAgent) { p.sum = p.gzSum; return g, p })
		},
		"shorter than announced": func() ([]byte, packedAgent) {
			return mod(func(g []byte, p packedAgent) ([]byte, packedAgent) { p.size++; return g, p })
		},
		"not gzip": func() ([]byte, packedAgent) {
			return body, p
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			g, p := c()
			n, err := io.Copy(io.Discard, newUnpacker(bytes.NewReader(g), &p))
			if err == nil {
				t.Fatal("must be refused")
			}
			if n > p.size {
				t.Errorf("yielded %d bytes, announced %d", n, p.size)
			}
		})
	}
}

func TestPackedFromRequest(t *testing.T) {
	t.Parallel()
	req := func(gz, elf, size string, n int64) *http.Request {
		r := &http.Request{Header: http.Header{}, ContentLength: n}
		for k, v := range map[string]string{packedShaHeader: gz, packedElfSha: elf, packedElfSize: size} {
			if v != "" {
				r.Header.Set(k, v)
			}
		}
		return r
	}
	h := strings.Repeat("ab", 32)
	// The app spells these out (desktop-app/otapacked.go).
	if packedShaHeader != "X-STR-Packed-Sha256" || packedElfSha != "X-STR-Agent-Sha256" || packedElfSize != "X-STR-Agent-Size" {
		t.Error("the header names are a contract with every app version")
	}
	if p, ok := packedFromRequest(req("", "", "", 5)); p != nil || !ok {
		t.Error("an upload without the headers is a plain one")
	}
	if p, ok := packedFromRequest(req(h, h, "20000", 9000)); !ok || p.size != 20000 || p.gzSize != 9000 {
		t.Errorf("good headers refused: %+v %v", p, ok)
	}
	for name, r := range map[string]*http.Request{
		"script in the hash": req(h, "$(reboot)", "20000", 9000),
		"quote after a hash": req(h, h+"'", "20000", 9000),
		"no agent hash":      req(h, "", "20000", 9000),
		"no size":            req(h, h, "", 9000),
		"negative size":      req(h, h, "-5", 9000),
		"huge size":          req(h, h, "99000000", 9000),
		"unknown length":     req(h, h, "20000", -1),
	} {
		if _, ok := packedFromRequest(r); ok {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestPackedHeaderFitsItsBlock(t *testing.T) {
	t.Parallel()
	h := packedHeader(strings.Repeat("a", 64))
	if len(h) != packedHeaderSize || !bytes.HasPrefix(h, []byte(packedMagic)) {
		t.Fatalf("header is %d bytes", len(h))
	}
	if !bytes.HasSuffix(bytes.TrimRight(h, "\n"), []byte("\nexit")) {
		t.Error("the script must end before the gzip data starts")
	}
}

// packedRig is the tight speaker of ramFirstRig with an old agent in place,
// taking a packed upload. avail is what statfs says once the engine is gone.
type packedRig struct {
	*ramFirstRig
	old, body, gz []byte
	p             packedAgent
}

func newPackedRig(t *testing.T, avail int64, runs bool) *packedRig {
	t.Helper()
	r := &packedRig{ramFirstRig: newRAMFirstRig(t, 60<<20, 60<<10), old: []byte("the old agent"), body: patternBytes(2 << 20)}
	r.gz, r.p = gzPack(t, r.body)
	mustWrite(t, r.dst, r.old, 0o755)
	r.fx.nandAvail = func(string) (int64, int64, bool) { return 27 << 20, avail, true }
	r.fx.packedRuns = func(string) bool { return runs }
	return r
}

func (r *packedRig) receive(src io.Reader) (receivedAgent, error) {
	return r.s.receiveAgent(r.dst, src, r.p.size, 30<<20, &r.p)
}

func (r *packedRig) assertDst(t *testing.T, want []byte) {
	t.Helper()
	if on, _ := os.ReadFile(r.dst); !bytes.Equal(on, want) {
		t.Errorf("dst holds %d other bytes than expected", len(on))
	}
}

const roomyAvail, tightAvail = 20 << 20, 3 << 20

// Where the flash is tight the packed file goes in, elsewhere the agent itself.
// Without working tools on the speaker it is always the agent itself.
func TestPackedInstallsWhatTheFlashHasRoomFor(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name         string
		avail        int64
		runs, packed bool
	}{{"tight", tightAvail, true, true}, {"roomy", roomyAvail, true, false}, {"no tools", tightAvail, false, false}} {
		t.Run(c.name, func(t *testing.T) {
			r := newPackedRig(t, c.avail, c.runs)
			got, err := r.receive(bytes.NewReader(r.gz))
			if err != nil || got.ramStaged {
				t.Fatalf("got %+v, %v", got, err)
			}
			want := r.body
			if c.packed {
				want = wantPackedFile(r.gz, r.p)
			}
			r.assertDst(t, want)
			if got.sum != sumHex(want) {
				t.Error("the result carries the wrong hashes")
			}
			if isPackedFile(r.dst) != c.packed {
				t.Error("isPackedFile is wrong about dst")
			}
			if r.stageAtDrop != int64(len(r.gz))+packedHeaderSize {
				t.Errorf("engine dropped with %d bytes staged, want all of them", r.stageAtDrop)
			}
			if fi, _ := os.Stat(r.dst); fi.Mode().Perm()&0o100 == 0 && filepath.Separator == '/' {
				t.Error("dst is not executable")
			}
			r.s.ota.releaseRAMFirstStage(got.ramFirstStage)
			assertNoRAMFirstStages(t, r.stageDir)
		})
	}
}

// A broken or wrong transfer costs nothing: engine and old agent stay.
func TestPackedBadTransferTouchesNothing(t *testing.T) {
	t.Parallel()
	for name, src := range map[string]func(r *packedRig) io.Reader{
		"link lost": func(r *packedRig) io.Reader {
			return &failingReader{r: bytes.NewReader(r.gz), left: len(r.gz) / 2}
		},
		"ends early":    func(r *packedRig) io.Reader { return bytes.NewReader(r.gz[:len(r.gz)/2]) },
		"trailing data": func(r *packedRig) io.Reader { return bytes.NewReader(append(r.gz[:len(r.gz):len(r.gz)], 'x')) },
		"wrong hash": func(r *packedRig) io.Reader {
			r.p.sum = r.p.gzSum
			return bytes.NewReader(r.gz)
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newPackedRig(t, tightAvail, true)
			_, err := r.receive(src(r))
			var rerr uploadReadError
			if !errors.As(err, &rerr) {
				t.Fatalf("want a read error, got %v", err)
			}
			if r.drops != 0 {
				t.Error("the engine was dropped")
			}
			r.assertDst(t, r.old)
			assertNoRAMFirstStages(t, r.stageDir)
			assertGone(t, "dst.new", r.dst+".new")
		})
	}
}

// Without the RAM for the packed file, or with room on the flash, the upload is
// unpacked as it arrives.
func TestPackedWithoutStageTakesThePlainRoute(t *testing.T) {
	t.Parallel()
	for name, set := range map[string]func(*packedRig){
		"no RAM": func(r *packedRig) { r.fx.memAvailableKB = func() int64 { return 1024 } },
		"room":   func(r *packedRig) { r.fx.nandHasRoom = func(string, int64) bool { return true } },
	} {
		t.Run(name, func(t *testing.T) {
			r := newPackedRig(t, roomyAvail, true)
			set(r)
			got, err := r.receive(bytes.NewReader(r.gz))
			if err != nil || got.sum != r.p.sum || got.ramFirstStage != "" {
				t.Fatalf("got %+v, %v", got, err)
			}
			r.assertDst(t, r.body)

			r = newPackedRig(t, roomyAvail, true)
			set(r)
			if _, err := r.receive(bytes.NewReader(append(r.gz[:len(r.gz):len(r.gz)], 'x'))); err == nil {
				t.Fatal("trailing data must be refused on this route too")
			}
			r.assertDst(t, r.old)
			assertGone(t, "dst.new", r.dst+".new")
		})
	}
}

// A flash that refuses one form gets the other; one that refuses both keeps
// the old agent, and the sender hears 507 and sends the plain binary: a packed
// file must never go to the swap. A damaged write never
// replaces the agent.
func TestPackedFlashFaults(t *testing.T) {
	t.Parallel()
	enospc := func(tmp string) error {
		_ = os.WriteFile(tmp, []byte("half"), 0o600)
		return &os.PathError{Op: "write", Path: tmp, Err: syscall.ENOSPC}
	}
	rofs := func(tmp string) error { return &os.PathError{Op: "open", Path: tmp, Err: syscall.EROFS} }
	damaged := func(tmp string) error { return os.WriteFile(tmp, []byte("erased pages"), 0o600) }
	for _, c := range []struct {
		name          string
		avail         int64
		runs          bool
		packed, elf   func(string) error
		wantPacked    bool
		wantELF, full bool
	}{
		{name: "packed refused", avail: tightAvail, runs: true, packed: enospc, wantELF: true},
		{name: "packed damaged", avail: tightAvail, runs: true, packed: damaged, wantELF: true},
		{name: "agent refused", avail: roomyAvail, runs: true, elf: enospc, wantPacked: true},
		{name: "agent damaged", avail: roomyAvail, runs: true, elf: damaged, wantPacked: true},
		{name: "both refused", avail: tightAvail, runs: true, packed: enospc, elf: enospc, full: true},
		{name: "refused, no tools", avail: tightAvail, elf: enospc, full: true},
		{name: "read-only", avail: tightAvail, runs: true, packed: rofs, elf: rofs},
		{name: "both damaged", avail: tightAvail, runs: true, packed: damaged, elf: damaged},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newPackedRig(t, c.avail, c.runs)
			dstAlways := func() {
				if on, _ := os.ReadFile(r.dst); !bytes.Equal(on, r.old) {
					t.Error("the old agent was touched before a new one was proven")
				}
			}
			r.fx.stageToNAND = func(stage string, out *os.File, buf []byte) error {
				dstAlways()
				if c.packed != nil {
					_ = out.Close()
					return c.packed(out.Name())
				}
				return copyStageToNAND(stage, out, buf)
			}
			r.fx.unpackToNAND = func(stage string, out *os.File, p *packedAgent, buf []byte) error {
				dstAlways()
				if c.elf != nil {
					_ = out.Close()
					return c.elf(out.Name())
				}
				return unpackToNAND(stage, out, p, buf)
			}
			got, err := r.receive(bytes.NewReader(r.gz))
			switch {
			case c.wantPacked:
				r.assertDst(t, wantPackedFile(r.gz, r.p))
			case c.wantELF:
				r.assertDst(t, r.body)
			default:
				r.assertDst(t, r.old)
			}
			if ok := c.wantPacked || c.wantELF; ok != (err == nil) {
				t.Errorf("err = %v", err)
			}
			if got.ramStaged || (nandWriteHTTPStatus(err) == http.StatusInsufficientStorage) != c.full {
				t.Errorf("ramStaged = %v, err = %v", got.ramStaged, err)
			}
			assertGone(t, "the swap stage", r.stage)
			r.s.ota.releaseRAMFirstStage(got.ramFirstStage)
			assertNoRAMFirstStages(t, r.stageDir)
			assertGone(t, "dst.new", r.dst+".new")
		})
	}
}

// Two uploads at once: both may end, dst is one whole file either way.
func TestPackedTwoUploadsAtOnce(t *testing.T) {
	t.Parallel()
	r := newPackedRig(t, tightAvail, true)
	r.s.spotifyStop = nil // the rig's counter is not made for two at once
	r.fx.nandHasRoom = func(string, int64) bool { return false }
	errs := make(chan error, 2)
	for range 2 {
		go func() {
			got, err := r.receive(bytes.NewReader(r.gz))
			r.s.ota.releaseRAMFirstStage(got.ramFirstStage)
			errs <- err
		}()
	}
	failed := 0
	for range 2 {
		if err := <-errs; err != nil {
			failed++
			t.Logf("one upload gave way: %v", err)
		}
	}
	if failed == 2 {
		t.Fatal("neither upload was installed")
	}
	on, _ := os.ReadFile(r.dst)
	if !bytes.Equal(on, wantPackedFile(r.gz, r.p)) && !bytes.Equal(on, r.body) {
		t.Fatal("dst is a mix")
	}
}

// A later upload takes dst.new after the first one's has been proven: what the
// later one has written so far must not become the agent.
func TestAnUploadThatTakesTheFileAfterTheProofIsNotInstalled(t *testing.T) {
	t.Parallel()
	for _, avail := range []int64{roomyAvail, tightAvail} {
		r := newPackedRig(t, avail, true)
		proofs := 0
		r.fx.verifyTemp = func(path, sum string) error {
			err := verifyBinaryOnFlash(path, sum)
			proofs++
			later, cerr := r.s.ota.takeTemp(path).create()
			if cerr != nil {
				t.Error(cerr)
				return err
			}
			_, _ = later.WriteString("the first bytes of the later one")
			_ = later.Close()
			return err
		}
		_, err := r.receive(bytes.NewReader(r.gz))
		if !errors.Is(err, errReceiveSuperseded) || proofs != 1 {
			t.Errorf("avail %d: err = %v after %d proofs, want errReceiveSuperseded", avail, err, proofs)
		}
		r.assertDst(t, r.old)
		assertNoRAMFirstStages(t, r.stageDir)
		if b, _ := os.ReadFile(r.dst + ".new"); string(b) != "the first bytes of the later one" {
			t.Errorf("avail %d: the later one's file holds %d other bytes", avail, len(b))
		}
	}
}

func TestPackedELFHeaderNeedsOnlyThePeek(t *testing.T) {
	t.Parallel()
	body := patternBytes(1 << 20)
	gz, p := gzPack(t, body)
	hdr := make([]byte, 40)
	if _, err := io.ReadFull(newUnpacker(bytes.NewReader(gz[:4096]), &p), hdr); err != nil || !bytes.Equal(hdr, body[:40]) {
		t.Fatal(err)
	}
	if n, _ := io.ReadFull(newUnpacker(strings.NewReader("no gzip"), &p), hdr); n != 0 {
		t.Fatal("no header in something else")
	}
}

// The stick gets the agent itself, also from a packed file.
func TestStickCopyOfAPackedAgentIsTheAgent(t *testing.T) {
	t.Parallel()
	d := t.TempDir()
	body := patternBytes(200 << 10)
	gz, p := gzPack(t, body)
	src := filepath.Join(d, "packed")
	mustWrite(t, src, wantPackedFile(gz, p), 0o755)
	if n, err := copyFileSynced(src, filepath.Join(d, "stick"), 0o755); err != nil || n != p.size {
		t.Fatalf("%d, %v", n, err)
	}
	if b, _ := os.ReadFile(filepath.Join(d, "stick")); !bytes.Equal(b, body) {
		t.Error("the stick got something else")
	}
}

// The hand-over of a packed agent unpacks it before the reboot; without a
// helper it is a plain reboot, and the boot unpacks.
func TestPackedHandOver(t *testing.T) {
	t.Parallel()
	for _, helperFails := range []bool{false, true} {
		r := newPackedRig(t, tightAvail, true)
		mustWrite(t, r.dst, wantPackedFile(r.gz, r.p), 0o755)
		script, reboots, exits := "", 0, 0
		r.s.logger = slog.New(slog.NewTextHandler(io.Discard, nil))
		r.fx.paths.agentPIDFile = filepath.Join(t.TempDir(), "agent.pid")
		r.fx.paths.agentHandOverMarker = filepath.Join(t.TempDir(), "handover")
		r.fx.wlanMode = func() string { return "wpa" }
		r.fx.agentAge = func() time.Duration { return time.Hour }
		r.fx.reboot = func() error { reboots++; return nil }
		r.fx.shutdown = func() { exits++ }
		r.s.spotifyStop = nil
		r.fx.startDetached = func(s string) (int, error) {
			script = s
			if helperFails {
				return 0, errors.New("no fork")
			}
			return 77, nil
		}
		h := r.s.finishAgentOTA(r.dst)
		if helperFails {
			if h != otaHandOverRebooting || reboots != 1 || exits != 0 {
				t.Errorf("without a helper: %v, %d reboots, %d exits", h, reboots, exits)
			}
			continue
		}
		if h != otaHandOverExiting || reboots != 0 || exits != 1 {
			t.Errorf("%v, %d reboots, %d exits", h, reboots, exits)
		}
		wait, unpack := strings.Index(script, "/proc/"+strconv.Itoa(os.Getpid())), strings.Index(script, "str-unpack\nsync\nreboot")
		if wait < 0 || unpack < wait {
			t.Errorf("the helper must wait for this agent before it unpacks:\n%s", script)
		}
	}
}
