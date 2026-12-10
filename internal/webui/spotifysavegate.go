package webui

import (
	"context"
	"net/http"
	"strings"

	"github.com/JRpersonal/streborn/anonymise"
	"github.com/JRpersonal/streborn/internal/presets"
)

// The save of what plays refuses a Spotify key that could not play (#2434).
//
// Until v1.15.0 such a key was stored and the apps said afterwards that it
// would not play (the desktop notice of #976, the "Blocked" and "No account"
// badges of #2353 and #2318). Discussion #2434 asked for the opposite, and
// with reason: the phone played to the speaker's own entry, the save stamped
// the account the engine sat on (a free account Spotify refused), and the new
// key came up "Blocked" at once, with a notice so long it stretched the tile.
// A key nobody can play is not work worth keeping; saying so before anything
// is written, with the one step that helps, is.
//
// The agent decides, not the apps: only it knows the stored logins, the
// refusals, the plans and which account its own fallback would play a key
// with (keyaccount.go). /spotify/info tells the apps about the account logged
// in now, which says nothing about a key the speaker would play with another
// household account. The refusal reads the same facts as the recall and the
// badge, so a key is refused exactly when it would come up silent; an unknown
// plan or an engine that cannot be asked never refuses.
//
// Only a real save gesture (?save=live) is judged. A restore, a copy between
// speakers, a move or a rename re-writes a key the user already has, and the
// key keeps working the moment its account plays again.

// The codes of the two refusals. The apps translate them; the English in the
// body is for anything else that reads the answer.
const (
	// spotifyKeyNoLogin: no Spotify login on the speaker could play the key
	// (none at all, or one Spotify rejected). Connecting once on the (STR)
	// entry fixes it.
	spotifyKeyNoLogin = "spotify-key-no-login"
	// spotifyKeyAccountCannotPlay: the account the key would play with is a
	// free account or one Spotify refuses here, and no other account the
	// speaker knows plays it.
	spotifyKeyAccountCannotPlay = "spotify-key-account-cannot-play"
)

// spotifyKeySaveRefusal answers whether a live save of the Spotify key p on
// slot must be refused, and the refusal when it must. p carries the account
// the save path stamped. nil when the key can play, or when this speaker has
// no Spotify engine to judge with.
func (s *Server) spotifyKeySaveRefusal(slot int, p presets.Preset) *presetRefusal {
	if s.spotifyCanRecall == nil {
		return nil
	}
	account := strings.TrimSpace(p.Account)
	refuse := func(code, reason, msg string) *presetRefusal {
		s.logger.Info("preset save refused: this Spotify key could not play",
			"slot", slot, "name", p.Name, "account", anonymise.MaskAccount(account),
			"code", code, "reason", reason)
		return jsonPresetRefusal(http.StatusUnprocessableEntity, map[string]any{
			"code":   code,
			"reason": reason,
			"error":  msg,
		})
	}
	noLogin := func(reason string) *presetRefusal {
		return refuse(spotifyKeyNoLogin, reason,
			"No Spotify account on this speaker can play this key, so it was not saved. In the Spotify app, connect once to this speaker's entry with (STR) in its name and play something, then save the key again.")
	}
	cannotPlay := func(reason string) *presetRefusal {
		return refuse(spotifyKeyAccountCannotPlay, reason,
			"The Spotify account on this speaker cannot play keys here (a free account, or one Spotify blocks on this speaker), so the key was not saved. In the Spotify app, connect once to this speaker's entry with (STR) in its name from a Premium account and play something, then save the key again.")
	}
	// No account after every way the save path has to find one: the engine
	// names nobody and has no login to start from. Such a key plays with
	// whoever logs in next, or with nobody (the "No account" badge, #2318).
	if account == "" {
		return noLogin("no-account")
	}
	// CanRecall is the recall's own first question: a live session or a
	// login the engine can use. Detached and short like there.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(context.Background()), spotifyGateTimeout)
	ok := s.spotifyCanRecall(ctx)
	cancel()
	if !ok {
		return noLogin("no-usable-login")
	}
	if s.spotifyKeySaveBlock != nil {
		switch why := s.spotifyKeySaveBlock(account, p.URI); why {
		case "":
		case "login-rejected":
			return noLogin(why)
		default:
			return cannotPlay(why)
		}
	}
	// The recall's plan gate: the free account logged in now plays the key
	// and nothing else would.
	if s.spotifyPremiumRequired != nil {
		if required, why := s.spotifyPremiumRequired(account, p.URI); required {
			s.logger.Info("preset save: the Spotify plan gate refuses this key", "slot", slot, "why", why)
			return cannotPlay("free")
		}
	}
	return nil
}
