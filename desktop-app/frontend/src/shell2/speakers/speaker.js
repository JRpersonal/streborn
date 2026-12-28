// shell2/speakers/speaker.js: Speakers > one speaker, the page of one speaker
// in the UI 2.0 preview (phase 3, #1287; docs/design/ui-2.0/speakers.png,
// right column).
//
// The page is a head (the speaker's name, model and address, its state pill
// and what it plays) and six keyboard-operable tabs: Overview, Sound, Display,
// Network, Keys and alarms, Maintenance. Display is there only on a speaker
// that has a display (routes.js speakerTabs); on one without, its sections
// sort to Sound as in the classic layout (TAB_FALLBACK), and a link to
// Display opens Sound.
//
// Which speaker: always state.settingsBox, the speaker the classic Settings
// view loads. Opening a speaker (router, open('speaker', { host })) makes it
// the speaker you control as well (lock-step, exactly what the classic
// Settings dropdown does through speakerPicked), so the page, the selected
// sidebar row and the player always name the same speaker. Choosing another
// row in the sidebar while this page is open moves the page to that speaker
// (pickBoxFromShell reloads the settings; the router repaints this head).
//
// The panels hold the classic Speaker settings, not a copy of them. The
// classic view renders every section into #settingsBody on each load
// (views/settings.js renderBoxSettings, one module per group under
// views/settings/), and each section carries a data-ui2-sec key. With the
// shell mounted, two hooks in settings.js hand that body to this page:
//
//   placeSettingsBody()        moves #settingsBody itself into the open tab's
//                              panel (and back into #view-settings when no
//                              speaker is chosen). The node is never copied
//                              and never rebuilt here, so every load, retry,
//                              reconnect banner and "speaker unreachable"
//                              panel of the classic view lands in the open
//                              tab exactly as it would in the classic layout:
//                              an offline speaker explains itself where you
//                              look, and a switch to another speaker blanks
//                              the old values the same way.
//   arrangeSpeakerSections()   after each render: sorts the sections into one
//                              wrapper per tab (SPEAKER_SECTIONS, the order
//                              below), unwraps the classic accordion groups,
//                              and adds two cards of its own: the Network
//                              summary on Overview and the hardware key repair
//                              on Keys and alarms (the classic button and its
//                              help, moved out of the Actions grid).
//
// CSS under html.ui2 (speaker.css) shows only the open tab's wrapper. Every
// section keeps its ids and its handlers. revealInSettings (views/settings/
// shared.js) opens the tab of the element it reveals (revealSpeakerTabOf), so
// "Update" next to the firmware, the Wi-Fi form and the Multi-room tab's way
// to the remote key map still land on their control.
//
// Where every classic section lives now (the checklist; the e2e spec
// desktop-ui2-speakers-page.spec.mjs walks the six tabs and finds every
// classic control in its tab):
//
//   overview     status (STR version, update, update all, USB stick, SSH
//                restart advice), speakerInfo (model, Bose firmware, device
//                id, firmware update guide), netSummary (new), phone (QR,
//                address, copy, home screen how-to), name (rename), language,
//                sources;
//   sound        volume (volume, balance, start volume), bass, levels (centre
//                and surround), resumeOnPower, battery (the Portable's charge
//                and its low-battery chime), airplay, announce;
//   display      clock (the clock on the display), displayTrack (the track,
//                and the time during playback), displayMsg, displaySplash,
//                displayNotices, arcade (the games on the display, Blockfall
//                and the others, #1173); Jens 2026-12-06: they had hidden
//                under Sound;
//   network      wifi (network, switch form, stored networks, forget),
//                region, musicLib, usServices (Pandora and iHeartRadio);
//   keys         (above the sections: the key assignment editor, keyeditor.js,
//                in a slot of its own), hwKeys (new: the "Repair speaker
//                buttons" action, taken out
//                of the classic syncKeys expert section), folderKeysFromTop
//                (library keys always start at track 1, #2488), keyMap (remote key
//                map, key actions incl. sleep, snooze and bass, webhooks; a
//                line leads to the key editor's Webhook tab for keys 1 to 6),
//                urlPreset, voice;
//   maintenance  actions (identify, save logs, support mail, restart, remove
//                a conflicting tool or cloud address, factory reset, remove
//                STR), backup, ssh, foreign (other tools' changes), restore.
//
// The classic Settings dropdown listed both halves of a stereo pair; the
// sidebar and the list show a pair as one row that opens its main speaker, so
// the head of a half's page leads to the other half (otherPairHalf).
//
// Keys and alarms carries the alarm clock (views/settings/alarms.js, #2090)
// next to the sleep and snooze key actions.
//
// Restart, remove and reset sit in Maintenance; every confirmation that acts
// on this speaker names it in the preview (shared.js confirmFor).
//
// Pure parts are exported for vitest; the DOM work happens only inside the
// render and hook functions, never at import.

