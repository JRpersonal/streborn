// views/streamsource.js — a provider-neutral LAN stream-server browser.
// The source service keeps its own login, provider-specific code, and audio.

import { $, escapeHtml, escapeAttr, getBoxLabel, showError, showToast } from '../utils.js';
import { state } from '../state.js';
import { GetStreamSourcePlayback, StreamSourceStations } from '../api.js';
import { t } from '../i18n/index.js';

const BASE_URL_KEY = 'str.streamSourceBaseURL';
const sourceState = { baseURL: '', stations: [], loading: false, error: '' };
let deps = {};

function savedBaseURL() {
  try { return localStorage.getItem(BASE_URL_KEY) || ''; } catch { return ''; }
}

function saveBaseURL(value) {
  try { localStorage.setItem(BASE_URL_KEY, value); } catch {}
}

export function initStreamSourceView(options = {}) {
  deps = options || {};
}

// streamSourceAddressOK mirrors streamSourceBase in streamsource.go, so a
// wrong entry gets a message in the app's language instead of the Go error,
// which is English (a station name typed here, mistaken for the search below).
export function streamSourceAddressOK(raw) {
  let u;
  try { u = new URL(String(raw || '').trim()); } catch { return false; }
  return (u.protocol === 'http:' || u.protocol === 'https:') && !!u.hostname
    && !u.username && !u.password && !u.search && !u.hash;
}

async function loadStations(baseURL) {
  sourceState.baseURL = baseURL.trim();
  sourceState.stations = [];
  sourceState.error = '';
  // An emptied field forgets the server and clears the message; before, it
  // asked the server again and the same error came straight back.
  if (!sourceState.baseURL) {
    saveBaseURL('');
    renderStreamSource();
    return;
  }
  if (!streamSourceAddressOK(sourceState.baseURL)) {
    sourceState.error = t('streamSource.badURL');
    renderStreamSource();
    return;
  }
  sourceState.loading = true;
  renderStreamSource();
  try {
    sourceState.stations = await StreamSourceStations(sourceState.baseURL);
    saveBaseURL(sourceState.baseURL);
  } catch (e) {
    console.warn('stream source:', e);
    sourceState.error = t('streamSource.failed', { url: sourceState.baseURL });
  } finally {
    sourceState.loading = false;
    renderStreamSource();
  }
}

async function playStation(station) {
  const selected = state.currentBox;
  if (!selected || selected.kind === 'stock') {
    showToast(t('common.pickBox'));
    return;
  }
  try {
    const playback = await GetStreamSourcePlayback(sourceState.baseURL, station.id, station.stream_type || 'audio');
    const title = playback.title || station.name;
    if (typeof deps.playStation !== 'function') throw new Error('Stream playback is unavailable');
    const started = await deps.playStation(station, { ...playback, title });
    if (started) showToast(t('streamSource.playing', { name: title, speaker: getBoxLabel(selected) }));
  } catch (e) {
    showError(String(e));
  }
}

export function renderStreamSource() {
  const root = $('streamSourceInline');
  if (!root) return;
  const baseURL = sourceState.baseURL || savedBaseURL();
  const selected = state.currentBox && state.currentBox.kind !== 'stock' ? getBoxLabel(state.currentBox) : t('common.pickBox');
  const rows = sourceState.stations.map((station) => `
    <li class="stream-source-row">
      <span class="stream-source-name">${escapeHtml(station.name)}</span>
      <button class="btn btn-mini stream-source-play" data-station-id="${escapeAttr(station.id)}">${escapeHtml(t('streamSource.play'))}</button>
    </li>`).join('');
  const body = sourceState.loading
    ? `<p class="muted">${escapeHtml(t('streamSource.loading'))}</p>`
    : sourceState.error
      ? `<p class="stream-source-error">${escapeHtml(sourceState.error)}</p>`
      : sourceState.stations.length
        ? `<ul class="stream-source-list">${rows}</ul>`
        : `<p class="muted">${escapeHtml(t('streamSource.empty'))}</p>`;
  root.innerHTML = `
    <div class="stream-source-page">
      <p class="stream-source-lead">${escapeHtml(t('streamSource.lead'))}</p>
      <section class="stream-source-card">
        <label for="streamSourceURL">${escapeHtml(t('streamSource.serverLabel'))}</label>
        <div class="stream-source-connect">
          <input id="streamSourceURL" type="url" inputmode="url" spellcheck="false" placeholder="http://192.0.2.10:8765" value="${escapeAttr(baseURL)}">
          <button class="btn btn-primary" id="streamSourceConnect">${escapeHtml(t('streamSource.connect'))}</button>
        </div>
        <p class="muted small">${escapeHtml(t('streamSource.serverHelp'))}</p>
      </section>
      <section class="stream-source-card">
        <div class="stream-source-target"><span>${escapeHtml(t('streamSource.forSpeaker'))}</span><b>${escapeHtml(selected)}</b></div>
        ${body}
      </section>
    </div>`;
  const input = $('streamSourceURL');
  const connect = $('streamSourceConnect');
  const submit = () => { if (input) loadStations(input.value); };
  if (connect) connect.onclick = submit;
  if (input) input.onkeydown = (e) => { if (e.key === 'Enter') submit(); };
  root.querySelectorAll('.stream-source-play').forEach((button) => {
    button.onclick = () => {
      const station = sourceState.stations.find((s) => s.id === button.dataset.stationId);
      if (station) playStation(station);
    };
  });
}
