// Package alarm is the alarm clock: a preset, but timed.
//
// An alarm stores a preset SLOT, never a station. The preset store already
// knows how to play radio, Spotify, a saved DLNA queue or a library file, and
// it self-heals (legacy Spotify records, codec MIME, queue reload), so an alarm
// that stored a URL would silently rot the moment the user re-saved that slot.
// "Change what wakes me up" is therefore "save a new preset 3", which costs no
// UI at all.
//
// The document is per speaker and written only when an editor saves it: the
// scheduler keeps what it has already fired in a SEPARATE file (state.go), so
// a fire at 06:30 can never clobber an edit made at 06:29:59.
//
// The wall-clock arithmetic lives in schedule.go and is pure: no Server, no
// box, no I/O, so the awkward cases (a weekday set that wraps past Sunday, the
// spring-forward hour that does not exist, the fall-back hour that happens
// twice) are all table-testable.
package alarm

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/atomicfile"
	"github.com/JRpersonal/streborn/internal/presets"
	"github.com/JRpersonal/streborn/internal/tzrules"
)

// Limits on the document, so a malformed save cannot grow the NAND file. Eight
// alarms is generous for six presets and bounds the file at about a kilobyte
// (a 2600-track queue preset once filled NAND and broke the next OTA, so every
// list that reaches the flash gets a cap).
const (
	MaxAlarms  = 8
	MaxNameLen = 40
	MaxZoneLen = 64
	// MaxAutoOffMinutes matches the sleep timer's own bound (sleepMaxMinutes,
	// 12 hours), which is what an alarm's switch-off arms. It is matched rather
	// than imported because internal/alarm must not depend on internal/webui.
	// Checking it here is load-bearing, not decorative: armSleep validates
	// nothing, the bound lives only in the sleep timer's HTTP handler.
	MaxAutoOffMinutes = 720
	// DefaultSnoozeMinutes is the snooze length of an alarm that names none,
	// which is every alarm saved before snooze existed (discussion #1415).
	DefaultSnoozeMinutes = 9
	// MaxSkipDates bounds the list of days on which no alarm rings
	// (discussion #1491). Since the editors pause a whole range of days in
	// one step (Ideas discussion #2312) the list fills by weeks, not by
	// single holidays: 120 holds a school year's breaks (six weeks in summer,
	// two each at Christmas, Easter and in autumn) plus the public holidays,
	// at about 1.6 KB on NAND. A range stays a run of single days here, so
	// every editor and the schedule read it as before. Past days drop off on
	// every save, so the list does not fill up over the years. The schedule
	// scan widens by a week per listed day (scanFor); at this cap that is
	// still only some hundred map lookups per alarm, and only when nothing
	// earlier is due.
	MaxSkipDates = 120
)

// clockLayout is the "HH:MM" form of a switch-off time of day, and dateLayout
// the "YYYY-MM-DD" form of a skip date. Both are wall-clock values in the
// document's zone, never UTC.
const (
	clockLayout = "15:04"
	dateLayout  = "2006-01-02"
)

// SnoozeChoices are the snooze lengths an alarm may carry, in minutes. The
// editor offers exactly these; zero on the alarm means DefaultSnoozeMinutes.
var SnoozeChoices = []int{5, 9, 10, 15}

