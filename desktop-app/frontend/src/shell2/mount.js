// shell2/mount.js: builds the UI 2.0 preview shell around the existing app.
//
// The shell is a new frame, not a new app: the eight views, the status bar,
// the transport, the volume and the group controls are the SAME nodes the
// current layout uses, moved into the frame with appendChild. Nothing is
// cloned and no existing container is rewritten, so every handler, every id
// lookup and every poll keeps working, and a feature added to a view lands in
// both layouts at once.
//
// Mounting happens in three phases so a half-built shell can never be left on
// screen:
//   1. build the frame detached and look up EVERY node that will move; one
//      required node missing and nothing has changed yet;
//   2. move them, logging where each one came from; any throw replays the log
//      backwards and the window is exactly as it was;
//   3. wire the frame and switch it on (state.ui2Shell, html.ui2).
//
// Every export other than mountShell2 does nothing until the shell is
// mounted, so main.js can call them unconditionally from its hooks and the
// app with the preview off behaves exactly as before.
//
// Nothing here imports main.js: what the shell needs from it comes in as deps.

import { state } from '../state.js';
import { t } from '../i18n/index.js';
import { fetchZoneLive, groupMembersOf, holdPermanent, lastZoneRound, onZoneLive, stereoPairsOf } from '../groups.js';
import { shellMarkup } from './markup.js';
import { navEntryFor, navStep } from './nav.js';
import { goSourceLabelKey, goSourceListWords, goSourceTarget } from './gotosource.js';
import { openMusicService } from '../views/musicservices.js';
import { wirePopover } from './popover.js';
import { refreshSleepMore, wireSleepMore } from './sleepmore.js';
import { watchLineFit } from './bitratefit.js';
import { rovingIndex, sidebarHTML, sidebarModel, sidebarSignature } from './speakers.js';
import { createGroupLock } from './grouplock.js';
import { morphHTML } from './morph.js';
import { TRANSPORT_SEND_MS, TRANSPORT_WITHIN_MS, transportVerdict } from './sessionplay.js';
import { BrowserOpenURL, Pause, Resume, SaveDiagnosticBundle, SetBoxPower, SetGroupPermanent } from '../api.js';
import { filterSidebarModel, searchShown, searchStatusText, speakerTerms } from './spksearch.js';
import { playerOnScreen } from '../statusrefreshscope.js';
import {
  initSpeakersArea, openSpeakers, openSpeakersHome, refreshSpeakersArea, setAreaUpdateAll, setSpeakerUpdates, setSubnavStatus, syncSpeakersArea,
} from './speakers/index.js';
import { paintSideTools, wireSideTools } from './sidetools.js';
import { updateAllCount } from './updateall.js';
import { agoText } from '../format.js';
import { labelVia } from '../boxes.js';
import {
  configureStates, connectBusy, connectFocus, groupEditVerdict, notifyStates, restoreConnectFocus, paintPlayerState, playerStateModel,
  setReportHook, stateSearchBusy, transportErrorText, wireStates,
} from './state.js';
// Phase 5: the banner region's cards in the shell's tokens (html.ui2 only).
import './banners.css';
import { mountHelp, syncHelpView } from './help/help.js';
import { releaseNotesURL } from './help/about.js';
import { wireDonateButtons } from '../donate.js';
import { applyDonateLook } from '../donatecup.js';
import { wireSliderWheel } from '../sliderwheel.js';
import { showError, showToast, updateNoticesSnoozed } from '../utils.js';

const VIEW_IDS = ['view-box', 'view-library', 'view-recent', 'view-settings', 'view-setup', 'view-multiroom', 'view-spotify', 'view-wishes', 'view-mobileapp'];

let deps = {};
const pops = {};
let lastSpeakersSig = '';
let speakersSettled = false;
// The sidebar row that takes Tab, kept across repaints (roving tabindex).
let rovingHost = '';
// The sidebar search (spksearch.js): what is typed, what the list last drew
// for, and the pending word to the live region.
let spkQuery = '';
let paintedQuery = '';
let lastFindSearch = null;
let findSayTimer = null;
// The player's group state: on screen (live) and grouped (group.js decides,
// through syncShellGroupPanel). One function applies both (applyPlayerGroup),
// so the two never fight over the same flag.
let playerLive = false;
let groupShown = false;
// Phase 5 (states): what happened to a sidebar row, host -> note (an offline
// pick that searches again, a group edit that failed or was not confirmed).
// Part of the row model and of the repaint signature.
const rowNotes = new Map();
// A group edit the speakers have accepted but the zone poll has not shown
// yet: host -> { want: 'in' | 'out', master, name, port, at }. The row stays
// pending until the poll shows the change (honest feedback).
const awaiting = new Map();
const CONFIRM_AFTER_MS = 1000;
const CONFIRM_WITHIN_MS = 20000;
// A row's own Play/Pause press (sessionplay.js) that waits for the speaker:
// host -> { want: 'pause' | 'resume' | 'wake', at, sent, sentAt, name,
// verdict }. The row stays pending until the poll shows the change (honest
// feedback, as a group edit).
const transportWait = new Map();
// The latest press per row, settled or not: a binding that answers after its
// press timed out only speaks for the row while no newer press replaced it.
const lastTransportPress = new Map();
// The buttons of one sidebar row, in their order on screen: the name (pick),
// the row's own Play/Pause, "Update", "Needs attention", "+" or "-".
const ROW_BUTTONS = '.ui2-spk-pick, .ui2-spk-tp, .ui2-spk-upd, .ui2-spk-why, .ui2-spk-act';
// The sidebar's last model: the rows' names for the lock's note.
let lastSidebar = null;
// The lock's note that was last brought into view: once per note, so the list
// stays where the user scrolls it afterwards.
let shownLockNote = null;
// The lock of the group that plays (grouplock.js).
const groupLock = createGroupLock({
  send: (host, port, fixed, undo) => SetGroupPermanent(host, port, fixed, undo),
  hold: holdPermanent,
  boxFor: (host) => (state.boxes || []).find((b) => b && b.host === host) || null,
  nameOf: (b) => label(b),
  memberNames: savedMemberNames,
  // The other views of the same group (Speakers > Groups) follow at once.
  repaint: () => {
    paintSpeakers(true);
    if (typeof deps.repaintGroups === 'function') deps.repaintGroups();
  },
  say: announceSpeakers,
  refresh: () => { fetchZoneLive(state.boxes || []).catch(() => {}); },
  lingers: () => {
    const el = document.querySelector('#ui2SpkLists .ui2-spk-locknote');
    return !!el && (el.matches(':hover') || el.contains(document.activeElement));
  },
});
// A row's "Update" was pressed and its update has not ended yet: its checks
// and questions (a stick in the speaker, weak Wi-Fi, little space) come before
// the update itself, and a second press meanwhile must not start another.
let rowUpdateRunning = false;
// The speaker the player's error line spoke about.
let playerStatusHost = '';
// The sidebar row whose join review is open (host, '' for none): "+" on a
// speaker that plays something else first says, in that row, what it stops
// and what it plays instead. One at a time; part of the row model.
let joinReviewHost = '';

const byId = (id) => document.getElementById(id);
const label = (b) => labelVia(deps.getBoxLabel, b);

export function shell2Mounted() {
  return !!state.ui2Shell;
}

// shellListsSpeakers reports whether the sidebar's speaker list needs the
// every-speaker poll off the Music tab: always while the shell is mounted,
// limited to where the persistent player is on screen (statusrefreshscope.js:
// not in Setup, not during a speaker update), so the list is live without
// polling speakers that are about to restart.
export function shellListsSpeakers() {
  return !!state.ui2Shell
    && playerOnScreen({ view: state.view, persistentPlayer: true, otaInProgress: !!state.otaInProgress });
}

// collect finds every node the shell will take, before anything moves.
// Returns null (and says which) when a required one is missing.
function collect(frame) {
  const q = (sel) => frame.querySelector(sel);
  const app = byId('app');
  const layout = document.querySelector('.layout');
  const controls = document.querySelector('#boxControls .controls');
  const required = {
    app,
    layout,
    statusBar: byId('statusBar'),
    titleSwapRow: byId('titleSwapRow'),
    controls,
    volume: controls ? controls.querySelector('.volume-control') : null,
    groupControl: byId('groupControl'),
    a11y: document.querySelector('.app-header .app-a11y'),
    locale: document.querySelector('.app-header .app-locale'),
    logo: document.querySelector('.app-header .app-logo'),
    brand: document.querySelector('.app-header .app-brand'),
    footer: byId('appFooter'),
    globalBanner: byId('globalSecurityBanner'),
    speakerUpdateCard: byId('speakerUpdateCard'),
    fBanners: q('#ui2Banners'),
    fBrand: q('.ui2-brand'),
    fAppSettings: q('#ui2AppSettings'),
    fMainInner: q('#ui2MainInner'),
    fNow: q('.ui2-player-now'),
    fNowLine: q('#ui2NowLine'),
    fTransport: q('.ui2-player-transport'),
    fVolume: q('.ui2-player-volume'),
    fPower: q('.ui2-player-power'),
    fMoreBody: q('#ui2MoreBody'),
    fLevelsBody: q('#ui2LevelsBody'),
    fSpeakers: q('#ui2SpkLists'),
    fVersion: q('#ui2Version'),
    fUpdateLine: q('#ui2UpdateLine'),
    fGroupVolSlot: q('#ui2GroupVolSlot'),
  };
  const views = VIEW_IDS.map(byId);
  const missing = Object.keys(required).filter((k) => !required[k]);
  VIEW_IDS.forEach((id, i) => { if (!views[i]) missing.push(id); });
  if (missing.length) {
    try { console.warn('UI 2.0 preview: not mounted, missing', missing.join(', ')); } catch (_) { /* no console */ }
    return null;
  }
  // The window-wide banners sit in <body> before the layout; the speaker
  // update card is one of them. Every one of them goes to the banner region.
  const banners = [...document.body.children].filter((el) => el !== layout
    && el.tagName !== 'SCRIPT'
    && (layout.compareDocumentPosition(el) & Node.DOCUMENT_POSITION_PRECEDING));
  if (!banners.includes(required.speakerUpdateCard)) {
    try { console.warn('UI 2.0 preview: not mounted, the speaker update card is not where it was expected'); } catch (_) { /* no console */ }
    return null;
  }
  return {
    ...required,
    views,
    banners: [...banners, required.globalBanner],
    // Optional: skipped when absent.
    queueControls: byId('queueControls'),
    spotifyRefusedRow: byId('spotifyRefusedRow'),
    sourceButtons: byId('sourceButtons'),
    power: byId('powerBtn'),
    tagline: byId('appTagline'),
    supported: byId('appSupported'),
    appUpdateBanner: byId('appUpdateBanner'),
  };
}

