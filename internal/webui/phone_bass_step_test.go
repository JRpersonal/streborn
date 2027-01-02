package webui

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// A SoundTouch 300 takes its bass in steps (-100 to 100). The page set the
// slider's range but not its step, so nearly every position in between was a
// level the speaker may refuse, and its owner found only the two ends working
// (support mail, 2027-01-02).

// bassHarness runs the page's own showBass and paintBassLabel in node.
const bassHarness = `
var els = {};
var document = { getElementById: function(id) {
  return els[id] = els[id] || { id: id, style: {}, attrs: {}, setAttribute: function(k, v) { this.attrs[k] = v; } };
} };
var T = { bass: 'Bass reduction', bassPlain: 'Bass' };
var fails = [];
function check(name, got, want) { if (String(got) !== String(want)) fails.push(name + ': got ' + got + ', want ' + want); }
showBass({ available: true, actual: 50, min: -100, max: 100, step: 25, default: 0 });
check('soundbar step', els.bass.step, 25);
check('soundbar min', els.bass.min, -100);
check('soundbar max', els.bass.max, 100);
check('soundbar value', els.bass.value, 50);
check('soundbar label', els.lblBass.textContent, 'Bass');
check('soundbar aria', els.bass.attrs['aria-label'], 'Bass');
showBass({ available: true, actual: -4, min: -9, max: 0, step: 0, default: 0 });
check('classic step', els.bass.step, 1);
check('classic label', els.lblBass.textContent, 'Bass reduction');
if (fails.length) { console.log(fails.join('\n')); process.exit(1); }
`

func TestPhoneBassSliderTakesTheSpeakersStep(t *testing.T) {
	a := strings.Index(indexHTML, "var bassTimer = null")
	b := strings.Index(indexHTML, "function onBass(")
	if a < 0 || b < a {
		t.Fatal("cannot find the bass code in index.html")
	}
	if !strings.Contains(indexHTML, "showBass(s.bass);") {
		t.Error("the settings read no longer goes through showBass")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	f := filepath.Join(t.TempDir(), "bass.js")
	if err := os.WriteFile(f, []byte(indexHTML[a:b]+bassHarness), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, f).CombinedOutput(); err != nil {
		t.Errorf("bass slider: %v\n%s", err, out)
	}
}

// Every locale carries the plain word for a speaker that can also add bass.
func TestPhoneBassPlainLabelInEveryLocale(t *testing.T) {
	with := len(regexp.MustCompile(`,bass:"[^"]+",bassPlain:"[^"]+"`).FindAllString(indexHTML, -1))
	if all := strings.Count(indexHTML, `,bass:"`); with != all || all < 21 {
		t.Errorf("%d of %d locales carry bassPlain", with, all)
	}
}
