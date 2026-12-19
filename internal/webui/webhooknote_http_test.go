package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JRpersonal/streborn/internal/webhooks"
)

func webhookNoteServer(t *testing.T) (*Server, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "webhooks.json")
	store, err := webhooks.Load(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := boxSettingsServer(t)
	s.webhooks = store
	return s, path
}

func webhooksLAN(s *Server, method, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(method, "/api/webhooks", strings.NewReader(body))
	r.RemoteAddr = "192.168.1.20:5555"
	s.handleWebhooks(w, r)
	return w
}

func webhooksGET(t *testing.T, s *Server) webhooks.Config {
	t.Helper()
	w := webhooksLAN(s, http.MethodGet, "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET: %d %s", w.Code, w.Body.String())
	}
	var c webhooks.Config
	if err := json.Unmarshal(w.Body.Bytes(), &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func webhooksPUT(t *testing.T, s *Server, body string) {
	t.Helper()
	if w := webhooksLAN(s, http.MethodPut, body); w.Code != http.StatusOK {
		t.Fatalf("PUT %s: %d %s", body, w.Code, w.Body.String())
	}
}

// A note goes in with the PUT, comes back with the GET and survives a restart
// of the agent (a fresh Load of the same file).
func TestWebhookNoteRoundTrip(t *testing.T) {
	s, path := webhookNoteServer(t)
	webhooksPUT(t, s, `{"thumb":{"enabled":true,"url":"http://192.0.2.1/t","note":"Thumbs light"},`+
		`"buttons":{"preset3":{"enabled":true,"method":"POST","url":"http://192.0.2.1:8123/api/webhook/abc","body":"{}","mode":"replace","note":"Turns the living-room lamp on via Home Assistant"}}}`)
	c := webhooksGET(t, s)
	if got := c.Buttons["preset3"].Note; got != "Turns the living-room lamp on via Home Assistant" {
		t.Fatalf("preset3 note = %q", got)
	}
	if c.Buttons["preset3"].Mode != webhooks.ModeReplace || c.Thumb.Note != "Thumbs light" {
		t.Fatalf("entry changed on the way: %+v", c)
	}
	again, err := webhooks.Load(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := again.Get().Buttons["preset3"].Note; got != "Turns the living-room lamp on via Home Assistant" {
		t.Fatalf("note after reload = %q", got)
	}
}

// An app or Home Assistant integration from before notes existed writes the
// whole document back without them: that must keep every note. A note that is
// sent, also an empty one, replaces it.
func TestWebhookPutWithoutNoteKeepsTheNote(t *testing.T) {
	s, _ := webhookNoteServer(t)
	webhooksPUT(t, s, `{"thumb":{"enabled":true,"url":"http://192.0.2.1/t","note":"shared"},`+
		`"buttons":{"aux":{"enabled":true,"url":"http://192.0.2.1/aux","note":"AUX lamp"},"power":{"enabled":true,"url":"http://192.0.2.1/p","note":"Power plug"}}}`)

	// Old client: no note fields at all, and a changed URL on aux.
	webhooksPUT(t, s, `{"thumb":{"enabled":true,"url":"http://192.0.2.1/t"},`+
		`"buttons":{"aux":{"enabled":true,"url":"http://192.0.2.1/aux2"},"power":{"enabled":false,"url":"http://192.0.2.1/p"}}}`)
	c := webhooksGET(t, s)
	if c.Thumb.Note != "shared" || c.Buttons["aux"].Note != "AUX lamp" || c.Buttons["power"].Note != "Power plug" {
		t.Fatalf("a PUT without notes changed them: %+v", c)
	}
	if c.Buttons["aux"].URL != "http://192.0.2.1/aux2" || c.Buttons["power"].Enabled {
		t.Fatalf("the rest of the old client's PUT was not applied: %+v", c)
	}

	// New client: an empty note clears, a new one replaces.
	webhooksPUT(t, s, `{"thumb":{"enabled":true,"url":"http://192.0.2.1/t","note":""},`+
		`"buttons":{"aux":{"enabled":true,"url":"http://192.0.2.1/aux2","note":"New words"},"power":{"enabled":false,"url":"http://192.0.2.1/p"}}}`)
	c = webhooksGET(t, s)
	if c.Thumb.Note != "" || c.Buttons["aux"].Note != "New words" || c.Buttons["power"].Note != "Power plug" {
		t.Fatalf("notes after the new client's PUT: thumb %q aux %q power %q", c.Thumb.Note, c.Buttons["aux"].Note, c.Buttons["power"].Note)
	}

	// An entry left out is removed, its note with it, and does not come back.
	webhooksPUT(t, s, `{"thumb":{},"buttons":{"aux":{"enabled":true,"url":"http://192.0.2.1/aux2"}}}`)
	webhooksPUT(t, s, `{"thumb":{},"buttons":{"aux":{"enabled":true,"url":"http://192.0.2.1/aux2"},"power":{"enabled":true,"url":"http://192.0.2.1/p"}}}`)
	if got := webhooksGET(t, s).Buttons["power"].Note; got != "" {
		t.Fatalf("a removed entry's note came back: %q", got)
	}
}

// The note is plain text on one line whatever a client sends, and an unknown
// field is still ignored (an integration may send fields this agent does not
// know, and an older agent ignores "note" the same way).
func TestWebhookNoteIsSanitised(t *testing.T) {
	s, _ := webhookNoteServer(t)
	long := strings.Repeat("x", 300)
	webhooksPUT(t, s, `{"thumb":{},"buttons":{`+
		`"aux":{"enabled":true,"url":"http://192.0.2.1/a","note":"  <img src=x onerror=alert(1)>Lamp\n on \u0007 <b>now</b>  "},`+
		`"power":{"enabled":true,"url":"http://192.0.2.1/p","note":"`+long+`","futureField":42}}}`)
	c := webhooksGET(t, s)
	if got := c.Buttons["aux"].Note; got != "img src=x onerror=alert(1)Lamp on bnow/b" {
		t.Fatalf("aux note = %q", got)
	}
	if got := c.Buttons["power"].Note; len([]rune(got)) != webhooks.NoteMaxRunes {
		t.Fatalf("power note has %d characters, want %d", len([]rune(got)), webhooks.NoteMaxRunes)
	}
	if w := webhooksLAN(s, http.MethodPut, `{"buttons":`); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "invalid json") {
		t.Fatalf("broken body: %d %q, want 400 invalid json", w.Code, w.Body.String())
	}
}
