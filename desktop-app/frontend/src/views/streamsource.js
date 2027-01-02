// views/streamsource.js: a stream server in the home network (docs/STREAM-SOURCE.md).
// The server keeps its own login, provider-specific code, and audio; STR reads
// its station list and hands the speaker a station's stream address.
//
// Two places in the app, set up apart from where it is used:
//   - Music services, SiriusXM section: the server address is set up there
//     (streamServerSetupMarkup / wireStreamServerSetup). Saving asks the
//     server first, so a typo or a server that is off never gets saved.
//   - Radio search: a fold that browses the saved server's stations and plays
//     them (streamSourcePanelMarkup / renderStreamSource). Without a saved
//     address it is not shown at all, and saving or removing the address
//     shows or hides it at once (syncStreamSourcePanel), no restart.

import { $, escapeHtml, escapeAttr, getBoxLabel, showError, showToast } from '../utils.js';
import { state } from '../state.js';
import { GetStreamSourcePlayback, StreamSourceStations } from '../api.js';
import { t } from '../i18n/index.js';
import { openMusicService, siriusxmStateKey, siriusxmTabStatus } from './musicservices.js';
import { setServiceStatus } from './mstabs.js';

// The key predates the move to Music services; existing users keep their
// address under it.
export const BASE_URL_KEY = 'str.streamSourceBaseURL';

// STREAM_SOURCE_SERVICE names the service the radio fold browses. The only
// server that speaks this contract is the SiriusXM LAN Sidecar
// (github.com/sqhswm9pbb-rgb/SiriusXM-Sidecar, PR #1276), and its API has no
// name or info endpoint (/api/health answers only {"status":"ok"}), so the
// app names it.
export const STREAM_SOURCE_SERVICE = 'SiriusXM';

// The radio fold's station list, read from loadedFor (the saved address).
const sourceState = { loadedFor: '', stations: [], loading: false, error: '' };
let deps = {};

export function savedBaseURL() {
  try { return (localStorage.getItem(BASE_URL_KEY) || '').trim(); } catch { return ''; }
}

function saveBaseURL(value) {
  try {
    if (value) localStorage.setItem(BASE_URL_KEY, value);
    else localStorage.removeItem(BASE_URL_KEY);
  } catch {}
}

// initStreamSourceView takes playStation (starts a station on the selected
// speaker) and switchView (the radio fold's link to Music services).
export function initStreamSourceView(options = {}) {
  deps = options || {};
}

// streamSourceAddressOK mirrors streamSourceBase in streamsource.go, so a
// wrong entry gets a message in the app's language instead of the Go error,
// which is English (a station name typed here, mistaken for the search).
export function streamSourceAddressOK(raw) {
  let u;
  try { u = new URL(String(raw || '').trim()); } catch { return false; }
  return (u.protocol === 'http:' || u.protocol === 'https:') && !!u.hostname
    && !u.username && !u.password && !u.search && !u.hash;
}

// streamSourceTitle is the radio fold's summary: the service it browses.
export function streamSourceTitle(tr = t) {
  return tr('streamSource.browseTitle', { service: STREAM_SOURCE_SERVICE });
}

// ---------- the radio search: browse and play ----------

// streamSourcePanelMarkup is the fold inside the radio search, hidden while
// no address is saved (views/music/markup.js).
export function streamSourcePanelMarkup() {
  const on = !!savedBaseURL();
  return `<details class="stream-source-embed${on ? '' : ' hidden'}" id="streamSourceDetails">
        <summary>${escapeHtml(streamSourceTitle())}</summary>
        <div id="streamSourceInline"></div>
      </details>`;
}

// syncStreamSourcePanel shows or hides the radio fold for the saved address
// and forgets a list read from another one. Called after the address was
// saved or removed in Music services.
export function syncStreamSourcePanel() {
  const details = $('streamSourceDetails');
  const url = savedBaseURL();
  if (sourceState.loadedFor && sourceState.loadedFor !== url) {
    sourceState.loadedFor = '';
    sourceState.stations = [];
    sourceState.error = '';
  }
  if (!details) return;
  details.classList.toggle('hidden', !url);
  if (!url) details.open = false;
  else if (details.open) renderStreamSource();
}

