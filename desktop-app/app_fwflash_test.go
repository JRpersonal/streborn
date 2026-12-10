package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"streborn-app/bosefw"
)

func fwTestFile(t *testing.T, payload []byte) (bosefw.File, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	t.Cleanup(srv.Close)
	oldPrefix, oldDir := fwDownloadPrefix, fwCacheDir
	dir := t.TempDir()
	fwDownloadPrefix = srv.URL + "/"
	fwCacheDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { fwDownloadPrefix, fwCacheDir = oldPrefix, oldDir })
	name := "Update_ti_27.0.6.46330.5043500.scm.stu"
	return bosefw.File{Name: name, URL: srv.URL + "/" + name, Length: int64(len(payload)), CRC: crc32.ChecksumIEEE(payload)}, srv
}

func TestFetchBoseFileChecksAndCaches(t *testing.T) {
	payload := bytes.Repeat([]byte("bose"), 50000)
	f, srv := fwTestFile(t, payload)
	a := &App{}
	path, err := a.fetchBoseFile(context.Background(), "h", f)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, payload) {
		t.Fatal("cached file differs from the download")
	}
	// A second call must use the cached copy, not download again.
	srv.Close()
	if _, err := a.fetchBoseFile(context.Background(), "h", f); err != nil {
		t.Fatalf("second fetch should use the cache: %v", err)
	}
}

func TestFetchBoseFileRejectsWrongCRC(t *testing.T) {
	f, _ := fwTestFile(t, []byte("not the real image"))
	f.CRC ^= 1
	_, err := (&App{}).fetchBoseFile(context.Background(), "h", f)
	if err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("want a checksum refusal, got %v", err)
	}
	dir, _ := fwCacheDir()
	if left, _ := filepath.Glob(filepath.Join(dir, "*")); len(left) != 0 {
		t.Fatalf("a bad download must not stay in the cache: %v", left)
	}
}

func TestFetchBoseFileWithReportsProgress(t *testing.T) {
	payload := bytes.Repeat([]byte("bose"), 50000)
	f, _ := fwTestFile(t, payload)
	var last int64
	if _, err := (&App{}).fetchBoseFileWith(context.Background(), "", f, func(n int64) { last = n }); err != nil {
		t.Fatal(err)
	}
	if last != int64(len(payload)) {
		t.Errorf("progress ended at %d of %d", last, len(payload))
	}
	dir, _ := fwCacheDir()
	_ = os.RemoveAll(dir)
	f.CRC ^= 1
	if _, err := (&App{}).fetchBoseFileWith(context.Background(), "", f, nil); !errors.Is(err, errBoseFileMismatch) {
		t.Errorf("want errBoseFileMismatch, got %v", err)
	}
}

func TestFetchBoseFileRefusesForeignHost(t *testing.T) {
	_, err := (&App{}).fetchBoseFile(context.Background(), "h", bosefw.File{Name: "x.stu", URL: "https://example.com/x.stu", Length: 1, CRC: 1})
	if err == nil {
		t.Fatal("a link outside Bose's host must be refused")
	}
}

// uploadRecord is what fakeUpdatePage saw. Guarded: the handler runs on the
// server goroutine, and when it hangs up without a reply nothing else orders
// its writes before the test's reads.
type uploadRecord struct {
	mu   sync.Mutex
	got  []byte
	name string
}

func (u *uploadRecord) body() []byte {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.got
}

func (u *uploadRecord) fileName() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.name
}

// fakeUpdatePage reads the upload like Bose's page does and records the file.
func fakeUpdatePage(t *testing.T, reply func(w http.ResponseWriter)) (*httptest.Server, *uploadRecord) {
	t.Helper()
	rec := &uploadRecord{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil {
			t.Errorf("content type: %v", err)
			return
		}
		mr := multipart.NewReader(r.Body, params["boundary"])
		p, err := mr.NextPart()
		if err != nil {
			t.Errorf("multipart: %v", err)
			return
		}
		if p.FormName() != "filename" {
			t.Errorf("field %q, want filename", p.FormName())
		}
		b, _ := io.ReadAll(p)
		rec.mu.Lock()
		rec.name, rec.got = p.FileName(), b
		rec.mu.Unlock()
		reply(w)
	}))
	t.Cleanup(srv.Close)
	return srv, rec
}