import { t } from '../../i18n/index.js';
import { escapeAttr, escapeHtml } from '../../utils.js';
import { state } from '../../state.js';
import { boxIsPi } from '../../boxstate.js';
import { fixedGroupRoles, inStereoPair, pairMemberBoxes, stereoPairsOf } from '../../groups.js';
import { speakerTileState } from '../../speakertile.js';
import { chipHTML, speakerChipKinds, speakerPillKind, statusPillHTML } from '../pill.js';
import { SPEAKER_TABS, SPEAKER_TAB_LABEL_KEYS, TAB_FALLBACK, normalizeTab, speakerTabs, tabIn } from './routes.js';
import { tabIndexFor } from '../../tabrow.js';
import { connectBusy, listStateNow, noSpeakersState } from '../state.js';
import { attentionCardHTML, attentionItems, attentionSig, runAttentionAction } from '../attention.js';
import { openKeyEditorWebhook, paintKeyEditor } from './keyeditor.js';
import { closeKeyCopyReview } from '../keycopyreview.js';
import { sameBoxIdentity } from '../../groups.js';
import { paintKeyStrip } from './keystrip.js';
import './speaker.css';

const tabId = (tab) => `ui2SpkTab-${tab}`;
const panelId = (tab) => `ui2SpkPanel-${tab}`;

// SPEAKER_SECTIONS: every section of the classic Speaker settings (its
// data-ui2-sec key) and the tab it lives on, in the order the tab shows them.
// netSummary and hwKeys are the page's own cards (arrangeSpeakerSections).
// What stays on Sound is what you hear: battery's one switch is the
// low-battery chime (its charge line comes with it), AirPlay optimisation is
// about the AirPlay stream, and announce speaks a text.
export const SPEAKER_SECTIONS = Object.freeze([
  ['status', 'overview'],
  ['name', 'overview'],
  ['language', 'overview'],
  ['phone', 'overview'],
  ['speakerInfo', 'overview'],
  ['netSummary', 'overview'],
  ['sources', 'overview'],
  ['volume', 'sound'],
  ['bass', 'sound'],
  ['levels', 'sound'],
  ['resumeOnPower', 'sound'],
  ['battery', 'sound'],
  ['airplay', 'sound'],
  ['announce', 'sound'],
  ['clock', 'display'],
  ['displayTrack', 'display'],
  ['displayMsg', 'display'],
  ['displaySplash', 'display'],
  ['displayNotices', 'display'],
  ['arcade', 'display'],
  ['wifi', 'network'],
  ['region', 'network'],
  ['musicLib', 'network'],
  ['usServices', 'network'],
  ['hwKeys', 'keys'],
  ['folderKeysFromTop', 'keys'],
  ['alarms', 'keys'],
  ['sleepTimer', 'keys'],
  ['syncKeys', 'keys'],
  ['keyMap', 'keys'],
  ['urlPreset', 'keys'],
  ['voice', 'keys'],
  ['actions', 'maintenance'],
  ['backup', 'maintenance'],
  ['ssh', 'maintenance'],
  ['foreign', 'maintenance'],
  ['restore', 'maintenance'],
].map((e) => Object.freeze(e)));

// The two cards the page adds; every other key comes from the classic markup.
export const PAGE_SECTIONS = Object.freeze(['netSummary', 'hwKeys']);

// The Overview sections that make up the one "About this speaker" card
// (arrangeSpeakerSections), in the order SPEAKER_SECTIONS lists them.
export const ABOUT_SECTIONS = Object.freeze(['status', 'name', 'language']);

// The Overview sections folded away under "Technical details": facts one
// looks up now and then, not every day (#1278).
export const TECH_SECTIONS = Object.freeze(['speakerInfo', 'netSummary', 'sources']);

// Whether the fold is open. Kept here because every reload of the settings
// builds the page anew, and a fold somebody opened must not shut by itself.
let techOpen = false;

// sectionTab is the tab a section key lives on when the speaker offers tabs
// (speakerTabs; all six by default). A section nobody mapped yet (added to
// the classic view later) shows on Overview rather than nowhere, and a
// section of a tab the speaker does not have goes to that tab's fallback
// (TAB_FALLBACK: Display to Sound).
export function sectionTab(key, tabs = SPEAKER_TABS) {
  const hit = SPEAKER_SECTIONS.find(([k]) => k === key);
  const tab = hit ? hit[1] : 'overview';
  if (tabs.includes(tab)) return tab;
  return TAB_FALLBACK[tab] && tabs.includes(TAB_FALLBACK[tab]) ? TAB_FALLBACK[tab] : 'overview';
}

// speakerHead is what the head of the page says about a speaker: its name,
// and the model and address under it.
export function speakerHead(box, label) {
  if (!box) return null;
  const name = (typeof label === 'function' ? label(box) : '') || box.friendlyName || box.name || box.host;
  return { name, meta: [box.model, box.host].filter(Boolean).join(' · ') };
}

// speakerGroupLine says which fixed group the speaker belongs to, in the words
// of its card on All speakers. '' outside one.
export function speakerGroupLine(role) {
  if (!role) return '';
  return role.role === 'main'
    ? t('ui2.speakers.list.groupMain', { names: role.members.join(', ') })
    : t('ui2.speakers.list.groupMember', { name: role.main });
}

