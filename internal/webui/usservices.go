package webui

// The firmware's own US music services, Pandora and iHeartRadio
// (internal/marge/usservices.go, docs/streaming/us-services.md).
//
// GET  /api/us-services        status: region, what the stand-in serves, the
//                              registered sources (masked), the recent
//                              registrations, and the box's own PANDORA and
//                              IHEART entries from /sources
// POST /api/us-services        {"enabled":true|false} switches the opt-in that
//                              enables both services outside the US
// POST /api/pandora/account    {"user":"...","password":"..."} hands a Pandora
//                              account to the firmware's own local API
// POST /api/iheart/account     the same for iHeartRadio
// DELETE /api/{pandora,iheart}/account removes it from the firmware and the
//                              stand-in; safe to repeat, and one removal runs
//                              per service at a time
//
// GET  /api/pandora/stations, POST /api/pandora/play: the linked account's
//                              stations and starting one (pandorastations.go)
//
// /api/pandora is the older name of /api/us-services and stays an alias.
//
// The account calls need the service enabled (a US speaker, or the opt-in),
// every call except GET needs a JSON body (a plain HTML form from a foreign
// page cannot send one), and all of them the LAN. The password is passed
// straight to the firmware and never stored or logged here. A firmware
// refusal reaches the client as a short sentence and a code, never as the
// speaker's raw answer: that carries the unmasked deviceID (see
// speakerErrorReason). The full answer is in the agent log.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/boxsources"
	"github.com/JRpersonal/streborn/internal/marge"
)

// NativeServicesBackend is the stand-in's side (implemented by *marge.Server).
type NativeServicesBackend interface {
	PandoraEnabled() bool
	SetPandoraEnabled(on bool) error
	NativeServiceEnabled(typ string) bool
	NativeStatusSnapshot() marge.NativeServicesStatus
	NativeUsername(typ string) string
	CarriedOverAccount(typ string) string
	ClearNative(typ string) error
}

// nativeAccountDisplayName is the display name passed with
// setMusicServiceAccount. PANDORA's is the one the firmware's own account flow
// uses; IHEART's is unverified on hardware (docs/streaming/us-services.md).
var nativeAccountDisplayName = map[string]string{
	"PANDORA": "Pandora Music Service",
	"IHEART":  "iHeartRadio",
}

// nativeBoxAPI is the subset of boxapi the handlers need, so tests can fake it.
type nativeBoxAPI interface {
	SetMusicServiceAccount(ctx context.Context, source, displayName, user, pass string) error
	RemoveMusicServiceAccount(ctx context.Context, source, displayName, user string) error
	GetSources(ctx context.Context) ([]boxapi.Source, error)
	ListServiceStations(ctx context.Context, source, account string) ([]boxapi.ServiceStation, error)
	SelectContentItem(ctx context.Context, item string) error
	NotifySourcesUpdated(ctx context.Context) error
}

func (s *Server) nativeBox() nativeBoxAPI {
	if s.nativeBoxOverride != nil {
		return s.nativeBoxOverride
	}
	return boxapi.New(s.boxHost)
}

// nativeBoxSources reads the firmware's own entries for the US services from
// /sources, one request for all of them.
//
// A speaker can list a service more than once, one entry per account it ever
// held (#1630: two older Bose-era Pandora accounts, both UNAVAILABLE). The
// entry reported is the READY one with an account when there is one, so a
// working account is never hidden behind a stale one listed before it.
func (s *Server) nativeBoxSources(ctx context.Context) map[string]map[string]string {
	out := map[string]map[string]string{}
	srcs, err := s.nativeBox().GetSources(ctx)
	if err != nil {
		s.logger.Warn("us-services: could not read the speaker's sources", "err", err)
		out["error"] = map[string]string{"error": "the speaker's source list could not be read (" + speakerErrorReason(err) + ")"}
		return out
	}
	for _, typ := range marge.NativeServiceTypes() {
		out[typ] = map[string]string{"status": "absent"}
		var pick *boxapi.Source
		for i := range srcs {
			it := &srcs[i]
			if !strings.EqualFold(it.Source, typ) {
				continue
			}
			if pick == nil {
				pick = it
			}
			if strings.EqualFold(it.Status, "READY") && strings.TrimSpace(it.SourceAccount) != "" {
				pick = it
				break
			}
		}
		if pick != nil {
			out[typ] = map[string]string{"status": pick.Status, "displayName": pick.DisplayName, "hasAccount": boolString(pick.SourceAccount != "")}
		}
	}
	return out
}

