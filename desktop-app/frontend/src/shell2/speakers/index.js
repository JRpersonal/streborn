// shell2/speakers/index.js: the router of the UI 2.0 Speakers area (phase 3,
// #1287; docs/UI-2.0.md, "Navigation, current and new").
//
// One tab, Speakers, and four places under it (routes.js):
//
//   speaker  one speaker, five tabs                   view 'settings' (speaker.js)
//   list     every speaker with its state             view 'speakers' (list.js)
//   groups   stereo pairs and fixed groups            view 'multiroom' (groups.js)
//   add      the setup wizard (phase 4, #1288)        view 'setup' (../setup/wizard.js)
//
// A route is a view: opening one calls the app's own switchView, so the
// classic lifecycle of each view (the settings load and reconnect loop, the
// Multi-room live poll and its stop on leaving, the setup drive scan) runs
// exactly as in the classic layout. On top of the view sits the area head
// (#ui2SpkArea, markup.js): the title, the "All speakers" button and the tab
// row Speaker settings / Groups / Add speaker, and on the speaker route the
// speaker's page head and tabs.
//
// The Speakers entry opens the settings of the speaker you control
// (openSpeakersHome), the list only when there is none; the list hangs under
// the Settings tab and opens from "All speakers" (Jens, 2026-12-06).
//
// The sidebar speaker list and the Speakers area answer different questions.
// A sidebar row chooses the speaker you control (phase 1, unchanged); "+" and
// "-" there choose who plays along. The settings of a speaker live on its
// page, Speakers > one speaker, which always shows the speaker you control:
// opening a speaker from the list makes it the controlled one (lock-step, the
// classic Settings dropdown does the same), and choosing another sidebar row
// while the page is open moves the page with it (pickBoxFromShell reloads the
// settings, renderShellSpeakers repaints the head through refreshSpeakersArea).
//
// Routing API:
//   openSpeakers(route = 'list', { host, tab })  go to a place; host picks the
//       speaker for 'speaker' (a Bose original goes to 'add' instead) and the
//       setup target for 'add'; tab picks the speaker page's tab. On
//       'speaker', key { slot, mode } opens Keys and alarms with that key
//       chosen in the key editor ('find' or 'favorites'). Returns false (and
//       does nothing) without the preview shell.
//   speakersRoute()            { route, host, tab } of what is on screen; route
//                              is '' outside the area.
//   syncSpeakersArea(view)     mount.js syncShellNav: shows or hides the head,
//                              marks the row, renders the route's part.
//   refreshSpeakersArea()      mount.js renderShellSpeakers: repaints the open
//                              part from the shared state.
//   openSpeakersHome()         the Speakers entry and the Settings tab: the
//                              speaker you control, else the list.
//   initSpeakersArea(frame, deps)  mount.js wire(): the mount deps (switchView,
//                              speakerPicked, getBoxLabel, boxNeedsUpdate, ...).
//   setSubnavStatus(route, o)  mount.js mirrorShellBadges: the short line under
//                              Groups ({ n, stored, tip }).
//   setSpeakerUpdates(n)       mount.js mirrorShellBadges: the count of
//                              speakers due an update on "All speakers".
//   setAreaUpdateAll(n, run)   mount.js paintUpdateAllActions: Update all
//                              speakers in the head (updateall.js).
//
// The row of places is a row of tabs, the one Music services has (tabrow.js):
// a click or Left / Right / Home / End opens the place at once, one Tab stop
// in the row, the place of the route (and Settings on the list) selected and
// underlined.
//
// Nothing here runs without the shell (every entry checks state.ui2Shell),
// and nothing touches the DOM at import.

