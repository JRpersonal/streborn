// views/spotifyui2.js: the UI 2.0 preview's part of the Spotify view (#1286).
//
// Two cards at the top of the Spotify section of the Music services view
// (spotify.js), drawn only while the preview shell is
// mounted (spotify.js asks shell2Mounted() before it calls in here), so the
// current layout never sees them:
//
//   - "How a playlist gets onto a key": the way in two or three steps, and,
//     while the selected speaker plays from Spotify, what it is and a button to
//     its keys. The card used to have a key picker of its own; the keys are on
//     the Radio view, and one way to save is easier to learn (Jens, 2026-12-27).
//   - The Spotify accounts of the household (spotifyaccountsmodel.js): one row
//     per account with whether it plays, where it is missing, and an x that
//     takes it off, from the same /spotify/info read the Music view polls.
//
// Everything else of the view (how to play, the steps, quality, copying the
// login, the notes) stays below, unchanged.

import { $, escapeHtml, escapeAttr, confirmWarn, showError, showToast } from '../utils.js';
import { t } from '../i18n/index.js';
import { state } from '../state.js';
import { labelOf, strBoxes } from '../boxes.js';
import { ForgetSpotifyLogin, GetPresets, SpotifyNowPlaying, SpotifyStoredLogins, isMissingBinding } from '../api.js';
import { keysKnownFor, readSpeakerKeys, speakersNeedingKeys } from './spotifykeysknown.js';
import { pairUnitName } from '../groups.js';
import { pairDisplayName } from '../stereoNames.js';
import { boxPresetRows } from '../presetrows.js';
import { accountRow, spotifyPlaying, syncOptionLabel, syncSources, syncWarning } from './spotifyui2model.js';
import { spotifyAccountsModel } from './spotifyaccountsmodel.js';
import { noteSpotifyInfo } from './music/keyblocks.js';
import { loadPresets } from './music/presets.js';
import { blockedHelpHTML, blockedReasonsFromReply } from '../spotifyrefused.js';
import { installRefusalSupport } from '../spotifyrefusedsupport.js';
import { listStateNow, noSpeakersState } from '../shell2/state.js';
import { openSpeakers } from '../shell2/speakers/index.js';

let deps = { strBoxes: () => [] };

let keysSig = '';
let ticker = null;
// stored is the account id of each speaker's stored login, blocked what each
// speaker says Spotify blocks (host to id to why); both by host, outside the
// rows, so no account id ever sits in a row. rows are the speakers for the
// heading of the view (spotifyui2model.js accountRow), model the accounts.
let accounts = { rows: null, model: null, busy: false, gen: 0, stored: {}, blocked: {}, all: 'none' };

const hostKey = (b) => (b ? `${b.host}:${b.port}` : '');

// speakerName is the selected speaker as the sidebar names it. Half of a live
// stereo pair is named as the pair, "Kitchen (stereo)", never as the half the
// app happens to address (#1587). The ticker repaints every second, so a pair
// name still being looked up shows on the next tick.
function speakerName(box) {
  if (!box) return '';
  const known = ((deps.strBoxes ? deps.strBoxes() : []) || []).find((b) => b.host === box.host && b.port === box.port);
  const label = (b) => labelOf(b === box && known ? known : b);
  const pair = pairUnitName(box, state.zoneLive, state.boxes, (p) => pairDisplayName(p), label);
  return pair ? t('ui2.side.pairName', { name: pair }) : label(box);
}

export function spotifyUi2Markup() {
  return `
    <div class="sp2" id="sp2Root">
      <section class="u-card sp2-card" id="sp2Keys" aria-labelledby="sp2KeysTitle"></section>
      <section class="u-card sp2-card" id="sp2Accounts" aria-labelledby="sp2AcctTitle"></section>
    </div>`;
}

// renderSpotifyUi2 paints both cards and reads fresh: the selected speaker's
// keys and the logins of every speaker. Called on every visit of the view.
export function renderSpotifyUi2(d) {
  deps = { ...deps, ...(d || {}) };
  if (!$('sp2Root')) return;
  paintKeys(true);
  paintAccounts();
  refreshAccounts();
  // The Music view keeps the keys current only while it is open; a hardware
  // save or another app can have changed them since.
  if (state.currentBox) loadPresets().then(() => paintKeys(false)).catch(() => {});
  startTicker();
}

