// views/spotify.js — the Music services view (#78; the tab was "Spotify &
// Deezer" until December 2026).
//
// Extracted from the main.js monolith, same pattern as views/recent.js. One
// section per service, in this order: Spotify (how to play, presets, quality,
// the login copy, the remote's keys; the two how-to texts are folded, "Play
// from Spotify" open while the selected speaker has no Spotify login),
// Deezer (deezercard.js), Pandora & iHeartRadio (usservicescard.js) and
// SiriusXM (not available, why, where to vote, and the address of a SiriusXM
// server in the home network, streamsource.js). Each section opens with
// the service's name and one line that says where it stands on the selected
// speaker (musicservices.js); everything below that line belongs to that
// service only. A row of tabs under the title shows one section at a time,
// each tab naming its service and where it stands (mstabs.js, 2026-12-06).
//
// Fewer folds (Jens, 2026-12-06): "What works" and "Good to know" are gone.
// What they said that is still true and not said elsewhere sits where it
// applies: the key notes (shuffle and repeat kept, an account switch
// restarting playback, the display on a hardware press) at the end of the
// presets how-to, the remote's skip keys with the thumbs keys. In UI 2.0 the
// presets how-to keeps the prerequisites only: the card at the top saves what
// plays in one click, and the classic steps name a tab UI 2.0 does not have.

import { $, escapeHtml, escapeAttr, friendlyErrorText, showToast, showError } from '../utils.js';
import { t } from '../i18n/index.js';
import { BoxAgentVersion, BrowserOpenURL, SyncAllSpotifyLogins, SyncSpotifyLogin, SyncSpotifyLoginFrom, SpotifyNowPlaying, SpotifyQuality, SetSpotifyQuality, isMissingBinding } from '../api.js';
import { shell2Mounted } from '../shell2/mount.js';
import { openSpeakers } from '../shell2/speakers/index.js';
import { onStatesChange } from '../shell2/state.js';
import { state } from '../state.js';
import { accountRowsNow, keysKnownFor, refreshAccounts, renderSpotifyUi2, repaintAccounts, spotifyUi2Markup, syncAllMode } from './spotifyui2.js';
import { accountRow, syncAllSummary } from './spotifyui2model.js';
import { noteSpotifyInfo } from './music/keyblocks.js';
import { qualityOptions, qualityStatusText, qualityUnits } from '../spotifyquality.js';
import { pairOfBox, pairMasterBox } from '../groups.js';
import { pairDisplayName } from '../stereoNames.js';
import { deezerCardMarkup, renderDeezerCard } from './deezercard.js';
import { fillUSServices, usServicesCardMarkup } from './usservicescard.js';
import {
  SIRIUSXM_VOTE_URL, noSpeakerLine, siriusxmStateKey, siriusxmTabStatus, spotifyOwnRefused, spotifyPlayOpen, spotifyStateLine, spotifyTabStatus,
} from './musicservices.js';
import { applyServiceTab, serviceTabsMarkup, servicePanelOpen, setServiceStatus, syncServiceSpeaker, wireServiceTabs } from './mstabs.js';
import { savedBaseURL, streamServerSetupMarkup, wireStreamServerSetup } from './streamsource.js';
import { blockedPanelHTML, refusalFromReply } from '../spotifyrefused.js';
import { installRefusalSupport } from '../spotifyrefusedsupport.js';

let deps = { switchView: () => {}, strBoxes: () => [] };
export function initSpotifyView(d) {
  deps = { ...deps, ...d };
}

