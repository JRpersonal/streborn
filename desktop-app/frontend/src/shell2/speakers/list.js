// shell2/speakers/list.js: Speakers > All speakers, the list of every
// speaker in the UI 2.0 Speakers area (phase 3, #1287;
// docs/design/ui-2.0/speakers.png, middle column). Since 2026-12-06 the area
// opens on the settings of the speaker you control; the list opens from the
// "All speakers" button in the area head (with the count of speakers due an
// update), from the links that lead to one speaker's card, and in place of
// the settings when no speaker is chosen.
//
// Every speaker as one card: its name, what it is (model, STR version, the
// stereo pair or fixed group it belongs to), ONE status pill, and the actions
// that belong at list level:
//
//   - the card itself opens the speaker's page (open('speaker', { host })); a
//     Bose original opens the setup on it instead (open('add', { host }));
//   - "Update" on a speaker with an update ready: the classic single-speaker
//     path (doBoxUpdate), after opening that speaker's page, where the update
//     paints its progress (the same order as the speaker-update card);
//   - "Set up STR" on a Bose original that is reachable;
//   - on a stereo pair, "Settings of <half>" for each half (the card itself
//     opens the pair's main speaker);
//   - "Search again" on an offline speaker, in its own card, which also says
//     what happened and what to do (errors where they happen);
//   - "Check" on an offline speaker and on one whose STR stopped answering:
//     the speaker check (speakercheck.js) says why it is not answering and
//     what to try, in the card. A speaker whose STR stopped gets "Set up STR"
//     back only when the check finds its Bose firmware answering and STR
//     gone; for a speaker off the network, in another network or hung, a new
//     install cannot help;
//   - "Remove from list" on an offline speaker (speakerremove.js): the way out
//     for an entry at an address its speaker no longer has, which nothing
//     finds again across a routed network (#1852). Not on a stereo pair's
//     card, and not while an update from this app restarts the speaker.
//
// Below the cards: "Stereo pairs and groups: Set up" (open('groups')), "n need
// an update: Update all speakers" (updateAllBoxes, the classic update-all
// path, updateall.js) and "Add speaker" (open('add')).
//
// The rows are rooms.js roomItems, the very rows of the sidebar list, so the
// two never name a state differently: a stereo pair is one card, standby is
// known for the speaker you control only (the every-speaker poll reads
// playing or not, nothing more), "update ready" is boxNeedsUpdate. On top of
// them the list adds what a sidebar row has no room for: "starting up" (the
// record's strSilent marker), membership of a fixed group (the zone poll's
// permanent groups, live or stored), the version and what plays.
//
// Pure parts (pill precedence, groups, model, markup) are exported for vitest;
// the DOM work happens only inside renderSpeakerList, never at import (main.js
// imports this before the view containers exist).

import { getLocale, t } from '../../i18n/index.js';
import { escapeAttr, escapeHtml } from '../../utils.js';
import { roomItems } from '../rooms.js';
import { chipHTML, pillLabel, pillTitle, statusPillHTML, updateTitle, CHIP_LABEL_KEYS } from '../pill.js';
import { connectBusy, connectFocus, connectHTML, listStateNow, noSpeakersState, restoreConnectFocus } from '../state.js';
import { attentionItems, attentionNoteHTML, attentionSig, runAttentionAction } from '../attention.js';
import { allowsInstallAgain, checkLeadText, checkResultHTML } from '../../speakercheck.js';
import { liveRegion } from '../live.js';
import { up } from '../../boxes.js';
import { agoText } from '../../format.js';
import { canRemoveFromList, removeOutcomeText } from '../../speakerremove.js';
import { updateAllCount, updateAllTexts } from '../updateall.js';
import './list.css';

// The pills of the list, in precedence order: a card shows the first that
// holds. Not reachable first (every other fact about the speaker is stale),
// then starting up (the agent is not there yet to ask), then what kind of
// speaker it is (a Bose original, or one whose STR stopped), then what it
// does, then what it needs, then what it belongs to.
// An update from this app running on the speaker comes before all of them:
// it restarts, so it looks offline or stock for a while (#1764).
export const LIST_PILL_ORDER = Object.freeze([
  'updateRunning', 'updateFinishing', 'notReachable', 'startingUp', 'strNotRunning', 'boseOriginal',
  'playing', 'standby', 'updateReady', 'stereoPair', 'fixedGroup',
]);

// The two pills only the list draws; the others are pill.js's own.
const LIST_PILLS = Object.freeze({
  updateReady: { key: 'ui2.speakers.list.pill.updateReady', tone: 'accent' },
  fixedGroup: { key: 'ui2.speakers.list.pill.fixedGroup', tone: 'muted' },
});

