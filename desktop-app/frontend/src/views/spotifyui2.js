// views/spotifyui2.js: the UI 2.0 preview's part of the Spotify view (#1286).
//
// Two cards at the top of the Spotify section of the Music services view
// (spotify.js), drawn only while the preview shell is
// mounted (spotify.js asks shell2Mounted() before it calls in here), so the
// current layout never sees them:
//
//   - "Save the playing playlist to a key": what the selected speaker plays from
//     Spotify, its keys (six, or twelve behind the same 1× | 2× switch the
//     Radio view's keys have, #1110/#1587), and one named action that stores it through the
//     same save path a long press on a key in the Music view takes
//     (saveSpotifyToSlot). Done is said only after the speaker stored it; every
//     outcome is reported in the card, not as a window-wide toast.
//   - The Spotify login of every STR speaker, from the same /spotify/info read
//     the Music view polls. A login lives on the speaker (whoever picked it in
//     the Spotify app last), so the list is per speaker.
//
// Everything else of the view (how to play, the steps, quality, copying the
// login, the notes) stays below, unchanged.

import { $, escapeHtml, escapeAttr, confirmWarn, showError, showToast } from '../utils.js';
import { t } from '../i18n/index.js';
import { state } from '../state.js';
import { labelOf, strBoxes } from '../boxes.js';
import { ForgetSpotifyLogin, ForgetSpotifyLogins, GetPresets, SpotifyNowPlaying, SpotifyStoredLogins, isMissingBinding } from '../api.js';
import { keysKnownFor, readSpeakerKeys, speakersNeedingKeys } from './spotifykeysknown.js';
import { pairUnitName, sameBoxIdentity } from '../groups.js';
import { pairDisplayName } from '../stereoNames.js';
import { parsePresetConflict, presetConflictNote } from '../presetmove.js';
import { saveSpotifyToSlot, presetMoveOffer } from './music/save.js';
import { loadPresets } from './music/presets.js';
import { refreshStatus } from './music/status.js';
import { accountLineHTML, accountRow, accountText, freePlanKey, keySlots, spotifyPlaying, syncOptionLabel, syncSources, syncWarning } from './spotifyui2model.js';
import { noteSpotifyInfo } from './music/keyblocks.js';
import { boxPresetRows, clampRow, keyHint, keyLabel, keyNum, markRow2Seen } from '../presetrows.js';
import { wireRowTabs } from './music/presettiles.js';
import { blockedHelpHTML, blockedListHTML, blockedOthers, blockedReasonsFromReply, refusalHTML } from '../spotifyrefused.js';
import { installRefusalSupport } from '../spotifyrefusedsupport.js';
import { listStateNow, noSpeakersState } from '../shell2/state.js';
import { fadeOk } from '../shell2/feedback.js';
import { openSpeakers } from '../shell2/speakers/index.js';

let deps = { strBoxes: () => [] };

// The key picked for the save, per speaker; the last outcome, per speaker.
const chosen = new Map();
// The row of keys shown (1 pressed once, 2 pressed twice), per speaker, once
// the user switched it here.
const shownRows = new Map();
const results = new Map();
let busyHost = '';
let keysSig = '';
let ticker = null;
// stored is the account id of each speaker's stored login, blocked what each
// speaker says Spotify blocks (host to id to why); both by host, outside the
// rows, so no account id ever sits in a row.
let accounts = { rows: null, busy: false, gen: 0, stored: {}, blocked: {}, held: {}, all: 'none' };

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

// startTicker follows the shared state while the view is open: the status poll
// keeps what plays current on every view of the shell, and a speaker picked in
// the sidebar changes whose keys these are. Reads state only, asks no speaker.
function startTicker() {
  if (ticker) return;
  ticker = setInterval(() => {
    if (state.view !== 'spotify' || !$('sp2Root')) {
      clearInterval(ticker);
      ticker = null;
      return;
    }
    paintKeys(false);
  }, 1000);
}

// ---------- the playing playlist onto a key ----------