// renderSpotifyAlpha paints the Spotify Beta info view (once).
export function renderSpotifyAlpha() {
  const root = $('view-spotify');
  if (!root) return;
  if (root.dataset.rendered === '1') {
    // The static info is painted once, but the per-speaker quality rows read
    // live state, so they refresh on every visit.
    refreshQualityList();
    if (shell2Mounted()) renderSpotifyUi2(ui2Deps());
    syncButtonUi2();
    refreshServiceStates();
    return;
  }
  root.dataset.rendered = '1';
  const badge = `<span class="str-badge" title="${escapeAttr(t('common.strOnlyHint'))}">${escapeHtml(t('common.strOnly'))}</span>`;
  root.innerHTML = `
    <div class="spotify-page music-services">
      <header class="spotify-hero">
        <h2 id="msTitle">${escapeHtml(t('musicServices.title'))}</h2>
      </header>
      ${serviceTabsMarkup()}

      ${servicePanelOpen('spotify')}
      <section class="ms-service" id="msSpotify" aria-labelledby="msSpotifyTitle">
        <header class="ms-head">
          <h3 class="ms-title" id="msSpotifyTitle">Spotify</h3>
          <p class="ms-state" id="msSpotifyState">${escapeHtml(t('common.loading'))}</p>
        </header>
        <p class="spotify-lead">${escapeHtml(t('spotify.nativeIntro'))}</p>
        <div class="sp-refused-panel hidden" id="spotifyRefusedPanel"></div>
${shell2Mounted() ? spotifyUi2Markup() : ''}

        <details class="sp-details" id="spotifyPlayFold">
          <summary>${escapeHtml(t('spotify.playTitle'))}</summary>
          <div class="sp-details-body">
            <ol class="sp-steps">
              <li>${escapeHtml(t('spotify.nativeStep1'))}</li>
              <li>${escapeHtml(t('spotify.nativeStep2'))}</li>
              <li>${escapeHtml(t('spotify.nativeStep3'))}</li>
            </ol>
            <div class="spotify-str-hint">${escapeHtml(t('spotify.dualConnectNote'))}</div>
          </div>
        </details>

        <details class="sp-details" id="spotifyPresetsFold">
          <summary>${escapeHtml(t('spotify.presetsTitle'))}</summary>
          <div class="sp-details-body">
            <p>${escapeHtml(t('spotify.presetsIntro'))}</p>
            <div class="sp-prereq">
              <div class="sp-prereq-title">${escapeHtml(t('spotify.presetsNeedTitle'))}</div>
              <ul>
                <li>${escapeHtml(t('spotify.presetsNeedPremium'))}</li>
                <li>${escapeHtml(t('spotify.presetsNeedStr'))}</li>
              </ul>
            </div>
${shell2Mounted() ? '' : `            <ol class="sp-steps">
              <li>${escapeHtml(t('spotify.presetsStep1'))}</li>
              <li>${escapeHtml(t('spotify.presetsStep2'))}</li>
              <li>${escapeHtml(t('spotify.presetsStep3'))}</li>
            </ol>
            <p class="sp-twice" id="spotifyPresetsTwice">${escapeHtml(t('spotify.presetsTwice', { twice: t('preset.row2.tabTwice') }))}</p>
`}            <ul class="sp-notes" id="spotifyKeyNotes">
              <li>${escapeHtml(t('spotify.presetsKeeps'))}</li>
              <li>${escapeHtml(t('spotify.accountSwitchNote'))}</li>
              <li>${escapeHtml(t('spotify.keyDisplayNote'))}</li>
            </ul>
          </div>
        </details>

        <section class="sp-card sp-tools">
          <div class="sp-tool">
            <h4 class="sp-card-title">${escapeHtml(t('spotify.qualityTitle'))}${badge}</h4>
            <p class="muted small">${escapeHtml(t('spotify.qualityDesc'))}</p>
            <div id="spotifyQualityList"></div>
          </div>
          <div class="sp-tool">
            <h4 class="sp-card-title">${escapeHtml(t('spotify.syncTitle'))}${badge}</h4>
            <p class="muted small">${escapeHtml(t('spotify.syncDescAll'))}</p>
            <button class="btn btn-primary" id="spotifySyncBtn">${escapeHtml(t('spotify.syncBtnAll'))}</button>
          </div>
          <div class="sp-tool">
            <h4 class="sp-card-title">${escapeHtml(t('spotify.thumbsTitle'))}${badge}</h4>
            <p class="muted small">${escapeHtml(t('spotify.thumbsDesc'))}</p>
            <p class="muted small" id="spotifyRemoteSkip">${escapeHtml(t('spotify.remoteSkip'))}</p>
          </div>
        </section>

        <p class="muted small sp-foot">${escapeHtml(t('spotify.premiumNote'))}</p>
        <p class="sp-foot sp-feedback">${escapeHtml(t('spotify.feedbackNote'))} <a href="#" id="spotifyIssueLink">${escapeHtml(t('spotify.issueLink'))}</a></p>
      </section>
      </div>

      ${servicePanelOpen('deezer')}
      ${deezerCardMarkup()}
      </div>

      ${servicePanelOpen('us')}
      ${usServicesCardMarkup()}
      </div>

      ${servicePanelOpen('siriusxm')}
      <section class="ms-service" id="msSiriusxm" aria-labelledby="msSiriusxmTitle">
        <header class="ms-head">
          <h3 class="ms-title" id="msSiriusxmTitle">SiriusXM</h3>
          <p class="ms-state" id="msSiriusxmState">${escapeHtml(t(siriusxmStateKey(savedBaseURL())))}</p>
        </header>
        <p class="ms-note${savedBaseURL() ? ' hidden' : ''}" id="siriusxmWhy">${escapeHtml(t('musicServices.siriusxm.why'))} <a href="#" id="siriusxmVoteLink">${escapeHtml(t('musicServices.siriusxm.vote'))}</a></p>
        ${streamServerSetupMarkup()}
      </section>
      </div>
    </div>
  `;
  wireServiceTabs();
  const sync = $('spotifySyncBtn');
  if (sync) sync.onclick = async () => {
    // The UI 2.0 preview keeps the button in place and says everything in
    // the line under it (syncUi2).
    if (shell2Mounted()) { await syncUi2(sync); return; }
    const boxes = (deps.strBoxes ? deps.strBoxes() : []) || [];
    if (boxes.length < 2) { showToast(t('spotify.syncNeedTwo')); return; }
    sync.disabled = true;
    const orig = sync.textContent;
    sync.textContent = t('spotify.syncRunning');
    try {
      // Every login any speaker keeps goes to every speaker that can keep
      // more than one; an older speaker gets one login, as before (Jens,
      // 2026-12-20). An app without the call copies the old way.
      let all = null;
      try {
        all = await SyncAllSpotifyLogins('', boxes);
      } catch (e) {
        if (!isMissingBinding(e)) throw e;
      }
      if (all) {
        const sum = syncAllSummary(all, state.spotifyAccountNames, t);
        (sum.tone === 'ok' ? showToast : showError)(sum.text);
        return;
      }
      const res = await SyncSpotifyLogin(boxes);
      const n = (res && Array.isArray(res.synced)) ? res.synced.length : 0;
      const failed = (res && res.failed) ? Object.keys(res.failed).length : 0;
      // Name the SOURCE speaker. The backend picks it itself (the first
      // speaker that turns out to hold a Spotify login), and saying only "copied
      // to 4 speakers" left the user unable to tell what had just been copied
      // from where, or which speaker to log in differently if the answer was
      // wrong (asked in as many words, 2026-08-22).
      const src = (res && res.source) || '';
      if (n > 0 && failed === 0) showToast(src ? t('spotify.syncDoneFrom', { n, source: src }) : t('spotify.syncDone', { n }));
      else if (n > 0) showToast(src ? t('spotify.syncPartialFrom', { n, failed, source: src }) : t('spotify.syncPartial', { n, failed }));
      else showToast(t('spotify.syncNone'));
      // The UI 2.0 accounts list shows the copied login right away.
      if (shell2Mounted()) refreshAccounts();
    } catch (e) {
      const s = String(e);
      // The backend rejects with a plain-English "no speaker is logged into
      // Spotify yet" error; show the localized equivalent (same text as the
      // empty-result path) instead of the raw string. Other errors fall through.
      if (s.toLowerCase().includes('no speaker is logged into spotify')) {
        showError(t('spotify.syncNone'));
      } else {
        showError(s);
      }
    } finally {
      sync.disabled = false;
      sync.textContent = orig;
    }
  };
  const link = $('spotifyIssueLink');
  if (link) link.onclick = (e) => {
    e.preventDefault();
    try { BrowserOpenURL('https://github.com/JRpersonal/streborn/issues/new?template=bug_report.yml'); } catch {}
  };
  const vote = $('siriusxmVoteLink');
  if (vote) vote.onclick = (e) => {
    e.preventDefault();
    try { BrowserOpenURL(SIRIUSXM_VOTE_URL); } catch {}
  };
  wireStreamServerSetup();
  refreshQualityList();
  if (shell2Mounted()) renderSpotifyUi2(ui2Deps());
  syncButtonUi2();
  refreshServiceStates();
}