// speakerConfirmTitle is the title of a confirmation that acts on one
// speaker: in the preview it names the speaker, in the classic layout it is
// the title unchanged (views/settings/shared.js confirmFor).
export function speakerConfirmTitle(title, name) {
  if (!state.ui2Shell || !name) return title;
  return t('ui2.speakers.speaker.confirmTitle', { name, action: title });
}

// speakerStateKind is the one pill the head shows. The tile flags are the
// sidebar's (speakertile.js), so the two never disagree; a speaker whose Bose
// side answers while its agent does not yet (strSilent) is starting up, which
// the tile does not derive.
export function speakerStateKind(box, tile) {
  if (!box) return '';
  // A running update first: its restart is what makes the agent silent.
  if (tile && tile.updateRunning) return 'updateRunning';
  if (!box.offline && box.kind !== 'stock' && box.strSilent) return 'startingUp';
  return speakerPillKind(tile);
}

// speakerStateHTML: the pill, the chips (update, no internet) and what the
// speaker plays, as one line under the head.
export function speakerStateHTML(box, tile, playing) {
  if (!box) return '';
  const kind = speakerStateKind(box, tile);
  const chips = speakerChipKinds(tile).map(chipHTML).join('');
  const what = playing ? `<span class="sps-now clamp-2" title="${escapeAttr(playing)}">${escapeHtml(t('ui2.speakers.speaker.nowPlaying', { what: playing }))}</span>` : '';
  // A running update says what it means for the speaker, next to its pill
  // (#1764): it restarts, leave it alone until then.
  const busy = kind === 'updateRunning' || kind === 'updateFinishing'
    ? `<span class="sps-updating">${escapeHtml(t('speaker.updateRunningHint'))}</span>`
    : '';
  return statusPillHTML(kind) + busy + chips + what;
}

const SIGNAL_KEYS = Object.freeze({
  EXCELLENT_SIGNAL: 'signal.excellent',
  GOOD_SIGNAL: 'signal.good',
  MARGINAL_SIGNAL: 'signal.marginal',
  POOR_SIGNAL: 'signal.poor',
  NO_SIGNAL: 'signal.none',
});

// networkSummaryRows is the Overview's short answer to "how is it
// connected", from the same networkView (netview.js) the Network tab's
// section reads: [labelKey, value] rows, or a single note.
export function networkSummaryRows(nv) {
  const v = nv || {};
  if (v.kind === 'wired') {
    return { rows: [['settingsView.wlanIp', v.ip || '-']], note: 'settingsView.wlanWired' };
  }
  if (v.kind === 'wifi' || v.kind === 'wifi-unnamed') {
    const sig = SIGNAL_KEYS[v.signal] ? t(SIGNAL_KEYS[v.signal]) : (v.signal || (v.coprocessor ? t('signal.notReported') : '-'));
    return {
      rows: [
        ['settingsView.wlanSsid', v.ssid || t('settingsView.wlanSsidUnknown')],
        ['settingsView.wlanSignal', sig],
        ['settingsView.wlanIp', v.ip || '-'],
      ],
      note: '',
    };
  }
  if (v.kind === 'unknown-link') {
    return { rows: [['settingsView.netConnection', t('settingsView.netConnUnknown')], ['settingsView.wlanIp', v.ip || '-']], note: '' };
  }
  return { rows: [], note: 'settingsView.wlanNotConnected' };
}

export function networkSummaryHTML(nv) {
  const { rows, note } = networkSummaryRows(nv);
  const kv = rows.map(([k, val]) => `<div class="kv-row"><span class="kv-key">${escapeHtml(t(k))}</span>`
    + `<span class="kv-val">${escapeHtml(val)}</span></div>`).join('');
  return `<h3>${escapeHtml(t('ui2.speakers.tab.network'))}</h3>${kv}`
    + (note ? `<div class="muted small">${escapeHtml(t(note))}</div>` : '')
    + `<button type="button" class="btn btn-mini sps-to-tab" data-to-tab="network">${escapeHtml(t('ui2.speakers.speaker.netMore'))}</button>`;
}

