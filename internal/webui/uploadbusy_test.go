package webui

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A transfer whose link died ends by itself, so its retry finds the stage free.
func TestAStalledUploadGivesUp(t *testing.T) {
	t.Parallel()
	got := make(chan error, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := &stallLimitedBody{r: r.Body, rc: http.NewResponseController(w), idle: 100 * time.Millisecond}
		defer body.release()
		_, err := io.Copy(io.Discard, body)
		got <- err
	}))
	defer srv.Close()
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := io.WriteString(conn, "POST / HTTP/1.1\r\nHost: x\r\nContent-Length: 1000\r\n\r\nabc"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-got:
		if err == nil {
			t.Error("a cut-off body was taken for a complete one")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the read never ended")
	}
}

// A slow but living transfer is not cut off, and the connection stays usable.
func TestASlowUploadIsNotCutOff(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := &stallLimitedBody{r: r.Body, rc: http.NewResponseController(w), idle: 400 * time.Millisecond}
		defer body.release()
		n, err := io.Copy(io.Discard, body)
		if err != nil || n != 8 {
			t.Errorf("read %d bytes, %v", n, err)
		}
		time.Sleep(500 * time.Millisecond) // the answer may take longer than the limit
		if r.Context().Err() != nil {
			t.Error("the deadline ended the request after its body was complete")
		}
	}))
	defer srv.Close()
	pr, pw := io.Pipe()
	go func() {
		for range 8 {
			time.Sleep(80 * time.Millisecond)
			_, _ = pw.Write([]byte("x"))
		}
		_ = pw.Close()
	}()
	resp, err := http.Post(srv.URL, "application/octet-stream", pr)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status %d", resp.StatusCode)
	}
}

// A stage another upload holds is not a full storage: the error says busy, and
// the answer built from it is the 503 the app waits on.
func TestABusyStageIsNotAFullStorage(t *testing.T) {
	t.Parallel()
	s := newDeferredRouteServer(t)
	s.logger = discardLogger()
	s.ota.claimSwapStage()
	body := patternBytes(64 << 10)
	_, err := s.spillToRAMStage("", 0, nil, bytes.NewReader(body), sha256.New(), make([]byte, 4<<10), int64(len(body)), 30<<20, errInsufficientNAND)
	if !errors.Is(err, errSwapStageBusy) {
		t.Fatalf("err = %v, want errSwapStageBusy in it", err)
	}
	ref := s.agentReceiveRefusal(err)
	if ref == nil || ref.Status != http.StatusServiceUnavailable {
		t.Fatalf("refusal = %+v, want 503", ref)
	}
	rec := httptest.NewRecorder()
	writeUploadRefusal(rec, ref)
	if !bytes.Contains(rec.Body.Bytes(), []byte(`"code":"`+speakerBusyCode+`"`)) {
		t.Errorf("body %s lacks the code", rec.Body)
	}
	if ref := s.agentReceiveRefusal(errInsufficientNAND); ref != nil {
		t.Errorf("a really full storage is answered as busy: %+v", ref)
	}
}

// Apps that know no busy answer are held until a short write is over.
func TestAnUploadWaitsOutAShortRescueWrite(t *testing.T) {
	t.Parallel()
	st := &otaState{}
	if !st.beginRescueWrite() {
		t.Fatal("precondition")
	}
	time.AfterFunc(300*time.Millisecond, st.endRescueWrite)
	if !st.waitForRescueWrite(10 * time.Second) {
		t.Error("refused although the write ended in time")
	}
	st.swapArmed.Store(true)
	start := time.Now()
	if st.waitForRescueWrite(10*time.Second) || time.Since(start) > time.Second {
		t.Error("an armed swap must be refused at once")
	}
}

