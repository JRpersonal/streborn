// shell2/speakers/keyeditor.js: the key assignment editor on a speaker's Keys
// and alarms tab in the UI 2.0 preview.
//
// Until now a key got its station where the station was: a long press on a
// tile of Radio, the key button of a Library row, the Spotify view's card for
// the playlist that plays. The editor puts the speaker's keys side by side with
// a source browser, so the whole job happens in one place:
//
//   - the keys of the speaker on the left (both rows on a speaker that keeps a
//     second one), one of them chosen, with what it holds and what a save
//     would replace;
//   - "Save what's playing to key N" under them, for every source the speaker
//     agent can keep: a station or a library song or folder through the agent's
//     own record of the play (POST /api/box/save-playing), Spotify and Pandora
//     or iHeartRadio through their own saves (the agent answers 422 for those);
//   - on the right four tabs: Radio (the favourites, and a station search),
//     Library (the media servers, folder by folder: a folder or a song onto the
//     key), Spotify (the playlists, albums and artists the speaker played
//     lately) and Webhook (the web request the key sends when it is pressed,
//     for example to Home Assistant; keys 1 to 6, keywebhook.js). A key that
//     sends one says so on its tile.
//
// Every outcome is said in the editor's own line, named with the key and the
// speaker (docs/UI-2.0.md rules 1 to 3): "saving it to key 3" while it is out,
// done only after the speaker's preset list read back holds it, the agent's
// 409 already-on-slot as the note plus "Move it to key 3" right there (no
// dialog), and a 422 in plain words. Nothing here is a toast.
//
// The page repaints it on every sidebar and status refresh, so it is drawn as
// a frame that stays (title, the "what plays" line, the outcome line, the tab
// row, the station search field) and parts that are redrawn only when what
// they show changed (the keys, the open source's list, the outcome's words).
// A poll never rebuilds the search field under the user's fingers, and the
// outcome line stays one live region that a screen reader hears change.
//
// Next to the heading of the keys sit Transfer and Print stickers, two
// buttons in plain sight: copying this speaker's keys to other speakers and
// printing key stickers belong with the keys, not only with Radio, where
// people who mostly listen to the Library never looked (discussion #2350).
// There is room for both here, so no "More key actions" menu: that one stays
// where space is tight (Radio's head line, the current layout's row).
// Transfer is the Music view's own node, moved here (placeKeyActions), so it
// keeps its id, its handler and its flow; the copy's source is the page's
// speaker, the one you control. Print stickers is a button of this frame
// (#kaeStickerBtn, stickers/dialog.js stickerEditorButtonHTML) that opens the
// same dialog and wears the same out-of-date dot (syncStickerEntry).
//
// The editor sits in its own slot of the Keys panel (speaker.js), outside the
// classic settings body, so a reload of the settings never takes it down. It
// acts on the page's speaker, which is always the speaker you control
// (lock-step, speakers/index.js). The music views' save paths it reuses come in
// through deps (main.js), so this module pulls none of them in at import.

import './keyeditor.css';
import { t } from '../../i18n/index.js';
import { state } from '../../state.js';
import { escapeAttr, escapeHtml, savePlayingFallsThrough } from '../../utils.js';
import { sameBoxIdentity } from '../../groups.js';
import { keyNum, keyNumHTML, keyTextHTML } from '../../presetrows.js';
import { nativeServiceLabel } from '../../nativeservice.js';
import { libraryTrackRef, saveLibraryTrackPreset } from '../../librarytrackref.js';
import { stickerEditorButtonHTML } from '../../stickers/dialog.js';
import {
  BrowseLibrary, GetPresets, GetWebhooks, ListMediaServers, MovePreset, RadioSearch, RecentPlayed,
  SaveFolderPreset, SaveNativePreset, SavePlayingPreset, SaveSpotifyPreset, SaveWebhookConfig, TestWebhookAction,
} from '../../api.js';
import { WEBHOOKS_SAVED_EVENT } from '../../groupkeys.js';
import { NOTE_MAX, webhookSummary } from '../../webhooknote.js';
import {
  defaultWebhookBody, keyWebhookKind, keyWebhookSlots, normalizeWebhooks, sameKeyWebhook,
  webhookAction, webhookDraft, webhookDraftError, webhookKeyId, withKeyWebhook,
} from './keywebhook.js';
import { KEY_NOTE_FADE_MS, OK_FADE_MS, isOkTone, keyFailedVerdict, keyHolds, keySavingVerdict, keyVerdict } from '../feedback.js';
import { errorText } from './sectionmsg.js';
import { tabIndexFor } from '../../tabrow.js';
import { askKeyBlocks, keyBlockOn, keyBlocksSigOn, onKeyBlocksChange } from '../../views/music/keyblocks.js';
import { keyBlockBadgeHTML, keyBlockTip } from '../../spotifykeyblock.js';
import { syncKeyBlockTip, wireKeyBlockTips } from '../../keyblocktip.js';

// wireKeyBlocks repaints the keys when the editor's speaker says something new
// about its blocked Spotify accounts, and wires the badge's tooltip. Once.
let keyBlocksWired = false;
function wireKeyBlocks() {
  if (keyBlocksWired) return;
  keyBlocksWired = true;
  wireKeyBlockTips();
  onKeyBlocksChange((host) => { if (host === ed.host) paint(); });
}
import {
  EDITOR_SOURCES, SOURCE_LABEL_KEYS, defaultSlot, editorKeys, folderPayload, keyHintText,
  nowPlayingWhat, radioStations, refusalCode, savePlan, saveOutcome, spotifyRecentItems,
} from './keyeditormodel.js';

// The editor's model, about one speaker at a time.
const fresh = () => ({
  host: '',
  port: 0,
  presets: null,
  keysBusy: false,
  keysErr: '',
  slot: 0,
  busy: false,
  result: null,
  radio: { q: '', shownQ: '', busy: false, hits: null, err: '' },
  lib: { servers: null, busy: false, err: '', udn: '', stack: [], page: null, pageErr: '' },
  spotify: { items: null, busy: false, err: '' },
  // The speaker's webhook document (normalizeWebhooks), what was typed per
  // key and not saved yet (slot -> draft), and rev, bumped when the form
  // must be drawn anew from them (a read, a save): typing never redraws it.
  wh: { cfg: null, busy: false, err: '', drafts: {}, rev: 0 },
});

let ed = fresh();
let source = EDITOR_SOURCES[0];
let root = null;
let deps = {};
let speaker = '';
let box = null;
// The last picture of each redrawn part (paint), so a repaint touches only
// the parts whose content changed.
let parts = {};
// Bumped on every switch of speaker: an answer for the previous one is dropped.
let gen = 0;
// The key and the source a Radio key's choices asked for (aimKeyEditor), or
// null: { host, slot, mode, at }. Taken by the first paint for that speaker,
// once.
let aim = null;
// What gets the keyboard after the paint that took an aim: 'find' (the
// station search field) or 'favorites' (the first favourite).
let aimFocus = '';
// AIM_MS is how long an aim waits for its speaker's editor. The page opens
// at once; a visit much later must not land on an old choice.
export const AIM_MS = 30000;

// Transfer (#presetTransferBtn), once found: a rebuilt frame takes it down with
// the old slot, and the next paint puts it into the new one.
let transferBtn = null;

const L = (k, v) => t(`ui2.speakers.keyEditor.${k}`, v);
const n = () => keyNum(ed.slot, t);
// withCaps is a sentence about the chosen key as markup: a key pressed twice
// shows its two key caps in it.
const withCaps = (text, slot = ed.slot) => keyTextHTML(text, slot, t, escapeHtml);
const same = (b) => !!b && !!box && b.host === box.host && b.port === box.port;