// streamSourceOpened is the fold's toggle handler (views/music/wiring.js): an
// opened fold reads the stations, again after a failed read.
export function streamSourceOpened() {
  const details = $('streamSourceDetails');
  if (!details || !details.open) return;
  if (sourceState.error) sourceState.loadedFor = '';
  renderStreamSource();
}

async function loadStations(url) {
  sourceState.loadedFor = url;
  sourceState.stations = [];
  sourceState.error = '';
  sourceState.loading = true;
  renderStreamSource();
  try {
    const stations = await StreamSourceStations(url);
    if (sourceState.loadedFor !== url) return;
    sourceState.stations = Array.isArray(stations) ? stations : [];
  } catch (e) {
    if (sourceState.loadedFor !== url) return;
    console.warn('stream source:', e);
    sourceState.error = t('streamSource.failed', { url });
  } finally {
    if (sourceState.loadedFor === url) {
      sourceState.loading = false;
      renderStreamSource();
    }
  }
}

async function playStation(station) {
  const selected = state.currentBox;
  if (!selected || selected.kind === 'stock') {
    showToast(t('common.pickBox'));
    return;
  }
  try {
    const playback = await GetStreamSourcePlayback(sourceState.loadedFor, station.id, station.stream_type || 'audio');
    const title = playback.title || station.name;
    if (typeof deps.playStation !== 'function') throw new Error('Stream playback is unavailable');
    const started = await deps.playStation(station, { ...playback, title });
    if (started) showToast(t('streamSource.playing', { name: title, speaker: getBoxLabel(selected) }));
  } catch (e) {
    showError(String(e));
  }
}

// openServerSetup leads from the radio fold to the address field in Music
// services, on its SiriusXM tab (switchView draws the view before it returns).
function openServerSetup() {
  if (typeof deps.switchView !== 'function') return;
  openMusicService('siriusxm');
  deps.switchView('spotify');
  const input = $('siriusxmServerURL');
  if (!input) return;
  try { input.scrollIntoView({ block: 'center' }); } catch { /* jsdom */ }
  input.focus();
}

export function renderStreamSource() {
  const root = $('streamSourceInline');
  if (!root) return;
  const url = savedBaseURL();
  if (!url) { root.innerHTML = ''; return; }
  if (sourceState.loadedFor !== url && !sourceState.loading) {
    loadStations(url);
    return;
  }
  const selected = state.currentBox && state.currentBox.kind !== 'stock' ? getBoxLabel(state.currentBox) : t('common.pickBox');
  const rows = sourceState.stations.map((station) => `
    <li class="stream-source-row">
      <span class="stream-source-name">${escapeHtml(station.name)}</span>
      <button class="btn btn-mini stream-source-play" data-station-id="${escapeAttr(station.id)}">${escapeHtml(t('streamSource.play'))}</button>
    </li>`).join('');
  const body = sourceState.loading
    ? `<p class="muted">${escapeHtml(t('streamSource.loading'))}</p>`
    : sourceState.error
      ? `<p class="stream-source-error">${escapeHtml(sourceState.error)}</p>
        <button class="btn btn-mini" id="streamSourceRetry">${escapeHtml(t('common.retry'))}</button>`
      : sourceState.stations.length
        ? `<ul class="stream-source-list">${rows}</ul>`
        : `<p class="muted">${escapeHtml(t('streamSource.empty'))}</p>`;
  root.innerHTML = `
    <div class="stream-source-page">
      <section class="stream-source-card">
        <div class="stream-source-target"><span>${escapeHtml(t('streamSource.forSpeaker'))}</span><b>${escapeHtml(selected)}</b></div>
        ${body}
      </section>
      <p class="muted small stream-source-where"><span class="stream-source-url">${escapeHtml(url)}</span> <a href="#" id="streamSourceChange">${escapeHtml(t('streamSource.changeIn', { place: t('musicServices.title') }))}</a></p>
    </div>`;
  const retry = $('streamSourceRetry');
  if (retry) retry.onclick = () => { sourceState.loadedFor = ''; renderStreamSource(); };
  const change = $('streamSourceChange');
  if (change) change.onclick = (e) => { e.preventDefault(); openServerSetup(); };
  root.querySelectorAll('.stream-source-play').forEach((button) => {
    button.onclick = () => {
      const station = sourceState.stations.find((s) => s.id === button.dataset.stationId);
      if (station) playStation(station);
    };
  });
}

