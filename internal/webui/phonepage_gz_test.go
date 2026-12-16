package webui

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
)

// indexHTML is the phone remote exactly as the agent embeds it, inflated, for
// the many tests that read the page. The agent itself only holds the
// compressed copy (indexHTMLGz); TestPhonePageGzMatchesTheSource ties that copy
// to assets/index.html.
var indexHTML = func() string {
	zr, err := gzip.NewReader(bytes.NewReader(indexHTMLGz))
	if err != nil {
		panic("embedded phone page is not gzip: " + err.Error())
	}
	b, err := io.ReadAll(zr)
	if err != nil {
		panic("embedded phone page does not inflate: " + err.Error())
	}
	return string(b)
}()

// The agent serves assets/index.html.gz, people edit assets/index.html, and the
// Playwright and vitest suites read the latter. If they disagree the tests pass
// on a page no speaker will ever get. Content is compared, not bytes, so a
// newer Go that deflates differently does not fail this.
func TestPhonePageGzMatchesTheSource(t *testing.T) {
	src, err := os.ReadFile("assets/index.html")
	if err != nil {
		t.Fatal(err)
	}
	if indexHTML != string(src) {
		t.Fatal("assets/index.html.gz is out of date with assets/index.html: run `go generate ./internal/webui` (or `make phone-page`) and commit the .gz")
	}
}

// The name is stamped in by replacing the stored head of the embedded file, so
// both strings renderIndexPage rewrites have to be in it. If the <title> or
// the meta moves below the split point, a named speaker would silently serve
// the generic name.
func TestPhonePageHeadHoldsTheNamedStrings(t *testing.T) {
	f, err := loadPhonePage()
	if err != nil {
		t.Fatalf("embedded phone page does not parse: %v", err)
	}
	head := string(f.Head())
	for _, want := range []string{
		"<title>ST Reborn</title>",
		`<meta name="apple-mobile-web-app-title" content="ST Reborn">`,
	} {
		if !strings.Contains(head, want) {
			t.Errorf("head of the embedded page (%d bytes) lacks %q", len(head), want)
		}
	}
	if len(head) > 4096 {
		t.Errorf("head is %d bytes; it is stored uncompressed, keep it to the first lines", len(head))
	}
}

// A named page served plain is inflated on the fly: it must be the whole page,
// name included, with a Content-Length that matches what was written.
func TestNamedIndexServedPlainIsTheWholePage(t *testing.T) {
	s := newIndexServer()
	s.boxNameFn = func() (string, string) { return "Küche <1>", "rhino" }
	plain := getIndex(t, s, nil)
	gz := getIndex(t, s, map[string]string{"Accept-Encoding": "gzip"})

	if plain.Code != http.StatusOK || gz.Code != http.StatusOK {
		t.Fatalf("status plain %d, gzip %d", plain.Code, gz.Code)
	}
	if got := plain.Header().Get("Content-Length"); got != strconv.Itoa(plain.Body.Len()) {
		t.Errorf("plain Content-Length = %q, body is %d bytes", got, plain.Body.Len())
	}
	if !bytes.Equal(gunzipBody(t, gz), plain.Body.Bytes()) {
		t.Error("the compressed and the plain named page differ")
	}
	want := strings.Replace(indexHTML, "<title>ST Reborn</title>", "<title>Küche &lt;1&gt;</title>", 1)
	want = strings.Replace(want, `content="ST Reborn">`, `content="Küche &lt;1&gt;">`, 1)
	if plain.Body.String() != want {
		t.Error("the named page is not the embedded page with the name stamped in")
	}
}

// The unnamed page is the embedded file itself: no copy, no splice.
func TestUnnamedIndexServesTheEmbeddedBytes(t *testing.T) {
	gz := getIndex(t, newIndexServer(), map[string]string{"Accept-Encoding": "gzip"})
	if !bytes.Equal(gz.Body.Bytes(), indexHTMLGz) {
		t.Error("the unnamed gzip page is not the embedded file")
	}
}

// HEAD gets the headers of the plain page and nothing is inflated.
func TestIndexHeadCarriesTheLength(t *testing.T) {
	s := newIndexServer()
	w := httptest.NewRecorder()
	s.handleIndex(w, httptest.NewRequest(http.MethodHead, "/", nil))
	if got := w.Header().Get("Content-Length"); got != strconv.Itoa(len(indexHTML)) {
		t.Errorf("HEAD Content-Length = %q, want %d", got, len(indexHTML))
	}
	if w.Body.Len() != 0 {
		t.Errorf("HEAD carried %d bytes", w.Body.Len())
	}
}
