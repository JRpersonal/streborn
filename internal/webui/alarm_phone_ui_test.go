package webui

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/JRpersonal/streborn/internal/alarm"
)

// The alarm card is markup plus vanilla JS inside one embedded file, so the
// only cheap guard against losing a piece of it is to assert on the text.
func TestPhoneRemoteHasTheAlarmCard(t *testing.T) {
	for _, want := range []string{
		`id="lblAlarm"`,
		`id="alarmSum"`,
		`id="alarmList"`,
		`id="btnAlarmAdd"`,
		`id="alarmZone"`,
		`id="alarmWarn"`,
	} {
		if !strings.Contains(indexHTML, want) {
			t.Errorf("the alarm card is missing %s", want)
		}
	}
}

// An agent without /api/alarms falls through to handleIndex and answers 200
// with the whole web UI as a STRING. Without this guard the card renders empty
// and a speaker that simply needs an update looks like one with no alarms
// (the #487 experience).
func TestPhoneRemoteAlarmGuardsAnOlderAgent(t *testing.T) {
	if !strings.Contains(indexHTML, "Array.isArray(d.alarms)") {
		t.Error("loadAlarms has to check the answer is really an alarm document")
	}
}

// A save that failed must never look like a save that worked.
func TestPhoneRemoteAlarmReportsAFailedSave(t *testing.T) {
	if !strings.Contains(indexHTML, "T.alarmFail") {
		t.Error("a failed alarm save has to be visible on the card")
	}
}

// The clock warning is the most valuable string on the card: an alarm that
// cannot go off must not look armed.
func TestPhoneRemoteAlarmShowsTheClockWarning(t *testing.T) {
	if !strings.Contains(indexHTML, "T.alarmClockBad") {
		t.Error("the card has to say when the speaker does not know the time")
	}
	if !strings.Contains(indexHTML, "clockTrusted === false") {
		t.Error("the warning has to be driven by the status block")
	}
}

// An empty zone silently means UTC, which is the one failure that looks like it
// worked until an hour too late, so the zone is always on screen.
func TestPhoneRemoteAlarmAlwaysShowsTheZone(t *testing.T) {
	if !strings.Contains(indexHTML, "T.alarmZone") {
		t.Error("the card has to show which zone the times are in")
	}
}

func TestPhoneRemoteAlarmIsLoadedOnOpen(t *testing.T) {
	if !strings.Contains(indexHTML, "loadAlarms()") {
		t.Error("loadAlarms has to run when the page opens")
	}
}

func TestPhoneRemoteAlarmLabelsAreLocalised(t *testing.T) {
	if !strings.Contains(indexHTML, "set('lblAlarm', T.alarm)") {
		t.Error("applyStaticI18n has to set the alarm labels, or the English fallback markup stays on screen")
	}
}

// Every alarm string exists in every locale bundle.
//
// The bundle count is taken from a key in I18N while the alarm keys live in
// I18N2. That works because both dictionaries carry the same 12 locales, which
// is the same assumption TestPhoneRemoteLocalesCarryNoPresets already makes.
func TestPhoneRemoteLocalesCarryTheAlarm(t *testing.T) {
	bundles := strings.Count(indexHTML, "now:\"")
	if bundles == 0 {
		t.Fatal("could not find any locale bundle in indexHTML")
	}
	for _, key := range []string{
		"alarm", "alarmNone", "alarmAdd", "alarmSave", "alarmDelete", "alarmCancel",
		"alarmPreset", "alarmVol", "alarmVolKeep", "alarmZone", "alarmClockBad",
		"alarmFail", "alarmNext", "alarmDow", "alarmOff", "alarmOffNever",
		"alarmOffMin", "alarmOffHours", "alarmSnooze", "alarmSnoozeHint",
		"alarmFadeIn", "alarmFadeInHint",
	} {
		got := len(regexp.MustCompile(key+`:"`).FindAllString(indexHTML, -1))
		if got != bundles {
			t.Errorf("%s: %d locale bundles but %d keys", key, bundles, got)
		}
	}
}