// speakerFrameHTML is the frame built once: the head, the tab row and the
// six panels, the first tab selected. offered is the tabs the speaker has
// (speakerTabs); the others are in the row but hidden (applyTabs keeps that
// up to date when the page moves to another speaker).
export function speakerFrameHTML(tab = SPEAKER_TABS[0], offered = SPEAKER_TABS) {
  const on = tabIn(tab, offered);
  const tabs = SPEAKER_TABS.map((k) => {
    const sel = k === on;
    return `<button type="button" role="tab" class="sps-tab" id="${tabId(k)}" data-tab="${k}"`
      + ` aria-controls="${panelId(k)}" aria-selected="${sel}" tabindex="${sel ? 0 : -1}"${offered.includes(k) ? '' : ' hidden'}>`
      + `${escapeHtml(t(SPEAKER_TAB_LABEL_KEYS[k]))}</button>`;
  }).join('');
  // Overview opens with two slots of phase 5, above the settings body:
  // what this speaker needs from you (attention.js) and an update outcome
  // about it (main.js showUpdateFailureReport, speakerReportSlot).
  const slots = '<div class="sps-attn-slot" id="ui2SpkAttention" hidden></div>'
    + '<div class="sps-report hidden" id="ui2SpkReport"></div>';
  // Keys and alarms opens with the key assignment editor (keyeditor.js), in
  // a slot of its own above the settings body, so a reload of the settings
  // never takes it down.
  const keySlot = '<div class="sps-keyedit-slot" id="ui2KeyEditor"></div>';
  const lead = (k) => (k === 'overview' ? slots : (k === 'keys' ? keySlot : ''));
  const panels = SPEAKER_TABS.map((k) => `<div class="sps-panel" role="tabpanel" id="${panelId(k)}" data-tab="${k}"`
    + ` aria-labelledby="${tabId(k)}" tabindex="0"${k === on ? '' : ' hidden'}>${lead(k)}</div>`).join('');
  return '<div class="sps-head">'
    + '<div class="sps-head-text">'
    + '<h3 class="sps-name" id="ui2SpkPageName"></h3>'
    + '<p class="sps-meta" id="ui2SpkPageMeta"></p>'
    + '<p class="sps-state" id="ui2SpkPageState" hidden></p>'
    + '<p class="sps-half" id="ui2SpkPageHalf" hidden></p>'
    + `<div class="sps-none" id="ui2SpkPageNone" hidden>${escapeHtml(t('ui2.speakers.none'))}</div>`
    + '</div>'
    + '<div class="sps-head-actions" id="ui2SpkPageActions"></div>'
    + '</div>'
    + `<div class="sps-keys" role="group" id="ui2SpkKeys" aria-label="${escapeAttr(t('ui2.radio.keysTitle'))}" hidden></div>`
    + '<p class="sps-group" id="ui2SpkPageGroup" hidden></p>'
    + `<div class="sps-tabs" role="tablist" id="ui2SpkTabs">${tabs}</div>`
    + `<div class="sps-panels" id="ui2SpkPanels">${panels}</div>`;
}

// otherPairHalf is the other half of the live stereo pair box belongs to, or
// null. The sidebar and the Speakers list show a pair as one row that opens
// its main speaker, so the page itself leads to the other half: the classic
// Settings dropdown listed both, and each half has its own settings.
export function otherPairHalf(box, zoneLive, boxes) {
  if (!box) return null;
  const pair = stereoPairsOf(zoneLive || {}).find((p) => inStereoPair(box, p));
  if (!pair) return null;
  const other = pairMemberBoxes(pair, boxes).map((x) => x.box)
    .find((b) => b && b.host && b.host !== box.host);
  return other || null;
}

// tabsLabel is the tab row's accessible name: it names the speaker.
export function tabsLabel(head) {
  return head ? t('ui2.speakers.tabsLabel', { name: head.name }) : '';
}

let frameRoot = null;
// The six panels. Built with the frame, then carried into #view-settings
// (placeSettingsBody), so the open tab's settings sit in the view they belong
// to: the tab row in the area head names them (aria-controls), the view shows
// them, and everything that looks for a setting inside #view-settings still
// finds it.
let panelsEl = null;
let activeTab = SPEAKER_TABS[0];
// The tab last asked for (a click, a link, the tab kept while the sidebar
// moves the page): open whenever the speaker has it, so Display comes back on
// a speaker with a display after one without it showed Sound.
let wantedTab = SPEAKER_TABS[0];
// The tabs the speaker on the page has (speakerTabs).
let offeredTabs = SPEAKER_TABS;
let onTab = null;
let openFn = null;
let playKeyFn = null;
let pageHost = '';
let hasHead = false;
let lastState = '';
let lastHalf = '';
// The ctx of the last settings render (arrangeSpeakerSections).
let lastArrangeCtx = null;
// What the key assignment editor needs from the page: the speaker, its name
// and the music views' save paths (renderSpeakerPage).
let keyEditorCtx = null;
// Set when the page or its Keys tab was just opened (the editor reads again).
let keyEditorEntry = false;

export function currentSpeakerTab() {
  return activeTab;
}

// speakerPanel is the panel of one tab; null before the page was first
// rendered.
export function speakerPanel(tab) {
  if (!panelsEl) return null;
  return panelsEl.querySelector(`#${panelId(normalizeTab(tab))}`);
}

// selectSpeakerTab shows one tab's panel, gives that tab the Tab stop and
// carries the settings body into it. A tab the speaker does not have opens
// its fallback (tabIn: Display on a speaker without a display opens Sound).
export function selectSpeakerTab(tab, { focus = false } = {}) {
  wantedTab = normalizeTab(tab);
  const next = tabIn(wantedTab, offeredTabs);
  // Coming to Keys and alarms: the editor reads the keys again, they may have
  // changed on Radio, on the speaker or on a phone meanwhile.
  if (next === 'keys' && activeTab !== 'keys') keyEditorEntry = true;
  // A review of a copy of keys (Transfer in the "More key actions" menu by
  // the editor's keys, #2350) does not wait, unseen, on another tab.
  if (activeTab === 'keys' && next !== 'keys') closeKeyCopyReview();
  activeTab = next;
  if (!frameRoot) return;
  if (panelsEl) panelsEl.dataset.tab = activeTab;
  frameRoot.querySelectorAll('.sps-tab').forEach((b) => {
    const on = b.dataset.tab === activeTab;
    b.setAttribute('aria-selected', String(on));
    b.tabIndex = on ? 0 : -1;
    if (on && focus) b.focus();
  });
  if (panelsEl) panelsEl.querySelectorAll('.sps-panel').forEach((p) => { p.hidden = !hasHead || p.dataset.tab !== activeTab; });
  placeSettingsBody();
  paintKeyEditorSlot();
}

