package main

import (
	"testing"

	"github.com/JRpersonal/streborn/internal/spotify"
	"github.com/JRpersonal/streborn/internal/webui"
)

// Nothing is lost between what the other speakers said and what the Spotify
// manager gets.
func TestSpeakerAccounts(t *testing.T) {
	got := speakerAccounts(webui.SpotifySpeakers{Asked: 3, Answered: 2, Accounts: []webui.SpotifySpeakerAccount{
		{Account: "account-a", Plan: "premium", Active: true, Playing: true}}})
	want := spotify.SpeakerAccount{Account: "account-a", Plan: "premium", Active: true, Playing: true}
	if got.Asked != 3 || got.Answered != 2 || len(got.Accounts) != 1 || got.Accounts[0] != want {
		t.Fatalf("got %+v", got)
	}
}
