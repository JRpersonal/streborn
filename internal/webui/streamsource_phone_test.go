package webui

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The Find tab's stream source fold (docs/STREAM-SOURCE.md): a SiriusXM server
// in the home network, like the fold in the desktop radio search. It is a
// collapsible <details> menu whose server address can be set right in it and
// kept in the speaker's own storage under the desktop app's key. The phone
// reads the list and playback address through the speaker
// (/api/streamsource/stations and .../playback), so the same page works on a
// SoundTouch agent and on a Pi speaker.

func TestPhoneFindStreamSourceFold(t *testing.T) {
	pb := strings.Index(indexHTML, `id="panelBrowse"`)
	fold := strings.Index(indexHTML, `<details class="ssfold" id="streamSourceDetails">`)
	summary := strings.Index(indexHTML, `<summary id="streamSourceSummary">SiriusXM (server in your network)</summary>`)
	fav := strings.Index(indexHTML, `id="favCard"`)
	if pb < 0 || fold < 0 || summary < 0 || fav < 0 || pb >= fold || fold >= summary || summary >= fav {
		t.Fatalf("the stream source fold must sit in the Find tab above the favourites card (panelBrowse %d, details %d, summary %d, favCard %d)", pb, fold, summary, fav)
	}
	for _, want := range []string{
		`id="streamSourceURL"`,
		`id="streamSourceSave"`,
		`id="streamSourceForget"`,
		`id="streamSourceHelp"`,
		`id="streamSourceMsg"`,
		`id="streamSourceList"`,
		`placeholder="http://192.0.2.10:8765"`,
		`var SXM_KEY = 'str.streamSourceBaseURL';`,
		`details.addEventListener('toggle', sxmOpened);`,
		`'/api/streamsource/stations?url=' + encodeURIComponent(`,
		`'/api/streamsource/playback?url=' + encodeURIComponent(`,
		`set('streamSourceSummary', T.sxmTitle);`,
		`set('streamSourceSave', T.sxmSave); set('streamSourceForget', T.sxmRemove);`,
	} {
		if !strings.Contains(indexHTML, want) {
			t.Errorf("the stream source fold is missing %q", want)
		}
	}
	// The settings use the same key the desktop app keeps its server address
	// under, so an address saved in the desktop app keeps its name.
	if strings.Count(indexHTML, `'str.streamSourceBaseURL'`) != 1 {
		t.Error("the stream source key must be named exactly once")
	}
	// The old saved-songs dictionary key ssTitle must not be reused for the
	// stream source fold.
	if strings.Contains(indexHTML, "streamSourceSummary', T.ssTitle") {
		t.Error("the stream source fold reuses the saved songs title key")
	}
}

func TestPhoneFindStreamSourceStringsInEveryLocale(t *testing.T) {
	bundles := strings.Count(indexHTML, `now:"`)
	if bundles == 0 {
		t.Fatal("could not find any locale bundle in indexHTML")
	}
	for _, key := range []string{
		"sxmTitle", "sxmLabel", "sxmHelp", "sxmSave", "sxmRemove", "sxmChecking",
		"sxmBad", "sxmFailed", "sxmLoading", "sxmEmpty", "sxmRetry",
	} {
		ms := regexp.MustCompile(`[,{]`+key+`:"((?:[^"\\]|\\.)*)"`).FindAllStringSubmatch(indexHTML, -1)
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
		`sxmTitle:"SiriusXM (server in your network)"`,
		`sxmTitle:"SiriusXM (Server in deinem Netzwerk)"`,
		`sxmLabel:"Stream server address"`,
		`sxmSave:"Save and check"`,
		`sxmRemove:"Remove"`,
		`sxmFailed:"The stream server at {url} did not answer. Check that it is running and that the address is right."`,
		`sxmFailed:"Der Streamserver unter {url} antwortet nicht. Prüfe, ob er läuft und ob die Adresse stimmt."`,
		`sxmLoading:"Loading stations…"`,
		`sxmEmpty:"The server lists no stations."`,
	} {
		if !strings.Contains(indexHTML, want) {
			t.Errorf("the EN or DE bundle is missing %s", want)
		}
	}
}

