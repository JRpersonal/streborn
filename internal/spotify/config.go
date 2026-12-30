// config.go: the go-librespot config file the manager writes — YAML
// rendering, the advertised device name, zeroconf interface pinning, and
// the one-shot refresh from the box's real name and volume.

package spotify

import (
	"context"
	"fmt"
	"github.com/JRpersonal/streborn/internal/netutil"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// configYAML is the go-librespot config the manager writes. /dev/stdout as
// the pipe + passthrough makes go-librespot emit the raw Ogg/Vorbis on its
// stdout (no decode); the box decodes it natively, which on the weak A8
// roughly halves CPU vs streaming decoded PCM. The API server gives us
// local playback control; zeroconf + persist gives a tap-once,
// auto-login-forever credential. Passthrough needs the STR patch
// (.github/patches/go-librespot-passthrough.patch) baked into the binary.
func (m *Manager) configYAML(name string, initialVol int) string {
	host, port := splitHostPort(m.apiAddr)
	var b strings.Builder
	// connectName, not the bare box name: while a stereo pair is formed the
	// master advertises the PAIR under its own name, so the Spotify app shows
	// one device for the pair the way the Bose firmware does (#976).
	fmt.Fprintf(&b, "device_name: %q\n", advertisedName(m.connectName(name)))
	b.WriteString("device_type: speaker\n")
	fmt.Fprintf(&b, "bitrate: %d\n", m.bitr)
	b.WriteString("audio_backend: pipe\n")
	b.WriteString("audio_output_pipe: /dev/stdout\n")
	b.WriteString("audio_output_pipe_format: s16le\n")
	b.WriteString("audio_output_pipe_passthrough: true\n")
	// Loudness normalisation OFF, and not as a matter of taste: in passthrough
	// the raw Ogg reaches the speaker untouched, so the factor the engine
	// computes is thrown away anyway. Computing it is not free, though: the
	// engine crashes on a track whose normalisation metadata is absent
	// (calculateNormalisationFactor dereferences a nil params, fixed upstream on
	// 2026-08-29 and not yet in the build STR ships), and that takes the whole
	// engine down mid-playlist. Measured four times in one diagnostic from a
	// two-speaker household on 2026-09-26, which is what the listener saw as a
	// playlist racing past and starting over.
	//
	// An older engine simply ignores the key: go-librespot's config loader is
	// not strict about unknown fields.
	b.WriteString("normalisation_disabled: true\n")
	// Volume bridge: the box owns the actual volume (passthrough Ogg can't be
	// scaled by go-librespot), so external_volume makes go-librespot forward
	// Connect volume changes as /events instead of applying them; the manager
	// mirrors those onto the box and back (with echo dedup, see volumesync.go).
	// volume_steps 100 makes the value a percent. initial_volume is written
	// with the box's real level. An older engine IGNORES it under
	// external_volume and announces the device at 100 %; the current one
	// starts a session from it (daemon/player_state.go initState). Either way
	// the real level reaches the Connect state through /player/volume at the
	// engine's playback_ready event (seedEngineVolume).
	b.WriteString("external_volume: true\n")
	b.WriteString("volume_steps: 100\n")
	fmt.Fprintf(&b, "initial_volume: %d\n", initialVol)
	// Always honour initial_volume on start instead of the last saved volume:
	// go-librespot persists the volume and restores it next start, which made
	// the Spotify app slider start at the stale/100 value instead of the box's
	// real level. With this, initial_volume (seeded from the box) wins.
	b.WriteString("ignore_last_volume: true\n")
	b.WriteString("server:\n")
	b.WriteString("  enabled: true\n")
	fmt.Fprintf(&b, "  address: %s\n", host)
	fmt.Fprintf(&b, "  port: %s\n", port)
	// Pin upstream's disk audio cache OFF. Its default is already false, but
	// the default must never decide this: STR sets HOME to the NAND config
	// dir, so an enabled cache would resolve its XDG default directory onto
	// NAND with a 1 GB size limit and grind the box's flash. Older engine
	// builds without the key ignore it (non-strict koanf loader).
	// Pin the new track-metadata cache OFF for the same reason as the audio
	// cache above: its own default is already false, but a default is not a
	// decision. Upstream sizes it for a desktop (1000 tracks), and the speaker
	// has about 35 MB of RAM to run everything in. Older engines ignore the key.
	b.WriteString("metadata:\n")
	b.WriteString("  enabled: false\n")
	b.WriteString("cache:\n")
	b.WriteString("  enabled: false\n")
	b.WriteString("credentials:\n")
	b.WriteString("  type: zeroconf\n")
	b.WriteString("  zeroconf:\n")
	b.WriteString("    persist_credentials: true\n")
	// Pin the Spotify Connect advert to one interface on multi-homed boxes so
	// the same speaker is not announced twice in the Spotify app (#331). sm2
	// boxes carry two MACs (SCM SoC + SMSC bridge) on one IP; with no pin,
	// go-librespot's zeroconf advertises on every interface. This is the
	// top-level zeroconf_interfaces_to_advertise key (not nested under
	// credentials). Older go-librespot builds without this koanf key ignore it
	// (the loader is non-strict), so it is a safe no-op there; an empty result
	// keeps the advertise-on-all default rather than suppressing the advert.
	if iface := primaryZeroconfIface(); iface != "" {
		fmt.Fprintf(&b, "zeroconf_interfaces_to_advertise:\n  - %q\n", iface)
	}
	return b.String()
}

// strDeviceNameSuffix marks STR's go-librespot Spotify Connect entry so it is
// distinguishable from the box's native Bose eSDK Connect entry. STR keeps the
// native advert alive on purpose (marge advertises SPOTIFY so free Spotify
// accounts, which go-librespot refuses, still work), so both announce
// _spotify-connect._tcp under the box's own name; without a marker the Spotify
// app shows two identically named entries per box (#331, "die Namen sind
// identisch").
const strDeviceNameSuffix = " (STR)"

// advertisedName is the device_name go-librespot registers for Spotify Connect:
// the box's friendly name plus the STR marker. Guarded so a config rewrite never
// stacks the marker, and an empty name is left unchanged (go-librespot then
// falls back to its own default).
func advertisedName(base string) string {
	base = strings.TrimSpace(base)
	if base == "" || strings.HasSuffix(base, strDeviceNameSuffix) {
		return base
	}
	return base + strDeviceNameSuffix
}

// primaryZeroconfIface returns the single network interface go-librespot should
// advertise Spotify Connect on, or "" to keep the advertise-on-all default. It
// picks the first UP, non-loopback, multicast interface bearing a routable IPv4
// - wlan0 on sm2 boxes, eth0 on the Portable (taigan presents its Wi-Fi as
// eth0), so it is model-agnostic and must not be hardcoded. Returning the first
// such interface collapses the two-MAC/one-IP box to a single advert.
func primaryZeroconfIface() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 || ifc.Flags&net.FlagMulticast == 0 {
			continue
		}
		// Skip the USB gadget. Every one of these speakers carries a usb0
		// interface that is up, multicast capable, and holds 203.0.113.1,
		// an address from the range reserved for documentation. Go reports
		// that address as an ordinary global unicast one, so the plain
		// "first interface with a routable address" test could hand the
		// Spotify engine the USB port, and the engine then advertises where
		// nobody is listening: the entry never reaches the network and the
		// speaker is simply absent from Spotify. Measured on a SoundTouch 30
		// on 2026-08-17, where STR own service answered four browses out of
		// four and the Spotify entry answered none, on the same box in the
		// same second. STR own announcer has excluded these since long
		// before that; the engine simply never got the same treatment.
		if netutil.IsGadgetIface(ifc.Name) {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			// By address as well as by name, so a gadget under any other name
			// is caught too.
			if !netutil.UsableLANIPv4(n.IP) {
				continue
			}
			return ifc.Name
		}
	}
	return ""
}