const FLAG_OF = Object.freeze({
  updateRunning: 'updateRunning',
  updateFinishing: 'updateFinishing',
  notReachable: 'offline',
  startingUp: 'startingUp',
  strNotRunning: 'strNotRunning',
  boseOriginal: 'stock',
  playing: 'playing',
  standby: 'standby',
  updateReady: 'updateReady',
  stereoPair: 'stereoPair',
  fixedGroup: 'fixedGroup',
});

// listPillKind picks the one pill of a card from its flags, '' for none. A
// Bose original whose STR stopped is a repair, not a first install, so
// strNotRunning wins over boseOriginal (both come with stock set).
export function listPillKind(f) {
  if (!f) return '';
  for (const kind of LIST_PILL_ORDER) {
    if (kind === 'boseOriginal' && f.strNotRunning) continue;
    if (f[FLAG_OF[kind]]) return kind;
  }
  return '';
}

export function listPillLabel(kind) {
  return LIST_PILLS[kind] ? t(LIST_PILLS[kind].key) : pillLabel(kind);
}

// listPillTitle is the hover words of a card's pill, '' for none:
//   updateReady   which version the speaker runs and which one the app brings
//   fixedGroup    what a fixed group does, from the speaker's place in it
//   notReachable, updateRunning, updateFinishing
//                 the sidebar row's own tooltip for the speaker (rooms.js
//                 title: "Offline, last seen ..." and the update's words)
//   strNotRunning, boseOriginal
//                 the classic tile's tooltip for the same state
//
//   info  { name, update: { from, to }, role, rowTitle }
export function listPillTitle(kind, info = {}) {
  const i = info || {};
  switch (kind) {
    case 'updateReady':
      return updateTitle({ name: i.name, ...(i.update || {}) });
    case 'fixedGroup':
      if (!i.role) return '';
      return i.role.role === 'main'
        ? t('ui2.speakers.list.pill.fixedGroupMainTitle')
        : t('ui2.speakers.list.pill.fixedGroupMemberTitle', { name: i.role.main });
    case 'notReachable':
    case 'updateRunning':
    case 'updateFinishing':
      return i.rowTitle || '';
    case 'strNotRunning':
      return t('speaker.strNotRunningTooltip');
    default:
      return pillTitle(kind);
  }
}

// listPillHTML draws a card's pill; title is its hover words (listPillTitle),
// '' for none.
export function listPillHTML(kind, title = '') {
  const own = LIST_PILLS[kind];
  if (!own) return statusPillHTML(kind, { title });
  return `<span class="u-pill u-pill--${own.tone}" data-kind="${kind}"${title ? ` title="${escapeAttr(title)}"` : ''}>`
    + '<span class="u-pill-dot" aria-hidden="true"></span>'
    + `<span class="u-pill-text">${escapeHtml(t(own.key))}</span></span>`;
}

// fixedGroupRoles maps the address of every speaker in a fixed (permanent)
// group to its place in it: { role: 'main', members: [names] } on the main
// speaker, { role: 'member', main: name } on each member. Live and stored
// groups alike: the main speaker's zone answer carries `permanent`, with its
// live members while the group plays and the remembered ones while it does
// not (groups.js storedPermanentGroupsOf reads the same answer).
export function fixedGroupRoles(zoneLive, boxes, label = (b) => b.friendlyName || b.name || b.host) {
  const out = new Map();
  const list = (boxes || []).filter(Boolean);
  const boxOf = (m) => list.find((x) => x.deviceID && m.deviceID && up(x.deviceID) === up(m.deviceID))
    || list.find((x) => x.host && m.ip && x.host === m.ip) || null;
  for (const b of list) {
    if (b.kind === 'stock' || !b.deviceID || !b.host) continue;
    const e = zoneLive && zoneLive[b.deviceID];
    if (!e || !e.permanent) continue;
    const raw = (e.members || []).length ? e.members : (e.remembered || []);
    const members = raw.map((m) => ({ box: boxOf(m), name: m.name || '', ip: m.ip || '' }))
      .filter((m) => !(m.box ? m.box.host === b.host : m.ip === b.host));
    if (!members.length) continue;
    const mainName = label(b) || b.host;
    out.set(b.host, { role: 'main', members: members.map((m) => (m.box && label(m.box)) || m.name || m.ip) });
    for (const m of members) {
      const h = (m.box && m.box.host) || m.ip;
      if (h && !out.has(h)) out.set(h, { role: 'member', main: mainName });
    }
  }
  return out;
}