// streamSourceScript cuts the stream source code out of the page, from the
// storage key to the library favourite helpers that follow it.
func streamSourceScript(t *testing.T) string {
	t.Helper()
	a := strings.Index(indexHTML, "var SXM_KEY = 'str.streamSourceBaseURL';")
	b := strings.Index(indexHTML, "// isLibraryFav reports whether a favourite is a music-library item starred")
	if a < 0 || b < a {
		t.Fatal("cannot find the stream source code in index.html")
	}
	return indexHTML[a:b]
}

const streamSourcePrelude = `
function el(id) {
  var kids = [], html = '', ls = {};
  var e = { id: id, hidden: false, disabled: false, open: false, textContent: '', value: '', title: '', className: '',
    type: '', children: kids, attrs: {},
    appendChild: function(c) { kids.push(c); return c; },
    replaceWith: function() {},
    setAttribute: function(k, v) { this.attrs[k] = String(v); },
    addEventListener: function(n, f) { (ls[n] = ls[n] || []).push(f); },
    fire: function(n, ev) { (ls[n] || []).forEach(function(f) { f(ev || { key: '', preventDefault: function() {} }); }); },
    querySelector: function() { return null; } };
  Object.defineProperty(e, 'innerHTML', { get: function() { return html; },
    set: function(v) { html = v; kids.length = 0; } });
  return e;
}
var els = {};
var document = {
  activeElement: null,
  getElementById: function(id) { return els[id] || (els[id] = el(id)); },
  createElement: function() { return el(''); },
  querySelector: function() { return null; }
};
var store = {};
var localStorage = {
  getItem: function(k) { return Object.prototype.hasOwnProperty.call(store, k) ? store[k] : null; },
  setItem: function(k, v) { store[k] = String(v); },
  removeItem: function(k) { delete store[k]; }
};
var T = { play: 'Play', cantStart: 'Could not start', starting: 'Starting', pleaseWait: 'please wait',
  sxmTitle: 'SiriusXM (server in your network)', sxmLabel: 'Stream server address', sxmHelp: 'help',
  sxmSave: 'Save and check', sxmRemove: 'Remove', sxmChecking: 'Checking the server…',
  sxmBad: 'Enter the full address of a stream server in your home network, starting with http:// or https://.',
  sxmFailed: 'The stream server at {url} did not answer. Check that it is running and that the address is right.',
  sxmLoading: 'Loading stations…', sxmEmpty: 'The server lists no stations.', sxmRetry: 'Retry' };
function fmt(s, v) { return String(s).replace(/\{\{?(\w+)\}?\}/g, function(_, k) { return v[k] != null ? String(v[k]) : ''; }); }
function press() {}
function setPlayIcon(b) { b.className += ' play-ic'; b.title = T.play; }
function stationBtns(row) { var g = document.createElement('span'); g.className = 'sbtns'; row.appendChild(g); return g; }
function findFail() { return T.cantStart; }
function playRefusal() { return ''; }
var tabs = [], postPlays = [], nowTexts = [], refreshes = 0;
function showTab(n) { tabs.push(n); }
function setNow(a, b) { nowTexts.push(a + '|' + b); }
function refreshStatus() { refreshes++; }
function setTimeout() {}
var apiCalls = [];
function apiDetail(url, method, body, ms) {
  return new Promise(function(res) { apiCalls.push({ url: url, method: method, body: body, ms: ms, answer: res }); });
}
function postPlay(path, body) {
  postPlays.push({ path: path, body: body });
  return Promise.resolve({ ok: true, handled: false, status: 200, data: null });
}
async function tick() { for (var i = 0; i < 6; i++) await Promise.resolve(); }
var fails = [];
function check(name, got, want) { if (String(got) !== String(want)) fails.push(name + ': got ' + got + ', want ' + want); }
`