import { state } from '../../state.js';
import { labelVia } from '../../boxes.js';
import { stereoPairsOf } from '../../groups.js';
import { t } from '../../i18n/index.js';
import { markTabs, paintTabState, wireTabRow } from '../../tabrow.js';
import {
  homeRoute, routeOfView, ROUTE_VIEW, SPEAKER_ROUTES, normalizeTab, subnavIds, subnavSelected, subnavStatus,
} from './routes.js';
import { renderSpeakerList } from './list.js';
import { currentSpeakerTab, renderSpeakerPage } from './speaker.js';
import { aimKeyEditor } from './keyeditor.js';
import { mountGroups } from './groups.js';
import { paintSetupWizard } from '../setup/wizard.js';
import { paintUpdateAll } from '../updateall.js';
import './speakers.css';

let deps = {};
let frameRoot = null;
// A tab asked for by openSpeakers, applied on the next paint of the page.
let wantTab = '';
// The speaker Add speaker was opened on (a Bose original's "Set up STR"),
// handed to the wizard's Find step on the next paint.
let wantAddHost = '';

const byId = (id) => (frameRoot && frameRoot.querySelector(`#${id}`))
  || (typeof document !== 'undefined' ? document.getElementById(id) : null);
const label = (b) => labelVia(deps.getBoxLabel, b);
const findBox = (host) => (state.boxes || []).find((b) => b && b.host === host) || null;

export function initSpeakersArea(frame, d = {}) {
  deps = d;
  frameRoot = frame || null;
  const all = frame && frame.querySelector('#ui2SpkAll');
  if (all) all.addEventListener('click', () => openSpeakers('list'));
  // Update all speakers in the head: the classic update-all path, with its
  // pre-scan, notes and confirmation (update/all.js), as in the list's foot.
  const upd = frame && frame.querySelector('#ui2SpkUpdAllBtn');
  if (upd) {
    upd.addEventListener('click', () => {
      if (upd.getAttribute('aria-disabled') === 'true') return;
      if (typeof deps.updateAllBoxes === 'function') deps.updateAllBoxes();
    });
  }
  const nav = frame && frame.querySelector('#ui2SpkSubnav');
  if (!nav) return;
  wireTabRow(nav, '.spa-sub[data-route]', (b, { key }) => {
    if (!key) { openPlace(b.dataset.route); return; }
    // From the keyboard: a click, so the setup wizard's guard against leaving
    // a running install (setup/wizard.js leaveGuard) asks first as it does
    // for the mouse. The focus follows only when the place did open.
    b.click();
    if (subnavSelected(b.dataset.route, routeOfView(state.view))) b.focus();
  });
}

// openPlace opens a tab of the row: Settings is the speaker you control.
function openPlace(route) {
  if (route === 'speaker') openSpeakersHome();
  else openSpeakers(route);
}

// openSpeakersHome is where the Speakers entry leads: the settings of the
// speaker you control, the list when there is none (none found yet, only
// Bose originals). The speaker page keeps the tab it showed last, unless
// tab names one (Help and info's pointer to Maintenance).
export function openSpeakersHome({ tab = '' } = {}) {
  const route = homeRoute(state.currentBox);
  return route === 'speaker'
    ? openSpeakers('speaker', { host: state.currentBox.host, tab })
    : openSpeakers('list');
}

// setSubnavStatus paints the short line under Groups from the count its badge
// used to show: o is { n, stored, tip } (routes.js subnavStatus); tip is the
// longer explanation shown on hover.
export function setSubnavStatus(route, o = {}) {
  const st = subnavStatus(route, o);
  paintTabState(byId(subnavIds(route).state), {
    text: st.key ? t(st.key, { n: st.n }) : st.text,
    tone: st.tone,
    title: st.key ? (o.tip || '') : '',
  });
}

// paintHomeStatus names, under Settings, the speaker whose settings it opens:
// the one on the page while it is open, else the one you control.
function paintHomeStatus(route) {
  const box = (route === 'speaker' && state.settingsBox) || state.currentBox;
  setSubnavStatus('speaker', { name: box && box.kind !== 'stock' ? label(box) : '' });
}