// ui2Deps are the view's deps for the UI 2.0 cards, plus the hook that puts
// the selected speaker's Spotify login into the Spotify heading whenever the
// accounts list was read.
function ui2Deps() {
  return { ...deps, onAccounts: spotifyStateFromRows };
}

// refreshServiceStates reads what the per-speaker sections show for the
// selected speaker: its Spotify login (the classic layout reads it here; the
// preview's accounts list brings it), Deezer, Pandora & iHeartRadio. Each
// read also gives its service's tab its status (mstabs.js), and the tab the
// view opens on is chosen first.
function refreshServiceStates() {
  syncServiceSpeaker();
  applyServiceTab();
  setServiceStatus('siriusxm', siriusxmTabStatus(savedBaseURL()));
  if (!shell2Mounted()) refreshSpotifyState();
  else spotifyStateFromRows(accountRowsNow());
  renderDeezerCard().catch(() => {});
  fillUSServices().catch(() => {});
}

// musicServicesFollowPick is called when a speaker is chosen in the UI 2.0
// sidebar while this view is open: the sections that are about one speaker
// follow it.
export function musicServicesFollowPick() {
  if (state.view !== 'spotify' || !$('msSpotify')) return;
  if (shell2Mounted()) repaintAccounts();
  refreshServiceStates();
}