func boolString(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// USServicesDebugSnapshot is the diagnostic bundle's "usServices" section.
// Read only when a diagnostic is taken or GET /api/us-services is called.
func (s *Server) USServicesDebugSnapshot() any {
	out := map[string]any{"region": s.regionInfo()}
	if s.native == nil {
		out["wired"] = false
		return out
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out["standIn"] = s.native.NativeStatusSnapshot()
	out["boxSources"] = s.nativeBoxSources(ctx)
	return out
}

func (s *Server) handleUSServices(w http.ResponseWriter, r *http.Request) {
	if !isLocalRequest(r) {
		refuseLANOnly(w, r, "music service settings only allowed from LAN")
		return
	}
	if s.native == nil {
		http.Error(w, "not available on this build", http.StatusNotImplemented)
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, s.USServicesDebugSnapshot())
	case http.MethodPost:
		var req struct {
			Enabled *bool `json:"enabled"`
		}
		if !decodeNativeJSON(w, r, &req) {
			return
		}
		if req.Enabled == nil {
			http.Error(w, `body needs {"enabled":true|false}`, http.StatusBadRequest)
			return
		}
		if err := s.native.SetPandoraEnabled(*req.Enabled); err != nil {
			http.Error(w, "could not write the setting to the speaker", http.StatusInternalServerError)
			return
		}
		s.logger.Info("us-services: opt-in switched", "enabled", *req.Enabled)
		writeJSON(w, http.StatusOK, map[string]any{"optIn": s.native.PandoraEnabled()})
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// handleNativeAccount returns the account handler for one service.
func (s *Server) handleNativeAccount(typ string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !isLocalRequest(r) {
			refuseLANOnly(w, r, "music service settings only allowed from LAN")
			return
		}
		if s.native == nil {
			http.Error(w, "not available on this build", http.StatusNotImplemented)
			return
		}
		if !s.native.NativeServiceEnabled(typ) {
			http.Error(w, "this service is offered on US speakers; elsewhere switch the test on first (POST /api/us-services {\"enabled\":true})", http.StatusConflict)
			return
		}
		display := nativeAccountDisplayName[typ]
		// A sign-in can take a removal and a second try (#2324), so it gets
		// more time than a removal alone; the desktop app waits 30 s.
		timeout := 15 * time.Second
		if r.Method == http.MethodPost {
			timeout = 25 * time.Second
		}
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		switch r.Method {
		case http.MethodPost:
			var req struct {
				User     string `json:"user"`
				Password string `json:"password"`
			}
			if !decodeNativeJSON(w, r, &req) {
				return
			}
			req.User = strings.TrimSpace(req.User)
			if req.User == "" || req.Password == "" {
				http.Error(w, "user and password are required", http.StatusBadRequest)
				return
			}
			err := s.nativeBox().SetMusicServiceAccount(ctx, typ, display, req.User, req.Password)
			if isSourceAlreadyExists(err) {
				// #2324: an older sign-in (typically made with the Bose app)
				// blocks the new one. Signing in again is what the owner asks
				// for, so the old entry goes and the sign-in is tried again.
				var tried oldEntryOutcome
				tried, err = s.signInOverOldEntry(ctx, typ, display, req.User, req.Password, err)
				if isSourceAlreadyExists(err) {
					if n, found, serr := s.storedFirmwareEntryCount(typ); tried.nothingLeft() && found && serr == nil && n == 0 {
						// #2324: every candidate was already gone, the speaker's
						// own store holds no entry of the service, and still the
						// sign-in is refused. Offering the removal again only
						// loops; the block sits inside the firmware.
						s.logger.Warn("us-services: the speaker refuses the sign-in although nothing removable is left", "service", typ, "candidates", tried.candidates, "removed", tried.removed, "storeEntries", n, "err", err)
						writeJSON(w, http.StatusBadGateway, map[string]any{
							"error": accountBlockedText,
							"code":  codeAccountBlocked,
						})
						return
					}
					s.logger.Warn("us-services: the speaker still holds an older sign-in after removing it", "service", typ, "candidates", tried.candidates, "removed", tried.removed, "refused", tried.refused, "err", err)
					writeJSON(w, http.StatusBadGateway, map[string]any{
						"error": "the speaker still holds an older sign-in for this account (" + speakerErrorReason(err) + ")",
						"code":  codeAccountExists,
					})
					return
				}
			}
			if err != nil {
				s.logger.Warn("us-services: the speaker refused the account", "service", typ, "err", err)
				if code := nativeLoginErrorCode(err); code != "" {
					// A known firmware limit, not a wrong password: answer with a
					// code the apps turn into a plain sentence. The raw firmware
					// XML stays in the log line above.
					writeJSON(w, http.StatusBadGateway, map[string]any{
						"error": nativeLoginErrorText[code],
						"code":  code,
					})
					return
				}
				writeJSON(w, http.StatusBadGateway, map[string]any{
					"error": "the speaker refused the account (" + speakerErrorReason(err) + ")",
					"code":  "account-refused",
				})
				return
			}
			s.logger.Info("us-services: account handed to the speaker's own client", "service", typ, "user", maskForLog(req.User))
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "note": "the speaker registers the source with STR next; check GET /api/us-services in a minute"})
		case http.MethodDelete:
			res := s.removeNativeAccountShared(ctx, typ, display)
			writeJSON(w, res.status, res.body)
		default:
			w.Header().Set("Allow", "POST, DELETE")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}
}

// codeAccountExists answers a sign-in the speaker still refuses with
// SOURCE_ALREADY_EXISTS after the agent removed the older entry (or could
// not remove it): an older sign-in the speaker keeps, so the app offers its
// removal next to the login form.
const codeAccountExists = "account-exists"

// codeAccountBlocked answers a sign-in the speaker still refuses with
// SOURCE_ALREADY_EXISTS when nothing STR could remove is left: every
// candidate removal was answered "already removed" (none removed an entry,
// none was refused), and the speaker's own source store holds no entry of
// the service. Offering the removal again would only loop (#2324), so the
// app says the block sits in the firmware and suggests another account.
const codeAccountBlocked = "account-blocked"

// accountBlockedText is the English sentence sent with codeAccountBlocked.
const accountBlockedText = "The speaker keeps refusing this account although no older sign-in is left that STR can remove. The block sits inside the speaker's firmware."

// isSourceAlreadyExists reports whether the speaker refused a sign-in because
// it already holds this source with this account (error 1024
// SOURCE_ALREADY_EXISTS, #2324). The firmware keeps such an entry from
// before STR in Sources.xml even when /sources does not list it, and never
// lets a new sign-in replace it by itself. As with isSourceAlreadyRemoved,
// the bare code only counts as the typed value, never as a substring of the
// message, where the deviceID can contain it.
func isSourceAlreadyExists(err error) bool {
	if err == nil {
		return false
	}
	var be *boxapi.BoxError
	if errors.As(err, &be) && (be.Value == "1024" || strings.EqualFold(be.Name, "SOURCE_ALREADY_EXISTS")) {
		return true
	}
	return strings.Contains(strings.ToUpper(err.Error()), "SOURCE_ALREADY_EXISTS")
}

// oldEntryCandidates lists the accounts that may name the entry blocking a
// sign-in with SOURCE_ALREADY_EXISTS, most likely first: the account being
// signed in (the firmware says it already holds this account), then STR's
// registration, the one /sources lists and the carried-over one. Read before
// the first removal, which drops STR's own record of them. Each name once.
func (s *Server) oldEntryCandidates(ctx context.Context, typ, user string) []string {
	st := s.nativeAccountStore(typ)
	names := []string{user, st.registered()}
	if srcs, err := s.nativeBox().GetSources(ctx); err == nil {
		names = append(names, listedNativeAccount(srcs, typ))
	}
	names = append(names, st.carriedOver())
	var out []string
	for _, n := range names {
		n = strings.TrimSpace(n)
		if n == "" || slices.ContainsFunc(out, func(o string) bool { return strings.EqualFold(o, n) }) {
			continue
		}
		out = append(out, n)
	}
	return out
}

// signInOverOldEntry removes the entry that blocks a sign-in with
// SOURCE_ALREADY_EXISTS and signs in again, trying each candidate account
// once (oldEntryCandidates) until the speaker stops answering that error.
// Each removal goes through the shared removal, so STR's own record of the
// old account is dropped too, exactly as Disconnect does. Returns the last
// sign-in's error (nil on success); a removal the speaker refuses moves on
// to the next candidate, and if none could be removed the original refusal
// comes back. The outcome counts what the removals did, so a refusal that
// outlives them can tell a firmware-side block from an entry still there.
func (s *Server) signInOverOldEntry(ctx context.Context, typ, display, user, pass string, refused error) (oldEntryOutcome, error) {
	err := refused
	var out oldEntryOutcome
	for _, old := range s.oldEntryCandidates(ctx, typ, user) {
		out.candidates++
		st := s.nativeAccountStore(typ)
		st.registered = func() string { return old }
		s.logger.Info("us-services: an older sign-in blocks the new one, removing it and signing in again", "service", typ, "old", maskForLog(old), "same", strings.EqualFold(old, user))
		res := s.removeAccountShared(ctx, typ, display, st)
		out.removed += res.removed
		if res.status != http.StatusOK {
			out.refused++
			reason, _ := res.body["error"].(string)
			s.logger.Warn("us-services: could not remove the older sign-in", "service", typ, "old", maskForLog(old), "status", res.status, "reason", reason)
			continue
		}
		err = s.nativeBox().SetMusicServiceAccount(ctx, typ, display, user, pass)
		if !isSourceAlreadyExists(err) {
			return out, err
		}
	}
	return out, err
}

// oldEntryOutcome is what signInOverOldEntry's removals did: how many
// candidate accounts it tried, how many removal calls the speaker confirmed
// (an entry was really removed), and how many removals failed.
type oldEntryOutcome struct {
	candidates int
	removed    int
	refused    int
}

// nothingLeft reports whether the removals found nothing to remove: at least
// one candidate was tried, the speaker removed no entry and no removal
// failed, so every answer was "already removed".
func (o oldEntryOutcome) nothingLeft() bool {
	return o.candidates > 0 && o.removed == 0 && o.refused == 0
}

// codeIHeartProfileIDTooLarge names the firmware's iHeartRadio login failure
// on a newer iHeart account: the speaker's client reads the account's
// profileId with a 32-bit stoi, and newer iHeart profile ids no longer fit,
// so it answers MUSIC_SERVICE_PARSE_ERROR with "Out-of-range error parsing
// number from json string ... Field= [profileId]". The account itself is
// fine; the speaker cannot hold it, and retrying never helps.
const codeIHeartProfileIDTooLarge = "iheart-profileid-too-large"

// nativeLoginErrorText is the English sentence sent along with each code, for
// a client that does not know the code yet.
var nativeLoginErrorText = map[string]string{
	codeIHeartProfileIDTooLarge: "The speaker's built-in iHeartRadio client cannot handle newer iHeart accounts, so this account cannot be added. Nothing is wrong with the account itself.",
}

// firmwareNamePattern is what a firmware error name or code may look like to
// be passed on to a client; anything else is dropped from the reason.
var firmwareNamePattern = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)