// Alarm is one entry: WHEN, and WHICH OF THE SIX.
type Alarm struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
	// Name is a display label for the editor only ("Weekdays").
	Name string `json:"name,omitempty"`
	// Hour and Minute are local to the document's Zone, not UTC.
	Hour   int `json:"hour"`
	Minute int `json:"minute"`
	// Days are the weekdays this alarm repeats on, 0=Sunday .. 6=Saturday,
	// matching time.Weekday. Never empty: see Validate.
	Days []int `json:"days"`
	// Slot is the preset to recall, 1 to 12 (7 to 12 is the second row of
	// presets, a key pressed twice, #1110).
	Slot int `json:"slot"`
	// Volume is the level to set when the alarm fires, 1 to 100. Zero means
	// leave the speaker at whatever level it remembers.
	Volume int `json:"volume,omitempty"`
	// AutoOff switches this speaker off that many minutes after the alarm
	// starts, so an alarm nobody is home for does not play all day. Zero means
	// never, and an alarm saved without the field therefore never switches off:
	// omitempty on an int cannot tell absent from zero, so the editor supplies
	// the useful default instead of hiding one here.
	AutoOff int `json:"autoOff,omitempty"`
	// OffAt switches this speaker off at a time of day instead, "HH:MM" in
	// the document's zone (discussion #1364). It is the first such moment
	// after the alarm's due time, so a time earlier than the alarm means the
	// next day: an alarm at 07:00 with OffAt "01:00" plays for 18 hours. When
	// it is set, AutoOff is ignored and cleared on save. Empty means the
	// switch-off follows AutoOff.
	OffAt string `json:"offAt,omitempty"`
	// Snooze is how many minutes a snoozed alarm stays quiet before it rings
	// again, one of SnoozeChoices. Zero (an alarm saved before the field
	// existed) means DefaultSnoozeMinutes. Whether snooze exists at all is not
	// decided here but by binding the snooze action to a key
	// (internal/keyactions).
	Snooze int `json:"snooze,omitempty"`
	// FadeIn starts the alarm quiet and raises it slowly to Volume (Ideas
	// discussion #1994), the reverse of the sleep timer's fade-out. It acts
	// only on an alarm with a Volume: without one there is no level to rise
	// to, and the alarm keeps the speaker's own level as before. False (every
	// alarm saved before the field existed) rings at Volume at once, exactly
	// as it always did; the editors tick it for a NEW alarm instead.
	FadeIn bool `json:"fadeIn,omitempty"`
}

// FadesIn reports whether the alarm rises to its volume rather than starting
// at it: the option is on and there is a volume to rise to.
func (a Alarm) FadesIn() bool { return a.FadeIn && a.Volume > 0 }

// SnoozeMinutes is the alarm's snooze length with the default applied.
func (a Alarm) SnoozeMinutes() int {
	if a.Snooze <= 0 {
		return DefaultSnoozeMinutes
	}
	return a.Snooze
}

func validSnooze(n int) bool {
	if n == 0 {
		return true
	}
	for _, c := range SnoozeChoices {
		if n == c {
			return true
		}
	}
	return false
}

// SameSchedule reports whether a and b are due at the same wall-clock moments:
// the same time on the same weekdays. Name, slot, volume and switch-off are
// deliberately not compared, because changing them does not move an alarm.
// Days are compared as sets; Validate sorts them, but a caller comparing a
// stored document with a freshly decoded one must not depend on that.
func (a Alarm) SameSchedule(b Alarm) bool {
	if a.Hour != b.Hour || a.Minute != b.Minute || len(a.Days) != len(b.Days) {
		return false
	}
	for _, d := range a.Days {
		if !b.Fires(time.Weekday(d)) {
			return false
		}
	}
	return true
}

// Document is the whole per-speaker file.
type Document struct {
	// Zone is an IANA name ("Europe/Berlin"). Empty means UTC, and the editor
	// says so on screen: a silently-UTC alarm is the one failure mode that
	// produces "it went off at 07:30".
	Zone   string  `json:"zone"`
	Alarms []Alarm `json:"alarms"`
	// SkipDates are the calendar days, "YYYY-MM-DD" in Zone, on which no
	// alarm of this speaker rings: public holidays and days off (discussion
	// #1491). One list for the whole speaker rather than one per alarm,
	// because a holiday is a holiday for every alarm in the bedroom, and one
	// list is one editor and one cap. Sorted and de-duplicated by Validate,
	// at most MaxSkipDates long.
	SkipDates []string `json:"skipDates,omitempty"`
	// Rev is the document's revision: 0 for a document never saved since
	// revisions existed, and one higher after every successful Set. The Store
	// owns it; whatever a caller puts here is ignored on the way in. It lets
	// an editor say "replace the document I read", so a page left open with
	// an old copy cannot silently undo a change another app made meanwhile
	// (discussion #1918). Persisted, so it survives an agent restart.
	Rev int64 `json:"rev,omitempty"`
}

