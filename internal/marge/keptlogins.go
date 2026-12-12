// Keep the logins a speaker already holds for its other account-linked
// services: Pandora, iHeartRadio, and any other cloud service whose entry in
// the firmware's Sources.xml carries a secret (docs/streaming/us-services.md).
//
// The same gap deezerlogin.go closes for Deezer: the reflect file carries a
// service over by its account NAME only (the speaker's /sources never shows
// the secret), so /full named a carried-over Pandora account with an empty
// credential. After the first restart under STR the firmware rebuilt the
// source from that document and every Pandora play answered 1036 "Pandora
// currently logging in" and then 1007 PANDORA_LOGIN_ERROR, until the owner
// signed in again (#2273, an ST10 on v1.11.1).
//
// So the agent reads Sources.xml once per start, before the stand-in listens
// (CaptureKeptLogins), keeps each such login in one 0600 file on the speaker
// (kept-logins.json), and /full hands it back with the carried-over entry of
// the same service and account. Only an entry the reflect file names gets
// one: a kept login never adds a source to /full by itself, so an account the
// owner disconnected (its reflect entry is gone) stays gone even when the
// firmware's file still holds it. Deezer keeps its own store (deezerlogin.go).
//
// It is not proven yet that the secret in Sources.xml is what the firmware
// itself posts when it registers the source. Two checks settle it, each
// logged once with a yes or no and nothing else (no value, no hash), and
// shown in the kept_logins debug section:
//
//   - at a registration (POST /streaming/account/<id>/source) of a service
//     and account with a kept login: does the posted credential equal it?
//   - at the agent start, for a service the firmware registered with the
//     stand-in before (usservices.go keeps that credential): does the
//     Sources.xml secret of the same account equal the registered one?
//
// A "no" turns the hand-back off for that service, which is the behaviour
// before this file. The second check, made on the same login, outranks the
// first, which may compare a fresh login with an older one.
//
// The login is the owner's. /full reveals it only to a loopback caller (the
// speaker itself), every other client gets "***", and no log line, debug
// section or diagnostic bundle carries it; accounts appear masked.

package marge

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/internal/atomicfile"
	"github.com/JRpersonal/streborn/internal/boxsnapshot"
	"github.com/JRpersonal/streborn/internal/boxsources"
)

// keptServiceLogin is one service login the speaker held, as kept on the
// speaker.
type keptServiceLogin struct {
	Type        string    `json:"type"`
	Account     string    `json:"account"`
	DisplayName string    `json:"displayName,omitempty"`
	SecretType  string    `json:"secretType,omitempty"`
	Secret      string    `json:"secret"`
	From        string    `json:"from"`
	KeptAt      time.Time `json:"keptAt"`
}

func (k keptServiceLogin) sameLogin(o keptServiceLogin) bool {
	return k.Type == o.Type && strings.EqualFold(k.Account, o.Account) &&
		k.DisplayName == o.DisplayName && k.SecretType == o.SecretType && k.Secret == o.Secret
}

// keptLoginCheck is one comparison of a kept secret with a registered one:
// only whether they matched, never either value.
type keptLoginCheck struct {
	At       time.Time `json:"at"`
	Match    bool      `json:"match"`
	SameType bool      `json:"sameType"`
}

// keptLoginChecks are a service's two checks (see the file comment).
type keptLoginChecks struct {
	// AtRegistration compares a credential the firmware posted with the
	// login kept for the same account at that moment.
	AtRegistration *keptLoginCheck `json:"atRegistration,omitempty"`
	// SourcesVsRegistration compares the Sources.xml secret with the
	// credential the firmware registered for the same account.
	SourcesVsRegistration *keptLoginCheck `json:"sourcesVsRegistration,omitempty"`
}

// handBack reports whether the checks allow handing a kept login back: yes
// until a check says the secrets differ, the Sources.xml check first.
func (c *keptLoginChecks) handBack() bool {
	if c == nil {
		return true
	}
	if c.SourcesVsRegistration != nil {
		return c.SourcesVsRegistration.Match
	}
	if c.AtRegistration != nil {
		return c.AtRegistration.Match
	}
	return true
}

