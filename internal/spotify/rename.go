package spotify

import "strings"

// NoteBoxName takes the name the speaker stores now. The engine reads it only
// when its config is written, at the start, so after a rename in STR the
// Spotify app kept showing the old name until the next restart of the speaker
// (Ideas #2894). It is only noted here; the stereo watcher's tick applies it.
//
// Only a name the speaker confirmed may come in. The name watcher this replaces
// (watchDeviceName) asked the speaker itself, took the fallback for an answer
// when /info failed, and restarted the engine over it.
func (m *Manager) NoteBoxName(name string) {
	name = strings.TrimSpace(name)
	if name == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if name == m.name {
		m.renamedTo = ""
		return
	}
	m.renamedTo = name
}

// applyRename makes the engine advertise a noted new name. Never mid-track,
// since that takes an engine restart; the next tick tries again.
func (m *Manager) applyRename() {
	m.mu.Lock()
	name, vol := m.renamedTo, m.configVol
	streaming := m.sink != nil
	restart := m.runCancel
	m.mu.Unlock()
	if name == "" || streaming {
		return
	}
	if err := m.writeConfig(name, vol); err != nil {
		m.logger.Warn("spotify: rewrite config for the new speaker name failed", "err", err)
		return
	}
	m.mu.Lock()
	m.name = name
	if m.renamedTo == name {
		m.renamedTo = ""
	}
	m.mu.Unlock()
	// A stereo pair is advertised under the pair's name, so nothing changes in
	// the Spotify app and the engine keeps running.
	role, _ := m.stereoIdentity()
	m.logger.Info("spotify: speaker renamed, advertising the new name", "name", name, "restart", role == StereoNone && restart != nil)
	if role == StereoNone && restart != nil {
		restart()
	}
}