export function mountShell2(d) {
  if (state.ui2Shell) return true;
  if (typeof document === 'undefined') return false;
  deps = d || {};

  // Phase 1: build and validate. Nothing visible changes.
  const holder = document.createElement('div');
  holder.innerHTML = shellMarkup();
  const skip = holder.querySelector('#ui2Skip');
  const frame = holder.querySelector('#ui2Shell');
  if (!skip || !frame) return false;
  const n = collect(frame);
  if (!n) return false;

  // Phase 2: move, with an undo log.
  const log = [];
  const insert = (node, parent) => {
    log.push({ node, parent: null, next: null });
    parent.appendChild(node);
  };
  const move = (node, parent) => {
    if (!node) return;
    log.push({ node, parent: node.parentNode, next: node.nextSibling });
    parent.appendChild(node);
  };
  try {
    insert(skip, n.app);
    insert(frame, n.app);
    n.banners.forEach((b) => move(b, n.fBanners));
    // The speaker update card is a landmark of its own in the banner region,
    // named by its title (the attributes go with the undo log's node, and
    // mean nothing to the classic layout's styles).
    n.speakerUpdateCard.setAttribute('role', 'region');
    n.speakerUpdateCard.setAttribute('aria-label', t('speakerUpdate.title'));
    n.views.forEach((v) => move(v, n.fMainInner));
    move(n.footer, n.fMainInner);
    // The title line shares a row with the button that opens where the music
    // comes from (wireGoSource).
    move(n.statusBar, n.fNowLine);
    move(n.titleSwapRow, n.fNow);
    move(n.spotifyRefusedRow, n.fNow);
    move(n.controls, n.fTransport);
    move(n.volume, n.fVolume);
    move(n.queueControls, n.fMoreBody);
    move(n.sourceButtons, n.fMoreBody);
    // Power is a basic function with its own key on the speaker and the
    // remote, so it is on the bar and not under More (#1796), but it is no
    // music control: it sits apart from Play and Stop, a small quiet button at
    // the right end after the volume, where it is neither mistaken for one nor
    // hit by accident (Jens, 2026-12-06). It is the classic input row's own
    // toggle (sources.js), so its state, its hold while the speaker wakes and
    // its call are the same.
    move(n.power, n.fPower);
    move(n.groupControl, n.fLevelsBody);
    move(n.a11y, n.fAppSettings);
    move(n.locale, n.fAppSettings);
    move(n.logo, n.fBrand);
    move(n.brand, n.fBrand);
    move(n.tagline, n.fBrand);
    move(n.supported, n.fBrand);
  } catch (e) {
    n.speakerUpdateCard.removeAttribute('role');
    n.speakerUpdateCard.removeAttribute('aria-label');
    for (let i = log.length - 1; i >= 0; i--) {
      const { node, parent, next } = log[i];
      try {
        if (!parent) { node.remove(); continue; }
        if (next && next.parentNode === parent) parent.insertBefore(node, next);
        else parent.appendChild(node);
      } catch (_) { /* keep undoing the rest */ }
    }
    try { console.warn('UI 2.0 preview: mount rolled back', e); } catch (_) { /* no console */ }
    return false;
  }

  // Phase 3: wire and activate.
  quietPlayerClock();
  nameTransport();
  watchLineFit(frame.querySelector('.ui2-player-now'));
  announceToasts();
  wire(frame, skip);
  state.ui2Shell = true;
  document.documentElement.classList.add('ui2');
  watchAppUpdateBanner(n.appUpdateBanner, n.fVersion, n.fBanners, n.fUpdateLine);
  syncShellNav(state.view);
  syncShellPlayer(!!state.currentBox);
  paintSpeakers(true);
  return true;
}

// quietPlayerClock keeps the persistent player's live region to real news.
// The status bar was one polite live region, track line AND elapsed clock;
// that was fine while it lived on the Music tab only, but in the shell it is on
// screen on every view, and the clock ticks once a second, so a screen reader
// would hear the time on every page. Only the track line (#statusMain, which
// changes on a new station, track or play state) stays announced; the clock is
// still in the page to read, just no longer pushed.
function quietPlayerClock() {
  const bar = byId('statusBar');
  const main = byId('statusMain');
  if (!bar || !main) return;
  bar.removeAttribute('role');
  bar.removeAttribute('aria-live');
  main.setAttribute('role', 'status');
  main.setAttribute('aria-live', 'polite');
}

// nameTransport keeps the player's round transport buttons named. The preview
// shows only the icon nowplaying.js and the markup write into them (glyphs.js);
// the words beside it are drawn at size 0 (shell2.css), stay the accessible
// names and become the tooltips here, on every change. The classic layout never
// runs this.
function nameTransport() {
  const pp = byId('pauseBtn');
  const stop = byId('stopBtn');
  if (stop) {
    const label = stop.textContent.trim();
    if (label) stop.title = label;
  }
  if (!pp) return;
  const sync = () => {
    const label = pp.textContent.trim();
    if (label && pp.title !== label) pp.title = label;
  };
  sync();
  if (typeof MutationObserver === 'undefined') return;
  new MutationObserver(sync).observe(pp, { childList: true, characterData: true, subtree: true });
}

// announceToasts makes the window's toast a polite status in the preview, so
// what it says is heard and not only seen; state.css gives it the preview's
// colours. The classic layout keeps its toast as it was.
function announceToasts() {
  const toast = byId('toast');
  if (!toast) return;
  toast.setAttribute('role', 'status');
  toast.setAttribute('aria-live', 'polite');
}

function wire(frame, skip) {
  const main = frame.querySelector('#ui2Main');
  skip.addEventListener('click', () => { if (main) main.focus(); });

  const navItems = () => [...frame.querySelectorAll('.ui2-nav-item[data-view]')];
  navItems().forEach((btn) => {
    btn.addEventListener('click', () => {
      // Speakers opens the settings of the speaker you control (the list
      // only without one), not the list of every speaker.
      if (btn.dataset.view === 'speakers' && openSpeakersHome()) return;
      if (typeof deps.switchView === 'function') deps.switchView(btn.dataset.view);
    });
    // The tab row: Left and Right move along it (Up and Down too), Home and
    // End to its ends. Every entry stays a Tab stop of its own.
    btn.addEventListener('keydown', (e) => {
      if (e.ctrlKey || e.altKey || e.shiftKey) return;
      // A hidden entry (the mobile app tab before the beta opens) is no stop.
      const list = navItems().filter((b) => !b.hidden);
      const rtl = getComputedStyle(btn).direction === 'rtl';
      const to = navStep(e.key, list.indexOf(btn), list.length, rtl);
      const next = to >= 0 ? list[to] : null;
      if (!next) return;
      e.preventDefault();
      next.focus();
      if (typeof next.scrollIntoView === 'function') next.scrollIntoView({ block: 'nearest', inline: 'nearest' });
    });
  });

  // More also holds the sleep timer, read once each time it opens.
  pops.more = wirePopover(frame.querySelector('#ui2MoreBtn'), frame.querySelector('#ui2MorePop'), { onOpen: refreshSleepMore });
  wireSleepMore(frame.querySelector('#ui2MorePop'));
  // Levels: the per-speaker sliders of the group, opened from the player. Only
  // sliders: the chips that choose speakers are hidden there (shell2.css), the
  // sidebar is the one place that chooses.
  // Enter opens it on the first speaker SLIDER, not on the mute button in
  // front of it (#2113): the slider is what Levels is for.
  pops.levels = wirePopover(frame.querySelector('#ui2LevelsBtn'), frame.querySelector('#ui2LevelsPop'),
    { initialFocus: 'input[type=range]' });
  wireSpeakerList(frame.querySelector('#ui2SpkLists'));
  wireSpeakerSearch(frame.querySelector('#ui2SpkQ'));
  // Support STR, always on screen at the foot of the sidebar (Jens,
  // 2026-11-02: the classic layout's rail had no equivalent in the preview).
  wireDonateButtons(frame.querySelector('#ui2Support'));
  // ...or the lone cup that five taps on its coffee cup fold it into
  // (donatecup.js).
  applyDonateLook(frame.querySelector('#ui2Support'));
  // A group edit waiting for the speakers is decided when a zone round lands.
  onZoneLive(() => { if (state.ui2Shell && awaiting.size) paintSpeakers(false); });
  // The Speakers area (phase 3): its row of places and its routes.
  initSpeakersArea(frame, deps);
  wireStatesEnv(frame);
  // Search speakers again in the logo's row (sidetools.js; it left the Radio
  // title, Jens 2026-12-06). Update all speakers is no longer in the sidebar
  // (discussion #1587): the Speakers area's head and its All speakers list
  // offer it, next to the update card and every row's Update badge.
  // The search also asks again whether a newer app exists, but it is no answer
  // to the update notice: one the user closed stays closed (and the sidebar's
  // line brings it back). Passing the clearing check here brought the notice
  // straight back on every search, so it looked as if it could not be closed.
  wireSideTools(frame, {
    checkAppUpdate: () => {
      if (typeof deps.recheckAppUpdate === 'function') deps.recheckAppUpdate();
    },
    lists: () => byId('ui2SpkLists'),
  });
  wireSliders(frame);
}

// wireSliders gives every slider in the shell the mouse wheel and the touchpad
// (sliderwheel.js: one delegated listener, so the Levels rows and the Sound
// tab's sliders that re-renders create are covered too), and a tooltip that
// says so on the sliders that have none of their own.
function wireSliders(frame) {
  wireSliderWheel(frame);
  frame.addEventListener('pointerover', (e) => {
    const el = e.target && typeof e.target.closest === 'function' ? e.target.closest('input[type="range"]') : null;
    if (!el) return;
    // A disabled slider (bass on a speaker without it) ignores the wheel
    // (sliderwheel.js), so it must not promise it; a hint written while it was
    // still enabled goes too.
    if (el.disabled) {
      if (el.dataset.ui2WheelHint && el.title === el.dataset.ui2WheelHint) el.removeAttribute('title');
      delete el.dataset.ui2WheelHint;
      return;
    }
    // Only a title this code wrote is replaced (it follows the language); a
    // slider whose own code names it (balance, the player volume) keeps that.
    if (el.title && el.title !== el.dataset.ui2WheelHint) return;
    const hint = t('ui2.slider.wheelHint');
    el.title = hint;
    el.dataset.ui2WheelHint = hint;
  });
}