// keptLoginsFile is the store's shape on the speaker.
type keptLoginsFile struct {
	Logins []keptServiceLogin `json:"logins,omitempty"`
	// Checks by service type. Kept when a login is dropped: they describe
	// the firmware's client, not one login.
	Checks map[string]*keptLoginChecks `json:"checks,omitempty"`
}

func (f *keptLoginsFile) find(typ, account string) int {
	for i, k := range f.Logins {
		if k.Type == typ && strings.EqualFold(strings.TrimSpace(k.Account), strings.TrimSpace(account)) {
			return i
		}
	}
	return -1
}

func (f *keptLoginsFile) checks(typ string) *keptLoginChecks {
	if f.Checks == nil {
		f.Checks = map[string]*keptLoginChecks{}
	}
	c := f.Checks[typ]
	if c == nil {
		c = &keptLoginChecks{}
		f.Checks[typ] = c
	}
	return c
}

// WithKeptLogins wires the file the speaker's own service logins are kept in
// (e.g. /mnt/nv/streborn/kept-logins.json). Empty keeps the feature off.
func WithKeptLogins(path string) Option {
	return func(s *Server) { s.keptLoginsPath = path }
}

func loadKeptLogins(path string) keptLoginsFile {
	var f keptLoginsFile
	if path == "" {
		return f
	}
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &f) != nil {
		return keptLoginsFile{}
	}
	out := f.Logins[:0]
	for _, k := range f.Logins {
		if k.Type != "" && k.Secret != "" && strings.TrimSpace(k.Account) != "" {
			out = append(out, k)
		}
	}
	f.Logins = out
	return f
}

func saveKeptLogins(path string, f keptLoginsFile) error {
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return atomicfile.WriteFile(path, b, 0o600)
}

// keptLoginType is the store's spelling of a source type; "" for a type it
// does not keep: anything but an account-linked cloud service the reflect
// file carries over, and Deezer, which has its own store.
func keptLoginType(typ string) string {
	t := strings.ToUpper(strings.TrimSpace(typ))
	if t == "" || !boxsnapshot.IsCloudService(t) || t == "DEEZER" || strings.HasPrefix(t, "DEEZER_") {
		return ""
	}
	return t
}

// secretsEqual compares two secrets in constant time over their SHA-256, so
// neither their length nor their content shapes the time it takes.
func secretsEqual(a, b string) bool {
	ha, hb := sha256.Sum256([]byte(a)), sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(ha[:], hb[:]) == 1
}

// setCheck stores a check result and reports whether it is new or changed,
// so the log line is written once per outcome.
func setCheck(slot **keptLoginCheck, match, sameType bool) bool {
	changed := *slot == nil || (*slot).Match != match || (*slot).SameType != sameType
	if changed {
		*slot = &keptLoginCheck{At: time.Now().UTC(), Match: match, SameType: sameType}
	}
	return changed
}

