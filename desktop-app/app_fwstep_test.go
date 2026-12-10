package main

// Tests for one firmware ladder step over the network (app_fwstep.go). No real
// firmware and no real speaker: the "firmware" is fake bytes in a zip built
// here, the archive and the update page are httptest servers, and the
// speaker's /info answers from a scripted transport.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/sticksetup"
	"streborn-app/bosefw"
)

func infoXML(model, moduleType, version string) string {
	return `<info deviceID="device-id-here"><type>` + model + `</type><moduleType>` + moduleType + `</moduleType>` +
		`<components><component><componentCategory>SCM</componentCategory><softwareVersion>` + version +
		`</softwareVersion></component></components></info>`
}

// restartingSpeaker answers /info with `before` until the upload is in, then
// misses twice (the restart), then answers with `after`. Everything else (the
// agent check on :8888) is refused: no STR on the speaker.
func restartingSpeaker(t *testing.T, uploaded *atomic.Bool, model, moduleType, before, after string) *App {
	t.Helper()
	saved := fwPollEvery
	fwPollEvery = time.Millisecond
	t.Cleanup(func() { fwPollEvery = saved })
	var misses atomic.Int32
	return &App{httpClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if !strings.HasSuffix(r.URL.Path, "/info") || r.URL.Port() != "8090" {
			return nil, errors.New("dial tcp: connection refused")
		}
		v := before
		if uploaded.Load() {
			if misses.Add(1) <= 2 {
				return nil, errors.New("dial tcp: i/o timeout")
			}
			v = after
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(infoXML(model, moduleType, v))), Header: http.Header{}}, nil
	})}}
}

// stepUpdatePage serves Bose's update page on GET and records the file a POST
// carries. status is what the POST answers.
type stepPage struct {
	mu    sync.Mutex
	name  string
	field string
	got   []byte
	posts int
}

func stepUpdatePage(t *testing.T, status int, uploaded *atomic.Bool) (*httptest.Server, *stepPage) {
	t.Helper()
	rec := &stepPage{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, boseStylePage)
			return
		}
		_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil {
			t.Errorf("content type: %v", err)
			return
		}
		p, err := multipart.NewReader(r.Body, params["boundary"]).NextPart()
		if err != nil {
			t.Errorf("multipart: %v", err)
			return
		}
		b, _ := io.ReadAll(p)
		rec.mu.Lock()
		rec.name, rec.field, rec.got = p.FileName(), p.FormName(), b
		rec.posts++
		rec.mu.Unlock()
		if status/100 == 2 && uploaded != nil {
			uploaded.Store(true)
		}
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	withUpdatePages(t, srv.URL+"/update.html")
	return srv, rec
}

// An in-between step from the archive goes to the update page as the checked
// Update.stu, the speaker restarts, and the result names the new version. The
// extracted file is gone afterwards, the zip stays in the cache.
func TestFlashStepSendsTheArchiveFile(t *testing.T) {
	inner := fakeStu(150_000)
	z := fakeZip(t, map[string][]byte{"Update_ti_14.0.33.scm.stu/Update.stu": inner}, "Update_ti_14.0.33.scm.stu/Update.stu")
	step, _, _ := ladderEnv(t, z, inner)
	var uploaded atomic.Bool
	_, page := stepUpdatePage(t, http.StatusOK, &uploaded)
	a := restartingSpeaker(t, &uploaded, "SoundTouch 20", "scm", "7.0.37.1234.5678 epdbuild", "14.0.33.34225.2189603 epdbuild")

	res, err := a.runFlashStep(context.Background(), "192.0.2.10", step, FirmwareFlashResult{Before: "7.0.37"})
	if err != nil {
		t.Fatal(err)
	}
	if res.After != "14.0.33" || res.Via != "page" || res.Before != "7.0.37" {
		t.Fatalf("result %+v", res)
	}
	page.mu.Lock()
	defer page.mu.Unlock()
	if page.posts != 1 || page.field != "filename" || page.name != sticksetup.FirmwareFileName || !bytes.Equal(page.got, inner) {
		t.Fatalf("the page got %d posts, field %q, name %q, %d bytes", page.posts, page.field, page.name, len(page.got))
	}
	dir, _ := fwArchiveCacheDir()
	if left, _ := filepath.Glob(filepath.Join(dir, "*.Update.stu")); len(left) != 0 {
		t.Errorf("the extracted file must be deleted once it is sent: %v", left)
	}
	if _, err := os.Stat(filepath.Join(dir, "fake.zip")); err != nil {
		t.Errorf("the zip stays in the user's cache: %v", err)
	}
}

