// views/music/presettiles.js: renderPresets, the six preset tiles with their rename,
// long-press and drag handling.

import { DeletePreset, GetPresets, RenamePreset } from '../../api.js';
import { PLAY_ICON } from '../../glyphs.js';
import { keyFailedNote, keyHolds, keyTileError } from '../../shell2/feedback.js';
import { t } from '../../i18n/index.js';
import { logoImgTag, monogramDataUri, spotifyCoverImgTag } from '../../logos.js';
import { boxKeyService, isNativeServicePreset, keyService, nativeServiceActive } from '../../nativeservice.js';
import { presetDetails, presetDetailsText } from '../../presetdetails.js';
import { nativeSpotifySlot, spotifySlotForContext, spotifySlotStillHolds, spotifyKeyGone } from '../../spotifynowplaying.js';
import { state } from '../../state.js';
import { syncPiMode } from '../../pimode.js';
import { presetMayLight } from '../../stoppedstate.js';
import { retryPending } from '../../stuckbuffering.js';
import { syncStickerEntry } from '../../stickers/dialog.js';
import { speakerUnitName } from '../../unitname.js';
import {
  ROW_SIZE,
  boxPresetRows,
  clampRow,
  closeRow2Tip,
  keyIn,
  keyInHTML,
  keyNum,
  keyCapsHTML,
  keyNumHTML as rowKeyNumHTML,
  markRow2Seen,
  row2Seen,
  row2TipClosed,
  rowCount,
  rowCountTitle,
  showNewMarker,
  slotRow,
} from '../../presetrows.js';
import {
  $,
  activeSlotFromLocation,
  appArtFromBoxArt,
  confirmWarn,
  escapeAttr,
  escapeHtml,
  friendlyErrorText,
  isKeyChrome,
  nativeSlotStale,
  orionStationPayload,
  presetAddress,
  presetNameTitle,
  presetOwnArt,
  queueKeyOwningLight,
  queueSlotActive,
  shouldAdoptPresetArt,
  showError,
  showToast,
  shownBoxPreset,
} from '../../utils.js';
import { renderGroupControl } from './group.js';
import { renderNowPlayingBar } from './nowplaying.js';
import { play } from './play.js';
import {
  boxSourceLabel,
  decodeProxyUrl,
  isMeasurableStreamPreset,
  loadPresets,
  lostStrKey,
  presetStateLabel,
  recallBoxPreset,
  setPresetIfUnchanged,
  updatePresetTransferRow,
  wirePresetTransferRow,
} from './presets.js';
import { saveCurrentToSlot } from './save.js';
import { renderKeyNotes } from './keynote.js';
import { wireKeyActionsMenu } from './keysmenu.js';
import { keyFocusMark, keyReport, restoreKeyFocus, syncUi2Keys } from './ui2radio.js';
import { reducedMotion, ui2KeyHoldOpts } from './ui2keyedit.js';
import { askKeyBlocks, keyBlockOn, onKeyBlocksChange, speakerHasLogin } from './keyblocks.js';
import { keyBlockBadgeHTML } from '../../spotifykeyblock.js';
import { syncKeyBlockTip, wireKeyBlockTips } from '../../keyblocktip.js';
import { canShare, openKeyShare } from '../../keyshare/dialog.js';
import { keyMenuButtonHTML, wireKeyMenus } from './keymenu.js';
import { keyLogoKeeper } from '../../keylogokeep.js';

// The key pictures survive a redraw that does not change them (keylogokeep.js).
const keyLogos = keyLogoKeeper();

// wireKeyBlocks draws the keys again when the speaker they belong to says
// something new about its blocked Spotify accounts, and wires the badge's
// tooltip. Once.
let keyBlocksWired = false;
function wireKeyBlocks() {
  if (keyBlocksWired) return;
  keyBlocksWired = true;
  wireKeyBlockTips();
  onKeyBlocksChange((host) => {
    if (!state.currentBox || state.currentBox.host !== host) return;
    // Somebody picked the speaker in Spotify: the "tap it once" a press left
    // on a key is done, whether or not a key was pressed since (#2722).
    if (speakerHasLogin(host)) {
      for (const slot of Object.keys(state.presetErrors)) {
        if (state.presetErrors[slot] === t('play.errSpotifyLogin')) delete state.presetErrors[slot];
      }
    }
    if ($('presets')) renderPresets();
  });
}

// syncKeyActions brings the Transfer buttons, the "More key actions" menu and
// every Print stickers way in up to date and wires them on first sight. Every
// draw of the keys calls it, after the UI 2.0 Radio head line (with the menu
// and its Transfer entry) is in place; so does the UI 2.0 key editor once it
// has moved Transfer next to its keys or drawn its own Print stickers button
// (shell2/speakers/keyeditor.js, #2350).
export function syncKeyActions() {
  wireKeyActionsMenu();
  wirePresetTransferRow();
  updatePresetTransferRow();
  syncStickerEntry();
}