// speakerErrorReason is the short, client-safe form of a failed call to the
// speaker: the firmware's error code and name when it answered with its
// error envelope, else the HTTP status, else that it did not answer. Never
// the raw answer: the envelope carries the speaker's unmasked deviceID, and
// the body can echo the account. Callers log the full error themselves.
func speakerErrorReason(err error) string {
	var be *boxapi.BoxError
	if errors.As(err, &be) {
		name, value := be.Name, be.Value
		if !firmwareNamePattern.MatchString(name) {
			name = ""
		}
		if !firmwareNamePattern.MatchString(value) {
			value = ""
		}
		switch {
		case name != "" && value != "":
			return "speaker error " + value + " " + name
		case name != "":
			return "speaker error " + name
		case value != "":
			return "speaker error " + value
		}
		return fmt.Sprintf("speaker answered HTTP %d", be.Status)
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return "the speaker did not answer in time"
	}
	return "the speaker could not be reached"
}

// isSourceAlreadyRemoved reports whether the speaker refused a removal
// because the account is already gone (error 1047 SOURCE_ALREADY_REMOVED),
// which is the outcome the caller asked for, typically reached by another
// removal a moment before (#1937). The bare code is only matched as the
// typed value, never as a substring of the message, where the deviceID can
// contain it.
func isSourceAlreadyRemoved(err error) bool {
	if err == nil {
		return false
	}
	var be *boxapi.BoxError
	if errors.As(err, &be) && (be.Value == "1047" || strings.EqualFold(be.Name, "SOURCE_ALREADY_REMOVED")) {
		return true
	}
	return strings.Contains(strings.ToUpper(err.Error()), "SOURCE_ALREADY_REMOVED")
}