// paintKeyEditor draws the editor into el for ctx.box (the page's speaker),
// named ctx.name. Called on every repaint of the page; it redraws only when
// something it shows changed. ctx.deps are the music views' save paths;
// ctx.reread asks for the keys again (the tab or the page was just opened).
export function paintKeyEditor(el, ctx = {}) {
  if (!el) return;
  // A rebuilt page brings an empty slot: draw it whatever the last picture was.
  const moved = el !== root || !el.firstChild;
  root = el;
  if (ctx.deps) deps = ctx.deps;
  speaker = ctx.name || '';
  const b = ctx.box || null;
  if (!b || !b.host) {
    box = null;
    if (el.innerHTML) el.innerHTML = '';
    parts = {};
    return;
  }
  if (!ed.host || b.host !== ed.host || b.port !== ed.port) {
    gen++;
    const keepQ = ed.radio.q;
    ed = fresh();
    ed.host = b.host;
    ed.port = b.port;
    ed.radio.q = keepQ;
    box = b;
    loadKeys();
    loadWebhooks();
    ensureSource();
  } else if (ctx.reread && !ed.busy) {
    loadKeys();
    loadWebhooks();
  }
  box = b;
  paint(moved);
}

// resetKeyEditor forgets the speaker (tests, and a page without a speaker).
export function resetKeyEditor() {
  ed = fresh();
  source = EDITOR_SOURCES[0];
  parts = {};
  aim = null;
  aimFocus = '';
  gen++;
}

// aimKeyEditor is how the choices of a Radio key (views/music/ui2keyedit.js)
// hands its "Find a station" and "Choose a favorite" to this editor: the
// next paint for host chooses key slot and opens the Radio source, mode
// 'find' with the keyboard in the station search, 'favorites' on the
// favourites list. The caller then opens the page on Keys and alarms
// (speakers/index.js openSpeakers with { key }). One editor writes keys from
// a choice, not a second picker.
export function aimKeyEditor({ host, slot, mode } = {}) {
  const s = Number(slot);
  aim = host && s > 0 ? { host, slot: s, mode: mode === 'favorites' ? 'favorites' : 'find', at: Date.now() } : null;
}

// openKeyEditorWebhook opens the editor's Webhook tab, on the chosen key or,
// when that is a key pressed twice (no webhook there), on key 1, and brings
// the editor into view with the keyboard on the tab. The remote key map's
// link (speaker.js) calls it; the editor sits on the same tab above it.
export function openKeyEditorWebhook() {
  if (!root || !box) return false;
  if (!webhookKeyId(ed.slot) && !ed.busy) { ed.slot = 1; ed.result = null; }
  source = 'webhook';
  ensureSource();
  paint();
  const tab = root.querySelector('#kaeTab-webhook');
  if (tab) {
    if (typeof tab.scrollIntoView === 'function') tab.scrollIntoView({ block: 'center' });
    tab.focus();
  }
  return true;
}

// keyEditorAim is the aim still waiting, or null (tests).
export function keyEditorAim() {
  return aim ? { ...aim } : null;
}

// takeAim applies a waiting aim when the editor shows its speaker: the key,
// the Radio tab and, for favourites, the list instead of earlier search
// hits. A save under way keeps it waiting, as a click on a key waits; an aim
// past AIM_MS is dropped.
function takeAim() {
  const a = aim;
  if (!a) return;
  if (Date.now() - a.at > AIM_MS) { aim = null; return; }
  if (a.host !== ed.host || ed.busy) return;
  aim = null;
  ed.slot = a.slot;
  ed.result = null;
  source = 'radio';
  if (a.mode === 'favorites') ed.radio = { ...ed.radio, q: '', hits: null, err: '', shownQ: '' };
  aimFocus = a.mode;
}

// focusAim puts the keyboard where the aim asked, once the page is on screen
// (the paint that takes an aim runs while the page is being switched to).
function focusAim() {
  const mode = aimFocus;
  aimFocus = '';
  const go = () => {
    if (!root) return;
    const el = mode === 'favorites'
      ? (root.querySelector('#kaePanelBody .kae-put[data-kind="fav"]') || root.querySelector('#kaePanel'))
      : root.querySelector('#kaeRadioQ');
    if (el && typeof el.focus === 'function') el.focus();
  };
  setTimeout(go, 0);
}

function paint(force = false) {
  if (!root || !box) return;
  takeAim();
  const doc = typeof document !== 'undefined' ? document : null;
  const active = doc ? doc.activeElement : null;
  const keep = active && root.contains(active) && active.dataset ? active.dataset.kf || '' : '';
  // The frame's own words are the language's: a switch of language draws it
  // anew (the page usually rebuilds then anyway).
  const lang = L('intro');
  if (force || parts.frame !== lang || !root.querySelector('.kae')) {
    root.innerHTML = frameHTML();
    parts = { frame: lang };
    wire();
  }
  const what = nowPlayingWhat(sameBoxIdentity(state.currentBox, box) ? state : {}, L('nowUnnamed'));
  setText('#kaeTitle', L('title', { name: speaker }));
  setText('#kaeKeysLabel', L('keysLabel', { name: speaker }));
  placeKeyActions();
  part('keys', [speaker, ed.presets, ed.keysErr, ed.slot, keyWebhookTips(), keyBlocksSigOn(ed.host, ed.presets), state.spotifyAccountNames || null], '#kaeKeyArea', keyAreaHTML);
  syncKeyBlockTip();
  paintNow(what);
  paintResult();
  paintTabs();
  paintSearchForm();
  // The favourites live in this computer's storage and change on Radio. The
  // query being typed is not part of it: the field is the frame's.
  const r = ed.radio;
  // The webhook form is drawn from the drafts, which typing changes without a
  // redraw: only a read or a save (rev) draws it anew.
  const wh = source === 'webhook' ? [ed.wh.busy, ed.wh.err, ed.wh.rev, !!ed.wh.cfg] : 0;
  part('panel', [speaker, source, ed.slot, ed.busy, r.shownQ, r.busy, r.hits, r.err, ed.lib, ed.spotify,
    source === 'radio' ? favStations().length : 0, wh], '#kaePanelBody', panelHTML);
  if (keep && doc && !root.contains(doc.activeElement)) {
    // A control that went with the repaint (Move, once the move is done)
    // hands the keyboard to the chosen key, the one the outcome is about.
    const again = root.querySelector(`[data-kf="${cssEscape(keep)}"]`)
      || root.querySelector(`[data-kf="key-${ed.slot}"]`);
    if (again && typeof again.focus === 'function') again.focus();
  }
  if (aimFocus) focusAim();
}

// placeKeyActions moves Transfer from wherever it is into its slot beside the
// editor's heading ("Assign keys on ..."; the keys' own "Keys of ..." only
// names their group for a screen reader, so the card does not say the same
// thing twice), before the frame's own Print stickers, once per frame: a
// repaint that finds it there moves nothing, so a button that has the
// keyboard keeps it. deps.syncKeyActions brings both up to date right away
// (Transfer is off without another speaker; Print stickers wears its
// out-of-date dot and gets its handler) instead of at the next status poll.
function placeKeyActions() {
  const slot = root.querySelector('#kaeKeyActions');
  if (!slot) return;
  const doc = typeof document !== 'undefined' ? document : null;
  const foundTransfer = doc ? doc.getElementById('presetTransferBtn') : null;
  if (foundTransfer) transferBtn = foundTransfer;
  let moved = false;
  if (transferBtn && transferBtn.parentNode !== slot) {
    slot.insertBefore(transferBtn, slot.firstChild);
    moved = true;
  }
  const stickers = slot.querySelector('#kaeStickerBtn');
  const fresh = !!stickers && !stickers.dataset.wired;
  if ((moved || fresh) && typeof deps.syncKeyActions === 'function') deps.syncKeyActions();
}

// part redraws one part of the frame when what it shows changed.
function part(name, what, sel, html) {
  const s = JSON.stringify(what);
  if (parts[name] === s) return;
  const el = root.querySelector(sel);
  if (!el) return;
  parts[name] = s;
  el.innerHTML = html();
}

function setText(sel, text) {
  const el = root.querySelector(sel);
  if (el && el.textContent !== text) el.textContent = text;
}

function setAttr(el, name, value) {
  if (!el) return;
  if (value === null) {
    if (el.hasAttribute(name)) el.removeAttribute(name);
  } else if (el.getAttribute(name) !== value) {
    el.setAttribute(name, value);
  }
}

