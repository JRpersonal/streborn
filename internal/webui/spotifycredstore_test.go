package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type credStoreFake struct {
	logins   []SpotifyAccountLogin
	stored   []string
	names    []string
	rejected string
}

func (f *credStoreFake) ExportAllCreds(withData bool) []SpotifyAccountLogin {
	out := make([]SpotifyAccountLogin, 0, len(f.logins))
	for _, l := range f.logins {
		if !withData {
			l.Data = nil
		}
		out = append(out, l)
	}
	return out
}

func (f *credStoreFake) ImportStoredCred(_ context.Context, data []byte, name string) (bool, bool, error) {
	var c SpotifyAccountLogin
	_ = json.Unmarshal(data, &c)
	if c.Username == f.rejected {
		return false, false, ErrSpotifyCredentialRejected
	}
	f.stored = append(f.stored, c.Username)
	f.names = append(f.names, name)
	return len(f.stored) == 1, false, nil
}

func credStoreServer(store *credStoreFake) (*Server, *int) {
	imports := 0
	s := &Server{
		logger:            slog.New(slog.NewTextHandler(io.Discard, nil)),
		spotifyExportCred: func() ([]byte, error) { return []byte(`{"username":"account-b","data":"YmxvYi1i"}`), nil },
		spotifyImportCred: func(context.Context, []byte) error { imports++; return nil },
	}
	if store != nil {
		s.spotifyCredStore = store
	}
	return s, &imports
}

func credRequest(s *Server, method, target string, body []byte) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, bytes.NewReader(body))
	r.RemoteAddr = "192.168.1.20:5000"
	rec := httptest.NewRecorder()
	s.handleSpotifyCredential(rec, r)
	return rec
}

// ?accounts=1 names every login for the app's list, never the login itself.
func TestSpotifyCredentialAccountsListsEveryLoginWithoutData(t *testing.T) {
	store := &credStoreFake{logins: []SpotifyAccountLogin{
		{Username: "account-b", Data: []byte("blob-b"), Active: true, Name: "Ben"},
		{Username: "account-a", Data: []byte("blob-a")},
	}}
	s, _ := credStoreServer(store)
	rec := credRequest(s, http.MethodGet, "/spotify/credential?accounts=1", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), `"data"`) {
		t.Fatalf("the list carried a login: %s", rec.Body)
	}
	var got struct {
		All      bool                  `json:"all"`
		Accounts []SpotifyAccountLogin `json:"accounts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || !got.All || len(got.Accounts) != 2 || !got.Accounts[0].Active || got.Accounts[0].Name != "Ben" {
		t.Fatalf("answer %+v (%v)", got, err)
	}
	// ?all=1 carries the logins, for the copy.
	rec = credRequest(s, http.MethodGet, "/spotify/credential?all=1", nil)
	if !strings.Contains(rec.Body.String(), `"data"`) {
		t.Fatalf("?all=1 carried no login: %s", rec.Body)
	}
}

// The plain GET and POST stay as they were for older apps.
func TestSpotifyCredentialPlainRoutesUnchanged(t *testing.T) {
	store := &credStoreFake{}
	s, imports := credStoreServer(store)
	rec := credRequest(s, http.MethodGet, "/spotify/credential", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"username":"account-b"`) {
		t.Fatalf("plain GET: %d %s", rec.Code, rec.Body)
	}
	rec = credRequest(s, http.MethodPost, "/spotify/credential", []byte(`{"username":"x","data":"eA=="}`))
	if rec.Code != http.StatusOK || *imports != 1 || len(store.stored) != 0 {
		t.Fatalf("plain POST: %d imports=%d stored=%v", rec.Code, *imports, store.stored)
	}
}

// POST ?store=1 keeps a copy and never takes the plain import's path, which
// would switch what the speaker plays with.
func TestSpotifyCredentialStoreKeepsACopy(t *testing.T) {
	store := &credStoreFake{rejected: "dead"}
	s, imports := credStoreServer(store)
	rec := credRequest(s, http.MethodPost, "/spotify/credential?store=1", []byte(`{"username":"account-a","data":"YQ==","name":"Anna"}`))
	if rec.Code != http.StatusOK || *imports != 0 || len(store.stored) != 1 || store.names[0] != "Anna" {
		t.Fatalf("store: %d %s imports=%d stored=%v names=%v", rec.Code, rec.Body, *imports, store.stored, store.names)
	}
	rec = credRequest(s, http.MethodPost, "/spotify/credential?store=1", []byte(`{"username":"dead","data":"YQ=="}`))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"rejected"`) {
		t.Fatalf("rejected login: %d %s", rec.Code, rec.Body)
	}
}

// An agent without the store refuses ?store=1 instead of importing as active,
// and answers ?accounts=1 the old way, which an app reads as "too old".
func TestSpotifyCredentialStoreUnsupported(t *testing.T) {
	s, imports := credStoreServer(nil)
	rec := credRequest(s, http.MethodPost, "/spotify/credential?store=1", []byte(`{"username":"a","data":"YQ=="}`))
	if rec.Code != http.StatusNotImplemented || *imports != 0 {
		t.Fatalf("status %d imports=%d", rec.Code, *imports)
	}
	rec = credRequest(s, http.MethodGet, "/spotify/credential?accounts=1", nil)
	if strings.Contains(rec.Body.String(), `"accounts"`) {
		t.Fatalf("an agent without the store answered the new list: %s", rec.Body)
	}
}

// Like every credential route, LAN only.
func TestSpotifyCredentialAccountsIsLANOnly(t *testing.T) {
	s, _ := credStoreServer(&credStoreFake{logins: []SpotifyAccountLogin{{Username: "a", Data: []byte("x")}}})
	r := httptest.NewRequest(http.MethodGet, "/spotify/credential?all=1", nil)
	r.RemoteAddr = "203.0.113.9:5000"
	rec := httptest.NewRecorder()
	s.handleSpotifyCredential(rec, r)
	if rec.Code == http.StatusOK {
		t.Fatalf("a request from outside the LAN got %d: %s", rec.Code, rec.Body)
	}
}