// Somebody who connects another account in the Spotify app with this page open
// saw the old one until the next visit (#1587). So the logins are asked again
// while the page is open: without the "Checking" state, and only when a repaint
// takes nothing away from the user (an open fold, the keyboard focus).
const ASK_AGAIN_S = 15;
let sinceAsked = 0;

function maySilentlyRefresh() {
  const root = $('sp2Accounts');
  return !!root && !accounts.busy && document.visibilityState !== 'hidden'
    && !root.contains(document.activeElement) && !root.querySelector('details[open]');
}

// startTicker follows the shared state while the view is open: the status poll
// keeps what plays current on every view of the shell, and a speaker picked in
// the sidebar changes whose keys these are. That reads state only; the logins
// are asked again every ASK_AGAIN_S seconds.
function startTicker() {
  if (ticker) return;
  ticker = setInterval(() => {
    if (state.view !== 'spotify' || !$('sp2Root')) {
      clearInterval(ticker);
      ticker = null;
      return;
    }
    paintKeys(false);
    if (++sinceAsked >= ASK_AGAIN_S && maySilentlyRefresh()) refreshAccounts({ quiet: true });
  }, 1000);
}

// ---------- how a playlist gets onto a key ----------

function keysModel() {
  const box = state.currentBox;
  return { box, key: hostKey(box), name: speakerName(box), now: spotifyPlaying(state), twice: !!box && boxPresetRows(box, state.presets) >= 2 };
}

function paintKeys(force) {
  const root = $('sp2Keys');
  if (!root) return;
  const m = keysModel();
  const sig = JSON.stringify([m.key, m.name, m.now, m.twice]);
  if (!force && sig === keysSig) return;
  keysSig = sig;
  const active = document.activeElement;
  const keep = active && root.contains(active) ? active.id : '';
  root.innerHTML = keysHTML(m);
  const again = keep ? root.querySelector(`#${keep}`) : null;
  if (again) again.focus();
  const show = root.querySelector('#sp2ShowKeys');
  if (show) show.addEventListener('click', showKeys);
}

function kindLabel(kind) {
  return t(kind ? `ui2.spotify.kind.${kind}` : 'ui2.spotify.kind.other');
}

// keysHTML says how a playlist gets onto a key: started on the entry ending in
// (STR), the only one the speaker can save from, then a key held. The speaker
// and its remote take a hold of about three seconds (holdsave.go), the keys of
// the Radio view one of about one. Keys 7 to 12 only on a speaker that has
// them (tapholdsave.go).
function keysHTML(m) {
  const title = `<h4 class="sp2-title" id="sp2KeysTitle">${escapeHtml(t('ui2.spotify.howTitle'))}</h4>`;
  if (!m.box) {
    // Phase 5: no speaker yet (Add speaker), or speakers but none chosen.
    const has = strBoxes(state.boxes).some((b) => b.host);
    const st = listStateNow();
    const stock = (state.boxes || []).some((b) => b && b.kind === 'stock');
    let card;
    if (has) card = noSpeakersState('noneChosen', { id: 'sp2KeysState', body: t('ui2.spotify.noSpeaker'), level: 5 });
    else if (stock) card = noSpeakersState('none', { id: 'sp2KeysState', title: t('ui2.state.noStrTitle'), body: t('speaker.stockTooltip'), actions: ['setup'], level: 5 });
    else card = noSpeakersState(st.phase, { id: 'sp2KeysState', error: st.error, actions: ['add'], level: 5 });
    return `${title}${card}`;
  }
  const steps = [
    t('ui2.spotify.howStart', { name: m.name }),
    t('ui2.spotify.howHold', { radio: t('ui2.nav.radio') }),
    ...(m.twice ? [t('ui2.spotify.howTwice', { twice: t('preset.row2.tabTwice') })] : []),
  ];
  return `${title}
    <ol class="sp-steps sp2-steps">${steps.map((s) => `<li>${escapeHtml(s)}</li>`).join('')}</ol>
    ${m.now.playing ? playingHTML(m) : ''}`;
}

