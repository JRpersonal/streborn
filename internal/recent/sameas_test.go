package recent

import (
	"strings"
	"testing"
)

// sameFolder treats every "queue:" key as the one folder, the way the agent's
// matcher treats a Library card and the key card of the folder it holds.
func sameFolder(key string) bool { return strings.HasPrefix(key, "queue:") }

// #2315: a folder played from the Library and then from the key that holds it
// was listed twice in a row, a minute apart. The newer way in takes over the
// card, with its key and card fields, and the song stays one row.
func TestAddSameAsFoldsTheSameFolderStartedAnotherWay(t *testing.T) {
	s := New()
	s.Add(Entry{Source: "upnp", CardKey: "queue:uuid:abc:64$1", CardName: "94 albums", CardURL: "http://192.0.2.10/1.mp3", Mime: "audio/mpeg", DurationSec: 282})
	s.Add(Entry{Source: "upnp", CardKey: "queue:uuid:abc:64$1", CardName: "94 albums", Track: "Pat DiNizio - A Girl Like You"})

	s.AddSameAs(Entry{Source: "upnp", CardKey: "queue:slot:2:1a2b3c4d", CardName: "94 albums (key)", CardURL: "http://192.0.2.10/1.mp3", Mime: "audio/mpeg", DurationSec: 282}, sameFolder)
	s.Add(Entry{Source: "upnp", CardKey: "queue:slot:2:1a2b3c4d", CardName: "94 albums (key)", Track: "Pat DiNizio - A Girl Like You"})

	eq(t, rows(s), []string{"queue:slot:2:1a2b3c4d/Pat DiNizio - A Girl Like You"})
	if got := s.All()[0].CardName; got != "94 albums (key)" {
		t.Fatalf("card name %q, want the newer start's", got)
	}

	// And back: the Library start after the key start is the same card again.
	s.AddSameAs(Entry{Source: "upnp", CardKey: "queue:uuid:abc:64$1", CardName: "94 albums"}, sameFolder)
	eq(t, rows(s), []string{"queue:uuid:abc:64$1/Pat DiNizio - A Girl Like You"})
}

// A run of several songs moves as a whole, and an older session of the same
// folder further back goes, so the folder stays one card.
func TestAddSameAsKeepsOneRunPerFolder(t *testing.T) {
	s := New()
	s.Add(Entry{Source: "upnp", CardKey: "queue:slot:2:aa", Track: "Old song"})
	s.Add(Entry{Source: "radio", CardKey: "swr3", Track: "Epic"})
	s.Add(Entry{Source: "upnp", CardKey: "queue:uuid:abc:1", Track: "One"})
	s.Add(Entry{Source: "upnp", CardKey: "queue:uuid:abc:1", Track: "Two"})

	s.AddSameAs(Entry{Source: "upnp", CardKey: "queue:slot:2:aa"}, sameFolder)
	eq(t, rows(s), []string{"swr3/Epic", "queue:slot:2:aa/One", "queue:slot:2:aa/Two"})
}

// Not straight after: the older session is dropped and the new one starts at
// the end, like a station that comes back.
func TestAddSameAsDropsAnOlderSessionFurtherBack(t *testing.T) {
	s := New()
	s.Add(Entry{Source: "upnp", CardKey: "queue:uuid:abc:1", Track: "One"})
	s.Add(Entry{Source: "radio", CardKey: "swr3", Track: "Epic"})

	s.AddSameAs(Entry{Source: "upnp", CardKey: "queue:slot:2:aa"}, sameFolder)
	eq(t, rows(s), []string{"swr3/Epic", "queue:slot:2:aa/"})
}

// Without a matcher, or for a key the matcher does not claim, nothing changes:
// two different folders stay two cards.
func TestAddSameAsLeavesOtherCardsAlone(t *testing.T) {
	s := New()
	s.Add(Entry{Source: "upnp", CardKey: "queue:uuid:abc:1", Track: "One"})
	s.AddSameAs(Entry{Source: "upnp", CardKey: "queue:uuid:abc:2"}, func(string) bool { return false })
	s.AddSameAs(Entry{Source: "upnp", CardKey: "queue:uuid:abc:3"}, nil)
	eq(t, rows(s), []string{"queue:uuid:abc:1/One", "queue:uuid:abc:2/", "queue:uuid:abc:3/"})
}
