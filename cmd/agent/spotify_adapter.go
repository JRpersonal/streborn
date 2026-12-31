// spotifyEngine adapts the go-librespot manager (internal/spotify) to the
// webui.SpotifyEngine interface and its optional sub-interfaces, so main.go
// wires the whole Spotify control plane with one webui.WithSpotify call.
//
// Most methods forward 1:1. The three that do not (Play, Streaming, Skip)
// carry the glue that used to live in closures in main.go, with the reasoning
// kept next to the code.

package main

import (
	"context"
	"net/http"
	"time"

	"github.com/JRpersonal/streborn/internal/spotify"
	"github.com/JRpersonal/streborn/internal/webui"
)

type spotifyEngine struct {
	m *spotify.Manager
}

// The adapter implements the base interface and every optional
// sub-interface, so every Spotify field of the server is set on the speaker,
// exactly as the per-field options set them before.
var (
	_ webui.SpotifyEngine          = (*spotifyEngine)(nil)
	_ webui.SpotifyCredentialSync  = (*spotifyEngine)(nil)
	_ webui.SpotifyLoginForget     = (*spotifyEngine)(nil)
	_ webui.SpotifyStatusPages     = (*spotifyEngine)(nil)
	_ webui.SpotifyEngineLifecycle = (*spotifyEngine)(nil)
	_ webui.SpotifyRemoteKeys      = (*spotifyEngine)(nil)
	_ webui.SpotifyPlayModeReader  = (*spotifyEngine)(nil)
	_ webui.SpotifyTrackClock      = (*spotifyEngine)(nil)
	_ webui.SpotifyLibrary         = (*spotifyEngine)(nil)
	_ webui.SpotifyLikedReader     = (*spotifyEngine)(nil)
	_ webui.SpotifyRecallRecovery  = (*spotifyEngine)(nil)
	_ webui.SpotifyStartingAccount = (*spotifyEngine)(nil)
	_ webui.SpotifyPauseKeeper     = (*spotifyEngine)(nil)
	_ webui.SpotifyAttachClock     = (*spotifyEngine)(nil)
	_ webui.SpotifyMetaRetry       = (*spotifyEngine)(nil)

	_ webui.SpotifyKeyAccountRefusal = (*spotifyEngine)(nil)
	_ webui.SpotifyKeyAccountBusy    = (*spotifyEngine)(nil)
	_ webui.SpotifyAccountElsewhere  = (*spotifyEngine)(nil)
	_ webui.SpotifyKeySaveCheck      = (*spotifyEngine)(nil)
	_ webui.SpotifyKeyAccountLogin   = (*spotifyEngine)(nil)
)

// webui.SpotifyKeyAccountLogin
func (e *spotifyEngine) KeyAccountWithoutLogin(account, uri string) (string, bool) {
	return e.m.KeyAccountWithoutLogin(account, uri)
}

// webui.SpotifyKeyAccountLogin
func (e *spotifyEngine) KeyNeedsItsLogin(account, uri string) (string, bool) {
	return e.m.KeyNeedsItsLogin(account, uri)
}

// webui.SpotifyKeySaveCheck
func (e *spotifyEngine) KeySaveBlock(account, uri string) string {
	return e.m.KeySaveBlock(account, uri)
}

// webui.SpotifyKeyAccountRefusal
func (e *spotifyEngine) KeyAccountRefusedSince(t time.Time) (string, bool) {
	return e.m.KeyAccountRefusedSince(t)
}

// webui.SpotifyMetaRetry
func (e *spotifyEngine) MetaRetry(ctx context.Context, uri string) (cover, title string, retry bool) {
	return e.m.PlaylistMetaRetry(ctx, uri)
}

// webui.SpotifyKeyAccountBusy
func (e *spotifyEngine) KeyAccountBusySince(t time.Time) (string, string, bool) {
	return e.m.KeyAccountBusySince(t)
}
func (e *spotifyEngine) BusyCheckEnabled() bool            { return e.m.BusyCheckEnabled() }
func (e *spotifyEngine) SetBusyCheckEnabled(on bool) error { return e.m.SetBusyCheckEnabled(on) }

// webui.SpotifyAccountElsewhere
func (e *spotifyEngine) AccountTakenOverSince(t time.Time) (string, bool) {
	return e.m.AccountTakenOverSince(t)
}
func (e *spotifyEngine) Elsewhere(ctx context.Context) webui.SpotifyElsewhere {
	return webui.SpotifyElsewhere(e.m.Elsewhere(ctx))
}