// applyTabs shows the tabs box has and hides the others (speakerTabs); the
// open tab is picked again by the next selectSpeakerTab. A hidden tab is out
// of the accessibility tree and of the arrow keys (wireFrame).
function applyTabs(box) {
  offeredTabs = speakerTabs(box);
  if (!frameRoot) return;
  frameRoot.querySelectorAll('.sps-tab').forEach((b) => { b.hidden = !offeredTabs.includes(b.dataset.tab); });
}

// paintKeyEditorSlot draws the key assignment editor while Keys and alarms is
// open; on the other tabs it is out of sight and asks the speaker nothing.
function paintKeyEditorSlot() {
  if (!panelsEl || activeTab !== 'keys' || !hasHead || !keyEditorCtx) return;
  paintKeyEditor(panelsEl.querySelector('#ui2KeyEditor'), { ...keyEditorCtx, reread: keyEditorEntry });
  keyEditorEntry = false;
}

// placeSettingsBody puts the classic settings body (#settingsBody) where the
// preview shows it: in the open tab's panel while a speaker is on the page,
// otherwise back in #view-settings, where its "no speaker" panel and its
// way to the setup show below the page head. A no-op without the shell, and
// when the body already sits where it belongs (so a repaint never moves the
// node that has the keyboard focus). settings.js calls it once the body
// exists (mountSettingsShell runs only on the first load of the view).
export function placeSettingsBody() {
  if (!state.ui2Shell || typeof document === 'undefined') return;
  const body = document.getElementById('settingsBody');
  const view = document.getElementById('view-settings');
  if (!body || !view) return;
  // A body rendered before the shell mounted (the preview's storage came
  // late, classic Speaker settings were open) is still the classic accordion:
  // sort it now, with the ctx of the render that built it, or every tab
  // would show all of it until the next load.
  if (hasHead && lastArrangeCtx && bodyUnsorted(body)) {
    arrangeSpeakerSections(lastArrangeCtx);
    return;
  }
  if (panelsEl && panelsEl.parentNode !== view) view.appendChild(panelsEl);
  const panel = hasHead ? speakerPanel(activeTab) : null;
  const home = panel || view;
  if (body.parentNode !== home) home.appendChild(body);
  // The classic list refresh (rediscover the speakers, then reload this one)
  // keeps its place in the page head; the speaker dropdown next to it is the
  // sidebar's job in the preview (speaker.css hides it).
  const refresh = document.getElementById('settingsRefreshBtn');
  const actions = frameRoot && frameRoot.querySelector('#ui2SpkPageActions');
  if (refresh && actions && refresh.parentNode !== actions) {
    if (!refresh.getAttribute('aria-label') && refresh.title) refresh.setAttribute('aria-label', refresh.title);
    actions.appendChild(refresh);
  }
}

// bodyUnsorted: the settings body still holds classic markup the tabs have
// not taken in (an accordion group, or a section outside every tab wrapper).
export function bodyUnsorted(body) {
  if (!body || typeof body.querySelector !== 'function') return false;
  if (body.querySelector('details.settings-group')) return true;
  return [...body.querySelectorAll('.settings-section')].some((el) => !el.closest('.sps-sec'));
}

