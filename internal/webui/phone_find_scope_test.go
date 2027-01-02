package webui

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Discussion #1710: on the phone's Find page the station hits came at once
// and the music library's 15 to 20 s later, with nothing on screen in
// between, so people left before their music turned up. They also asked to
// search the stations or the library alone. The library section now says it
// is still searching while a music server is known, and the "Search in"
// picker moved under the search field and offers both, stations only and the
// music library only. Its album, artist and track choices are gone (#2632):
// the library search covers all three at once.

func TestPhoneFindScopePickerSitsUnderTheSearchField(t *testing.T) {
	srch := strings.Index(indexHTML, `id="btnSearch"`)
	row := strings.Index(indexHTML, `id="libFieldRow"`)
	results := strings.Index(indexHTML, `<div id="results"></div>`)
	if srch < 0 || row < 0 || results < 0 || srch >= row || row >= results {
		t.Fatalf("the Search in picker must sit between the search field and the station results (btnSearch %d, libFieldRow %d, results %d)", srch, row, results)
	}
	for _, v := range []string{"any", "stations", "lib"} {
		if !strings.Contains(indexHTML, `<option value="`+v+`">`) {
			t.Errorf("the Search in picker has no %q option", v)
		}
	}
	for _, v := range []string{"album", "artist", "title"} {
		if strings.Contains(indexHTML, `<option value="`+v+`">`) {
			t.Errorf("the Search in picker still offers %q (#2632)", v)
		}
	}
	// The old inline handler re-ran the library alone; the picker now re-runs
	// the whole search, so a stations-only choice can take the library away.
	if strings.Contains(indexHTML, "onchange=\"if (libLastQ)") {
		t.Error("the picker still carries the old library-only onchange handler")
	}
}

// Every new string exists in every locale bundle, and none carries a dash
// the house style rules out.
func TestPhoneFindScopeStringsInEveryLocale(t *testing.T) {
	bundles := strings.Count(indexHTML, "now:\"")
	if bundles == 0 {
		t.Fatal("could not find any locale bundle in indexHTML")
	}
	for _, key := range []string{
		"libSearching", "findAll", "findStations", "findLib", "libNone", "libNonePartial",
		"find", "findSum", "findSumOn", "noRes",
		"phAny", "phLib", "libPlayFrom", "libFail",
	} {
		ms := regexp.MustCompile(`[,{]`+key+`:"([^"]*)"`).FindAllStringSubmatch(indexHTML, -1)
		if len(ms) != bundles {
			t.Errorf("%s: %d locale bundles but %d keys", key, bundles, len(ms))
		}
		for _, m := range ms {
			if m[1] == "" || strings.ContainsAny(m[1], "–—") {
				t.Errorf("%s: bad value %q", key, m[1])
			}
		}
	}
	for _, want := range []string{
		`libSearching:"Searching your music library…"`,
		`libSearching:"Deine Musikbibliothek wird durchsucht…"`,
		`findStations:"Nur Sender"`,
		`findLib:"Nur Musikbibliothek"`,
		// The screen searches the music library too (#1587): sentence case,
		// short enough for a phone, and the no-match line in the desktop
		// app's words instead of "Try a shorter word".
		`find:"Find stations & music"`,
		`findSumOn:"Play stations or music on {{name}}."`,
		`noRes:"No station matches."`,
		`noRes:"Kein Sender passt."`,
		`libPlayFrom:"Play {title} from {server}"`,
	} {
		if !strings.Contains(indexHTML, want) {
			t.Errorf("the EN or DE bundle is missing %s", want)
		}
	}
}

// #2632: with "Music library: album" picked, Search seemed to do nothing.
// The agent had answered 8 hits from each of the tester's two servers, but
// the library section sat under the favourites, out of sight below the
// picker, and the station area above it stays empty on a library-only
// search. The library hits now come right after the station hits, before
// the favourites.
func TestPhoneFindLibraryHitsSitAboveTheFavourites(t *testing.T) {
	msg := strings.Index(indexHTML, `<div class="msg" id="searchMsg" role="status"></div>`)
	lib := strings.Index(indexHTML, `<div class="label sec" id="lblLibSec"`)
	libMsg := strings.Index(indexHTML, `<div class="msg" id="libMsg" hidden></div>`)
	fav := strings.Index(indexHTML, `<div class="fav-head" id="favHead"`)
	if msg < 0 || lib < 0 || libMsg < 0 || fav < 0 || msg >= lib || lib >= libMsg || libMsg >= fav {
		t.Fatalf("the library section must sit between the station results and the favourites (searchMsg %d, lblLibSec %d, libMsg %d, favHead %d)", msg, lib, libMsg, fav)
	}
	if strings.Contains(findSource(t), "if (!r) return; // agent too old") {
		t.Error("a library search without an answer ends without a word again")
	}
}