// CaptureKeptLogins keeps the speaker's own logins of its account-linked
// services other than Deezer. The agent calls it once per start, after New
// and before the stand-in listens, so it reads Sources.xml before STR answers
// the firmware's first account sync of this boot.
//
// It writes only when Sources.xml holds such an entry with a secret and an
// account that the store does not already hold as it is, or when a check
// result changes. A kept login whose entry is gone from Sources.xml stays:
// the firmware may have rewritten its file since (an older STR answered
// without the login), and the kept copy is then the only one.
//
// It returns how many logins are kept after the call.
func (s *Server) CaptureKeptLogins(sourcesGlob string) int {
	if s.keptLoginsPath == "" {
		return 0
	}
	s.keptLoginsMu.Lock()
	defer s.keptLoginsMu.Unlock()
	f := loadKeptLogins(s.keptLoginsPath)
	_, entries, err := boxsources.Read(sourcesGlob)
	if err != nil {
		// Never the error text: a parse error can quote the file.
		s.logger.Warn("kept logins: the speaker's source store could not be read", slog.Int("kept", len(f.Logins)))
		return len(f.Logins)
	}
	changed := false
	for _, e := range entries {
		typ := keptLoginType(e.Type)
		account := strings.TrimSpace(e.Account)
		if typ == "" || e.Secret == "" || account == "" {
			continue
		}
		k := keptServiceLogin{
			Type: typ, Account: account, DisplayName: e.DisplayName,
			SecretType: e.SecretType, Secret: e.Secret,
			From: "sources-file", KeptAt: time.Now().UTC(),
		}
		i := f.find(typ, account)
		switch {
		case i >= 0 && f.Logins[i].sameLogin(k):
		case i >= 0:
			f.Logins[i] = k
			changed = true
			s.logger.Info("kept logins: the speaker's own login changed, keeping the new one",
				slog.String("service", typ), slog.String("account", maskAccount(account)),
				slog.String("secretType", k.SecretType))
		default:
			f.Logins = append(f.Logins, k)
			changed = true
			s.logger.Info("kept logins: kept the speaker's own login, the account document hands it back",
				slog.String("service", typ), slog.String("account", maskAccount(account)),
				slog.String("secretType", k.SecretType))
		}
		// The second check: the firmware registered this service with the
		// stand-in before; is the secret in its own file the one it posted?
		if n, ok := nativeByType(typ); ok {
			if rec, ok := s.loadNative(n.Type); ok && rec.Credential != "" &&
				strings.EqualFold(strings.TrimSpace(rec.Username), account) {
				match := secretsEqual(e.Secret, rec.Credential)
				sameType := strings.EqualFold(e.SecretType, rec.CredentialType)
				if setCheck(&f.checks(typ).SourcesVsRegistration, match, sameType) {
					changed = true
					s.logger.Info("kept logins: the speaker's own login compared with the one it registered",
						slog.String("service", typ), slog.Bool("match", match), slog.Bool("sameType", sameType))
				}
			}
		}
	}
	if changed {
		if err := saveKeptLogins(s.keptLoginsPath, f); err != nil {
			s.logger.Warn("kept logins: the speaker's own logins could not be kept", slog.String("err", err.Error()))
		}
	}
	return len(f.Logins)
}

// checkRegistrationAgainstKept is the first check: the firmware registered
// typ for account with this credential; is it the login kept for that
// account? Nothing happens without a kept login for the account or without a
// credential. Only the outcome is logged, once per outcome.
func (s *Server) checkRegistrationAgainstKept(typ, account, credType, cred string) {
	typ = keptLoginType(typ)
	if s.keptLoginsPath == "" || typ == "" || cred == "" || strings.TrimSpace(account) == "" {
		return
	}
	s.keptLoginsMu.Lock()
	defer s.keptLoginsMu.Unlock()
	f := loadKeptLogins(s.keptLoginsPath)
	i := f.find(typ, account)
	if i < 0 {
		return
	}
	k := f.Logins[i]
	match := secretsEqual(k.Secret, cred)
	sameType := strings.EqualFold(k.SecretType, credType)
	if !setCheck(&f.checks(typ).AtRegistration, match, sameType) {
		return
	}
	s.logger.Info("kept logins: the speaker registered a service it had a kept login for, compared the two",
		slog.String("service", typ), slog.Bool("match", match), slog.Bool("sameType", sameType))
	if err := saveKeptLogins(s.keptLoginsPath, f); err != nil {
		s.logger.Warn("kept logins: the check result could not be saved", slog.String("err", err.Error()))
	}
}

// keptLoginFor returns the credential to render for a carried-over entry of
// typ with this account: the kept login, masked unless reveal. ok is false
// without one, or while a check said the kept secret is not the one the
// firmware registers.
func (s *Server) keptLoginFor(typ, account string, reveal bool) (credType, value string, ok bool) {
	typ = keptLoginType(typ)
	if s.keptLoginsPath == "" || typ == "" {
		return "", "", false
	}
	s.keptLoginsMu.Lock()
	f := loadKeptLogins(s.keptLoginsPath)
	s.keptLoginsMu.Unlock()
	if !f.Checks[typ].handBack() {
		return "", "", false
	}
	i := f.find(typ, account)
	if i < 0 {
		return "", "", false
	}
	k := f.Logins[i]
	credType = k.SecretType
	if credType == "" {
		credType = "token"
	}
	value = k.Secret
	if !reveal {
		value = "***"
	}
	return credType, value, true
}