function keysModel() {
  const box = state.currentBox;
  const name = speakerName(box);
  const now = spotifyPlaying(state);
  const key = hostKey(box);
  const rows = box ? boxPresetRows(box, state.presets) : 1;
  const slots = box ? keySlots(state.presets, now.uri, rows, now.account) : [];
  let slot = chosen.get(key) || 0;
  if (!now.playing) slot = 0;
  if (slot > rows * 6) slot = 0;
  // The row the keys open on: the one switched to here, else the row of the
  // chosen key, else the row of the key that already holds what plays, else
  // the row the Radio view's keys show.
  let row = shownRows.get(key) || 0;
  if (!row && slot) row = slot > 6 ? 2 : 1;
  if (!row) {
    const here = slots.find((s) => s.here);
    row = here ? here.row : state.presetRow;
  }
  row = clampRow(row, rows);
  // A result is about the playlist it saved: another one playing now drops it.
  let result = results.get(key) || null;
  if (result && now.playing && result.uri && now.uri && result.uri !== now.uri) {
    results.delete(key);
    result = null;
  }
  return { box, key, name, now, rows, row, slots, slot, busy: !!key && busyHost === key, result };
}

function paintKeys(force) {
  const root = $('sp2Keys');
  if (!root) return;
  const m = keysModel();
  const sig = JSON.stringify({ k: m.key, n: m.name, now: m.now, rows: m.rows, row: m.row, s: m.slots, slot: m.slot, busy: m.busy, r: m.result });
  if (!force && sig === keysSig) return;
  keysSig = sig;
  const active = document.activeElement;
  const keep = active && root.contains(active) ? (active.id || (active.dataset && active.dataset.slot ? `slot${active.dataset.slot}` : '')) : '';
  root.innerHTML = keysHTML(m);
  root.setAttribute('aria-busy', m.busy ? 'true' : 'false');
  if (keep) {
    const again = keep.startsWith('slot') ? root.querySelector(`.sp2-key[data-slot="${keep.slice(4)}"]`) : root.querySelector(`#${keep}`);
    if (again && !again.disabled) again.focus();
  }
  wireKeys(root, m);
}

function kindLabel(kind) {
  return t(kind ? `ui2.spotify.kind.${kind}` : 'ui2.spotify.kind.other');
}

function keysHTML(m) {
  const title = `<h4 class="sp2-title" id="sp2KeysTitle">${escapeHtml(m.box ? t('ui2.spotify.keysTitle', { name: m.name }) : t('ui2.spotify.keysTitleNoSpeaker'))}</h4>`;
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
  if (!m.now.playing) {
    return `${title}
      <p class="sp2-text sp2-strong">${escapeHtml(t('ui2.spotify.notPlaying', { name: m.name }))}</p>
      <p class="sp2-text sp2-muted">${escapeHtml(t('ui2.spotify.notPlayingHow', { name: m.name }))}</p>
      ${resultHTML(m.result)}`;
  }
  const what = m.now.name || t('ui2.spotify.unnamed');
  const pickedSlot = m.slot ? m.slots.find((s) => s.slot === m.slot) : null;
  let hint = t('ui2.spotify.pickKey');
  if (pickedSlot && pickedSlot.here) hint = t('ui2.spotify.alreadyOnKey', { n: keyNum(pickedSlot.slot, t), name: m.name });
  else if (pickedSlot && !pickedSlot.empty) hint = t('ui2.spotify.replaces', { current: pickedSlot.name });
  else if (pickedSlot) hint = t('ui2.spotify.keyIsEmpty');
  const canSave = !!pickedSlot && !pickedSlot.here && !m.busy;
  const btnText = m.busy
    ? t('ui2.spotify.saving', { name: m.name })
    : (pickedSlot ? t('ui2.spotify.saveBtn', { n: keyNum(pickedSlot.slot, t) }) : t('ui2.spotify.saveBtnNoKey'));
  const keys = m.slots.filter((s) => s.row === m.row).map((s) => {
    const sub = s.here ? t('ui2.spotify.keyHere') : (s.empty ? t('ui2.spotify.keyEmpty') : (s.spotify ? t('ui2.spotify.keySpotify') : (s.library ? t('recent.srcLibrary') : (s.radio ? t('recent.srcRadio') : t('ui2.spotify.keyOther')))));
    const name = s.empty ? '' : `<span class="sp2-key-name">${escapeHtml(s.name)}</span>`;
    return `<button type="button" class="sp2-key${s.slot === m.slot ? ' is-chosen' : ''}${s.here ? ' is-here' : ''}" data-slot="${s.slot}" aria-pressed="${s.slot === m.slot ? 'true' : 'false'}"${m.busy ? ' disabled' : ''}>
        ${sp2KeyNumHTML(s.slot)}
        <span class="sp2-key-text"><span class="u-sr-only">${escapeHtml(s.row === 2 ? keyLabel(s.slot, t) : t('ui2.spotify.keyN', { n: s.slot }))}</span>${name}<span class="sp2-key-sub">${escapeHtml(sub)}</span></span>
      </button>`;
  }).join('');
  return `${title}
    <p class="sp2-now">
      <span class="u-pill u-pill--ok"><span class="u-pill-dot" aria-hidden="true"></span>${escapeHtml(t('ui2.spotify.playingPill'))}</span>
      <span class="sp2-now-text">${escapeHtml(t('ui2.spotify.playingOn', { name: m.name, title: what }))}<span class="sp2-muted"> · ${escapeHtml(kindLabel(m.now.kind))}</span></span>
    </p>
    <p class="sp2-sub" id="sp2KeysLabel">${escapeHtml(t('ui2.spotify.keysLabel', { name: m.name }))}</p>
    ${rowTabsHTML(m)}
    <div class="sp2-keys" id="sp2KeysGrid" ${m.rows >= 2 ? `role="tabpanel" aria-labelledby="sp2RowTab${m.row}"` : 'role="group" aria-labelledby="sp2KeysLabel"'}>${keys}</div>
    <div class="sp2-actions">
      <button type="button" class="u-btn u-btn--primary" id="sp2Save"${canSave ? '' : ' disabled'}>${escapeHtml(btnText)}</button>
      <span class="sp2-hint sp2-muted" id="sp2Hint">${escapeHtml(hint)}</span>
    </div>
    ${resultHTML(m.result)}`;
}