// wireStatesEnv hands the states of phase 5 (state.js) what their buttons
// act with, and wires them once, by delegation. Search again, Add speaker,
// Connect by address and Go to the speaker list work in every view that
// draws a state.
function wireStatesEnv(frame) {
  configureStates({
    discoverBoxes: () => (typeof deps.discoverBoxes === 'function' ? deps.discoverBoxes() : Promise.resolve()),
    addBoxByIp: (ip) => (typeof deps.addBoxByIp === 'function' ? deps.addBoxByIp(ip) : Promise.reject(new Error('no addBoxByIp'))),
    open: (route, opts) => openSpeakers(route, opts),
    focusSpeakerList,
    boxes: () => state.boxes || [],
    repaint: () => { if (state.ui2Shell) renderShellSpeakers(true); },
  });
  wireStates(document);
  // The transport and the queue report their failures in the player, naming
  // the speaker (nowplaying.js asks for this hook; without it, the dialog).
  setReportHook('transport', reportTransport);
  wireGoSource(frame);
  const transport = frame.querySelector('.ui2-player-transport');
  const more = frame.querySelector('#ui2MoreBody');
  const power = frame.querySelector('.ui2-player-power');
  // A new press clears the last failure; its own result writes a new one.
  for (const el of [transport, more, power]) {
    if (el) el.addEventListener('click', () => setPlayerStatus(''), true);
  }
  ensureSpeakerLive(frame);
}

// The player's "Show in Radio / Library / Spotify" button (gotosource.js).
// goSourceNow is what the speaker plays, as the last now-playing line handed
// it over (nowplaying.js renderNowPlayingBar, through the 'nowPlaying' hook);
// goTarget is where the button leads for it.
let goSourceNow = null;
let goTarget = null;

// A speaker switch while the Library shows the folder the button put it on:
// the Library follows the new speaker to the folder it plays, once, as soon as
// that speaker's queue and keys are read (followPlayingFolder). followHost is
// the speaker it waits for, followUntil when it stops waiting.
let goSourceHost = '';
let followHost = '';
let followUntil = 0;
const FOLLOW_MS = 20_000;

// wireGoSource follows the now-playing line and opens the source's tab on a
// press: the same switch a tab does, and for a music-library folder the
// folder too (main.js hands in the Library's showLibraryFolder).
function wireGoSource(frame) {
  const btn = frame.querySelector('#ui2GoSource');
  if (!btn) return;
  setReportHook('nowPlaying', (np) => {
    goSourceNow = np || null;
    noteSpeakerSwitch();
    paintGoSource();
  });
  btn.addEventListener('click', () => {
    // Asked again at the press: the keys a key-started folder is found
    // through may have come in after the last now-playing line.
    const tgt = goTargetNow() || goTarget;
    if (!tgt) return;
    if (tgt.view === 'library' && tgt.folder && typeof deps.showLibraryFolder === 'function') deps.showLibraryFolder(tgt.folder);
    // Spotify lives on its own tab of Music services.
    if (tgt.view === 'spotify') openMusicService('spotify');
    if (typeof deps.switchView === 'function') deps.switchView(tgt.view);
    // A service of the speaker's own that Radio lists (Pandora): Radio opens
    // on that list, also when Radio is already on screen (#2374).
    if (tgt.list && typeof deps.showRadioList === 'function') deps.showRadioList(tgt.list);
  });
  // What plays already when the shell comes up, before the next status poll
  // draws the line again.
  goSourceNow = {
    source: state.nowSource || '',
    location: state.nowLocation || '',
    queue: state.queue,
    lastLibraryPlay: state.lastLibraryPlay,
  };
  paintGoSource();
}

// paintGoSource shows the button for a source a tab holds and names it: the
// tab's name as its words, "Show in <tab>" as its name and tooltip. No button
// for an input without a tab, with no speaker, or for one that is offline
// (what it played last is not what plays).
function paintGoSource() {
  const btn = byId('ui2GoSource');
  if (!btn) return;
  const tgt = goTargetNow();
  goTarget = tgt;
  followPlayingFolder(tgt);
  btn.hidden = !tgt;
  if (!tgt) return;
  const entry = navEntryFor(tgt.view);
  // A list in Radio is named by its service, the name the list's own button
  // in Radio carries ("Pandora"); a tab by the tab's name.
  const words = goSourceListWords(tgt.list) || (entry ? t(entry.labelKey) : '');
  const name = t(goSourceLabelKey(tgt.view, tgt.list));
  const text = btn.querySelector('.ui2-go-source-text');
  if (text && text.textContent !== words) text.textContent = words;
  if (btn.getAttribute('aria-label') !== name) btn.setAttribute('aria-label', name);
  if (btn.title !== name) btn.title = name;
  btn.dataset.view = tgt.view;
  btn.dataset.list = tgt.list || '';
}

// goTargetNow is where the button leads for the current speaker right now,
// with its keys (state.presets) for a folder started from one.
function goTargetNow() {
  const box = state.currentBox;
  if (!box || box.offline || !goSourceNow) return null;
  const tgt = goSourceTarget({ ...goSourceNow, presets: state.presets });
  // A list Radio does not offer for this speaker (no Pandora entry: a Bose
  // original, or an agent without the station list) is nowhere to go: no
  // button rather than one that opens Radio without it.
  if (tgt && tgt.list && typeof deps.radioListOffered === 'function' && !deps.radioListOffered(tgt.list)) return null;
  return tgt;
}

// noteSpeakerSwitch arms followPlayingFolder when another speaker is chosen
// while the Library shows the folder the button opened, untouched since.
function noteSpeakerSwitch() {
  const host = (state.currentBox && state.currentBox.host) || '';
  if (host === goSourceHost) return;
  const before = goSourceHost;
  goSourceHost = host;
  const follow = !!(before && host && state.view === 'library'
    && typeof deps.libraryOnPlayerFolder === 'function' && deps.libraryOnPlayerFolder());
  followHost = follow ? host : '';
  followUntil = follow ? Date.now() + FOLLOW_MS : 0;
}

// followPlayingFolder moves the Library on to the folder the newly chosen
// speaker plays, once: only while the Library still shows the folder the
// button put it on (library.js libraryOnPlayerFolder), and never away from a
// folder the user opened, searched or filtered. A speaker that plays no
// folder ends the wait and leaves the Library where it is.
function followPlayingFolder(tgt) {
  if (!followHost) return;
  const box = state.currentBox;
  if (!box || box.host !== followHost || Date.now() > followUntil || state.view !== 'library'
    || typeof deps.libraryOnPlayerFolder !== 'function' || !deps.libraryOnPlayerFolder()) {
    followHost = '';
    return;
  }
  // Not read yet (the queue, or the keys a key-started folder needs): wait.
  if (!tgt || (tgt.view === 'library' && !tgt.folder)) return;
  followHost = '';
  if (tgt.view !== 'library' || typeof deps.showLibraryFolder !== 'function') return;
  deps.showLibraryFolder(tgt.folder);
  if (typeof deps.switchView === 'function') deps.switchView('library');
}

// focusSpeakerList is "Go to the speaker list": the keyboard lands on the row
// that takes Tab in the sidebar (roving), or the sidebar's first row.
function focusSpeakerList() {
  const lists = byId('ui2SpkLists');
  if (!lists) return;
  const btn = lists.querySelector('.ui2-spk-pick[tabindex="0"]') || lists.querySelector('.ui2-spk-pick');
  if (btn) {
    btn.focus();
    try { btn.scrollIntoView({ block: 'nearest' }); } catch (_) { /* old engine */ }
  }
}

// The sidebar's live region: outside the repainted lists, in the page before
// the first result is written into it.
function ensureSpeakerLive(frame) {
  const section = (frame && frame.querySelector('#ui2Speakers')) || byId('ui2Speakers');
  if (!section || section.querySelector('#ui2SpkLive')) return;
  const live = document.createElement('div');
  live.id = 'ui2SpkLive';
  live.className = 'u-sr-only';
  live.setAttribute('role', 'status');
  live.setAttribute('aria-live', 'polite');
  section.appendChild(live);
}

function announceSpeakers(text) {
  const live = byId('ui2SpkLive');
  if (!live || !text) return;
  live.textContent = '';
  setTimeout(() => { live.textContent = text; }, 50);
}

// reportTransport is the transport's and the queue's failure, in the player:
// "Kitchen did not pause: ...".
function reportTransport({ kind, error, box } = {}) {
  const b = box || state.currentBox;
  setPlayerStatus(transportErrorText(kind, label(b), error), b ? b.host : '');
}

function setPlayerStatus(text, host = '') {
  const el = byId('ui2PlayerStatus');
  if (!el) return;
  playerStatusHost = text ? host : '';
  // The same words again are news too: clear first, so the alert speaks.
  el.textContent = '';
  if (text) setTimeout(() => { el.textContent = text; }, 30);
}

// shellOfflinePick is choosing an unreachable speaker in the preview: no
// toast across the window, a note in the speaker's own row ("Kitchen is not
// reachable, last seen 5 minutes ago. Searching again..."), and when the
// search comes back without it, "Still not reachable." with What to try.
// search is the discovery the pick started (main.js pickBox).
export function shellOfflinePick(box, search) {
  if (!state.ui2Shell || !box || !box.host) return false;
  const host = box.host;
  const name = label(box);
  const sec = typeof box.offlineSinceSec === 'number' && box.offlineSinceSec > 0 ? box.offlineSinceSec : 0;
  const ago = sec ? agoText(sec) : '';
  const text = ago ? t('ui2.state.offlinePick', { name, ago }) : t('ui2.state.offlinePickNoAgo', { name });
  rowNotes.set(host, { tone: 'busy', text, host });
  rovingHost = host;
  paintSpeakers(true);
  announceSpeakers(text);
  Promise.resolve(search).catch(() => {}).then(() => {
    const again = (state.boxes || []).find((b) => b && b.host === host);
    const note = rowNotes.get(host);
    if (!note || note.text !== text) return;
    if (again && !again.offline) {
      rowNotes.delete(host);
      paintSpeakers(true);
      announceSpeakers(t('ui2.state.backOnline', { name: label(again) }));
      return;
    }
    rowNotes.set(host, { tone: 'warn', text: t('ui2.state.stillOffline'), action: 'whatToTry', host });
    paintSpeakers(true);
    announceSpeakers(`${name}: ${t('ui2.state.stillOffline')}`);
  });
  return true;
}

