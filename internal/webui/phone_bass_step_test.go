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

// Writes: a refused one puts the slider back and may be sent again; one that
// the agent rounded shows the rounded level; an answer to an older change
// leaves the newer one alone.
var puts = [], answers = [];
function api(path, method, body) {
  puts.push(body.value);
  return new Promise(function(done) { answers.push(done); });
}
function settle() { return new Promise(function(r) { setTimeout(r, 0); }); }
(async function() {
  showBass({ available: true, actual: 0, min: -100, max: 100, step: 25, default: 0 });
  els.bass.value = 50; bassSeq++; sendBass(50);
  answers.shift()(null); await settle();
  check('refused: slider back', els.bass.value, 0);
  check('refused: number back', els.bassval.textContent, 0);
  bassSeq++; sendBass(50);
  check('refused: same level sent again', puts.join(','), '50,50');
  answers.shift()({ value: 50 }); await settle();
  check('taken: slider', els.bass.value, 50);
  sendBass(50);
  check('taken: not sent twice', puts.length, 2);
  bassSeq++; sendBass(60);
  answers.shift()({ value: 50 }); await settle();
  check('rounded: slider', els.bass.value, 50);
  bassSeq++; sendBass(75);
  bassSeq++; els.bass.value = 100; // moved on before the answer
  answers.shift()(null); await settle();
  check('older refusal: newer position stays', els.bass.value, 100);
  sendBass(75);
  check('older refusal: level may be sent again', puts.length, 5);
  if (fails.length) { console.log(fails.join('\n')); process.exit(1); }
  console.log('done');
})();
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
	if out, err := exec.Command(node, f).CombinedOutput(); err != nil || !strings.Contains(string(out), "done") {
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