func writeTemp(t *testing.T, b []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "img.stu")
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestUploadBoseFileSendsTheFormField(t *testing.T) {
	payload := bytes.Repeat([]byte{1, 2, 3}, 100000)
	srv, rec := fakeUpdatePage(t, func(w http.ResponseWriter) { w.WriteHeader(http.StatusOK) })
	err := (&App{}).uploadBoseFile(context.Background(), "h", srv.URL+"/update.html", "filename", writeTemp(t, payload), "Update_x.stu")
	if err != nil {
		t.Fatal(err)
	}
	if got, name := rec.body(), rec.fileName(); name != "Update_x.stu" || !bytes.Equal(got, payload) {
		t.Fatalf("page got %q with %d bytes", name, len(got))
	}
}

func TestUploadBoseFileClosedWithoutReplyIsSent(t *testing.T) {
	srv, rec := fakeUpdatePage(t, func(w http.ResponseWriter) {
		hj, ok := w.(http.Hijacker)
		if !ok {
			t.Fatal("no hijacker")
		}
		c, _, _ := hj.Hijack()
		_ = c.Close()
	})
	payload := bytes.Repeat([]byte{9}, 200000)
	if err := (&App{}).uploadBoseFile(context.Background(), "h", srv.URL, "filename", writeTemp(t, payload), "Update_x.stu"); err != nil {
		t.Fatalf("all bytes in and the page hung up: that is not a failure, got %v", err)
	}
	if got := rec.body(); len(got) != len(payload) {
		t.Fatalf("page read %d of %d bytes", len(got), len(payload))
	}
}

func TestUploadBoseFileRefusal(t *testing.T) {
	srv, _ := fakeUpdatePage(t, func(w http.ResponseWriter) { http.Error(w, "wrong file", http.StatusBadRequest) })
	err := (&App{}).uploadBoseFile(context.Background(), "h", srv.URL, "filename", writeTemp(t, []byte("abc")), "Update_x.stu")
	if err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("want a refusal, got %v", err)
	}
}

func TestUploadReplyLost(t *testing.T) {
	if !uploadReplyLost(io.EOF) || !uploadReplyLost(errors.New("read tcp: connection reset by peer")) {
		t.Fatal("EOF and reset after the body are a lost reply")
	}
	if uploadReplyLost(errors.New("dial tcp: connection refused")) {
		t.Fatal("a refused connection is a real failure")
	}
}

// Below 15 the one-click update must refuse Bose's last file whatever the
// screen offered: from there it stalls on an empty progress bar or ends in a
// restart loop (docs/FIRMWARE-UPDATE.md, section 2; issue #854 on 14.0.15).
// Nothing is downloaded: the catalogue is never even asked.
func TestFlashRefusesTheOneJumpBelow15(t *testing.T) {
	saved := boseCatalogue
	defer func() { boseCatalogue = saved }()
	asked := false
	boseCatalogue = &bosefw.Catalogue{Client: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		asked = true
		return nil, errors.New("no catalogue in this test")
	})}}
	for _, v := range []string{"5.2.0.11111.222", "14.0.15.1234.5678"} {
		info := `<info deviceID="device-id-here"><type>Wave SoundTouch</type><moduleType>scm</moduleType>` +
			`<components><component><componentCategory>SCM</componentCategory><softwareVersion>` + v + ` epdbuild</softwareVersion></component></components></info>`
		a := &App{httpClient: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(info)), Header: http.Header{}}, nil
		})}}
		_, err := a.flashBoseFirmware(context.Background(), "192.0.2.10", false)
		if err == nil || !strings.Contains(err.Error(), "too old to take Bose's last firmware in one go") {
			t.Errorf("%s: %v", v, err)
		}
	}
	if asked {
		t.Error("the catalogue was asked: a download had started")
	}
}

// boseStylePage is shaped like the update page a SoundTouch serves: styles
// first, the form only inside the page script, with no action (the script
// posts to the page's own address) and the file field "filename".
var boseStylePage = "<html><head><title>SoundTouch Update</title><style>" + strings.Repeat("p{color:#fff}\n", 700) + "</style>" +
	`<script>$('#fileinputs').html('<form id="fileupload" name="input" enctype="multipart/form-data" method="POST">` +
	`<input id="filebox" type="file" name="filename" class="hiddenFileChoose"/></form>');</script></head><body></body></html>`

// agentlessApp is an App whose agent check finds no STR on the speaker.
func agentlessApp() *App {
	return &App{httpClient: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("dial tcp: connection refused")
	})}}
}

