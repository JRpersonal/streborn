package webui

import (
	"testing"

	"github.com/JRpersonal/streborn/internal/presets"
)

func TestDeezerKeyWithoutAPictureGetsItsCover(t *testing.T) {
	key := func(source, kind, location, art string) presets.Preset {
		return presets.Preset{Type: presets.TypeNative, Art: art,
			Native: &presets.NativeItem{Source: source, ItemType: kind, Location: location}}
	}
	cases := []struct {
		name string
		key  presets.Preset
		want string
	}{
		{"playlist", key("DEEZER", "playlist", "1066729781", ""), "https://api.deezer.com/playlist/1066729781/image?size=big"},
		{"album", key("DEEZER", "album", "749618", ""), "https://api.deezer.com/album/749618/image?size=big"},
		{"a saved picture stays", key("DEEZER", "album", "749618", "https://x.example/a.jpg"), "https://x.example/a.jpg"},
		{"track", key("DEEZER", "track", "3135556", ""), ""},
		{"flow has no id", key("DEEZER", "playlist", "https://api.deezer.com/user/me/flow", ""), ""},
		{"another service", key("PANDORA", "playlist", "123", ""), ""},
		{"radio key", presets.Preset{Type: "radio", StreamURL: "http://s.example/x"}, ""},
	}
	for _, c := range cases {
		if got := withDeezerKeyArt([]presets.Preset{c.key})[0].Art; got != c.want {
			t.Errorf("%s: art = %q, want %q", c.name, got, c.want)
		}
	}
}