// nativeLoginErrorCode recognises a known firmware login failure in the
// speaker's answer to setMusicServiceAccount and returns its code, "" for
// anything else.
func nativeLoginErrorCode(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "out-of-range") && strings.Contains(msg, "profileid") {
		return codeIHeartProfileIDTooLarge
	}
	return ""
}

// nativeRemoveTiming is the account removal's clock. Production reads
// productionNativeRemoveTiming; a test installs its own copy on the server
// (Server.nativeRemoveTiming), so no test ever writes a package-level knob
// that a removal of another test still reads.
type nativeRemoveTiming struct {
	// settle is the pause between the re-reads of /sources that
	// confirm a removal, in case the firmware updates the list a moment late.
	settle time.Duration
}

// productionNativeRemoveTiming is the account removal's clock on a real
// speaker.
var productionNativeRemoveTiming = nativeRemoveTiming{
	settle: time.Second,
}

// nativeRemoveTimes is the account removal's clock: the production values
// unless a test installed a faster one.
func (s *Server) nativeRemoveTimes() *nativeRemoveTiming {
	if s.nativeRemoveTiming != nil {
		return s.nativeRemoveTiming
	}
	return &productionNativeRemoveTiming
}

// nativeRemoveRereads is how many times /sources is read to confirm a removal.
const nativeRemoveRereads = 3