const ver = (v) => (v ? (/^v/i.test(String(v)) ? String(v) : `v${v}`) : '');

// speakerListModel turns the speaker records into the cards the list draws,
// in the app's own order (state.boxes), and counts the speakers waiting for an
// update.
//
//   ctx  everything roomItems reads (currentBox, nowPlayState, nowSource,
//        boxPlaying, needsUpdate, cannotReachInternet, stereoPairs, label,
//        pairName), plus
//        zoneLive     the zone poll (fixed groups)
//        nowName      what the speaker you control plays
//        appVersion   the version this app installs (the update line)
//        otaHost      the speaker an update runs on right now, '' for none
//        otaRunning   any update runs (one speaker or every speaker)
//        search       Map host -> 'busy' | 'still' (the offline cards' search)
//        checks       Map host -> 'busy' | the CheckSpeaker result (the
//                     speaker check of an offline card or of one whose STR
//                     stopped)
//        removals     Map host -> 'busy' | the words of a removal that did not
//                     happen ("Remove from list" on an offline card)
//        installHolds the speakers an update is still finishing on
export function speakerListModel(boxes, ctx = {}) {
  const list = (boxes || []).filter((b) => b && b.host);
  const label = typeof ctx.label === 'function' ? ctx.label : (b) => b.friendlyName || b.name || b.host;
  const boxOf = (h) => list.find((b) => b.host === h) || null;
  const roles = fixedGroupRoles(ctx.zoneLive || {}, list, label);
  const cur = ctx.currentBox;
  const search = ctx.search || new Map();
  const checks = ctx.checks || new Map();
  const removals = ctx.removals || new Map();
  const rows = roomItems(list, ctx).map((r) => {
    const own = r.hosts.map(boxOf).filter(Boolean);
    const pick = boxOf(r.host) || own[0] || {};
    const stock = r.kind === 'stock';
    const pair = r.kind === 'pair';
    const offline = !!r.offline;
    const startingUp = !stock && !offline && own.some((b) => b.strSilent && !b.offline);
    const chips = r.chips || [];
    const updateReady = chips.includes('update');
    const role = pair ? null : roles.get(r.host) || null;
    const updateRunning = r.pill === 'updateRunning';
    const updateFinishing = r.pill === 'updateFinishing';
    const kind = listPillKind({
      updateRunning,
      updateFinishing,
      offline,
      startingUp,
      stock,
      strNotRunning: r.pill === 'strNotRunning',
      playing: r.playing,
      standby: r.pill === 'standby',
      updateReady,
      stereoPair: pair || r.inPair,
      fixedGroup: !!role,
    });
    // What the card says under the name.
    const meta = [];
    if (pair) {
      // Its halves, unless the name already is them (a pair without a name of
      // its own); then what the halves are.
      const halves = own.map((b) => label(b) || b.host).join(' + ');
      if (r.name !== halves) meta.push(t('ui2.speakers.list.pairOf', { names: halves }));
      else meta.push([...new Set(own.map((b) => b.model).filter((m) => m && m !== 'SoundTouch'))].join(' + '));
    } else if (r.model) {
      meta.push(r.model);
    }
    if (stock) meta.push(t('ui2.speakers.list.boseOriginal'));
    else if (!pair && pick.version) meta.push(t('ui2.speakers.list.version', { version: ver(pick.version) }));
    let group = '';
    if (role && role.role === 'main') group = t('ui2.speakers.list.groupMain', { names: role.members.join(', ') });
    else if (role) group = t('ui2.speakers.list.groupMember', { name: role.main });
    // What plays: known for the speaker you control (and the group it leads).
    const controls = !!cur && r.hosts.includes(cur.host);
    const now = r.playing && controls && ctx.nowName ? String(ctx.nowName) : '';
    let action = '';
    // The speaker check of this card, for the speakers that are not
    // answering: '' (not run), 'busy', or the result.
    const checkable = offline || kind === 'strNotRunning';
    const check = checkable ? (checks.get(r.host) || '') : '';
    // An offline Bose original cannot be set up until it is found again: its
    // card offers the search (noteHTML), as the sidebar does for that row.
    // One whose STR stopped is checked first; the setup comes back when the
    // check finds STR gone from a speaker that otherwise answers.
    // A speaker an update runs or finishes on says so where its button would
    // be, and offers nothing to press (#1764).
    if (updateRunning || updateFinishing) action = 'updating';
    else if (stock && !offline && kind === 'strNotRunning') action = allowsInstallAgain(check) ? 'setup' : 'check';
    else if (stock && !offline) action = 'setup';
    else if (r.kind === 'str' && updateReady && !offline && !startingUp) {
      action = ctx.otaHost && r.hosts.includes(ctx.otaHost) ? 'updating' : 'update';
    }
    const updateLine = updateReady && !offline && ctx.appVersion && !pair
      ? t('ui2.speakers.list.updateLine', { version: ver(pick.version), next: ver(ctx.appVersion) })
      : '';
    const update = r.update ? { from: r.update.from, to: r.update.to || ctx.appVersion || '' } : null;
    const since = own.map((b) => b.offlineSinceSec).filter((n) => typeof n === 'number' && n > 0);
    // "Remove from list": only on an entry that is not reachable, never on
    // one an update from this app is restarting (speakerremove.js).
    const removable = offline && !pair && !updateRunning && !updateFinishing
      && canRemoveFromList(pick, { installHolds: ctx.installHolds });
    const removal = removable ? (removals.get(r.host) || '') : '';
    return {
      host: r.host,
      hosts: r.hosts,
      // A pair by its own name; the pill and the line below say it is a pair.
      name: r.name,
      kind: r.kind,
      current: !!r.isCurrent,
      offline,
      startingUp,
      pill: kind,
      // The chips hold next to the pill (a playing speaker can be due an
      // update); an offline speaker's facts are stale, so it shows none.
      chips: offline ? [] : chips.filter((c) => !(c === 'update' && kind === 'updateReady')),
      meta: meta.join(' · '),
      group,
      now,
      action,
      // A pair's card opens its main speaker; each half keeps a way to its
      // own settings (the classic Settings dropdown listed both).
      halves: pair ? own.map((b) => ({ host: b.host, name: label(b) || b.host })) : [],
      updateLine,
      // The versions the "Update ready" pill and the "Update" chip name.
      update,
      pillTitle: listPillTitle(kind, { name: r.name, update, role, rowTitle: r.title }),
      offlineSince: offline && since.length ? Math.min(...since) : 0,
      search: offline ? (search.get(r.host) || '') : '',
      // '' (not offered), 'offer', or 'busy' while the removal runs; removeNote
      // is why a removal did not happen (the speaker answers again, an update).
      remove: !removable ? '' : removal === 'busy' ? 'busy' : 'offer',
      removeNote: removal && removal !== 'busy' ? String(removal) : '',
      check,
      // What the check's words depend on (speakercheck.js): a Bose original
      // STR was never on, and the Portable, which cannot be unplugged.
      checkBox: checkable
        ? { kind: r.kind, strNotRunning: !!pick.strNotRunning || r.pill === 'strNotRunning', model: pick.model || r.model || '', variant: pick.variant || '' }
        : null,
    };
  });
  // The speakers the update-all path would update: reachable STR speakers
  // with an update ready (runUpdateAllBoxes leaves the offline ones out).
  const waiting = updateAllCount(list, ctx.needsUpdate);
  return { rows, waiting, updating: !!(ctx.otaRunning || ctx.otaHost) };
}