// setSpeakerUpdates shows on "All speakers" how many speakers are due an
// update: the list is where "Update every speaker" is. The badge shows the
// bare number, its accessible name says what is counted.
export function setSpeakerUpdates(n) {
  const el = byId('ui2SpkAllBadge');
  if (!el) return;
  const k = Math.max(0, Number(n) || 0);
  el.hidden = k === 0;
  el.textContent = k ? String(k) : '';
  if (k) {
    const name = t('ui2.nav.updatesCount', { n: k });
    el.setAttribute('role', 'img');
    el.setAttribute('aria-label', name);
    el.title = name;
  } else {
    el.removeAttribute('role');
    el.removeAttribute('aria-label');
    el.removeAttribute('title');
  }
}

// setAreaUpdateAll paints Update all speakers in the head: n speakers due an
// update (updateall.js updateAllCount, the list's own count), running while
// an update runs. Hidden at 0.
export function setAreaUpdateAll(n, running) {
  const btn = byId('ui2SpkUpdAllBtn');
  paintUpdateAll({
    wrap: byId('ui2SpkUpdAll'),
    btn,
    act: btn && btn.querySelector('.ui2-upd-all-act'),
    due: btn && btn.querySelector('.ui2-upd-all-due'),
  }, n, running);
}

export function speakersRoute() {
  const route = routeOfView(state.view);
  const box = route === 'speaker' ? state.settingsBox : null;
  return { route, host: box ? box.host : '', tab: route === 'speaker' ? currentSpeakerTab() : '' };
}

export function openSpeakers(route = 'list', opts = {}) {
  if (!state.ui2Shell || typeof deps.switchView !== 'function') return false;
  let r = SPEAKER_ROUTES.includes(route) ? route : 'list';
  const box = opts.host ? findBox(opts.host) : null;
  if (r === 'speaker' && opts.host && !box) r = 'list';
  // A Bose original has no STR settings yet: its place is the setup.
  if (r === 'speaker' && box && box.kind === 'stock') r = 'add';
  if (r === 'speaker') {
    if (opts.tab) wantTab = normalizeTab(opts.tab);
    // A key to change, from a hold on a Radio key: the Keys tab's editor
    // opens on it (keyeditor.js aimKeyEditor).
    if (opts.key && box) {
      wantTab = 'keys';
      aimKeyEditor({ host: box.host, slot: opts.key.slot, mode: opts.key.mode });
    }
    if (box) {
      const prev = state.settingsBox;
      // Lock-step, as the classic Settings dropdown: the page's speaker is the
      // one you control (speakerPickedInTab), unless the caller only shows
      // another one's page (keepCurrent: the sidebar's way to an update).
      if (!opts.keepCurrent && typeof deps.speakerPicked === 'function') deps.speakerPicked(box);
      else state.settingsBox = box;
      // The same reset the Settings picker's own change does: the previous
      // speaker's reconnect loop must not run on against the new one, from
      // whichever view the page is opened (the list, Groups, the page itself).
      if (state.settingsBox !== prev) stopSettingsReconnect();
    }
  } else if (r === 'add' && box) {
    // The setup opens on this speaker (a stock one: the network install).
    if (typeof deps.speakerPicked === 'function') deps.speakerPicked(box);
    wantAddHost = box.host;
  }
  // Always through switchView, also for the view already open: the same as
  // clicking the open tab in the classic layout (it loads the settings again,
  // redraws the setup picker, repaints Multi-room).
  deps.switchView(ROUTE_VIEW[r]);
  return true;
}

// stopSettingsReconnect ends the settings view's reconnect loop (its count and
// its pending retry). The next load of the page starts it from zero.
function stopSettingsReconnect() {
  if (!state.settingsReconnect) return;
  if (state.settingsReconnect.timer) clearTimeout(state.settingsReconnect.timer);
  state.settingsReconnect = null;
}