// listedNativeAccount returns the account the firmware lists for typ in
// /sources (unmasked, agent side only), "" when it lists none.
func listedNativeAccount(srcs []boxapi.Source, typ string) string {
	for _, it := range srcs {
		if strings.EqualFold(it.Source, typ) && strings.TrimSpace(it.SourceAccount) != "" {
			return strings.TrimSpace(it.SourceAccount)
		}
	}
	return ""
}

// stillLinked reports whether /sources lists typ READY with an account.
func stillLinked(srcs []boxapi.Source, typ string) bool {
	for _, it := range srcs {
		if strings.EqualFold(it.Source, typ) && strings.EqualFold(it.Status, "READY") && strings.TrimSpace(it.SourceAccount) != "" {
			return true
		}
	}
	return false
}

// nativeRemoveResult is one account removal's answer: the HTTP status and
// the JSON body, plus (agent side only) how many removal calls the speaker
// confirmed without an error, so a caller can tell a removal that removed
// something from one that found everything already gone.
type nativeRemoveResult struct {
	status  int
	body    map[string]any
	removed int
}

// nativeRemoveFlight is the removal running for one service. done closes
// once res holds its answer.
type nativeRemoveFlight struct {
	done chan struct{}
	res  nativeRemoveResult
}

// removeNativeAccountShared runs one removal per service at a time. A DELETE
// that arrives while one runs does not send a second removeMusicServiceAccount
// to the speaker: it waits and answers what the running one answered (#1937,
// an app sent three DELETEs at once). One that arrives after it finished runs
// its own, which finds nothing left to remove and answers 200.
func (s *Server) removeNativeAccountShared(ctx context.Context, typ, display string) nativeRemoveResult {
	return s.removeAccountShared(ctx, typ, display, s.nativeAccountStore(typ))
}

// musicAccountStore is STR's side of one service's account, as a removal
// needs it: the account STR holds for it, the one carried over from before
// STR, and forgetting both. answered, when set, sees the speaker's answer to
// the removal call (the Deezer forensics, deezer.go).
type musicAccountStore struct {
	registered  func() string
	carriedOver func() string
	clear       func() error
	answered    func(err error)
}

// nativeAccountStore is a US service's account in the stand-in.
func (s *Server) nativeAccountStore(typ string) musicAccountStore {
	return musicAccountStore{
		registered:  func() string { return s.native.NativeUsername(typ) },
		carriedOver: func() string { return s.native.CarriedOverAccount(typ) },
		clear:       func() error { return s.native.ClearNative(typ) },
	}
}