export function renderPresets() {
  const grid = $('presets');
  syncPiMode();
  // The preview keeps the keyboard on the key it was on across the rebuild.
  const keyFocus = keyFocusMark();
  // A Spotify key whose account Spotify blocks on this speaker wears a red
  // badge (#2353). The speaker is asked at most once per draw-and-five-minutes
  // when it has a Spotify key and has said nothing lately (keyblocks.js).
  wireKeyBlocks();
  askKeyBlocks(state.currentBox, state.presets);
  grid.innerHTML = '';
  // The second row of six keys (#1110): only on a speaker whose agent keeps
  // it. Everything else renders exactly the one row it always had.
  const rows = boxPresetRows(state.currentBox, state.presets);
  state.presetRow = clampRow(state.presetRow, rows);
  const shownRow = state.presetRow;
  // Which rows hold the key that is playing, for the tab's playing marker.
  const playingRows = new Set();
  // Share (keyshare/dialog.js): on every key with something on it, when
  // there is another STR speaker to share it with.
  const sharable = canShare(state.currentBox);
  renderGroupControl();
  const activeSlot = activeSlotFromLocation(state.nowLocation);
  // Remember the active Spotify slot from the per-slot /spotify/stream-<slot>.ogg
  // URL. A hardware next/prev advances go-librespot but can drop the slot from
  // the box's now-playing location, leaving only the generic "Spotify" name. We
  // keep the last known slot so the right tile stays lit. We must NOT fall back
  // to matching the preset NAME: a preset literally named "Spotify" (the generic
  // source name) would otherwise falsely light up, e.g. preset 1 lit up instead
  // of the playing preset 6 after pressing next on the remote.
  const spotifyPlaying = !!state.nowLocation && /\/spotify\/stream/.test(state.nowLocation);
  if (!spotifyPlaying) state.nowSpotifySlot = null;
  else if (activeSlot !== null) state.nowSpotifySlot = activeSlot;
  else if (state.nowSpotifySlot != null) {
    // The Spotify app took over the "(STR)" speaker: same generic location, but
    // the engine now plays a context the key does not hold (#1077, issue 14).
    const held = state.presets.find(x => x.slot === state.nowSpotifySlot);
    if (held && held.type === 'spotify' && !spotifySlotStillHolds(held.uri, state.spotifyNow, held.account)) {
      state.nowSpotifySlot = null;
    }
  }
  // The remembered key was emptied or now holds something else than Spotify:
  // forget it, or it blocks the context match below and no key lights (#1975).
  if (spotifyKeyGone(state.presets, state.nowSpotifySlot)) state.nowSpotifySlot = null;
  // Playback no key started (the Spotify app, then a hold that saved it on a
  // key) never gets a per-slot URL: light the key that holds the playing
  // context, by URI only (#1217). The stale check above drops it again once
  // the engine moves to something else.
  if (spotifyPlaying && state.nowSpotifySlot == null) {
    state.nowSpotifySlot = spotifySlotForContext(state.presets, state.spotifyNow);
  }
  // The speaker's own Spotify client (the "(L+R)" entry in the Spotify app)
  // plays a context it names in its location; the key holding that context
  // lights up, e.g. right after a hold saved it (#1077 issue 18).
  const nativeSpotifyKey = spotifyPlaying ? null : nativeSpotifySlot(state.presets, state.nowLocation);
  // If the speaker is playing through the stream proxy, resolve the
  // real stream URL of the source slot. That lets us mark sibling
  // slots with the same station as active too. Otherwise only the
  // single slot named in /stream/<n> would light up.
  // The station the speaker is ACTUALLY playing, decoded from the native ORION
  // descriptor (null for Spotify or a bare /stream/<n> proxy). While the box's
  // own preset list is re-synced under a stale recall, this is the only reliable
  // identity of the live audio, so a slot whose stored station has since changed
  // can be told apart from the one still coming out of the speaker (#758).
  const orionNow = orionStationPayload(state.nowLocation);
  const playingURL = orionNow && orionNow.streamUrl ? decodeProxyUrl(orionNow.streamUrl) : '';
  const playingName = orionNow && typeof orionNow.name === 'string' ? orionNow.name : '';
  let activeStreamURL = null;
  if (activeSlot !== null) {
    const ap = state.presets.find(x => x.slot === activeSlot);
    if (ap) activeStreamURL = ap.stream_url;
  } else if (playingURL) {
    // A native preset whose descriptor carries the RAW proxy form rather than a
    // per-slot one: the slot lookup finds nothing, and the location is the
    // descriptor rather than a URL, so neither of the matches above can fire
    // and no tile lit up while the speaker was plainly playing one of them.
    // The real station URL is inside the descriptor, and that does match what
    // the key holds.
    activeStreamURL = playingURL;
  }
  // The lit tile, for the stuck-buffering check in refreshStatus (#1077).
  state.activePresetSlot = null;
  // A stopped speaker still reports the selected station's location, but its
  // key is not playing and must not read as lit (#1526). A key click's
  // optimistic window lights it before the speaker has left STOP_STATE.
  const mayLight = presetMayLight(state.nowPlayState, state.optimisticUntil, Date.now());
  const optimistic = Date.now() < (state.optimisticUntil || 0);
  // While a folder a key started plays, that key alone is lit: a song of the
  // folder that another key holds on its own lit that key as well (#2446).
  // A press on any other key is excluded for its optimistic window, since the
  // queue reply says active until the agent has stopped the folder.
  const queueKey = mayLight && (!!state.nowLocation || optimistic)
    ? queueKeyOwningLight(state.presets, state.queue, state.nowLocation, optimistic && state.optimisticQueueSlot == null)
    : null;
  // Every key of every row is checked for "playing" (the tab of the hidden row
  // shows it), but only the shown row is drawn.
  for (let i = 1; i <= rows * ROW_SIZE; i++) {
    const p = state.presets.find(x => x.slot === i);
    // A slot STR does not manage may still hold one of the box's own presets
    // (e.g. a Deezer playlist set on the speaker). Show it so the user sees and
    // can recall it, instead of a misleading "empty" tile. The firmware has
    // six keys of its own, so a row-2 slot never holds one. The placeholder
    // the agent keeps on a key whose single press plays its second row
    // (#1910) is no station of its own: that tile stays empty.
    const bp = !p && i <= ROW_SIZE ? shownBoxPreset(state.boxPresets, i) : null;
    // The queue match is checked outside the location gate below: right after
    // a click on a library album or folder key the optimistic location is
    // empty (the key stores no stream URL) and only the optimistic queue card
    // names the key (#978). Outside that window it still needs a location, so
    // a queue left active on a speaker that went quiet lights nothing.
    const queueLit = mayLight && (!!state.nowLocation || optimistic)
      && queueSlotActive(p, state.queue, state.nowLocation);
    const baseActive = p && (queueLit || (queueKey === null && mayLight && state.nowLocation && (
      p.stream_url === state.nowLocation ||
      (activeSlot !== null && p.slot === activeSlot) ||
      (activeStreamURL && p.stream_url === activeStreamURL) ||
      // Spotify: light the slot we recalled (remembered from the per-slot URL),
      // which survives a next/prev that drops the slot from the now-playing
      // location. Never match on the preset name (see nowSpotifySlot note above).
      (p.type === 'spotify' && spotifyPlaying && state.nowSpotifySlot != null && p.slot === state.nowSpotifySlot) ||
      (p.type === 'spotify' && nativeSpotifyKey != null && p.slot === nativeSpotifyKey) ||
      // Pandora / iHeartRadio: the speaker reports the service's own station
      // reference, which is exactly what the key stores.
      nativeServiceActive(p, state.nowLocation)
      // A music-library album or folder: the key stores no stream URL and the
      // box plays one track URL after another, so only the agent's queue card
      // names the key (#1190). Matched by queueLit above.
    )));
    // While a native descriptor is playing, drop a slot whose stored station no
    // longer matches the live audio: a preset list re-synced from the box remote
    // must not leave the freshly-changed tile lit as "playing" (#758). Only bites
    // when the speaker plays native radio (orionNow set) and the identity is
    // known and differs; otherwise baseActive stands unchanged.
    const isActive = baseActive && !(orionNow && nativeSlotStale({
      presetName: p && p.name,
      presetUrl: p && p.stream_url,
      playingName,
      playingUrl: playingURL,
    }));
    if (isActive && p && state.activePresetSlot === null) state.activePresetSlot = i;
    const bpActive = !!bp && queueKey === null && !!state.nowLocation && !!bp.location && state.nowLocation === bp.location;
    if ((isActive && p) || (bpActive && !lostStrKey(bp))) playingRows.add(slotRow(i));
    if (slotRow(i) !== shownRow) continue;
    // A key that is not radio says so in one quiet word after its number. No
    // coloured dot with it: that read like a status or "playing".
    const service = p ? keyService(p) : (bp ? boxKeyService(bp.source) : '');
    const numHTML = keyNumHTML(i) + (service ? `<span class="key-service">${escapeHtml(service)}</span>` : '');
    const hasErr = !!state.presetErrors[i];
    const div = document.createElement('div');
    div.className = 'preset' + (p || bp ? '' : ' empty') + (isActive ? ' playing' : '') + (hasErr ? ' error' : '') + (bp ? ' box-native' : '');
    div.dataset.slot = i;
    if (slotRow(i) === 2) div.classList.add('row2');
    if (p) {
      const retrying = !hasErr && retryPending(state.presetRetrying && state.presetRetrying[i], Date.now());
      const stateLabel = presetStateLabel(i, isActive, hasErr, retrying);
      const hint = state.nowLocation && !isActive
        ? `<div class="preset-hint">${escapeHtml(t('preset.longPressHint'))}</div>`
        : '';
      // Preset logo fallback chain:
      //   1. p.art candidates (pipe-separated if present).
      //   2. state.nowIcon ONLY when p.art is empty and the preset
      //      is currently active. Otherwise a logo from the actively
      //      playing station could leak onto an inactive preset
      //      button whose p.art is broken and falls through.
      //   3. DDG / Google service for stream host and its root
      //      domain.
      const presetCandidates = [];
      const addCands = (val) => {
        if (!val) return;
        for (const c of String(val).split('|')) {
          const t = c.trim();
          if (t && !presetCandidates.includes(t)) presetCandidates.push(t);
        }
      };
      // For a native play the box's <art> tag is the agent's own loopback
      // art-proxy URL (built for the speaker's display); adopting THAT would
      // persist a URL that is dead from this machine and hand the tile to the
      // DDG grey-chevron fallback, the exact poisoning the hold-save had
      // (#696). Unwrap first, and gate + persist on the unwrapped value.
      const adoptIcon = appArtFromBoxArt(state.nowIcon);
      if (p.type === 'spotify') {
        // Show the playlist or album cover STORED on the key (the agent fills
        // p.art from Spotify's oEmbed thumbnail when the key is saved, #1312).
        // That image is fixed at save time, so it neither changes nor lags
        // with the track playing, which is why the live now-playing art is
        // still never adopted here. Unwrapped like any stored art; with no
        // cover or one that does not load, spotifyCoverImgTag keeps the
        // Spotify glyph. A key stored without a cover (a playlist Spotify's
        // lookup does not name) gets one from the agent the first time it
        // plays, and the preset revision brings it here (#1870).
        addCands(appArtFromBoxArt(p.art));
      } else if (presetOwnArt(p)) {
        // Same unwrap on the STORED art: keys hold-saved by v0.9.56 and older
        // already carry the box-loopback wrapper (the reporter's six keys in
        // the #696 bundle do), so unwrapping at render gives them back their
        // real image URL without rewriting the store. A library album or
        // folder key has no art of its own and shows its first track's cover,
        // the media server's albumArtURI (#1301).
        addCands(appArtFromBoxArt(presetOwnArt(p)));
      } else if (isActive && shouldAdoptPresetArt(adoptIcon, p)) {
        // Same gate refreshStatus uses to decide whether a late-arriving logo
        // is worth a redraw, so the two cannot drift apart.
        addCands(adoptIcon);
        // Auto-persist so the preset has its logo on the next load. Guarded:
        // skipped when the slot changed on the box since this list was loaded,
        // so the adopt never reverts a save from another client (#758).
        p.art = adoptIcon;
        setPresetIfUnchanged(state.currentBox, p, { art: adoptIcon });
      }
      // Render through the same Go-validated hydration the search and
      // Recently-played tiles use (logoImgTag + ResolveStationLogo): the raw
      // data-fallbacks cascade cannot reject DuckDuckGo's grey "no icon"
      // chevron, which the icon service serves as a real image on its 404, so
      // a station with no logo anywhere wore the chevron on its key while the
      // search row for the same station correctly fell back to the letter
      // tile (#696, EPIC CLASSICAL). A Spotify key validates its stored cover
      // the same way, with the Spotify glyph instead of the monogram as the
      // immediate src and fallback (spotifyCoverImgTag). The first DIRECT art candidate is
      // handed over as the favicon to validate; icon-service entries stored in
      // older chains are dropped here because the resolver rederives them from
      // the hosts, status-checked.
      let logo;
      if (p.type === 'spotify') {
        logo = spotifyCoverImgTag(presetCandidates[0], 'preset-logo');
      } else {
        const directArt = presetCandidates.find(
          (c) => /^https?:\/\//i.test(c) && !c.startsWith('https://icons.duckduckgo.com/')
        ) || '';
        logo = logoImgTag({
          name: p.name,
          favicon: directArt,
          homepage: p.homepage || '',
          url: p.stream_url || '',
          url_resolved: p.stream_url || '',
        }, 'preset-logo', { allowHomepage: true }); // a key: the user keeps this station, so its homepage may be asked
      }
      // The rate measured on the running stream corrects the station's stored
      // one (radio-browser's is often missing or wrong), so the key keeps the
      // real value after a reload and the other clients see it too. Never for
      // Spotify presets: SetPreset is radio-only and would overwrite the URI.
      if (isActive && state.nowBitrate > 0 && (p.bitrate || 0) !== state.nowBitrate && isMeasurableStreamPreset(p)) {
        p.bitrate = state.nowBitrate;
        // Guarded: never rewrite a slot another client changed meanwhile (#758).
        setPresetIfUnchanged(state.currentBox, p, { bitrate: state.nowBitrate });
      }
      // The key's details name the rate SAVED on it (keyBitrate), never the
      // live measurement: that one lives in the player bar beside the playing
      // time (discussion #2513).
      // The key prints its name and nothing else about what it holds: where it
      // plays from ("from MinimServer", "from Pandora"), its bitrate and the
      // Spotify account it was saved under made the keys busy, the account in
      // Spotify green most of all (discussion #1587). They are kept in the
      // name's hover title, with the station address (#2103), and in a line
      // only a screen reader reads; Speakers > Keys and alarms prints them.
      const details = presetDetails(p, state.spotifyAccountNames, t, { named: true });
      const address = isNativeServicePreset(p) ? '' : presetAddress(p, decodeProxyUrl);
      const nameTitle = presetNameTitle(p.name || keyIn(i, t), details, address);
      // A key shows what is SAVED on it: a short, static name, plus the markers
      // that say it is the one playing (the green .playing tile and the
      // Playing/Buffering/Paused line from presetStateLabel). It deliberately
      // carries NO live track line. Until 2026-08-23 the active key also
      // rendered state.nowTitle and marqueed it, but a tile is one third of the
      // window minus a 32px logo, so practically every "Artist - Title"
      // overflowed and scrolled, while the now-playing bar a few centimetres
      // above scrolled the identical string ("the app looks busy ... why
      // display the same information in two places? The song title/artist
      // almost always scrolls in the preset key area because the space is not
      // wide enough for the string", user report 2026-08-23). The running title
      // now lives only in that bar, which is the full window wide.
      // The badge goes under the name. In the head beside rename and clear it
      // squeezed the number down to "Ke..." on a second-row key, so the
      // number of the key it is about was the part that went missing
      // (discussion #1587). The tiles have room under a name.
      // The head carries one "more" button, shown on hover or keyboard focus
      // (style.css); its menu holds Copy to other keys, Rename and Clear key
      // (keymenu.js, discussion #1587).
      const block = keyBlockOn(state.currentBox && state.currentBox.host, p);
      // A press just said the same in its error line: once is enough.
      const saidByPress = hasErr && block && (block.kind === 'nobody' || block.kind === 'noLogin');
      const blockBadge = saidByPress ? '' : keyBlockBadgeHTML(block, t, { slot: i, scope: 'tiles' });
      div.innerHTML = `
        <div class="preset-head"><span class="num">${numHTML}</span><span class="preset-acts">${keyMenuButtonHTML(i, t('keyMenu.actions', { key: keyIn(i, t) }), t('keyMenu.tip'))}</span></div>
        <div class="preset-body">
          ${logo}
          <div class="preset-text">
            <div class="name clamp-2" title="${escapeAttr(nameTitle)}">${escapeHtml(p.name || keyIn(i, t))}</div>
            ${blockBadge ? `<div class="preset-badge">${blockBadge}</div>` : ''}
            ${presetDetailsSrHTML(details.filter((d) => d !== service))}
            ${stateLabel}
          </div>
        </div>
        ${hint}
        <div class="long-press-bar" id="lp-bar-${i}"></div>
      `;
      // The same picture as the last draw keeps its element, so a redraw
      // never flashes the letter tile before the resolved picture is back.
      keyLogos.place(i, logo, div.querySelector('img.preset-logo'));
    } else if (bp && lostStrKey(bp)) {
      // A key STR itself wrote that the store no longer backs: the firmware
      // kept it across a removal and reinstall of STR, the stream behind it
      // went with the store, and a press plays nothing. It used to render as
      // the box-native tile below, i.e. as a playable speaker-side preset,
      // which is how the desktop showed six stations on a speaker whose store
      // had been empty for a day (#882). Shown and named, not offered: the
      // hint says where the key comes back from, the banner above the grid
      // says it for all of them.
      div.classList.add('lost');
      const srcLabel = boxSourceLabel(bp.source);
      const logo =
        `<img class="preset-logo" alt="" src="${escapeAttr(monogramDataUri(bp.name || srcLabel || '?'))}"/>`;
      div.innerHTML = `
        <div class="preset-head"><span class="num">${numHTML}</span></div>
        <div class="preset-body">
          ${logo}
          <div class="preset-text">
            ${boxKeyNameHTML(bp, srcLabel)}
            <div class="preset-box-hint">${escapeHtml(t('preset.lostOnSpeaker'))}</div>
          </div>
        </div>
        <div class="long-press-bar" id="lp-bar-${i}"></div>
      `;
    } else if (bp) {
      // The box's own preset (a source STR does not manage, e.g. Deezer). Tap to
      // recall it via the hardware key; the box plays it through its own account.
      if (bpActive) div.classList.add('playing');
      const srcLabel = boxSourceLabel(bp.source);
      const logo =
        `<img class="preset-logo" alt="" src="${escapeAttr(monogramDataUri(bp.name || srcLabel || '?'))}"/>`;
      div.innerHTML = `
        <div class="preset-head"><span class="num">${numHTML}</span></div>
        <div class="preset-body">
          ${logo}
          <div class="preset-text">
            ${boxKeyNameHTML(bp, srcLabel)}
            <div class="preset-box-hint">${escapeHtml(t('preset.boxNativeHint'))}</div>
          </div>
        </div>
      `;
    } else {
      const hint = state.nowLocation
        ? `<div class="preset-hint">${escapeHtml(t('preset.longPressHint'))}</div>`
        : `<div class="url">${escapeHtml(t('preset.searchHint'))}</div>`;
      div.innerHTML = `
        <div class="num">${numHTML}</div>
        <div class="name">${escapeHtml(t('preset.empty'))}</div>
        ${hint}
        <div class="long-press-bar" id="lp-bar-${i}"></div>
      `;
    }
    if (bp && lostStrKey(bp)) {
      // A dead STR key: a tap explains, it never sends a recall the speaker
      // cannot fulfil. The long-press save stays allowed, it is one of the
      // two ways the key comes back (the other is the copy the toast names).
      // The UI 2.0 preview says it in the key's own line, naming key and speaker.
      attachPresetHandlers(div, i, bp, {
        onPlay: () => {
          const report = keyReport(i);
          if (report) lostKeyNotice(i, report);
          else showToast(t('preset.lostOnSpeakerToast'));
        },
        ...ui2KeyHoldOpts(div, i, 'lost'),
      });
    } else if (bp) {
      // Box-native preset: click recalls it; no long-press save so the user's
      // own (e.g. Deezer) preset can't be clobbered by STR's current station.
      attachPresetHandlers(div, i, bp, { onPlay: () => recallBoxPreset(i, keyReport(i)), allowSave: false, ...ui2KeyHoldOpts(div, i, 'native') });
    } else {
      // The UI 2.0 preview saves on a hold too, opens the key's choices on a
      // right click (and on a short press of an empty key), and opens them on
      // a hold when there is nothing to save (ui2keyedit.js).
      attachPresetHandlers(div, i, p, ui2KeyHoldOpts(div, i, p ? 'station' : 'empty'));
    }
    grid.appendChild(div);
  }
  // Copy to other keys, Rename and Clear key sit in the key's menu (keymenu.js).
  wireKeyMenus({
    grid: () => $('presets'),
    t,
    canCopy: () => sharable,
    copy: (slot) => openKeyShare(slot, () => loadPresets()),
    rename: (slot) => renamePresetKey(slot),
    clear: (slot) => confirmClearKey(slot),
  });
  renderPresetRowChrome(rows, shownRow, playingRows);
  // A speaker switch takes the last speaker's key note away (keynote.js).
  renderKeyNotes();
  // The now-playing line names the lit key; repaint it when that changes,
  // since the bar is drawn before the keys on a status tick.
  const lit = state.activePresetSlot;
  if (lit !== lastLitKey) {
    lastLitKey = lit;
    renderNowPlayingBar();
  }
  // No marquee pass here: nothing in a tile scrolls any more (see the tile
  // template above). The saved name wraps and the badge lines clip, so a
  // rebuilt grid needs no measuring frame.
  noteKeysNamed(state.currentBox);
  syncUi2Keys();
  // The transfer row follows the selection; after syncUi2Keys, which builds
  // Radio's Transfer menu entry in the preview on its first call.
  syncKeyActions();
  restoreKeyFocus(keyFocus);
  syncKeyBlockTip();
}