// cardState is a card's state in words: the pill and every chip.
function cardState(row) {
  return [listPillLabel(row.pill), ...row.chips.map((c) => (CHIP_LABEL_KEYS[c] ? t(CHIP_LABEL_KEYS[c]) : ''))]
    .filter(Boolean).join(', ');
}

// checkBtnHTML is the Check button of a card, "Checking..." while it runs.
function checkBtnHTML(row) {
  const busy = row.check === 'busy';
  return `<button type="button" class="u-btn u-btn--secondary spl-act" data-act="check" data-host="${escapeAttr(row.host)}"`
    + `${busy ? ' aria-disabled="true" aria-busy="true"' : ''}`
    + ` aria-label="${escapeAttr(t(busy ? 'speakerCheck.checking' : 'speakerCheck.checkLabel', { name: row.name }))}">`
    + `${escapeHtml(busy ? t('speakerCheck.checking', { name: row.name }) : t('speakerCheck.check'))}</button>`;
}

// checkFoundHTML is what the check found, under the card's note.
function checkFoundHTML(row) {
  if (!row.check || row.check === 'busy') return '';
  return `<div class="spl-note-result spk-check">${checkResultHTML(row.check, row.name, t, row.checkBox)}</div>`;
}

// removeBtnHTML is "Remove from list" on an offline card, '' where it is not
// offered.
function removeBtnHTML(row) {
  if (!row.remove) return '';
  const busy = row.remove === 'busy';
  return ` <button type="button" class="u-btn u-btn--secondary spl-act" data-act="remove" data-host="${escapeAttr(row.host)}"`
    + `${busy ? ' aria-disabled="true" aria-busy="true"' : ''}`
    + ` aria-label="${escapeAttr(t('speaker.removeFromListLabel', { name: row.name }))}">`
    + `${escapeHtml(t('speaker.removeFromList'))}</button>`;
}