// playingHTML is the line about what the selected speaker plays from Spotify,
// its name leading to its page there, and the way to the keys it can go on.
function playingHTML(m) {
  const what = m.now.name || t('ui2.spotify.unnamed');
  const mark = '\u0001';
  const [before, after = ''] = t('ui2.spotify.playingOn', { name: m.name, title: mark }).split(mark);
  const link = m.now.url
    ? `<a href="#" class="now-link" id="sp2NowLink" data-url="${escapeAttr(m.now.url)}" title="${escapeAttr(t('status.openInSpotify'))}">${escapeHtml(what)}</a>`
    : escapeHtml(what);
  return `<div class="sp2-now">
      <span class="u-pill u-pill--ok"><span class="u-pill-dot" aria-hidden="true"></span>${escapeHtml(t('ui2.spotify.playingPill'))}</span>
      <span class="sp2-now-text">${escapeHtml(before)}${link}${escapeHtml(after)}<span class="sp2-muted"> · ${escapeHtml(kindLabel(m.now.kind))}</span></span>
      <button type="button" class="u-btn u-btn--secondary" id="sp2ShowKeys">${escapeHtml(t('ui2.spotify.howShowKeys'))}</button>
    </div>`;
}

// showKeys opens the Radio view with its keys in sight and the keyboard on
// them: on the grid itself, which stays while its keys are drawn anew.
function showKeys() {
  deps.switchView('box');
  const keys = $('presets');
  if (!keys) return;
  if (typeof keys.scrollIntoView === 'function') keys.scrollIntoView({ block: 'center' });
  keys.tabIndex = -1;
  keys.focus({ preventScroll: true });
}

// ---------- accounts ----------

// keysKnownFor (spotifykeysknown.js) is a speaker's keys for naming the
// accounts Spotify blocks there by the keys that play with them: the selected
// speaker's, and every other speaker's the accounts list read.
export { keysKnownFor };

// refreshAccounts asks every STR speaker for its Spotify login, all at once,
// offline ones excepted. The answers also feed the names a preset tile draws.
export async function refreshAccounts({ quiet = false } = {}) {
  const gen = ++accounts.gen;
  sinceAsked = 0;
  const boxes = ((deps.strBoxes ? deps.strBoxes() : []) || []).map((b) => {
    const live = (state.boxes || []).find((x) => x && x.host === b.host && x.port === b.port);
    return { ...b, offline: !!(live && live.offline) };
  });
  if (!quiet) {
    accounts.busy = true;
    paintAccounts();
  }
  // Whose login each speaker keeps, asked alongside: a speaker that is not
  // signed in right now names no account in its own answer. An app without
  // the call, or a failed one, leaves the rows as they were before it.
  const online = boxes.filter((b) => !b.offline).map((b) => ({ host: b.host, port: b.port, name: b.name }));
  const storedAsk = online.length
    ? Promise.resolve().then(() => SpotifyStoredLogins(online)).catch(() => [])
    : Promise.resolve([]);
  const replies = await Promise.allSettled(boxes.map((b) => (b.offline ? Promise.resolve(null) : SpotifyNowPlaying(b.host, b.port))));
  // The keys of each speaker that reports a blocked account, read once here,
  // so its accounts without a known name are named by their keys on every
  // speaker of the list, not only the selected one (#2318).
  if (gen === accounts.gen) await readSpeakerKeys(speakersNeedingKeys(boxes, replies), GetPresets);
  const stored = {};
  // Every login each speaker keeps, from an agent that can list them (all);
  // an older agent names only the one it plays with.
  const names = { ...(state.spotifyAccountNames || {}) };
  const held = {};
  let newer = 0;
  let older = 0;
  for (const s of (await storedAsk) || []) {
    if (s && s.host && s.account) stored[s.host] = String(s.account);
    if (s && s.host && s.all) {
      held[s.host] = Array.isArray(s.accounts) ? s.accounts : [];
      for (const l of held[s.host]) if (l && l.account && l.name && !names[l.account]) names[l.account] = l.name;
      newer++;
    } else if (s && s.host) older++;
  }
  if (gen !== accounts.gen) return accounts.rows;
  accounts.stored = stored;
  accounts.all = !newer ? 'none' : (older ? 'some' : 'every');
  replies.forEach((r, i) => {
    const np = r.status === 'fulfilled' ? r.value : null;
    if (np && np.accountNames && typeof np.accountNames === 'object') Object.assign(names, np.accountNames);
    // Each speaker's answer also marks its keys whose account is blocked (#2353).
    noteSpotifyInfo(boxes[i].host, np);
  });
  state.spotifyAccountNames = names;
  const blocked = {};
  boxes.forEach((b, i) => { if (replies[i].status === 'fulfilled') blocked[b.host] = blockedReasonsFromReply(replies[i].value); });
  accounts.blocked = blocked;
  const reply = (i) => (replies[i].status === 'fulfilled' ? replies[i].value : null);
  const before = JSON.stringify(accounts.model);
  accounts.model = spotifyAccountsModel(boxes.map((b, i) => ({
    host: b.host, port: b.port, name: labelOf(b), offline: b.offline, reply: reply(i), held: held[b.host], stored: stored[b.host], presets: keysKnownFor(b),
  })), names);
  // After the model, which has seen every account id: the heading, the notice
  // and the copy choice then label an account as the list does.
  accounts.rows = boxes.map((b, i) => accountRow(b, reply(i), names, stored[b.host], keysKnownFor(b)));
  accounts.busy = false;
  // The user may have opened a fold while the speakers were asked.
  if (!quiet || (JSON.stringify(accounts.model) !== before && maySilentlyRefresh())) paintAccounts();
  return accounts.rows;
}