// lastLitKey is the key the now-playing line was last told about.
let lastLitKey = null;

// keysNamed is the speaker the keys were last drawn for ({ host, name }), with
// the name everything over and on them carries: the 1-6 | Press 2× tabs and each
// key's name (speakerUnitName). The UI 2.0 heading over them is "Keys" alone
// since discussion #2272.
let keysNamed = null;

// noteKeysNamed records the name the keys of box are drawn under now.
export function noteKeysNamed(box = state.currentBox) {
  keysNamed = box ? { host: box.host, name: speakerUnitName(box) } : null;
}

// keysNameStale reports whether the keys of box were drawn under another name
// than the one it goes by now. The keys are drawn when the speaker is chosen,
// often before the first zone round says it is half of a stereo pair, and
// they are drawn again only when something on them changes. A pair in standby
// changes nothing, so the keys kept the half's name ("Key 1 on Grace left")
// under a sidebar that already named the pair (#2272).
export function keysNameStale(box = state.currentBox, onLate) {
  if (!box || !keysNamed || keysNamed.host !== box.host) return false;
  return speakerUnitName(box, onLate) !== keysNamed.name;
}

// renameKeysIfStale draws the keys again when the chosen speaker's name
// changed under them: a stereo pair formed or undone, or the pair's own name
// that was still being looked up. main.js calls it after every zone round.
export function renameKeysIfStale() {
  if (keysNameStale(state.currentBox, renameKeysIfStale) && $('presets')) renderPresets();
}