// webui.SpotifyAttachClock
func (e *spotifyEngine) LastSinkAttach() (time.Time, bool) { return e.m.LastSinkAttach() }

// webui.SpotifyPauseKeeper
func (e *spotifyEngine) PauseForUser(ctx context.Context)            { e.m.PauseForUser(ctx) }
func (e *spotifyEngine) SpeakerPaused(at time.Time)                  { e.m.SpeakerPaused(at) }
func (e *spotifyEngine) ResumeForUser(ctx context.Context) (ok bool) { return e.m.ResumeForUser(ctx) }
func (e *spotifyEngine) PauseStands() bool                           { return e.m.PauseStands() }

func (e *spotifyEngine) SwitchedAway(ctx context.Context)                   { e.m.SwitchedAway(ctx) }
func (e *spotifyEngine) UserStopped(ctx context.Context, reason string)     { e.m.UserStopped(ctx, reason) }
func (e *spotifyEngine) ServeStream(w http.ResponseWriter, r *http.Request) { e.m.ServeOgg(w, r) }

func (e *spotifyEngine) Play(ctx context.Context, uri, account string, shuffle, repeat bool) error {
	return e.m.PlayAccount(ctx, uri, account, spotify.PlayOptions{Shuffle: shuffle, Repeat: repeat})
}

func (e *spotifyEngine) CurrentUser(ctx context.Context) string { return e.m.CurrentUsername(ctx) }
func (e *spotifyEngine) StartingAccount() string                { return e.m.StartingAccount() }
func (e *spotifyEngine) PlayingContext() string                 { return e.m.PlayingContext() }
func (e *spotifyEngine) Shuffling(ctx context.Context) bool     { return e.m.ShufflingContext(ctx) }
func (e *spotifyEngine) Repeating(ctx context.Context) bool     { return e.m.RepeatingContext(ctx) }

func (e *spotifyEngine) Meta(ctx context.Context, uri string) (cover, title string) {
	return e.m.PlaylistMeta(ctx, uri)
}

// Streaming must mean audio is actually flowing, not merely that the box
// holds the connection open: a stalled sink (attached, zero audio pages) used
// to satisfy the recall verify, so a failed Spotify recall reported success
// while the user stared at a spinner until the box timed out (field
// 2026-07-27). A stall counts as not-streaming so the verify keeps working on
// it and the failure becomes visible.
func (e *spotifyEngine) Streaming() bool {
	return e.m.Streaming() && !e.m.StreamStalled()
}

// Skip arms the skip-cut first, so the boundary this skip produces drops the
// old track's unsent tail instead of playing it out.
func (e *spotifyEngine) Skip(ctx context.Context, forward bool) error {
	e.m.NoteSkip()
	if forward {
		return e.m.Next(ctx)
	}
	return e.m.Prev(ctx)
}

func (e *spotifyEngine) SkipBoundary() time.Time { return e.m.LastSkipBoundary() }

// ArmRecallCut and BoundaryStaleKB form the recall boundary cut: armed with
// SetRecalling so a preset re-press never feeds the box the old track's audio
// during the load preamble; the stale-KB probe lets the recall re-push stand
// down when the cut kept the box clean.
func (e *spotifyEngine) ArmRecallCut()                      { e.m.ArmRecallCut() }
func (e *spotifyEngine) BoundaryStaleKB() int64             { return e.m.LastBoundaryStaleKB() }
func (e *spotifyEngine) Ready() bool                        { return e.m.Ready() }
func (e *spotifyEngine) CanRecall(ctx context.Context) bool { return e.m.CanRecall(ctx) }
func (e *spotifyEngine) PremiumRequiredFor(account, uri string) (bool, string) {
	return e.m.PremiumRequiredForKeyWhy(account, uri)
}
func (e *spotifyEngine) SetRecalling() { e.m.SetRecalling() }
func (e *spotifyEngine) HoldKeyRefusal(account, uri string) func() {
	return e.m.HoldKeyRefusal(account, uri)
}
func (e *spotifyEngine) SuppressActivate(d time.Duration)     { e.m.SuppressActivate(d) }
func (e *spotifyEngine) ExpectReattach(window time.Duration)  { e.m.ExpectReattach(window) }
func (e *spotifyEngine) HoldSpeaker(max time.Duration) func() { return e.m.HoldSpeaker(max) }

// webui.SpotifyCredentialSync
func (e *spotifyEngine) ExportCred() ([]byte, error) { return e.m.ExportCredential() }
func (e *spotifyEngine) ImportCred(ctx context.Context, data []byte) error {
	return e.m.ImportCredential(ctx, data)
}