func withUpdatePages(t *testing.T, urls ...string) {
	t.Helper()
	saved := fwUpdatePageURLs
	fwUpdatePageURLs = func(string) []string { return urls }
	t.Cleanup(func() { fwUpdatePageURLs = saved })
}

// #2439: a stock SoundTouch 10 on 22.0.3 does not answer on :17008, but serves
// the update page on port 80. The upload must go there.
func TestFirmwareUploadTargetFallsBackToPort80(t *testing.T) {
	dead := httptest.NewServer(http.NotFoundHandler())
	deadURL := dead.URL + "/update.html"
	dead.Close()
	port80 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/update.html" {
			t.Errorf("probe: %s %s", r.Method, r.URL.Path)
		}
		_, _ = io.WriteString(w, boseStylePage)
	}))
	t.Cleanup(port80.Close)
	withUpdatePages(t, deadURL, port80.URL+"/update.html")

	got, err := agentlessApp().firmwareUploadTarget(context.Background(), "192.0.2.10")
	if err != nil {
		t.Fatal(err)
	}
	if got.url != port80.URL+"/update.html" || got.field != "filename" || got.via != "page" {
		t.Fatalf("target %+v", got)
	}
}

func TestFirmwareUploadTargetPrefers17008(t *testing.T) {
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, boseStylePage) }))
	t.Cleanup(first.Close)
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("the second page must not be asked when the first answers")
	}))
	t.Cleanup(second.Close)
	withUpdatePages(t, first.URL+"/update.html", second.URL+"/update.html")
	got, err := agentlessApp().firmwareUploadTarget(context.Background(), "192.0.2.10")
	if err != nil || got.url != first.URL+"/update.html" {
		t.Fatalf("target %+v, err %v", got, err)
	}
}

// Neither page answers: the error carries the code the frontend translates.
func TestFirmwareUploadTargetNoPageIsCoded(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "<html>router</html>") }))
	t.Cleanup(other.Close)
	withUpdatePages(t, other.URL+"/update.html")
	_, err := agentlessApp().firmwareUploadTarget(context.Background(), "192.0.2.10")
	if err == nil || !strings.HasPrefix(err.Error(), fwErrToken+fwErrNoPage+":") {
		t.Fatalf("want a coded no-page error, got %v", err)
	}
}

func TestFwUpdatePageURLsTriesPort80Second(t *testing.T) {
	got := fwUpdatePageURLs("192.0.2.10")
	want := []string{"http://192.0.2.10:17008/update.html", "http://192.0.2.10/update.html"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("got %v", got)
	}
}

func TestUpdateFormTargetAndField(t *testing.T) {
	const page = "http://192.0.2.10/update.html"
	cases := []struct{ html, url, field string }{
		{boseStylePage, page, "filename"},
		{`<form action="/upload.cgi" method="post"><input name="fw" type='file'></form>`, "http://192.0.2.10/upload.cgi", "fw"},
		{`<form action="upload.cgi"><input type="file" name="image"></form>`, "http://192.0.2.10/upload.cgi", "image"},
		// An action on another host is not followed.
		{`<form action="http://198.51.100.7/x"><input type="file" name="f"></form>`, page, "f"},
		{`<form><input type="text" name="other"></form>`, page, "filename"},
	}
	for _, c := range cases {
		if got := updateFormTarget(page, c.html); got != c.url {
			t.Errorf("target %q, want %q", got, c.url)
		}
		if got := updateFormField(c.html); got != c.field {
			t.Errorf("field %q, want %q", got, c.field)
		}
	}
}

func TestFwErrorCodes(t *testing.T) {
	err := fwErrf(fwErrRefused, "the speaker refused the file (HTTP %d)", 400)
	if err.Error() != "FW_ERR:refused: the speaker refused the file (HTTP 400)" {
		t.Fatalf("got %q", err.Error())
	}
	base := errors.New("boom")
	wrapped := fwErrWrap(fwErrDownload, fmt.Errorf("x: %w", base))
	if !errors.Is(wrapped, base) || !strings.HasPrefix(wrapped.Error(), "FW_ERR:download: ") {
		t.Fatalf("wrap: %v", wrapped)
	}
	if again := fwErrWrap(fwErrBadFile, wrapped); again.Error() != wrapped.Error() {
		t.Fatalf("a coded error must keep its code: %v", again)
	}
}
