package boxwrites

import (
	"reflect"
	"testing"
	"time"
)

// resetLedger clears the package-global ledger so each test starts from a
// write-free state.
func resetLedger() {
	mu.Lock()
	hour = map[string]int{}
	totals = map[string]int{}
	lastAt = map[string]time.Time{}
	slotAt = map[slotKey]stamps{}
	mu.Unlock()
}

// backdate moves a kind's last-write timestamp into the past, so window
// expiry can be tested deterministically instead of sleeping.
func backdate(kind string, ago time.Duration) {
	mu.Lock()
	lastAt[kind] = time.Now().Add(-ago)
	mu.Unlock()
}

// WroteWithin is what lets a watchdog tell STR's own footprint apart from the
// speaker failing on its own: a fresh write must be seen inside the window, an
// old one must have expired, and a kind never written must report false.
func TestWroteWithin(t *testing.T) {
	tests := []struct {
		name    string
		arrange func()
		kind    string
		window  time.Duration
		want    bool
	}{
		{
			name:    "fresh write is seen within the window",
			arrange: func() { Note("addpreset", "STANDBY") },
			kind:    "addpreset",
			window:  time.Minute,
			want:    true,
		},
		{
			name: "write older than the window has expired",
			arrange: func() {
				Note("addpreset", "STANDBY")
				backdate("addpreset", time.Hour)
			},
			kind:   "addpreset",
			window: time.Minute,
			want:   false,
		},
		{
			name:    "never-recorded kind reports false",
			arrange: func() { Note("addpreset", "STANDBY") },
			kind:    "setmarge",
			window:  time.Hour,
			want:    false,
		},
		{
			name:    "kind matches regardless of the source it was recorded with",
			arrange: func() { Note("upnp-resume", "SPOTIFY") },
			kind:    "upnp-resume",
			window:  time.Minute,
			want:    true,
		},
		{
			name:    "zero window never matches",
			arrange: func() { Note("addpreset", "STANDBY") },
			kind:    "addpreset",
			window:  0,
			want:    false,
		},
		{
			name:    "non-positive NoteN does not count as a write",
			arrange: func() { NoteN("addpreset", "STANDBY", 0) },
			kind:    "addpreset",
			window:  time.Hour,
			want:    false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetLedger()
			tt.arrange()
			if got := WroteWithin(tt.kind, tt.window); got != tt.want {
				t.Errorf("WroteWithin(%q, %v) = %v, want %v", tt.kind, tt.window, got, tt.want)
			}
		})
	}
}

// The counter key is "kind@source", an empty source is recorded as "unknown"
// so the gap itself is visible, and non-positive counts are ignored.
func TestNoteCounterKeys(t *testing.T) {
	tests := []struct {
		name    string
		arrange func()
		want    map[string]int
	}{
		{
			name:    "single write keyed by kind and source",
			arrange: func() { Note("addpreset", "STANDBY") },
			want:    map[string]int{"addpreset@STANDBY": 1},
		},
		{
			name: "repeat writes accumulate under the same key",
			arrange: func() {
				Note("addpreset", "STANDBY")
				NoteN("addpreset", "STANDBY", 5)
			},
			want: map[string]int{"addpreset@STANDBY": 6},
		},
		{
			name:    "empty source is recorded as unknown",
			arrange: func() { Note("setmarge", "") },
			want:    map[string]int{"setmarge@unknown": 1},
		},
		{
			name:    "whitespace-only source is recorded as unknown",
			arrange: func() { Note("setmarge", "  ") },
			want:    map[string]int{"setmarge@unknown": 1},
		},
		{
			name: "non-positive counts are ignored",
			arrange: func() {
				NoteN("addpreset", "STANDBY", 0)
				NoteN("addpreset", "STANDBY", -3)
			},
			want: map[string]int{},
		},
		{
			name: "different sources for one kind stay separate keys",
			arrange: func() {
				Note("upnp-resume", "SPOTIFY")
				Note("upnp-resume", "LOCAL_INTERNET_RADIO")
			},
			want: map[string]int{
				"upnp-resume@SPOTIFY":              1,
				"upnp-resume@LOCAL_INTERNET_RADIO": 1,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetLedger()
			tt.arrange()
			if got := Totals(); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Totals() = %v, want %v", got, tt.want)
			}
		})
	}
}

