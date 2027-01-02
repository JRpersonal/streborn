// views/deezercard.js: the Deezer section of the Music services view (both
// layouts). Its heading carries a Beta pill (#2039) and one line that says
// where Deezer stands on the selected speaker (musicservices.js).
//
// It says plainly what works: a new Deezer sign-in is not possible without
// the Bose cloud, a Deezer account the speaker had before keeps working, and
// otherwise Deezer reaches the speaker over Bluetooth or AirPlay. It shows
// the speaker's Deezer state, Check again (which hands a kept login back to a
// speaker that lost it, docs/streaming/deezer.md), Disconnect, and, while
// Deezer is not working, "Restore from a backup file". Below
// that, a compact list of the Deezer logins of the home's speakers, with Copy
// where this speaker's kept login can help another one and "Use the older
// login" where Deezer refuses this speaker's login and an older one is backed
// up. Nothing is copied unless the owner presses Copy. The rules are in
// deezer.js; this file only draws them.
//
// An agent too old for /api/deezer/account, or a build without the binding,
// leaves the card out; the heading then says the speaker did not answer.

import { $, escapeHtml, escapeAttr } from '../utils.js';
import { t, getLocale } from '../i18n/index.js';
import { state } from '../state.js';
import {
  DeezerStatus, DeezerRecheck, UnlinkMusicService, BrowserOpenURL, ClipboardSetText,
  DeezerHousehold, DeezerCopyLogin, DeezerUseOlderLogin, DeezerRestoreBackup,
} from '../api.js';
import {
  deezerView, deezerStatusLine, deezerPill, deezerCanDisconnect,
  deezerRefreshDelays, deezerDisconnectError, deezerCanRestore, deezerRestoreMessage,
  deezerHousehold, deezerHomeVisible, deezerShowCopyAll, deezerRowState, deezerRowDetails,
  deezerKeptDate, deezerCopyMessages, deezerCopyOk,
} from '../deezer.js';
import { agentErrorText } from '../usservices.js';
import { confirmFor } from './settings/shared.js';
import { labelOf } from '../boxes.js';
import { deezerStateLine, deezerTabStatus } from './musicservices.js';
import { setServiceStatus } from './mstabs.js';

// gen drops an answer for a speaker that is no longer the selected one, and
// pending holds the re-reads after a Check again so a new one replaces them.
let gen = 0;
let pending = [];
let msg = { host: '', cls: '', text: '' };

// DEEZER_SUPPORT_URL is Deezer's help centre, where its chat and contact form
// start. The support line asks owners to request access for open-source
// projects: since October 2025 Deezer registers no new API apps for private
// persons, which is the one door that would let STR sign a speaker in.
export const DEEZER_SUPPORT_URL = 'https://support.deezer.com/';
// DEEZER_IDEA_URL is the one idea in the Deezer Community that asks for that
// door (posted 29 November 2026). Deezer support answers owners who write in
// by pointing them at its ideas forum, where votes decide, so the card sends
// everybody to the same idea instead of to a new one each.
export const DEEZER_IDEA_URL = 'https://en.deezercommunity.com/ideas/let-subscribers-use-their-own-deezer-account-on-bose-soundtouch-speakers-again-83639';
export const COPIED_MS = 2000;

// deezerCardMarkup is the whole Deezer section: its heading with the state
// line, then the card (#deezerCard) with everything Deezer.
export function deezerCardMarkup() {
  return `<section class="ms-service" id="msDeezer" aria-labelledby="deezerCardTitle">
        <header class="ms-head">
          <h3 class="ms-title" id="deezerCardTitle">Deezer <span class="beta-pill" title="${escapeAttr(t('deezer.betaHint'))}">${escapeHtml(t('deezer.beta'))}</span></h3>
          <p class="ms-state" id="deezerState">${escapeHtml(t('common.loading'))}</p>
        </header>
        <div class="sp-card" id="deezerCard" style="display:none">
          <div id="deezerCardBody"></div>
        </div>
      </section>`;
}

// showState puts where Deezer stands (v null: no answer) into the heading
// line and onto the Deezer tab (mstabs.js).
function showState(v, box) {
  const el = $('deezerState');
  if (el) el.textContent = deezerStateLine(v, box, t);
  setServiceStatus('deezer', deezerTabStatus(v, box));
}