// Location resolves the document's zone. An empty zone is UTC, not an error,
// so a document saved before the editor knew any better still schedules.
func (d Document) Location() (*time.Location, error) {
	if strings.TrimSpace(d.Zone) == "" {
		return time.UTC, nil
	}
	return tzrules.Load(d.Zone)
}

// Validate checks the document an editor saved and normalises it in place
// (trimmed strings, sorted days, assigned ids). It returns the first problem as
// an error the editor shows verbatim, so the wording is user-facing.
func (d *Document) Validate() error {
	d.Zone = strings.TrimSpace(d.Zone)
	if len(d.Zone) > MaxZoneLen {
		return fmt.Errorf("that time zone name is too long")
	}
	if _, err := d.Location(); err != nil {
		return fmt.Errorf("unknown time zone %q", d.Zone)
	}
	if len(d.Alarms) > MaxAlarms {
		return fmt.Errorf("at most %d alarms", MaxAlarms)
	}
	// Every id the document already carries is taken, wherever it sits. This
	// has to be collected BEFORE any id is handed out, because an alarm with
	// no id may sit in front of one that already holds the id it would
	// otherwise be given.
	taken := make(map[string]bool, len(d.Alarms))
	for i := range d.Alarms {
		d.Alarms[i].ID = strings.TrimSpace(d.Alarms[i].ID)
		if id := d.Alarms[i].ID; id != "" {
			taken[id] = true
		}
	}
	seen := map[string]bool{}
	for i := range d.Alarms {
		a := &d.Alarms[i]
		a.Name = strings.TrimSpace(a.Name)
		if len(a.Name) > MaxNameLen {
			return fmt.Errorf("the name %q is too long", a.Name)
		}
		if a.Hour < 0 || a.Hour > 23 {
			return fmt.Errorf("alarm %d has an hour outside 0 to 23", i+1)
		}
		if a.Minute < 0 || a.Minute > 59 {
			return fmt.Errorf("alarm %d has a minute outside 0 to 59", i+1)
		}
		if !presets.ValidSlot(a.Slot) {
			return fmt.Errorf("an alarm can only play preset 1 to %d", presets.MaxSlot)
		}
		if a.Volume < 0 || a.Volume > 100 {
			return fmt.Errorf("alarm volume has to be between 0 and 100")
		}
		if a.AutoOff < 0 || a.AutoOff > MaxAutoOffMinutes {
			return fmt.Errorf("the switch-off time has to be between 0 and %d minutes", MaxAutoOffMinutes)
		}
		if a.OffAt = strings.TrimSpace(a.OffAt); a.OffAt != "" {
			off, err := time.Parse(clockLayout, a.OffAt)
			if err != nil || len(a.OffAt) != len(clockLayout) {
				return fmt.Errorf("the switch-off time has to be a time of day like 20:00")
			}
			if off.Hour() == a.Hour && off.Minute() == a.Minute {
				return fmt.Errorf("the switch-off time has to differ from the alarm time")
			}
			// One switch-off, not two racing each other: the time of day wins.
			a.AutoOff = 0
		}
		if !validSnooze(a.Snooze) {
			return fmt.Errorf("the snooze time has to be 5, 9, 10 or 15 minutes")
		}
		// An empty day set is a validation error, never an implicit "every
		// day": a client that sends days:[] would otherwise arm a daily
		// surprise nobody asked for.
		if len(a.Days) == 0 {
			return fmt.Errorf("pick at least one day for alarm %d", i+1)
		}
		day := map[int]bool{}
		for _, w := range a.Days {
			if w < 0 || w > 6 {
				return fmt.Errorf("alarm %d has a day outside Sunday to Saturday", i+1)
			}
			if day[w] {
				return fmt.Errorf("alarm %d names the same day twice", i+1)
			}
			day[w] = true
		}
		sort.Ints(a.Days)
		// An id the editor did not supply is assigned here rather than
		// required of the client: it only has to be stable and unique.
		if a.ID == "" {
			a.ID = freeID(taken, a.Hour, a.Minute, i)
			taken[a.ID] = true
		}
		if seen[a.ID] {
			return fmt.Errorf("two alarms share the id %q", a.ID)
		}
		seen[a.ID] = true
	}
	if d.Alarms == nil {
		d.Alarms = []Alarm{}
	}
	return d.validateSkipDates()
}

