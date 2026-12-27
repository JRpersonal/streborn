package webui

import (
	"context"
	"net/http"
	"time"

	"github.com/JRpersonal/streborn/anonymise"
	"github.com/JRpersonal/streborn/internal/presets"
)

// spotifyGateTimeout bounds the pre-wake probe. CanRecall is a local
// go-librespot /status read plus an on-disk credential check, so it answers in
// milliseconds on a healthy box; the timeout only stops a wedged sidecar from
// holding a preset press.
const spotifyGateTimeout = 4 * time.Second

// keyLoginMissingReason is the reason of a spotify-key-account-no-login
// refusal whose key does not hold its account's own list. The apps then use
// the words of the key-login-missing note.
const keyLoginMissingReason = "login-missing"

// recallRefusedBeforeWake answers every precondition for a preset recall that
// can be settled without the speaker, writes the refusal itself, and reports
// whether the caller must stop. It also performs the legacy-preset heal, which
// is why it takes a pointer.
//
// It runs BEFORE the speaker is woken, and that ordering is the whole point.
//
// The firmware resumes whatever it last played when it is powered on, so the
// wake that a recall performs restarts that station a second or so before the
// recall is even evaluated. When the recall was then refused, the user had
// pressed key 1, seen an error on key 1, and was listening to key 6 (#948).
// Two releases tried to stop the resumed station again afterwards and both
// lost the race, because the box answers the stop with an HTTP 200 whether or
// not the audio actually stopped. None of these three checks needs an awake
// speaker: an empty track list and an unreplayable saved URI are fields on the
// preset, the engine handle is local state, CanRecall probes the sidecar on
// loopback and reads a file, and the account type is already known. Asked
// here, a doomed recall never sends `sys power`, so there is nothing to undo.
//
// Anything added here must be answerable with the box asleep. A check that
// needs the speaker belongs after the wake, where it always did.
func (s *Server) recallRefusedBeforeWake(w http.ResponseWriter, slot int, pp *presets.Preset) bool {
	ref := s.recallRefusal(slot, pp)
	if ref != nil {
		writePlayRefusal(w, ref)
	}
	return ref != nil
}

// recallRefusal is recallRefusedBeforeWake without the wire: it returns the
// refusal, or nil when the recall may go on to wake the speaker. The service
// behind POST /api/play/<slot> and every in-process recall ask here.
func (s *Server) recallRefusal(slot int, pp *presets.Preset) *playRefusal {
	p := *pp
	// A saved folder with nothing left in it cannot play either, and the
	// check is the length of a slice.
	if p.Type == "queue" && len(presetItemsToQueue(p.Items)) == 0 {
		s.logger.Warn("preset recall (app): the saved folder has no playable tracks, not waking the speaker", "slot", slot)
		return textRefusal(http.StatusUnprocessableEntity, "preset has no playable tracks")
	}
	// A song key on a file of this speaker's USB stick that the speaker cannot
	// play (sample rate above 48 kHz, usbhires.go): refused before the wake.
	// Only a stick URL costs a header read; every other key passes at once.
	if p.Type != "queue" && p.Type != "spotify" {
		if ref := s.usbHiResRefusal(usbLoopbackURL(p.StreamURL), p.Name, slot); ref != nil {
			return ref
		}
	}
	// Heal a legacy mis-saved Spotify preset before recall: older versions could
	// store a Spotify selection as a non-spotify preset whose stream URL encoded
	// the Spotify container (e.g. /playback/container/<base64 spotify:...>). The
	// radio path would then stream-proxy a scheme-less URL and the box would get
	// nothing, which is the "Service not available" recall failure (#45/#105).
	// Recover the URI and route to the Spotify path; if it is a Spotify stream
	// with no recoverable URI, tell the user to re-save instead of pushing a
	// doomed /stream/<slot>.
	if p.Type != "spotify" && p.StreamURL != "" && !isHTTPURL(p.StreamURL) {
		if uri := legacySpotifyURI(p.StreamURL); uri != "" {
			p.Type, p.URI = "spotify", uri
			s.logger.Info("preset recall: healed legacy spotify preset", "slot", slot, "uri", uri)
		} else if looksLikeSpotifyStreamURL(p.StreamURL) {
			s.logger.Warn("preset recall: spotify preset has no replayable URI", "slot", slot, "url", p.StreamURL)
			return jsonRefusal(http.StatusUnprocessableEntity, map[string]any{
				"error": "This Spotify preset was saved in an older version and can't be replayed. Please open the playlist and save it to the preset again.",
				"code":  "spotify-preset-unreplayable",
				"slot":  slot, "name": p.Name,
			})
		}
	}
	*pp = p
	if p.Type != "spotify" || p.URI == "" {
		return nil
	}
	return s.spotifyStartRefusal(slot, p)
}

