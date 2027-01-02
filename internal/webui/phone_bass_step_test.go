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

// Writes, through the page's own onBass and slider guard. Timers and answers
// are run by hand.
var puts = [], answers = [], timers = [];
function setTimeout(f) { timers.push(f); return timers.length; }
function clearTimeout(id) { timers[id - 1] = null; }
function runTimers() { var l = timers.slice(); l.forEach(function(f, i) { if (f) { timers[i] = null; f(); } }); }
function api(path, method, body) {
  puts.push(body.value);
  return new Promise(function(done) { answers.push(done); });
}
async function answer(r) { answers.shift()(r); for (var i = 0; i < 5; i++) await null; }
var ls = {};
els.bass.addEventListener = function(n, f) { (ls[n] = ls[n] || []).push(f); };
function fire(n, e) { (ls[n] || []).forEach(function(f) { f(e || {}); }); }
scrollSafeSlider(els.bass, function(v) { onBass(v); }, null, { anyTap: true });
function touch(v) { // the browser moves the value, then reports it
  fire('pointerdown', { pointerType: 'touch', clientX: 100, clientY: 100 });
  els.bass.value = String(v); onBass(els.bass.value);
}
function tap(v) { touch(v); fire('pointerup'); }
function start(bass) {
  puts = []; answers = []; timers = [];
  bassTimer = null;
  showBass(Object.assign({ available: true, default: 0 }, bass));
}
var bar = { actual: 0, min: -100, max: 100, step: 25 }, classic = { actual: 0, min: -9, max: 0, step: 0 };
(async function() {
  // refused: back to the speaker's level, and the same level goes out again
  start(bar); tap(50); runTimers(); await answer(null);
  check('refused: slider back', els.bass.value, 0);
  check('refused: number back', els.bassval.textContent, 0);
  tap(50); runTimers();
  check('refused: same level sent again', puts, '50,50');
  await answer({ value: 50 });
  check('taken: slider', els.bass.value, 50);
  tap(50); runTimers();
  check('taken: not sent twice', puts, '50,50');

  // rounded by the agent
  start(bar); tap(60); runTimers(); await answer({ value: 50 });
  check('rounded: slider', els.bass.value, 50);

  // an answer while the finger is down leaves the finger's level alone
  for (var c of [{ name: 'classic', bass: classic, a: -3, b: -6 }, { name: 'soundbar', bass: bar, a: 50, b: 75 }]) {
    for (var ok of [true, false]) {
      var n = c.name + (ok ? ' taken' : ' refused') + ' under the finger: ';
      start(c.bass); tap(c.a); runTimers(); touch(c.b);
      await answer(ok ? { value: c.a } : null);
      check(n + 'slider', els.bass.value, c.b);
      fire('pointerup'); runTimers();
      check(n + 'both sent', puts, c.a + ',' + c.b);
      await answer({ value: c.b });
      check(n + 'end', els.bass.value, c.b);
    }
  }

  // refused under the finger, and the touch turns out to be a scroll
  start(bar); tap(50); runTimers(); touch(75); await answer(null); fire('pointercancel');
  check('scroll after a refusal: slider', els.bass.value, 0);

  // 50 in flight, on to 75 and back to 50 before the next send. Refused before
  // that send: 50 goes out again and its own answer decides.
  start(bar); tap(50); runTimers(); tap(75); tap(50); await answer(null);
  check('back to 50, refused early: still waiting', els.bass.value, 50);
  runTimers();
  check('back to 50, refused early: sent again', puts, '50,50');
  await answer({ value: 50 });
  check('back to 50, refused early: taken', els.bass.value, 50);
  // Refused after it: the slider goes back.
  start(bar); tap(50); runTimers(); tap(75); tap(50); runTimers(); await answer(null);
  check('back to 50, refused late: slider', els.bass.value, 0);
  check('back to 50, refused late: number', els.bassval.textContent, 0);
  if (fails.length) { console.log(fails.join('\n')); process.exit(1); }
  console.log('done');
})();
`

func TestPhoneBassSliderTakesTheSpeakersStep(t *testing.T) {
	a := strings.Index(indexHTML, "var bassTimer = null")
	b := strings.Index(indexHTML, "// Tap a cut-off title to read all of it")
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
	if err := os.WriteFile(f, []byte(guardSource(t)+indexHTML[a:b]+bassHarness), 0o600); err != nil {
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