// groupReport is the sidebar's "+" and "-" result (group.js, report hook):
//   ok     the speakers accepted it; the row stays pending until the zone
//          poll shows it, then "Kitchen plays along" / "Kitchen is out"
//   error  a note in the row (alert) with Try again: the same toggle, the
//          same master
//   warn   no Try again that would make it worse:
//          stale    the group changed before the edit ran and nothing was
//                   sent; the note says so, and the row's own "+" or "-"
//                   already aims at the group as it is now
//          partial  a dissolve the master did not finish: every speaker
//                   waits for the zone poll; one that left is said to be
//                   out, one still in gets the not-confirmed note with Try
//                   again, which then takes out only that one
function groupReport(r = {}) {
  const hosts = (r.hosts || []).filter(Boolean);
  if (r.tone === 'warn' && (r.kind === 'stale' || r.kind === 'partial')) {
    const now = Date.now();
    for (const h of hosts) {
      const b = (state.boxes || []).find((x) => x && x.host === h);
      rowNotes.set(h, { tone: 'warn', text: r.text || t('common.error'), kind: r.kind, host: h });
      if (r.kind === 'partial') {
        awaiting.set(h, { want: 'out', master: r.master || '', name: b ? label(b) : h, port: (r.ports && r.ports[h]) || '', at: now, partial: true });
      } else {
        awaiting.delete(h);
      }
    }
    paintSpeakers(true);
    if (r.text) announceSpeakers(r.text);
    if (r.kind === 'partial') setTimeout(() => paintSpeakers(false), CONFIRM_WITHIN_MS + 100);
    // The stale note is news about one moment: it goes after a while, unless
    // something newer took its place.
    else {
      setTimeout(() => {
        let gone = false;
        for (const h of hosts) {
          const n = rowNotes.get(h);
          if (n && n.kind === 'stale' && n.text === r.text) { rowNotes.delete(h); gone = true; }
        }
        if (gone) paintSpeakers(true);
      }, CONFIRM_WITHIN_MS);
    }
    return;
  }
  if (r.tone === 'error' || r.tone === 'warn') {
    for (const h of hosts) {
      awaiting.delete(h);
      rowNotes.set(h, {
        tone: 'error', text: r.text || t('common.error'), action: 'retry',
        master: r.master || '', port: (r.ports && r.ports[h]) || '', host: h,
      });
    }
    paintSpeakers(true);
    return;
  }
  const now = Date.now();
  const mark = (list, want) => (list || []).forEach((h) => {
    const b = (state.boxes || []).find((x) => x && x.host === h);
    rowNotes.delete(h);
    awaiting.set(h, { want, master: r.master || '', name: b ? label(b) : h, port: (r.ports && r.ports[h]) || '', at: now });
  });
  mark(r.added, 'in');
  mark(r.removed, 'out');
  paintSpeakers(true);
  // A repaint after the deadline, in case nothing else repaints then. A zone
  // round that lands repaints by itself (onZoneLive in wire).
  setTimeout(() => paintSpeakers(false), CONFIRM_WITHIN_MS + 100);
}

// confirmAwaiting checks the waiting group edits against the zone poll
// (groupEditVerdict): neither the optimistic update group.js writes at once
// nor an entry carried over from a round a speaker missed counts, only a
// round both speakers answered after the edit.
function confirmAwaiting() {
  if (!awaiting.size) return;
  const now = Date.now();
  const boxes = state.boxes || [];
  const round = lastZoneRound();
  for (const [h, w] of [...awaiting]) {
    const m = boxes.find((b) => b && b.host === w.master);
    const inGroup = !!m && groupMembersOf(m, state.zoneLive || {}, boxes).some((x) => x && x.ip === h);
    const verdict = groupEditVerdict(w, h, round, inGroup, now, { after: CONFIRM_AFTER_MS, within: CONFIRM_WITHIN_MS });
    if (verdict === 'confirmed') {
      awaiting.delete(h);
      if (w.partial) rowNotes.delete(h);
      announceSpeakers(t(w.want === 'in' ? 'ui2.state.playsAlong' : 'ui2.state.isOut', { name: w.name }));
    } else if (verdict === 'failed') {
      awaiting.delete(h);
      rowNotes.set(h, { tone: 'error', text: t('ui2.state.groupNoConfirm', { name: w.name }), action: 'retry', master: w.master, port: w.port, host: h });
    }
  }
}

// savedMemberNames names the followers a speaker says it saved, as the sidebar
// calls them (a stereo pair by its own name); without a list in the answer, the
// ones it plays with.
function savedMemberNames(box, members) {
  const boxes = state.boxes || [];
  const rows = lastSidebar ? [...lastSidebar.pinned, ...lastSidebar.others] : [];
  const list = Array.isArray(members) && members.length ? members : groupMembersOf(box, state.zoneLive || {}, boxes);
  const names = list.filter((m) => m && m.ip !== box.host).map((m) => {
    const b = boxes.find((x) => x && ((m.deviceID && x.deviceID === m.deviceID) || (m.ip && x.host === m.ip)));
    const row = b && rows.find((r) => (r.hosts || []).includes(b.host));
    return (row && (row.shownName || row.name)) || (b && label(b)) || m.name || m.ip || '';
  });
  return [...new Set(names)];
}

// rowTransportPress is a row's own Play/Pause: Pause or Resume on that row's
// host and port (a group's master, a pair's master, a single speaker), never
// through the speaker you control, which stays the one it was. On a speaker
// in standby or with nothing loaded ('wake') it is the player's own Play
// there (nowplaying.js action('wake'), sources.js powerOnFromPlay): the power
// button's "on", which wakes the speaker and brings back what it played last
// (#1920, #2433). The row waits for the speaker (settleTransport); a refusal
// is an alert in the row itself ("Kitchen did not pause: ..."), never a toast
// across the window.
function rowTransportPress(host, port, want, name) {
  if (!host || transportWait.has(host)) return;
  // The note of an earlier failed press goes with the next one.
  const old = rowNotes.get(host);
  if (old && old.kind === 'transport') rowNotes.delete(host);
  const w = { want, at: Date.now(), sent: false, sentAt: 0, name, verdict: '' };
  transportWait.set(host, w);
  lastTransportPress.set(host, w);
  paintSpeakers(true);
  const fn = want === 'pause' ? Pause
    : want === 'wake' ? (h, p) => SetBoxPower(h, p, true)
      : Resume;
  // A press that settleTransport already gave up on while the binding had
  // not answered yet, with no newer press on the row since: its late answer
  // still belongs to it.
  const lateOwn = () => !transportWait.has(host) && lastTransportPress.get(host) === w && w.verdict === 'timeout';
  Promise.resolve().then(() => fn(host, port)).then(() => {
    if (transportWait.get(host) !== w) {
      if (!lateOwn()) return;
      // Accepted after all: the press waits for the speaker again instead of
      // leaving its warning standing next to a speaker that did what it was
      // told.
      dropTransportNote(host, 'warn');
      w.verdict = '';
      transportWait.set(host, w);
    }
    w.sent = true;
    w.sentAt = Date.now();
    askWhoPlays();
    // The confirm window counts from here, so its deadline repaint does too.
    setTimeout(() => paintSpeakers(false), TRANSPORT_WITHIN_MS + 100);
    paintSpeakers(true);
  }, (err) => {
    const own = transportWait.get(host) === w;
    if (!own && !lateOwn()) return;
    if (own) transportWait.delete(host);
    // A late refusal takes the place of the "has not confirmed it yet"
    // warning: the speaker did answer, and with a no (rule 3).
    // A wake the speaker refused reads like any Play it did not take, as in
    // the player.
    const text = transportErrorText(want === 'wake' ? 'resume' : want, name, err);
    rowNotes.set(host, { tone: 'error', text, kind: 'transport', host });
    paintSpeakers(true);
    // News about one press: it goes after a while, unless something newer
    // took its place.
    setTimeout(() => {
      const n = rowNotes.get(host);
      if (n && n.kind === 'transport' && n.text === text) { rowNotes.delete(host); paintSpeakers(true); }
    }, CONFIRM_WITHIN_MS);
  });
  // A repaint once the binding should have answered, in case nothing else
  // repaints then.
  setTimeout(() => paintSpeakers(false), TRANSPORT_SEND_MS + 100);
}

function dropTransportNote(host, tone) {
  const n = rowNotes.get(host);
  if (n && n.kind === 'transport' && n.tone === tone) rowNotes.delete(host);
}

// playReadAt is when the last every-speaker round that read this speaker
// successfully started (main.js refreshBoxPlaying, state.boxPlayReadAt), 0
// when none did. A failed read marks a speaker as not playing, so a pause is
// only confirmed by a read that worked (sessionplay.js transportVerdict).
function playReadAt(host) {
  const b = (state.boxes || []).find((x) => x && x.host === host);
  const at = b && b.deviceID && state.boxPlayReadAt ? state.boxPlayReadAt[b.deviceID] : 0;
  return typeof at === 'number' ? at : 0;
}

// askWhoPlays reads every speaker's play state soon after a press instead of
// on the next 15 s round. The speaker takes a moment to report the change, so
// a second read follows. A round already in flight started before the press:
// refreshBoxPlaying then runs one more round right after it.
function askWhoPlays() {
  if (typeof deps.refreshBoxPlaying !== 'function') return;
  setTimeout(() => { try { deps.refreshBoxPlaying(); } catch (_) { /* best effort */ } }, 800);
  setTimeout(() => { try { deps.refreshBoxPlaying(); } catch (_) { /* best effort */ } }, 3000);
}

// settleTransport checks the waiting presses against the rows as the poll
// draws them now (sessionplay.js transportVerdict). Confirmed: said once
// through the sidebar's live region. Not confirmed in time: a note in the
// row, which then shows what the speaker reports. Returns whether anything
// changed, so the model is built again without the pending mark.
function settleTransport(model) {
  if (!transportWait.size) return false;
  const rows = [...(model.pinned || []), ...(model.others || [])];
  const now = Date.now();
  let changed = false;
  for (const [h, w] of [...transportWait]) {
    const row = rows.find((r) => r.host === h) || null;
    const verdict = transportVerdict(w, row && { ...row, readAt: playReadAt(h) }, now);
    if (verdict === 'wait') continue;
    transportWait.delete(h);
    w.verdict = verdict;
    changed = true;
    if (verdict === 'confirmed') {
      announceSpeakers(t(w.want === 'pause' ? 'ui2.side.paused' : 'ui2.side.resumed', { name: w.name }));
    } else if (verdict === 'timeout') {
      const text = t('ui2.side.noConfirm', { name: w.name });
      rowNotes.set(h, { tone: 'warn', text, kind: 'transport', host: h });
      announceSpeakers(text);
      setTimeout(() => {
        const n = rowNotes.get(h);
        if (n && n.kind === 'transport' && n.text === text) { rowNotes.delete(h); paintSpeakers(true); }
      }, CONFIRM_WITHIN_MS);
    }
  }
  return changed;
}

// openSpeakerCard opens Speakers > all speakers at one speaker's card, where its
// notes stand. The speaker you control stays.
function openSpeakerCard(host) {
  openSpeakers('list');
  // Once the list has painted.
  setTimeout(() => {
    const card = document.querySelector(`#view-speakers .spl-item[data-host="${CSS.escape(host)}"]`);
    const target = card && (card.querySelector('.spl-act[data-act="search"]') || card.querySelector('.spl-open'));
    if (!target) return;
    target.focus();
    card.scrollIntoView({ block: 'nearest' });
  }, 0);
}