// An alarm on an empty key is skipped when it comes due (discussion #1897), so
// the editor marks the key, refuses the save, and shows the speaker's reason
// when the speaker refuses one the page could not know about.
func TestPhoneRemoteAlarmWarnsAboutAnEmptyKey(t *testing.T) {
	for _, want := range []string{
		"function alarmKeyEmpty(slot)",
		"if (alarmKeyEmpty(slot)) return fmt(T.alarmKeyEmpty, { n: keyName(slot) });",
		"var empty = alarmKeyEmpty(i);",
		"if (alarmKeyEmpty(alarmDraft.slot)) {",
		"if (c.checked && alarmKeyEmpty(a.slot)) {",
		"apiDetail('/api/alarms', 'PUT', body)",
	} {
		if !strings.Contains(indexHTML, want) {
			t.Errorf("the alarm editor is missing %q", want)
		}
	}
	for _, want := range []string{
		`alarmKeyEmpty:"Key {n} (empty)"`,
		`alarmKeyEmpty:"Taste {n} (leer)"`,
		`alarmKeyEmptyFail:"Key {n} is empty`,
		`alarmKeyEmptyFail:"Taste {n} ist leer`,
	} {
		if !strings.Contains(indexHTML, want) {
			t.Errorf("the EN or DE bundle is missing %s", want)
		}
	}
}

// alarmDow is one key holding seven names, split on whitespace at render time.
// A bundle that lost one would silently paint "undefined" on a day chip.
func TestPhoneRemoteAlarmDayNamesAreSeven(t *testing.T) {
	for _, m := range regexp.MustCompile(`alarmDow:"([^"]*)"`).FindAllStringSubmatch(indexHTML, -1) {
		if got := len(strings.Fields(m[1])); got != 7 {
			t.Errorf("alarmDow %q has %d names, want 7", m[1], got)
		}
	}
}

// The time and volume live only in the DOM until save. Picking a preset chip
// re-renders the editor from alarmDraft, so they have to be captured first or
// a typed-but-unsaved time snaps back to the default (field report 2026-09-08:
// "the time jumps back to 7:00 whenever you select another preset").
func TestPhoneRemoteAlarmKeepsTheTimeWhenPickingAPreset(t *testing.T) {
	if !strings.Contains(indexHTML, "function captureAlarmEditor()") {
		t.Fatal("the editor needs a capture step for its DOM-only fields")
	}
	// The capture has to run BEFORE the slot is changed and the editor rebuilt.
	handler := "captureAlarmEditor();\n      alarmDraft.slot = Number(b.getAttribute('data-alarm-slot'));\n      renderAlarms();"
	if !strings.Contains(indexHTML, handler) {
		t.Error("the preset chip handler has to capture the time and volume before re-rendering")
	}
	// And save goes through the same capture, so the two paths cannot drift.
	if !strings.Contains(indexHTML, "press(save);\n    captureAlarmEditor();") {
		t.Error("save has to reuse the same capture step")
	}
}

// The time uses the platform's own picker, so a phone gets its native wheel and
// whichever of 12h/24h its locale uses. The element's VALUE is always 24h
// "HH:MM" whatever the display, which is what captureAlarmEditor parses.
func TestPhoneRemoteAlarmUsesTheNativeTimePicker(t *testing.T) {
	if !strings.Contains(indexHTML, `<input type="time" id="alarmTime"`) {
		t.Error("the alarm editor needs the platform time input")
	}
	if !strings.Contains(indexHTML, "String(t.value).split(':')") {
		t.Error("the capture step has to parse the input's 24h HH:MM value")
	}
}

// The week is SHOWN Monday first, the way a European week reads, while the
// stored values stay 0=Sunday so they still line up with Go's time.Weekday.
func TestPhoneRemoteAlarmWeekStartsMonday(t *testing.T) {
	if !strings.Contains(indexHTML, "function alarmDayOrder() { return [1, 2, 3, 4, 5, 6, 0]; }") {
		t.Fatal("the weekday chips have to render Monday first")
	}
	// Both the chips and the summary label follow that order.
	if strings.Count(indexHTML, "alarmDayOrder()") < 3 {
		t.Error("the chips and the summary label both have to use the display order")
	}
}

// The switch-off answers "what if you forgot the alarm and are not home". It is
// a DOM-only field like the volume, so it MUST go through captureAlarmEditor or
// it snaps back the moment a preset chip re-renders the editor.
func TestPhoneRemoteAlarmHasASwitchOff(t *testing.T) {
	if !strings.Contains(indexHTML, `id="alarmAutoOff"`) {
		t.Error("the alarm editor is missing the switch-off control")
	}
	if !strings.Contains(indexHTML, "alarmDraft.autoOff = Number(off.value) || 0;") {
		t.Error("the switch-off has to be captured before the editor re-renders")
	}
	// A new alarm switches off by itself an hour after it starts; the stored
	// zero still means never, so an alarm saved without the field is unchanged.
	if !strings.Contains(indexHTML, "volume: 0, autoOff: 60, snooze: 9, fadeIn: true }") {
		t.Error("a new alarm has to default to switching off after an hour")
	}
}