// What each state of an account reads as: the pill's tone and its word.
const PILL = {
  plays: ['ok', 'ui2.spotify.acct.plays'],
  partly: ['warn', 'ui2.spotify.acct.playsPartly'],
  unknown: ['muted', 'ui2.spotify.acct.planUnknown'],
  no: ['warn', 'ui2.spotify.acct.playsNot'],
};
const WHY = { free: 'ui2.spotify.acct.freeWhy', refused: 'spotify.blocked.refused', signedOut: 'ui2.spotify.acct.signedOut' };
const WHERE = {
  all: 'ui2.spotify.acct.onAll', checked: 'ui2.spotify.acct.onAllChecked', missing: 'ui2.spotify.acct.missing', on: 'ui2.spotify.acct.on',
};
const PLAN = { premium: 'musicServices.spotify.planPremium', free: 'musicServices.spotify.planFree' };

// acctHTML is one account: who, the plan, whether it plays, where it is
// missing and, when it does not play, why. The way on folds under it, unless
// the selected speaker says the same: its notice at the top of the section
// (spotify.js showRefusal) has all of it unfolded then.
function acctHTML(a, i) {
  const [tone, pill] = PILL[a.state];
  const line = (text, cls = '') => `<p class="sp2-acct-line${cls}">${escapeHtml(text)}</p>`;
  const why = a.why.map((w) => (w.names.length ? t('ui2.spotify.acct.at', { names: w.names.join(', '), why: t(WHY[w.reason]) }) : t(WHY[w.reason])));
  const helped = a.why.filter((w) => w.reason !== 'signedOut').map((w) => ({ kind: 'refused', free: w.reason === 'free' }));
  const saidAbove = !!state.currentBox && a.hosts.includes(state.currentBox.host);
  const help = helped.length && !saidAbove
    ? `<details class="spotify-refused-more"><summary>${escapeHtml(t('spotify.refusedMore'))}</summary>${blockedHelpHTML(helped, t)}</details>` : '';
  const x = t('ui2.spotify.acct.remove', { account: a.label });
  return `<li class="sp2-acct" data-state="${a.state}">
      <div class="sp2-acct-main">
        <div class="sp2-acct-head">
          <span class="sp2-acct-name">${escapeHtml(a.label)}</span>
          ${a.plan ? `<span class="sp2-acct-plan">${escapeHtml(t(PLAN[a.plan]))}</span>` : ''}
          <span class="u-pill u-pill--${tone}"><span class="u-pill-dot" aria-hidden="true"></span>${escapeHtml(t(pill))}</span>
        </div>
        ${why.map((w) => line(w)).join('')}
        ${a.where ? line(t(WHERE[a.where.kind], { names: a.where.names.join(', ') }), a.where.kind === 'missing' ? '' : ' sp2-muted') : ''}
        ${help}
      </div>
      ${a.on.length ? `<button type="button" class="u-btn u-btn--icon sp2-acct-x" data-acct="${i}" title="${escapeAttr(x)}" aria-label="${escapeAttr(x)}">&times;</button>` : ''}
    </li>`;
}

