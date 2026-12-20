package boxsnapshot

// The install's own copy of the speaker's presets, taken before STR touched it.
//
// Capture (boxsnapshot.go) reads the box's /presets at the agent's FIRST start,
// which is after the install has restarted the speaker. That start races the
// firmware's first account sync with STR's marge stand-in: when the sync wins,
// the box has already replaced its own preset list with marge's answer, and the
// snapshot, the foreign-preset preservation and the reflect file all learn an
// empty list. A Wireless Link Adapter lost every Deezer key that way on
// 2026-12-20 (#2124).
//
// So the desktop app reads /presets and /sources while the speaker is still
// stock, during the install, and leaves both answers on NAND next to the agent
// (PreinstallPresetsPath, PreinstallSourcesPath). The agent seeds the snapshot,
// the reflect file and the foreign-preset preservation from them before marge
// answers its first request. The files are write-once on the app side; the
// agent only reads them.

import (
	"log/slog"
	"os"
	"strings"
	"time"
)

const (
	preinstallPresetsPath = "/mnt/nv/streborn/preinstall-presets.xml"
	preinstallSourcesPath = "/mnt/nv/streborn/preinstall-sources.xml"
)

// PreinstallPresetsPath is where the install leaves the speaker's /presets
// answer from before STR. The desktop app writes the same path.
func PreinstallPresetsPath() string { return preinstallPresetsPath }

// PreinstallSourcesPath is where the install leaves the speaker's /sources
// answer from before STR.
func PreinstallSourcesPath() string { return preinstallSourcesPath }

// Preinstall is what the install recorded before STR touched the speaker.
type Preinstall struct {
	DeviceID string
	Presets  []Preset
	Sources  []Source
}

// LoadPreinstall reads the install's copies. ok is false when there is no
// presets copy or it holds no preset: then there is nothing to seed from. A
// missing or unreadable sources copy only leaves Sources empty.
func LoadPreinstall(presetsPath, sourcesPath string) (Preinstall, bool) {
	if presetsPath == "" {
		presetsPath = preinstallPresetsPath
	}
	if sourcesPath == "" {
		sourcesPath = preinstallSourcesPath
	}
	body, err := os.ReadFile(presetsPath)
	if err != nil {
		return Preinstall{}, false
	}
	ps, err := ParsePresetsXML(body)
	if err != nil || len(ps) == 0 {
		return Preinstall{}, false
	}
	out := Preinstall{Presets: ps}
	if sb, err := os.ReadFile(sourcesPath); err == nil {
		if id, srcs, err := parseSources(sb); err == nil {
			out.DeviceID, out.Sources = id, srcs
		}
	}
	return out, true
}

// SeedFromPreinstall writes the snapshot from the install's copy when the
// agent has none yet, and merges the account-linked sources it lists into the
// reflect file, so marge keeps advertising them from its very first answer.
// It never overwrites an existing snapshot: the earliest record is the one
// that counts, and the install's copy is earlier than anything Capture reads.
// Called once, synchronously, before marge serves.
func SeedFromPreinstall(pre Preinstall, snapPath, reflPath string, logger *slog.Logger) {
	if snapPath == "" {
		snapPath = defaultPath
	}
	if reflPath == "" {
		reflPath = reflectPath
	}
	if _, err := os.Stat(snapPath); err != nil {
		snap := Snapshot{
			CapturedAt: time.Now().Unix(),
			DeviceID:   pre.DeviceID,
			Presets:    pre.Presets,
			Sources:    pre.Sources,
		}
		snap.LostServices, snap.LostPresets = analyze(pre.Presets, pre.Sources)
		if err := write(snapPath, snap); err != nil {
			logger.Warn("box snapshot: the install's copy of the presets could not be written", "err", err)
		} else {
			logger.Info("box snapshot taken from the install's copy of the speaker's presets",
				"presets", len(pre.Presets), "lostServices", strings.Join(snap.LostServices, ","))
		}
	}
	add := append(reflectFromSources(pre.Sources), ReflectFromPresets(pre.Presets)...)
	if len(add) == 0 {
		return
	}
	if missingReflect(reflPath, add) {
		if err := MergeReflect(reflPath, add); err != nil {
			logger.Warn("reflect-sources seed from the install's copy failed", "err", err)
		} else {
			logger.Info("reflect-sources seeded from the install's copy", "count", len(add))
		}
	}
}

// missingReflect reports whether add holds an entry the reflect file at path
// does not, so a start that changes nothing costs no NAND write.
func missingReflect(path string, add []ReflectSource) bool {
	key := func(r ReflectSource) string {
		return strings.ToUpper(strings.TrimSpace(r.Source)) + "|" + strings.TrimSpace(r.Account)
	}
	have := map[string]bool{}
	for _, r := range LoadReflect(path) {
		have[key(r)] = true
	}
	for _, r := range add {
		if r.Source != "" && !have[key(r)] {
			return true
		}
	}
	return false
}