// sp2KeyNumHTML is the number square of a key: "3" on the first row; on the
// second the key's own number ("7") with the press on the remote after it as
// quiet text in brackets ("(1 ×2)"), as the Radio view's tiles show it. The
// label for assistive technology is separate.
function sp2KeyNumHTML(slot) {
  if (!(slot > 6)) return `<span class="sp2-key-n" aria-hidden="true">${slot}</span>`;
  return `<span class="sp2-key-n is-row2" aria-hidden="true">${slot}<span class="row2-hint">${escapeHtml(keyHint(slot, t))}</span></span>`;
}

// rowTabsHTML is the 1× | 2× switch over the keys, the same one the Radio
// view and the key picker have, on a speaker that keeps the second row only.
function rowTabsHTML(m) {
  if (m.rows < 2) return '';
  const tab = (r) => `<button type="button" role="tab" class="preset-row-tab" id="sp2RowTab${r}" data-row="${r}"`
    + ` aria-selected="${r === m.row ? 'true' : 'false'}" aria-controls="sp2KeysGrid" tabindex="${r === m.row ? '0' : '-1'}"${m.busy ? ' disabled' : ''}>`
    + `<span class="prt-label">${escapeHtml(t(r === 2 ? 'preset.row2.tabTwice' : 'preset.row2.tabOnce'))}</span>`
    + `<span class="u-sr-only">, ${escapeHtml(t(r === 2 ? 'preset.row2.tabTwiceName' : 'preset.row2.tabOnceName', { speaker: m.name }))}</span></button>`;
  return `<div class="preset-row-tabs sp2-rows" id="sp2Rows" role="tablist" aria-label="${escapeAttr(t('preset.row2.tablistName', { speaker: m.name }))}">${tab(1)}${tab(2)}</div>`;
}

// resultHTML is the outcome of the last save on this speaker, in the card. A
// polite status for done and notes, an alert for a failure.
function resultHTML(r) {
  if (!r) return '<p class="sp2-result" id="sp2Result" role="status" aria-live="polite"></p>';
  const lines = (r.lines || []).map((l) => `<span class="sp2-result-line sp2-result-line--${escapeAttr(l.tone)}">${escapeHtml(l.text)}</span>`).join('');
  const role = r.tone === 'error' ? 'role="alert"' : 'role="status" aria-live="polite"';
  return `<p class="sp2-result sp2-result--${escapeAttr(r.tone)}" id="sp2Result" ${role}>${lines}</p>`;
}