// syncSpeakersArea shows the area head on the four routes and paints the
// route's part. Called from syncShellNav on every view switch.
export function syncSpeakersArea(view) {
  if (!state.ui2Shell) return;
  // Off the speaker page, its reconnect loop has nobody to show its banner
  // to: stop it rather than keep polling an unreachable speaker from behind
  // another view. Coming back loads the page again (switchView).
  if (view !== 'settings') stopSettingsReconnect();
  const area = byId('ui2SpkArea');
  if (!area) return;
  const route = routeOfView(view);
  area.hidden = !route;
  area.dataset.route = route;
  // The list selects Settings: it is where another speaker's settings are
  // chosen, and the tab leads back to the speaker you control.
  const nav = byId('ui2SpkSubnav');
  markTabs(nav, '.spa-sub[data-route]', (b) => subnavSelected(b.dataset.route, route));
  if (nav && route) {
    // The selected tab controls the view on screen, and that view is its tab
    // panel (the list under Settings).
    const sel = nav.querySelector('.spa-sub[aria-selected="true"]');
    const panel = byId(`view-${view}`);
    if (sel && panel) {
      sel.setAttribute('aria-controls', panel.id);
      panel.setAttribute('role', 'tabpanel');
      panel.setAttribute('aria-labelledby', sel.id);
    }
  }
  const all = byId('ui2SpkAll');
  if (all) {
    if (route === 'list') all.setAttribute('aria-current', 'page');
    else all.removeAttribute('aria-current');
  }
  if (route) paintHomeStatus(route);
  const page = byId('ui2SpkPage');
  if (page) page.hidden = route !== 'speaker';
  paintRoute(route, true);
}

export function refreshSpeakersArea() {
  if (!state.ui2Shell) return;
  const route = routeOfView(state.view);
  if (!route) return;
  paintHomeStatus(route);
  paintRoute(route);
}

// entry is true when the route was just opened (syncSpeakersArea), false on a
// repaint from the shared state.
function paintRoute(route, entry = false) {
  if (route === 'list') {
    renderSpeakerList(byId('view-speakers'), {
      boxes: state.boxes || [],
      currentBox: state.currentBox,
      label,
      open: openSpeakers,
      needsUpdate: deps.boxNeedsUpdate,
      cannotReachInternet: deps.boxCannotReachInternet,
      zoneLive: state.zoneLive || {},
      boxPlaying: state.boxPlaying || {},
      offlineTitle: deps.offlineTitle,
      pairName: deps.pairName,
      // What the list's cards read beyond the sidebar rows (list.js).
      nowPlayState: state.nowPlayState,
      nowSource: state.nowSource,
      nowName: state.nowName,
      stereoPairs: stereoPairsOf(state.zoneLive || {}),
      appVersion: (state.appInfo && state.appInfo.version) || '',
      otaHost: (state.otaInProgress && state.otaTargetHost) || '',
      otaRunning: !!state.otaInProgress,
      doBoxUpdate: deps.doBoxUpdate,
      updateAll: deps.updateAllBoxes,
      discoverBoxes: deps.discoverBoxes,
      // The Check action of a card whose speaker is not answering.
      checkSpeaker: deps.checkSpeaker,
      // "Remove from list" on a card whose speaker is not reachable.
      removeSpeaker: deps.removeSpeaker,
      installHolds: state.installHolds || {},
    });
  } else if (route === 'speaker') {
    const tab = wantTab;
    wantTab = '';
    renderSpeakerPage(byId('ui2SpkPage'), {
      box: state.settingsBox || null,
      tab: tab || undefined,
      label,
      // The way to the other half of a stereo pair.
      open: openSpeakers,
      // The head's state pill reads the sidebar's own checks.
      needsUpdate: deps.boxNeedsUpdate,
      cannotReachInternet: deps.boxCannotReachInternet,
      // The music views' save paths the Keys tab's assignment editor reuses,
      // and whether the page was just opened (the editor reads the keys again).
      keyEditor: deps.keyEditor,
      entry,
    });
  } else if (route === 'groups') {
    mountGroups({ root: byId('view-multiroom'), open: openSpeakers, label });
  } else if (route === 'add') {
    const host = entry ? wantAddHost : '';
    if (entry) wantAddHost = '';
    paintSetupWizard(byId('view-setup'), {
      entry,
      host,
      label,
      open: openSpeakers,
      discoverBoxes: deps.discoverBoxes,
    });
  }
}
