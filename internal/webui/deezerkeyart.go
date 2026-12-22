package webui

import (
	"strings"

	"github.com/JRpersonal/streborn/internal/presets"
)

// withDeezerKeyArt gives a Deezer key without a stored picture the cover of
// its playlist or album.
//
// A key saved through STR carries the picture the speaker reported at the
// time. A key the speaker had before STR came along is taken over from its own
// preset list, which names no picture, so the same playlist showed its cover
// on one speaker and a bare letter on the next (user mail 2026-12-22).
// Deezer serves the cover under a fixed public address built from the id the
// key already holds; the apps load it like any station logo. Filled in when
// the keys are read, never written to the store: nothing to migrate, and a
// picture saved later wins.
func withDeezerKeyArt(keys []presets.Preset) []presets.Preset {
	for i := range keys {
		p := &keys[i]
		if p.Art == "" && p.IsNative() {
			p.Art = deezerCover(p.Native)
		}
	}
	return keys
}

// deezerCover is the public cover address of a Deezer playlist or album, ""
// for anything else (a track has no such address, "user/me/flow" no id).
func deezerCover(item *presets.NativeItem) string {
	kind := strings.ToLower(item.ItemType)
	if presets.NormalizeNativeSource(item.Source) != deezerSource || (kind != "playlist" && kind != "album") ||
		item.Location == "" || strings.Trim(item.Location, "0123456789") != "" {
		return ""
	}
	return "https://api.deezer.com/" + kind + "/" + item.Location + "/image?size=big"
}