// findSource cuts the Find search out of the page: the radio search, the
// scope picker and the library search, up to the library play handler.
func findSource(t *testing.T) string {
	t.Helper()
	a := strings.Index(indexHTML, "var RB_MIRRORS = ")
	b := strings.Index(indexHTML, "async function playLibTrack(")
	if a < 0 || b < a {
		t.Fatal("cannot find the Find search in index.html")
	}
	return indexHTML[a:b]
}

// findPrelude is a fake page for that code: elements by id, a radio fetch
// that answers at once with no stations, and a library api whose answers the
// test hands out one by one.
const findPrelude = `
function el(id) {
  var kids = [], html = '';
  var e = { id: id, hidden: false, textContent: '', value: '', className: '', ls: {},
    children: kids,
    appendChild: function(c) { kids.push(c); return c; },
    replaceWith: function() {},
    attrs: {},
    setAttribute: function(k, v) { this.attrs[k] = String(v); },
    addEventListener: function(n, f) { (this.ls[n] = this.ls[n] || []).push(f); },
    fire: function(n) { (this.ls[n] || []).forEach(function(f) { f({}); }); } };
  Object.defineProperty(e, 'innerHTML', { get: function() { return html; },
    set: function(v) { html = v; kids.length = 0; } });
  return e;
}
var els = {};
var document = {
  getElementById: function(id) { return els[id] || (els[id] = el(id)); },
  createElement: function(tag) { return el(''); },
  querySelector: function() { return null; }
};
['lblLibSec', 'libMsg', 'searchMsg'].forEach(function(id) { document.getElementById(id).hidden = true; });
document.getElementById('libFieldRow').hidden = true;
document.getElementById('libField').value = 'any';
var store = { strFindScope: 'stations' };
var localStorage = {
  getItem: function(k) { return Object.prototype.hasOwnProperty.call(store, k) ? store[k] : null; },
  setItem: function(k, v) { store[k] = String(v); }
};
var T = { libSec: 'From your music library', libSearching: 'Searching your music library…',
  libNone: 'Nothing found', libNonePartial: 'Nothing found in the searched part', libSearched: 'Searched {name}', libOffline: 'off {name}', libPartial: 'partial',
  searching: 'Searching…', noRes: 'No stations', netFail: 'net', play: 'Play', saveKey: 'Save', favAdd: 'Add',
  libFail: 'No answer', libPlayFrom: 'Play {title} from {server}' };
function fmt(s, v) { return String(s).replace(/\{(\w+)\}/g, function(_, k) { return v[k]; }); }
function deezerLinkOf() { return null; }
function browseMarkRow() {}
var favStations = [];
function favKey(st) { return st.stationuuid || ''; }
var fetches = 0;
function fetch() { fetches++; return Promise.resolve({ ok: true, json: function() { return Promise.resolve([]); } }); }
var apiCalls = [];
function api(url) { return new Promise(function(res) { apiCalls.push({ url: url, answer: res }); }); }
function tick() { return new Promise(function(r) { setTimeout(r, 0); }); }
var fails = [];
function check(name, got, want) { if (String(got) !== String(want)) fails.push(name + ': got ' + got + ', want ' + want); }
`