function setSpotifyState(text) {
  const el = $('msSpotifyState');
  if (el) el.textContent = text;
}

// showRefusal draws, under the Spotify section's lead, why Spotify refuses
// the selected speaker's account on (STR), what still plays and how to ask
// Spotify support, then every other account Spotify blocks on that speaker
// by name (spotifyrefused.js blockedPanelHTML), unfolded and whatever the
// speaker plays right now. ref null and an empty blocked list hide it.
// Rebuilt only when the words change, so a reread does not reset a "Copied"
// on its button.
function showRefusal(ref, blocked = []) {
  const el = $('spotifyRefusedPanel');
  if (!el) return;
  const html = blockedPanelHTML(ref, blocked, t);
  el.classList.toggle('hidden', !html);
  if (el.dataset.sig === html) return;
  el.dataset.sig = html;
  el.innerHTML = html;
  if (html) installRefusalSupport();
}

// spotifyStateFromRows names the selected speaker's Spotify login from the
// preview's accounts list. null: the list is still being read.
function spotifyStateFromRows(rows) {
  const box = state.currentBox;
  if (noSpeakerLine(box)) { setSpotifyState(spotifyStateLine(null, box, t)); showRefusal(null); setServiceStatus('spotify', spotifyTabStatus(null, box)); return; }
  if (!rows) return;
  const row = rows.find((r) => r.host === box.host && (!r.port || !box.port || r.port === box.port)) || null;
  setSpotifyState(spotifyStateLine(row, box, t));
  showRefusal(row && row.refused ? row.refusal : null, (row && row.blocked) || []);
  setServiceStatus('spotify', spotifyTabStatus(row, box, spotifyOwnRefused(row)));
  foldPlayFor(row, box);
}

