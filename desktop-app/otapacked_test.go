package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

type sentAgent struct {
	header http.Header
	body   []byte
	length int64
}

// packedSpeaker answers the version question with version and each upload with
// the next of answers (200 once they are used up).
func packedSpeaker(t *testing.T, version string, answers ...int) (*App, string, int, *[]sentAgent) {
	t.Helper()
	var got []sentAgent
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, version)
			return
		}
		b, _ := io.ReadAll(r.Body)
		got = append(got, sentAgent{r.Header.Clone(), b, r.ContentLength})
		if n := len(got); n <= len(answers) {
			w.WriteHeader(answers[n-1])
		}
		_, _ = io.WriteString(w, `{}`)
	}))
	t.Cleanup(srv.Close)
	return &App{httpClient: &http.Client{}, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}, "127.0.0.1", listenPort(t, srv), &got
}

const (
	oldAgentSays = `{"version":"v1.0.1"}`
	newAgentSays = `{"version":"v1.0.1","agentUpload":"gzip-1"}`
)

func assertPlain(t *testing.T, s sentAgent, bin []byte) {
	t.Helper()
	if !bytes.Equal(s.body, bin) || s.header.Get("X-STR-Packed-Sha256") != "" {
		t.Errorf("want the plain binary without packed headers, got %d bytes, %v", len(s.body), s.header)
	}
}

// The header names are the agent's (internal/webui/ota_packed.go), spelled out
// here because the two modules cannot share them.
func assertPacked(t *testing.T, s sentAgent, bin []byte) {
	t.Helper()
	hash := func(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
	zr, err := gzip.NewReader(bytes.NewReader(s.body))
	if err != nil {
		t.Fatal(err)
	}
	if un, err := io.ReadAll(zr); err != nil || !bytes.Equal(un, bin) {
		t.Errorf("the body does not unpack to the agent: %v", err)
	}
	if s.header.Get("X-STR-Packed-Sha256") != hash(s.body) || s.header.Get("X-STR-Agent-Sha256") != hash(bin) ||
		s.header.Get("X-STR-Agent-Size") != strconv.Itoa(len(bin)) || s.length != int64(len(s.body)) {
		t.Errorf("headers do not describe the body: %v, length %d", s.header, s.length)
	}
}

func TestAgentGoesPackedOnlyToASpeakerThatTakesIt(t *testing.T) {
	bin := bytes.Repeat([]byte("agent code "), 5000)
	before := map[string]string{"version": "v1.0.1"}

	a, host, port, got := packedSpeaker(t, oldAgentSays)
	if _, err := a.uploadWaitingForBusy(host, port, bin, before); err != nil || len(*got) != 1 {
		t.Fatalf("old agent: %v after %d uploads", err, len(*got))
	}
	assertPlain(t, (*got)[0], bin)

	a, host, port, got = packedSpeaker(t, newAgentSays)
	if sent, err := a.uploadWaitingForBusy(host, port, bin, before); err != nil || !sent || len(*got) != 1 {
		t.Fatalf("new agent: %v after %d uploads", err, len(*got))
	}
	assertPacked(t, (*got)[0], bin)
	if len((*got)[0].body) >= len(bin) {
		t.Error("packed is not smaller")
	}
}

// The off switch: an unknown or withdrawn revision and a named version get the
// plain binary.
func TestPackedCanBeSwitchedOff(t *testing.T) {
	packedNotTo["v9.9.9"] = true
	defer delete(packedNotTo, "v9.9.9")
	for _, c := range []struct {
		version, upload string
		want            bool
	}{{"v1.27.0", "gzip-1", true}, {"v9.9.9", "gzip-1", false}, {"v1.27.0", "gzip-2", false}, {"v1.27.0", "gzip", false}, {"v1.26.0", "", false}} {
		if got := takesPacked(map[string]string{"version": c.version, "agentUpload": c.upload}); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
}

// Whatever the reason a speaker refuses the packed update for, the plain one
// follows at once, with its own three attempts.
func TestARefusedPackedAgentIsSentPlain(t *testing.T) {
	bin := bytes.Repeat([]byte("agent code "), 5000)
	for _, status := range []int{http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusInternalServerError, http.StatusInsufficientStorage} {
		a, host, port, got := packedSpeaker(t, newAgentSays, status)
		if _, err := a.uploadAgentWithRetries(host, port, bin); err != nil || len(*got) != 2 {
			t.Fatalf("%d: %v after %d uploads", status, err, len(*got))
		}
		assertPacked(t, (*got)[0], bin)
		assertPlain(t, (*got)[1], bin)
	}
}