// removeAccount takes one account off every speaker that has it, after a
// question that names them. The keys stay (forgetlogin.go).
async function removeAccount(a) {
  const words = { account: a.label, names: a.on.map((s) => s.name).join(', ') };
  const left = ((accounts.model && accounts.model.unchecked) || []).join(', ');
  const ok = await confirmWarn(t('ui2.spotify.acct.removeTitle', words),
    `<p>${escapeHtml(t('ui2.spotify.acct.removeBody', words))}</p>${left ? `<p>${escapeHtml(t('ui2.spotify.acct.notChecked', { names: left }))}</p>` : ''}`,
    { confirmLabel: t('ui2.spotify.acct.removeConfirm') });
  if (!ok) return;
  const done = await Promise.allSettled(a.on.map((s) => ForgetSpotifyLogin(s.host, Number(s.port) || 0, a.id)));
  const wrong = [];
  done.forEach((r, i) => {
    const { name } = a.on[i];
    if (r.status === 'rejected') {
      if (!isMissingBinding(r.reason)) wrong.push(t('ui2.spotify.acct.forgetFailed', { name, msg: String((r.reason && r.reason.message) || r.reason) }));
    } else if (r.value && r.value.tooOld) wrong.push(t('ui2.spotify.acct.forgetTooOld', { name }));
  });
  if (wrong.length) showError(wrong.join(' '));
  else showToast(t('ui2.spotify.acct.removeDone', words));
  await refreshAccounts();
  // The row is gone, and its x with it: the keyboard goes to the card's button.
  const at = document.activeElement;
  if (!at || at === document.body || !at.checkVisibility()) $('sp2AcctRefresh')?.focus();
}

// syncSource is the speaker whose login the copy button spreads, as chosen in
// the selector; '' until the user chose, which means the first one offered.
let syncSource = '';

// paintSyncPick puts the choice of account over the copy button: which login
// is copied, by the account's name and the speaker it sits on. With one
// account in the house it is a selector with one entry, which still says what
// the button is about to spread; with two it is the choice between them
// (Jens, 2026-11-29). Two speakers holding the same account give one entry
// (syncSources); an account without a known name is named as such
// (syncOptionLabel). Without a known login there is nothing to choose and
// the button finds its source itself, as it always did. The classic view's
// description says the app picks the speaker, so it is replaced while a
// choice is on offer. spotify.js reads the selector when the button is used.
//
// An account Spotify blocks stays in the list, marked with why
// (syncOptionLabel), and while it is chosen a line right over the button says
// that copying it will not make it play (syncWarning). The line is a polite
// live region that is always there, empty while nothing is to be said, so a
// change of choice is announced; the selector names it as its description.
function paintSyncPick(tool, btn, rows) {
  const old = tool.querySelector('.sp2-sync-pick');
  const hadFocus = !!old && old.contains(document.activeElement);
  if (old) old.remove();
  const sources = syncSources(rows, accounts.stored, state.spotifyAccountNames, accounts.blocked);
  const desc = tool.querySelector('p.muted');
  // Speakers that keep every login get them all, and nothing is chosen
  // (Jens, 2026-12-20); the choice stays while an older speaker can keep
  // only one, and names which one it gets.
  if (btn.getAttribute('aria-busy') !== 'true') btn.textContent = t(accounts.all !== 'none' ? 'ui2.spotify.sync.btn' : 'spotify.syncBtn');
  if (desc) desc.textContent = t(accounts.all !== 'none' ? 'ui2.spotify.sync.benefit' : (sources.length ? 'ui2.spotify.sync.desc' : 'spotify.syncDesc'));
  if (accounts.all === 'every') return;
  if (!sources.length) return;
  if (!sources.some((s) => s.host === syncSource)) syncSource = sources[0].host;
  const pick = document.createElement('div');
  pick.className = 'sp2-sync-pick';
  const warnFor = (host) => syncWarning(sources.find((s) => s.host === host), t);
  pick.innerHTML = `<label class="sp2-sync-label" for="sp2SyncSource">${escapeHtml(t('ui2.spotify.sync.which'))}</label>
    <select class="sp2-sync-select" id="sp2SyncSource" aria-describedby="sp2SyncWarn">${sources.map((s) => `<option value="${escapeAttr(s.host)}"${s.blocked ? ` data-blocked="${escapeAttr(s.blocked)}"` : ''}${s.host === syncSource ? ' selected' : ''}>${escapeHtml(syncOptionLabel(s, t))}</option>`).join('')}</select>
    <p class="sp2-sync-warn" id="sp2SyncWarn" aria-live="polite">${escapeHtml(warnFor(syncSource))}</p>`;
  btn.insertAdjacentElement('beforebegin', pick);
  const sel = pick.querySelector('select');
  const warn = pick.querySelector('#sp2SyncWarn');
  sel.addEventListener('change', () => { syncSource = sel.value; warn.textContent = warnFor(syncSource); });
  if (hadFocus) sel.focus();
}