// webui.SpotifyCredentialStore
func (e *spotifyEngine) ExportAllCreds(withData bool) []webui.SpotifyAccountLogin {
	all := e.m.ExportAllCredentials(withData)
	out := make([]webui.SpotifyAccountLogin, 0, len(all))
	for _, c := range all {
		out = append(out, webui.SpotifyAccountLogin{Username: c.Username, Data: c.Data, Active: c.Active, Name: c.Name, Plan: c.Plan})
	}
	return out
}
func (e *spotifyEngine) ImportStoredCred(ctx context.Context, data []byte, name string) (bool, bool, error) {
	res, err := e.m.ImportStoredCredential(ctx, data, name)
	if spotify.IsCredentialRejected(err) {
		return false, false, webui.ErrSpotifyCredentialRejected
	}
	return res.Active, res.Unchanged, err
}

// speakerAccounts hands what the other speakers said (webui) to the Spotify
// manager.
func speakerAccounts(got webui.SpotifySpeakers) spotify.SpeakerAccounts {
	out := spotify.SpeakerAccounts{Asked: got.Asked, Answered: got.Answered}
	for _, a := range got.Accounts {
		out.Accounts = append(out.Accounts, spotify.SpeakerAccount{Account: a.Account, Plan: a.Plan, Active: a.Active, Playing: a.Playing})
	}
	return out
}

// webui.SpotifyLoginForget
func (e *spotifyEngine) ForgetLogins() (int, bool, error) {
	res, err := e.m.ForgetLogins()
	return res.Accounts, res.EngineRestarted, err
}

func (e *spotifyEngine) ForgetLogin(account string) (bool, bool, error) {
	res, err := e.m.ForgetLogin(account)
	return res.Removed, res.EngineRestarted, err
}

// webui.SpotifyStatusPages
func (e *spotifyEngine) ServeInfo(w http.ResponseWriter, r *http.Request)    { e.m.ServeInfo(w, r) }
func (e *spotifyEngine) ServeQuality(w http.ResponseWriter, r *http.Request) { e.m.ServeQuality(w, r) }

// webui.SpotifyEngineLifecycle
func (e *spotifyEngine) Reload() bool { return e.m.ReloadBinary() }
func (e *spotifyEngine) Stop() bool   { return e.m.StopEngine() }

// webui.SpotifyRemoteKeys
func (e *spotifyEngine) HeardPrev(ctx context.Context) (bool, error) { return e.m.HeardPrev(ctx) }
func (e *spotifyEngine) ToggleShuffle(ctx context.Context) (bool, error) {
	return e.m.ToggleShuffle(ctx)
}
func (e *spotifyEngine) CycleRepeat(ctx context.Context) (string, error) {
	return e.m.CycleRepeat(ctx)
}

// webui.SpotifyPlayModeReader
func (e *spotifyEngine) PlayModes(ctx context.Context) (bool, string, error) {
	return e.m.PlayModes(ctx)
}

// webui.SpotifyTrackClock
func (e *spotifyEngine) TrackClock(ctx context.Context) (time.Duration, time.Duration, bool) {
	return e.m.TrackClock(ctx)
}

// webui.SpotifyLibrary
func (e *spotifyEngine) LikeCurrentTrack(ctx context.Context) (webui.SpotifyLikedTrack, error) {
	return likedResult(e.m.LikeCurrentTrack(ctx))
}

func (e *spotifyEngine) UnlikeCurrentTrack(ctx context.Context) (webui.SpotifyLikedTrack, error) {
	return likedResult(e.m.UnlikeCurrentTrack(ctx))
}

// webui.SpotifyLikedReader
func (e *spotifyEngine) CurrentTrackLiked(ctx context.Context) (webui.SpotifyLikedTrack, bool, error) {
	tr, liked, err := e.m.CurrentTrackLiked(ctx)
	out, err := likedResult(tr, err)
	return out, liked, err
}

// likedResult carries a save or a removal over the seam, with the reason
// word for a failure.
func likedResult(tr spotify.LikedTrack, err error) (webui.SpotifyLikedTrack, error) {
	out := webui.SpotifyLikedTrack{URI: tr.URI, Name: tr.Name, Repeat: tr.Repeat}
	if err != nil {
		return out, &webui.SpotifyLikeError{Reason: spotify.LikeFailureReason(err), Err: err}
	}
	return out, nil
}

// webui.SpotifyRecallRecovery
func (e *spotifyEngine) HoldsContext(ctx context.Context, uri string) bool {
	return e.m.HoldsContext(ctx, uri)
}
