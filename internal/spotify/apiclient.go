// apiclient.go: thin HTTP helpers for go-librespot's local API.

package spotify

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// apiGet fetches a go-librespot API path (e.g. /status) and returns the body.
func (m *Manager) apiGet(ctx context.Context, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+m.apiAddr+path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(io.LimitReader(resp.Body, 1<<20))
}

// jsonString quotes a string as a JSON value.
func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// apiPostJSON posts to the engine and returns the response body. The engine
// registers some READ endpoints as POST (/token is one), so a plain apiGet
// there comes back 405 with a plain-text body that looks like an empty answer.
func (m *Manager) apiPostJSON(ctx context.Context, path string) ([]byte, error) {
	if m.client == nil {
		return nil, fmt.Errorf("go-librespot %s: no engine client", path)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+m.apiAddr+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := m.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("go-librespot %s: status %d", path, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 1<<20))
}

func (m *Manager) apiPost(ctx context.Context, path string, body string) error {
	return m.apiPostC(ctx, m.client, path, body)
}

// apiPostQuiet posts like apiPost but does NOT stamp the own-command echo
// window (noteOwnPlayerCmd). Only for commands whose echoes cannot be misread
// as user transport intent. ServeOgg's attach-resume uses it: its
// /player/resume echoes only as playing/active, which the intent classifier
// never filters anyway, yet the stamp opened a 15 s window in which a REAL
// pause pressed in the Spotify app right after the box attached was dropped as
// STR's own echo, so the pause never armed the stop latch and the loop started
// over (Klaus, 2026-08). Recall staging must keep using apiPost: its
// pause/play echoes are exactly what the window exists to excuse.
func (m *Manager) apiPostQuiet(ctx context.Context, path string, body string) error {
	return m.apiPostRawC(ctx, m.client, path, body)
}

func (m *Manager) apiPostC(ctx context.Context, client *http.Client, path string, body string) error {
	m.noteOwnPlayerCmd(path)
	return m.apiPostRawC(ctx, client, path, body)
}

func (m *Manager) apiPostRawC(ctx context.Context, client *http.Client, path string, body string) error {
	// A Manager without a wired client is a Manager whose engine was never
	// started. Callers reach here from log-line handlers that run before that,
	// and a nil dereference inside the agent is a far worse outcome than a
	// command that quietly goes nowhere.
	if client == nil {
		return fmt.Errorf("go-librespot %s: no engine client", path)
	}
	m.noteOwnStartCmd(path)
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+m.apiAddr+path, r)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("go-librespot %s: %w", path, err)
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	if resp.StatusCode >= 300 {
		return fmt.Errorf("go-librespot %s: status %d", path, resp.StatusCode)
	}
	return nil
}

// noteOwnStartCmd stamps lastOwnStartCmd for the commands that make the engine
// play. Unlike noteOwnPlayerCmd it also covers the quiet resumes (attach-resume,
// pause keep), whose "playing" echo must not pass for a play pressed in the
// Spotify app (appPlayIntent).
func (m *Manager) noteOwnStartCmd(path string) {
	switch path {
	case "/player/play", "/player/resume", "/player/next", "/player/prev":
	default:
		return
	}
	m.mu.Lock()
	m.lastOwnStartCmd = time.Now()
	m.mu.Unlock()
}