// speakerName is the speaker as the rest of the app names it (boxes.js
// labelOf), its own name first. It read the agent name first, which is
// "str-<ip>" on most speakers, so the card said "Speaker: str-192.0.2.21"
// where the sidebar said "Kitchen".
export function speakerName(box) {
  return labelOf(box);
}

// homeNames names the home's speakers in the Deezer list the way the app
// does: this speaker by its label, another one by the label of the speaker
// at its address (a row's id), when the app knows it. The agent's own name
// for a row stays where the app knows none.
export function homeNames(hh, box, boxes) {
  if (!hh || !Array.isArray(hh.rows)) return hh;
  const rows = hh.rows.map((r) => {
    const known = r.self ? box : (boxes || []).find((b) => b && b.host && b.host === r.id);
    const name = known ? labelOf(known) : '';
    return name ? { ...r, name } : r;
  });
  return { ...hh, rows };
}

// renderDeezerCard reads the selected speaker's Deezer state and draws the
// section. Called on every visit of the Spotify view and after each action.
// recheck: the read is the Check again button's, which may hand the kept
// login back first (an older agent without it gets the plain read).
export async function renderDeezerCard(recheck = false) {
  const card = $('deezerCard');
  if (!card) return;
  const box = state.currentBox;
  if (!box || !box.host || box.kind === 'stock') {
    gen++;
    card.style.display = 'none';
    showState(null, box);
    return;
  }
  const mine = ++gen;
  let status;
  try {
    status = recheck
      ? await DeezerRecheck(box.host, box.port).catch(() => DeezerStatus(box.host, box.port))
      : await DeezerStatus(box.host, box.port);
  } catch {
    if (mine === gen) {
      card.style.display = 'none';
      showState(null, box);
    }
    return;
  }
  if (mine !== gen || !$('deezerCardBody')) return;
  card.style.display = '';
  const v = deezerView(status);
  showState(v, box);
  paint(box, v);
  if (recheck && v.recreated) refreshSoon();
  renderDeezerHome(box, mine).catch(() => {});
}

// renderDeezerHome reads the home's Deezer logins once (no polling) and
// draws the list into the card. An agent without the overview leaves it out.
async function renderDeezerHome(box, mine) {
  let raw;
  try {
    raw = await DeezerHousehold(box.host, box.port);
  } catch {
    raw = null;
  }
  if (mine !== gen) return;
  const el = $('deezerHome');
  if (!el) return;
  const hh = homeNames(deezerHousehold(raw), box, state.boxes);
  el.innerHTML = deezerHomeHTML(hh, t, (iso) => deezerKeptDate(iso, getLocale()));
  wireHome(box);
}

// deezerHomeHTML draws the list: one compact entry per speaker, a button
// only where an action applies. tr is the translator, date the date format.
export function deezerHomeHTML(hh, tr, date) {
  if (!deezerHomeVisible(hh)) return '';
  const items = hh.rows.map((r) => {
    const name = r.self ? tr('deezer.home.this', { name: r.name || '?' }) : (r.name || '?');
    const details = deezerRowDetails(r, date).map(([k, p]) => escapeHtml(tr(k, p))).join(' · ');
    let action = '';
    if (r.canCopy) {
      action = `<button type="button" class="btn btn-mini" data-dz-copy="${escapeAttr(r.id)}">${escapeHtml(tr('deezer.home.copy', { name: r.name || '?' }))}</button>`;
    } else if (r.canUseOlder) {
      action = `<button type="button" class="btn btn-mini" id="deezerUseOlder">${escapeHtml(tr('deezer.home.useOlder'))}</button>`;
    }
    return `<li class="deezer-home-row" style="margin:6px 0">
        <div><b>${escapeHtml(name)}</b> <span class="muted">${escapeHtml(tr(deezerRowState(r)))}</span></div>
        ${details ? `<div class="muted small">${details}</div>` : ''}
        ${action ? `<div style="margin-top:4px">${action}</div>` : ''}
      </li>`;
  }).join('');
  const all = deezerShowCopyAll(hh)
    ? `<p style="margin-top:6px"><button type="button" class="btn btn-mini" id="deezerCopyAll">${escapeHtml(tr('deezer.home.copyAll'))}</button></p>`
    : '';
  return `<h4 class="small" style="margin:10px 0 2px">${escapeHtml(tr('deezer.home.title'))}</h4>
    <ul class="deezer-home" style="list-style:none;padding:0;margin:0">${items}</ul>
    ${all}
    <p class="muted small">${escapeHtml(tr('deezer.home.hint'))}</p>`;
}