const streamSourceHarness = `
(async function() {
  var details = document.getElementById('streamSourceDetails');
  var input = document.getElementById('streamSourceURL');
  var save = document.getElementById('streamSourceSave');
  var forget = document.getElementById('streamSourceForget');
  var msg = document.getElementById('streamSourceMsg');
  var list = document.getElementById('streamSourceList');
  var url = 'http://192.0.2.10:8765';

  // 0. A fresh page: no server saved, nothing read, the fold is closed.
  check('start: input empty', input.value, '');
  check('start: remove hidden', forget.hidden, true);
  check('start: no list', list.children.length, 0);
  check('start: no calls', apiCalls.length, 0);

  // 1. Opening the fold with no server saved shows the address field and
  //    reads nothing.
  details.open = true; details.fire('toggle');
  await tick();
  check('open without server: no calls', apiCalls.length, 0);
  check('open without server: no list', list.children.length, 0);

  // 2. A wrong address is refused in the phone's language, before any call.
  input.value = 'example.com'; save.fire('click'); await tick();
  check('bad address: message', msg.textContent, T.sxmBad);
  check('bad address: marked bad', msg.className.indexOf('bad') >= 0, true);
  check('bad address: nothing saved', localStorage.getItem('str.streamSourceBaseURL'), null);
  check('bad address: no call', apiCalls.length, 0);

  // 3. A server that does not answer is not saved, like the desktop app's
  //    Save and check.
  input.value = url; save.fire('click'); await tick();
  check('checking: line shown', msg.textContent, T.sxmChecking);
  check('checking: stations asked', apiCalls.length === 1 && apiCalls[0].url === '/api/streamsource/stations?url=' + encodeURIComponent(url), true);
  check('checking: address not saved yet', localStorage.getItem('str.streamSourceBaseURL'), null);
  apiCalls.shift().answer({ ok: false, status: 502, data: { error: 'no answer' } });
  await tick();
  check('failed check: message', msg.textContent, fmt(T.sxmFailed, { url: url }));
  check('failed check: nothing saved', localStorage.getItem('str.streamSourceBaseURL'), null);
  check('failed check: no list', list.children.length, 0);

  // 4. A server that answers is saved and its stations listed at once.
  save.fire('click'); await tick();
  apiCalls.shift().answer({ ok: true, status: 200, data: { stations: [
    { id: 'octane', name: 'Octane', stream_type: 'audio' },
    { id: 'show', name: 'Live Show', stream_type: 'json' }] } });
  await tick();
  check('saved: stored', localStorage.getItem('str.streamSourceBaseURL'), url);
  check('saved: remove shown', forget.hidden, false);
  check('saved: no message', msg.textContent, '');
  check('saved: two rows', list.children.length, 2);
  var row0 = list.children[0], row1 = list.children[1];
  check('saved: first name', row0.children[0].textContent, 'Octane');
  var play0 = row0.children[1].children[0];
  check('saved: play label', play0.attrs['aria-label'], 'Play: Octane');

  // 5. Playing a direct-audio station asks for its address (no type guess)
  //    and starts it through /api/play.
  play0.fire('click'); await tick();
  check('play audio: playback asked', apiCalls.length === 1
    && apiCalls[0].url === '/api/streamsource/playback?url=' + encodeURIComponent(url) + '&id=octane&type=audio', true);
  apiCalls.shift().answer({ ok: true, status: 200, data: { streamURL: url + '/api/stations/octane/stream', title: 'Octane' } });
  await tick();
  check('play audio: started on the speaker', postPlays.length === 1 && postPlays[0].path === '/api/play'
    && postPlays[0].body.url === url + '/api/stations/octane/stream' && postPlays[0].body.title === 'Octane', true);
  check('play audio: Play tab shown', tabs[tabs.length - 1], 'Play');

  // 6. A json station resolves to its metadata's audio URL and title.
  var play1 = row1.children[1].children[0];
  play1.fire('click'); await tick();
  check('play json: type sent', apiCalls.length === 1
    && apiCalls[0].url === '/api/streamsource/playback?url=' + encodeURIComponent(url) + '&id=show&type=json', true);
  apiCalls.shift().answer({ ok: true, status: 200, data: { streamURL: 'https://radio.example/live', title: 'Live Show' } });
  await tick();
  check('play json: started on the speaker', postPlays.length === 2
    && postPlays[1].body.url === 'https://radio.example/live' && postPlays[1].body.title === 'Live Show', true);

  // 7. Closing and opening the fold again keeps the list, without a new read.
  details.open = false; details.fire('toggle');
  details.open = true; details.fire('toggle');
  await tick();
  check('reopen: no new read', apiCalls.length, 0);
  check('reopen: rows kept', list.children.length, 2);

  // 8. Remove forgets the server, its list and the field.
  forget.fire('click'); await tick();
  check('removed: storage cleared', localStorage.getItem('str.streamSourceBaseURL'), null);
  check('removed: input cleared', input.value, '');
  check('removed: remove hidden', forget.hidden, true);
  check('removed: list gone', list.children.length, 0);

  // 9. A saved server is read when the fold opens; a failed read can be
  //    retried with the button under the message.
  localStorage.setItem('str.streamSourceBaseURL', url);
  sxmState.loadedFor = ''; sxmState.stations = []; sxmState.error = ''; sxmState.loading = false;
  details.open = false; details.fire('toggle');
  sxmSyncSetup();
  check('saved page: field filled', input.value, url);
  check('saved page: remove shown', forget.hidden, false);
  details.open = true; details.fire('toggle');
  await tick();
  check('open saved: read', apiCalls.length === 1
    && apiCalls[0].url === '/api/streamsource/stations?url=' + encodeURIComponent(url), true);
  apiCalls.shift().answer({ ok: false, status: 0, data: null });
  await tick();
  		check('open failed: error line', list.children.length === 2
	  && list.children[0].textContent === fmt(T.sxmFailed, { url: url }), true);
	check('open failed: retry button', list.children[1].textContent, T.sxmRetry);
	list.children[1].fire('click'); await tick();
	check('retry: read again', apiCalls.length === 1
	  && apiCalls[0].url === '/api/streamsource/stations?url=' + encodeURIComponent(url), true);
	apiCalls.shift().answer({ ok: true, status: 200, data: { stations: [{ id: 'one', name: 'One' }] } });
	await tick();
	check('retry: station listed', list.children.length === 1 && list.children[0].children[0].textContent === 'One', true);
	check('retry: error line gone', msg.textContent, '');

  // 10. A station list with no stations says so in words.
  localStorage.setItem('str.streamSourceBaseURL', url);
  sxmState.loadedFor = ''; sxmState.error = ''; sxmState.loading = false;
  sxmOpened(); await tick();
  apiCalls.shift().answer({ ok: true, status: 200, data: { stations: [] } });
  await tick();
  check('empty server: line', list.children.length === 1 && list.children[0].textContent === T.sxmEmpty, true);

  if (fails.length) { console.log(fails.join('\n')); process.exit(1); }
  console.log('ok');
})().catch(function(e) { console.log(e && e.stack || e); process.exit(1); });
`

func TestPhoneFindStreamSourceBehaviour(t *testing.T) {
	runner, err := exec.LookPath("node")
	if err != nil {
		runner, err = exec.LookPath("bun")
	}
	if err != nil {
		t.Skip("node not installed")
	}
	f := filepath.Join(t.TempDir(), "streamsource.js")
	script := streamSourcePrelude + streamSourceScript(t) + streamSourceHarness
	if err := os.WriteFile(f, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(runner, f).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "ok") {
		t.Fatalf("stream source behaviour: %v\n%s", err, out)
	}
}