// The switch-off list reaches the backend's 12-hour bound (discussion #1364),
// a saved value outside the list keeps its own entry, and every unit label
// carries the {n} placeholder the editor substitutes.
func TestPhoneRemoteAlarmAutoOffReachesTwelveHours(t *testing.T) {
	steps := fmt.Sprintf("[15, 30, 60, 120, 240, 480, %d]", alarm.MaxAutoOffMinutes)
	if !strings.Contains(indexHTML, steps) {
		t.Errorf("the alarm editor has to offer %s, ending at alarm.MaxAutoOffMinutes", steps)
	}
	if !strings.Contains(indexHTML, "if (savedOff > 0 && offSteps.indexOf(savedOff) < 0) {") {
		t.Error("a saved switch-off outside the list must not fall back to Never")
	}
	for _, key := range []string{"alarmOffMin", "alarmOffHours"} {
		for _, m := range regexp.MustCompile(key+`:"([^"]*)"`).FindAllStringSubmatch(indexHTML, -1) {
			if !strings.Contains(m[1], "{n}") {
				t.Errorf("%s %q lacks the {n} placeholder", key, m[1])
			}
		}
	}
}

// The volume is a slider, not a dropdown of tens: picking a wake-up level is a
// "somewhere around here" decision, and snapping to tens was too coarse.
// Zero keeps its meaning of "leave the speaker's own level alone", so the live
// label reads alarmVolKeep at the bottom of the travel rather than showing 0.
func TestPhoneRemoteAlarmVolumeIsASlider(t *testing.T) {
	if !strings.Contains(indexHTML, `type="range" id="alarmVol"`) {
		t.Error("the alarm volume has to be a slider")
	}
	if strings.Contains(indexHTML, `<select id="alarmVol">`) {
		t.Error("the coarse volume dropdown must not come back")
	}
	if !strings.Contains(indexHTML, `step="1"`) {
		t.Error("the slider has to move in single steps, not tens")
	}
	if !strings.Contains(indexHTML, "lab.textContent = Number(vol.value) > 0 ? vol.value : T.alarmVolKeep;") {
		t.Error("the live label has to say 'leave as it is' at zero rather than showing 0")
	}
}

// The snooze length (discussion #1415) is per alarm, offers exactly the
// backend's alarm.SnoozeChoices, opens at 9 for an alarm saved before the
// field existed, and goes through captureAlarmEditor like every other
// DOM-only field, or it snaps back when a preset chip re-renders the editor.
func TestPhoneRemoteAlarmHasASnoozeLength(t *testing.T) {
	if !strings.Contains(indexHTML, `<select id="alarmSnooze" class="xfsel">`) {
		t.Error("the alarm editor is missing the snooze length")
	}
	choices := strings.ReplaceAll(fmt.Sprint(alarm.SnoozeChoices), " ", ", ")
	if !strings.Contains(indexHTML, "var snoozes = "+choices+".map(") {
		t.Errorf("the snooze list has to be %s, the backend's alarm.SnoozeChoices", choices)
	}
	if !strings.Contains(indexHTML, "var snoozeNow = Number(a.snooze) || 9;") {
		t.Error("an alarm without a snooze length has to open at 9 minutes")
	}
	if !strings.Contains(indexHTML, "alarmDraft.snooze = Number(snz.value) || 9;") {
		t.Error("the snooze length has to be captured before the editor re-renders")
	}
}

// Days without an alarm (discussion #1491): a list under the alarms with the
// platform date picker, saved at once on add and remove, and always sent with
// a save so an empty list really clears it.
func TestPhoneRemoteAlarmSkipDates(t *testing.T) {
	for _, want := range []string{
		`'<input type="date" id="' + id + '"`,
		"field('alarmSkipDate', T.alarmSkipFrom) + field('alarmSkipTo', T.alarmSkipTo)",
		`id="btnAlarmSkipAdd"`,
		"data-skip-del",
		"skipDates: alarmDoc.skipDates || []",
		"skipDates: Array.isArray(d.skipDates) ? d.skipDates : []",
		"}).join('') + alarmSkipHtml();",
		"fmt(T.alarmSkipFull, { n: max })",
	} {
		if !strings.Contains(indexHTML, want) {
			t.Errorf("the skip dates are missing %s", want)
		}
	}
	bundles := strings.Count(indexHTML, "now:\"")
	for _, key := range []string{"alarmSkip", "alarmSkipAdd", "alarmSkipRemove", "alarmSkipHint", "alarmSkipFull"} {
		if got := len(regexp.MustCompile(key+`:"`).FindAllString(indexHTML, -1)); got != bundles {
			t.Errorf("%s: %d locale bundles but %d keys", key, bundles, got)
		}
	}
	for _, m := range regexp.MustCompile(`alarmSkipFull:"([^"]*)"`).FindAllStringSubmatch(indexHTML, -1) {
		if !strings.Contains(m[1], "{n}") {
			t.Errorf("alarmSkipFull %q lacks the {n} placeholder", m[1])
		}
	}
}