// An upload that stalled and ends while its retry still receives must leave
// the retry's file and its mark alone.
func TestAnEndingUploadLeavesItsRetryAlone(t *testing.T) {
	t.Parallel()
	st := &otaState{}
	for range 2 { // the stalled one and its retry
		if !st.beginUpdate() {
			t.Fatal("precondition: a retry is let in next to a stalled upload")
		}
	}
	st.endUpdate()
	if !st.updating() || st.beginRescueWrite() {
		t.Error("the first upload's end took the mark of the second")
	}
	st.endUpdate()
	if st.updating() {
		t.Error("the mark stays after both ended")
	}

	path := filepath.Join(t.TempDir(), "agent.new")
	first := st.takeTemp(path)
	second := st.takeTemp(path)
	mustWrite(t, path, []byte("retry"), 0o755)
	first.remove(5)
	if _, err := os.Stat(path); err != nil {
		t.Fatal("the stalled upload removed its retry's file")
	}
	second.remove(3) // a push over SSH has written on: not our length
	if _, err := os.Stat(path); err != nil {
		t.Fatal("the upload removed a file somebody else wrote on")
	}
	second.remove(5)
	if _, err := os.Stat(path); err == nil {
		t.Error("the owner's own file stays")
	}
}

// The same through the receive itself: the retry takes the file mid-stream.
func TestAReceiveStopsWhenItsRetryTakesTheFile(t *testing.T) {
	s := newDeferredRouteServer(t)
	s.logger = discardLogger()
	dst := filepath.Join(t.TempDir(), "streborn-armv7l")
	var retry tempFile
	src := io.MultiReader(bytes.NewReader(patternBytes(8<<10)), readerFunc(func(p []byte) (int, error) {
		if retry.st == nil {
			retry = s.ota.takeTemp(dst + ".new")
			mustWrite(t, dst+".new", []byte("retry"), 0o755)
		}
		return copy(p, "late bytes"), io.EOF
	}))
	_, err := s.receiveAgentBinary(dst, src, 16<<10, 1<<20)
	if !errors.Is(err, errReceiveSuperseded) {
		t.Fatalf("err = %v, want errReceiveSuperseded", err)
	}
	if ref := s.agentReceiveRefusal(err); ref == nil || ref.Status != http.StatusConflict || !strings.Contains(ref.bodyText(), speakerBusyCode) {
		t.Errorf("refusal = %+v, want the 409 the app stops on", ref)
	}
	if b, _ := os.ReadFile(dst + ".new"); !bytes.HasPrefix(b, []byte("retry")) {
		t.Errorf("the retry's file holds %q", b)
	}
}

// A RAM-first update whose file a newer upload took does not install the mix.
func TestARAMFirstCopyIsNotInstalledOnceTheFileIsTaken(t *testing.T) {
	t.Parallel()
	body := patternBytes(5 << 20)
	rig := newRAMFirstRig(t, 60<<20, 60<<10)
	rig.fx.stageToNAND = func(_ string, out *os.File, _ []byte) error {
		_ = out.Close()
		newer, err := rig.s.otaSt().takeTemp(out.Name()).create()
		if err != nil {
			t.Error(err)
		}
		_, _ = newer.WriteString("newer")
		_ = newer.Close()
		return nil
	}
	_, err := rig.s.receiveAgentBinary(rig.dst, bytes.NewReader(body), int64(len(body)), 30<<20)
	if !errors.Is(err, errReceiveSuperseded) {
		t.Fatalf("err = %v, want errReceiveSuperseded", err)
	}
	assertGone(t, "dst", rig.dst)
	assertNoRAMFirstStages(t, rig.stageDir)
	if b, _ := os.ReadFile(rig.dst + ".new"); string(b) != "newer" {
		t.Errorf("the newer upload's file holds %q", b)
	}
}