// openSpeakerUpdate opens a speaker's page where its update waits, and starts
// nothing: the speaker you control stays, as with a row's "Update". The card
// takes the keyboard once the speaker has answered, not its button, so a held
// Enter cannot start the update.
function openSpeakerUpdate(host) {
  const page = byId('view-settings');
  const before = page && page.querySelector('.update-banner');
  if (!openSpeakers('speaker', { host, tab: 'overview', keepCurrent: true }) || !page) return;
  const from = document.activeElement;
  const show = () => {
    const card = page.querySelector('.update-banner');
    if (!card || card === before) return false;
    // The user went on meanwhile: the page does not pull them back.
    const at = document.activeElement;
    if (state.view !== 'settings' || (at && at !== from && at !== document.body)) return true;
    card.tabIndex = -1;
    card.focus({ preventScroll: true });
    card.scrollIntoView({ block: 'nearest' });
    return true;
  };
  if (show()) return;
  const seen = new MutationObserver(() => { if (show()) seen.disconnect(); });
  seen.observe(page, { subtree: true, childList: true });
  setTimeout(() => seen.disconnect(), 15000);
}

// startRowUpdate runs the update a row's "Update" button stands for
// (discussion #1587): the classic single-speaker path (update/single.js
// doBoxUpdate, with its checks, its questions and its progress), the same one
// the update card takes for one speaker and Speakers > All speakers takes for
// its "Update". The progress shows on the speaker's page, so that opens first
// on the speaker being updated, the way the update card does it: the page
// only, never a pick, so the speaker you control and its player stay as they
// were (a press on "Update" is not a press on the row). A second press while
// it is on its way does nothing, and the button says why (aria-disabled, its
// tooltip); with an update already running, doBoxUpdate itself says which one
// and starts nothing.
function startRowUpdate(btn) {
  if (rowUpdateRunning || typeof deps.doBoxUpdate !== 'function') return;
  const host = btn.dataset.updateHost || btn.dataset.host;
  const port = parseInt(btn.dataset.updatePort || btn.dataset.port, 10);
  const box = (state.boxes || []).find((b) => b && b.host === host && b.port === port)
    || (state.boxes || []).find((b) => b && b.host === host) || null;
  if (!box) return;
  if (state.otaInProgress) {
    Promise.resolve(deps.doBoxUpdate(box)).catch(() => {});
    return;
  }
  rowUpdateRunning = true;
  paintSpeakers(true);
  state.settingsBox = box;
  if (typeof deps.switchView === 'function') deps.switchView('settings');
  Promise.resolve()
    .then(() => deps.doBoxUpdate(box))
    .catch(() => {})
    .finally(() => {
      rowUpdateRunning = false;
      paintSpeakers(true);
    });
}

// wireSpeakerList handles the sidebar list, delegated, so a repaint never
// loses a handler. A row's pick button chooses the speaker you control
// (pickBox: an offline speaker explains itself and rediscovers, a Bose
// original opens the setup); its "+" or "-" is the group edit
// (toggleGroupMember, the Music view's own path), aimed at the pinned
// group's master, which the row carries in data-master.
function wireSpeakerList(root) {
  if (!root) return;
  const boxFor = (btn) => {
    const host = btn.dataset.host;
    const port = parseInt(btn.dataset.port, 10);
    return (state.boxes || []).find((b) => b && b.host === host && b.port === port) || null;
  };
  // focusRow puts the keyboard back on a row's "+" (or its pick button when
  // the "+" is gone), after the join review closed under it.
  const focusRow = (host) => {
    const find = (cls) => [...root.querySelectorAll(cls)].find((b) => b.dataset.host === host);
    const target = find('.ui2-spk-act') || find('.ui2-spk-pick');
    if (target) target.focus();
  };
  const closeJoin = (host, add) => {
    const btn = [...root.querySelectorAll('.ui2-spk-join-btn[data-join="add"]')].find((b) => b.dataset.host === host);
    joinReviewHost = '';
    rovingHost = host;
    if (add && btn && typeof deps.toggleGroupMember === 'function') {
      deps.toggleGroupMember(host, parseInt(btn.dataset.port, 10), btn.dataset.master || '', groupReport);
    }
    paintSpeakers(true);
    focusRow(host);
  };
  root.addEventListener('click', (e) => {
    if (!groupLock.doubleClick()) return;
    e.preventDefault();
    e.stopImmediatePropagation();
  }, true);
  root.addEventListener('click', (e) => {
    const join = e.target.closest('.ui2-spk-join-btn');
    if (join) {
      closeJoin(join.dataset.host, join.dataset.join === 'add');
      return;
    }
    if (e.target.closest('[data-spk-find-clear]')) {
      clearSpeakerSearch(true);
      return;
    }
    const lock = e.target.closest('.ui2-spk-lock');
    if (lock) {
      if (lock.hasAttribute('data-needs-update')) groupLock.explain(lock.dataset.host);
      else if (lock.getAttribute('aria-disabled') !== 'true') groupLock.press(lock.dataset.host, lock.getAttribute('aria-pressed') !== 'true');
      return;
    }
    const lockUpd = e.target.closest('.ui2-spk-lockupd');
    if (lockUpd) {
      openSpeakerUpdate(lockUpd.dataset.host);
      return;
    }
    const undo = e.target.closest('.ui2-spk-lockundo');
    if (undo) {
      const host = undo.dataset.host;
      groupLock.press(host, undo.dataset.want === 'fixed', { undo: true });
      // The note goes with its button: the keyboard goes to the lock.
      const again = root.querySelector('.ui2-spk-lock');
      if (again) again.focus();
      return;
    }
    const note = e.target.closest('.ui2-spk-note-act');
    if (note) {
      const host = note.dataset.host;
      rovingHost = host;
      if (note.dataset.noteAct === 'retry') {
        rowNotes.delete(host);
        if (typeof deps.toggleGroupMember === 'function') deps.toggleGroupMember(host, parseInt(note.dataset.port, 10), note.dataset.master || '', groupReport);
        paintSpeakers(true);
        const pick = [...root.querySelectorAll('.ui2-spk-pick')].find((b) => b.dataset.host === host);
        if (pick) pick.focus();
      } else if (note.dataset.noteAct === 'whatToTry') {
        openSpeakerCard(host);
      }
      return;
    }
    // "Needs attention": the speaker's card says what and offers what helps.
    // Never a pick, so the speaker you control stays.
    const why = e.target.closest('.ui2-spk-why');
    if (why) {
      rovingHost = why.dataset.host;
      openSpeakerCard(why.dataset.host);
      return;
    }
    // A row's "Update": updates that speaker, never a pick of its own.
    const upd = e.target.closest('.ui2-spk-upd');
    if (upd) {
      rovingHost = upd.dataset.host;
      startRowUpdate(upd);
      return;
    }
    // A row's own Play/Pause: never a pick, so the speaker you control stays.
    const tp = e.target.closest('.ui2-spk-tp');
    if (tp) {
      rovingHost = tp.dataset.host;
      const li = tp.closest('li');
      const nameEl = li && li.querySelector('.ui2-spk-name');
      const box = boxFor(tp);
      const name = (nameEl && (nameEl.dataset.name || nameEl.textContent)) || (box ? label(box) : tp.dataset.host);
      const want = tp.dataset.tp !== 'play' ? 'pause' : tp.dataset.wake === '1' ? 'wake' : 'resume';
      rowTransportPress(tp.dataset.host, parseInt(tp.dataset.port, 10), want, name);
      return;
    }
    const act = e.target.closest('.ui2-spk-act');
    if (act) {
      rovingHost = act.dataset.host;
      // While the speaker's edit runs, the spinner takes no click: a second
      // press inside the coalesce window cancelled the first (group.js
      // toggles), a later one raced it or undid it, since the optimistic zone
      // already shows the speaker where it is going (Jens, 2026-12-06).
      if (act.getAttribute('aria-disabled') === 'true' || groupEditsRunning().has(act.dataset.host)) return;
      // A speaker that plays something else: the first press opens the
      // review in its row (a second one closes it again), and only Add there
      // makes the edit.
      if (act.dataset.review === '1') {
        const host = act.dataset.host;
        joinReviewHost = joinReviewHost === host ? '' : host;
        paintSpeakers(true);
        const add = joinReviewHost
          ? [...root.querySelectorAll('.ui2-spk-join-btn[data-join="add"]')].find((b) => b.dataset.host === host)
          : null;
        if (add) add.focus();
        else focusRow(host);
        return;
      }
      if (typeof deps.toggleGroupMember === 'function') deps.toggleGroupMember(act.dataset.host, parseInt(act.dataset.port, 10), act.dataset.master || '', groupReport);
      return;
    }
    const pick = e.target.closest('.ui2-spk-pick');
    if (!pick) return;
    rovingHost = pick.dataset.host;
    const box = boxFor(pick);
    if (!box || typeof deps.pickBox !== 'function') return;
    Promise.resolve(deps.pickBox(box)).then(() => {
      // Wishes and Help and info have nothing about a speaker to show:
      // choosing one there opens Radio, so the main area shows the speaker you
      // just chose. Every other view stays open and follows the speaker.
      if ((state.view === 'wishes' || state.view === 'help') && state.currentBox && state.currentBox.host === box.host
        && typeof deps.switchView === 'function') deps.switchView('box');
    }).catch(() => {});
  });
  root.addEventListener('focusin', (e) => {
    const btn = e.target.closest(ROW_BUTTONS);
    if (btn) setRoving(root, btn.dataset.host);
  });
  root.addEventListener('keydown', (e) => {
    // Escape in the join review (or on the "+" that opened it) is Cancel.
    if (e.key === 'Escape' && joinReviewHost) {
      const inJoin = e.target.closest('.ui2-spk-join');
      const opener = e.target.closest('.ui2-spk-act');
      if (inJoin || (opener && opener.dataset.host === joinReviewHost)) {
        e.preventDefault();
        e.stopPropagation();
        closeJoin(joinReviewHost, false);
        return;
      }
    }
    const btn = e.target.closest(ROW_BUTTONS);
    if (!btn) return;
    const li = btn.closest('li');
    const rtl = getComputedStyle(root).direction === 'rtl';
    const toAct = rtl ? 'ArrowLeft' : 'ArrowRight';
    const toPick = rtl ? 'ArrowRight' : 'ArrowLeft';
    // Right and Left move along the row: the name, Play/Pause, "+" or "-".
    if (e.key === toAct || e.key === toPick) {
      const inRow = li ? [...li.querySelectorAll(ROW_BUTTONS)] : [];
      const next = inRow[inRow.indexOf(btn) + (e.key === toAct ? 1 : -1)];
      if (next) { e.preventDefault(); next.focus(); }
      return;
    }
    // Up, Down, Home and End move through every row, the pinned group and the
    // others as one sequence.
    const picks = [...root.querySelectorAll('.ui2-spk-pick')];
    const at = picks.indexOf(li ? li.querySelector('.ui2-spk-pick') : null);
    // Escape in a searched list clears the search and stays on the row; the
    // row is still there, since the full list holds every searched one.
    if (e.key === 'Escape' && spkQuery) {
      e.preventDefault();
      e.stopPropagation();
      clearSpeakerSearch(false);
      return;
    }
    // Up on the first row goes back to the search field above it.
    const field = searchField();
    if (e.key === 'ArrowUp' && at === 0 && field) {
      e.preventDefault();
      field.focus();
      return;
    }
    const next = rovingIndex(e.key, at, picks.length);
    if (next < 0) return;
    e.preventDefault();
    const target = picks[next];
    setRoving(root, target.dataset.host);
    target.focus();
    try { target.scrollIntoView({ block: 'nearest' }); } catch (_) { /* old engine */ }
  });
}

