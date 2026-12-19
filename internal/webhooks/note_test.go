package webhooks

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSanitizeNote(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", ""},
		{"Turns the lamp on", "Turns the lamp on"},
		{"  two\n\nlines\tand   gaps  ", "two lines and gaps"},
		{"<script>alert(1)</script>", "scriptalert(1)/script"},
		{"Küche: Licht an", "Küche: Licht an"},
		{"bidi\u202Eevil", "bidievil"},
		{"zero\u200Bwidth", "zerowidth"},
		{"bell\u0007end", "bell end"},
		{"\x00\x01", ""},
		{"bad\xffbyte", "badbyte"},
	}
	for _, c := range cases {
		if got := SanitizeNote(c.in); got != c.want {
			t.Errorf("SanitizeNote(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	long := strings.Repeat("ä", 200)
	if got := SanitizeNote(long); utf8.RuneCountInString(got) != NoteMaxRunes {
		t.Errorf("long note kept %d characters, want %d", utf8.RuneCountInString(got), NoteMaxRunes)
	}
	// A cut never leaves a space at the end.
	spaced := strings.Repeat("ab ", 60)
	if got := SanitizeNote(spaced); strings.HasSuffix(got, " ") || utf8.RuneCountInString(got) > NoteMaxRunes {
		t.Errorf("spaced note = %q (%d)", got, utf8.RuneCountInString(got))
	}
}

// Set cleans notes without changing the caller's Buttons map.
func TestSetCleansNotesOnACopy(t *testing.T) {
	s, err := Load("", nil)
	if err != nil {
		t.Fatal(err)
	}
	in := Config{Buttons: map[string]Trigger{"aux": {Action: Action{Enabled: true, URL: "http://192.0.2.1/", Note: " <b>x</b> "}}}}
	if err := s.Set(in); err != nil {
		t.Fatal(err)
	}
	if got := s.Get().Buttons["aux"].Note; got != "bx/b" {
		t.Fatalf("stored note = %q", got)
	}
	if in.Buttons["aux"].Note != " <b>x</b> " {
		t.Fatal("Set changed the caller's map")
	}
}