// SnapshotReset hands out the hourly window and starts a fresh one; the
// running totals must survive the reset, and an untouched window must come
// back empty (the healthy overnight state).
func TestSnapshotReset(t *testing.T) {
	resetLedger()
	Note("addpreset", "STANDBY")
	NoteN("addpreset", "STANDBY", 2)
	Note("setmarge", "")

	want := map[string]int{"addpreset@STANDBY": 3, "setmarge@unknown": 1}
	if got := SnapshotReset(); !reflect.DeepEqual(got, want) {
		t.Fatalf("first SnapshotReset() = %v, want %v", got, want)
	}
	// The window restarted: a second snapshot with no writes in between is empty.
	if got := SnapshotReset(); len(got) != 0 {
		t.Fatalf("second SnapshotReset() = %v, want empty", got)
	}
	// The since-start totals are not touched by the hourly reset.
	if got := Totals(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Totals() after SnapshotReset = %v, want %v", got, want)
	}
}

// Totals must return a copy: a caller mutating the returned map (the debug
// section serializer) must not corrupt the ledger.
func TestTotalsReturnsCopy(t *testing.T) {
	resetLedger()
	Note("addpreset", "STANDBY")

	got := Totals()
	got["addpreset@STANDBY"] = 999
	got["injected@key"] = 1

	want := map[string]int{"addpreset@STANDBY": 1}
	if again := Totals(); !reflect.DeepEqual(again, want) {
		t.Errorf("Totals() after mutating a previous result = %v, want %v", again, want)
	}
}