function actionHTML(row) {
  const host = escapeAttr(row.host);
  if (row.action === 'check') return checkBtnHTML(row);
  if (row.action === 'setup') {
    return `<button type="button" class="u-btn u-btn--primary spl-act" data-act="setup" data-host="${host}"`
      + ` aria-label="${escapeAttr(t('ui2.speakers.list.setUpLabel', { name: row.name }))}">`
      + `${escapeHtml(t('ui2.speakers.list.setUp'))}</button>`;
  }
  if (row.action === 'update') {
    return `<button type="button" class="u-btn u-btn--primary spl-act" data-act="update" data-host="${host}"`
      + ` aria-label="${escapeAttr(t('ui2.speakers.list.updateLabel', { name: row.name }))}">`
      + `${escapeHtml(t('ui2.speakers.list.update'))}</button>`;
  }
  if (row.action === 'updating') {
    return '<span class="spl-busy spl-updating" role="status">'
      + '<span class="update-running-spin" aria-hidden="true"></span>'
      + `<span class="spl-updating-text">${escapeHtml(t('speaker.updateRunningHint'))}</span></span>`;
  }
  return '';
}

// noteHTML is the explanation a card carries for a state that needs one: an
// offline speaker (what happened, what to do, and the search), a speaker
// starting up, a Bose original whose STR stopped.
function noteHTML(row) {
  if (row.offline) {
    const busy = row.search === 'busy';
    const what = row.offlineSince
      ? t('ui2.speakers.list.offlineSince', { ago: agoText(row.offlineSince) })
      : t('ui2.speakers.list.offlineNow');
    return '<div class="spl-note">'
      + `<p class="spl-note-text"><strong>${escapeHtml(what)}</strong> ${escapeHtml(t('ui2.speakers.list.offlineWhat'))}</p>`
      + `<button type="button" class="u-btn u-btn--secondary spl-act" data-act="search" data-host="${escapeAttr(row.host)}"`
      + `${busy ? ' aria-disabled="true" aria-busy="true"' : ''}`
      + ` aria-label="${escapeAttr(t(busy ? 'ui2.speakers.list.searching' : 'ui2.speakers.list.searchLabel', { name: row.name }))}">`
      + `${escapeHtml(t(busy ? 'ui2.speakers.list.searching' : 'ui2.speakers.list.search', { name: row.name }))}</button>`
      + ` ${checkBtnHTML(row)}`
      + removeBtnHTML(row)
      + (row.search === 'still'
        ? `<p class="spl-note-result">${escapeHtml(t('ui2.speakers.list.stillOffline', { name: row.name }))}</p>`
        : '')
      + (row.removeNote ? `<p class="spl-note-result">${escapeHtml(row.removeNote)}</p>` : '')
      + checkFoundHTML(row)
      + '</div>';
  }
  if (row.startingUp) {
    return `<div class="spl-note"><p class="spl-note-text">${escapeHtml(t('ui2.speakers.list.startingUpNote'))}</p></div>`;
  }
  if (row.pill === 'strNotRunning') {
    return `<div class="spl-note"><p class="spl-note-text">${escapeHtml(t('ui2.speakers.list.strNotRunningNote'))}</p>${checkFoundHTML(row)}</div>`;
  }
  return '';
}

// halvesHTML: on a stereo pair's card, one button per half to its own page.
// attnHTML: what this speaker (and on a pair's card, either half) needs from
// you, the per-speaker side of the classic wedge and issue banners
// (attention.js), as a note on its card.
function attnHTML(row) {
  const hosts = [row.host, ...((row.halves || []).map((h) => h.host))].filter((h, i, a) => h && a.indexOf(h) === i);
  return attentionNoteHTML(hosts.flatMap((h) => attentionItems(h)));
}

function halvesHTML(row) {
  if (!row.halves || !row.halves.length) return '';
  return '<div class="spl-halves">'
    + row.halves.map((h) => `<button type="button" class="u-btn u-btn--secondary spl-act" data-act="half" data-host="${escapeAttr(h.host)}">`
      + `${escapeHtml(t('ui2.speakers.list.halfSettings', { name: h.name }))}</button>`).join('')
    + '</div>';
}

