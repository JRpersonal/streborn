// views/music/markup.js: the #view-box markup (topbar, status bar, transport,
// volume, preset grid, search). Returned as a string so main.js can assign it
// after the skeleton exists; the ids are what the other Music modules and the
// speaker picker in main.js (#boxSelect) look up.

import { t } from '../../i18n/index.js';
import { escapeAttr, escapeHtml } from '../../utils.js';
import { NEXT_ICON, PAUSE_ICON, POWER_ICON, PREV_ICON, REFRESH_ICON, REPEAT_ICON, SHUFFLE_ICON, STOP_ICON, VOLUME_ICON } from '../../glyphs.js';
import { stickerButtonHTML, stickerHintHTML } from '../../stickers/dialog.js';
import { keyActionsMenuHTML, transferButtonHTML } from './keysmenu.js';
import { streamSourcePanelMarkup } from '../streamsource.js';
import { filterButtonHTML, filterPanelHTML } from './filterpanel.js';
import { THUMB_GLYPH } from '../../savedsongs/thumb.js';

// ---------- Box steuern View ----------

export function musicViewMarkup() {
  return `
  <div class="topbar">
    <div class="topbar-head">
      <div class="topbar-title">${escapeHtml(t('topbar.title'))}</div>
      <button class="btn-icon" id="refreshBtn" aria-label="${escapeAttr(t('topbar.refreshTitle'))}" title="${escapeAttr(t('topbar.refreshTitle'))}"><span class="refresh-icon" aria-hidden="true">${REFRESH_ICON}</span></button>
    </div>
    <div class="box-select" id="boxSelect">${escapeHtml(t('speaker.searching'))}</div>
  </div>
  <div id="boxHint" class="box-hint hidden">
    <p>${escapeHtml(t('speaker.choose'))}</p>
  </div>
  <div id="boxControls" class="hidden">
    <div class="status-bar" id="statusBar" role="status" aria-live="polite">
      <img class="now-cover hidden" id="nowCover" alt="">
      <div class="status-main" id="statusMain"></div>
      <div class="track-progress hidden" id="trackProgress">
        <span class="track-time" id="trackElapsed" data-room="00:00">0:00</span>
        <div class="track-bar" id="trackBar"><div class="track-bar-fill" id="trackBarFill"></div></div>
        <span class="track-time" id="trackTotal"></span>
      </div>
    </div>
    <label class="title-swap-row hidden" id="titleSwapRow"><input type="checkbox" id="titleSwapToggle"> <span>${escapeHtml(t('status.titleSwap'))}</span></label>
    <div class="spotify-refused-row hidden" id="spotifyRefusedRow" role="status"></div>
    <div class="group-control" id="groupControl"></div>
    <div class="controls">
      <button class="btn btn-mini hidden" id="trackPrevBtn" title="${escapeAttr(t('controls.prev'))}" aria-label="${escapeAttr(t('controls.prev'))}">${PREV_ICON}</button>
      <button class="btn" id="pauseBtn">${PAUSE_ICON} ${escapeHtml(t('controls.pause'))}</button>
      <button class="btn btn-mini hidden" id="trackNextBtn" title="${escapeAttr(t('controls.next'))}" aria-label="${escapeAttr(t('controls.next'))}">${NEXT_ICON}</button>
      <button type="button" class="btn btn-mini ss-thumb hidden" id="saveSongBtn" aria-pressed="false" title="${escapeAttr(t('savedSongs.save'))}" aria-label="${escapeAttr(t('savedSongs.save'))}">${THUMB_GLYPH}</button>
      <button class="btn" id="stopBtn">${STOP_ICON} ${escapeHtml(t('controls.stop'))}</button>
      <div class="queue-controls hidden" id="queueControls">
        <button class="btn btn-mini" id="queuePrevBtn" title="${escapeAttr(t('controls.prev'))}">${PREV_ICON} ${escapeHtml(t('controls.prev'))}</button>
        <button class="btn btn-mini" id="queueNextBtn" title="${escapeAttr(t('controls.next'))}">${NEXT_ICON} ${escapeHtml(t('controls.next'))}</button>
        <button class="btn btn-mini toggle-btn" id="queueShuffleBtn" aria-label="${escapeAttr(t('controls.shuffle'))}" title="${escapeAttr(t('controls.shuffle'))}">${SHUFFLE_ICON}</button>
        <button class="btn btn-mini toggle-btn" id="queueRepeatBtn" aria-label="${escapeAttr(t('controls.repeat'))}" title="${escapeAttr(t('controls.repeat'))}">${REPEAT_ICON}</button>
        <span class="queue-pos" id="queuePos"></span>
      </div>
      <div class="source-buttons" id="sourceButtons">
        <span class="source-inputs" id="sourceInputs"></span>
        <button class="btn btn-power btn-source-icon" id="powerBtn" aria-pressed="false" aria-label="${escapeAttr(t('controls.powerTitle'))}" title="${escapeAttr(t('controls.powerTitle'))}">${POWER_ICON}</button>
      </div>
      <div class="volume-control">
        <span class="vol-scope hidden" id="musicVolumeScope"></span>
        <button class="vol-icon vol-mute" id="volMute" aria-pressed="false" aria-label="${escapeAttr(t('controls.mute'))}" title="${escapeAttr(t('controls.mute'))}">${VOLUME_ICON}</button>
        <button class="btn btn-mini vol-step" id="volDown" aria-label="${escapeAttr(t('controls.volumeDown'))}" title="${escapeAttr(t('controls.volumeDown'))}">&#8722;</button>
        <input type="range" id="musicVolume" min="0" max="100" step="1" aria-label="${escapeAttr(t('controls.volume'))}" title="${escapeAttr(t('controls.volumeWheelHint'))}" />
        <button class="btn btn-mini vol-step" id="volUp" aria-label="${escapeAttr(t('controls.volumeUp'))}" title="${escapeAttr(t('controls.volumeUp'))}">+</button>
        <span class="vol-val" id="musicVolumeVal">--</span>
        
      </div>
    </div>
    <div class="preset-row-tabs hidden" id="presetRowTabs"></div>
    <div class="preset-row2-intro hidden" id="presetRow2Intro"></div>
    <div class="grid" id="presets"></div>
    <div class="preset-copy-row">
      ${transferButtonHTML()}
      ${keyActionsMenuHTML(stickerButtonHTML())}
    </div>
    ${stickerHintHTML()}
    <div class="search">
      <h3>${escapeHtml(t('search.heading'))} <small>(${escapeHtml(t('search.headingSub'))})</small></h3>
      ${streamSourcePanelMarkup()}
      <div class="search-input-row">
        <input type="text" id="searchQ" placeholder="${escapeAttr(t('search.placeholder'))}" />
        ${filterButtonHTML()}
        <button class="btn" id="searchBtn">${escapeHtml(t('search.btn'))}</button>
        <button class="btn btn-mini" id="topBtn">${escapeHtml(t('search.topBtn'))}</button>
        <button class="btn btn-mini hidden" id="favModeBtn" title="${escapeAttr(t('search.favBtnTitle'))}">${escapeHtml(t('search.favBtn'))}</button>
        <button class="btn btn-mini hidden" id="pandoraModeBtn" title="${escapeAttr(t('pandora.btnTitle'))}">Pandora</button>
      </div>
      ${filterPanelHTML(`<div class="search-filters">
        <label>${escapeHtml(t('search.countryLabel'))}:
          <select id="searchCountry"></select>
        </label>
        <label>${escapeHtml(t('search.languageLabel'))}:
          <select id="searchLang"><option value="">${escapeHtml(t('search.allLanguages'))}</option></select>
        </label>
        <label>${escapeHtml(t('search.orderLabel'))}:
          <select id="searchOrder"></select>
        </label>
        <label>${escapeHtml(t('search.bitrateLabel'))}:
          <select id="searchBitrate">
            <option value="0">${escapeHtml(t('search.bitrateAny'))}</option>
            <option value="64">&ge; 64 kbit/s</option>
            <option value="96">&ge; 96 kbit/s</option>
            <option value="128">&ge; 128 kbit/s</option>
            <option value="192">&ge; 192 kbit/s</option>
            <option value="256">&ge; 256 kbit/s</option>
            <option value="320">&ge; 320 kbit/s</option>
          </select>
        </label>
        <label><input type="checkbox" id="searchOnlyOK" checked /> ${escapeHtml(t('search.onlyOK'))}</label>
        <label><input type="checkbox" id="searchOnlyBose" checked /> ${escapeHtml(t('search.onlyBose'))}</label>
      </div>
        <div class="genre-chips" id="genreChips" role="group" aria-label="${escapeAttr(t('search.genres'))}"></div>`)}
      <div class="search-count muted small hidden" id="searchCount"></div>
      <details class="search-addhint" id="addStationBox">
        <summary>${escapeHtml(t('search.addStationCta'))}</summary>
        <div class="search-addhint-body">
          ${escapeHtml(t('search.addStationHint'))}
          <div class="search-addhint-actions">
            <button class="btn btn-mini" id="addStationOpenBtn">radio-browser.info</button>
          </div>
        </div>
      </details>
      <div class="search-results" id="searchResults"></div>
      <div class="load-more-row hidden" id="loadMoreRow">
        <button class="btn btn-mini" id="loadMoreBtn">${escapeHtml(t('search.loadMore'))}</button>
      </div>
    </div>
  </div>
`;
}