function wireHome(box) {
  const el = $('deezerHome');
  if (!el) return;
  el.querySelectorAll('[data-dz-copy]').forEach((btn) => {
    btn.onclick = () => copyLogin(box, btn, btn.getAttribute('data-dz-copy'));
  });
  const all = $('deezerCopyAll');
  if (all) all.onclick = () => copyLogin(box, all, '');
  const older = $('deezerUseOlder');
  if (older) older.onclick = async () => {
    older.disabled = true;
    try {
      const res = await DeezerUseOlderLogin(box.host, box.port);
      say(box, 'setup-ok', t('deezer.home.older.done'));
      if (res && res.recreate && res.recreate.ran === true) refreshSoon();
    } catch (e) {
      say(box, 'setup-err', t('deezer.home.older.failed', { err: agentErrorText(e) }));
    }
    renderDeezerCard().catch(() => {});
  };
}

async function copyLogin(box, btn, target) {
  btn.disabled = true;
  say(box, '', t('deezer.home.copying'));
  try {
    const ans = await DeezerCopyLogin(box.host, box.port, target);
    const text = deezerCopyMessages(ans, target === '').map(([k, p]) => t(k, p)).join(' ');
    say(box, deezerCopyOk(ans) ? 'setup-ok' : 'setup-warn', text);
  } catch (e) {
    say(box, 'setup-err', t('deezer.home.result.failed', { err: agentErrorText(e) }));
  }
  renderDeezerCard().catch(() => {});
}

function say(box, cls, text) {
  msg = { host: box.host, cls, text };
  const el = $('deezerCardMsg');
  if (el) el.innerHTML = text ? `<div class="${escapeAttr(cls)}">${escapeHtml(text)}</div>` : '';
}

function paint(box, v) {
  const body = $('deezerCardBody');
  if (!body) return;
  const [key, params] = deezerStatusLine(v);
  const [tone, pill] = deezerPill(v);
  const name = speakerName(box);
  const disconnect = deezerCanDisconnect(v)
    ? `<button class="btn btn-mini" id="deezerDisconnect">${escapeHtml(t('usServices.disconnect'))}</button>`
    : '';
  const restore = deezerCanRestore(v)
    ? `<button class="btn btn-mini" id="deezerRestore" title="${escapeAttr(t('deezer.restore.hint'))}">${escapeHtml(t('deezer.restore'))}</button>`
    : '';
  const warn = [
    v.stuck ? t('deezer.stuck') : '',
    v.rejected ? t('deezer.rejected') : '',
  ].filter(Boolean).map((s) => `<p class="small setup-warn">${escapeHtml(s)}</p>`).join('');
  const keep = msg.host === box.host ? msg : { cls: '', text: '' };
  body.innerHTML = `
    <p class="muted small">${escapeHtml(t('deezer.intro'))}</p>
    ${deezerSupportHTML(t)}
    <p><b>${escapeHtml(t('deezer.speaker', { name }))}</b>
      <span class="u-pill u-pill--${escapeAttr(tone)}"><span class="u-pill-dot" aria-hidden="true"></span>${escapeHtml(t(pill))}</span></p>
    <p class="small" role="status" aria-live="polite">${escapeHtml(t(key, params))}</p>
    ${warn}
    <div style="display:flex;gap:8px;flex-wrap:wrap;margin-top:6px">
      ${disconnect}
      <button class="btn btn-mini" id="deezerRefresh">${escapeHtml(t('deezer.refresh'))}</button>
      ${restore}
    </div>
    <div id="deezerCardMsg" class="small" role="status">${keep.text ? `<div class="${escapeAttr(keep.cls)}">${escapeHtml(keep.text)}</div>` : ''}</div>
    <div id="deezerHome"></div>
    <p class="muted small">${escapeHtml(t('deezer.linkHint'))}</p>
    <p class="muted small">${escapeHtml(t('deezer.diagHint'))}</p>`;
  wire(box);
}