// validateSkipDates checks, sorts and de-duplicates the skip dates in place.
// A duplicate is dropped rather than rejected: adding a day that is already
// on the list is a harmless double tap, not a mistake worth an error.
func (d *Document) validateSkipDates() error {
	if len(d.SkipDates) == 0 {
		d.SkipDates = nil
		return nil
	}
	seen := make(map[string]bool, len(d.SkipDates))
	out := make([]string, 0, len(d.SkipDates))
	for _, raw := range d.SkipDates {
		day := strings.TrimSpace(raw)
		if !validDate(day) {
			return fmt.Errorf("%q is not a date like 2026-12-24", raw)
		}
		if seen[day] {
			continue
		}
		seen[day] = true
		out = append(out, day)
	}
	if len(out) > MaxSkipDates {
		return fmt.Errorf("at most %d days without an alarm", MaxSkipDates)
	}
	// The layout sorts lexically in calendar order.
	sort.Strings(out)
	d.SkipDates = out
	return nil
}

func validDate(day string) bool {
	_, err := time.Parse(dateLayout, day)
	return err == nil && len(day) == len(dateLayout)
}

// DropPastSkipDates removes the skip dates before today, today being the
// calendar day of now in the document's zone. Today itself stays, because an
// alarm later today is still skipped. Called on every save and on every read
// for an editor, so a past holiday never takes up one of the MaxSkipDates
// places and the list the user sees only holds days still to come. A zone that
// does not resolve leaves the list alone; Validate reports that zone anyway.
func (d *Document) DropPastSkipDates(now time.Time) {
	if len(d.SkipDates) == 0 {
		return
	}
	loc, err := d.Location()
	if err != nil {
		return
	}
	today := now.In(loc).Format(dateLayout)
	kept := make([]string, 0, len(d.SkipDates))
	for _, day := range d.SkipDates {
		// A malformed entry is kept for Validate to report rather than
		// silently thrown away here.
		if t := strings.TrimSpace(day); validDate(t) && t < today {
			continue
		}
		kept = append(kept, day)
	}
	if len(kept) == 0 {
		kept = nil
	}
	d.SkipDates = kept
}

// freeID returns a readable id no other alarm in the document holds.
//
// The position is only a starting guess, never the answer: deleting an alarm
// shifts every later one down, so the stored ids drift out of step with the
// positions they were named after. Two alarms at 07:00, the first one deleted,
// and the next alarm added at 07:00 lands on the index the survivor was named
// from: without this search the save would be rejected with "two alarms share
// the id", and a retry would produce exactly the same clash, so the user could
// never add that alarm at all.
//
// The loop always terminates: at most MaxAlarms ids can be taken.
func freeID(taken map[string]bool, hour, minute, from int) string {
	for n := from; ; n++ {
		id := fmt.Sprintf("%02d%02d-%d", hour, minute, n)
		if !taken[id] {
			return id
		}
	}
}

// ErrStale is SetAt's answer when the document changed since the caller read
// it: another editor saved in between.
var ErrStale = errors.New("the alarms were changed from somewhere else in the meantime")

// Store is the NAND-persisted document.
type Store struct {
	path   string
	logger *slog.Logger

	// wmu serialises writers, so the revision check, the bump and the file
	// write of one save cannot interleave with another's.
	wmu sync.Mutex
	mu  sync.RWMutex
	doc Document
}

// New returns a path-less store that never writes. Used by tests and by a dev
// agent with no NAND under it.
func New() *Store {
	return &Store{logger: slog.Default(), doc: Document{Alarms: []Alarm{}}}
}