// foldPlayFor opens "Play from Spotify" when the selected speaker has no
// Spotify login and folds it otherwise (musicservices.js spotifyPlayOpen),
// once per speaker: a reread of the same speaker leaves the owner's own open
// or fold alone. The speaker is kept on the element, so a repaint of the view
// (a new language) decides again. No row (no answer yet): nothing changes.
function foldPlayFor(row, box) {
  const fold = $('spotifyPlayFold');
  if (!fold || !row || !box || !box.host) return;
  const key = `${box.host}:${box.port || ''}`;
  if (fold.dataset.foldedFor === key) return;
  fold.dataset.foldedFor = key;
  fold.open = spotifyPlayOpen(row);
}

// refreshSpotifyState asks the selected speaker for its Spotify login, the
// same /spotify/info read the preview's accounts list makes, for the classic
// layout's Spotify heading. An offline speaker is not asked.
let spotifyStateGen = 0;
async function refreshSpotifyState() {
  const box = state.currentBox;
  const mine = ++spotifyStateGen;
  if (noSpeakerLine(box)) { setSpotifyState(spotifyStateLine(null, box, t)); showRefusal(null); setServiceStatus('spotify', spotifyTabStatus(null, box)); return; }
  const live =(state.boxes || []).find((x) => x && x.host === box.host && x.port === box.port);
  const offline = !!(live && live.offline);
  let reply = null;
  if (!offline) {
    try { reply = await SpotifyNowPlaying(box.host, box.port); } catch { reply = null; }
  }
  if (mine !== spotifyStateGen) return;
  // The same answer marks the speaker's keys whose account is blocked (#2353).
  noteSpotifyInfo(box.host, reply);
  const row = accountRow({ ...box, offline }, reply, state.spotifyAccountNames || {}, '', keysKnownFor(box));
  const refusal = refusalFromReply(reply);
  setSpotifyState(spotifyStateLine(row, box, t));
  showRefusal(refusal, row.blocked);
  setServiceStatus('spotify', spotifyTabStatus(row, box, !!refusal || spotifyOwnRefused(row)));
  foldPlayFor(row, box);
}

// syncStatusLine is the preview's line under the copy-login button (role=
// status), made on first use.
function syncStatusLine() {
  const btn = $('spotifySyncBtn');
  if (!btn) return null;
  let line = $('spotifySyncStatus');
  if (!line) {
    line = document.createElement('p');
    line.id = 'spotifySyncStatus';
    line.setAttribute('role', 'status');
    btn.insertAdjacentElement('afterend', line);
  }
  return line;
}

function setSyncStatus(text, kind = '') {
  const line = syncStatusLine();
  if (!line) return;
  line.className = `sp2-sync-status${kind ? ` is-${kind}` : ''}`;
  line.textContent = text || '';
}

// syncButtonUi2 marks the copy-login button in the preview: with fewer than
// two speakers it is aria-disabled (still focusable) and the reason is
// visible text right under it, not a toast after the click. It follows the
// speaker list while the view is open (a second speaker found meanwhile frees
// the button), through the states' change hook, wired on first use.
let followingSpeakers = false;
function syncButtonUi2() {
  if (!shell2Mounted()) return;
  if (!followingSpeakers) {
    followingSpeakers = true;
    onStatesChange(() => { if (state.view === 'spotify') syncButtonUi2(); });
  }
  const btn = $('spotifySyncBtn');
  if (!btn) return;
  const boxes = (deps.strBoxes ? deps.strBoxes() : []) || [];
  const line = syncStatusLine();
  if (boxes.length < 2) {
    btn.setAttribute('aria-disabled', 'true');
    if (line) btn.setAttribute('aria-describedby', line.id);
    setSyncStatus(t('spotify.syncNeedTwo'));
    return;
  }
  if (btn.getAttribute('aria-busy') === 'true') return;
  btn.removeAttribute('aria-disabled');
  btn.removeAttribute('aria-describedby');
  if (line && line.textContent === t('spotify.syncNeedTwo')) setSyncStatus('');
}

