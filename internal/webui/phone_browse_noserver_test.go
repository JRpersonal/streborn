package webui

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Three users on one day could not find their music server on the phone's
// Find tab: the "Browse the library" section only lists servers the desktop
// app has added to the speakers, and with none added it vanished without a
// word. An empty list now keeps the heading and says where that step is, in
// the desktop app's own words.

func TestPhoneBrowseNoServerHintInEveryLocale(t *testing.T) {
	bundles := strings.Count(indexHTML, "now:\"")
	if bundles == 0 {
		t.Fatal("could not find any locale bundle in indexHTML")
	}
	ms := regexp.MustCompile(`[,{]brNoServer:"([^"]*)"`).FindAllStringSubmatch(indexHTML, -1)
	if len(ms) != bundles {
		t.Errorf("brNoServer: %d locale bundles but %d keys", bundles, len(ms))
	}
	for _, m := range ms {
		if m[1] == "" || strings.ContainsAny(m[1], "–—") || strings.Contains(m[1], " - ") {
			t.Errorf("brNoServer: bad value %q", m[1])
		}
	}
	// The hint quotes the desktop app's Library tab and its "Add to speakers"
	// button exactly as nav.library and library.onSpeakersBtn spell them.
	for _, want := range []string{
		`brNoServer:"No music server added yet. In the STR app on your PC, open “Library”, pick your server and click “Add to speakers”."`,
		`brNoServer:"Noch kein Musikserver eingetragen. Öffne in der STR-App am PC die „Mediathek“, wähl deinen Server aus und klick auf „Zu Lautsprechern“."`,
	} {
		if !strings.Contains(indexHTML, want) {
			t.Errorf("the EN or DE bundle is missing %s", want)
		}
	}
	srv := strings.Index(indexHTML, `<div class="row" id="browseSrv"></div>`)
	hint := strings.Index(indexHTML, `<div class="msg" id="browseNoSrvMsg" hidden></div>`)
	if srv < 0 || hint < srv {
		t.Error("the no-server hint must be a muted .msg line right under the server buttons")
	}
}

func browseServersSource(t *testing.T) string {
	t.Helper()
	a := strings.Index(indexHTML, "async function loadBrowseServers(")
	b := strings.Index(indexHTML, "function usbStickName(")
	if a < 0 || b < a {
		t.Fatal("cannot find loadBrowseServers in index.html")
	}
	return indexHTML[a:b]
}

const browsePrelude = `
function el(id) {
  var kids = [], html = '';
  var e = { id: id, hidden: false, textContent: '', className: '', type: '', children: kids,
    appendChild: function(c) { kids.push(c); return c; },
    addEventListener: function() {} };
  Object.defineProperty(e, 'innerHTML', { get: function() { return html; },
    set: function(v) { html = v; kids.length = 0; } });
  return e;
}
var els = {};
var document = {
  getElementById: function(id) { return els[id] || (els[id] = el(id)); },
  createElement: function() { return el(''); }
};
['lblBrowseHead', 'browseNoSrvMsg', 'browseUsbMsg'].forEach(function(id) { document.getElementById(id).hidden = true; });
var T = { brHead: 'Browse the library', brNoServer: 'No music server added yet.', usbName: 'USB stick' };
var known = -1;
function setLibServersKnown(n) { known = n; }
function usbRefusalText(r) { return 'refused ' + r; }
var brStack = [];
function browseOpen() {}
var answer;
function api() { return Promise.resolve(answer); }
var fails = [];
function check(name, got, want) { if (String(got) !== String(want)) fails.push(name + ': got ' + got + ', want ' + want); }
`

const browseHarness = `
(async function() {
  var head = document.getElementById('lblBrowseHead'), box = document.getElementById('browseSrv');
  var hint = document.getElementById('browseNoSrvMsg');

  // 1. A failed read keeps today's behaviour: the whole section stays hidden.
  answer = null;
  await loadBrowseServers();
  check('failed: heading hidden', head.hidden, true);
  check('failed: hint hidden', hint.hidden, true);

  // 2. One server: its button, no hint.
  answer = [{ udn: 'uuid:a', name: 'NAS' }];
  await loadBrowseServers();
  check('server: heading shown', head.hidden, false);
  check('server: one button', box.children.length, 1);
  check('server: hint hidden', hint.hidden, true);

  // 3. None added: the heading stays, the old button goes, the hint says how.
  answer = [];
  await loadBrowseServers();
  check('none: heading shown', head.hidden, false);
  check('none: heading text', head.textContent, T.brHead);
  check('none: no buttons', box.children.length, 0);
  check('none: hint shown', hint.hidden, false);
  check('none: hint text', hint.textContent, T.brNoServer);
  check('none: nothing to search', known, 0);

  // 4. Adding one later takes the hint away again.
  answer = [{ udn: 'uuid:b', name: 'FRITZ!Box' }];
  await loadBrowseServers();
  check('added: hint hidden', hint.hidden, true);
  check('added: one button', box.children.length, 1);

  // 5. A failure after a known empty list hides the section, hint included.
  answer = [];
  await loadBrowseServers();
  answer = undefined;
  await loadBrowseServers();
  check('failed later: heading hidden', head.hidden, true);
  check('failed later: hint hidden', hint.hidden, true);

  if (fails.length) { console.log(fails.join('\n')); process.exit(1); }
  console.log('ok');
})().catch(function(e) { console.log(e && e.stack || e); process.exit(1); });
`

func TestPhoneBrowseNoServerBehaviour(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	f := filepath.Join(t.TempDir(), "browse.js")
	if err := os.WriteFile(f, []byte(browsePrelude+browseServersSource(t)+browseHarness), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, f).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "ok") {
		t.Fatalf("browse servers behaviour: %v\n%s", err, out)
	}
}