// lostKeyNotice explains, in the UI 2.0 preview's key line, a key left over
// from before STR was reinstalled, with key and speaker named. The current
// layout keeps its toast (renderPresets). A key of a stereo pair is named
// with the pair (unitname.js), as each key's name is.
export function lostKeyNotice(slot, report) {
  const speaker = speakerUnitName(state.currentBox);
  report(t('ui2.feedback.keyLost', { n: keyNum(slot, t), speaker }), 'warn');
}

// clearPresetKey empties a key after the user confirmed it. The current
// layout reloads the keys and shows the error dialog on a refusal. With report
// (the UI 2.0 preview's key line) a refusal stays in the key, and "empty" is
// said only once the preset list read back from the speaker has nothing on
// that key any more.
//
// mark is where the keyboard was before the confirmation (keyFocusMark); the
// preview puts it back on that key once the answer is in.
export async function clearPresetKey(slot, report = null, mark = null) {
  const box = state.currentBox;
  if (!box) return;
  const n = keyNum(slot, t);
  const speaker = speakerUnitName(box);
  try {
    await DeletePreset(box.host, box.port, slot);
    if (!report) { loadPresets(); return; }
  } catch (err) {
    if (!report) { showError(err); return; }
    const reason = friendlyErrorText(String((err && err.message) || err));
    const note = keyTileError('ui2.feedback.keyClearFailedShort', t('ui2.feedback.keyClearFailed', { n, speaker, reason }), reason);
    report(note.text, 'error', note.full);
    restoreKeyFocus(mark);
    return;
  }
  let fresh = null;
  try { fresh = await GetPresets(box.host, box.port); } catch { fresh = null; }
  await loadPresets();
  if (fresh && !keyHolds(fresh, slot)) report(t('ui2.feedback.keyCleared', { n, speaker }), 'ok');
  else report(t('ui2.radio.notConfirmed', { n, speaker }), 'warn');
  restoreKeyFocus(mark);
}