// Load reads the document from path. A missing file is an empty document and no
// error. A primary that is missing, 0 bytes or corrupt is recovered from the
// durable .bak sibling, because the failure this protects against (a power cut
// at standby truncating the file) is exactly "my alarm did not go off".
func Load(path string, logger *slog.Logger) (*Store, error) {
	if logger == nil {
		logger = slog.Default()
	}
	s := &Store{path: path, logger: logger, doc: Document{Alarms: []Alarm{}}}
	b, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return s, fmt.Errorf("read alarms: %w", err)
	}
	if len(b) > 0 {
		if doc, perr := parse(b); perr == nil {
			s.doc = doc
			s.warnDefect()
			return s, nil
		}
		// Primary present but corrupt: fall through to the backup.
	}
	if bb, berr := os.ReadFile(path + ".bak"); berr == nil && len(bb) > 0 {
		if doc, perr := parse(bb); perr == nil {
			s.doc = doc
			s.warnDefect()
			// Restore the primary so the box is whole again and a GET stops
			// answering empty.
			_ = atomicfile.WriteFile(path, bb, 0o644)
			logger.Warn("alarms: the stored file was unreadable, recovered from the backup")
			return s, nil
		}
	}
	if len(b) > 0 {
		return s, fmt.Errorf("parse alarms: unknown format in %s", path)
	}
	return s, nil
}

func parse(b []byte) (Document, error) {
	var doc Document
	if err := json.Unmarshal(b, &doc); err != nil {
		return Document{Alarms: []Alarm{}}, err
	}
	if doc.Alarms == nil {
		doc.Alarms = []Alarm{}
	}
	return doc, nil
}

// warnDefect keeps a stored document that no longer validates rather than
// dropping it: one bad entry must not take the working alarms down with it.
// The next save from an editor rewrites the file.
func (s *Store) warnDefect() {
	d := s.doc
	if err := d.Validate(); err != nil {
		s.logger.Warn("alarms: the stored document has a defect, some alarms may not go off", "err", err)
	}
}

// Get returns a copy of the document.
func (s *Store) Get() Document {
	if s == nil {
		return Document{Alarms: []Alarm{}}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneDoc(s.doc)
}

// Set validates, replaces and persists the document, whatever revision it was
// read at. This is the only NAND write in this file, and it happens on a save
// from an editor, never on a fire.
func (s *Store) Set(d Document) error {
	_, err := s.set(d, false, 0)
	return err
}

// SetAt is Set for an editor that names the revision it read: when the stored
// document has moved on since, nothing is written and the answer is ErrStale.
// It returns the document as stored, revision included.
func (s *Store) SetAt(d Document, rev int64) (Document, error) {
	return s.set(d, true, rev)
}

// Rev returns the stored document's revision.
func (s *Store) Rev() int64 {
	if s == nil {
		return 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.doc.Rev
}

func (s *Store) set(d Document, check bool, rev int64) (Document, error) {
	if err := d.Validate(); err != nil {
		return Document{}, err
	}
	s.wmu.Lock()
	defer s.wmu.Unlock()
	s.mu.Lock()
	cur := s.doc.Rev
	if check && rev != cur {
		s.mu.Unlock()
		return Document{}, ErrStale
	}
	d.Rev = cur + 1
	s.doc = cloneDoc(d)
	s.mu.Unlock()
	if s.path == "" {
		return cloneDoc(d), nil
	}
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return Document{}, err
	}
	// Durable write (fsync + rename): a plain write can leave a 0-byte file
	// behind a standby power cut.
	if err := atomicfile.WriteFile(s.path, b, 0o644); err != nil {
		return Document{}, err
	}
	// The backup only ever holds a document that was written whole.
	_ = atomicfile.WriteFile(s.path+".bak", b, 0o644)
	return cloneDoc(d), nil
}

func cloneDoc(d Document) Document {
	out := Document{Zone: d.Zone, Rev: d.Rev, Alarms: make([]Alarm, 0, len(d.Alarms))}
	if len(d.SkipDates) > 0 {
		out.SkipDates = append([]string(nil), d.SkipDates...)
	}
	for _, a := range d.Alarms {
		a.Days = append([]int(nil), a.Days...)
		out.Alarms = append(out.Alarms, a)
	}
	return out
}

// Snapshot is the debug-section view of the store.
func (s *Store) Snapshot() any {
	if s == nil {
		return nil
	}
	d := s.Get()
	enabled := 0
	for _, a := range d.Alarms {
		if a.Enabled {
			enabled++
		}
	}
	return map[string]any{
		"zone":    d.Zone,
		"count":   len(d.Alarms),
		"enabled": enabled,
		"skip":    d.SkipDates,
		"alarms":  d.Alarms,
	}
}
