package oled

// The saved-songs notices on the panel (#2686): the remote's thumbs up key
// kept the playing radio or library song, found nothing to keep, or a thumbs
// down took the last save back. They share the shuffle and repeat kind, so a
// quick up and down reads as one notice changing.

// SongSaved: the playing song went into the saved songs. label is
// "Artist, Title", cut to one line.
func SongSaved(label string) Notice {
	if label == "" {
		label = "Saved songs"
	}
	return keyNotice(NoticePlayMode, iconHeart, 0, "SAVED", label, playModeNoticeHold, 2)
}

// NoSongInfo: the station or the file names no song, so there was nothing
// to save.
func NoSongInfo() Notice {
	return keyNotice(NoticePlayMode, iconKeyX, 0, "NO SONG INFO", "Nothing to save", playModeNoticeHold, 2)
}

// SongRemoved: a thumbs down took the last saved song back.
func SongRemoved() Notice {
	return keyNotice(NoticePlayMode, iconHeartOff, 0, "REMOVED", "From saved songs", playModeNoticeHold, 2)
}