// forgetKeptLogins drops every kept login of typ (Disconnect). The check
// results stay.
func (s *Server) forgetKeptLogins(typ string) error {
	typ = keptLoginType(typ)
	if s.keptLoginsPath == "" || typ == "" {
		return nil
	}
	s.keptLoginsMu.Lock()
	defer s.keptLoginsMu.Unlock()
	f := loadKeptLogins(s.keptLoginsPath)
	out := f.Logins[:0]
	for _, k := range f.Logins {
		if k.Type != typ {
			out = append(out, k)
		}
	}
	if len(out) == len(f.Logins) {
		return nil
	}
	f.Logins = out
	return saveKeptLogins(s.keptLoginsPath, f)
}

// KeptLoginInfo is one kept login in the debug section: never the login,
// the account only masked.
type KeptLoginInfo struct {
	Type       string    `json:"type"`
	Account    string    `json:"account"`
	SecretType string    `json:"secretType,omitempty"`
	From       string    `json:"from"`
	KeptAt     time.Time `json:"keptAt"`
	// HandedBack is whether /full hands it back right now: the reflect file
	// names the account and no check said the secrets differ.
	HandedBack bool `json:"handedBack"`
}

// KeptLoginCheckInfo is one check result: whether the two secrets matched,
// never either one or a hash of it.
type KeptLoginCheckInfo struct {
	Type string `json:"type"`
	// Basis is "registration" (a posted credential against the kept login)
	// or "sources-file" (the Sources.xml secret against the credential the
	// firmware registered before).
	Basis    string    `json:"basis"`
	Match    bool      `json:"match"`
	SameType bool      `json:"sameType"`
	At       time.Time `json:"at"`
}

// KeptLoginsStatus is the kept_logins debug section.
type KeptLoginsStatus struct {
	Configured bool                 `json:"configured"`
	Logins     []KeptLoginInfo      `json:"logins,omitempty"`
	Checks     []KeptLoginCheckInfo `json:"checks,omitempty"`
}

// KeptLoginsSnapshot reports the kept logins and the check results, for the
// debug state. Read on demand.
func (s *Server) KeptLoginsSnapshot() KeptLoginsStatus {
	st := KeptLoginsStatus{Configured: s.keptLoginsPath != ""}
	if !st.Configured {
		return st
	}
	s.keptLoginsMu.Lock()
	f := loadKeptLogins(s.keptLoginsPath)
	s.keptLoginsMu.Unlock()
	reflected := s.reflectedAccountSources()
	for _, k := range f.Logins {
		st.Logins = append(st.Logins, KeptLoginInfo{
			Type: k.Type, Account: maskAccount(k.Account), SecretType: k.SecretType,
			From: k.From, KeptAt: k.KeptAt,
			HandedBack: f.Checks[k.Type].handBack() && hasReflectedAccount(reflected, k.Type, k.Account),
		})
	}
	types := make([]string, 0, len(f.Checks))
	for t := range f.Checks {
		types = append(types, t)
	}
	sort.Strings(types)
	for _, t := range types {
		c := f.Checks[t]
		if c == nil {
			continue
		}
		if r := c.AtRegistration; r != nil {
			st.Checks = append(st.Checks, KeptLoginCheckInfo{Type: t, Basis: "registration", Match: r.Match, SameType: r.SameType, At: r.At})
		}
		if r := c.SourcesVsRegistration; r != nil {
			st.Checks = append(st.Checks, KeptLoginCheckInfo{Type: t, Basis: "sources-file", Match: r.Match, SameType: r.SameType, At: r.At})
		}
	}
	return st
}
