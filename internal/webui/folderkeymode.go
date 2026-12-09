package webui

import (
	"strings"

	"github.com/JRpersonal/streborn/internal/presets"
)

// A folder key keeps the shuffle and repeat it was saved with (#2269).
//
// A folder key used to start with the speaker's sticky play mode, the last
// one picked in the Library, so the mode a key played with changed whenever
// the Library's did, and its Recently-played card could play the folder one
// way while the key played it another. Asked for in #2269 ("STR App needs to
// use whatever repeat setting was saved to the key"), decided by Jens: the
// key keeps the mode. The Library's "Save to key" sends its shuffle and repeat
// along, a hold-to-save of the folder that plays takes the mode it plays with,
// and every press of the key starts the folder that way (folderKeyPlayMode).
// The stored repeat is the one the Library showed; a folder of several tracks
// saved with Repeat-one plays on a loop as a whole (Repeat-all).
//
// A key saved before this carries no repeat_mode and plays exactly as before.

// normalizeKeyRepeatMode is the stored form of a key's repeat: "off", "all" or
// "one", and "" for anything else, which leaves the key on the sticky mode.
func normalizeKeyRepeatMode(m string) string {
	switch strings.ToLower(strings.TrimSpace(m)) {
	case "off":
		return "off"
	case "all":
		return "all"
	case "one":
		return "one"
	}
	return ""
}

// keyRepeatMode is the repeat a folder key was saved with; ok is false for a
// key that keeps no mode of its own.
func keyRepeatMode(p presets.Preset) (repeatMode, bool) {
	m := normalizeKeyRepeatMode(p.RepeatMode)
	if p.Type != presets.TypeQueue || m == "" {
		return repeatOff, false
	}
	return parseRepeat(m), true
}