// A range of days in one step (Ideas discussion #2312): a "to" field next to
// the first day, runs of consecutive days drawn as one chip that removes all
// of them, and the strings for it in every language the page speaks, with the
// placeholders the code fills in.
func TestPhoneRemoteAlarmSkipRanges(t *testing.T) {
	for _, want := range []string{
		"alarmRangeDays(from < today ? today : from, to || from)",
		"alarmSkipRuns(alarmDoc.skipDates).map(",
		"data-skip-del-to",
		"data-skip-open",
		"fmt(T.alarmSkipRangeFull, { total: total, n: max })",
		"fmt(T.alarmSkipRange, { from: alarmRunEnd(run.from), to: alarmRunEnd(run.to) })",
		"if (to && to < from) { say(T.alarmSkipOrder); return; }",
	} {
		if !strings.Contains(indexHTML, want) {
			t.Errorf("the skip ranges are missing %s", want)
		}
	}
	bundles := strings.Count(indexHTML, "now:\"")
	placeholders := map[string][]string{
		"alarmSkipFrom":      nil,
		"alarmSkipTo":        nil,
		"alarmSkipRange":     {"{from}", "{to}"},
		"alarmSkipRunOpen":   {"{n}"},
		"alarmSkipOrder":     nil,
		"alarmSkipRangeFull": {"{total}", "{n}"},
		"alarmSkipRangeHint": nil,
	}
	for key, want := range placeholders {
		found := regexp.MustCompile(key+`:"([^"]*)"`).FindAllStringSubmatch(indexHTML, -1)
		if len(found) != bundles {
			t.Errorf("%s: %d locale bundles but %d keys", key, bundles, len(found))
		}
		for _, m := range found {
			if strings.Contains(m[1], "—") {
				t.Errorf("%s %q carries an em dash", key, m[1])
			}
			for _, p := range want {
				if !strings.Contains(m[1], p) {
					t.Errorf("%s %q lacks the %s placeholder", key, m[1], p)
				}
			}
		}
	}
}

// The switch-off can also be a time of day (discussion #1364): a choice in the
// same list that reveals the platform time picker, captured like every other
// DOM-only field and dropped again when the user picks minutes or Never.
func TestPhoneRemoteAlarmSwitchOffAtATimeOfDay(t *testing.T) {
	for _, want := range []string{
		`'<option value="at"'`,
		`<input type="time" id="alarmOffAt"`,
		"row.hidden = offSel.value !== 'at';",
		"alarmDraft.offAt = String(offAtIn.value).slice(0, 5);",
		"delete alarmDraft.offAt;",
		"T.alarmOffAtHint",
	} {
		if !strings.Contains(indexHTML, want) {
			t.Errorf("the time-of-day switch-off is missing %s", want)
		}
	}
	bundles := strings.Count(indexHTML, "now:\"")
	for _, key := range []string{"alarmOffAt", "alarmOffAtHint"} {
		if got := len(regexp.MustCompile(key+`:"`).FindAllString(indexHTML, -1)); got != bundles {
			t.Errorf("%s: %d locale bundles but %d keys", key, bundles, got)
		}
	}
}

// The fade-in (Ideas discussion #1994) is a DOM-only field like the volume:
// it has to go through captureAlarmEditor or a preset chip's re-render drops
// it. A new alarm fades in; an alarm saved before the option keeps its
// missing field and rings as it always did. Without a volume the box is
// greyed out, there is nothing to fade in to.
func TestPhoneRemoteAlarmHasAFadeIn(t *testing.T) {
	for _, want := range []string{
		`id="alarmFadeIn"`,
		"(a.fadeIn ? ' checked' : '')",
		"if (fi) alarmDraft.fadeIn = !!fi.checked;",
		"if (fi) fi.disabled = !(Number(vol.value) > 0);",
		"T.alarmFadeInHint",
		`alarmFadeIn:"Fade in slowly"`,
		`alarmFadeIn:"Langsam lauter werden"`,
	} {
		if !strings.Contains(indexHTML, want) {
			t.Errorf("the alarm editor is missing %q", want)
		}
	}
}