// deezerSupportHTML is the box at the top of the card that asks owners to
// vote: what decides at Deezer, the four steps from the button to a comment,
// and the buttons (the idea first, then Deezer support with a ready message
// asking for access for open-source projects like ST Reborn). Shown on every
// speaker and above the speaker's own state: a new Deezer sign-in is
// impossible everywhere until Deezer opens such a door, and votes and
// comments on the one idea are what Deezer's developers look at.
export function deezerSupportHTML(tr) {
  const steps = [1, 2, 3, 4].map((n) => `<li>${escapeHtml(tr(`deezer.voteStep${n}`))}</li>`).join('');
  return '<div class="deezer-vote" role="group" aria-labelledby="deezerVoteTitle">'
    + `<p class="deezer-vote-title" id="deezerVoteTitle">${escapeHtml(tr('deezer.voteTitle'))}</p>`
    + `<p class="small deezer-support">${escapeHtml(tr('deezer.support'))}</p>`
    + `<ol class="small deezer-vote-steps">${steps}</ol>`
    + '<p class="deezer-support-actions">'
    + `<button type="button" class="btn btn-primary" id="deezerSupportVote">${escapeHtml(tr('deezer.supportVote'))}</button>`
    + `<button type="button" class="btn btn-mini" id="deezerSupportOpen">${escapeHtml(tr('deezer.supportOpen'))}</button>`
    + `<button type="button" class="btn btn-mini" id="deezerSupportCopy">${escapeHtml(tr('deezer.supportCopy'))}</button>`
    + '</p></div>';
}

// deezerSupportText is the message the copy button hands over: the request,
// then a line that names the idea, so whoever reads it at Deezer support
// finds the votes behind it.
export function deezerSupportText(tr) {
  return `${tr('deezer.supportMessage')}\n\n${tr('deezer.supportIdeaLine', { url: DEEZER_IDEA_URL })}`;
}

// deezerSupportCopy copies the message and shows "Copied" on the button for
// COPIED_MS. deps carries the side effects so a test can drive it.
export function deezerSupportCopy(btn, deps) {
  const label = deps.t('deezer.supportCopy');
  return Promise.resolve()
    .then(() => deps.copy(deezerSupportText(deps.t)))
    .then((ok) => {
      // Wails answers false when the clipboard refused the text.
      if (ok === false) return false;
      btn.textContent = deps.t('deezer.supportCopied');
      deps.later(() => { btn.textContent = label; }, COPIED_MS);
      return true;
    })
    .catch(() => false);
}

function refreshSoon() {
  pending.forEach(clearTimeout);
  pending = deezerRefreshDelays.map((ms) => setTimeout(() => {
    if (state.view === 'spotify') renderDeezerCard().catch(() => {});
  }, ms));
}

function wire(box) {
  const disc = $('deezerDisconnect');
  if (disc) disc.onclick = async () => {
    const ok = await confirmFor(box, t('usServices.disconnectTitle', { service: 'Deezer' }), escapeHtml(t('deezer.disconnectBody')));
    if (!ok) return;
    disc.disabled = true;
    try {
      await UnlinkMusicService(box.host, box.port, 'deezer');
      say(box, 'setup-ok', t('usServices.disconnected'));
    } catch (e) {
      const [k, p] = deezerDisconnectError(e);
      say(box, 'setup-err', t(k, p));
    }
    renderDeezerCard().catch(() => {});
  };
  const vote = $('deezerSupportVote');
  if (vote) vote.onclick = () => { BrowserOpenURL(DEEZER_IDEA_URL); };
  const open = $('deezerSupportOpen');
  if (open) open.onclick = () => { BrowserOpenURL(DEEZER_SUPPORT_URL); };
  const copy = $('deezerSupportCopy');
  if (copy) copy.onclick = () => {
    deezerSupportCopy(copy, { copy: ClipboardSetText, later: setTimeout, t });
  };
  const rest = $('deezerRestore');
  if (rest) rest.onclick = async () => {
    rest.disabled = true;
    say(box, '', t('deezer.restore.working'));
    let wrote = false;
    try {
      const ans = await DeezerRestoreBackup(box.host, box.port);
      const m = deezerRestoreMessage(ans);
      say(box, m ? m[0] : '', m ? t(m[1]) : '');
      wrote = !!ans && ans.result === 'written';
    } catch (e) {
      say(box, 'setup-err', t('deezer.restore.failed', { err: agentErrorText(e) }));
    }
    await renderDeezerCard().catch(() => {});
    if (wrote) refreshSoon();
  };
  const ref = $('deezerRefresh');
  if (ref) ref.onclick = () => {
    ref.disabled = true;
    say(box, '', '');
    renderDeezerCard(true).catch(() => {});
  };
}