// arrangeSpeakerSections sorts a freshly rendered settings body into the six
// tabs, the sections of a tab the speaker does not have into its fallback. Called by renderBoxSettings after its handlers are on; a no-op without
// the shell. ctx is the render's ctx ({ box, nv, ... }), kept also without the
// shell so a late mount can sort the body it finds (placeSettingsBody).
export function arrangeSpeakerSections(ctx = {}) {
  lastArrangeCtx = ctx;
  if (!state.ui2Shell || typeof document === 'undefined') return;
  const body = document.getElementById('settingsBody');
  if (!body) return;
  // A Pi speaker has no hardware keys (boxIsPi): no Keys and alarms card, and
  // its key sections leave the page with the tab.
  const showKeys = !boxIsPi(ctx.box);
  const section = (key, inner) => {
    const el = document.createElement('div');
    el.className = 'settings-section sps-own';
    el.dataset.ui2Sec = key;
    el.innerHTML = inner;
    return el;
  };
  // Keys and alarms: "Repair speaker buttons" and its help, moved (handler
  // and all) out of the classic expert section into a card of their own; the
  // emptied expert section goes.
  const sync = body.querySelector('#boxSyncPresetsBtn');
  if (sync && showKeys) {
    const home = sync.closest('[data-ui2-sec="syncKeys"]');
    const help = body.querySelector('#boxSyncPresetsHelp');
    const card = section('hwKeys', `<h3>${escapeHtml(t('ui2.speakers.speaker.hwKeysHeading'))}</h3><div class="actions-grid"></div>`);
    const grid = card.querySelector('.actions-grid');
    grid.appendChild(sync);
    if (help) grid.appendChild(help);
    if (home) home.remove();
    body.appendChild(card);
  }
  // Keys and alarms: the remote key map edits the webhooks of every key; keys
  // 1 to 6 have theirs in the key editor above too (its Webhook tab). The map
  // says so and leads there, so neither place looks like the only one.
  const keyMap = body.querySelector('[data-ui2-sec="keyMap"]');
  if (keyMap && !keyMap.querySelector('.sps-keymap-editor')) {
    const line = document.createElement('p');
    line.className = 'muted small sps-keymap-editor';
    line.innerHTML = `${escapeHtml(t('ui2.speakers.speaker.keyMapToEditor'))} `
      + `<button type="button" class="btn btn-mini sps-keymap-editor-btn">${escapeHtml(t('ui2.speakers.speaker.keyMapToEditorBtn'))}</button>`;
    line.querySelector('button').addEventListener('click', () => { openKeyEditorWebhook(); });
    const summary = keyMap.querySelector('summary');
    if (summary && summary.nextSibling) keyMap.insertBefore(line, summary.nextSibling);
    else keyMap.appendChild(line);
  }
  // Overview: the Network summary, read from the same answer the Network tab
  // shows in full.
  const net = section('netSummary', networkSummaryHTML(ctx.nv));
  net.querySelector('.sps-to-tab').addEventListener('click', () => {
    selectSpeakerTab('network', { focus: true });
    if (typeof onTab === 'function') onTab(activeTab);
  });
  body.appendChild(net);

  const wraps = {};
  for (const tab of SPEAKER_TABS) {
    const w = document.createElement('div');
    w.className = 'sps-sec';
    w.dataset.ui2Tab = tab;
    wraps[tab] = w;
  }
  const tabs = speakerTabs(ctx.box);
  for (const [key, own] of SPEAKER_SECTIONS) {
    const el = body.querySelector(`[data-ui2-sec="${key}"]`);
    if (!el) continue;
    // The key sections go with the Keys and alarms tab a Pi speaker lacks.
    if (own === 'keys' && !tabs.includes('keys')) {
      el.remove();
      continue;
    }
    wraps[sectionTab(key, tabs)].appendChild(el);
  }
  // A section without a place yet still shows, on Overview.
  body.querySelectorAll('.settings-section').forEach((el) => {
    if (!el.closest('.sps-sec')) wraps[sectionTab(el.dataset.ui2Sec, tabs)].appendChild(el);
  });
  // Overview: what one sees and sets is one card, "About this speaker" (its
  // software and update state, its name, its language). The sections inside
  // are the same nodes, moved whole (ids, handlers, data-ui2-sec), so
  // everything that finds, reveals or reports in one of them still does;
  // speaker.css takes their own card look away inside this one. Outdated Bose
  // firmware needs something from the owner, so its section then belongs to
  // this card and not to the fold below.
  const needsFirmware = !!wraps.overview.querySelector('#fwUpdateBanner');
  const inAbout = (key) => ABOUT_SECTIONS.includes(key) || (needsFirmware && key === 'speakerInfo');
  const facts = [...wraps.overview.children].filter((el) => inAbout(el.dataset.ui2Sec));
  if (facts.length) {
    const about = document.createElement('section');
    about.className = 'sps-about';
    about.setAttribute('aria-labelledby', 'ui2SpkAboutTitle');
    about.innerHTML = `<h3 class="sps-about-title" id="ui2SpkAboutTitle">${escapeHtml(t('ui2.speakers.speaker.aboutHeading'))}</h3>`;
    wraps.overview.insertBefore(about, facts[0]);
    for (const el of facts) about.appendChild(el);
  }
  // Overview: the technical facts, closed until asked for. The summary names
  // what is inside, so nobody has to open it to find out.
  const tech = [...wraps.overview.children].filter((el) => TECH_SECTIONS.includes(el.dataset.ui2Sec));
  if (tech.length) {
    const fold = document.createElement('details');
    fold.className = 'sps-tech';
    fold.id = 'ui2SpkTech';
    fold.open = techOpen;
    const inside = ['settingsView.firmwareLabel', 'ui2.speakers.tab.network', 'settingsView.sourcesHeading'].map((k) => t(k)).join(' · ');
    fold.innerHTML = `<summary><span class="sps-tech-title">${escapeHtml(t('ui2.speakers.speaker.techHeading'))}</span>`
      + ` <span class="sps-tech-inside">${escapeHtml(inside)}</span></summary>`
      + '<div class="sps-tech-body"></div>';
    fold.addEventListener('toggle', () => { if (fold.isConnected) techOpen = fold.open; });
    const inner = fold.querySelector('.sps-tech-body');
    for (const el of tech) inner.appendChild(el);
    // The USB stick row joins them while there is nothing to do about it
    // (views/settings/status.js fills the slot).
    const stick = document.createElement('div');
    stick.id = 'ui2StickSlot';
    (inner.querySelector('[data-ui2-sec="speakerInfo"]') || inner.firstElementChild).appendChild(stick);
    wraps.overview.appendChild(fold);
  }
  // The accordion groups are empty now; the tabs replace them.
  body.querySelectorAll('details.settings-group').forEach((d) => d.remove());
  for (const tab of SPEAKER_TABS) body.appendChild(wraps[tab]);
  placeSettingsBody();
}