// renameOutcome says how a rename went (err: the refusal, or null). The
// current layout shows the error dialog, or toasts and reloads the keys. With
// report (the UI 2.0 preview's key line) the outcome stays in the key, and the
// new name is called done only once the preset list read back from the
// speaker carries it.
export async function renameOutcome(slot, name, err, report = null, box = state.currentBox) {
  const n = keyNum(slot, t);
  if (!report) {
    if (err) { showError(err); return; }
    showToast(t('preset.renamedKey', { n, name }));
    loadPresets();
    return;
  }
  const speaker = speakerUnitName(box);
  if (err) {
    const note = keyFailedNote(n, speaker, friendlyErrorText(String((err && err.message) || err)));
    report(note.text, 'error', note.full);
    return;
  }
  await loadPresets();
  const same = !!box && !!state.currentBox && state.currentBox.host === box.host;
  if (same && keyHolds(state.presets, slot, name)) report(t('ui2.feedback.keyRenamed', { n, speaker, name }), 'ok');
  else report(t('ui2.radio.notConfirmed', { n, speaker }), 'warn');
}

// presetDetailsSrHTML is the line of a key's details that only a screen
// reader reads (presetdetails.js): the key prints its name alone, and a
// screen reader user who cannot hover the name still hears where it plays
// from, its bitrate and its Spotify account. Visually hidden, so it takes no
// room and the key keeps its height (discussion #2513). '' for no details.
function presetDetailsSrHTML(details) {
  const text = presetDetailsText(details);
  return text ? `<span class="preset-details visually-hidden">${escapeHtml(text)}</span>` : '';
}