// syncUi2 copies the Spotify login in the preview and reports in the line
// under the button: the source speaker, how many took it, or why not.
async function syncUi2(btn) {
  if (btn.getAttribute('aria-busy') === 'true') return;
  // The speaker list may have changed since the button was last marked.
  syncButtonUi2();
  if (btn.getAttribute('aria-disabled') === 'true') return;
  const boxes = (deps.strBoxes ? deps.strBoxes() : []) || [];
  if (boxes.length < 2) { syncButtonUi2(); return; }
  const orig = btn.textContent;
  btn.setAttribute('aria-disabled', 'true');
  btn.setAttribute('aria-busy', 'true');
  btn.textContent = t('spotify.syncRunning');
  setSyncStatus(t('spotify.syncRunning'), 'busy');
  try {
    // The account chosen over the button (spotifyui2.js paintSyncPick) names
    // the speaker to copy from; without a choice the app finds one itself.
    const pick = $('sp2SyncSource');
    const from = pick && boxes.some((x) => x.host === pick.value) ? pick.value : '';
    // Speakers that keep every login get them all; an older one gets the
    // chosen login, as before (Jens, 2026-12-20).
    if (syncAllMode() !== 'none') {
      const all = await SyncAllSpotifyLogins(from, boxes);
      const sum = syncAllSummary(all, state.spotifyAccountNames, t);
      setSyncStatus(sum.text, sum.tone);
      refreshAccounts();
      return;
    }
    const res = from ? await SyncSpotifyLoginFrom(from, boxes) : await SyncSpotifyLogin(boxes);
    const n = (res && Array.isArray(res.synced)) ? res.synced.length : 0;
    const failed = (res && res.failed) ? Object.keys(res.failed).length : 0;
    const src = (res && res.source) || '';
    if (n > 0 && failed === 0) setSyncStatus(src ? t('spotify.syncDoneFrom', { n, source: src }) : t('spotify.syncDone', { n }), 'ok');
    else if (n > 0) setSyncStatus(src ? t('spotify.syncPartialFrom', { n, failed, source: src }) : t('spotify.syncPartial', { n, failed }), 'warn');
    else setSyncStatus(t('spotify.syncNone'), 'warn');
    refreshAccounts();
  } catch (e) {
    const s = String(e);
    const low = s.toLowerCase();
    // The chosen speaker lost its login since the list was read: the list is
    // read again, so the selector offers what is there now.
    const gone = low.includes('chosen speaker has no spotify login');
    setSyncStatus(gone || low.includes('no speaker is logged into spotify') ? t('spotify.syncNone') : friendlyErrorText(s), 'error');
    if (gone) refreshAccounts();
  } finally {
    btn.removeAttribute('aria-busy');
    btn.removeAttribute('aria-disabled');
    btn.textContent = orig;
  }
}

// qualityRowBoxes is the speaker list as the quality rows show it: a stereo
// pair is one row, on its master and under the pair's name, because only the
// master runs the engine while the two are paired (spotifyquality.js
// qualityUnits, #2100).
function qualityRowBoxes(boxes) {
  const zl = state.zoneLive || {};
  const all = state.boxes || boxes;
  return qualityUnits(boxes, (b) => {
    const pair = pairOfBox(b, zl);
    const mb = pair ? pairMasterBox(pair, all) : null;
    if (!mb) return null;
    return { masterHost: mb.host, name: pairDisplayName(pair) || pair.name || '' };
  }).map((u) => ({ ...u.box, name: u.name }));
}