// speakerReportSlot is the place in host's Overview where the preview shows
// an update outcome about that speaker (main.js ui2ReportHost), or null when
// the page is not built. The slot remembers the speaker: on another speaker's
// page it stays out of sight (paintSlots), and it is back on this one.
export function speakerReportSlot(host) {
  if (!state.ui2Shell || !panelsEl || !host) return null;
  const slot = panelsEl.querySelector('#ui2SpkReport');
  if (!slot) return null;
  slot.dataset.host = host;
  // In sight only on this speaker's own page (paintSlots keeps it so).
  slot.hidden = !(state.settingsBox && state.settingsBox.host === host);
  return slot;
}

let lastAttnSig = '';
// paintSlots shows the Overview's attention card for the speaker on the page,
// and its update report only on the page of the speaker it is about.
function paintSlots(box, label) {
  if (!panelsEl) return;
  const host = (box && box.host) || '';
  const report = panelsEl.querySelector('#ui2SpkReport');
  if (report) report.hidden = !host || report.dataset.host !== host;
  const slot = panelsEl.querySelector('#ui2SpkAttention');
  if (!slot) return;
  const items = attentionItems(host);
  const name = box ? ((typeof label === 'function' && label(box)) || box.friendlyName || box.name || box.host) : '';
  const sig = `${host}|${name}|${attentionSig()}|${items.length}`;
  if (sig === lastAttnSig) return;
  lastAttnSig = sig;
  const hadFocus = slot.contains(document.activeElement) ? document.activeElement : null;
  const keep = hadFocus ? hadFocus.dataset.attn : '';
  slot.innerHTML = attentionCardHTML(items, name);
  slot.hidden = !items.length;
  if (keep) {
    const again = slot.querySelector(`.attn-act[data-attn="${keep}"]`) || slot.querySelector('.sps-attn-head');
    if (again) {
      if (!again.matches('button')) again.tabIndex = -1;
      again.focus();
    }
  }
}

// revealSpeakerTabOf opens the tab that holds el (revealInSettings: a control
// another place points at). False when the page does not hold it.
export function revealSpeakerTabOf(el) {
  if (!state.ui2Shell || !el || typeof el.closest !== 'function') return false;
  const wrap = el.closest('.sps-sec[data-ui2-tab]');
  if (!wrap) return false;
  if (wrap.dataset.ui2Tab !== activeTab) {
    selectSpeakerTab(wrap.dataset.ui2Tab);
    if (typeof onTab === 'function') onTab(activeTab);
  }
  return true;
}

function wireFrame(root) {
  const half = root.querySelector('#ui2SpkPageHalf');
  if (half) {
    half.addEventListener('click', (e) => {
      const b = e.target.closest('.sps-half-btn');
      if (b && typeof openFn === 'function') openFn('speaker', { host: b.dataset.host });
    });
  }
  const keys = root.querySelector('#ui2SpkKeys');
  if (keys) {
    keys.addEventListener('click', (e) => {
      const b = e.target.closest('.sps-key');
      if (!b) return;
      const slot = Number(b.dataset.slot);
      if (b.classList.contains('is-empty')) {
        if (typeof openFn === 'function') openFn('speaker', { host: pageHost, key: { slot, mode: 'find' } });
      } else if (typeof playKeyFn === 'function') playKeyFn(slot);
    });
  }
  const tabs = root.querySelector('#ui2SpkTabs');
  if (!tabs) return;
  tabs.addEventListener('click', (e) => {
    const b = e.target.closest('.sps-tab');
    if (!b) return;
    selectSpeakerTab(b.dataset.tab);
    if (typeof onTab === 'function') onTab(activeTab);
  });
  tabs.addEventListener('keydown', (e) => {
    const b = e.target.closest('.sps-tab');
    if (!b) return;
    const list = [...tabs.querySelectorAll('.sps-tab:not([hidden])')];
    const rtl = getComputedStyle(tabs).direction === 'rtl';
    const next = tabIndexFor(e.key, list.indexOf(b), list.length, rtl);
    if (next < 0) return;
    e.preventDefault();
    // Automatic activation: the panels are cheap to show.
    selectSpeakerTab(list[next].dataset.tab, { focus: true });
    if (typeof onTab === 'function') onTab(activeTab);
  });
}

// tileOf is the sidebar's view of this speaker (speakertile.js), from the
// shared state and the checks the router hands in.
function tileOf(box, ctx) {
  return speakerTileState(box, {
    currentBox: state.currentBox,
    nowPlayState: state.nowPlayState,
    nowSource: state.nowSource,
    boxPlaying: state.boxPlaying || {},
    needsUpdate: ctx.needsUpdate,
    cannotReachInternet: ctx.cannotReachInternet,
    stereoPairs: stereoPairsOf(state.zoneLive || {}),
  });
}