// searchField is the sidebar's search field while it is on screen, else null.
function searchField() {
  const box = byId('ui2SpkFind');
  return box && !box.hidden ? byId('ui2SpkQ') : null;
}

// findTerms is what one speaker can be found by besides its row's name and
// model (spksearch.js speakerTerms, pure, so vitest covers it).
function findTerms(host) {
  return speakerTerms(host, state, { label, sourceLabel: deps.sourceLabel });
}

// syncSpeakerSearch shows the field only while the list is long enough
// (spksearch.js searchShown) and returns whether it shows. When the list
// shrinks below that, a search left in it would hide speakers with no field
// to clear it from: it goes, and the keyboard moves to the list.
function syncSpeakerSearch(shown) {
  const box = byId('ui2SpkFind');
  const field = byId('ui2SpkQ');
  if (!box || !field) return false;
  // Read before hiding: a hidden field may lose focus right away (the
  // browser's focus fixup), and the keyboard would then land on the page.
  const hadFocus = document.activeElement === field;
  if (box.hidden === shown) box.hidden = !shown;
  if (!shown && (spkQuery || field.value)) {
    spkQuery = '';
    field.value = '';
    if (hadFocus) setTimeout(focusSpeakerList, 0);
  }
  return shown;
}

// clearSpeakerSearch empties the search and repaints. toField puts the
// keyboard in the field (the Clear button, which goes away with the search).
function clearSpeakerSearch(toField) {
  const field = byId('ui2SpkQ');
  spkQuery = '';
  if (field) field.value = '';
  paintSpeakers(true);
  sayFind();
  if (toField && field) field.focus();
}

// sayFind tells the live region how the search ended, once typing pauses, so
// a screen reader hears "Speakers shown: 3 of 9" and not every keystroke.
function sayFind() {
  if (findSayTimer) clearTimeout(findSayTimer);
  findSayTimer = setTimeout(() => {
    findSayTimer = null;
    if (!spkQuery) return;
    const text = searchStatusText(lastFindSearch);
    if (text) announceSpeakers(text);
  }, 600);
}

// wireSpeakerSearch: typing narrows the list on every input; Escape clears
// (and only then stops the key, so an empty field lets Escape through);
// Down goes to the first row the search left.
function wireSpeakerSearch(field) {
  if (!field) return;
  field.addEventListener('input', () => {
    spkQuery = field.value;
    paintSpeakers(true);
    sayFind();
  });
  field.addEventListener('keydown', (e) => {
    // While an input method composes (Japanese, Chinese), Down picks a
    // candidate and Escape cancels the composition: both belong to the IME,
    // not to the search. keyCode 229 is how WebKit marks such a key.
    if (e.isComposing || e.keyCode === 229) return;
    if (e.key === 'Escape' && field.value) {
      e.preventDefault();
      e.stopPropagation();
      clearSpeakerSearch(true);
      return;
    }
    if (e.key === 'ArrowDown') {
      const lists = byId('ui2SpkLists');
      const first = lists && lists.querySelector('.ui2-spk-pick');
      if (!first) return;
      e.preventDefault();
      setRoving(lists, first.dataset.host);
      first.focus();
    }
  });
}

// setRoving gives Tab to one row: its pick button and its action, and takes it
// from every other row.
function setRoving(root, host) {
  rovingHost = host || '';
  root.querySelectorAll(ROW_BUTTONS).forEach((b) => {
    b.tabIndex = b.dataset.host === rovingHost ? 0 : -1;
  });
}

// watchAppUpdateBanner keeps the app's version line inside the frame. A real
// notice (an update, a download hand-off) is a window-wide banner and goes to
// the banner region on top. Quiet ("Version ... Check for app updates") it
// waits out of sight in the sidebar's update slot (#ui2Version): the update
// check lives on Help and info, About. The slot itself always names the
// installed version in small muted text (#ui2AppVer). Only while an update is
// waiting and its notice was dismissed does it add one small line, "New app
// version available: 1.4.0", whose press brings the notice back (the quiet link's own
// path: the dismissal is cleared and the check runs again). main.js renders
// the banner as it always did; this only follows its quiet class, so every
// path that draws it (the quiet link, the full notice, the mac, deb and
// winget hand-offs) lands in the right place without touching them.
function watchAppUpdateBanner(banner, versionSlot, bannersSlot, line) {
  if (!banner || !versionSlot || !bannersSlot || typeof MutationObserver === 'undefined') return;
  // A manual check is a press inside the banner (or on the line standing in
  // for it); the notice it brings back replaces what had focus, so focus
  // follows the moved banner.
  let pressedAt = 0;
  banner.addEventListener('click', () => { pressedAt = Date.now(); });
  if (line) {
    line.addEventListener('click', () => {
      pressedAt = Date.now();
      const link = banner.querySelector('#appUpdateCheckLink');
      if (link) link.click();
      else if (typeof deps.checkAppUpdate === 'function') deps.checkAppUpdate(true);
    });
  }
  // A press on the version opens that version's release page, with its
  // "What's changed" summary, as the classic footer's version does (Jens,
  // 2026-12-21).
  const verBtn = versionSlot.querySelector('#ui2AppVer');
  if (verBtn) verBtn.addEventListener('click', () => { BrowserOpenURL(releaseNotesURL(state.appInfo)); });
  // Save diagnostic log right beside the version, at the bottom where the
  // classic footer has it, so nobody has to look for it (Jens, 2026-12-21).
  // The classic footer link's own path: every speaker, a toast with the file
  // on success, nothing on a cancelled dialog.
  const logsBtn = versionSlot.querySelector('#ui2SaveLogs');
  if (logsBtn) logsBtn.addEventListener('click', async () => {
    if (logsBtn.getAttribute('aria-disabled') === 'true') return;
    logsBtn.setAttribute('aria-disabled', 'true');
    try {
      const hosts = (state.boxes || []).map((b) => b && b.host).filter(Boolean);
      const res = await SaveDiagnosticBundle(hosts, true);
      if (res && res.savePath) showToast(t('footer.saveLogsDone', { path: res.savePath, size: Math.round((res.bytes || 0) / 1024) }));
    } catch (err) {
      showError(String(err));
    } finally {
      logsBtn.removeAttribute('aria-disabled');
    }
  });
  const place = () => {
    const quiet = banner.classList.contains('app-update-quiet');
    const target = quiet ? versionSlot : bannersSlot;
    // The line: only for an update that is waiting while its notice is not
    // on screen.
    // Put off for 7 days, the line keeps quiet as well.
    const pending = quiet && !!state.appUpdateVersion && !banner.classList.contains('hidden')
      && !updateNoticesSnoozed();
    if (line) {
      line.textContent = pending ? `${t('banner.appUpdateAvail')} ${state.appUpdateVersion}` : '';
      line.hidden = !pending;
    }
    // The installed version stays readable in the sidebar's foot at all
    // times (Jens, 2026-12-21: UI 2.0 had no version on screen unless Help
    // and info was open).
    const ver = (state.appInfo && state.appInfo.version) ? String(state.appInfo.version).replace(/^v(?=\d)/, '') : '';
    const verEl = versionSlot.querySelector('#ui2AppVer');
    if (verEl) {
      verEl.textContent = ver ? t('setup.versionLabel', { version: ver }) : '';
      verEl.setAttribute('aria-label', ver ? `${verEl.textContent}, ${t('banner.whatsNew')}` : '');
    }
    versionSlot.hidden = false;
    if (banner.parentNode === target) return;
    const active = document.activeElement;
    const hadFocus = banner.contains(active) || versionSlot.contains(active)
      || ((!active || active === document.body) && Date.now() - pressedAt < 20000);
    if (quiet) target.appendChild(banner);
    else target.insertBefore(banner, target.firstChild);
    if (!hadFocus) return;
    // The notice on top takes the keyboard; a dismissed one hands it to the
    // line that stands in for it (the quiet banner itself is out of sight).
    const f = quiet ? (pending ? line : null) : banner.querySelector('button, a[href]');
    if (f) f.focus();
  };
  new MutationObserver(place).observe(banner, { attributes: true, attributeFilter: ['class'], childList: true });
  place();
}

// syncShellNav marks the open view in the tab row and starts it at the top,
// the way a fresh tab did when the whole window scrolled. An area entry
// (Speakers) is marked on every view it stands for (data-views), and the
// area's own head follows the view too.
export function syncShellNav(view) {
  if (!state.ui2Shell) return;
  document.querySelectorAll('#ui2Tabs .ui2-nav-item[data-view]').forEach((btn) => {
    const on = btn.dataset.view === view || (btn.dataset.views || '').split(' ').includes(view);
    btn.classList.toggle('is-active', on);
    if (on) btn.setAttribute('aria-current', 'page');
    else btn.removeAttribute('aria-current');
  });
  const main = byId('ui2Main');
  if (main) {
    // The open view, for styles and tests that key on it.
    main.dataset.view = view || '';
    main.scrollTop = 0;
  }
  syncSpeakersArea(view);
  // Help and info (shell2/help): wired the first time it opens, painted on
  // every visit.
  if (view === 'help') mountHelp(byId('view-help'), deps);
  syncHelpView(view);
}

// syncShellPlayer shows the player only with a speaker to control. Without
// one its controls are hidden AND inert, so neither a click nor the keyboard
// can reach a transport that has nothing to act on, and the player says what
// to do instead.
//
// The volume, the group volume, the transport, More (the queue) and Levels
// also follow the polling scope (statusrefreshscope.js): in Setup and while a
// speaker update runs nothing keeps them in sync, so they are not on screen
// there either, and a slider never shows a level the speaker left long ago.
// What is playing stays, it is kept current there too.
//
// Phase 5: a controlled speaker that is offline is no live player either
// (its transport would only fail): the controls go, and the player says
// "Kitchen is not reachable." with Search again. Without a speaker the empty
// slot says why (searching, none found, none chosen) with the next step.
export function syncShellPlayer(hasBox = !!state.currentBox) {
  if (!state.ui2Shell) return;
  const player = byId('ui2Player');
  if (!player) return;
  const ps = playerStateModel({ currentBox: hasBox ? state.currentBox : null, boxes: state.boxes || [], discovery: discoveryNow(), label });
  const offline = ps.kind === 'offline';
  const live = !!hasBox && !offline && playerOnScreen({ view: state.view, persistentPlayer: true, otaInProgress: !!state.otaInProgress });
  const show = (sel, on) => player.querySelectorAll(sel).forEach((el) => {
    el.hidden = !on;
    el.inert = !on;
  });
  show('.ui2-player-now', !!hasBox);
  show('.ui2-player-transport, .ui2-player-more, .ui2-player-volume, .ui2-player-groupvol, .ui2-player-power', live);
  const empty = player.querySelector('.ui2-player-empty');
  if (empty) {
    empty.hidden = !!hasBox && !offline;
    paintPlayerState(empty, ps);
  }
  player.classList.toggle('is-offline', offline);
  // The error line spoke about one speaker: another one, or none, clears it.
  const curHost = hasBox && state.currentBox ? state.currentBox.host : '';
  if (playerStatusHost && playerStatusHost !== curHost) setPlayerStatus('');
  if (!live && pops.more) pops.more.close(false);
  playerLive = live;
  applyPlayerGroup();
  // A speaker that went offline (or another one chosen) takes the source
  // button with it until its line is drawn again.
  paintGoSource();
}