function cardHTML(row) {
  const stock = row.kind === 'stock';
  const cls = ['spl-item',
    row.current ? 'is-current' : '',
    row.offline ? 'is-offline' : '',
    stock ? 'is-stock' : '',
    row.kind === 'pair' ? 'is-pair' : ''].filter(Boolean).join(' ');
  const state = cardState(row);
  // A Bose original opens the setup, and its name says so (the sidebar's
  // own wording for the same row). An offline one cannot be set up: its card
  // searches again instead, the way the sidebar answers a pick of it. Every
  // other card is read from its words.
  // A speaker whose STR stopped answering is checked first (its action).
  const checkFirst = row.action === 'check';
  const setUp = stock && !row.offline && !checkFirst;
  const route = stock ? (row.offline ? 'search' : checkFirst ? 'check' : 'add') : 'speaker';
  const aria = setUp ? ` aria-label="${escapeAttr(t('ui2.side.rowLabelSetUp', { name: row.name, state }))}"` : '';
  const badges = listPillHTML(row.pill, row.pillTitle || '')
    + row.chips.map((c) => chipHTML(c, { name: row.name, ...(row.update || {}) })).join('');
  return `<li class="${cls}" data-host="${escapeAttr(row.host)}">`
    + '<div class="spl-card">'
    + `<button type="button" class="spl-open u-row${row.current ? ' is-selected' : ''}"`
    + ` data-host="${escapeAttr(row.host)}" data-route="${route}"${row.current ? ' aria-current="true"' : ''}${aria}>`
    + '<span class="spl-text">'
    + `<span class="spl-name">${escapeHtml(row.name)}</span>`
    + (row.meta ? `<span class="spl-meta">${escapeHtml(row.meta)}</span>` : '')
    + (row.group ? `<span class="spl-meta spl-group">${escapeHtml(row.group)}</span>` : '')
    + (row.now ? `<span class="spl-now clamp-2" title="${escapeAttr(row.now)}">${escapeHtml(t('ui2.speakers.list.nowPlaying', { title: row.now }))}</span>` : '')
    + (row.updateLine ? `<span class="spl-meta spl-update">${escapeHtml(row.updateLine)}</span>` : '')
    + '</span>'
    + (badges ? `<span class="spl-badges">${badges}</span>` : '')
    + '</button>'
    + (row.action ? `<div class="spl-actions">${actionHTML(row)}</div>` : '')
    + '</div>'
    + halvesHTML(row)
    + noteHTML(row)
    + attnHTML(row)
    + '</li>';
}

function footHTML(model) {
  const lines = [];
  lines.push('<div class="spl-foot-row">'
    + `<span class="spl-foot-text">${escapeHtml(t('ui2.speakers.list.groupsText'))}</span>`
    + `<button type="button" class="u-btn u-btn--secondary spl-act" data-act="groups" aria-label="${escapeAttr(t('ui2.speakers.list.groupsLabel'))}">`
    + `${escapeHtml(t('ui2.speakers.list.groupsAct'))}</button></div>`);
  if (model.waiting > 0) {
    // "7 need an update" beside the blue "Update all speakers" (Jens,
    // 2026-12-06: "7 warten" under "Jeden Lautsprecher aktualisieren" was
    // unclear). The same words as the area head and the sidebar (updateall.js).
    const w = updateAllTexts(model.waiting);
    lines.push('<div class="spl-foot-row">'
      + `<span class="spl-foot-text">${escapeHtml(w.due)}</span>`
      + (model.updating
        ? `<span class="spl-busy">${escapeHtml(t('ui2.speakers.list.updateRunning'))}</span>`
        : `<button type="button" class="btn btn-primary ui2-upd-all spl-act" data-act="updateAll" aria-label="${escapeAttr(w.label)}">`
          + `${escapeHtml(w.act)}</button>`)
      + '</div>');
  }
  lines.push('<div class="spl-foot-row">'
    + `<span class="spl-foot-text">${escapeHtml(t('ui2.speakers.list.addText'))}</span>`
    + `<button type="button" class="u-btn u-btn--primary spl-act" data-act="add">${escapeHtml(t('ui2.speakers.add'))}</button></div>`);
  // Phase 5: a speaker the network search cannot see (guest Wi-Fi, a VPN,
  // isolation) is added by its address, here as in the empty list.
  lines.push('<div class="spl-foot-row spl-cannot-see">'
    + `<span class="spl-foot-text">${escapeHtml(t('ui2.state.cannotSee'))}</span>`
    + `${connectHTML('splConnect')}</div>`);
  return `<div class="spl-foot">${lines.join('')}</div>`;
}