function wireKeys(root, m) {
  root.querySelectorAll('.sp2-key').forEach((btn) => {
    btn.addEventListener('click', () => {
      const slot = parseInt(btn.dataset.slot, 10);
      chosen.set(m.key, chosen.get(m.key) === slot ? 0 : slot);
      paintKeys(true);
    });
  });
  const tabs = root.querySelector('#sp2Rows');
  if (tabs) {
    wireRowTabs(tabs, (r) => {
      if (m.busy) return;
      if (r === 2) markRow2Seen();
      shownRows.set(m.key, r);
      paintKeys(true);
      const el = root.querySelector(`#sp2RowTab${r}`);
      if (el) el.focus();
    });
  }
  const save = root.querySelector('#sp2Save');
  if (save) save.addEventListener('click', () => { saveToChosenKey(); });
}

// saveToChosenKey stores what the selected speaker plays from Spotify on the
// chosen key, through the Music view's own Spotify save (saveSpotifyToSlot):
// the live context read, the duplicate guard, the login and plan notices. The
// card says done only when that resolved true, which is the speaker having
// stored the key.
export async function saveToChosenKey() {
  const box = state.currentBox;
  const key = hostKey(box);
  const slot = chosen.get(key) || 0;
  if (!box || !slot || busyHost) return false;
  const name = speakerName(box);
  busyHost = key;
  results.delete(key);
  paintKeys(true);
  const startUri = spotifyPlaying(state).uri;
  const lines = [];
  let tone = 'ok';
  const fail = (text) => { tone = 'error'; lines.push({ tone: 'error', text }); };
  let ok = false;
  let moveOffer = null;
  try {
    // The same refresh the Music view's save starts with: what plays now, not
    // what the last poll saw.
    try { await refreshStatus(); } catch { /* the save reads the speaker itself */ }
    const now = spotifyPlaying(state);
    // By identity, not by object: the discovery refresh swaps in a fresh
    // record of the same speaker while this read is out.
    if (!sameBoxIdentity(state.currentBox, box)) {
      fail(t('ui2.spotify.speakerChanged', { name }));
    } else if (!now.playing) {
      fail(t('ui2.spotify.stoppedBeforeSave', { name }));
    } else {
      const title = now.name || t('ui2.spotify.unnamed');
      ok = await saveSpotifyToSlot(slot, {
        saved: (savedName) => lines.push({ tone: 'ok', text: t('ui2.spotify.saved', { n: keyNum(slot, t), name, title: savedName || title }) }),
        notice: (k, _ms, params) => { if (tone !== 'error') tone = 'warn'; lines.push({ tone: 'warn', text: t(k, params) }); },
        error: (k) => fail(t(k)),
        switched: () => fail(t('ui2.spotify.speakerChanged', { name })),
        failed: (err) => {
          const conflict = parsePresetConflict(err);
          if (conflict) {
            tone = 'warn';
            lines.push({ tone: 'warn', text: presetConflictNote(conflict, t) });
            // The Music view's offer to move it onto the chosen key, on this
            // speaker. Once the speaker moved it, the note above is out of
            // date, so the card says where it is now, by its name: it may be
            // an album or an artist as well as a playlist.
            moveOffer = presetMoveOffer(conflict, slot, box)
              .then((moved) => (moved ? { from: conflict.slot, title } : null), () => null);
          } else {
            fail(t('ui2.spotify.saveFailed', { name, err: String(err) }));
          }
        },
      }, box);
    }
  } catch (err) {
    fail(t('ui2.spotify.saveFailed', { name, err: String(err) }));
  } finally {
    busyHost = '';
  }
  if (!ok && !lines.length) fail(t('ui2.spotify.notConfirmed', { name }));
  const result = { tone, lines, uri: startUri };
  results.set(key, result);
  paintKeys(true);
  fadeSaveResult(key, result, slot);
  if (moveOffer) {
    moveOffer.then((moved) => {
      // Only while this is still the card's last result: a newer save or a
      // change of what plays has its own line by then.
      if (!moved || results.get(key) !== result) return;
      const movedResult = { tone: 'ok', lines: [{ tone: 'ok', text: t('ui2.spotify.moved', { from: keyNum(moved.from, t), n: keyNum(slot, t), name, title: moved.title }) }], uri: startUri };
      results.set(key, movedResult);
      paintKeys(true);
      fadeSaveResult(key, movedResult, slot);
    });
  }
  // The button the user pressed is gone after a repaint when the key now holds
  // it; the result is where the answer is, so the keyboard lands there.
  const res = $('sp2Result');
  if (res && document.activeElement === document.body) {
    res.tabIndex = -1;
    res.focus();
  }
  return ok;
}