// boxKeyNameHTML is the name of a key the speaker keeps by itself (a Deezer
// key, or one left over from before a reinstall), with the service it plays
// from in its hover title and for a screen reader instead of a "from Deezer"
// line under it (discussion #1587). A key without a name shows the service as
// its name.
function boxKeyNameHTML(bp, srcLabel) {
  const name = bp.name || srcLabel || t('preset.onSpeaker');
  const details = bp.name && srcLabel ? [srcLabel] : [];
  return `<div class="name clamp-2" title="${escapeAttr(presetNameTitle(name, details, ''))}">${escapeHtml(name)}</div>`
    + presetDetailsSrHTML(details);
}

// keyNumHTML is the number line of a tile: one key cap, or two on the second
// row (presetrows.keyNumHTML).
function keyNumHTML(slot) {
  return rowKeyNumHTML(slot, t, escapeHtml);
}

// renderPresetRowChrome draws the 1-6 | Press 2× tabs above the grid and the
// explainer of the second row. On a speaker with one row
// both stay hidden and the grid carries no tab semantics, so the classic
// layout is exactly what it was.
function renderPresetRowChrome(rows, shownRow, playingRows) {
  const grid = $('presets');
  const tabs = $('presetRowTabs');
  const intro = $('presetRow2Intro');
  if (!tabs || !grid) return;
  if (rows < 2) {
    tabs.classList.add('hidden');
    tabs.innerHTML = '';
    if (intro) { intro.classList.add('hidden'); intro.innerHTML = ''; }
    grid.removeAttribute('role');
    grid.removeAttribute('aria-labelledby');
    return;
  }
  const speaker = speakerUnitName(state.currentBox);
  const count2 = rowCount(state.presets, 2);
  const isNew = showNewMarker(rows, count2, row2Seen());
  const tab = (row) => {
    const selected = row === shownRow;
    const playing = playingRows.has(row) && !selected;
    const count = row === 2 ? count2 : 0;
    // The name comes from the content, so it always starts with what the tab
    // shows ("Press 2× 2 New", WCAG 2.5.3) and goes on, for a screen reader, with
    // the speaker, how many keys are in use and whether one of them plays.
    const more = [t(row === 2 ? 'preset.row2.tabTwiceName' : 'preset.row2.tabOnceName', { speaker })];
    if (count) more.push(t('preset.row2.tabCountName', { n: count }));
    if (playing) more.push(t('preset.row2.tabPlayingName'));
    const visible = t(row === 2 ? 'preset.row2.tabTwice' : 'preset.row2.tabOnce');
    return `<button type="button" role="tab" class="preset-row-tab" id="presetRowTab${row}" data-row="${row}"`
      + ` aria-selected="${selected ? 'true' : 'false'}" aria-controls="presets" tabindex="${selected ? '0' : '-1'}"`
      + `${row === 2 ? ` title="${escapeAttr(`${t('preset.row2.introBody')}\n${t('preset.row2.introSave')}`)}"` : ''}>`
      + `<span class="prt-label">${escapeHtml(visible)}</span>`
      + (count ? ` <span class="prt-count" title="${escapeAttr(rowCountTitle(count, t))}">${count}</span>` : '')
      + (row === 2 && isNew ? ` <span class="prt-new">${escapeHtml(t('preset.row2.new'))}</span>` : '')
      + (playing ? `<span class="prt-playing" aria-hidden="true" title="${escapeAttr(t('preset.row2.tabPlayingName'))}">${PLAY_ICON}</span>` : '')
      + `<span class="visually-hidden">, ${escapeHtml(more.join(', '))}</span>`
      + '</button>';
  };
  tabs.setAttribute('role', 'tablist');
  tabs.setAttribute('aria-label', t('preset.row2.tablistName', { speaker }));
  tabs.innerHTML = tab(1) + tab(2);
  tabs.classList.remove('hidden');
  grid.setAttribute('role', 'tabpanel');
  grid.setAttribute('aria-labelledby', 'presetRowTab' + shownRow);
  wireRowTabs(tabs, (row) => selectPresetRow(row, true));
  if (intro) {
    // How the keys work on the speaker itself (double press plays, tap and
    // hold saves) stays on the row, also once keys are in use: people took
    // these for keys of the app only. Who knows it closes it for good; the
    // tab's tooltip still says it. The way to the search goes with the first
    // saved key.
    const showIntro = shownRow === 2 && !row2TipClosed();
    intro.classList.toggle('hidden', !showIntro);
    intro.innerHTML = showIntro
      ? `<p>${keyCapsHTML(7)} ${escapeHtml(t('preset.row2.introBody'))}<br>${escapeHtml(t('preset.row2.introSave'))}</p>`
        + (count2 === 0 ? `<button type="button" class="btn btn-mini" id="presetRow2SearchBtn">${escapeHtml(t('preset.row2.introSearch'))}</button>` : '')
        + `<button type="button" class="row2-tip-close" id="presetRow2TipClose" title="${escapeAttr(t('common.close'))}" aria-label="${escapeAttr(t('common.close'))}">&times;</button>`
      : '';
    const close = $('presetRow2TipClose');
    if (close) close.onclick = () => { closeRow2Tip(); intro.classList.add('hidden'); intro.innerHTML = ''; $('presetRowTab2')?.focus(); };
    const go = $('presetRow2SearchBtn');
    if (go) go.onclick = goToStationSearch;
  }
}