// ---------- Music services, SiriusXM section: set up ----------

// streamServerSetupMarkup is the address field in the SiriusXM section of
// Music services (views/spotify.js), filled with the saved address.
export function streamServerSetupMarkup() {
  const url = savedBaseURL();
  return `<div class="sp-card ms-server" id="siriusxmServer">
          <h4 class="sp-card-title">${escapeHtml(t('musicServices.siriusxm.serverTitle'))}</h4>
          <p class="ms-note">${escapeHtml(t('musicServices.siriusxm.serverIntro'))}</p>
          <label class="ms-server-label" for="siriusxmServerURL">${escapeHtml(t('streamSource.serverLabel'))}</label>
          <div class="stream-source-connect">
            <input id="siriusxmServerURL" type="url" inputmode="url" spellcheck="false" autocomplete="off" placeholder="http://192.0.2.10:8765" value="${escapeAttr(url)}" aria-describedby="siriusxmServerHelp siriusxmServerMsg">
            <button class="btn btn-primary" id="siriusxmServerSave">${escapeHtml(t('musicServices.siriusxm.save'))}</button>
            <button class="btn${url ? '' : ' hidden'}" id="siriusxmServerRemove">${escapeHtml(t('musicServices.siriusxm.remove'))}</button>
          </div>
          <p class="muted small" id="siriusxmServerHelp">${escapeHtml(t('streamSource.serverHelp'))}</p>
          <p class="ms-server-msg" id="siriusxmServerMsg" role="status" aria-live="polite"></p>
        </div>`;
}

function setSetupMessage(text, kind = '') {
  const msg = $('siriusxmServerMsg');
  if (!msg) return;
  msg.textContent = text;
  msg.dataset.kind = kind;
}

// afterAddressChange brings everything that reads the address up to date:
// the section's heading line, its Remove button, and the radio fold.
function afterAddressChange() {
  const url = savedBaseURL();
  const st = $('msSiriusxmState');
  if (st) st.textContent = t(siriusxmStateKey(url));
  setServiceStatus('siriusxm', siriusxmTabStatus(url));
  const remove = $('siriusxmServerRemove');
  if (remove) remove.classList.toggle('hidden', !url);
  // "It stopped with the Bose cloud, vote for it" is no longer true once a
  // server of their own plays it, so the line steps back while one is saved.
  const why = $('siriusxmWhy');
  if (why) why.classList.toggle('hidden', !!url);
  syncStreamSourcePanel();
}

function removeServer() {
  const had = !!savedBaseURL();
  saveBaseURL('');
  const input = $('siriusxmServerURL');
  if (input) input.value = '';
  setSetupMessage(had ? t('musicServices.siriusxm.removed') : '', 'ok');
  afterAddressChange();
}

// saveServer checks the address and that the server answers with its
// stations, and only then saves it. An emptied field forgets the server.
async function saveServer(raw) {
  const url = String(raw || '').trim();
  if (!url) { removeServer(); return; }
  if (!streamSourceAddressOK(url)) {
    setSetupMessage(t('streamSource.badURL'), 'error');
    return;
  }
  const save = $('siriusxmServerSave');
  if (save) save.disabled = true;
  setSetupMessage(t('musicServices.siriusxm.checking'));
  try {
    const stations = await StreamSourceStations(url);
    saveBaseURL(url);
    sourceState.loadedFor = url;
    sourceState.stations = Array.isArray(stations) ? stations : [];
    sourceState.error = '';
    sourceState.loading = false;
    setSetupMessage(t('musicServices.siriusxm.saved'), 'ok');
  } catch (e) {
    console.warn('stream source:', e);
    setSetupMessage(t('streamSource.failed', { url }), 'error');
  } finally {
    if (save) save.disabled = false;
    afterAddressChange();
  }
}

// wireStreamServerSetup attaches the field's handlers after the view was drawn.
export function wireStreamServerSetup() {
  const input = $('siriusxmServerURL');
  const save = $('siriusxmServerSave');
  const remove = $('siriusxmServerRemove');
  const submit = () => { if (input) saveServer(input.value); };
  if (save) save.onclick = submit;
  if (input) input.onkeydown = (e) => { if (e.key === 'Enter') submit(); };
  if (remove) remove.onclick = () => removeServer();
}