// fadeSaveResult takes a save's success off the card after a few seconds, as
// every other green confirmation leaves (feedback.js fadeOk, discussion
// #1587): the key itself now shows the playlist and "On this key". A note or a
// failure stays until the next save. A newer result keeps its own time.
//
// The keyboard may be on the result: after a save the Save button is disabled
// (the key holds the playlist now), so saveToChosenKey put the focus on the
// result line. That line empties on the repaint, and an empty paragraph cannot
// hold the focus, so the focus goes to the key the playlist was saved on, the
// control that started it (resultFocusTarget). The words were already read
// out: the result line is a live region from the moment it is drawn.
function fadeSaveResult(key, result, slot) {
  fadeOk(result.tone, () => results.get(key) === result, () => {
    const res = $('sp2Result');
    const hadFocus = !!res && document.activeElement === res;
    results.delete(key);
    paintKeys(true);
    if (!hadFocus) return;
    const target = resultFocusTarget($('sp2Keys'), slot);
    if (!target) return;
    if (target.id === 'sp2KeysTitle') target.tabIndex = -1;
    target.focus();
  });
}

// resultFocusTarget is where the keyboard goes when a focused save result
// leaves: the key it was saved on, else the Save button when it can be
// pressed, else the card's heading (always there). root is the card.
export function resultFocusTarget(root, slot) {
  if (!root || typeof root.querySelector !== 'function') return null;
  return root.querySelector(`.sp2-key[data-slot="${Number(slot) || 0}"]:not([disabled])`)
    || root.querySelector('#sp2Save:not([disabled])')
    || root.querySelector('#sp2KeysTitle');
}

// ---------- accounts ----------

// keysKnownFor (spotifykeysknown.js) is a speaker's keys for naming the
// accounts Spotify blocks there by the keys that play with them: the selected
// speaker's, and every other speaker's the accounts list read.
export { keysKnownFor };

// refreshAccounts asks every STR speaker for its Spotify login, all at once,
// offline ones excepted. The answers also feed the names a preset tile draws.
export async function refreshAccounts() {
  const gen = ++accounts.gen;
  const boxes = ((deps.strBoxes ? deps.strBoxes() : []) || []).map((b) => {
    const live = (state.boxes || []).find((x) => x && x.host === b.host && x.port === b.port);
    return { ...b, offline: !!(live && live.offline) };
  });
  accounts.busy = true;
  paintAccounts();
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
  const held = {};
  let newer = 0;
  let older = 0;
  for (const s of (await storedAsk) || []) {
    if (s && s.host && s.account) stored[s.host] = String(s.account);
    if (s && s.host && s.all) { held[s.host] = Array.isArray(s.accounts) ? s.accounts : []; newer++; } else if (s && s.host) older++;
  }
  if (gen !== accounts.gen) return accounts.rows;
  accounts.stored = stored;
  accounts.held = held;
  accounts.all = !newer ? 'none' : (older ? 'some' : 'every');
  const names = { ...(state.spotifyAccountNames || {}) };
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
  accounts.rows = boxes.map((b, i) => accountRow(b, replies[i].status === 'fulfilled' ? replies[i].value : null, names, stored[b.host], keysKnownFor(b), held[b.host]));
  accounts.busy = false;
  paintAccounts();
  return accounts.rows;
}

const PILL = {
  in: ['ok', 'ui2.spotify.acct.pillIn'],
  saved: ['ok', 'ui2.spotify.acct.pillSaved'],
  none: ['warn', 'ui2.spotify.acct.pillNone'],
  unknown: ['muted', 'ui2.spotify.acct.pillUnknown'],
  offline: ['muted', 'ui2.spotify.acct.pillOffline'],
};