// removeAccountShared is removeNativeAccountShared for any service's store.
func (s *Server) removeAccountShared(ctx context.Context, typ, display string, st musicAccountStore) nativeRemoveResult {
	s.nativeRemoveMu.Lock()
	if f, ok := s.nativeRemoveFlights[typ]; ok {
		s.nativeRemoveMu.Unlock()
		s.logger.Info("us-services: a removal is already running, answering with its result", "service", typ)
		select {
		case <-f.done:
			return f.res
		case <-ctx.Done():
			return nativeRemoveResult{status: http.StatusServiceUnavailable, body: map[string]any{
				"error": "an earlier removal of this account is still running",
				"code":  "remove-busy",
			}}
		}
	}
	f := &nativeRemoveFlight{
		done: make(chan struct{}),
		// Replaced below; a waiter only sees it if the removal panics.
		res: nativeRemoveResult{status: http.StatusInternalServerError, body: map[string]any{
			"error": "the removal did not finish",
			"code":  "remove-failed",
		}},
	}
	if s.nativeRemoveFlights == nil {
		s.nativeRemoveFlights = map[string]*nativeRemoveFlight{}
	}
	s.nativeRemoveFlights[typ] = f
	s.nativeRemoveMu.Unlock()
	defer func() {
		s.nativeRemoveMu.Lock()
		delete(s.nativeRemoveFlights, typ)
		s.nativeRemoveMu.Unlock()
		close(f.done)
	}()
	f.res = s.removeNativeAccount(ctx, typ, display, st)
	return f.res
}

// removeNativeAccount is DELETE /api/{pandora,iheart,deezer}/account; callers
// go through removeAccountShared.
//
// The account to remove is the one STR registered, else the one the firmware
// lists, else the one carried over in the reflect file. A carried-over account
// (linked with the Bose app before STR) has no STR registration, and an
// earlier version sent no removal at all for it while still answering ok
// (#1101). Success is only reported once /sources no longer lists the service
// READY with an account. A speaker that answers the account is already gone
// (SOURCE_ALREADY_REMOVED) counts as a removal: the cleanup runs the same.
func (s *Server) removeNativeAccount(ctx context.Context, typ, display string, st musicAccountStore) nativeRemoveResult {
	box := s.nativeBox()
	user := st.registered()
	origin := "registration"
	if user == "" {
		if srcs, err := box.GetSources(ctx); err == nil {
			user, origin = listedNativeAccount(srcs, typ), "sources"
		} else {
			s.logger.Warn("us-services: could not read the speaker's sources before the removal", "service", typ, "err", err)
		}
	}
	if user == "" {
		user, origin = st.carriedOver(), "carried-over"
	}
	alreadyRemoved := false
	removed := 0
	if user != "" {
		err := box.RemoveMusicServiceAccount(ctx, typ, display, user)
		if st.answered != nil {
			st.answered(err)
		}
		if err != nil {
			if !isSourceAlreadyRemoved(err) {
				s.logger.Warn("us-services: the speaker refused the removal", "service", typ, "account", origin, "err", err)
				return nativeRemoveResult{status: http.StatusBadGateway, body: map[string]any{
					"error": "the speaker refused to remove the account (" + speakerErrorReason(err) + ")",
					"code":  "remove-refused",
				}}
			}
			alreadyRemoved = true
			s.logger.Info("us-services: account already removed on the speaker", "service", typ, "account", origin, "err", err)
		} else {
			removed++
		}
	}
	if user == "" || alreadyRemoved {
		// #2324: the firmware can keep an entry its /sources hides, under an
		// account STR never knew (a Bose-app login stored with a cloud
		// token). It answers the removal by the known account with
		// SOURCE_ALREADY_REMOVED, then refuses every sign-in with
		// SOURCE_ALREADY_EXISTS. Its own store names the account.
		removed += s.removeStoredFirmwareEntries(ctx, box, typ, display, user)
	}
	if err := st.clear(); err != nil {
		s.logger.Warn("us-services: could not clear the stored source", "service", typ, "err", err)
		return nativeRemoveResult{status: http.StatusInternalServerError, removed: removed, body: map[string]any{
			"error": "could not clear the stored source",
			"code":  "clear-failed",
		}}
	}
	if user != "" {
		for i := 0; i < nativeRemoveRereads; i++ {
			if i > 0 {
				select {
				case <-ctx.Done():
				case <-time.After(s.nativeRemoveTimes().settle):
				}
			}
			srcs, err := box.GetSources(ctx)
			if err != nil {
				// Unconfirmed, not refused: the removal call itself succeeded.
				s.logger.Warn("us-services: could not re-read the speaker's sources after the removal", "service", typ, "err", err)
				break
			}
			if !stillLinked(srcs, typ) {
				break
			}
			if i == nativeRemoveRereads-1 {
				s.logger.Warn("us-services: the speaker still lists the account after the removal", "service", typ, "account", origin)
				return nativeRemoveResult{status: http.StatusBadGateway, removed: removed, body: map[string]any{
					"error": "the speaker still lists the account after the removal",
					"code":  "still-linked",
				}}
			}
		}
	}
	s.logger.Info("us-services: account removed", "service", typ, "account", origin, "sent", user != "", "alreadyRemoved", alreadyRemoved)
	return nativeRemoveResult{status: http.StatusOK, removed: removed, body: map[string]any{"ok": true}}
}