// syncShellGroupPanel is how group.js tells the player whether the selected
// speaker leads a group with a group volume (renderGroupControl decides it,
// from the same followers its sliders act on). A no-op without the shell.
export function syncShellGroupPanel(shown) {
  if (!state.ui2Shell) return;
  groupShown = !!shown;
  applyPlayerGroup();
}

// applyPlayerGroup is the one place that shows or hides the grouped player:
// Levels and the group look only when the player is live AND grouped. While
// grouped, the group slider takes the place of the speaker's own volume (its
// level is the first row in Levels); mute stays.
function applyPlayerGroup() {
  const player = byId('ui2Player');
  if (!player) return;
  const on = playerLive && groupShown;
  player.classList.toggle('is-grouped', on);
  player.querySelectorAll('.ui2-player-levels').forEach((el) => {
    el.hidden = !on;
    el.inert = !on;
  });
  if (!on && pops.levels && pops.levels.isOpen()) {
    const panel = byId('ui2LevelsPop');
    pops.levels.close(false);
    // Focus inside a panel that just closed would be lost: it goes back to the
    // player's own volume, which is on screen again.
    if (panel && panel.contains(document.activeElement)) {
      const vol = byId('musicVolume');
      if (vol) vol.focus();
    }
  }
}

// levelsText names who plays along with the controlled speaker, from the same
// group the sidebar pins (sidebarModel), so the two never disagree. full is
// the sentence ("Living Room + 1 more"), the button's title and the end of
// its name; short and more ("Living Room", "+1") are what the button shows, so
// a long word for "more" never cuts the name off.
function levelsText(model) {
  const cur = state.currentBox;
  if (!cur) return { full: '', short: '', more: '' };
  const name = label(cur);
  const n = model.memberCount || 0;
  if (n > 0) return { full: t('ui2.player.outputGroup', { name, n }), short: name, more: `+${n}` };
  const solo = t('ui2.player.outputSolo', { name });
  return { full: solo, short: solo, more: '' };
}

// renderShellSpeakers repaints the sidebar's speaker list from the shared
// state. Called from every place the speaker list, a speaker's live state, the
// zones or a pending group edit change; a signature of what it would draw
// skips the repaint when nothing did, so the poll paths can call it freely.
export function renderShellSpeakers(force) {
  if (!state.ui2Shell) return;
  speakersSettled = true;
  paintSpeakers(!!force);
  // The player follows the same list: an offline speaker you control loses
  // its controls, and gets them back when it answers again.
  syncShellPlayer();
  // The Speakers area reads the same state: its list and the open speaker's
  // head follow every change the sidebar does.
  refreshSpeakersArea();
  // The views that draw a state of their own (Radio) follow too.
  notifyStates();
  paintUpdateAllActions();
}

// updateAllDue is how many speakers Update all speakers would update now, the
// count the list's foot shows too (updateall.js).
function updateAllDue() {
  return updateAllCount(state.boxes || [], deps.boxNeedsUpdate);
}

// paintUpdateAllActions repaints Update all speakers in the Speakers head,
// and the sidebar's Search speakers again with it.
function paintUpdateAllActions() {
  setAreaUpdateAll(updateAllDue(), !!state.otaInProgress);
  paintSideTools();
}

// discoveryNow is main.js state.discovery, handed in through deps; null
// before the first search started (which reads as searching).
function discoveryNow() {
  if (typeof deps.discovery === 'function') return deps.discovery() || null;
  return state.discovery || null;
}

// groupEditsRunning is every sidebar row whose group edit is not done yet, as
// host -> where it takes the speaker: an edit the speakers have accepted and
// the zone poll has not shown yet ('in' or 'out', awaiting), and one that waits
// for its batch or runs (group.js; '' there, the row's "+" or "-" says it).
function groupEditsRunning() {
  const out = new Map([...awaiting].map(([h, w]) => [h, w.want || '']));
  const running = typeof deps.groupEditPendingHosts === 'function' ? deps.groupEditPendingHosts() : null;
  for (const h of running || []) out.set(h, '');
  return out;
}

function paintSpeakers(force) {
  if (!state.ui2Shell) return;
  confirmAwaiting();
  // Notes about speakers that answer again, or left the list, go.
  for (const [h, n] of [...rowNotes]) {
    const b = (state.boxes || []).find((x) => x && x.host === h);
    if (!b || (n.action === 'whatToTry' && !b.offline)) rowNotes.delete(h);
  }
  const ctx = {
    currentBox: state.currentBox,
    nowPlayState: state.nowPlayState,
    nowSource: state.nowSource,
    boxPlaying: state.boxPlaying,
    needsUpdate: deps.boxNeedsUpdate,
    cannotReachInternet: deps.boxCannotReachInternet,
    stereoPairs: stereoPairsOf(state.zoneLive || {}),
    installHolds: state.installHolds || {},
    zoneLive: state.zoneLive || {},
    pending: groupEditsRunning(),
    searching: !speakersSettled && !(state.boxes || []).length,
    // Phase 5: the empty list says why from the discovery itself.
    discovery: typeof deps.discovery === 'function' ? discoveryNow() : undefined,
    notes: rowNotes,
    nowName: state.nowName,
    nowLocation: state.nowLocation,
    boxNow: state.boxNow || {},
    review: joinReviewHost,
    lockBusy: groupLock.busy,
    lockNote: groupLock.note(),
    attention: deps.speakerAttention,
    label,
    offlineTitle: deps.offlineTitle,
    pairName: deps.pairName,
    boxPaused: state.boxPaused,
    boxPlayAction: state.boxPlayAction,
    // The version this app installs: the "Update" chip's tooltip names it.
    appVersion: (state.appInfo && state.appInfo.version) || '',
    // A row's "Update" takes no press while an update runs or one it
    // started is on its way (startRowUpdate).
    updateBusy: rowUpdateRunning || !!state.otaInProgress,
  };
  const waiting = () => new Map([...transportWait].map(([h, w]) => [h, w.want]));
  ctx.transportPending = waiting();
  let full = sidebarModel(state.boxes, ctx);
  // A row's Play/Pause press the poll has now confirmed (or given up on)
  // is no longer pending: the model again, without the mark.
  if (settleTransport(full)) {
    ctx.transportPending = waiting();
    full = sidebarModel(state.boxes, ctx);
  }
  // A lock press without an answer that did work after all: the note says so.
  if (groupLock.confirm(full.lock)) {
    ctx.lockNote = groupLock.note();
    full = sidebarModel(state.boxes, ctx);
  }
  // A review whose row no longer asks for one (the speaker stopped, joined,
  // went offline, left the list) closes by itself; "+" then acts at once.
  if (joinReviewHost && ![...full.pinned, ...full.others].some((r) => r.host === joinReviewHost && r.reviewOpen)) {
    joinReviewHost = '';
  }
  lastSidebar = full;
  const levels = levelsText(full);
  // The search (spksearch.js) only narrows what the list shows; the player's
  // Levels keep reading the whole model.
  const findShown = syncSpeakerSearch(searchShown(full));
  const model = filterSidebarModel(full, findShown ? spkQuery : '', findTerms);
  lastFindSearch = model.search;
  const sig = sidebarSignature(model, { levels, busy: stateSearchBusy() });
  if (!force && sig === lastSpeakersSig) return;
  const lists = byId('ui2SpkLists');
  // Connect by address in the empty list holds what is being typed: no
  // repaint (not even a forced one) takes it away; the next one after it
  // catches up.
  if (lists && connectBusy(lists)) return;
  // The Levels button names the group and changes its width with it, which
  // moves the group slider beside it: not while that is being dragged. The
  // release repaints (views/music/group.js endGroupDrag).
  if (state.groupVolBusy) return;
  lastSpeakersSig = sig;

  if (lists) {
    // A repaint keeps the keyboard where it was (same speaker, same button)
    // and both lists where they were scrolled to.
    const active = document.activeElement;
    const inList = !!active && lists.contains(active) && !!active.dataset && !!active.dataset.host;
    const keepHost = inList ? active.dataset.host : '';
    // On "+" or "-", or on the row's Play/Pause: the same button again (a
    // Play/Pause that left with the music falls back to the name). In the
    // join review: the same Add or Cancel, else the "+" that opened it.
    let keepCls = '';
    if (inList && active.classList.contains('ui2-spk-act')) keepCls = '.ui2-spk-act';
    else if (inList && active.classList.contains('ui2-spk-tp')) keepCls = '.ui2-spk-tp';
    else if (inList && active.classList.contains('ui2-spk-upd')) keepCls = '.ui2-spk-upd';
    else if (inList && active.classList.contains('ui2-spk-why')) keepCls = '.ui2-spk-why';
    else if (inList && active.classList.contains('ui2-spk-lock')) keepCls = '.ui2-spk-lock';
    else if (inList && active.classList.contains('ui2-spk-lockundo')) keepCls = '.ui2-spk-lockundo';
    else if (inList && active.classList.contains('ui2-spk-lockupd')) keepCls = '.ui2-spk-lockupd';
    const keepJoin = inList && active.classList.contains('ui2-spk-join-btn') ? active.dataset.join : '';
    if (keepJoin) keepCls = '.ui2-spk-act';
    // A new search starts the list at its top; a poll keeps where it was.
    const queryChanged = model.search.query !== paintedQuery;
    paintedQuery = model.search.query;
    const scrolls = [...lists.querySelectorAll(SPK_LISTS)].map((el) => el.scrollTop);
    const keepField = connectFocus(lists);
    // In place, not innerHTML: a row that did not change keeps its nodes, so
    // the tooltip the pointer rests on (the Wi-Fi symbol's, a name's) is not
    // taken away by a repaint for another row (morph.js).
    morphHTML(lists, sidebarHTML(model, { focusHost: keepHost || rovingHost }));
    restoreConnectFocus(lists, keepField);
    fitSpeakerLists(lists);
    [...lists.querySelectorAll(SPK_LISTS)].forEach((el, i) => {
      if (typeof scrolls[i] === 'number') el.scrollTop = scrolls[i];
    });
    if (queryChanged) {
      const others = lists.querySelector('.ui2-spk-scroll');
      if (others) others.scrollTop = 0;
    }
    if (keepHost) {
      const sel = (cls) => [...lists.querySelectorAll(cls)].find((b) => b.dataset.host === keepHost);
      const again = (keepJoin && sel(`.ui2-spk-join-btn[data-join="${keepJoin}"]`))
        || (keepCls && sel(keepCls)) || sel('.ui2-spk-pick');
      if (again) again.focus();
    }
    // The note of the lock stands below it, in a low window under the edge.
    const lockNote = model.lockNote ? lists.querySelector('.ui2-spk-locknote') : null;
    if (lockNote && shownLockNote !== model.lockNote) {
      shownLockNote = model.lockNote;
      lockNote.scrollIntoView({ block: 'nearest' });
    }
  }
  const text = byId('ui2LevelsText');
  if (text) text.textContent = levels.short;
  // How many more: beside the name, so a long name is cut and the number is not.
  // It follows the name in the name's own direction (dir="auto" on the line), so
  // an Arabic interface does not turn "Living Room +1" into "1+ Living Room".
  const more = byId('ui2LevelsMore');
  if (more) more.textContent = levels.more;
  const btn = byId('ui2LevelsBtn');
  if (btn) {
    if (levels.full) {
      const name = `${t('ui2.player.levels')}: ${levels.full}`;
      btn.setAttribute('aria-label', name);
      btn.title = name;
    } else {
      btn.removeAttribute('aria-label');
      btn.removeAttribute('title');
    }
  }
}

