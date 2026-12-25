package webui

import (
	"regexp"
	"strings"
	"testing"
)

// The phone remote shows a card for each speaker fault the agent reports in
// speakerFaults (speakerfaults.go), in every language the page speaks, and
// knows the words for every code the agent can raise.
func TestPhoneRemoteSpeakerFaultCard(t *testing.T) {
	page := readIndexHTML(t)
	for _, want := range []string{
		`id="faultCard"`,
		`String((av && av.speakerFaults) || '').split(',')`,
		`Object.prototype.hasOwnProperty.call(PHONE_FAULTS, fc)`,
		`var baseF = I18NF.en, selF = I18NF[code] || baseF;`,
		`'` + FaultBatteryNoAnswer + `': ['faultBatteryTitle', 'faultBatteryText']`,
		`'` + FaultGroupAudioLost + `': ['faultGroupAudioTitle', 'faultGroupAudioText']`,
		`'` + FaultBoseNotStarted + `': ['faultBootTitle', 'faultBootText', 'faultBootTextPortable']`,
		// A Portable gets its own sentence where a code has one.
		`(fw[2] && av.batteryPowered === 'true' && T[fw[2]]) ? T[fw[2]] : T[fw[1]]`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("index.html misses %s", want)
		}
	}
	// The card is filled with textContent only: a code is never markup.
	if strings.Contains(page, "fCard.innerHTML") {
		t.Error("the fault card must not be filled with innerHTML")
	}

	start := strings.Index(page, "var I18NF = {")
	if start < 0 {
		t.Fatal("I18NF dictionary not found")
	}
	end := strings.Index(page[start:], "\n};")
	lang := regexp.MustCompile(`^  ([a-z]{2}|'zh-Hant'):\{`)
	dash := regexp.MustCompile(`[\x{2013}\x{2014}]| - `)
	seen := 0
	for _, line := range strings.Split(page[start:start+end], "\n") {
		m := lang.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		seen++
		for _, k := range []string{"faultBatteryTitle", "faultBatteryText", "faultGroupAudioTitle", "faultGroupAudioText",
			"faultBootTitle", "faultBootText", "faultBootTextPortable"} {
			v := regexp.MustCompile(k + `:"([^"]*)"`).FindStringSubmatch(line)
			if v == nil || v[1] == "" {
				t.Errorf("language %q: %s missing", m[1], k)
				continue
			}
			if dash.MatchString(v[1]) {
				t.Errorf("language %q: %s uses a dash as punctuation: %q", m[1], k, v[1])
			}
			if k == "faultBatteryText" && !strings.Contains(v[1], "Bluetooth") {
				t.Errorf("language %q: the battery text does not say to try Bluetooth: %q", m[1], v[1])
			}
			if k == "faultGroupAudioText" && !regexp.MustCompile(`(?i)mesh|メッシュ`).MatchString(v[1]) {
				t.Errorf("language %q: the group text does not name the mesh node or repeater: %q", m[1], v[1])
			}
			if k == "faultBootTextPortable" && !strings.Contains(v[1], "AUX") {
				t.Errorf("language %q: the Portable's text does not give its AUX restart: %q", m[1], v[1])
			}
			if k == "faultBootText" && strings.Contains(v[1], "AUX") {
				t.Errorf("language %q: the plug text gives the Portable's restart: %q", m[1], v[1])
			}
		}
	}
	if seen < 12 {
		t.Errorf("only %d languages in I18NF", seen)
	}
	if !strings.Contains(page, `faultBatteryText:"Der Akku antwortet nicht. Bei einer Portable heißt das meist, dass der Akku verbraucht ist, und der Lautsprecher kann dann stumm bleiben, obwohl das Display funktioniert. Probier Bluetooth von deinem Handy aus: Bleibt er auch dann stumm, muss der Akku ersetzt werden."`) {
		t.Error("the German text is missing or changed")
	}
	if !strings.Contains(page, `faultBootTitle:"Bose-Software ist nicht fertig gestartet",faultBootText:"Die eigene Software des Lautsprechers ist beim Starten hängen geblieben, deshalb spielt er nichts ab. Zieh den Stecker für eine Minute und steck ihn wieder ein.`) {
		t.Error("the German bose-not-started words are missing or changed")
	}
	if !strings.Contains(page, `faultGroupAudioTitle:"Dieser Lautsprecher verliert immer wieder den Ton der Gruppe",faultGroupAudioText:"Die Musik kommt vom Hauptlautsprecher der Gruppe über dein Netzwerk zu ihm, und dieser Weg reißt immer wieder ab. Das passiert oft, wenn der Weg zwischen den beiden Lautsprechern über einen Mesh-Knoten oder Repeater führt, auch wenn einer davon am Kabel hängt. Verbinde beide mit demselben Zugangspunkt, oder schließ den Mesh-Knoten oder Repeater per Kabel an deinen Router an."`) {
		t.Error("the German group-audio words are missing or changed")
	}
}
