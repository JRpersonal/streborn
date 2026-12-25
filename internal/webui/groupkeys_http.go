package webui

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/JRpersonal/streborn/internal/groupkeys"
	"github.com/JRpersonal/streborn/internal/keyactions"
)

// handleGroupKeys serves the per-speaker group-key document (#863): the saved
// group templates and which thumbs key forms which of them.
//
// GET /api/groupkeys -> the whole document.
// PUT /api/groupkeys <- the whole document; validated, then persisted on NAND.
//
// LAN only, like every other write to the speaker's configuration. The PUT
// replaces the document wholesale (the app always sends all of it), which is
// the one NAND write this feature has; a key press never writes.
func (s *Server) handleGroupKeys(w http.ResponseWriter, r *http.Request) {
	if s.groupKeys == nil {
		http.Error(w, "group keys not configured", http.StatusServiceUnavailable)
		return
	}
	if !isLocalRequest(r) {
		refuseLANOnly(w, r, "only allowed from LAN")
		return
	}
	switch r.Method {
	case http.MethodGet:
		if r.URL.Query().Get("live") == "1" {
			// Which of them play right now, for the phone page. It asks every
			// main speaker, so the page asks on open and after a tap, never on
			// a timer.
			ctx, cancel := context.WithTimeout(r.Context(), groupsLiveBudget)
			defer cancel()
			doc := s.groupKeys.Get()
			writeJSON(w, http.StatusOK, map[string]any{
				"templates": doc.Templates, "bindings": doc.Bindings, "live": s.groupKeys.Live(ctx),
			})
			return
		}
		writeJSON(w, http.StatusOK, s.groupKeys.Get())
	case http.MethodPut:
		var d groupkeys.Document
		if !decodeJSONRequest(w, r, 1<<16, &d) {
			return
		}
		if err := d.Validate(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		// A thumbs key carries a group OR a key action (the sleep timer,
		// snooze or a bass step), never both; the key-actions PUT checks the
		// other direction.
		for key := range d.Bindings {
			if s.keyActions.Bound(key) {
				what := "the sleep timer"
				switch a := s.keyActions.Action(key); {
				case a == keyactions.ActionSnooze:
					what = "snooze"
				case keyactions.IsBass(a):
					what = "a bass step"
				case a == keyactions.ActionShuffle:
					what = "shuffle"
				case a == keyactions.ActionRepeat:
					what = "repeat"
				}
				http.Error(w, fmt.Sprintf("key %q already carries %s; a key carries either a group or a key action, take %s off that key first", key, what, what), http.StatusConflict)
				return
			}
		}
		if err := s.groupKeys.Set(d); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		s.logger.Info("group keys: saved from the app", "templates", len(d.Templates), "bindings", len(d.Bindings))
		writeJSON(w, http.StatusOK, s.groupKeys.Get())
	default:
		w.Header().Set("Allow", "GET, PUT")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

const (
	// groupsLiveBudget bounds the question which saved groups play right now.
	groupsLiveBudget = 6 * time.Second
	// groupRunBudget bounds one start or stop end to end, the same length a
	// press on the remote gets (cmd/agent groupKeyToggleBudget).
	groupRunBudget = 75 * time.Second
)

// handleGroupRun starts or stops one saved group (#2777).
//
// POST /api/groupkeys/run {"name":"Evening","action":"start"|"stop"}
// -> {"ok":true,"outcome":"formed"} or {"ok":false,"error":"...","kind":"..."}.
func (s *Server) handleGroupRun(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name   string `json:"name"`
		Action string `json:"action"`
	}
	if !savedGroupPost(s, w, r, &body) {
		return
	}
	if body.Action != "start" && body.Action != "stop" {
		http.Error(w, "action must be start or stop", http.StatusBadRequest)
		return
	}
	// Not the request's context: a phone that locks its screen mid-start must
	// not leave half a group behind.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), groupRunBudget)
	defer cancel()
	a, err := s.groupKeys.Run(ctx, body.Name, body.Action == "start")
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	out := map[string]any{"ok": a.Error == "", "outcome": a.Outcome}
	if a.Error != "" {
		out["error"], out["kind"] = a.Error, a.Kind
	}
	writeJSON(w, http.StatusOK, out)
}

// handleGroupAutostart switches "Start automatically" of one saved group.
//
// POST /api/groupkeys/autostart {"name":"Evening","on":true}
// -> {"ok":true,"templates":[...]} or {"ok":false,"error":"..."}.
func (s *Server) handleGroupAutostart(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
		On   *bool  `json:"on"`
	}
	if !savedGroupPost(s, w, r, &body) {
		return
	}
	if body.On == nil {
		http.Error(w, "on is required", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), groupRunBudget)
	defer cancel()
	err := s.groupKeys.SetAutostart(ctx, body.Name, *body.On)
	switch {
	case errors.Is(err, groupkeys.ErrUnknownGroup):
		http.Error(w, err.Error(), http.StatusNotFound)
	case err != nil:
		s.logger.Warn("saved group: start automatically could not be changed", "group", body.Name, "on", *body.On, "err", err)
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
	default:
		s.logger.Info("saved group: start automatically changed", "group", body.Name, "on", *body.On)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "templates": s.groupKeys.Get().Templates})
	}
}

// savedGroupPost is the shared front door of the two calls above.
func savedGroupPost[T any](s *Server, w http.ResponseWriter, r *http.Request, body *T) bool {
	if s.groupKeys == nil {
		http.Error(w, "group keys not configured", http.StatusServiceUnavailable)
		return false
	}
	if !isLocalRequest(r) {
		refuseLANOnly(w, r, "only allowed from LAN")
		return false
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return false
	}
	return decodeJSONRequest(w, r, 4096, body)
}