// refreshQualityList paints one row per STR speaker with its configured
// engine bitrate (#728). Speakers whose agent predates /spotify/quality (or
// is unreachable) show a hint instead of a selector. 320 kbps only reaches
// Premium accounts, which is why the option says so. Below the selector the
// row names the active bitrate and why ("320 kbps (Premium default)"), see
// spotifyquality.js.
async function refreshQualityList() {
  const root = $('spotifyQualityList');
  if (!root) return;
  const boxes = qualityRowBoxes((deps.strBoxes ? deps.strBoxes() : []) || []);
  if (!boxes.length) {
    root.innerHTML = `<p class="muted small">${escapeHtml(t('spotify.qualityNoBoxes'))}</p>`;
    return;
  }
  if (shell2Mounted()) { await refreshQualityListUi2(root, boxes); return; }
  const states = await Promise.allSettled(boxes.map(b => SpotifyQuality(b.host, b.port)));
  root.innerHTML = boxes.map((b, i) => {
    const st = states[i].status === 'fulfilled' ? states[i].value : null;
    if (!st || !st.ok) {
      return `<div class="quality-row"><span>${escapeHtml(b.name)}</span>` +
        `<span class="muted small">${escapeHtml(t('spotify.qualityUnavailable'))}</span></div>`;
    }
    const opts = qualityOptions(st, t).map(o =>
      `<option value="${o.value}"${o.selected ? ' selected' : ''}>${escapeHtml(o.label)}</option>`).join('');
    const status = qualityStatusText(st, t);
    return `<div class="quality-row"><span>${escapeHtml(b.name)}</span>` +
      `<select class="quality-select" data-host="${escapeHtml(b.host)}" data-port="${b.port}">` +
      opts +
      `</select>` +
      (status ? `<span class="muted small quality-active">${escapeHtml(status)}</span>` : '') +
      (st.pending ? `<span class="muted small">${escapeHtml(t('spotify.qualityPending'))}</span>` : '') +
      `</div>`;
  }).join('');
  root.querySelectorAll('select.quality-select').forEach(sel => {
    sel.onchange = async () => {
      sel.disabled = true;
      try {
        const res = await SetSpotifyQuality(sel.dataset.host, parseInt(sel.dataset.port, 10), parseInt(sel.value, 10));
        if (res && res.ok) {
          showToast(res.applied ? t('spotify.qualitySet') : t('spotify.qualityPending'));
          // Repaint so the active bitrate and its reason follow the change.
          refreshQualityList();
          return;
        }
        showError(t('spotify.qualityFailed'));
      } catch (e) {
        showError(String(e));
      } finally {
        sel.disabled = false;
      }
    };
  });
}

// What each speaker's quality row last reported in the preview, by host, so
// a repaint of the list keeps "Kitchen: 320 kbps set." until it was read.
const qualityStatus = new Map();

// qualityChoiceText names a choice the way the row says it: "Automatic" or
// "320 kbps".
function qualityChoiceText(kbps) {
  return kbps ? `${kbps} kbps` : t('spotify.qualityAuto');
}

// qualityRowStatusHTML is a row's status line (role=status), empty until
// there is news.
function qualityRowStatusHTML(host) {
  const st = qualityStatus.get(host);
  return `<p class="sp2-q-status${st && st.kind ? ` is-${st.kind}` : ''}" role="status">${escapeHtml((st && st.text) || '')}</p>`;
}