// Bose's own last file goes under Bose's own name, as the one-click update
// sends it.
func TestFlashStepSendsBoseFileUnderItsName(t *testing.T) {
	payload := bytes.Repeat([]byte("bose"), 30000)
	f, _ := fwTestFile(t, payload)
	step := bosefw.Step{ID: "test-27.0.6", Version: "27.0.6", Source: bosefw.SourceBose, URL: f.URL, FileName: f.Name, InnerSize: f.Length, InnerCRC32: f.CRC}
	var uploaded atomic.Bool
	_, page := stepUpdatePage(t, http.StatusOK, &uploaded)
	a := restartingSpeaker(t, &uploaded, "SoundTouch 10", "sm2", "16.0.9.1 epdbuild", "27.0.6.46330.5043500 epdbuild")
	res, err := a.runFlashStep(context.Background(), "192.0.2.10", step, FirmwareFlashResult{})
	if err != nil || res.After != "27.0.6" {
		t.Fatalf("result %+v, err %v", res, err)
	}
	page.mu.Lock()
	defer page.mu.Unlock()
	if page.name != f.Name || !bytes.Equal(page.got, payload) {
		t.Fatalf("the page got %q with %d bytes", page.name, len(page.got))
	}
}

// No update page: the step fails with the code the ladder turns into "this
// step goes by USB stick", and nothing is left behind.
func TestFlashStepNoPageIsCodedAndCleansUp(t *testing.T) {
	inner := fakeStu(90_000)
	z := fakeZip(t, map[string][]byte{"Update.stu": inner}, "Update.stu")
	step, _, _ := ladderEnv(t, z, inner)
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "<html>router</html>") }))
	t.Cleanup(other.Close)
	withUpdatePages(t, other.URL+"/update.html")
	var uploaded atomic.Bool
	a := restartingSpeaker(t, &uploaded, "SoundTouch 10", "sm2", "9.0.41.1 epdbuild", "")
	_, err := a.runFlashStep(context.Background(), "192.0.2.10", step, FirmwareFlashResult{})
	if err == nil || !strings.HasPrefix(err.Error(), fwErrToken+fwErrNoPage+":") {
		t.Fatalf("want a coded no-page error, got %v", err)
	}
	dir, _ := fwArchiveCacheDir()
	if left, _ := filepath.Glob(filepath.Join(dir, "*.Update.stu")); len(left) != 0 {
		t.Errorf("the extracted file must not stay behind: %v", left)
	}
}

// A refusal from the page is coded too (the ladder falls back to the stick).
func TestFlashStepRefusedIsCoded(t *testing.T) {
	inner := fakeStu(60_000)
	z := fakeZip(t, map[string][]byte{"Update.stu": inner}, "Update.stu")
	step, _, _ := ladderEnv(t, z, inner)
	stepUpdatePage(t, http.StatusBadRequest, nil)
	var uploaded atomic.Bool
	a := restartingSpeaker(t, &uploaded, "SoundTouch 10", "sm2", "9.0.41.1 epdbuild", "")
	_, err := a.runFlashStep(context.Background(), "192.0.2.10", step, FirmwareFlashResult{})
	if err == nil || !strings.HasPrefix(err.Error(), fwErrToken+fwErrRefused+":") {
		t.Fatalf("want a coded refusal, got %v", err)
	}
}

// A step that is not the next one for what the speaker reports is never sent:
// no download, no upload.
func TestFlashFirmwareStepRefusesAStepThatIsNotNext(t *testing.T) {
	saved := fwStepRead
	t.Cleanup(func() { fwStepRead = saved })
	fwStepRead = func(*App, string) (FirmwareInfo, error) {
		return FirmwareInfo{Reachable: true, Model: "SoundTouch 10", ModuleType: "sm2", Firmware: "9.0.41.1", Short: "9.0.41"}, nil
	}
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("the update page was asked: %s %s", r.Method, r.URL.Path)
	}))
	t.Cleanup(page.Close)
	withUpdatePages(t, page.URL+"/update.html")
	for _, id := range []string{"st10-sm2-27.0.6", "st10-sm2-15.00.20", "bt-sm2-14.00.33", "st-scm-14.00.33", "no-such-step"} {
		_, err := (&App{}).flashFirmwareStep(context.Background(), "192.0.2.10", id)
		if err == nil || !strings.HasPrefix(err.Error(), fwErrToken+fwErrNotNext+":") {
			t.Errorf("%s: want notNext, got %v", id, err)
		}
	}
}

func TestFlashFirmwareStepUnreachable(t *testing.T) {
	saved := fwStepRead
	t.Cleanup(func() { fwStepRead = saved })
	fwStepRead = func(*App, string) (FirmwareInfo, error) { return FirmwareInfo{}, errors.New("no route") }
	_, err := (&App{}).flashFirmwareStep(context.Background(), "192.0.2.10", "st10-sm2-14.00.33")
	if err == nil || !strings.HasPrefix(err.Error(), fwErrToken+fwErrUnreachable+":") {
		t.Fatalf("want unreachable, got %v", err)
	}
}