// unknownSpeakerVolume is the level the engine is started with while the
// speaker does not say how loud it is (config.yml is written at agent start,
// usually before the speaker's own API answers). It used to be 100, which an
// engine that honours initial_volume announces to the Spotify app: a volume
// key pressed on the phone before the real level arrived then stepped down
// from 100. Quiet on purpose; the seed replaces it once the speaker answers.
const unknownSpeakerVolume = 10

// boxNameAndVolume reads the speaker's friendly name and current volume from
// the Bose REST API. It returns the fallback name and unknownSpeakerVolume
// when the box is not reachable yet (cold boot), so config writing never
// blocks on it.
func (m *Manager) boxNameAndVolume(ctx context.Context) (name string, vol int) {
	name, vol = m.fallback, unknownSpeakerVolume
	if m.box == nil {
		return name, vol
	}
	st, err := m.box.LoadSettings(ctx)
	if err != nil {
		return name, vol
	}
	if n := strings.TrimSpace(st.Info.Name); n != "" {
		name = n
	}
	if st.Volume.Actual >= 0 && st.Volume.Actual <= 100 {
		vol = st.Volume.Actual
	}
	return name, vol
}

// writeConfig writes go-librespot's config.yml for the given device name and
// initial volume. It is the one place config.yml is written, so every rewrite
// (first start, name change, streaming quality, stereo role) goes the same way:
// durably (temp file, fsync, rename), so a power cut right after a rewrite
// cannot leave the engine an empty config.
func (m *Manager) writeConfig(name string, vol int) error {
	return writeFileAtomic(filepath.Join(m.configDir, "config.yml"), []byte(m.configYAML(name, vol)), 0o644)
}