// speakerListHTML: opts.phase is where the search stands without a card
// (state.js listStateNow: searching, none or failed; none when not given),
// opts.error the failed search's message, opts.searching a search running
// while cards are shown.
export function speakerListHTML(model, opts = {}) {
  const m = Array.isArray(model) ? { rows: model, waiting: 0 } : (model || { rows: [], waiting: 0 });
  let body;
  if (m.rows.length) {
    // Every speaker unreachable: said once above the cards, which stay.
    const summary = m.rows.every((r) => r.offline)
      ? noSpeakersState('allOffline', { id: 'splOffline', actions: ['search'], level: 3 })
      : '';
    const searching = opts.searching
      ? `<p class="spl-searching" role="status">${escapeHtml(t('ui2.state.searchingTitle'))}</p>`
      : '';
    body = searching + summary + `<ul class="spl-list" aria-labelledby="ui2SpkAreaTitle">${m.rows.map(cardHTML).join('')}</ul>`;
  } else {
    // Connect by address leads to the block at the foot of the list.
    body = noSpeakersState(opts.phase || 'none', {
      id: 'splState', error: opts.error || '', actions: ['search', 'connect', 'add'], connectTarget: 'splConnect', level: 3,
    });
  }
  return body + footHTML(m);
}

let lastSig = '';
let lastCtx = {};
const wired = new WeakSet();
// The offline cards' "Search again": host -> 'busy' while the search runs,
// 'still' when it came back without the speaker. Cleared when it is back.
const search = new Map();
// The cards' speaker check: host -> 'busy' while it runs, then its result.
// Run on a click only (Check), never by a repaint. Cleared when the speaker
// answers with STR again.
const checks = new Map();
// The offline cards' "Remove from list": host -> 'busy' while it runs, then
// the words of a removal that did not happen. Cleared when the speaker is
// back, or gone from the list.
const removals = new Map();

const findBox = (host) => ((lastCtx.boxes || []).find((b) => b && b.host === host)) || null;

function repaint(root) {
  lastSig = '';
  renderSpeakerList(root, lastCtx);
}

async function searchAgain(root, host) {
  if (search.get(host) === 'busy') return;
  search.set(host, 'busy');
  repaint(root);
  try {
    if (typeof lastCtx.discoverBoxes === 'function') await lastCtx.discoverBoxes();
  } catch { /* the search reports its own errors */ }
  // Honest: "still not reachable" only from the record the search left.
  const box = findBox(host);
  if (box && box.offline) search.set(host, 'still');
  else search.delete(host);
  repaint(root);
  if (box && box.offline) announce(t('ui2.speakers.list.stillOffline', { name: (lastCtx.label && lastCtx.label(box)) || box.friendlyName || box.name || host }));
}

async function runCheck(root, host) {
  if (!host || checks.get(host) === 'busy' || typeof lastCtx.checkSpeaker !== 'function') return;
  checks.set(host, 'busy');
  repaint(root);
  let res = null;
  try { res = await lastCtx.checkSpeaker(host); } catch (e) { res = { host, verdict: '', error: String((e && e.message) || e) }; }
  checks.set(host, res || { host, verdict: '' });
  repaint(root);
  const box = findBox(host);
  const name = (box && lastCtx.label && lastCtx.label(box)) || (box && (box.friendlyName || box.name)) || host;
  announce(checkLeadText(res, name, t, box));
  // STR answers again, or a Bose original is back: the list catches up with
  // one search (the original's card then offers its setup).
  const back = !!res && (res.verdict === 'ok'
    || (allowsInstallAgain(res) && !!box && box.kind === 'stock' && !box.strNotRunning));
  if (back && typeof lastCtx.discoverBoxes === 'function') {
    try { await lastCtx.discoverBoxes(); } catch { /* the search reports its own errors */ }
  }
}

// removeFromList takes an offline speaker's entry off the list (the classic
// path, main.js removeSpeakerEntry, without its question: the card names the
// action in words). What came of it is said in the card when the entry stays,
// and announced either way.
async function removeFromList(root, host) {
  if (!host || removals.get(host) === 'busy' || typeof lastCtx.removeSpeaker !== 'function') return;
  const box = findBox(host);
  if (!box) return;
  const name = (lastCtx.label && lastCtx.label(box)) || box.friendlyName || box.name || host;
  removals.set(host, 'busy');
  repaint(root);
  let res = null;
  try { res = await lastCtx.removeSpeaker(box); } catch (e) { res = { status: 'failed', error: String((e && e.message) || e) }; }
  const text = removeOutcomeText(res, name, t);
  if (res && res.status === 'removed') removals.delete(host);
  else removals.set(host, text);
  repaint(root);
  announce(text);
}