// The owner check and the rename are one step, and so are the owner check and
// the new file: whoever takes the file while the lock is held is seen.
func TestTheTempFileIsCheckedAndRenamedInOneStep(t *testing.T) {
	t.Parallel()
	for _, op := range []string{"install", "create"} {
		dst := filepath.Join(t.TempDir(), "agent")
		mustWrite(t, dst, []byte("old"), 0o755)
		st := &ramFirstState{}
		first := st.takeTemp(dst + ".new")
		mustWrite(t, first.path, []byte("first"), 0o755)
		st.tempMu.Lock()
		res := make(chan error, 1)
		go func() {
			if op == "install" {
				res <- first.install(dst, 5, 5, nandWriteState{})
				return
			}
			f, err := first.create()
			if err == nil {
				_ = f.Close()
			}
			res <- err
		}()
		time.Sleep(100 * time.Millisecond)
		st.takeTemp(dst + ".new")
		st.tempMu.Unlock()
		if err := <-res; !errors.Is(err, errReceiveSuperseded) {
			t.Errorf("%s: err = %v, want errReceiveSuperseded", op, err)
		}
		if b, _ := os.ReadFile(dst); string(b) != "old" {
			t.Errorf("%s: dst holds %q", op, b)
		}
		if b, _ := os.ReadFile(first.path); string(b) != "first" {
			t.Errorf("%s: the file holds %q", op, b)
		}
	}
}

// Many uploads at once, each writing in small steps: whatever is at dst is
// always one upload's whole file.
func TestUploadsAtOnceNeverMix(t *testing.T) {
	t.Parallel()
	dst := filepath.Join(t.TempDir(), "agent")
	st := &ramFirstState{}
	const size, step, writers = 64 << 10, 4 << 10, 8
	check := func() {
		b, err := os.ReadFile(dst)
		if err != nil {
			return // nobody installed yet
		}
		if len(b) != size || !bytes.Equal(b, bytes.Repeat(b[:1], size)) {
			t.Errorf("dst is a mix or a part, %d bytes", len(b))
		}
	}
	var wg sync.WaitGroup
	var installed atomic.Int32
	for w := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 40 {
				temp := st.takeTemp(dst + ".new")
				f, err := temp.create()
				if err != nil {
					continue
				}
				for range size / step {
					_, _ = f.Write(bytes.Repeat([]byte{byte('a' + w)}, step))
				}
				_ = f.Close()
				if temp.install(dst, size, size, nandWriteState{}) == nil {
					installed.Add(1)
				}
				check()
			}
		}()
	}
	wg.Wait()
	check()
	if installed.Load() == 0 {
		t.Error("nothing was installed")
	}
}

// A push over SSH is another process: it opens the file by its name and
// truncates it. Such a file is not installed and not removed.
func TestAFileAnotherProcessWritesIsNotInstalled(t *testing.T) {
	t.Parallel()
	dst := filepath.Join(t.TempDir(), "agent")
	mustWrite(t, dst, []byte("old"), 0o755)
	temp := (&ramFirstState{}).takeTemp(dst + ".new")
	mustWrite(t, temp.path, []byte("ssh"), 0o755)
	if err := temp.install(dst, 5, 5, nandWriteState{}); !errors.Is(err, errReceiveSuperseded) {
		t.Errorf("err = %v", err)
	}
	if b, _ := os.ReadFile(dst); string(b) != "old" {
		t.Errorf("dst holds %q", b)
	}
	if b, _ := os.ReadFile(temp.path); string(b) != "ssh" {
		t.Errorf("the other one's file holds %q", b)
	}
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// Every state in which an upload is refused as busy is visible to the app.
func TestTheVersionAnswerSaysWhenAnUploadWouldBeRefused(t *testing.T) {
	for name, take := range map[string]func(*otaState){
		"rescue write": func(st *otaState) { st.rescueWriting.Store(true) },
		"swap armed":   func(st *otaState) { st.swapArmed.Store(true) },
		"stage held":   func(st *otaState) { st.claimSwapStage() },
		"receiving":    func(st *otaState) { st.beginUpdate() },
		"nothing":      func(*otaState) {},
	} {
		s := newDeferredRouteServer(t)
		s.logger = discardLogger()
		take(s.ota)
		rec := httptest.NewRecorder()
		s.handleAgentVersion(rec, httptest.NewRequest(http.MethodGet, "/api/agent/version", nil))
		if got := bytes.Contains(rec.Body.Bytes(), []byte(`"agentWriteBusy":"true"`)); got != (name != "nothing") {
			t.Errorf("%s: busy shown = %v", name, got)
		}
	}
}