const findHarness = `
(async function() {
  var head = document.getElementById('lblLibSec'), msg = document.getElementById('libMsg');
  var box = document.getElementById('libResults'), row = document.getElementById('libFieldRow');
  var sel = document.getElementById('libField'), q = document.getElementById('q');
  function reset() { fetches = 0; apiCalls = []; }

  // 0. The kept choice comes back on load, but counts only once the picker shows.
  check('kept choice restored', sel.value, 'stations');
  check('hidden picker searches both', findScope(), 'any');

  // 1. No music server known: both searches run, the library says nothing
  // until it answers, and nothing after it either (#2632).
  reset(); q.value = 'jazz';
  await searchStations();
  check('no server: radio searched', fetches, 1);
  check('no server: library searched', apiCalls.length, 1);
  check('no server: heading hidden while searching', head.hidden, true);
  check('no server: no searching line', msg.hidden, true);
  apiCalls[0].answer({ registered: 0, results: [] });
  await tick();
  check('no server: no note after the answer', msg.hidden, true);
  check('no server: no library heading', head.hidden, true);
  check('no server: picker stays hidden', row.hidden, true);

  // 2. A server is known: the picker shows, the section is there at once
  // with the searching line, and the hits replace it.
  setLibServersKnown(2);
  check('server known: picker shows', row.hidden, false);
  sel.value = 'any'; reset();
  var run = searchStations();
  check('searching: heading shown', head.hidden, false);
  check('searching: heading text', head.textContent, T.libSec);
  check('searching: line shown', msg.hidden, false);
  check('searching: line text', msg.textContent, T.libSearching);
  await run;
  check('searching: radio searched too', fetches, 1);
  check('searching: whole library', apiCalls[0].url.indexOf('&field=any') > 0, true);
  check('searching: line survives the radio answer', msg.textContent, T.libSearching);
  apiCalls[0].answer({ registered: 2, results: [{ title: 'Song', url: 'http://192.0.2.1/a.flac' }] });
  await tick();
  check('hits: line gone', msg.hidden, true);
  check('hits: one row', box.children.length, 1);
  check('hits: heading kept', head.hidden, false);

  // 3. A miss replaces the searching line with the existing nothing-found note.
  reset(); await searchStations();
  check('miss: searching line', msg.textContent, T.libSearching);
  apiCalls[0].answer({ registered: 2, results: [] });
  await tick();
  check('miss: nothing-found note', msg.textContent, T.libNone);
  check('miss: note shown', msg.hidden, false);

  // 3b. The servers searched are named, with one of them away too (#2632).
  reset(); await searchStations();
  apiCalls[0].answer({ registered: 2, results: [], searched: ['A', 'B'] });
  await tick();
  check('miss: names the servers', msg.textContent, 'Nothing found Searched A, B');
  reset(); await searchStations();
  apiCalls[0].answer({ registered: 2, results: [], searched: ['A'], offline: ['B'] });
  await tick();
  check('one away: the other had no match', msg.textContent, 'Nothing found Searched A off B');
  reset(); await searchStations();
  apiCalls[0].answer({ registered: 1, results: [], offline: ['B'] });
  await tick();
  check('all away: no miss claimed', msg.textContent, 'off B');

  // 3c. One station listed twice by the directory is one row; another
  // server, quality or name stays its own row.
  var twin = function(id, url, rate, name) { return { stationuuid: id, name: name || 'Radio M', country: 'Poland', codec: 'AAC+', bitrate: rate || 104, url: url }; };
  var one = twin('a', 'http://192.0.2.7:7780/');
  check('twins fold', rbMerge([], [one, twin('b', 'http://192.0.2.7:7780/stream')]).length, 1);
  check('other quality stays', rbMerge([], [one, twin('b', 'http://192.0.2.7:7780/hi', 320)]).length, 2);
  check('other server stays', rbMerge([], [one, twin('b', 'http://192.0.2.8:7780/')]).length, 2);
  check('other name stays', rbMerge([], [one, twin('b', 'http://192.0.2.7:7780/2', 104, 'Radio N')]).length, 2);

  // 4. Stations only: no library search, the section goes away.
  sel.value = 'stations'; reset();
  await searchStations();
  check('stations only: radio searched', fetches, 1);
  check('stations only: library not searched', apiCalls.length, 0);
  check('stations only: heading hidden', head.hidden, true);
  check('stations only: line hidden', msg.hidden, true);

  // 5. Music library only: no radio search, and the library is asked for
  // album, artist and track together (#2632).
  sel.value = 'lib'; reset();
  await searchStations();
  check('library only: radio not searched', fetches, 0);
  check('library only: whole library', apiCalls.length === 1 && apiCalls[0].url.indexOf('&field=any') > 0, true);
  check('library only: no station line', document.getElementById('searchMsg').textContent, '');
  // An empty answer from a search that covered only part of a big library
  // says nothing was found there, not "this list may not be complete".
  apiCalls[0].answer({ registered: 2, results: [], partial: true });
  await tick();
  check('partial miss: says nothing found', msg.textContent, T.libNonePartial);
  reset(); await searchStations();
  apiCalls[0].answer({ registered: 2, results: [{ title: 'Song', url: 'http://192.0.2.1/a.flac' }], partial: true });
  await tick();
  check('partial hits: list may not be complete', msg.textContent, T.libPartial);

  // 6. Changing the picker keeps the choice and runs the typed search again.
  sel.value = 'stations'; reset();
  sel.fire('change');
  await tick();
  check('change: kept', store.strFindScope, 'stations');
  check('change: search ran again', fetches, 1);

  // 7. A library answer still on its way when the user picks stations only
  // is dropped, not painted.
  sel.value = 'any'; reset();
  await searchStations();
  var late = apiCalls[0];
  sel.value = 'stations';
  await searchStations();
  late.answer({ registered: 2, results: [{ title: 'Late', url: 'http://192.0.2.1/b.flac' }] });
  await tick();
  check('late answer: no rows', box.children.length, 0);
  check('late answer: heading hidden', head.hidden, true);

  // 8. No answer at all ends in a line that says so, not in nothing: a
  // library-only search otherwise looked as if Search did nothing (#2632).
  sel.value = 'lib'; reset();
  await searchStations();
  apiCalls[0].answer(null);
  await tick();
  check('no answer: heading shown', head.hidden, false);
  check('no answer: line shown', msg.hidden, false);
  check('no answer: line text', msg.textContent, T.libFail);
  check('no answer: no rows', box.children.length, 0);

  // 9. The album search of #2632: two servers that see the same folder
  // answer the same tracks. Every row is painted, and each Play button names
  // the server its row shows (#1587), so the two copies sound different.
  sel.value = 'lib'; reset(); q.value = 'Power Windows';
  await searchStations();
  check('album: library asked for everything', apiCalls[0].url.indexOf('&field=any') > 0, true);
  apiCalls[0].answer({ registered: 2, results: [
    { title: 'Big Money', album: 'Power Windows', server: 'Cedar', url: 'http://192.0.2.1/1.flac' },
    { title: 'Big Money', album: 'Power Windows', server: 'Birch', url: 'http://192.0.2.2/1.flac' }] });
  await tick();
  check('album: rows', box.children.length, 2);
  check('album: no note', msg.hidden, true);
  var btn0 = box.children[0].children[1].children[0], btn1 = box.children[1].children[1].children[0];
  check('album: play names the first server', btn0.attrs['aria-label'], 'Play Big Money from Cedar');
  check('album: play names the second server', btn1.attrs['aria-label'], 'Play Big Money from Birch');

  // 10. A "no station matches" line goes as soon as the words change (#2632),
  // and so does a library note that has no rows to explain; the rows stay.
  sel.value = 'stations'; reset(); q.value = 'xzx';
  await searchStations();
  var sm = document.getElementById('searchMsg');
  check('edit: no-match line shown', sm.textContent, T.noRes);
  q.value = 'xz'; q.fire('input');
  check('edit: no-match line gone', sm.textContent, '');
  sel.value = 'lib'; reset(); q.value = 'nothing';
  await searchStations();
  apiCalls[0].answer({ registered: 2, results: [] });
  await tick();
  check('edit: library note shown', msg.textContent, T.libNone);
  q.value = 'nothin'; q.fire('input');
  check('edit: library note gone', msg.hidden, true);
  check('edit: empty library heading gone', head.hidden, true);
  // While a search runs, its searching line stays under the new words.
  sel.value = 'stations'; reset();
  sm.textContent = T.searching;
  q.value = 'abc'; q.fire('input');
  check('edit: searching line kept', sm.textContent, T.searching);

  // 11. Emptying the box (the clear button too) takes the last answer away,
  // as the desktop app does (#1587), and drops a library answer on its way.
  sel.value = 'any'; reset(); q.value = 'Power Windows';
  await searchStations();
  var pending = apiCalls[0];
  q.value = ''; q.fire('input');
  check('clear: station rows gone', document.getElementById('results').innerHTML, '');
  check('clear: no line', sm.textContent, '');
  check('clear: library heading gone', head.hidden, true);
  pending.answer({ registered: 2, results: [{ title: 'Late', url: 'http://192.0.2.1/c.flac' }] });
  await tick();
  check('clear: late library answer dropped', box.children.length, 0);

  if (fails.length) { console.log(fails.join('\n')); process.exit(1); }
  console.log('ok');
})().catch(function(e) { console.log(e && e.stack || e); process.exit(1); });
`

// A phone that kept one of the retired album, artist or track choices
// searches the whole music library (#2632).
func TestPhoneFindScopeRetiredChoiceBecomesLibrary(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	prelude := strings.Replace(findPrelude, "var store = { strFindScope: 'stations' };", "var store = { strFindScope: 'artist' };", 1)
	if prelude == findPrelude {
		t.Fatal("could not set the kept choice in the prelude")
	}
	harness := `
var sel = document.getElementById('libField');
check('retired choice: picker on the library', sel.value, 'lib');
check('retired choice: stored as the library', store.strFindScope, 'lib');
if (fails.length) { console.log(fails.join('\n')); process.exit(1); }
console.log('ok');
`
	f := filepath.Join(t.TempDir(), "find.js")
	if err := os.WriteFile(f, []byte(prelude+findSource(t)+harness), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, f).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "ok") {
		t.Fatalf("retired choice: %v\n%s", err, out)
	}
}

func TestPhoneFindScopeBehaviour(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	f := filepath.Join(t.TempDir(), "find.js")
	if err := os.WriteFile(f, []byte(findPrelude+findSource(t)+findHarness), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, f).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "ok") {
		t.Fatalf("Find search behaviour: %v\n%s", err, out)
	}
}