func TestFirmwareStepAllowed(t *testing.T) {
	type c struct {
		model, mt, version, step string
		want                     string // "" or the FW_ERR code
	}
	for _, tc := range []c{
		// First generation SoundTouch 20 on 7.x: 14.00.33 next, or the first
		// smaller step; never a later step, a downgrade or Bose's last file.
		{"SoundTouch 20", "scm", "7.0.37", "st-scm-14.00.33", ""},
		{"SoundTouch 20", "scm", "7.0.37", "st-scm-09.00.41", ""},
		{"SoundTouch 20", "scm", "7.0.37", "st-scm-12.00.09", fwErrNotNext},
		{"SoundTouch 20", "scm", "7.0.37", "st-scm-16.00.09", fwErrNotNext},
		{"SoundTouch 20", "scm", "7.0.37", "st-scm-06.02.01", fwErrNotNext},
		{"SoundTouch 20", "scm", "7.0.37", "st-scm-27.0.6", fwErrNotNext},
		// 6.x goes straight to 07.00.37 (06.02.01 is skipped).
		{"SoundTouch 20", "scm", "6.2.1", "st-scm-07.00.37", ""},
		{"SoundTouch 20", "scm", "6.2.1", "st-scm-06.02.01", fwErrNotNext},
		// 14.00.33 to 16.00.09: 15.00.20 is not on the scm ladder.
		{"SoundTouch 20", "scm", "14.0.33", "st-scm-16.00.09", ""},
		// 16.x: Bose's last file, or 20.00.06 first.
		{"SoundTouch 20", "scm", "16.0.9", "st-scm-27.0.6", ""},
		{"SoundTouch 20", "scm", "16.0.9", "st-scm-20.00.06", ""},
		// SoundTouch 10 on 9.0.41 (the support case): 14.00.33 first.
		{"SoundTouch 10", "sm2", "9.0.41", "st10-sm2-14.00.33", ""},
		{"SoundTouch 10", "sm2", "9.0.41", "bt-sm2-14.00.33", fwErrNotNext},
		{"SoundTouch 10", "sm2", "14.0.33", "st10-sm2-15.00.20", ""},
		{"SoundTouch 10", "sm2", "14.0.33", "st10-sm2-16.00.09", ""},
		{"SoundTouch 10", "sm2", "14.0.33", "st10-sm2-27.0.6", fwErrNotNext},
		// A SoundTouch 20 that does not report its hardware: the step's own
		// family stands for the Bluetooth answer.
		{"SoundTouch 20", "", "9.0.41", "bt-sm2-14.00.33", ""},
		{"SoundTouch 20", "", "9.0.41", "st-scm-14.00.33", ""},
		{"SoundTouch 20", "", "27.0.6", "st-scm-27.0.6", fwErrAlreadyLatest},
		// A Wave IV below 14.0.33 has no source for the first step.
		{"Wave SoundTouch", "sm2", "12.0.1", "wave-sm2-15.00.20", fwErrNotNext},
	} {
		step, ok := bosefw.StepByID(tc.step)
		if !ok {
			t.Fatalf("no step %s", tc.step)
		}
		err := firmwareStepAllowed(FirmwareInfo{Model: tc.model, ModuleType: tc.mt, Firmware: tc.version, Short: tc.version}, step)
		got := ""
		var fe *fwError
		if errors.As(err, &fe) {
			got = fe.code
		} else if err != nil {
			got = err.Error()
		}
		if got != tc.want {
			t.Errorf("%s %s %s %s: got %q, want %q (%v)", tc.model, tc.mt, tc.version, tc.step, got, tc.want, err)
		}
	}
}

// The whole climb, one network step at a time: at every version the speaker
// reaches, the plan's next step is the one the app may send, and the one
// after it is not yet. Ends on Bose's last file.
func TestFirmwareStepSequence(t *testing.T) {
	for _, tc := range []struct {
		model, mt, from string
		want            []string
	}{
		{"SoundTouch 10", "sm2", "9.0.41", []string{"st10-sm2-14.00.33", "st10-sm2-15.00.20", "st10-sm2-27.0.6"}},
		{"SoundTouch 20", "scm", "5.2.0", []string{"st-scm-06.02.01", "st-scm-07.00.37", "st-scm-14.00.33", "st-scm-16.00.09", "st-scm-27.0.6"}},
		{"SoundTouch 300", "sm2", "12.0.1", []string{"st300-sm2-14.00.33", "st300-sm2-15.00.20", "st300-sm2-27.0.6"}},
	} {
		cur := tc.from
		var got []string
		for i := 0; i < 10; i++ {
			fi := FirmwareInfo{Model: tc.model, ModuleType: tc.mt, Firmware: cur, Short: cur}
			p := bosefw.Plan(tc.model, tc.mt, "", cur, nil)
			next, ok := bosefw.Next(p, cur)
			if !ok || p.Status == bosefw.StatusUpToDate {
				break
			}
			if err := firmwareStepAllowed(fi, next); err != nil {
				t.Fatalf("%s on %s: the plan's next step %s is refused: %v", tc.model, cur, next.ID, err)
			}
			if len(p.Steps) > 1 {
				if err := firmwareStepAllowed(fi, p.Steps[1]); err == nil {
					t.Fatalf("%s on %s: %s may not go before %s", tc.model, cur, p.Steps[1].ID, next.ID)
				}
			}
			got = append(got, next.ID)
			cur = next.Version
		}
		if strings.Join(got, " ") != strings.Join(tc.want, " ") {
			t.Errorf("%s from %s: %v, want %v", tc.model, tc.from, got, tc.want)
		}
	}
}