func (m *Manager) ensureConfig(ctx context.Context) error {
	if err := os.MkdirAll(m.configDir, 0o755); err != nil {
		return err
	}
	name, vol := m.boxNameAndVolume(ctx)
	m.mu.Lock()
	m.name = name
	m.configVol = vol
	m.mu.Unlock()
	// No audio cache handling needed: go-librespot does not cache audio to
	// disk (verified in its source; only the tiny config + credential files
	// land in configDir). The NAND-filling cache seen earlier was the old
	// librespot (Rust, --cache), not go-librespot.
	return m.writeConfig(name, vol)
}

// refreshVolumeConfigOnce rewrites config.yml with the box's real name and
// volume once the box REST API first answers, and restarts go-librespot a
// single time when the NAME changed. config.yml is first written at agent
// start, usually before the box is up, so device_name and initial_volume fall
// back. A volume-only difference does not restart the engine: go-librespot
// ignores initial_volume under external_volume, and the speaker's level
// reaches the Spotify app through seedEngineVolume (volumesync.go). One shot
// only (no polling), so it cannot flap like the old name watcher; skips the
// rewrite when already correct and the restart when a box is streaming.
func (m *Manager) refreshVolumeConfigOnce(ctx context.Context) {
	if m.box == nil {
		return
	}
	t := time.NewTicker(8 * time.Second)
	defer t.Stop()
	deadline := time.Now().Add(5 * time.Minute)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if time.Now().After(deadline) {
			return
		}
		st, err := m.box.LoadSettings(ctx)
		if err != nil {
			continue // box REST not up yet
		}
		name := strings.TrimSpace(st.Info.Name)
		if name == "" {
			name = m.fallback
		}
		vol := st.Volume.Actual
		if vol < 0 || vol > 100 {
			vol = unknownSpeakerVolume
		}
		m.mu.Lock()
		nameChanged := name != m.name
		unchanged := !nameChanged && vol == m.configVol
		streaming := m.sink != nil
		restart := m.runCancel
		m.mu.Unlock()
		if unchanged {
			return // initial config was already correct
		}
		// Only a NAME change is worth an engine restart. initial_volume is
		// ignored by go-librespot under external_volume, so restarting for it
		// cost a re-login and changed nothing the app shows; the volume reaches
		// the Connect state through seedEngineVolume instead. The file is
		// still rewritten so an engine that honours the key starts right.
		if !nameChanged {
			restart = nil
		}
		if err := m.writeConfig(name, vol); err != nil {
			m.logger.Warn("spotify: refresh config failed", "err", err)
			return
		}
		m.mu.Lock()
		m.name = name
		m.configVol = vol
		m.mu.Unlock()
		m.logger.Info("spotify: refreshed config from box", "name", name, "vol", vol, "restart", !streaming && restart != nil)
		if !streaming && restart != nil {
			restart()
		}
		return // one shot
	}
}

// watchDeviceName re-resolves the speaker's friendly name periodically. When
// it changes (cold boot finally answering /info, or a user rename), it
// rewrites config.yml and restarts go-librespot, but only while no box is
// streaming so playback is never interrupted. This is what makes the Spotify
// Connect device and its local mDNS advert carry the speaker's own name.
func (m *Manager) watchDeviceName(ctx context.Context) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		name, vol := m.boxNameAndVolume(ctx)
		m.mu.Lock()
		changed := name != m.name
		streaming := m.sink != nil
		restart := m.runCancel
		m.mu.Unlock()
		if !changed || streaming {
			continue
		}
		if err := m.writeConfig(name, vol); err != nil {
			m.logger.Warn("spotify: rewrite config for name change failed", "err", err)
			continue
		}
		m.mu.Lock()
		m.name = name
		m.mu.Unlock()
		m.logger.Info("spotify: device name changed, restarting go-librespot", "name", name)
		if restart != nil {
			restart()
		}
	}
}

// DeviceName returns the name currently advertised to Spotify - the box's
// friendly name plus the STR marker (see advertisedName), matching what the
// Spotify app shows so the STR UI and the Connect picker agree. m.name itself
// stays the bare friendly name so watchDeviceName's change detection is not
// tripped every cycle by the suffix.
func (m *Manager) DeviceName() string {
	m.mu.Lock()
	name := m.name
	m.mu.Unlock()
	// connectName, for the reason this function exists at all: the STR UI and
	// the Connect picker have to agree. While a stereo pair is formed the engine
	// advertises the PAIR, so reporting the bare box name here would put a name
	// in the app that Spotify never shows. Caught on hardware, where the status
	// endpoint said "Kueche (STR)" while the config carried the pair.
	return advertisedName(m.connectName(name))
}

func splitHostPort(addr string) (host, port string) {
	h, p, err := net.SplitHostPort(addr)
	if err != nil {
		return "127.0.0.1", "3678"
	}
	return h, p
}