// removeStoredFirmwareEntries removes every entry of typ the firmware's own
// source store (Sources.xml) still holds, by the account written there,
// except the one just removed (skip, compared exactly: the firmware may tell
// spellings apart that STR treats as one). An entry stored without an
// account is removed with an empty one. Each answer is logged with the
// account's shape only, never the account: this is the forensic trail for
// a speaker that refuses a sign-in after a removal it called done (#2324).
// Returns how many removals the speaker confirmed without an error.
func (s *Server) removeStoredFirmwareEntries(ctx context.Context, box nativeBoxAPI, typ, display, skip string) int {
	_, entries, err := boxsources.Read(s.firmwareStoreGlob())
	if err != nil {
		s.logger.Warn("us-services: could not read the speaker's own source store", "service", typ, "err", err)
	}
	removed := 0
	var tried []string
	for _, e := range entries {
		if !strings.EqualFold(e.Type, typ) || (skip != "" && e.Account == skip) || slices.Contains(tried, e.Account) {
			continue
		}
		tried = append(tried, e.Account)
		err := box.RemoveMusicServiceAccount(ctx, typ, display, e.Account)
		switch {
		case err == nil:
			removed++
			s.logger.Info("us-services: removed an entry only the speaker's own store named", "service", typ, "account", boxsources.AccountShape(e.Account), "secretType", e.SecretType)
		case isSourceAlreadyRemoved(err):
			s.logger.Info("us-services: the speaker's own store names an entry it calls removed", "service", typ, "account", boxsources.AccountShape(e.Account), "secretType", e.SecretType)
		default:
			s.logger.Warn("us-services: the speaker refused to remove an entry its own store names", "service", typ, "account", boxsources.AccountShape(e.Account), "secretType", e.SecretType, "err", err)
		}
	}
	return removed
}

// firmwareStoreGlob is where the firmware's own source store is looked for.
func (s *Server) firmwareStoreGlob() string {
	if s.sourcesStoreGlob != "" {
		return s.sourcesStoreGlob
	}
	return boseSourcesGlob
}

// storedFirmwareEntryCount counts the entries of typ the firmware's own
// source store holds. found is false when the speaker has no store file, so
// an empty count is only trusted from a store that was really read.
func (s *Server) storedFirmwareEntryCount(typ string) (n int, found bool, err error) {
	path, entries, err := boxsources.Read(s.firmwareStoreGlob())
	for _, e := range entries {
		if strings.EqualFold(e.Type, typ) {
			n++
		}
	}
	return n, path != "", err
}

// decodeNativeJSON enforces a JSON content type and decodes a small body.
func decodeNativeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		http.Error(w, "music service settings need a JSON body", http.StatusUnsupportedMediaType)
		return false
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(dst); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return false
	}
	return true
}

// maskForLog keeps two characters and the domain of an account name.
func maskForLog(u string) string {
	local, domain, hasAt := strings.Cut(u, "@")
	if len(local) > 2 {
		local = local[:2]
	}
	out := local + "***"
	if hasAt {
		out += "@" + domain
	}
	return out
}