// Format renders the hourly WARN line: stable (sorted) key order, compact
// "kind@source=n" pairs, and "" for a write-free window.
func TestFormat(t *testing.T) {
	tests := []struct {
		name string
		in   map[string]int
		want string
	}{
		{
			name: "empty map renders empty string",
			in:   map[string]int{},
			want: "",
		},
		{
			name: "nil map renders empty string",
			in:   nil,
			want: "",
		},
		{
			name: "single entry",
			in:   map[string]int{"addpreset@STANDBY": 6},
			want: "addpreset@STANDBY=6",
		},
		{
			name: "entries are sorted by key",
			in: map[string]int{
				"setmarge@unknown":    1,
				"addpreset@STANDBY":   6,
				"upnp-resume@SPOTIFY": 2,
			},
			want: "addpreset@STANDBY=6 setmarge@unknown=1 upnp-resume@SPOTIFY=2",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Format(tt.in); got != tt.want {
				t.Errorf("Format(%v) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// OwnSelectionWithin takes a key STR pressed for that key only, and any item
// STR handed to /select for every key (the speaker announces the select under
// whatever slot holds the item).
func TestOwnSelectionWithin(t *testing.T) {
	resetLedger()
	if OwnSelectionWithin(4, time.Minute) {
		t.Fatal("nothing noted, yet a selection was taken for STR's own")
	}
	NoteSlot("presetkey", 2)
	if !OwnSelectionWithin(2, time.Minute) || OwnSelectionWithin(4, time.Minute) {
		t.Fatal("a key press must mark that key only")
	}
	NoteSlot("select", 0)
	if !OwnSelectionWithin(4, time.Minute) {
		t.Fatal("an own /select must mark any key")
	}
	mu.Lock()
	slotAt[slotKey{"select", 0}] = stamps{time.Now().Add(-time.Hour)}
	slotAt[slotKey{"presetkey", 2}] = stamps{time.Now().Add(-time.Hour)}
	mu.Unlock()
	if OwnSelectionWithin(2, time.Minute) || OwnSelectionWithin(4, time.Minute) {
		t.Fatal("hour-old own commands still taken for an echo")
	}
}

// SlotWrittenWithin is per slot: a write on one key must not mask another,
// and an old write must have expired.
func TestSlotWrittenWithin(t *testing.T) {
	resetLedger()
	if SlotWrittenWithin(6, time.Minute) {
		t.Fatal("never-written slot reported as written")
	}
	NoteSlot("addpreset", 6)
	if !SlotWrittenWithin(6, time.Minute) {
		t.Fatal("fresh write on slot 6 not seen")
	}
	if SlotWrittenWithin(5, time.Minute) {
		t.Fatal("write on slot 6 leaked onto slot 5")
	}
	mu.Lock()
	slotAt[slotKey{"addpreset", 6}] = stamps{time.Now().Add(-time.Hour)}
	mu.Unlock()
	if SlotWrittenWithin(6, time.Minute) {
		t.Fatal("hour-old write still reported inside a one-minute window")
	}
}

// PresetWrittenWithin sees both kinds of preset write: a whole sweep and a
// single slot (a native service key, which stamps only its slot). Other
// writes and expired ones do not count.
func TestPresetWrittenWithin(t *testing.T) {
	resetLedger()
	if PresetWrittenWithin(time.Minute) {
		t.Fatal("a ledger without writes reports a preset write")
	}
	Note("setmarge", "")
	NoteSlot("presetkey", 3)
	if PresetWrittenWithin(time.Minute) {
		t.Fatal("a re-onboarding or a key press counted as a preset write")
	}
	NoteN("addpreset", "INVALID_SOURCE", 6)
	if !PresetWrittenWithin(time.Minute) {
		t.Fatal("a fresh sweep not seen")
	}
	backdate("addpreset", time.Hour)
	if PresetWrittenWithin(time.Minute) {
		t.Fatal("an hour-old sweep still seen")
	}
	NoteSlot("addpreset", 4)
	if !PresetWrittenWithin(time.Minute) {
		t.Fatal("a fresh single-slot write not seen")
	}
	mu.Lock()
	slotAt[slotKey{"addpreset", 4}] = stamps{time.Now().Add(-time.Hour)}
	mu.Unlock()
	if PresetWrittenWithin(time.Minute) {
		t.Fatal("an hour-old single-slot write still seen")
	}
}

// An echo looked at late belongs to the command it answers, also when STR has
// sent another one since.
func TestOwnSelectionAtKnowsEarlierCommands(t *testing.T) {
	resetLedger()
	first := time.Now().Add(-5 * time.Second)
	mu.Lock()
	slotAt[slotKey{"select", 0}] = stamps{first}
	mu.Unlock()
	NoteSlot("select", 0)
	if !OwnSelectionAt(2, first.Add(300*time.Millisecond), 2*time.Second) {
		t.Error("the echo of the command before the newest one counts as a person")
	}
	for range 3 * stampsKept {
		NoteSlot("select", 0)
	}
	if n := len(slotAt[slotKey{"select", 0}]); n != stampsKept {
		t.Errorf("%d stamps kept, want %d", n, stampsKept)
	}
}

// OwnSelectionAt judges a frame by when it arrived: an echo looked at late is
// still the echo, and a frame from before the command never is.
func TestOwnSelectionAt(t *testing.T) {
	resetLedger()
	sent := time.Now().Add(-10 * time.Second)
	mu.Lock()
	slotAt[slotKey{"presetkey", 2}] = stamps{sent}
	mu.Unlock()
	for _, tc := range []struct {
		name string
		key  int
		at   time.Time
		want bool
	}{
		{"echo, looked at ten seconds later", 2, sent.Add(300 * time.Millisecond), true},
		{"before the command", 2, sent.Add(-300 * time.Millisecond), false},
		{"long after it", 2, sent.Add(3 * time.Second), false},
		{"another key", 4, sent.Add(300 * time.Millisecond), false},
	} {
		if got := OwnSelectionAt(tc.key, tc.at, 2*time.Second); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