// spotifyStartRefusal answers the preconditions of a Spotify start that need no
// speaker: an engine, a login it can use, and Premium. A key's recall
// (slot 1..12) and an app's start without a key (slot 0, POST
// /api/spotify/play) ask the same. A key's answer names the slot and the
// key's name, exactly as before; slot 0 names the URI and always carries a
// code.
func (s *Server) spotifyStartRefusal(slot int, p presets.Preset) *playRefusal {
	where := func(body map[string]any) map[string]any {
		if slot > 0 {
			body["slot"], body["name"] = slot, p.Name
			return body
		}
		body["uri"] = p.URI
		if p.Name != "" {
			body["name"] = p.Name
		}
		return body
	}
	what := "A Spotify preset needs"
	if slot == 0 {
		what = "Playing Spotify on this speaker needs"
	}
	if s.spotifyPlay == nil {
		s.logger.Warn("spotify preset recall (app): Spotify not configured on this box, not waking the speaker", "slot", slot)
		body := map[string]any{"error": "Spotify not configured"}
		if slot == 0 {
			body["code"] = "spotify-no-engine"
		}
		return jsonRefusal(http.StatusServiceUnavailable, where(body))
	}
	// The engine binary is not on the speaker (an update that was cut off
	// before it put the engine back): no press can play until it returns.
	// Without this the start waited out the engine's cold start and two
	// logins, 43 seconds in the field, before it said so (#2694).
	if spotifyEngineMissing() {
		s.logger.Info("spotify preset recall (app): the Spotify engine is not on this speaker, not waking it", "slot", slot)
		return jsonRefusal(http.StatusUnprocessableEntity, where(map[string]any{
			"error": "The Spotify engine is missing on this speaker. Run the speaker update again in the STR app and it comes back.",
			"code":  "spotify-engine-missing",
		}))
	}
	// A speaker that has never been logged into Spotify AND holds no live
	// session has no way for go-librespot to start playback on its own, so the
	// recall would silently do nothing (#45 Pierre: saved preset account="" and
	// go-librespot not running). Tell the user how to fix it instead of
	// optimistically reporting "playing" and failing in the background. Gate on
	// CanRecall (live session OR persisted credential), NOT a persisted
	// credential alone: a box with a live-but-never-persisted zeroconf session
	// plays Spotify fine yet reports not-logged-in, and gating on the credential
	// alone wrongly refused its recall (Patrick, ST10, 2026-06-24).
	//
	// The context is detached and short (#252 in spirit): the caller's request
	// may be cancelled by an impatient app, and a cancelled probe would
	// misreport a logged-in speaker as "not picked in Spotify yet".
	if s.spotifyCanRecall != nil {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(context.Background()), spotifyGateTimeout)
		ok := s.spotifyCanRecall(ctx)
		cancel()
		if !ok {
			s.logger.Info("spotify preset recall (app): speaker not logged into Spotify, not waking it", "slot", slot)
			// STR plays Spotify through this speaker as a Spotify Connect receiver
			// (the go-librespot sidecar), not via any Bose account link. The
			// speaker has to be picked in Spotify once so it stores a credential.
			// The desktop app branches on the code, so this wording is free to be
			// the accurate, non-Bose-linking instruction.
			return jsonRefusal(http.StatusUnprocessableEntity, where(map[string]any{
				"error": what + " two things: a Spotify Premium account, and this speaker picked once in Spotify. In the Spotify app on a device on the same Wi-Fi, tap the Connect/devices icon, choose the entry for this speaker ending in (STR), and play any track. A free Spotify account cannot pick that entry.",
				"code":  "spotify-not-logged-in",
			}))
		}
	}
	// A key that holds its account's own list (Liked Songs, a collection) while
	// the speaker holds no login of that account: under the logged-in account
	// it would play that person's list, so it does not play at all, and the
	// answer says whose login is missing (discussion #1077, issue 38).
	if s.spotifyKeyAccountWithoutLogin != nil && p.Account != "" {
		if name, missing := s.spotifyKeyAccountWithoutLogin(p.Account, p.URI); missing {
			s.logger.Info("spotify preset recall (app): the key holds its account's own list and the speaker has no login of that account, not waking the speaker",
				"slot", slot, "account", anonymise.MaskAccount(p.Account), "named", name != "")
			body := map[string]any{
				"error": "This key holds its Spotify account's own list, and that account's login is not on this speaker. Pick this speaker's entry ending in (STR) once in the Spotify app with that account.",
				"code":  "spotify-key-account-no-login",
			}
			if name != "" {
				body["account"] = name
			}
			return jsonRefusal(http.StatusUnprocessableEntity, where(body))
		}
	}
	// Any other list, the same missing login, and no account on the speaker
	// that is known to play the key instead: starting it would only end in
	// Spotify's refusal of an account the key has nothing to do with (#1587).
	// The same code, so every app names the missing account; reason tells the
	// list is not the point. Before the plan gate, which judges the logged-in
	// account.
	if s.spotifyKeyNeedsItsLogin != nil && p.Account != "" {
		if name, missing := s.spotifyKeyNeedsItsLogin(p.Account, p.URI); missing {
			s.logger.Info("spotify preset recall (app): the key's account has no login on this speaker and no account on it can play the key, not waking the speaker",
				"slot", slot, "account", anonymise.MaskAccount(p.Account), "named", name != "")
			body := map[string]any{
				"error":  "The Spotify account this was saved with is not signed in on this speaker, and the account that is cannot play it. Pick this speaker's entry ending in (STR) once in the Spotify app with that account.",
				"code":   "spotify-key-account-no-login",
				"reason": keyLoginMissingReason,
			}
			if name != "" {
				body["account"] = name
			}
			return jsonRefusal(http.StatusUnprocessableEntity, where(body))
		}
	}
	// A free/open Spotify account cannot do the autonomous on-demand playback a
	// recall needs (it can only play when the phone app drives it), so the
	// recall would silently fail. Tell the user it needs Premium instead (#45).
	// Asked for the key's own account: a key another account saved switches to
	// that account before it plays, so the logged-in account's plan must not
	// refuse it (#1947).
	required, why := false, ""
	if s.spotifyPremiumRequired != nil {
		required, why = s.spotifyPremiumRequired(p.Account, p.URI)
	}
	if required {
		// account and why are the evidence a bundle needs to tell which
		// account the verdict was about (#1947): the key's own account, masked
		// like every other account in the log, and the case that decided.
		s.logger.Info("spotify preset recall (app): account is free/open, recall needs Premium, not waking the speaker",
			"slot", slot, "account", anonymise.MaskAccount(p.Account), "why", why)
		msg := "The Spotify account on this speaker is a free account. Spotify presets only play with Spotify Premium."
		if slot == 0 {
			msg = "The Spotify account on this speaker is a free account. Playlists and albums only start on the speaker with Spotify Premium."
		}
		return jsonRefusal(http.StatusUnprocessableEntity, where(map[string]any{
			"error": msg,
			"code":  "spotify-premium-required",
		}))
	}
	return nil
}