function cssEscape(s) {
  return String(s).replace(/["\\]/g, '\\$&');
}

// paintNow updates the "what plays" line and its button in place: what plays
// changes with every song, and a rebuild would cost the button its focus and
// its pressed state.
function paintNow(what) {
  setText('#kaeNowText', what ? L('nowPlays', { name: speaker, what }) : L('nowNothing', { name: speaker }));
  const b = root.querySelector('#kaeSaveNow');
  if (!b) return;
  const label = ed.slot ? L('nowPut', { n: n() }) : L('nowPutNoKey');
  const html = withCaps(label);
  if (b.dataset.words !== html) { b.dataset.words = html; b.innerHTML = html; }
  setAttr(b, 'aria-disabled', ed.busy || !ed.slot ? 'true' : null);
  setAttr(b, 'aria-describedby', ed.presets ? 'kaeHint' : null);
}

// paintResult changes the words inside the outcome line, never the line: it
// is the live region, and one that is replaced arrives with its words already
// in it, which screen readers do not reliably announce.
function paintResult() {
  const el = root.querySelector('#kaeResult');
  if (!el) return;
  const r = ed.result;
  const cls = `kae-result${r && r.tone ? ` kae-result--${r.tone}` : ''}`;
  if (el.className !== cls) el.className = cls;
  const s = JSON.stringify([r, ed.busy, ed.slot]);
  if (parts.result === s) return;
  parts.result = s;
  el.innerHTML = resultInnerHTML();
}

function paintTabs() {
  root.querySelectorAll('.kae-tab').forEach((b) => {
    const on = b.dataset.src === source;
    setAttr(b, 'aria-selected', String(on));
    setAttr(b, 'tabindex', on ? '0' : '-1');
  });
  setAttr(root.querySelector('#kaePanel'), 'aria-labelledby', `kaeTab-${source}`);
}

// paintSearchForm shows the station search on Radio only, and puts a query
// the editor changed itself (cleared by "Show favourites") into the field,
// never while the user types in it.
function paintSearchForm() {
  const form = root.querySelector('#kaeRadioForm');
  if (!form) return;
  form.hidden = source !== 'radio';
  const q = form.querySelector('#kaeRadioQ');
  const typing = q && typeof document !== 'undefined' && document.activeElement === q;
  if (q && !typing && q.value !== ed.radio.q) q.value = ed.radio.q;
}

// ---------- markup ----------

// frameHTML is the part of the editor that stays across repaints; paint fills
// its slots.
function frameHTML() {
  return `
    <section class="u-card kae" aria-labelledby="kaeTitle">
      <div class="kae-keys-head">
        <h3 class="kae-title" id="kaeTitle"></h3>
        <div class="kae-key-actions" id="kaeKeyActions">${stickerEditorButtonHTML()}</div>
      </div>
      <p class="kae-intro">${escapeHtml(L('intro'))}</p>
      <div class="kae-grid">
        <div class="kae-keys">
          <h4 class="u-sr-only" id="kaeKeysLabel"></h4>
          <div class="kae-keyarea" id="kaeKeyArea"></div>
          <div class="kae-now">
            <p class="kae-now-text" id="kaeNowText"></p>
            <button type="button" class="u-btn u-btn--primary kae-now-put" id="kaeSaveNow" data-kf="savenow"></button>
          </div>
          <div class="kae-result" id="kaeResult" role="status" aria-live="polite"></div>
        </div>
        <div class="kae-src">
          <div class="kae-tabs" role="tablist" aria-label="${escapeAttr(L('srcLabel'))}">${tabsHTML()}</div>
          <div class="kae-panel" role="tabpanel" id="kaePanel" aria-labelledby="kaeTab-${source}" tabindex="0">${searchFormHTML()}<div id="kaePanelBody"></div></div>
        </div>
      </div>
    </section>`;
}

const busyAttr = () => (ed.busy || !ed.slot ? ' aria-disabled="true"' : '');

// keyAreaHTML is the keys and the hint under them.
function keyAreaHTML() {
  const keys = ed.presets ? editorKeys(box, ed.presets, t, state.spotifyAccountNames) : [];
  // A chosen key whose Spotify account is blocked says why under the keys
  // too: the badge on a key button has no focus stop of its own (#2353).
  const block = ed.presets ? blockOf(ed.slot) : null;
  const why = block ? ` ${keyBlockTip(block, t)}` : '';
  return keysHTML(keys)
    + (ed.presets ? `<p class="kae-hint" id="kaeHint">${withCaps(keyHintText(keys, ed.slot, t) + why)}</p>` : '')
    + renameRowHTML(keys);
}

// renameRowHTML is Rename for the chosen key. In UI 2.0 a key is renamed here,
// not on its tile: the tile keeps Copy to other keys and Clear, which are used
// far more often (Jens and shorty310, discussion #1587, 2026-12-21). '' for an
// empty key, which has no name to change.
function renameRowHTML(keys) {
  const k = keys.find((x) => x.slot === ed.slot);
  if (!k || k.empty || typeof deps.renamePresetKey !== 'function') return '';
  return `<p class="kae-key-tools"><button type="button" class="u-btn u-btn--secondary kae-rename" id="kaeRename" data-kf="rename"${busyAttr()}>${withCaps(L('rename', { n: n() }))}</button></p>`;
}

// blockOf is the "Blocked" badge of the key on slot (spotifykeyblock.js), null
// for a key that plays or a speaker that has not said.
function blockOf(slot) {
  const p = (ed.presets || []).find((x) => x && x.slot === slot);
  return p ? keyBlockOn(ed.host, p) : null;
}

function keysHTML(keys) {
  if (ed.keysErr) {
    return `<div class="kae-state kae-state--error" role="alert"><p>${escapeHtml(L('keysFailed', { name: speaker, detail: ed.keysErr }))}</p>`
      + `<button type="button" class="u-btn u-btn--secondary kae-keys-retry" data-kf="keysretry">${escapeHtml(t('ui2.speakers.speaker.tryAgain'))}</button></div>`;
  }
  if (!ed.presets) return `<p class="kae-state" role="status">${escapeHtml(L('keysLoading', { name: speaker }))}</p>`;
  // A key that sends a web request when pressed says so on its tile, in
  // words (part of its name for a screen reader), not by a colour. Its
  // tooltip says what the request does: the user's note, or the automatic
  // description (webhooknote.js).
  const hooked = new Map(keyWebhookTips());
  const rows = [1, 2].map((row) => {
    const list = keys.filter((k) => k.row === row);
    if (!list.length) return '';
    const head = row === 2 ? `<p class="kae-row-label">${escapeHtml(L('rowTwice'))}</p>` : '';
    return head + `<div class="kae-keylist">${list.map((k) => {
      const on = k.slot === ed.slot;
      const badge = (hooked.has(k.slot) ? `<span class="kae-key-badge" title="${escapeAttr(hooked.get(k.slot))}">${escapeHtml(L('whBadge'))}</span>` : '')
        + keyBlockBadgeHTML(blockOf(k.slot), t, { slot: k.slot, scope: 'editor', inButton: true });
      return `<button type="button" class="kae-key${on ? ' is-chosen' : ''}${k.empty ? ' is-empty' : ''}" data-slot="${k.slot}" data-kf="key-${k.slot}" aria-pressed="${on}">`
        + `<span class="kae-key-top"><span class="kae-key-n">${keyNumHTML(k.slot, t, escapeHtml)}</span>${badge}</span>`
        + `<span class="kae-key-name">${escapeHtml(k.empty ? L('keyEmpty') : k.name)}</span>`
        + keyDetailsHTML(k.details)
        + '</button>';
    }).join('')}</div>`;
  }).join('');
  return `<div class="kae-keyrows" role="group" aria-labelledby="kaeKeysLabel">${rows}</div>`;
}

// keyDetailsHTML is a key's details, one line each, under its name: where it
// plays from, its bitrate, its Spotify account (keyeditormodel.js
// editorKeys). In the muted colour of the name, never Spotify green: a
// coloured line read like a status (discussion #1587). Part of the button's
// name, so a screen reader hears them with the key.
function keyDetailsHTML(details) {
  return (details || []).map((d) => `<span class="kae-key-detail">${escapeHtml(d)}</span>`).join('');
}

// resultInnerHTML is the words of the outcome line and, after a 409, the move.
// The line itself (#kaeResult) is the frame's, so a screen reader hears it
// change.
function resultInnerHTML() {
  const r = ed.result;
  if (!r) return '';
  const move = r.move
    ? `<button type="button" class="u-btn u-btn--secondary kae-move" data-kf="move"${busyAttr()}>${withCaps(t('preset.moveButton', { n: keyNum(r.move.to, t) }), r.move.to)}</button>`
    : '';
  return `<span class="kae-result-text">${withCaps(r.text)}</span>${move}`;
}

function tabsHTML() {
  return EDITOR_SOURCES.map((s) => {
    const on = s === source;
    return `<button type="button" role="tab" class="kae-tab" id="kaeTab-${s}" data-src="${s}" data-kf="tab-${s}" aria-controls="kaePanel" aria-selected="${on}" tabindex="${on ? 0 : -1}">${escapeHtml(t(SOURCE_LABEL_KEYS[s]))}</button>`;
  }).join('');
}

function panelHTML() {
  if (source === 'library') return libraryHTML();
  if (source === 'spotify') return spotifyHTML();
  if (source === 'webhook') return webhookHTML();
  return radioHTML();
}

// ---------- the Webhook tab ----------

// keyWebhookTips is [slot, what its webhook does] for every key of the first
// row that sends one, for the badges' tooltips.
function keyWebhookTips() {
  const cfg = ed.wh.cfg;
  return keyWebhookSlots(cfg).map((s) => [s, webhookSummary(cfg.buttons[webhookKeyId(s)], t).text]);
}

// draftFor is the chosen key's request as the form shows it: what was typed
// and not saved yet, else what the speaker keeps, else a new one.
function draftFor(slot) {
  return ed.wh.drafts[slot] || webhookDraft(ed.wh.cfg, slot, box && box.deviceID);
}

function setDraft(patch) {
  const slot = ed.slot;
  if (!webhookKeyId(slot)) return;
  ed.wh.drafts[slot] = { ...draftFor(slot), ...patch };
}

// whMoreHTML points to the remote key map below, where the keys that are no
// preset key (AUX, Power, Back, Forward, Play/Pause, the thumbs) and a Wake-on-
// LAN or UDP packet are set.
function whMoreHTML() {
  return `<p class="kae-note kae-wh-more-line">${escapeHtml(L('whMore'))} `
    + `<button type="button" class="u-btn u-btn--secondary kae-wh-more" data-kf="wh-more">${escapeHtml(L('whMoreBtn'))}</button></p>`;
}

function webhookHTML() {
  const w = ed.wh;
  if (!webhookKeyId(ed.slot)) return `<p class="kae-note">${escapeHtml(L('whRowTwo'))}</p>${whMoreHTML()}`;
  if (w.err && !w.cfg) {
    return `<div class="kae-state kae-state--error" role="alert"><p>${escapeHtml(L('whFailed', { name: speaker, detail: w.err }))}</p>`
      + `<button type="button" class="u-btn u-btn--secondary kae-wh-retry" data-kf="whretry">${escapeHtml(t('ui2.speakers.speaker.tryAgain'))}</button></div>`;
  }
  if (!w.cfg) return stateLine(L('whLoading', { name: speaker }));
  const num = n();
  const kind = keyWebhookKind(w.cfg, ed.slot);
  if (kind) return `<p class="kae-note">${escapeHtml(L(kind === 'wol' ? 'whOtherWol' : 'whOtherUdp', { n: num }))}</p>${whMoreHTML()}`;
  const d = draftFor(ed.slot);
  const methods = ['POST', 'GET', ...(['POST', 'GET'].includes(d.method) ? [] : [d.method])];
  const opt = (v, label, on) => `<option value="${escapeAttr(v)}"${on ? ' selected' : ''}>${escapeHtml(label)}</option>`;
  const dis = ed.busy ? ' aria-disabled="true"' : '';
  return `<p class="kae-note">${escapeHtml(L('whIntro', { n: num, name: speaker }))}</p>`
    + '<form class="kae-wh" id="kaeWhForm" novalidate>'
    + `<label class="kae-check"><input type="checkbox" id="kaeWhOn" data-kf="wh-on"${d.enabled ? ' checked' : ''}> ${escapeHtml(L('whEnabled', { n: num }))}</label>`
    + `<label class="kae-label" for="kaeWhUrl">${escapeHtml(L('whUrl'))}</label>`
    + `<input type="url" class="kae-input kae-wh-field" id="kaeWhUrl" data-kf="wh-url" value="${escapeAttr(d.url)}" placeholder="${escapeAttr(t('settingsView.webhookUrlPlaceholder'))}" autocomplete="off" spellcheck="false">`
    + `<label class="kae-label" for="kaeWhNote">${escapeHtml(t('settingsView.webhookNoteLabel'))}</label>`
    + `<input type="text" class="kae-input kae-wh-field" id="kaeWhNote" data-kf="wh-note" maxlength="${NOTE_MAX}" value="${escapeAttr(d.note || '')}" placeholder="${escapeAttr(t('settingsView.webhookNotePlaceholder'))}" autocomplete="off">`
    + '<div class="kae-wh-row">'
    + `<span class="kae-wh-cell"><label class="kae-label" for="kaeWhMethod">${escapeHtml(L('whMethod'))}</label>`
    + `<select class="kae-input kae-select" id="kaeWhMethod" data-kf="wh-method">${methods.map((m) => opt(m, m, m === d.method)).join('')}</select></span>`
    + `<span class="kae-wh-cell kae-wh-cell--wide"><label class="kae-label" for="kaeWhMode">${escapeHtml(L('whMode', { n: num }))}</label>`
    + `<select class="kae-input kae-select" id="kaeWhMode" data-kf="wh-mode">`
    + opt('additional', t('settingsView.webhookModeAdditional'), d.mode !== 'replace')
    + opt('replace', t('settingsView.webhookModeReplace'), d.mode === 'replace')
    + '</select></span></div>'
    + `<div class="kae-wh-body" id="kaeWhBodyRow"${d.method === 'GET' ? ' hidden' : ''}>`
    + `<label class="kae-label" for="kaeWhBody">${escapeHtml(L('whBody'))}</label>`
    + `<textarea class="kae-input kae-textarea kae-wh-field" id="kaeWhBody" data-kf="wh-body" rows="3" spellcheck="false" aria-describedby="kaeWhBodyHint">${escapeHtml(d.body)}</textarea>`
    + `<p class="kae-note" id="kaeWhBodyHint">${escapeHtml(L('whBodyHint'))} `
    + `<button type="button" class="u-btn u-btn--secondary kae-wh-default" data-kf="wh-default">${escapeHtml(L('whBodyDefault'))}</button></p></div>`
    + '<div class="kae-wh-acts">'
    + `<button type="button" class="u-btn u-btn--secondary kae-wh-test" data-kf="wh-test" aria-label="${escapeAttr(L('whTestName', { n: num, name: speaker }))}"${dis}>${escapeHtml(L('whTest'))}</button>`
    + `<button type="submit" class="u-btn u-btn--primary kae-wh-save" data-kf="wh-save" aria-label="${escapeAttr(L('whSaveName', { n: num, name: speaker }))}"${dis}>${escapeHtml(L('whSave', { n: num }))}</button>`
    + '</div></form>'
    + whMoreHTML();
}

// putButton is the one action of a source row: its words say the key, its name
// what goes on which key of which speaker.
function putButton(kind, i, what, words = '') {
  const label = ed.slot ? L('putName', { what, n: n(), name: speaker }) : `${L('putNoKey')}: ${what}`;
  const text = ed.slot ? (words || L('put', { n: n() })) : L('putNoKey');
  return `<button type="button" class="u-btn u-btn--secondary kae-put" data-kind="${kind}" data-i="${i}" data-kf="put-${kind}-${i}" aria-label="${escapeAttr(label)}" title="${escapeAttr(label)}"${busyAttr()}>${withCaps(text)}</button>`;
}

function itemHTML(name, sub, button) {
  return `<li class="kae-item"><span class="kae-item-text"><span class="kae-item-name">${escapeHtml(name)}</span>`
    + `${sub ? `<span class="kae-item-sub">${escapeHtml(sub)}</span>` : ''}</span>${button}</li>`;
}

function stateLine(text, tone = 'info') {
  return `<p class="kae-state${tone === 'error' ? ' kae-state--error' : ''}" role="${tone === 'error' ? 'alert' : 'status'}">${escapeHtml(text)}</p>`;
}

// searchFormHTML is the station search of the Radio tab. It is part of the
// frame (paintSearchForm hides it on the other tabs), so what is typed, the
// caret and an input method's composition survive every repaint.
function searchFormHTML() {
  return `<form class="kae-search" role="search" id="kaeRadioForm"${source === 'radio' ? '' : ' hidden'}>`
    + `<label class="kae-label" for="kaeRadioQ">${escapeHtml(L('radioSearchLabel'))}</label>`
    + `<span class="kae-search-row"><input type="search" class="kae-input" id="kaeRadioQ" data-kf="radioq" value="${escapeAttr(ed.radio.q)}" autocomplete="off">`
    + `<button type="submit" class="u-btn u-btn--secondary" data-kf="radiogo">${escapeHtml(L('search'))}</button></span></form>`;
}

function radioHTML() {
  const r = ed.radio;
  let body;
  if (r.busy) body = stateLine(L('searching'));
  else if (r.err) body = stateLine(L('searchFailed', { detail: r.err }), 'error');
  else if (r.hits) {
    body = `<h4 class="kae-sub">${escapeHtml(L('radioHits', { q: r.shownQ }))}</h4>`
      + (r.hits.length
        ? `<ul class="kae-items">${r.hits.map((s, i) => itemHTML(s.name, stationSub(s), putButton('hit', i, s.name))).join('')}</ul>`
        : stateLine(L('radioNoHits', { q: r.shownQ })))
      + `<button type="button" class="u-btn u-btn--secondary kae-favs" data-kf="favs">${escapeHtml(L('radioShowFavs'))}</button>`;
  } else {
    const favs = favStations();
    body = `<h4 class="kae-sub">${escapeHtml(t('ui2.radio.favorites'))}</h4>`
      + (favs.length
        ? `<ul class="kae-items">${favs.map((s, i) => itemHTML(s.name, stationSub(s), putButton('fav', i, s.name))).join('')}</ul>`
        : stateLine(L('radioNoFavs')));
  }
  return body;
}

function stationSub(s) {
  return [s.countrycode, s.codec, s.bitrate ? `${s.bitrate} kbit/s` : ''].filter(Boolean).join(' · ');
}

function favStations() {
  let store = [];
  try { store = typeof deps.loadFavStore === 'function' ? deps.loadFavStore() : []; } catch { store = []; }
  return radioStations(store);
}

function libraryHTML() {
  const l = ed.lib;
  if (l.busy) return stateLine(L('libLoading'));
  if (l.err) {
    return `<div class="kae-state kae-state--error" role="alert"><p>${escapeHtml(L('libFailed', { detail: l.err }))}</p>`
      + `<button type="button" class="u-btn u-btn--secondary kae-lib-retry" data-kf="libretry">${escapeHtml(t('ui2.speakers.speaker.tryAgain'))}</button></div>`;
  }
  if (!l.servers) return stateLine(L('libLoading'));
  if (!l.udn) {
    if (!l.servers.length) return stateLine(L('libNone'));
    return `<h4 class="kae-sub">${escapeHtml(L('libServers'))}</h4><ul class="kae-items">${l.servers.map((s, i) => {
      const name = s.friendlyName || s.address || '';
      return `<li class="kae-item"><button type="button" class="kae-open" data-srv="${i}" data-kf="srv-${i}">`
        + `<span class="kae-item-name">${escapeHtml(name)}</span><span class="kae-chev" aria-hidden="true">&rsaquo;</span></button></li>`;
    }).join('')}</ul>`;
  }
  const top = l.stack[l.stack.length - 1] || { title: '' };
  const up = l.stack.length > 1 ? l.stack[l.stack.length - 2].title : L('libServers');
  const back = `<button type="button" class="u-btn u-btn--secondary kae-back" data-kf="libback" aria-label="${escapeAttr(t('ui2.library.backTo', { name: up }))}">${escapeHtml(t('ui2.library.back'))}</button>`;
  const head = `<div class="kae-lib-head">${back}<h4 class="kae-sub kae-lib-title">${escapeHtml(top.title)}</h4></div>`;
  if (l.pageErr) return head + stateLine(L('libFailed', { detail: l.pageErr }), 'error');
  if (!l.page) return head + stateLine(L('libLoading'));
  const folders = (l.page.containers || []).map((c, i) => `<li class="kae-item"><button type="button" class="kae-open" data-cid="${i}" data-kf="cid-${i}">`
    + `<span class="kae-item-name">${escapeHtml(c.title || '')}</span><span class="kae-chev" aria-hidden="true">&rsaquo;</span></button></li>`).join('');
  const songs = (l.page.items || []).filter((it) => it && it.streamURL);
  const tracks = songs.map((it, i) => itemHTML(it.title || '', [it.artist, it.album].filter(Boolean).join(' · '), putButton('track', i, it.title || ''))).join('');
  const folderAct = l.stack.length > 1
    ? (songs.length
      ? `<div class="kae-folder-act">${putButton('folder', 0, top.title, L('putFolder', { n: n() }))}</div>`
      : `<p class="kae-note">${escapeHtml(L('libNoSongs'))}</p>`)
    : '';
  const list = folders || tracks ? `<ul class="kae-items">${folders}${tracks}</ul>` : stateLine(L('libEmpty'));
  return head + folderAct + list;
}

function spotifyHTML() {
  const sp = ed.spotify;
  const intro = `<p class="kae-note">${escapeHtml(L('spotifyIntro', { name: speaker }))}</p>`;
  if (sp.busy || !sp.items) return intro + stateLine(L('spotifyLoading', { name: speaker }));
  if (sp.err) return intro + stateLine(L('spotifyFailed', { name: speaker, detail: sp.err }), 'error');
  if (!sp.items.length) return intro + stateLine(L('spotifyNone', { name: speaker }));
  return `${intro}<ul class="kae-items">${sp.items.map((it, i) => itemHTML(it.name, '', putButton('spotify', i, it.name))).join('')}</ul>`;
}

// ---------- wiring ----------

// wire attaches the editor's handlers once per frame (paint): the parts that
// are redrawn inside it are reached by delegation, so they need none of their
// own.
function wire() {
  const keysCol = root.querySelector('.kae-keys');
  if (keysCol) {
    keysCol.addEventListener('click', (e) => {
      const k = e.target.closest('.kae-key');
      if (k) {
        if (ed.busy) return;
        ed.slot = Number(k.dataset.slot) || ed.slot;
        ed.result = null;
        paint();
        return;
      }
      if (e.target.closest('.kae-keys-retry')) { loadKeys(); return; }
      if (e.target.closest('#kaeSaveNow')) { if (!ed.busy) saveWhatPlays(); return; }
      if (e.target.closest('#kaeRename')) { if (!ed.busy) renameChosen(); return; }
      if (e.target.closest('.kae-move')) { if (!ed.busy) moveHere(); }
    });
  }
  const tabs = root.querySelector('.kae-tabs');
  if (tabs) {
    tabs.addEventListener('click', (e) => {
      const b = e.target.closest('.kae-tab');
      if (b) pickSource(b.dataset.src);
    });
    tabs.addEventListener('keydown', (e) => {
      const b = e.target.closest('.kae-tab');
      if (!b) return;
      const list = [...tabs.querySelectorAll('.kae-tab')];
      const rtl = getComputedStyle(tabs).direction === 'rtl';
      const to = tabIndexFor(e.key, list.indexOf(b), list.length, rtl);
      if (to < 0) return;
      e.preventDefault();
      pickSource(list[to].dataset.src, true);
    });
  }
  const panel = root.querySelector('#kaePanel');
  if (!panel) return;
  const form = panel.querySelector('#kaeRadioForm');
  if (form) {
    const q = form.querySelector('#kaeRadioQ');
    // Kept as typed, for a search started later and for the next speaker's
    // editor. Nothing is redrawn: the field is the frame's.
    if (q) q.addEventListener('input', () => { ed.radio.q = q.value; });
    form.addEventListener('submit', (e) => { e.preventDefault(); searchRadio(q ? q.value : ''); });
  }
  const body = panel.querySelector('#kaePanelBody');
  if (!body) return;
  body.addEventListener('click', (e) => {
    const put = e.target.closest('.kae-put');
    if (put) { if (!ed.busy) putItem(put.dataset.kind, Number(put.dataset.i)); return; }
    const srv = e.target.closest('.kae-open[data-srv]');
    if (srv) { openServer(Number(srv.dataset.srv)); return; }
    const cid = e.target.closest('.kae-open[data-cid]');
    if (cid) { openFolder(Number(cid.dataset.cid)); return; }
    if (e.target.closest('.kae-back')) { libBack(); return; }
    if (e.target.closest('.kae-lib-retry')) { loadServers(); return; }
    if (e.target.closest('.kae-wh-retry')) { loadWebhooks(); return; }
    if (e.target.closest('.kae-wh-test')) { if (!ed.busy) testWebhook(); return; }
    if (e.target.closest('.kae-wh-more')) { openKeyMap(); return; }
    if (e.target.closest('.kae-wh-default')) {
      const body = defaultWebhookBody(ed.slot, box && box.deviceID);
      setDraft({ body });
      const f = root.querySelector('#kaeWhBody');
      if (f) { f.value = body; f.focus(); }
      return;
    }
    if (e.target.closest('.kae-favs')) {
      ed.radio = { ...ed.radio, q: '', hits: null, err: '', shownQ: '' };
      paint();
    }
  });
  // The webhook form: what is typed goes into the key's draft, nothing is
  // redrawn (the fields are the user's while they type).
  body.addEventListener('input', (e) => {
    const id = e.target && e.target.id;
    if (id === 'kaeWhUrl') {
      setDraft({ url: e.target.value });
      if (e.target.hasAttribute('aria-invalid')) e.target.removeAttribute('aria-invalid');
    } else if (id === 'kaeWhBody') {
      setDraft({ body: e.target.value });
    } else if (id === 'kaeWhNote') {
      setDraft({ note: e.target.value });
    }
  });
  body.addEventListener('change', (e) => {
    const el = e.target;
    if (!el) return;
    if (el.id === 'kaeWhOn') setDraft({ enabled: !!el.checked });
    else if (el.id === 'kaeWhMode') setDraft({ mode: el.value === 'replace' ? 'replace' : 'additional' });
    else if (el.id === 'kaeWhMethod') {
      setDraft({ method: el.value });
      // A GET sends no body: its field goes, and comes back with POST.
      const row = root.querySelector('#kaeWhBodyRow');
      if (row) row.hidden = el.value === 'GET';
    }
  });
  body.addEventListener('submit', (e) => {
    if (!e.target || e.target.id !== 'kaeWhForm') return;
    e.preventDefault();
    if (!ed.busy) saveWebhook();
  });
}

function pickSource(src, focus = false) {
  if (!EDITOR_SOURCES.includes(src)) return;
  source = src;
  ensureSource();
  paint();
  if (focus) {
    const tab = root && root.querySelector(`#kaeTab-${src}`);
    if (tab) tab.focus();
  }
}

// ensureSource reads what the open source tab lists, the first time it is
// shown for this speaker.
function ensureSource() {
  if (source === 'library' && !ed.lib.servers && !ed.lib.busy && !ed.lib.err) loadServers();
  if (source === 'spotify' && !ed.spotify.items && !ed.spotify.busy && !ed.spotify.err) loadSpotify();
  if (source === 'webhook' && !ed.wh.cfg && !ed.wh.busy && !ed.wh.err && ed.host) loadWebhooks();
}

// ---------- reads ----------

async function loadKeys() {
  const g = gen;
  const b = { host: ed.host, port: ed.port };
  ed.keysBusy = true;
  ed.keysErr = '';
  paint();
  try {
    const list = await GetPresets(b.host, b.port);
    if (g !== gen) return;
    ed.presets = Array.isArray(list) ? list : [];
    ed.slot = defaultSlot(editorKeys(box, ed.presets, t), ed.slot);
    // The badges of Spotify keys whose account is blocked (#2353): one read
    // of the speaker's Spotify info when it has said nothing lately.
    wireKeyBlocks();
    askKeyBlocks(box, ed.presets);
  } catch (err) {
    if (g !== gen) return;
    ed.keysErr = errorText(err);
  } finally {
    if (g === gen) {
      ed.keysBusy = false;
      paint();
    }
  }
}

async function searchRadio(q) {
  const query = String(q || '').trim();
  ed.radio.q = query;
  if (!query) {
    ed.radio = { ...ed.radio, hits: null, err: '', shownQ: '' };
    paint();
    return;
  }
  const g = gen;
  ed.radio = { ...ed.radio, busy: true, err: '', hits: null, shownQ: query };
  paint();
  try {
    const hits = await RadioSearch({ q: query, limit: 30, order: 'votes', top: false, onlyok: true });
    if (g !== gen) return;
    ed.radio.hits = (Array.isArray(hits) ? hits : []).filter((s) => s && s.name && (s.url_resolved || s.url));
  } catch (err) {
    if (g !== gen) return;
    ed.radio.err = errorText(err);
  } finally {
    if (g === gen) {
      ed.radio.busy = false;
      paint();
    }
  }
}

async function loadServers() {
  const g = gen;
  ed.lib = { ...ed.lib, busy: true, err: '' };
  paint();
  try {
    const list = await ListMediaServers(3);
    if (g !== gen) return;
    ed.lib.servers = Array.isArray(list) ? list : [];
  } catch (err) {
    if (g !== gen) return;
    ed.lib.err = errorText(err);
  } finally {
    if (g === gen) {
      ed.lib.busy = false;
      paint();
    }
  }
}

function openServer(i) {
  const srv = (ed.lib.servers || [])[i];
  if (!srv) return;
  ed.lib.udn = srv.udn;
  ed.lib.stack = [{ id: '0', title: srv.friendlyName || srv.address || '' }];
  browse(true);
}

function openFolder(i) {
  const c = ((ed.lib.page && ed.lib.page.containers) || [])[i];
  if (!c) return;
  ed.lib.stack = [...ed.lib.stack, { id: String(c.id), title: c.title || '' }];
  browse(true);
}

function libBack() {
  if (ed.lib.stack.length > 1) {
    ed.lib.stack = ed.lib.stack.slice(0, -1);
    browse(true);
    return;
  }
  ed.lib = { ...ed.lib, udn: '', stack: [], page: null, pageErr: '' };
  paint();
  focusIn('.kae-open');
}

async function browse(focusHead) {
  const g = gen;
  const top = ed.lib.stack[ed.lib.stack.length - 1];
  const at = ed.lib.stack.length;
  ed.lib.page = null;
  ed.lib.pageErr = '';
  paint();
  if (focusHead) focusIn('.kae-back');
  try {
    const page = await BrowseLibrary(ed.lib.udn, top.id, 0, 200);
    if (g !== gen || ed.lib.stack.length !== at) return;
    ed.lib.page = page || { containers: [], items: [] };
  } catch (err) {
    if (g !== gen || ed.lib.stack.length !== at) return;
    ed.lib.pageErr = errorText(err);
  }
  paint();
}

async function loadSpotify() {
  const g = gen;
  const b = { host: ed.host, port: ed.port };
  ed.spotify = { items: null, busy: true, err: '' };
  paint();
  try {
    const recent = await RecentPlayed(b.host, b.port);
    if (g !== gen) return;
    ed.spotify.items = spotifyRecentItems(recent);
  } catch (err) {
    if (g !== gen) return;
    ed.spotify.items = [];
    ed.spotify.err = errorText(err);
  } finally {
    if (g === gen) {
      ed.spotify.busy = false;
      paint();
    }
  }
}

// loadWebhooks reads the speaker's webhook document: the badges on the keys
// and the Webhook tab come from it. An agent without one leaves the badges
// off and the tab says so, with a way to try again.
async function loadWebhooks() {
  const g = gen;
  const b = { host: ed.host, port: ed.port };
  if (!b.host) return;
  ed.wh = { ...ed.wh, busy: true, err: '' };
  paint();
  try {
    const raw = await GetWebhooks(b.host, b.port);
    if (g !== gen) return;
    ed.wh.cfg = normalizeWebhooks(raw);
    ed.wh.rev++;
  } catch (err) {
    if (g !== gen) return;
    ed.wh.err = errorText(err);
  } finally {
    if (g === gen) {
      ed.wh.busy = false;
      paint();
    }
  }
}

// The other place that edits the document, the remote key map below, saved:
// its entries come in, and a key's request typed here and not saved stays.
if (typeof window !== 'undefined') {
  window.addEventListener(WEBHOOKS_SAVED_EVENT, (e) => {
    const d = e && e.detail;
    if (!d || d.from === 'editor' || !d.cfg || d.host !== ed.host) return;
    ed.wh.cfg = normalizeWebhooks(d.cfg);
    ed.wh.err = '';
    ed.wh.rev++;
    paint();
  });
}

function announceWebhooks(b, cfg) {
  try {
    window.dispatchEvent(new CustomEvent(WEBHOOKS_SAVED_EVENT, { detail: { host: b.host, port: b.port, cfg: JSON.parse(JSON.stringify(cfg)), from: 'editor' } }));
  } catch { /* nobody listens */ }
}

// whRefused says what keeps the draft from going out, in the editor's line,
// and puts the keyboard on the address field it is about.
function whRefused(key) {
  ed.result = { tone: 'error', text: L(key) };
  paint();
  const f = root && root.querySelector('#kaeWhUrl');
  if (f) {
    f.setAttribute('aria-invalid', 'true');
    f.focus();
  }
}

// saveWebhook keeps the chosen key's request on the speaker: a fresh read of
// the whole document, this key's entry changed, the whole document written
// back (withKeyWebhook), so the other keys and the thumbs entry stay as they
// are. Done only when a read after the save shows the entry.
async function saveWebhook() {
  if (ed.busy || !box) return;
  const slot = ed.slot;
  if (!webhookKeyId(slot)) return;
  const draft = draftFor(slot);
  const bad = webhookDraftError(draft);
  if (bad) { whRefused(bad); return; }
  const b = box;
  const g = gen;
  const num = keyNum(slot, t);
  const spk = speaker;
  ed.busy = true;
  ed.result = { tone: 'busy', text: L('whSaving', { n: num, name: spk }) };
  paint();
  let result;
  try {
    const fresh = normalizeWebhooks(await GetWebhooks(b.host, b.port));
    const next = withKeyWebhook(fresh, slot, draft);
    await SaveWebhookConfig(b.host, b.port, next);
    let back = null;
    try { back = normalizeWebhooks(await GetWebhooks(b.host, b.port)); } catch { back = null; }
    if (g !== gen) return;
    ed.wh.cfg = back || next;
    ed.wh.err = '';
    delete ed.wh.drafts[slot];
    ed.wh.rev++;
    announceWebhooks(b, ed.wh.cfg);
    if (!back || !sameKeyWebhook(back, next, slot)) result = { tone: 'warn', text: L('whNotConfirmed', { n: num, name: spk }) };
    else result = { tone: 'ok', text: L(draft.enabled ? 'whSaved' : 'whSavedOff', { n: num, name: spk }) };
  } catch (err) {
    if (g !== gen) return;
    result = { tone: 'error', text: L('whSaveFailed', { n: num, name: spk, detail: errorText(err) }) };
  }
  ed.busy = false;
  ed.result = result;
  paint();
  // A webhook's success leaves on its own; its warning or error stays.
  if (result && isOkTone(result.tone)) fadeResult(result, g);
}

// testWebhook has the speaker send the request as the form shows it, once,
// saved or not: the speaker sends it, so the test proves the speaker reaches
// the address, not only this computer.
async function testWebhook() {
  if (ed.busy || !box) return;
  const slot = ed.slot;
  if (!webhookKeyId(slot)) return;
  const draft = draftFor(slot);
  const bad = webhookDraftError(draft, { test: true });
  if (bad) { whRefused(bad); return; }
  const b = box;
  const g = gen;
  const num = keyNum(slot, t);
  const spk = speaker;
  ed.busy = true;
  ed.result = { tone: 'busy', text: L('whTesting', { n: num, name: spk }) };
  paint();
  let result;
  try {
    const r = (await TestWebhookAction(b.host, b.port, JSON.stringify({ ...webhookAction(draft), enabled: true }))) || {};
    const status = Number(r.status) || 0;
    result = r.ok !== false && status >= 200 && status < 400
      ? { tone: 'ok', text: L('whTestOk', { name: spk, status }) }
      : { tone: 'warn', text: L('whTestBad', { name: spk, status: status || '?' }) };
  } catch (err) {
    result = { tone: 'error', text: L('whTestFailed', { name: spk, detail: errorText(err) }) };
  }
  if (g !== gen) return;
  ed.busy = false;
  ed.result = result;
  paint();
  if (result && isOkTone(result.tone)) fadeResult(result, g);
}

// openKeyMap opens the remote key map (the expert section on this tab, below
// the editor) and puts the keyboard on its heading.
function openKeyMap() {
  if (typeof document === 'undefined') return;
  const sec = document.getElementById('webhookSection');
  if (!sec) return;
  sec.open = true;
  const head = sec.querySelector(':scope > summary') || sec;
  if (typeof sec.scrollIntoView === 'function') sec.scrollIntoView({ block: 'start' });
  if (typeof head.focus === 'function') head.focus();
}

function focusIn(sel) {
  const el = root && root.querySelector(`#kaePanel ${sel}`);
  if (el && typeof el.focus === 'function') el.focus();
}

// ---------- saves ----------

// runSave is every write of the editor: the busy line, the save itself, and
// done only once the preset list read back from the speaker holds it.
// doSave(b, slot) resolves { name } of what it stored (name may be ''), or
// { result } when it ended with its own line.
async function runSave(doSave) {
  if (ed.busy || !box || !ed.slot) return;
  const b = box;
  const g = gen;
  const slot = ed.slot;
  const num = keyNum(slot, t);
  const spk = speaker;
  ed.busy = true;
  ed.result = { tone: 'busy', text: keySavingVerdict(num, spk).text };
  paint();
  let result;
  try {
    const out = (await doSave(b, slot)) || {};
    result = out.result || (await confirmKey(b, slot, out.name || '', out.notes || []));
  } catch (err) {
    result = saveOutcome(err, slot, t, spk)
      || { tone: 'error', text: keyFailedVerdict(num, spk, errorText(err)).text };
  }
  if (g !== gen) return;
  ed.busy = false;
  ed.result = result;
  paint();
  fadeResult(result, g);
}

// fadeResult takes a key save's outcome off the editor's line after
// KEY_NOTE_FADE_MS, a plain success after OK_FADE_MS (discussion #1587), as
// the key tiles do (ui2radio.js): it answers one save,
// and a Spotify notice that stayed read as a state of the key long after it
// was true (discussion #2434). The key's badge in the list beside it is what
// lasts. Not an outcome that offers the move: that one waits for the user's
// choice. A newer outcome, another key or another speaker keeps its own line.
function fadeResult(result, g) {
  if (!result || result.move || result.tone === 'busy') return;
  setTimeout(() => {
    if (g !== gen || ed.result !== result || ed.busy) return;
    ed.result = null;
    paint();
  }, isOkTone(result.tone) ? OK_FADE_MS : KEY_NOTE_FADE_MS);
}

// renameChosen renames the chosen key through the key tiles' own rename path
// (presettiles.js renamePresetKey): the same dialog, the same checks against
// what the speaker kept. Its outcome lands in this editor's result line, and
// the keys are read again so the list shows the new name.
function renameChosen() {
  const slot = ed.slot;
  if (!slot || typeof deps.renamePresetKey !== 'function') return;
  const g = gen;
  deps.renamePresetKey(slot, {
    report: (text, kind) => {
      if (g !== gen) return;
      const result = text ? { tone: kind || 'ok', text } : null;
      ed.result = result;
      paint();
      fadeResult(result, g);
    },
    onDone: () => { if (g === gen) loadKeys(); },
  });
}

// confirmKey reads the speaker's keys back and says done only when the key
// holds it, under the name it was stored with when that is known.
async function confirmKey(b, slot, name, notes = []) {
  const num = keyNum(slot, t);
  let list = null;
  try { list = await GetPresets(b.host, b.port); } catch { list = null; }
  if (Array.isArray(list) && same(b)) ed.presets = list;
  // The music views show the same keys: keep them current when they are this
  // speaker's.
  if (sameBoxIdentity(state.currentBox, b) && typeof deps.loadPresets === 'function') {
    try { await deps.loadPresets(); } catch { /* the editor's own read decides */ }
  }
  const v = keyVerdict(num, speaker, keyHolds(list, slot, name));
  const text = [v.text, ...notes].join(' ');
  return { tone: notes.length && v.kind === 'ok' ? 'warn' : v.kind, text };
}

function putItem(kind, i) {
  if (kind === 'fav' || kind === 'hit') {
    const s = (kind === 'fav' ? favStations() : ed.radio.hits || [])[i];
    if (!s) return;
    runSave(async (b, slot) => {
      await deps.putStationOnKey(b, slot, s);
      return { name: s.name };
    });
    return;
  }
  if (kind === 'track') {
    const songs = ((ed.lib.page && ed.lib.page.items) || []).filter((it) => it && it.streamURL);
    const it = songs[i];
    if (!it) return;
    const srv = (ed.lib.servers || []).find((x) => x.udn === ed.lib.udn);
    const sourceName = (srv && (srv.friendlyName || srv.address)) || '';
    runSave(async (b, slot) => {
      const name = it.title || '(track)';
      await saveLibraryTrackPreset(b.host, b.port, slot, {
        name, url: it.streamURL, art: it.albumArtURL || '', source: sourceName,
        durationSec: it.durationSec || 0, ref: libraryTrackRef(it, ed.lib.udn),
        artist: it.artist || '', album: it.album || '',
      });
      return { name };
    });
    return;
  }
  if (kind === 'folder') {
    const top = ed.lib.stack[ed.lib.stack.length - 1];
    const srv = (ed.lib.servers || []).find((x) => x.udn === ed.lib.udn);
    const sourceName = (srv && (srv.friendlyName || srv.address)) || '';
    const made = folderPayload({
      name: top && top.title, source: sourceName, udn: ed.lib.udn, containerId: top && top.id,
      items: (ed.lib.page && ed.lib.page.items) || [],
    });
    if (!made) return;
    runSave(async (b, slot) => {
      await SaveFolderPreset(b.host, b.port, slot, JSON.stringify(made.payload));
      const notes = made.kept < made.total ? [L('folderCapped', { kept: made.kept, total: made.total })] : [];
      return { name: made.payload.name, notes };
    });
    return;
  }
  if (kind === 'spotify') {
    const it = (ed.spotify.items || [])[i];
    if (!it) return;
    runSave(async (b, slot) => {
      await SaveSpotifyPreset(b.host, b.port, slot, it.name, it.uri, it.account);
      return { name: it.name };
    });
  }
}

// saveWhatPlays keeps what the speaker plays on the chosen key, for every
// source the agent can keep (savePlan): the agent's own record of the play,
// or the Spotify and Pandora / iHeartRadio saves the agent leaves to the app.
function saveWhatPlays() {
  runSave(async (b, slot) => {
    const plan = await planNow(b);
    if (plan.result) return plan;
    if (plan === 'spotify') return saveSpotifyPlaying(b, slot);
    if (plan === 'native') return saveNativePlaying(b, slot);
    try {
      const saved = (await SavePlayingPreset(b.host, b.port, slot)) || {};
      return { name: saved.name || '' };
    } catch (err) {
      // The agent read the speaker itself and found Spotify, Pandora or
      // iHeartRadio, which the app's state did not show yet: their own saves,
      // once a fresh read agrees. A read that still disagrees keeps the
      // agent's answer.
      const code = refusalCode(err);
      if (code === 'spotify-playing' || code === 'native-playing') {
        const again = await planNow(b);
        if (again.result) return again;
        if (again === 'spotify') return saveSpotifyPlaying(b, slot);
        if (again === 'native') return saveNativePlaying(b, slot);
        throw err;
      }
      if (!savePlayingFallsThrough(err) || typeof deps.saveCurrentToSlot !== 'function') throw err;
    }
    return saveThroughApp(b, slot);
  });
}

// planNow reads what the speaker plays now, not what the last poll saw, and
// says how it is kept (savePlan), or { result } when the speaker you control
// changed meanwhile.
async function planNow(b) {
  try { if (typeof deps.refreshStatus === 'function') await deps.refreshStatus(); } catch { /* the agent reads the speaker itself */ }
  if (!sameBoxIdentity(state.currentBox, b)) return { result: { tone: 'error', text: t('ui2.spotify.speakerChanged', { name: speaker }) } };
  return savePlan(state);
}

// saveNativePlaying keeps the Pandora or iHeartRadio station that plays: the
// agent reads the item from the speaker, the app sends only the name.
async function saveNativePlaying(b, slot) {
  const name = state.nowName || nativeServiceLabel(state.nowSource);
  await SaveNativePreset(b.host, b.port, slot, name);
  return { name };
}

// saveThroughApp is the save of what plays for an agent (or an app build)
// without save-playing, or one that could not read the speaker for a moment:
// the music views' own save, which reports through the same kind of line. Its
// 409 comes back here (onConflict) instead of the move dialog, so the editor
// offers the move in its own line.
async function saveThroughApp(b, slot) {
  let last = null;
  let cleared = false;
  let conflict = null;
  // A tile's short note says all of it here, the editor's line is no key tile
  // it could stretch: whole when the note has one (a failed save, the full
  // sentence with key and speaker), else the short words and their steps
  // (full, the Spotify key refusal of #2434).
  await deps.saveCurrentToSlot(slot, (text, kind, full = '', whole = '') => {
    if (text == null) { cleared = true; last = null; return; }
    last = { tone: kind, text: whole || (full ? `${text} ${full}` : text) };
  }, { onConflict: (err) => { conflict = err; } });
  if (conflict) throw conflict;
  // A cleared line is a speaker switched while the save was out: it said
  // nothing about this speaker's key, so the editor says nothing false either.
  if (cleared && !last) return { result: { tone: 'error', text: t('ui2.spotify.speakerChanged', { name: speaker }) } };
  // No verdict of its own (only the busy line, or nothing): not confirmed. A
  // read-back cannot tell, the key may have held something before.
  if (!last || last.tone === 'busy') return { result: { tone: 'warn', text: keyVerdict(keyNum(slot, t), speaker, false).text } };
  // The music views read the keys into their own list; the editor's list
  // follows, so the keys show what the verdict says.
  try {
    const list = await GetPresets(b.host, b.port);
    if (Array.isArray(list) && same(b)) ed.presets = list;
  } catch { /* the verdict stands; the keys are read again on the next visit */ }
  return { result: last };
}

// saveSpotifyPlaying is the Spotify case: the Spotify view's own save of the
// playing playlist (the live context read, the login and plan notices).
async function saveSpotifyPlaying(b, slot) {
  if (typeof deps.saveSpotifyToSlot !== 'function') return { result: { tone: 'error', text: keyFailedVerdict(keyNum(slot, t), speaker, t('modal.unknownError')).text } };
  const notes = [];
  let failure = null;
  let note = '';
  const ok = await deps.saveSpotifyToSlot(slot, {
    saved: () => {},
    notice: (k, _ms, params) => notes.push(t(k, params)),
    error: (k) => { note = t(k); },
    failed: (err) => { failure = err; },
    switched: () => { note = t('ui2.spotify.speakerChanged', { name: speaker }); },
  }, b);
  if (failure) throw failure;
  if (note) return { result: { tone: 'warn', text: note } };
  if (!ok) return { result: { tone: 'warn', text: keyVerdict(keyNum(slot, t), speaker, false).text } };
  return { name: '', notes };
}

// moveHere takes what the speaker refused to store twice off its other key
// and onto the chosen one, the way out of a 409 already-on-slot.
function moveHere() {
  const m = ed.result && ed.result.move;
  if (!m || m.to !== ed.slot) return;
  runSave(async (b) => {
    await MovePreset(b.host, b.port, m.from, m.to);
    return { name: m.name || '' };
  });
}
