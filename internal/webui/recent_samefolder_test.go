package webui

import (
	"testing"

	"github.com/JRpersonal/streborn/internal/presets"
	"github.com/JRpersonal/streborn/internal/recent"
)

func recentCardKeys(s *Server) []string {
	out := []string{}
	for _, e := range s.recent.All() {
		out = append(out, e.CardKey+"/"+e.Track)
	}
	return out
}

// #2315 (v1.12.1, ST10 pair): "94 albums" played from the Library, then key 2,
// which holds that folder, pressed a minute later. Recently played showed the
// folder twice in a row with the same song, because the Library card is keyed
// on the folder and the key's card on the key. A Spotify playlist started both
// ways was always one card. Now the folder is one card as well, under the way
// it was started last.
func TestLibraryFolderThenItsKeyIsOneRecentCard(t *testing.T) {
	s := queueSaveTestServer(t)
	s.recent = recent.New()
	// The desktop writes the server's UDN as discovery found it; the key keeps
	// the same folder, in whatever case the server spelled its UDN.
	libCard := recentCardCtx{key: "queue:uuid:abcd-ef01:64$1", name: "94 albums", url: "http://192.0.2.10/1.mp3"}
	key := folderKeyOn(2, "94 albums", "http://192.0.2.10/1.mp3", "http://192.0.2.10/2.mp3")
	key.Folder = &presets.FolderRef{ServerUDN: "uuid:ABCD-EF01", ContainerID: "64$1"}
	keyCard := slotQueueCard(2, key)
	keyCard.url = "http://192.0.2.10/1.mp3"

	s.recentNoteQueueCard(libCard, "audio/mpeg", 282)
	s.recentNoteQueueTrack("A Girl Like You", "Pat DiNizio")
	s.recentNoteQueueCard(keyCard, "audio/mpeg", 282)
	s.recentNoteQueueTrack("A Girl Like You", "Pat DiNizio")

	want := []string{keyCard.rowKey() + "/Pat DiNizio - A Girl Like You"}
	if got := recentCardKeys(s); len(got) != 1 || got[0] != want[0] {
		t.Fatalf("rows %v, want %v", got, want)
	}

	// The Library again: still one card, now the Library's.
	s.recentNoteQueueCard(libCard, "audio/mpeg", 282)
	if got := recentCardKeys(s); len(got) != 1 || got[0] != libCard.key+"/Pat DiNizio - A Girl Like You" {
		t.Fatalf("rows %v, want the one card under %q", got, libCard.key)
	}
}

// Another folder, or a key that holds another folder, stays its own card.
func TestOtherFoldersStayTheirOwnRecentCards(t *testing.T) {
	s := queueSaveTestServer(t)
	s.recent = recent.New()
	lib := recentCardCtx{key: "queue:uuid:abcd-ef01:64$1", name: "94 albums"}
	other := folderKeyOn(3, "Rush", "http://192.0.2.10/r1.mp3")
	other.Folder = &presets.FolderRef{ServerUDN: "uuid:abcd-ef01", ContainerID: "64$2"}

	s.recentNoteQueueCard(lib, "audio/mpeg", 0)
	s.recentNoteQueueTrack("One", "")
	s.recentNoteQueueCard(slotQueueCard(3, other), "audio/mpeg", 0)
	s.recentNoteQueueTrack("Two", "")
	s.recentNoteQueueCard(recentCardCtx{key: "queue:uuid:abcd-ef01:64$3", name: "Third"}, "audio/mpeg", 0)

	if got := recentCardKeys(s); len(got) != 3 {
		t.Fatalf("rows %v, want three cards", got)
	}
}

// Two keys of the same name that never kept their folder are tagged by the
// name, which does not prove they hold the same folder: two cards.
func TestTwoKeysOfTheSameNameStayTwoRecentCards(t *testing.T) {
	s := queueSaveTestServer(t)
	s.recent = recent.New()
	a := folderKeyOn(2, "Favourites", "http://192.0.2.10/a.mp3")
	b := folderKeyOn(3, "Favourites", "http://192.0.2.10/b.mp3")

	s.recentNoteQueueCard(slotQueueCard(2, a), "audio/mpeg", 0)
	s.recentNoteQueueTrack("A", "")
	s.recentNoteQueueCard(slotQueueCard(3, b), "audio/mpeg", 0)
	s.recentNoteQueueTrack("B", "")

	if got := recentCardKeys(s); len(got) != 2 {
		t.Fatalf("rows %v, want two cards", got)
	}
}

// The tag a Library card names is the tag the key holding that folder files
// its rows under, also for the phone page's older "folder:" key.
func TestRecentFolderTagMatchesTheKeysTag(t *testing.T) {
	s := queueSaveTestServer(t)
	key := folderKeyOn(2, "Jazz", "http://192.0.2.10/j.mp3")
	key.Folder = &presets.FolderRef{ServerUDN: "uuid:abcd-ef01", ContainerID: "64$1"}
	_, want, _ := slotFolderCardSlot(slotFolderRecentKey(2, key))
	for _, k := range []string{"queue:uuid:abcd-ef01:64$1", "queue:uuid:ABCD-EF01:64$1", "folder:abcd-ef01/64$1"} {
		if got := s.recentFolderTag(k); got != want {
			t.Fatalf("recentFolderTag(%q) = %q, want %q", k, got, want)
		}
	}
	for _, k := range []string{"queue:slot:2", "http://192.0.2.10/j.mp3", "spotify:playlist:x", ""} {
		if got := s.recentFolderTag(k); got != "" {
			t.Fatalf("recentFolderTag(%q) = %q, want none", k, got)
		}
	}
}
