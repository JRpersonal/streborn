package main

import "testing"

func TestCapitalizeKeepsBrandsWithALowerCaseFirstLetter(t *testing.T) {
	cases := map[string]string{
		"iHeartRadio sign-in no longer loops": "iHeartRadio sign-in no longer loops",
		"iPhone users see the key":            "iPhone users see the key",
		"a speaker keeps its volume":          "A speaker keeps its volume",
		"pandora shows the album":             "Pandora shows the album",
		"x":                                   "X",
		"":                                    "",
	}
	for in, want := range cases {
		if got := capitalize(in); got != want {
			t.Errorf("capitalize(%q) = %q, want %q", in, got, want)
		}
	}
}