// acctOpenHTML is the way on from a speaker that did not answer: its own page
// in Speakers, where its state and its update are.
function acctOpenHTML(r) {
  if (r.state !== 'unknown') return '';
  return `<button type="button" class="u-btn u-btn--secondary sp2-acct-open" data-host="${escapeAttr(r.host)}">${escapeHtml(t('ui2.feedback.openSpeaker', { name: r.name }))}</button>`;
}

// acctForgetHTML is the way to take every Spotify login off a speaker that
// holds one (#2434, #2533): somebody logged it in by accident, or does not want
// keys saved by somebody else to play with their account. Only on a speaker
// that holds a login; the speaker's keys stay.
function acctForgetHTML(r) {
  if (r.state !== 'in' && r.state !== 'saved') return '';
  // Each account has its own x then (acctLoginsHTML).
  if (r.logins && r.logins.length) return '';
  return `<button type="button" class="u-btn u-btn--secondary sp2-acct-forget" data-host="${escapeAttr(r.host)}" data-port="${escapeAttr(String(r.port || ''))}" data-name="${escapeAttr(r.name)}">${escapeHtml(t('ui2.spotify.acct.forget'))}</button>`;
}

// acctLoginsHTML is the accounts a speaker holds, one line each: who, the
// plan, whether the speaker is logged in with it, and a red x that takes this
// account off this speaker (Jens, 2026-12-26; #2584). '' for a speaker whose
// agent cannot list its logins; its row keeps the older two lines.
function acctLoginsHTML(r) {
  if (!r.logins || !r.logins.length) return '';
  return `<ul class="sp2-logins">${r.logins.map((l, i) => {
    const here = l.current && r.state === 'in';
    const plan = l.plan === 'premium' ? t('ui2.spotify.acct.premium') : (l.plan === 'free' && l.current ? t(freePlanKey(r)) : (l.plan === 'free' ? 'Free' : ''));
    const who = l.blocked ? blockedListHTML([l.blocked], t) : accountLineHTML(l.label, plan, l.plan === 'free');
    const x = t('ui2.spotify.acct.forgetOne', { account: l.label, name: r.name });
    return `<li class="sp2-login${here ? ' is-current' : ''}">
        <span class="sp2-login-dot" aria-hidden="true"></span>
        <div class="sp2-login-who">${who}</div>
        <span class="sp2-login-state">${escapeHtml(t(here ? 'ui2.spotify.acct.pillIn' : 'ui2.spotify.acct.pillSaved'))}</span>
        <button type="button" class="u-btn u-btn--icon sp2-login-x" data-host="${escapeAttr(r.host)}" data-login="${i}" title="${escapeAttr(x)}" aria-label="${escapeAttr(x)}">&times;</button>
      </li>`;
  }).join('')}</ul>`;
}

// forgetLogin takes one account off one speaker, after a question.
async function forgetLogin(r, l) {
  const words = { account: l.label, name: r.name };
  const ok = await confirmWarn(t('ui2.spotify.acct.forgetOneTitle', words),
    `<p>${escapeHtml(t('ui2.spotify.acct.forgetOneBody', words))}</p>`,
    { confirmLabel: t('ui2.spotify.acct.forgetConfirm') });
  if (!ok) return;
  try {
    const res = await ForgetSpotifyLogin(r.host, Number(r.port) || 0, l.id);
    if (res && res.tooOld) {
      showError(t('ui2.spotify.acct.forgetTooOld', { name: r.name }));
      return;
    }
    showToast(t('ui2.spotify.acct.forgetOneDone', words));
  } catch (e) {
    if (!isMissingBinding(e)) showError(t('ui2.spotify.acct.forgetFailed', { name: r.name, msg: String((e && e.message) || e) }));
  } finally {
    refreshAccounts();
  }
}