// selectPresetRow switches the key grid to a row. focusTab keeps the keyboard
// on the tab that was just chosen, since the redraw replaces the buttons.
export function selectPresetRow(row, focusTab) {
  const next = row === 2 ? 2 : 1;
  if (next === 2) markRow2Seen();
  if (state.presetRow === next && !focusTab) return;
  state.presetRow = next;
  renderPresets();
  if (focusTab) {
    const el = $('presetRowTab' + next);
    if (el) el.focus();
  }
}

// wireRowTabs is the WAI-ARIA tabs keyboard model shared by the key grid and
// the "Save to key" window: arrows move between the two tabs and choose them
// (in a right-to-left layout the arrows follow the reading direction), Home
// and End jump to the first and last, a click chooses.
export function wireRowTabs(list, onSelect) {
  list.querySelectorAll('[role="tab"]').forEach((el) => {
    el.onclick = () => onSelect(parseInt(el.dataset.row, 10));
  });
  list.onkeydown = (e) => {
    const tabs = [...list.querySelectorAll('[role="tab"]')];
    const at = tabs.indexOf(document.activeElement);
    if (at < 0) return;
    const rtl = getComputedStyle(list).direction === 'rtl';
    let to = -1;
    if (e.key === 'ArrowRight') to = rtl ? at - 1 : at + 1;
    else if (e.key === 'ArrowLeft') to = rtl ? at + 1 : at - 1;
    else if (e.key === 'Home') to = 0;
    else if (e.key === 'End') to = tabs.length - 1;
    else return;
    e.preventDefault();
    to = (to + tabs.length) % tabs.length;
    onSelect(parseInt(tabs[to].dataset.row, 10));
  };
}

// goToStationSearch is the explainer's way forward: the station search right
// under the grid, with the cursor in it.
function goToStationSearch() {
  const q = $('searchQ');
  if (!q) return;
  q.scrollIntoView({ block: 'center', behavior: 'smooth' });
  q.focus();
}

// PRESET_NAME_MAX mirrors maxPresetNameRunes in the agent, so the field stops
// where the speaker's own preset entry does and a typed name is never handed
// back shortened.
const PRESET_NAME_MAX = 64;

// confirmClearKey clears a key after the user confirmed it, from the key's
// menu or the key's choices (ui2keyedit.js). The keyboard comes back to the
// key's menu button afterwards in UI 2.0.
export async function confirmClearKey(slot) {
  const p = state.presets.find(x => x.slot === slot);
  const senderName = p && p.name ? escapeHtml(p.name) : t('preset.placeholderSender');
  const mark = keyFocusMark();
  const ok = await confirmWarn(
    t('preset.confirmClearTitle'),
    t('preset.confirmClearBody', { n: keyInHTML(slot, t, escapeHtml), name: senderName })
  );
  if (!ok) { restoreKeyFocus(mark); return; }
  await clearPresetKey(slot, keyReport(slot), mark);
}

// renamePresetKey lets the user call a key whatever they want (#812). Station
// names arrive from the radio directory shouted in capitals, misspelled, or long
// enough to fill the whole tile, and the key is the user's own. Only the name is
// written: the station, its logo, a Spotify preset's playlist and account all
// stay exactly as they are.
//
// opts.report replaces the key's own status line as the place the outcome is
// told (Speakers > Keys reports in its own result line), and opts.onDone runs
// once the rename is over, whatever the answer (the editor reads its keys again).
export async function renamePresetKey(slot, opts = {}) {
  if (!state.currentBox) return;
  const p = state.presets.find(x => x.slot === slot);
  if (!p) return;
  const current = p.name || '';
  // The preview puts the keyboard back on the key's rename icon afterwards.
  const mark = keyFocusMark();
  const answer = confirmWarn(
    t('preset.renameHeading'),
    `<p>${t('preset.renameBody', { n: keyInHTML(slot, t, escapeHtml) })}</p>`
    + `<input id="presetRenameInput" class="rename-input" type="text" maxlength="${PRESET_NAME_MAX}" />`,
    {
      icon: null,
      calm: true,
      rich: true,
      confirmLabel: t('common.save'),
      confirmClass: 'btn btn-primary',
    },
  );
  // Filled and focused only once the modal is on screen, and the value is set
  // from JS so an apostrophe or a quote in a station name cannot break out of
  // the markup.
  const input = $('presetRenameInput');
  if (input) {
    input.value = current;
    input.focus();
    input.select();
    // Enter is what a person presses after typing a name. Without this the
    // modal's two buttons are the only way out of the field.
    input.onkeydown = (e) => {
      if (e.key !== 'Enter') return;
      e.preventDefault();
      const confirmBtn = $('warnConfirm');
      if (confirmBtn) confirmBtn.click();
    };
  }
  try {
    if (!await answer) return;
    const name = (input ? input.value : '').trim();
    if (!name || name === current) return;
    // The preview's key line names the key and the speaker (null: toasts).
    const box = state.currentBox;
    const report = typeof opts.report === 'function' ? opts.report : keyReport(slot, box);
    if (report) report(t('ui2.feedback.keyRenaming', { n: keyNum(slot, t), speaker: speakerUnitName(box) }), 'busy');
    let failed = null;
    try {
      await RenamePreset(state.currentBox.host, state.currentBox.port, slot, name);
    } catch (err) {
      failed = err;
    }
    await renameOutcome(slot, name, failed, report, box);
  } finally {
    restoreKeyFocus(mark);
    if (typeof opts.onDone === 'function') opts.onDone();
  }
}

// applyTrackScroll, the marquee of the now-playing line, lives in marquee.js.