// The list's live region: one node outside the repainted markup, created
// empty when the list first paints, so a screen reader has registered it
// before the first result is written into it.
const live = liveRegion('ui2SplLive');

function announce(text) {
  const region = live.ensure();
  // The same words twice in a row are a change too: clear first.
  region.textContent = '';
  setTimeout(() => { region.textContent = text; }, 50);
}

function onClick(root, e) {
  if (runAttentionAction(e.target)) return;
  const ctx = lastCtx;
  const act = e.target.closest('.spl-act');
  if (act) {
    if (act.getAttribute('aria-disabled') === 'true') return;
    const host = act.dataset.host || '';
    const open = typeof ctx.open === 'function' ? ctx.open : () => {};
    switch (act.dataset.act) {
      case 'groups': open('groups'); break;
      case 'add': open('add'); break;
      case 'setup': open('add', { host }); break;
      case 'half': open('speaker', { host }); break;
      case 'updateAll':
        if (typeof ctx.updateAll === 'function') ctx.updateAll();
        break;
      case 'update': {
        const box = findBox(host);
        if (!box) return;
        // The update paints its progress on the speaker's page, so open that
        // first (the speaker-update card does the same), then start it.
        open('speaker', { host });
        if (typeof ctx.doBoxUpdate === 'function') ctx.doBoxUpdate(box);
        break;
      }
      case 'search': searchAgain(root, host); break;
      case 'check': runCheck(root, host); break;
      case 'remove': removeFromList(root, host); break;
      default: break;
    }
    return;
  }
  const btn = e.target.closest('.spl-open');
  if (btn && btn.dataset.route === 'search') { searchAgain(root, btn.dataset.host); return; }
  if (btn && btn.dataset.route === 'check') { runCheck(root, btn.dataset.host); return; }
  if (btn && typeof ctx.open === 'function') ctx.open(btn.dataset.route, { host: btn.dataset.host });
}

// renderSpeakerList paints the list into root (#view-speakers). Called on
// every entry to the list and every sidebar repaint, so it repaints only when
// what it would draw changed. Delegated handler, wired once per root, so a
// repaint never loses it.
export function renderSpeakerList(root, ctx = {}) {
  if (!root) return;
  lastCtx = ctx;
  live.ensure();
  if (!wired.has(root)) {
    wired.add(root);
    root.addEventListener('click', (e) => onClick(root, e));
  }
  // A speaker that came back needs no search note any more.
  for (const h of [...search.keys()]) {
    const b = findBox(h);
    if (!b || !b.offline) search.delete(h);
  }
  // A check result is about a speaker that was not answering; once it
  // answers with STR again, the result is history.
  for (const h of [...checks.keys()]) {
    const b = findBox(h);
    if (checks.get(h) !== 'busy' && (!b || (!b.offline && !b.strNotRunning))) checks.delete(h);
  }
  // The note of a removal that did not happen goes with the speaker's return.
  for (const h of [...removals.keys()]) {
    const b = findBox(h);
    if (removals.get(h) !== 'busy' && (!b || !b.offline)) removals.delete(h);
  }
  const model = speakerListModel(ctx.boxes, { ...ctx, search, checks, removals });
  const st = listStateNow();
  const sig = JSON.stringify([model, getLocale(), st, attentionSig()]);
  if (sig === lastSig && root.firstChild) return;
  // Connect by address holds what is being typed: the repaint waits.
  if (root.firstChild && connectBusy(root)) return;
  lastSig = sig;
  const keepField = connectFocus(root);
  const active = document.activeElement;
  const inside = !!active && root.contains(active) && !!active.dataset;
  const keepHost = inside ? active.dataset.host || '' : '';
  const keepAct = inside ? active.dataset.act || '' : '';
  root.innerHTML = speakerListHTML(model, st);
  restoreConnectFocus(root, keepField);
  if (inside) {
    const sel = keepAct ? `.spl-act[data-act="${keepAct}"]` : '.spl-open';
    const again = [...root.querySelectorAll(sel)].find((b) => (b.dataset.host || '') === keepHost)
      || [...root.querySelectorAll('.spl-open')].find((b) => b.dataset.host === keepHost);
    if (again) again.focus();
  }
}