// forgetLogins asks before it removes, then reads the list again so the row
// says "Not logged in".
async function forgetLogins(host, port, name) {
  const ok = await confirmWarn(t('ui2.spotify.acct.forgetConfirmTitle', { name }),
    `<p>${escapeHtml(t('ui2.spotify.acct.forgetConfirmBody', { name }))}</p>`,
    { confirmLabel: t('ui2.spotify.acct.forgetConfirm') });
  if (!ok) return;
  try {
    const res = await ForgetSpotifyLogins(host, Number(port) || 0);
    if (res && res.tooOld) {
      showError(t('ui2.spotify.acct.forgetTooOld', { name }));
      return;
    }
    showToast(t('ui2.spotify.acct.forgetDone', { name }));
  } catch (e) {
    if (!isMissingBinding(e)) showError(t('ui2.spotify.acct.forgetFailed', { name, msg: String((e && e.message) || e) }));
  } finally {
    refreshAccounts();
  }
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
  if (btn.getAttribute('aria-busy') !== 'true') btn.textContent = t(accounts.all !== 'none' ? 'spotify.syncBtnAll' : 'spotify.syncBtn');
  if (accounts.all === 'every') {
    if (desc) desc.textContent = t('ui2.spotify.sync.descAll');
    return;
  }
  if (desc) desc.textContent = t(sources.length ? 'ui2.spotify.sync.desc' : 'spotify.syncDesc');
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

// From this many speakers on the accounts list folds (#2585): with 15 of them
// it was too long to find one's own. A smaller home sees every row in full.
const ACCT_FOLD_FROM = 5;
// Rows the user opened or closed by hand, by host; a repaint keeps them.
const acctOpened = new Map();

// acctRowOpen says whether a row of a folded list stands open: the selected
// speaker's, and any whose login needs something done. The rest show the name
// and the state, one line each.
export function acctRowOpen(r, here, opened) {
  if (typeof opened === 'boolean') return opened;
  return !!(here || r.refused || (r.blocked && r.blocked.length) || r.state === 'unknown');
}

function paintAccounts() {
  const root = $('sp2Accounts');
  if (!root) return;
  const rows = accounts.rows;
  // The Spotify support buttons a refused row may carry are wired once, by
  // delegation (spotifyrefusedsupport.js).
  if (rows && rows.some((r) => r && (r.refused || (r.blocked && r.blocked.length)))) installRefusalSupport();
  const active = document.activeElement;
  const hadFocus = !!active && active.id === 'sp2AcctRefresh';
  // The row whose fold holds the keyboard, so a repaint gives it back.
  const foldFocus = active && active.matches && active.matches('.sp2-acct-fold > summary') ? active.closest('.sp2-acct').dataset.host : '';
  let list;
  if (!rows) {
    list = `<p class="sp2-text sp2-muted" role="status">${escapeHtml(t('ui2.spotify.acct.checking'))}</p>`;
  } else if (!rows.length) {
    // Phase 5: without a speaker with STR there is no login to show.
    const any = (state.boxes || []).some((b) => b && b.host);
    list = noSpeakersState(any ? 'none' : listStateNow().phase, {
      id: 'sp2AcctState', title: any ? t('ui2.state.noStrTitle') : '', body: t('ui2.spotify.acct.noSpeakers'), actions: ['add'], level: 5,
    });
  } else {
    const folds = rows.length >= ACCT_FOLD_FROM;
    list = `<ul class="sp2-acct-list">${rows.map((r) => {
      const [tone, pill] = PILL[r.state] || PILL.unknown;
      const plan = r.state === 'in' || r.state === 'saved'
        ? (r.plan === 'premium' ? t('ui2.spotify.acct.premium') : (r.plan === 'free' ? t(freePlanKey(r)) : ''))
        : '';
      // The selected speaker's notice stands unfolded at the top of the
      // Spotify section (spotify.js showRefusal), so its row keeps the first
      // line only; another speaker's row folds the why and the support step.
      const here = !!state.currentBox && state.currentBox.host === r.host;
      const refused = r.refused && (r.state === 'in' || r.state === 'saved')
        ? `<div class="sp2-acct-line sp2-acct-refused">${refusalHTML(r.refusal, t, { lead: t(r.refusal.free ? 'spotify.accountRefusedFree' : 'spotify.accountRefused'), fold: !here })}</div>`
        : '';
      // Every other account Spotify blocks on this speaker, by name with a
      // badge (spotifyrefused.js). Its why and support step fold under it,
      // except on the selected speaker, whose panel at the top says them.
      const blockedAll = r.state !== 'offline' ? blockedOthers(r.blocked, r.refused ? r.refusal : null) : [];
      // One that stands in the list of logins with its x is not named again.
      const blocked = blockedAll.filter((b) => !b.listed);
      const blockedHelp = blockedAll.length && !here ? blockedHelpHTML(blockedAll, t, r.refused ? r.refusal : null) : '';
      const blockedLine = blocked.length || blockedHelp
        ? `<div class="sp2-acct-line sp2-acct-blocked">${blockedListHTML(blocked, t)}${blockedHelp ? `<details class="spotify-refused-more"><summary>${escapeHtml(t('spotify.refusedMore'))}</summary>${blockedHelp}</details>` : ''}</div>`
        : '';
      const logins = acctLoginsHTML(r);
      const others = !logins && r.others.length ? `<p class="sp2-acct-line sp2-muted">${escapeHtml(t('ui2.spotify.acct.others', { accounts: r.others.join(', ') }))}</p>` : '';
      return `<li class="sp2-acct${r.state === 'offline' ? ' is-offline' : ''}" data-host="${escapeAttr(r.host)}" data-state="${escapeAttr(r.state)}">
          ${folds ? `<details class="ms-fold sp2-acct-fold"${acctRowOpen(r, here, acctOpened.get(r.host)) ? ' open' : ''}><summary>` : ''}<div class="sp2-acct-head">
            <span class="sp2-acct-name">${escapeHtml(r.name)}</span>
            <span class="u-pill u-pill--${tone}"><span class="u-pill-dot" aria-hidden="true"></span>${escapeHtml(t(pill))}</span>
          </div>${folds ? '</summary>' : ''}
          ${logins || accountLineHTML(accountText(r, t), plan, r.plan === 'free')}
          ${refused}
          ${blockedLine}
          ${others}
          ${acctOpenHTML(r)}
          ${acctForgetHTML(r)}
          ${folds ? '</details>' : ''}
        </li>`;
    }).join('')}</ul>`;
  }
  // "Copy the Spotify login to all speakers" belongs with the logins it
  // copies (Jens, 2026-11-29): the classic view's tool is moved in under the
  // list, node and all, so its click handler and its status line come along.
  // Taken out before the repaint, which would otherwise throw it away.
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
    <p class="sp2-text sp2-muted">${escapeHtml(t('ui2.spotify.acct.intro'))}</p>
    ${list}`;
  if (syncTool) {
    syncTool.classList.add('sp2-acct-sync');
    paintSyncPick(syncTool, syncBtn, rows);
    root.appendChild(syncTool);
    if (syncHadFocus) syncBtn.focus();
  }
  const btn = root.querySelector('#sp2AcctRefresh');
  if (btn) {
    // Kept enabled while it runs, so the keyboard stays on it.
    btn.addEventListener('click', () => { if (!accounts.busy) refreshAccounts(); });
    if (hadFocus) btn.focus();
  }
  root.querySelectorAll('.sp2-acct-fold').forEach((d) => {
    const { host } = d.closest('.sp2-acct').dataset;
    const sum = d.querySelector('summary');
    // The click comes before the toggle: open is still the old state.
    sum.addEventListener('click', () => acctOpened.set(host, !d.open));
    if (host === foldFocus) sum.focus();
  });
  root.querySelectorAll('.sp2-acct-open').forEach((b) => {
    b.addEventListener('click', () => openSpeakers('speaker', { host: b.dataset.host, tab: 'overview' }));
  });
  root.querySelectorAll('.sp2-login-x').forEach((b) => {
    b.addEventListener('click', () => {
      const r = (accounts.rows || []).find((x) => x.host === b.dataset.host);
      const l = r && r.logins && r.logins[Number(b.dataset.login)];
      if (l) forgetLogin(r, l);
    });
  });
  root.querySelectorAll('.sp2-acct-forget').forEach((b) => {
    b.addEventListener('click', () => forgetLogins(b.dataset.host, b.dataset.port, b.dataset.name));
  });
  // The Spotify heading of the Music services view names the selected
  // speaker's login from the same list (spotify.js spotifyStateFromRows).
  if (rows && typeof deps.onAccounts === 'function') deps.onAccounts(rows);
}

// repaintAccounts draws the accounts list again from what was last read,
// asking no speaker: a speaker picked in the sidebar changes which row's
// refusal notice stands unfolded at the top instead of in its row.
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