// attachPresetHandlers wires click (short = play) and long press
// (hold = save the current station to this slot). LONG_PRESS_MS =
// 1100 ms: a clearly deliberate hold, so a normal tap never saves by accident.
// VISUAL_HOLD_DELAY = 180 ms: only after this hold time do we show the
// scale(0.96) visual. A short click avoids the mini jiggle that a transition
// scale-down + scale-up would otherwise produce on the logo.
//
// opts.onPlay overrides the short-click action (box-native presets recall the
// box's hardware key instead of STR's play). opts.allowSave=false disables the
// long-press save so a box-native preset can't be overwritten by a hold.
// The UI 2.0 preview (ui2keyedit.js ui2KeyHoldOpts) passes opts.holdMs (the
// same 1.1 s) and opts.onHold (save what plays, or open the key's choices when
// there is nothing to save), opts.onMenu (a right click or the browser's
// context menu opens the choices, never saves) and opts.onEmptyPress (a short
// press on an empty key opens them too). A hold that fired never also plays.
const LONG_PRESS_MS = 1100;
const VISUAL_HOLD_DELAY = 180;
// isKeyChrome reports whether an event landed on one of the small icons in a
// key's header (clear, rename) rather than on the key itself. Those icons sit
// INSIDE the element that carries the play click and the hold-to-save, so
// without this a tap on the pencil would also start the station, and holding it
// would save over the key the user only wanted to rename. Lives in utils.js.

function attachPresetHandlers(el, slot, preset, opts = {}) {
  const onPlay = opts.onPlay || (() => play(slot));
  const allowSave = opts.allowSave !== false;
  const holdMs = opts.holdMs || LONG_PRESS_MS;
  // The preview's hold decides itself between saving and opening the key's
  // choices (ui2keyedit.js holdAction); the current layout's hold saves what
  // plays, where saving is allowed.
  const onHold = opts.onHold || (allowSave ? () => saveCurrentToSlot(slot, keyReport(slot)) : null);
  const onEmptyPress = opts.onEmptyPress || null;
  // Without motion (the preview only, the current layout is left as it was)
  // the bar does not grow: it stands full once the hold is deliberate, so the
  // key still shows that it is being held.
  let still = false;
  let timer = null;
  let visualTimer = null;
  let armed = false;
  let firedLong = false;
  let startedAt = 0;
  // Looked up on each use: the preview adds a bar to a speaker's own key
  // after this runs (ui2radio.js syncUi2Keys).
  const setBar = (pct) => {
    const bar = el.querySelector('.long-press-bar');
    if (bar) bar.style.width = pct + '%';
  };
  const animateBar = () => {
    // A rebuilt grid (renderPresets) replaced this tile: nothing to fill.
    if (!armed || !el.isConnected) return;
    const elapsed = Date.now() - startedAt;
    // The bar only represents the deliberate-hold window: it fills 0 -> 100%
    // between VISUAL_HOLD_DELAY and holdMs, so it never shows for the
    // first 180 ms (a normal click). Starting it at elapsed/LONG_PRESS_MS made
    // a quick click flash the "save station" bar before mouseup.
    const pct = still ? 100 : Math.min(100, Math.max(0,
      ((elapsed - VISUAL_HOLD_DELAY) / (holdMs - VISUAL_HOLD_DELAY)) * 100));
    setBar(pct);
    if (armed) requestAnimationFrame(animateBar);
  };
  const start = (e) => {
    if (e.button !== undefined && e.button !== 0) return; // left click only
    // A press on one of the icons in the key's header is not a press on the key.
    if (isKeyChrome(e.target)) return;
    armed = true; // we start the hold
    firedLong = false; // true once long press fires
    startedAt = Date.now();
    still = !!opts.holdMs && reducedMotion();
    visualTimer = setTimeout(() => {
      if (!armed) return;
      el.classList.add('long-press');
      // Only start filling the save-progress bar once the hold is deliberate, so
      // a normal short click never flashes it.
      requestAnimationFrame(animateBar);
    }, VISUAL_HOLD_DELAY);
    if (onHold) {
      timer = setTimeout(async () => {
        if (!armed) return;
        // The preview's hold: when the status poll rebuilt the grid while the
        // key was held, the release landed on the new tile and never reached
        // this one, so it may have been a short press. Saving over the key
        // (or opening its choices) then, out of nowhere, would write a key
        // nobody held; the hold is dropped.
        if (opts.onHold && !el.isConnected) { cancel(); return; }
        firedLong = true;
        // The save reports in the preview's key line (keyReport is null in
        // the current layout, which keeps its toasts); with nothing to save
        // the preview's hold opens the key's choices instead.
        await onHold();
        armed = false;
        el.classList.remove('long-press');
        setBar(0);
      }, holdMs);
    }
  };
  const cancel = () => {
    if (!armed) return;
    armed = false;
    if (timer) { clearTimeout(timer); timer = null; }
    if (visualTimer) { clearTimeout(visualTimer); visualTimer = null; }
    el.classList.remove('long-press');
    setBar(0);
  };
  const finish = (e) => {
    if (isKeyChrome(e.target)) return;
    const wasArmed = armed;
    cancel();
    if (!wasArmed) return;
    if (firedLong) return;
    if (preset) onPlay();
    else if (onEmptyPress) onEmptyPress();
  };
  el.addEventListener('mousedown', start);
  el.addEventListener('mouseup', finish);
  el.addEventListener('mouseleave', cancel);
  el.addEventListener('touchstart', (e) => { start(e); }, { passive: true });
  el.addEventListener('touchend', (e) => { finish(e); });
  el.addEventListener('touchcancel', cancel);
  if (opts.onMenu) {
    // The preview's way to a key's choices by pointer: a right click, a long
    // touch (Chromium fires this at about 500 ms, before the 1.1 s hold, so a
    // long touch opens the choices rather than saving) and macOS Ctrl+click
    // (a mousedown with button 0 first). It never saves. It ends the press it
    // interrupts, so the hold does not fire afterwards and lifting the finger
    // or the button does not also play the key. The browser's own menu has
    // nothing to offer on a key.
    el.addEventListener('contextmenu', (e) => {
      e.preventDefault();
      cancel();
      opts.onMenu();
    });
  }
}