// renderSpeakerPage builds the frame on first use and then only updates the
// head for the speaker in ctx.box and the tab ctx.tab asks for.
export function renderSpeakerPage(root, ctx = {}) {
  if (!root) return;
  onTab = ctx.onTab || null;
  openFn = ctx.open || null;
  if (frameRoot !== root || !root.querySelector('#ui2SpkTabs')) {
    if (panelsEl) {
      // Never take the settings body down with the old frame.
      const body = document.getElementById('settingsBody');
      const view = document.getElementById('view-settings');
      if (body && view && panelsEl.contains(body)) view.appendChild(body);
      panelsEl.remove();
    }
    root.innerHTML = speakerFrameHTML(ctx.tab || wantedTab, speakerTabs(ctx.box));
    frameRoot = root;
    panelsEl = root.querySelector('#ui2SpkPanels');
    lastState = '';
    lastHalf = '';
    lastAttnSig = '';
    wireFrame(root);
    const attn = panelsEl && panelsEl.querySelector('#ui2SpkAttention');
    if (attn) attn.addEventListener('click', (e) => { runAttentionAction(e.target); });
  }
  const head = speakerHead(ctx.box, ctx.label);
  hasHead = !!head;
  applyTabs(ctx.box);
  keyEditorCtx = head ? { box: ctx.box, name: head.name, deps: ctx.keyEditor || null } : null;
  if (ctx.entry) keyEditorEntry = true;
  const name = root.querySelector('#ui2SpkPageName');
  const meta = root.querySelector('#ui2SpkPageMeta');
  const stateLine = root.querySelector('#ui2SpkPageState');
  const none = root.querySelector('#ui2SpkPageNone');
  const tabs = root.querySelector('#ui2SpkTabs');
  if (name) { name.textContent = head ? head.name : ''; name.hidden = !head; }
  if (meta) { meta.textContent = head ? head.meta : ''; meta.hidden = !head || !head.meta; }
  if (stateLine) {
    const box = ctx.box;
    const tile = head ? tileOf(box, ctx) : null;
    const playing = head && tile.playing && tile.isCurrent ? (state.nowName || '') : '';
    const html = head ? speakerStateHTML(box, tile, playing) : '';
    if (html !== lastState) { stateLine.innerHTML = html; lastState = html; }
    stateLine.hidden = !html;
  }
  const half = root.querySelector('#ui2SpkPageHalf');
  if (half) {
    const other = head ? otherPairHalf(ctx.box, state.zoneLive, state.boxes) : null;
    const otherName = other ? ((typeof ctx.label === 'function' && ctx.label(other)) || other.friendlyName || other.name || other.host) : '';
    const sig = other ? `${other.host}|${otherName}` : '';
    if (sig !== lastHalf) {
      lastHalf = sig;
      half.innerHTML = other
        ? `<button type="button" class="u-btn u-btn--secondary sps-half-btn" data-host="${escapeAttr(other.host)}">`
          + `${escapeHtml(t('ui2.speakers.speaker.otherHalf', { name: otherName }))}</button>`
        : '';
    }
    half.hidden = !other;
  }
  playKeyFn = ctx.playKey || null;
  pageHost = head ? ctx.box.host : '';
  // The keys belong to the speaker you control, which the page's speaker is.
  paintKeyStrip(root.querySelector('#ui2SpkKeys'), !!head && !ctx.box.offline && offeredTabs.includes('keys') && sameBoxIdentity(state.currentBox, ctx.box));
  const group = root.querySelector('#ui2SpkPageGroup');
  if (group) {
    const line = head ? speakerGroupLine(fixedGroupRoles(state.zoneLive || {}, state.boxes || [], ctx.label).get(ctx.box.host)) : '';
    if (group.textContent !== line) group.textContent = line;
    group.hidden = !line;
  }
  paintSlots(head ? ctx.box : null, ctx.label);
  if (none) {
    none.hidden = !!head;
    if (!head) paintPageState(none);
  }
  if (tabs) {
    tabs.hidden = !head;
    if (head) tabs.setAttribute('aria-label', tabsLabel(head));
  }
  selectSpeakerTab(ctx.tab || wantedTab);
}

// paintPageState is the page without a speaker (phase 5): no speaker on the
// network yet (searching, none found, the search failed: Search again,
// Connect by address, Add speaker), or speakers but none chosen (the way to
// the sidebar's list and to All speakers). Repainted only when it changed,
// and never under somebody typing an address.
function paintPageState(el) {
  const has = (state.boxes || []).some((b) => b && b.host);
  const st = listStateNow();
  const html = has
    ? noSpeakersState('noneChosen', { id: 'spsState', body: t('ui2.state.pageChoose'), actions: ['allSpeakers', 'list'], level: 3 })
    : noSpeakersState(st.phase, { id: 'spsState', error: st.error, actions: ['search', 'connect', 'add'], level: 3 });
  if (el.dataset.sig === html || connectBusy(el)) return;
  el.dataset.sig = html;
  el.innerHTML = html;
}