// The sidebar's list of the other speakers, which takes the height the pinned
// group leaves and is the one list cut back to a whole row. The pinned group
// is left alone: it shows every member, and a height written onto it here
// outlived the moment it was measured in, so a group of two kept scrolling in
// a sidebar with room to spare (Jens, 2026-11-29).
const SPK_LISTS = '.ui2-spk-scroll';

// fitSpeakerLists ends each list that scrolls below a whole row (endOnRow)
// and does it again whenever the speaker section changes size (a resize of
// the window, a text size change). The sidebar holds nothing else that wants
// its height since the navigation moved into the tab row (2026-11-02), so the
// section simply takes all of it; nothing is measured against anything else.
let fitWatch = null;
let fitWatched = null;
function fitSpeakerLists(lists) {
  const section = lists.closest('.ui2-spk');
  if (section && section !== fitWatched && typeof ResizeObserver === 'function') {
    if (fitWatch) fitWatch.disconnect();
    // Support STR changes the section's own height, so it is fitted in the
    // next frame: inside the callback the browser would report a loop.
    let queued = false;
    fitWatch = new ResizeObserver(() => {
      const l = byId('ui2SpkLists');
      if (l) fitRows(l);
      if (queued) return;
      queued = true;
      requestAnimationFrame(() => {
        queued = false;
        const now = byId('ui2SpkLists');
        if (now) fitSpeakerLists(now);
      });
    });
    fitWatch.observe(section);
    fitWatched = section;
  }
  fitSupport(lists);
  fitRows(lists);
}

function fitRows(lists) {
  placeWifi(lists);
  lists.querySelectorAll(SPK_LISTS).forEach(endOnRow);
  alignRowTransport(lists);
  alignRowChips(lists);
}

// placeWifi: a name wraps between its words, never inside one. Where a word does
// not fit beside the Wi-Fi symbol, the symbol gives way: to the state line of
// the row, to the free room of a main speaker's missing "-", or below the name,
// as long as the name then shows whole and takes one line. A word that fits
// nowhere leaves the symbol where it is and the name on one line with "…".
const WIFI_PLACES = ['wifi-edge', 'wifi-down'];
function placeWifi(lists) {
  const names = [...lists.querySelectorAll('.ui2-spk-row .ui2-spk-text')];
  const cut = (text) => text.scrollWidth > text.clientWidth;
  for (const text of names) {
    text.classList.remove('is-short');
    text.closest('.ui2-spk-row').classList.remove(...WIFI_PLACES);
  }
  for (const text of names.filter(cut)) {
    const li = text.closest('.ui2-spk-row');
    const height = li.offsetHeight;
    const places = li.classList.contains('has-state') ? ['wifi-down', 'wifi-edge'] : WIFI_PLACES;
    const fits = !!li.querySelector('.ui2-spk-wifi') && places.some((place) => {
      li.classList.add(place);
      const lines = text.offsetHeight / (parseFloat(getComputedStyle(text).lineHeight) || 20);
      if (!cut(text) && (li.offsetHeight <= height || lines < 1.5)) return true;
      li.classList.remove(place);
      return false;
    });
    if (!fits) text.classList.add('is-short');
  }
}

// fitSupport puts the three Support STR buttons side by side (.is-compact)
// as soon as the speakers would have to scroll with the buttons one under the
// other (Jens, 2026-12-27, on his notebook). Always measured against the tall
// card, so the answer does not depend on the look it has now. While a search
// narrows the list the card keeps its look, or it would jump with every key.
function fitSupport(lists) {
  const card = byId('ui2Support');
  if (!card || spkQuery) return;
  const scrollers = [...lists.querySelectorAll(SPK_LISTS), lists.closest('.ui2-spk'), byId('ui2SideBody')].filter(Boolean);
  const tops = scrollers.map((el) => el.scrollTop);
  const overflows = () => scrollers.some((el) => el.scrollHeight > el.clientHeight + 1);
  card.classList.remove('is-compact');
  lists.querySelectorAll(SPK_LISTS).forEach((el) => { el.style.maxHeight = ''; });
  card.classList.toggle('is-compact', overflows());
  scrollers.forEach((el, i) => { if (el.scrollTop !== tops[i]) el.scrollTop = tops[i]; });
}

// alignRowChips lays each row's "Update" and "Needs attention" button exactly
// over its chip on the row's state line (speakers.js updateButtonHTML,
// attentionButtonHTML). Where the chip
// stands depends on the name's length, the state beside it and the system's
// font, so it is measured after every paint and every resize, like the
// Play/Pause glyph above. Layout units (offsets), so the text-size zoom does
// not skew it; physical left and top, so a right-to-left list lines up too.
function alignRowChips(lists) {
  for (const btn of lists.querySelectorAll('.ui2-spk-upd, .ui2-spk-why')) {
    const pick = btn.parentElement.querySelector(':scope > .ui2-spk-pick');
    const chip = pick && pick.querySelector(btn.matches('.ui2-spk-upd') ? '[data-chip="update"]' : '[data-chip="attention"]');
    if (!chip || chip.offsetParent !== pick || !chip.offsetWidth) continue;
    btn.style.inset = `${pick.offsetTop + chip.offsetTop}px auto auto ${pick.offsetLeft + chip.offsetLeft}px`;
    btn.style.width = `${chip.offsetWidth}px`;
    btn.style.height = `${chip.offsetHeight}px`;
  }
}

// alignRowTransport puts each row's Play/Pause glyph on the middle of the
// speaker drawing it lies over (shell2.css --ui2-spk-tp-y). The drawing
// stands beside the name's first line: in the middle of a one-line row, near
// the top once the name wraps or a state line stands under it. Whether a
// name wraps depends on the system's font (CI's Linux font broke "Wohnzimmer"
// where Windows did not), which the stylesheet cannot see, so it is measured
// after every paint and every resize of the section (fitSpeakerLists). Layout
// units (offsets), so the text-size zoom does not skew it. The value goes on
// the button's style after the repaint, which resets that style to the
// markup's.
function alignRowTransport(lists) {
  for (const li of lists.querySelectorAll('.ui2-spk-row.has-tp')) {
    const tp = li.querySelector(':scope > .ui2-spk-tp');
    const pick = li.querySelector(':scope > .ui2-spk-pick');
    const icons = pick && pick.querySelector('.spk-icons');
    if (!tp || !icons || icons.offsetParent !== pick) continue;
    const y = Math.round(pick.offsetTop + icons.offsetTop + icons.offsetHeight / 2);
    if (y > 0) tp.style.setProperty('--ui2-spk-tp-y', `${y}px`);
  }
}

// endOnRow lets a scrolling list end below a whole row instead of through
// one: the height the sidebar gives it is cut back to the last row that fits
// whole (its focus ring room included); the shadow at the cut edge
// (shell2.css) says the list goes on. A list that shows every row keeps its
// height.
function endOnRow(list) {
  list.style.maxHeight = '';
  const room = list.clientHeight;
  if (list.scrollHeight <= room + 1) return;
  const top = layoutTop(list);
  const pad = 4;
  const rows = [...list.querySelectorAll('.ui2-spk-row')];
  let best = 0;
  for (let i = 0; i < rows.length; i++) {
    const bottom = layoutTop(rows[i]) - top + rows[i].offsetHeight;
    if (bottom + pad > room) break;
    // The visible box (the padding included) stops where the next row
    // starts, so not even the edge of its button shows.
    const next = rows[i + 1];
    best = next ? Math.min(bottom + pad, layoutTop(next) - top) : bottom + pad;
  }
  // content-box: the max-height counts the rows; the padding comes on top.
  if (best > 2 * pad) list.style.maxHeight = `${best - 2 * pad}px`;
}

// layoutTop is el's distance from the top of the page in layout units: the
// offset chain, which ignores scrolling and, unlike getBoundingClientRect,
// is not scaled by the text-size zoom, so it compares with offsetHeight.
function layoutTop(el) {
  let y = 0;
  for (let n = el; n; n = n.offsetParent) y += n.offsetTop;
  return y;
}

// mirrorShellBadges copies the counts the classic tab bar shows onto the
// preview: speakers due an update on the Speakers tab and on its "All
// speakers" button, groups under Speakers > Groups. The badge shows the bare
// number; its accessible name says what is counted, worded so it reads right
// for any number in every language. Groups says it in its status line
// ("Active: 2", speakers/index.js setSubnavStatus).
export function mirrorShellBadges(o = {}) {
  if (!state.ui2Shell) return;
  if (Object.prototype.hasOwnProperty.call(o, 'settingsUpdates')) {
    const el = byId('ui2SpeakersBadge');
    const n = Math.max(0, Number(o.settingsUpdates) || 0);
    if (el) {
      el.hidden = n === 0;
      el.textContent = n ? String(n) : '';
      paintBadgeName(el, n ? t('ui2.nav.updatesCount', { n }) : '');
    }
    setSpeakerUpdates(n);
    paintUpdateAllActions();
  }
  if (o.groups) setSubnavStatus('groups', o.groups);
}

function paintBadgeName(el, name) {
  if (name) {
    el.setAttribute('role', 'img');
    el.setAttribute('aria-label', name);
    el.title = name;
  } else {
    el.removeAttribute('role');
    el.removeAttribute('aria-label');
    el.removeAttribute('title');
  }
}