// paintSyncTool puts the copy under the accounts, where it is needed: an
// account that can play is missing on a speaker, which the line over the
// button names. When every speaker has them all there is nothing to copy, and
// only the result of a copy just made stays. When a speaker could not say what
// it keeps, the button stays, quiet.
function paintSyncTool(tool, btn) {
  const m = accounts.model;
  const copy = (m && m.copy) || '';
  const busy = btn.getAttribute('aria-busy') === 'true';
  tool.classList.toggle('is-done', !copy && !busy);
  btn.classList.toggle('u-btn--primary', copy === 'needed');
  btn.classList.toggle('u-btn--secondary', copy !== 'needed');
  let line = tool.querySelector('.sp2-sync-missing');
  if (!line) {
    line = document.createElement('p');
    line.className = 'sp2-sync-missing';
    tool.querySelector('p.muted').insertAdjacentElement('afterend', line);
  }
  const old = copy === 'needed' ? m.tooOld.map((speaker) => t('spotify.syncAllTooOldNone', { speaker })).join(' ') : '';
  line.textContent = copy === 'needed' ? `${t('ui2.spotify.sync.missing', { names: m.missingOn.join(', ') })}${old ? `. ${old}` : ''}` : '';
}

function paintAccounts() {
  const root = $('sp2Accounts');
  if (!root) return;
  const { rows, model } = accounts;
  // The Spotify support buttons a blocked account's fold may carry are wired
  // once, by delegation (spotifyrefusedsupport.js).
  if (model && model.accounts.some((a) => a.why.length)) installRefusalSupport();
  const active = document.activeElement;
  const hadFocus = !!active && active.id === 'sp2AcctRefresh';
  let list;
  if (!model) {
    list = `<p class="sp2-text sp2-muted" role="status">${escapeHtml(t('ui2.spotify.acct.checking'))}</p>`;
  } else if (!rows.length) {
    // Phase 5: without a speaker with STR there is no login to show.
    const any = (state.boxes || []).some((b) => b && b.host);
    list = noSpeakersState(any ? 'none' : listStateNow().phase, {
      id: 'sp2AcctState', title: any ? t('ui2.state.noStrTitle') : '', body: t('ui2.spotify.acct.noSpeakers'), actions: ['add'], level: 5,
    });
  } else {
    const note = (id, key, names) => (names.length ? `<p class="sp2-text sp2-muted" id="${id}">${escapeHtml(t(key, { names: names.join(', ') }))}</p>` : '');
    list = `${model.accounts.length ? `<ul class="sp2-acct-list">${model.accounts.map(acctHTML).join('')}</ul>` : ''}
      ${note('sp2AcctNone', 'ui2.spotify.acct.noLogin', model.noLogin)}
      ${note('sp2AcctUnchecked', 'ui2.spotify.acct.notChecked', model.unchecked)}
      ${model.silent.length ? `<p class="sp2-acct-ways">${model.silent.map((s) => `<button type="button" class="u-btn u-btn--secondary sp2-acct-open" data-host="${escapeAttr(s.host)}">${escapeHtml(t('ui2.feedback.openSpeaker', { name: s.name }))}</button>`).join('')}</p>` : ''}`;
  }
  // "Copy the accounts to all speakers" belongs with the accounts it copies
  // (Jens, 2026-11-29): the classic view's tool is moved in under the list,
  // node and all, so its click handler and its status line come along. Taken
  // out before the repaint, which would otherwise throw it away.
  const syncBtn = document.getElementById('spotifySyncBtn');
  const syncTool = syncBtn ? syncBtn.closest('.sp-tool') : null;
  const syncHadFocus = !!syncBtn && active === syncBtn;
  if (syncTool) syncTool.remove();
  root.setAttribute('aria-busy', accounts.busy ? 'true' : 'false');
  root.innerHTML = `
    <div class="sp2-head">
      <h4 class="sp2-title" id="sp2AcctTitle">${escapeHtml(t('ui2.spotify.acct.title'))}</h4>
      <button type="button" class="u-btn u-btn--secondary" id="sp2AcctRefresh"${accounts.busy ? ' aria-disabled="true"' : ''}>${escapeHtml(accounts.busy ? t('ui2.spotify.acct.checkingShort') : t('ui2.spotify.acct.refresh'))}</button>
    </div>
    ${model && model.accounts.length ? `<p class="sp2-text sp2-muted">${escapeHtml(t('ui2.spotify.acct.intro'))}</p>` : ''}
    ${list}`;
  if (syncTool) {
    syncTool.classList.add('sp2-acct-sync');
    syncBtn.className = 'u-btn';
    paintSyncPick(syncTool, syncBtn, rows);
    paintSyncTool(syncTool, syncBtn);
    root.appendChild(syncTool);
    if (syncHadFocus) {
      // A copy that left nothing to copy took its button away; its result is
      // where the answer is.
      const status = $('spotifySyncStatus');
      const to = syncTool.classList.contains('is-done') && status ? status : syncBtn;
      if (to === status) status.tabIndex = -1;
      to.focus();
    }
  }
  const btn = root.querySelector('#sp2AcctRefresh');
  if (btn) {
    // Kept enabled while it runs, so the keyboard stays on it.
    btn.addEventListener('click', () => { if (!accounts.busy) refreshAccounts(); });
    if (hadFocus) btn.focus();
  }
  root.querySelectorAll('.sp2-acct-open').forEach((b) => {
    b.addEventListener('click', () => openSpeakers('speaker', { host: b.dataset.host, tab: 'overview' }));
  });
  root.querySelectorAll('.sp2-acct-x').forEach((b) => {
    b.addEventListener('click', () => removeAccount(model.accounts[Number(b.dataset.acct)]));
  });
  // The Spotify heading of the Music services view names the selected
  // speaker's login from the same read (spotify.js spotifyStateFromRows).
  if (rows && typeof deps.onAccounts === 'function') deps.onAccounts(rows);
}

// repaintAccounts draws the accounts list again from what was last read,
// asking no speaker: a speaker picked in the sidebar changes which account's
// help stands unfolded at the top of the section instead of folded here.
export function repaintAccounts() {
  paintAccounts();
}

// syncAllMode says how far the speakers can keep every Spotify login, as last
// read: 'every' when each speaker that answered can (the copy carries all
// logins and nobody has to choose one), 'some' when only some can (the
// choice names what the older ones get), 'none' when none can or nothing was
// read yet (the copy works as it always did).
export function syncAllMode() {
  return accounts.all;
}

// accountRowsNow is the accounts list as last read, null before the first
// answer.
export function accountRowsNow() {
  return accounts.rows;
}