// refreshQualityListUi2 is the preview's quality list: a loading line while
// the speakers are asked, then one row per speaker. A speaker that did not
// answer at all says so, apart from one whose agent is too old for the
// setting (that one gets an Update button to its page); each selector names
// its speaker, and a change reports in its own row, "set" only when the
// speaker applied it.
async function refreshQualityListUi2(root, boxes) {
  root.setAttribute('aria-busy', 'true');
  root.innerHTML = `<p class="sp2-q-loading" role="status">${escapeHtml(t('ui2.feedback.qualityLoading'))}</p>`;
  const states = await Promise.allSettled(boxes.map((b) => SpotifyQuality(b.host, b.port)));
  // No quality answer: ask the agent's version, which every STR agent has.
  // An answer there means the speaker is on but its agent predates the
  // setting; none means the speaker is not reachable.
  // A speaker the roster already knows as offline is not asked.
  const offline = (b) => !!(state.boxes || []).find((x) => x && x.host === b.host && x.offline);
  const reach = await Promise.allSettled(boxes.map((b, i) => {
    const st = states[i].status === 'fulfilled' ? states[i].value : null;
    if (st && st.ok) return Promise.resolve(true);
    if (offline(b)) return Promise.resolve(false);
    return BoxAgentVersion(b.host, b.port).then((v) => !!v);
  }));
  root.setAttribute('aria-busy', 'false');
  root.innerHTML = boxes.map((b, i) => {
    const name = b.name || b.host;
    const st = states[i].status === 'fulfilled' ? states[i].value : null;
    const host = escapeAttr(b.host);
    if (!st || !st.ok) {
      const reachable = reach[i].status === 'fulfilled' && reach[i].value === true;
      if (!reachable) {
        return `<div class="quality-row sp2-q-row" data-host="${host}" data-state="unreachable"><span class="sp2-q-name">${escapeHtml(name)}</span>`
          + `<span class="sp2-q-note">${escapeHtml(t('ui2.feedback.qualityUnreachable', { name }))}</span></div>`;
      }
      return `<div class="quality-row sp2-q-row" data-host="${host}" data-state="update"><span class="sp2-q-name">${escapeHtml(name)}</span>`
        + `<span class="sp2-q-note">${escapeHtml(t('ui2.feedback.qualityNeedsUpdate'))}</span>`
        + `<button type="button" class="u-btn u-btn--secondary sp2-q-update" data-host="${host}">${escapeHtml(t('ui2.feedback.updateSpeaker', { name }))}</button></div>`;
    }
    const opts = qualityOptions(st, t).map((o) =>
      `<option value="${o.value}"${o.selected ? ' selected' : ''}>${escapeHtml(o.label)}</option>`).join('');
    const status = qualityStatusText(st, t);
    if (st.pending && !qualityStatus.has(b.host)) qualityStatus.set(b.host, { kind: 'warn', text: `${name}: ${t('spotify.qualityPending')}` });
    return `<div class="quality-row sp2-q-row" data-host="${host}" data-state="ok"><span class="sp2-q-name">${escapeHtml(name)}</span>`
      + `<select class="quality-select" data-host="${host}" data-port="${b.port}" data-name="${escapeAttr(name)}" aria-label="${escapeAttr(`${t('spotify.qualityTitle')}: ${name}`)}">${opts}</select>`
      + `<span class="muted small quality-active">${escapeHtml(status)}</span>`
      + qualityRowStatusHTML(b.host)
      + '</div>';
  }).join('');
  root.querySelectorAll('.sp2-q-update').forEach((btn) => {
    btn.onclick = () => openSpeakers('speaker', { host: btn.dataset.host, tab: 'overview' });
  });
  root.querySelectorAll('select.quality-select').forEach((sel) => {
    sel.onchange = () => setQualityUi2(sel);
  });
}

// setQualityUi2 sends one speaker's choice and says in its row what came of
// it: "set" only when the speaker applied it, "saved, applies when playback
// stops" when it only stored it, the refusal otherwise. The row stays where
// it is (no repaint of the list), so the keyboard stays on the selector.
async function setQualityUi2(sel) {
  const row = sel.closest('.sp2-q-row');
  const line = row ? row.querySelector('.sp2-q-status') : null;
  const host = sel.dataset.host;
  const name = sel.dataset.name || host;
  const kbps = parseInt(sel.value, 10) || 0;
  const choice = qualityChoiceText(kbps);
  const say = (kind, text) => {
    qualityStatus.set(host, { kind, text });
    if (!line) return;
    line.className = `sp2-q-status is-${kind}`;
    line.textContent = text;
  };
  if (sel.getAttribute('aria-busy') === 'true') return;
  sel.setAttribute('aria-busy', 'true');
  say('busy', t('ui2.feedback.qualitySetting', { name, choice }));
  try {
    const res = await SetSpotifyQuality(host, parseInt(sel.dataset.port, 10), kbps);
    if (res && res.ok) {
      say(res.applied ? 'ok' : 'warn', t(res.applied ? 'ui2.feedback.qualitySet' : 'ui2.feedback.qualityPending', { name, choice }));
      const active = row ? row.querySelector('.quality-active') : null;
      const text = qualityStatusText({ ...res, ok: true }, t);
      if (active && text) active.textContent = text;
      return;
    }
    say('error', t('ui2.feedback.qualityFailed', { name, reason: t('spotify.qualityFailed') }));
  } catch (e) {
    say('error', t('ui2.feedback.qualityFailed', { name, reason: friendlyErrorText(String(e)) }));
  } finally {
    sel.removeAttribute('aria-busy');
  }
}
