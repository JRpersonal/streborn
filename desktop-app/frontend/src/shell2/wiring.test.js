// How the UI 2.0 preview shell hooks into the app, pinned by source text
// (main.js needs a DOM and the Wails runtime, so it cannot be imported here).
import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { fileSource, srcOf, srcContaining, sourceFiles } from '../test/source.js';

const mount = fileSource('shell2/mount.js');
const main = fileSource('main.js');
const group = fileSource('views/music/group.js');
const markup = fileSource('shell2/markup.js');
const shellCss = readFileSync(new URL('./shell2.css', import.meta.url), 'utf8');

describe('UI 2.0 shell mount', () => {
  it('moves the existing nodes and writes no markup into the views', () => {
    expect(mount).toContain('parent.appendChild(node)');
    expect(mount).toContain('insertBefore(node, next)');
    // innerHTML only ever lands in the shell's own containers.
    for (const m of mount.matchAll(/(\w+)\.innerHTML\s*=/g)) {
      expect(['holder', 'lists'], m[0]).toContain(m[1]);
    }
    expect(mount).not.toMatch(/cloneNode/);
  });

  it('keeps an undo log and replays it backwards on a failure', () => {
    expect(mount).toContain('const log = []');
    expect(mount).toMatch(/for \(let i = log\.length - 1; i >= 0; i--\)/);
  });

  it('adds no shell id to the views or the skeleton', () => {
    expect(srcOf('musicViewMarkup')).not.toMatch(/ui2/);
    const skeleton = srcContaining("document.querySelector('#app').innerHTML");
    expect(skeleton).not.toMatch(/id="ui2/);
  });

  it('is built only with the preview on, right after the Music view', () => {
    const at = main.indexOf('mountMusicView();\n');
    const guard = main.indexOf('if (getUi2Preview()) safeMountShell2();');
    expect(at).toBeGreaterThan(0);
    expect(guard).toBeGreaterThan(at);
    expect(main.slice(at, guard)).not.toMatch(/\n[a-zA-Z]/);
    expect(srcOf('applyBoxList')).toContain('if (getUi2Preview() && !shell2Mounted()) safeMountShell2();');
  });
});

describe('UI 2.0 hooks in the app', () => {
  it('follows the open view, the nav dots, the badges and the selection', () => {
    expect(srcOf('switchView')).toContain('syncShellNav(view)');
    expect(srcOf('renderNavDots')).toContain("'.tab-btn, .ui2-nav-item'");
    expect(srcOf('updateSettingsTabBadge')).toContain('mirrorShellBadges({ settingsUpdates: n })');
    expect(srcOf('updateMultiroomTabBadge')).toContain('mirrorShellBadges({ groups:');
    const vis = srcOf('updateBoxUiVisibility');
    expect(vis).toContain('syncShellPlayer(hasBox)');
    expect(vis).toContain('renderShellSpeakers()');
  });

  it('chooses a speaker through pickBox from the picker and the sidebar', () => {
    const pick = srcOf('pickBox');
    // switchView is injected into views/boxpicker.js, hence deps.
    expect(pick).toContain("state.setupTarget = { kind: 'stock', box }; deps.switchView('setup');");
    const sel = srcOf('renderBoxSelect');
    expect(sel.match(/pickBox\(/g).length).toBeGreaterThanOrEqual(2);
    expect(main).toMatch(/mountShell2\(\{[\s\S]*?pickBox: pickBoxFromShell,/);
    expect(mount).toContain('deps.pickBox(box)');
  });

  it('brings an open Settings or Setup view along when the sidebar picks a speaker', () => {
    const shellPick = srcOf('pickBoxFromShell');
    expect(shellPick).toContain('await pickBox(box);');
    // Settings: the reconnect timer of the old speaker stops, the form reloads.
    expect(shellPick).toContain('clearTimeout(state.settingsReconnect.timer)');
    expect(shellPick).toContain('loadBoxSettings();');
    // Setup: a running install or a chosen factory reset keeps its target.
    expect(shellPick).toContain('installRunActive()');
    expect(shellPick).toContain("prevTarget.kind === 'factory-reset'");
    expect(shellPick).toContain('state.setupTarget = prevTarget');
    expect(shellPick).toContain('renderSetupTargetPicker();');
  });

  it('keeps the ticking clock out of the persistent player live region', () => {
    const quiet = srcOf('quietPlayerClock');
    expect(quiet).toContain("bar.removeAttribute('aria-live')");
    expect(quiet).toContain("main.setAttribute('aria-live', 'polite')");
    expect(srcOf('mountShell2')).toContain('quietPlayerClock();');
  });

  it('leaves the current picker as it was: click only, the drawn tile decides offline', () => {
    const sel = srcOf('renderBoxSelect');
    // No new keyboard wiring on the speaker tiles with the preview off.
    expect(sel).not.toMatch(/btn\.onkeydown/);
    // A tile drawn offline stays offline for its click, whatever the live list
    // says by now: toast and rediscovery, as before.
    expect(sel).toContain('if (btn.dataset.offline) { pickBox({ ...(box || {}), offline: true }, btn.title); return; }');
  });

  it('opens Help and info as a preview view after Wishes, and hides the footer in every preview view', () => {
    // Small, at the far end of the tab row, after Wishes.
    const tabs = markup.indexOf('<nav class="ui2-tabs" id="ui2Tabs"');
    const small = markup.indexOf('<div class="ui2-tabs-small">');
    expect(small).toBeGreaterThan(tabs);
    expect(small).toBeLessThan(markup.indexOf('</nav>', tabs));
    expect(markup).toContain('<div id="view-help" class="view hidden"></div>');
    // switchView toggles the node only when it exists (classic has none).
    expect(srcOf('switchView')).toContain("const helpView = $('view-help'); if (helpView) helpView.classList.toggle('hidden', view !== 'help');");
    // Mounted lazily from syncShellNav, never at import.
    const nav = srcOf('syncShellNav');
    expect(nav).toContain("if (view === 'help') mountHelp(byId('view-help'), deps);");
    expect(nav).toContain('syncHelpView(view);');
    // Choosing a speaker on Help and info opens Radio, as on Wishes.
    expect(srcOf('wireSpeakerList')).toContain("(state.view === 'wishes' || state.view === 'help')");
    // The credits and the update check come in as deps.
    expect(main).toMatch(/mountShell2\(\{[\s\S]*?showCredits,[\s\S]*?checkAppUpdate: \(manual\) =>/);
    // The classic footer stays in the page, hidden on every preview view.
    expect(shellCss).toContain('html.ui2 #appFooter { display: none; }');
    expect(shellCss).not.toMatch(/data-view="box"\][^{]*#appFooter/);
    expect(mount).toContain('move(n.footer, n.fMainInner);');
  });

  it('marks the Layout switch after a late mount', () => {
    expect(srcOf('safeMountShell2')).toContain('syncLayoutPressed();');
    expect(srcOf('syncLayoutPressed')).toContain('#a11yMenu button[data-ui2]');
  });

  it('polls the player off the Music tab only as the scope allows', () => {
    expect(srcOf('nextStatusDelayMs')).toContain('playerOnScreen(');
    expect(srcOf('syncMusicTabVolumeFromBox')).toContain('playerOnScreen(');
    expect(srcOf('refreshStatus')).toContain('persistentPlayer: !!state.ui2Shell');
    const interval = srcContaining('refreshEverySpeaker();\n}, 15000)');
    expect(interval).toContain("(state.view !== 'box' && !shellListsSpeakers())");
  });

  it('runs the every-speaker poll for the sidebar only where the player is on screen', () => {
    expect(srcOf('refreshEverySpeaker')).toContain('if (state.otaInProgress || installRunActive() || !state.boxes.length) return;');
    const lists = srcOf('shellListsSpeakers');
    expect(lists).toContain('!!state.ui2Shell');
    expect(lists).toContain('playerOnScreen(');
    expect(main).not.toContain('onRoomsOpen');
  });

  it('hides the player volume and transport where nothing keeps them in sync', () => {
    const sync = srcOf('syncShellPlayer');
    expect(sync).toContain('playerOnScreen(');
    expect(sync).toContain("'.ui2-player-transport, .ui2-player-more, .ui2-player-volume, .ui2-player-groupvol, .ui2-player-power', live");
    // Levels and the grouped look follow live AND grouped, set in one place.
    expect(sync).toContain('applyPlayerGroup();');
    expect(srcOf('syncShellGroupPanel')).toContain('applyPlayerGroup();');
    expect(srcOf('applyPlayerGroup')).toContain('const on = playerLive && groupShown;');
    expect(srcOf('switchView')).toContain('syncShellPlayer();');
  });

  it('switches the preview from the Aa menu with a reload', () => {
    expect(main).toContain('data-ui2="0"');
    expect(main).toContain('data-ui2="1"');
    expect(main).toMatch(/if \(!setUi2Preview\(on\)\) \{[\s\S]{0,200}location\.reload\(\)/);
  });
});

describe('UI 2.0 sidebar speaker list', () => {
  it('replaces the room switcher and the Output popover', () => {
    for (const id of ['ui2RoomBtn', 'ui2RoomPop', 'ui2RoomList', 'ui2RoomAdd', 'ui2OutputBtn', 'ui2OutputPop']) {
      expect(markup, id).not.toContain(id);
    }
    for (const id of ['ui2LevelsPop', 'ui2GroupVolSlot', 'ui2Version', 'ui2UpdateLine', 'ui2SpkLists']) expect(markup, id).toContain(`id="${id}"`);
  });

  it('gives the sidebar to the speakers and the navigation to the tab row', () => {
    // The sidebar: logo, the speaker section, the foot (update line, Aa and
    // the language). No navigation in it any more.
    const side = markup.slice(markup.indexOf('id="ui2Sidebar"'), markup.indexOf('<nav class="ui2-tabs"'));
    expect(side).toContain('id="ui2Speakers"');
    expect(side).toContain('id="ui2AppSettings"');
    expect(side).not.toContain('ui2-nav-item');
    expect(side).not.toContain('<nav');
    for (const gone of ['ui2-side-nav', 'ui2-side-scroll', 'ui2-side-small', 'ui2-nav-heading', 'ui2NavHead', 'ui2-nav-group']) {
      expect(markup, gone).not.toContain(gone);
      expect(shellCss, gone).not.toContain(gone);
    }
    // The tab row is its own grid row above the main pane, outside its scroll.
    const tabs = markup.indexOf('<nav class="ui2-tabs" id="ui2Tabs" aria-label=');
    expect(tabs).toBeGreaterThan(0);
    expect(markup.indexOf('<main class="ui2-main"')).toBeGreaterThan(markup.indexOf('</nav>', tabs));
    // The notices are inline: a row of the page's column under the tabs, not a
    // band across the window, and in the markup where they are on screen.
    expect(shellCss).toMatch(/grid-template-areas:\s*"side tabs"\s*"side banners"\s*"side main"\s*"player player";/);
    const region = markup.indexOf('id="ui2Banners"');
    expect(region).toBeGreaterThan(markup.indexOf('</nav>', tabs));
    expect(region).toBeLessThan(markup.indexOf('<main class="ui2-main"'));
    expect(srcOf('syncShellNav')).toContain("'#ui2Tabs .ui2-nav-item[data-view]'");
    // The floor and squeeze machinery that shared the height with the
    // navigation is gone.
    for (const gone of ['holdSpeakerFloor', 'is-squeezed', 'NAV_RESERVE_ENTRIES', 'halfRowCut', 'rowsHeight']) {
      expect(mount, gone).not.toContain(gone);
      expect(shellCss, gone).not.toContain(gone);
    }
    expect(mount).toContain('fitSpeakerLists(lists);');
  });

  it('shows the update line in the sidebar only while an update waits', () => {
    const watch = srcOf('watchAppUpdateBanner');
    expect(watch).toContain("const pending = quiet && !!state.appUpdateVersion && !banner.classList.contains('hidden')\n      && !updateNoticesSnoozed();");
    expect(watch).toContain('line.hidden = !pending;');
    // The installed version is always named (Jens, 2026-12-21).
    expect(watch).toContain('versionSlot.hidden = false;');
    // Save diagnostic log sits right beside the version (Jens, 2026-12-21).
    expect(markup).toContain('id="ui2SaveLogs"');
    expect(mount).toContain('SaveDiagnosticBundle(hosts, true)');
    expect(watch).toContain("t('setup.versionLabel', { version: ver })");
    expect(markup).toContain('<button type="button" class="ui2-side-ver" id="ui2AppVer"');
    // A press opens that version's release notes, like the classic footer.
    expect(mount).toContain("BrowserOpenURL(releaseNotesURL(state.appInfo))");
    expect(watch).toContain("banner.querySelector('#appUpdateCheckLink')");
    expect(markup).toContain('<div class="ui2-side-update" id="ui2Version" hidden>');
  });

  // Search speakers again used to pass the clearing update check, so a closed
  // update notice came straight back with the next search and looked as if
  // it could not be closed at all (Jens, 2026-12-19).
  it('lets Search speakers again re-ask without bringing a closed update notice back', () => {
    expect(mount).toMatch(/wireSideTools\(frame, \{\s*checkAppUpdate: \(\) => \{\s*if \(typeof deps\.recheckAppUpdate === 'function'\) deps\.recheckAppUpdate\(\);/);
    const recheck = main.slice(main.indexOf('recheckAppUpdate:'), main.indexOf('recheckAppUpdate:') + 80);
    expect(recheck).toContain('recheckAppUpdate: () => checkAppUpdate(),');
    expect(recheck).not.toContain('clearNoticeDismissal');
  });

  it('moves the group panel into Levels and keeps the version line in the frame', () => {
    expect(mount).toContain('move(n.groupControl, n.fLevelsBody);');
    expect(mount).toContain('MutationObserver');
    expect(mount).toContain("attributeFilter: ['class']");
    expect(srcOf('watchAppUpdateBanner')).toContain("banner.classList.contains('app-update-quiet')");
    // The mac and deb hand-offs never set the quiet class: they rely on the
    // full notice having removed it first, which sends the banner to the top.
    const check = srcOf('checkAppUpdate');
    expect(check.indexOf("banner.classList.remove('app-update-quiet')")).toBeGreaterThan(0);
    expect(srcOf('showMacHandoff')).not.toContain('app-update-quiet');
    expect(srcOf('showDebHandoff')).not.toContain('app-update-quiet');
  });

  it("edits groups only through the Music view's own path", () => {
    expect(main).toMatch(/mountShell2\(\{[\s\S]*?toggleGroupMember,[\s\S]*?groupEditPendingHosts,/);
    expect(mount).toContain('deps.toggleGroupMember(');
    expect(group).toMatch(/export function toggleGroupMember\(/);
    expect(group).toMatch(/export function groupEditPendingHosts\(/);
    for (const f of sourceFiles().filter((x) => x.startsWith('shell2/') && !x.endsWith('.test.js'))) {
      expect(fileSource(f), f).not.toMatch(/FormZone|DissolveZone|SetZone/);
    }
    // The pending mark reaches the sidebar on every change of the pending set.
    expect(srcOf('markGroupChipPending')).toContain('renderShellSpeakers(true)');
  });

  // Which group a batch edits is run for real in views/music/group.test.js.
  // A pair cannot lead a group, and joins one as its pair master (#792).
  it('refuses a pair as the leader and maps a pair half onto its pair at click time', () => {
    const fn = srcOf('runGroupMemberToggle');
    expect(fn).toContain('inAnyStereoPair(box, state.zoneLive)');
    expect(fn).toContain('pairUnitBox(b, state.zoneLive, state.boxes)');
  });

  it('keeps the Music view markup as it was without the player slot', () => {
    const render = srcOf('renderGroupControl');
    expect(render).toContain("const slot = $('ui2GroupVolSlot');");
    expect(render).toMatch(/\} else \{\s*cont\.innerHTML = `<span class="group-label muted small">\$\{escapeHtml\(t\('group\.label'\)\)\}<\/span>`\s*\+ memberNote\s*\+ `<div class="group-chips">\$\{chips\}<\/div>\$\{consoleHint\}\$\{volRow\}`;/);
    expect(render).toContain('groupCandidates(box, state.zoneLive, state.boxes)');
    expect(render).toContain('syncShellGroupPanel(slaves.length > 0)');
  });
});

describe('UI 2.0 shell hygiene', () => {
  const shellFiles = sourceFiles().filter((f) => f.startsWith('shell2/') || f === 'uipreview.js' || f === 'speakertile.js');

  it('never uses the Mac-only modifier', () => {
    for (const f of shellFiles) expect(fileSource(f), f).not.toMatch(/metaKey/);
  });

  it('touches no document, storage or navigator at import time', () => {
    for (const f of shellFiles) {
      const top = fileSource(f).split('\n').filter((l) => /^\S/.test(l) && !/^(\/\/|import|export function|function|\}|const \w+ = \(|let |\/\*| \*)/.test(l));
      for (const l of top) expect(l, `${f}: ${l}`).not.toMatch(/\b(document|localStorage|navigator)\b/);
    }
  });

  it('scopes the new focus ring to the shell chrome', () => {
    expect(shellCss).toContain('html.ui2 :is(.ui2-sidebar, .ui2-tabs, .ui2-player, .u-popover, .u-skip) :focus-visible');
    expect(shellCss).not.toMatch(/^html\.ui2 \*:focus-visible/m);
  });
});

// Phase 5 (states): what the preview adds to the app's own paths, and that the
// classic layout keeps every line it had.
describe('UI 2.0 states (phase 5)', () => {
  it('records where the search stands with assignments only, the classic picker untouched', () => {
    const disc = srcOf('discoverBoxes');
    expect(disc).toContain("state.discovery = { phase: 'searching'");
    expect(disc).toContain("state.discovery = { phase: 'done'");
    expect(disc).toContain("state.discovery = { phase: 'failed', error: String(e)");
    // The classic first-search text, the spinner and the folded error stay.
    expect(disc).toContain("$('boxSelect').textContent = t('speaker.searching');");
    expect(disc).toContain("if (rb) rb.classList.add('spinning');");
    expect(disc).toContain('<div>$' + '{escapeHtml(String(e))}</div></details>');
    // state.discovery is written in discoverBoxes only, and the classic
    // picker never reads it.
    const writes = [...main.matchAll(/state\.discovery = /g)].length;
    expect(writes).toBe(3);
    expect(srcOf('renderBoxSelect')).not.toContain('state.discovery');
    expect(srcOf('updateBoxUiVisibility')).not.toContain('state.discovery');
  });

  it('hands the discovery and Connect by address to the shell, through the classic AddBoxByIP', () => {
    const mountCall = srcOf('safeMountShell2');
    expect(mountCall).toContain('discovery: () => state.discovery,');
    expect(mountCall).toMatch(/addBoxByIp: async \(ip\) => \{\s*await AddBoxByIP\(ip\);\s*await discoverBoxes\(\);\s*\}/);
    // No new binding: AddBoxByIP was already imported for the classic field.
    expect(srcOf('wireManualIp')).toContain('await AddBoxByIP(ip);');
  });

  it('keeps the toast for an offline pick outside the preview', () => {
    const pick = srcOf('pickBox');
    // discoverBoxes is injected into views/boxpicker.js, hence deps.
    const branch = pick.indexOf('if (shell2Mounted() && shellOfflinePick(box, deps.discoverBoxes())) return;');
    const toast = pick.indexOf("showToast(title || t('speaker.offlineTooltip', { ago: '' }));");
    expect(branch).toBeGreaterThan(0);
    expect(toast).toBeGreaterThan(branch);
    expect(srcOf('shellOfflinePick')).toContain('if (!state.ui2Shell || !box || !box.host) return false;');
  });

  it('announces toasts and colours them only in the preview', () => {
    expect(srcOf('mountShell2')).toContain('announceToasts();');
    const ann = srcOf('announceToasts');
    expect(ann).toContain("toast.setAttribute('role', 'status')");
    expect(ann).toContain("toast.setAttribute('aria-live', 'polite')");
    const css = readFileSync(new URL('./state.css', import.meta.url), 'utf8');
    expect(css).toMatch(/html\.ui2 \.toast \{[^}]*var\(--u-surface\)[^}]*var\(--u-text\)[^}]*var\(--u-border\)/);
    for (const rule of css.split('}').map((r) => r.trim()).filter((r) => r && !r.startsWith('/*'))) {
      const sel = rule.replace(/\/\*[\s\S]*?\*\//g, '').trim().split('{')[0];
      for (const s of sel.split(',')) expect(s.trim(), s).toMatch(/^html\.ui2 /);
    }
  });

  it('brings the player back with the speaker, and hides an offline one\'s controls', () => {
    expect(srcOf('renderShellSpeakers')).toContain('syncShellPlayer();');
    const sync = srcOf('syncShellPlayer');
    expect(sync).toContain("const offline = ps.kind === 'offline';");
    expect(sync).toContain('const live = !!hasBox && !offline && playerOnScreen(');
  });

  it('sends transport errors to the player only through the hook, the dialog stays without it', () => {
    const failed = srcOf('transportFailed');
    expect(failed).toContain("const report = reportHook('transport');");
    expect(failed).toContain('else showError(e);');
    expect(srcOf('action', { file: 'views/music/nowplaying.js' })).toContain('transportFailed(');
    expect(srcOf('queueAction')).toContain("transportFailed('queue', e, box)");
    // The hook only exists while the shell is mounted.
    expect(srcOf('reportHook')).toContain('state.ui2Shell && hooks.get(name)');
  });

  it('passes the sidebar report to the one group edit path', () => {
    expect(mount).toMatch(/deps\.toggleGroupMember\(act\.dataset\.host, parseInt\(act\.dataset\.port, 10\), act\.dataset\.master \|\| '', groupReport\)/);
    expect(group).toMatch(/export function toggleGroupMember\(host, port, masterHost, report\)/);
  });

  it('wires the states once, by delegation, and only from the mount', () => {
    expect(srcOf('wireStatesEnv')).toContain('wireStates(document);');
    expect(srcOf('wire', { file: 'shell2/mount.js' })).toContain('wireStatesEnv(frame);');
    expect(fileSource('shell2/state.js')).not.toMatch(/^wireStates\(/m);
  });
});
