// views/music/save.js: saving what is playing (or a native service) onto a preset
// key, with the already-on-another-key offer.

import {
  LogSpotifySaveGate,
  MovePreset,
  RadioVote,
  SaveNativePreset,
  SavePlayingPreset,
  SaveQueuePreset,
  SaveSpotifyPreset,
  SetPreset,
  SpotifyNowPlaying,
} from '../../api.js';
import { t } from '../../i18n/index.js';
import { saveLibraryTrackPreset } from '../../librarytrackref.js';
import { nativeServiceLabel, nativeServiceSaveable } from '../../nativeservice.js';
import { ROW_SIZE, keyNum } from '../../presetrows.js';
import { offerPresetMove, parsePresetConflict, presetConflictNote } from '../../presetmove.js';
import { sameBoxIdentity } from '../../groups.js';
import { state } from '../../state.js';
import { speakerUnitName } from '../../unitname.js';
import {
  activeSlotFromLocation,
  appArtFromBoxArt,
  confirmWarn,
  escapeHtml,
  friendlyErrorText,
  libraryPlayMatches,
  orionStationPayload,
  queueSaveFallsThrough,
  savePlayingFallsThrough,
  savePresetCase,
  showError,
  showToast,
  spotifyPlaysOnOwnEntry,
  spotifySaveContextURI,
} from '../../utils.js';
import { keyFailedNote, keyHolds, keySavingVerdict, keyVerdict } from '../../shell2/feedback.js';
import { decodeProxyUrl, loadPresets } from './presets.js';
import { refreshStatus } from './status.js';
import { noteSpotifyInfo } from './keyblocks.js';
import { KEY_SAVE_NOTICE_TEXT, blockInfoFromReply, keySaveNotice, ownEntrySaveNote } from '../../spotifykeyblock.js';
import { spotifyAccountLabel } from '../../spotifyaccountlabel.js';

// keyWords names a key and its speaker for the report lines of the UI 2.0
// preview ("key 3", "Kitchen"). A key of a stereo pair is named with the pair,
// "Kitchen (stereo)", as the heading over the keys is (unitname.js).
function keyWords(slot, box = state.currentBox) {
  return { n: keyNum(slot, t), speaker: speakerUnitName(box) };
}

// reportKeyFailed puts a save that did not happen into the key's own line,
// with the reason in the app's words: first on the tile, the whole sentence
// with key and speaker as its full text and for any line that is no tile
// (keyFailedNote; report's third and fourth argument).
function reportKeyFailed(report, slot, reason, kind = 'error') {
  const { n, speaker } = keyWords(slot);
  const note = keyFailedNote(n, speaker, reason);
  report(note.text, kind, note.full, note.full);
}

// announceSaved is the end of every successful save. The current layout
// toasts and reloads the keys, exactly as before. With report (the UI 2.0
// preview's key line, ui2radio.js keyReport) the key says done only after the
// preset list read back from the speaker (loadPresets reads GetPresets) holds
// it on that key, under the name it was saved with when that is known.
async function announceSaved(slot, toastText, report, name = '') {
  if (!report) {
    showToast(toastText);
    await loadPresets();
    return;
  }
  const box = state.currentBox;
  const { n, speaker } = keyWords(slot, box);
  await loadPresets();
  const same = !!box && !!state.currentBox && state.currentBox.host === box.host;
  const v = keyVerdict(n, speaker, same && keyHolds(state.presets, slot, name));
  report(v.text, v.kind);
}

// APP_PLAY_FRESH_MS is how long the app trusts its own record of an ad-hoc
// station it started (state.lastAppPlay) over the box-reported now-playing
// when saving to a key. Short on purpose: it only needs to cover the
// play-then-save gesture and the wake window in which an agent-side resume
// could have raced the play (#252); after that, whatever the box reports IS
// what the user hears, so the box report wins again.
const APP_PLAY_FRESH_MS = 2 * 60 * 1000;

// showPresetSaveError turns a failed preset save into the right message. The
// agent refuses (409 already-on-slot) a save whose station already sits on
// another key rather than silently deleting that key (#836); that is a question,
// not an error, so it becomes the note naming the collision plus the offer to
// move the station onto the key the user pressed (#709/#925). slot is that key;
// without one there is nothing to move to and the plain note is all that is left.
//
// report, when given (the UI 2.0 preview's key line), takes the note and the
// errors instead of the toast and the dialog; the move offer stays a question.
// onConflict, when given (the UI 2.0 key assignment editor), takes the 409
// itself: the editor offers the move in its own line, not in the dialog.
function showPresetSaveError(err, slot, report = null, onConflict = null) {
  const conflict = parsePresetConflict(err);
  if (conflict && typeof onConflict === 'function') {
    onConflict(err);
    return;
  }
  if (conflict) {
    if (slot >= 1 && slot <= 2 * ROW_SIZE && state.currentBox) {
      if (report) report(null);
      presetMoveOffer(conflict, slot);
    } else if (report) {
      report(presetConflictNote(conflict, t), 'warn');
    } else {
      showToast(presetConflictNote(conflict, t));
    }
    return;
  }
  const refusal = savePlayingRefusalKey(err);
  if (report) {
    reportKeyFailed(report, slot, refusal ? t(refusal) : friendlyErrorText(String(err && err.message ? err.message : err)), refusal ? 'warn' : 'error');
    return;
  }
  if (refusal) {
    showError(t(refusal));
    return;
  }
  showError(t('preset.saveFailed', { err: String(err) }));
}

// SAVE_PLAYING_REFUSALS names the speaker agent's "nothing to save" answers of
// a save of what plays (422 with a code). Their text is the agent's own English,
// so the app shows its translated note instead (#1467).
const SAVE_PLAYING_REFUSALS = {
  'nothing-playing': 'preset.noCurrentStation',
  'nothing-saveable': 'preset.nothingSaveable',
  'source-preset-empty': 'preset.sourceKeyEmpty',
};

function savePlayingRefusalKey(err) {
  const m = /^status 422: .*"code"\s*:\s*"([a-z-]+)"/.exec(String(err && err.message ? err.message : err || ''));
  return m && Object.hasOwn(SAVE_PLAYING_REFUSALS, m[1]) ? SAVE_PLAYING_REFUSALS[m[1]] : '';
}

// presetMoveOffer hands offerPresetMove the app's own modal, agent call and grid
// repaint. The decision itself stays in presetmove.js where it is unit-tested.
export function presetMoveOffer(conflict, slot, onBox) {
  const box = onBox || state.currentBox;
  return offerPresetMove({
    conflict,
    toSlot: slot,
    t,
    // confirmWarn writes the body as HTML and a station name comes from the
    // directory, so it is escaped here.
    confirm: (title, body, opts) => confirmWarn(title, escapeHtml(body), opts),
    move: (from, to) => MovePreset(box.host, box.port, from, to),
    toast: showToast,
    fail: showError,
    done: loadPresets,
  });
}

// voteForWhatPlays counts a save of what plays as a vote for the station on
// radio-browser, when the station came from there.
function voteForWhatPlays() {
  if (state.nowUUID) {
    RadioVote(state.nowUUID).catch(() => {});
  }
}

// saveNativeToSlot keeps the Pandora or iHeartRadio station the speaker is
// playing on a key. The app sends only the name: the agent reads the exact
// item from the speaker's own now-playing.
async function saveNativeToSlot(slot, report = null, onConflict = null) {
  const nname = state.nowName || nativeServiceLabel(state.nowSource);
  try {
    await SaveNativePreset(state.currentBox.host, state.currentBox.port, slot, nname);
    await announceSaved(slot, t('preset.savedToKey', { n: keyNum(slot, t), name: nname }), report, nname);
  } catch (err) {
    if (report) showPresetSaveError(err, slot, report, onConflict);
    else showPresetSaveError(err, slot);
  }
}

// saveCurrentToSlot saves the currently playing station onto the
// given slot (overwrites whatever was there before). Uses the
// now_playing data state.nowLocation + state.nowName plus the last
// known logo.
// The Spotify "plan could not be checked" hint is shown once per app run. A
// Premium account whose token cannot read the plan stays unknown for good, and
// repeating the hint on every save would nag exactly those users.
let spotifyPlanHintShown = false;

//
// report(text, kind), when given (the UI 2.0 preview: the held key's own line,
// ui2radio.js keyReport), takes every outcome instead of the toasts and the
// error dialog, named with the key and the speaker, and done is said only
// after the read-back (announceSaved). Without it everything is as before.
//
// opts.onConflict, when given (the UI 2.0 key assignment editor, which falls
// back to this save for an agent without save-playing), receives the agent's
// 409 already-on-slot in place of the move dialog, so the editor can offer the
// move in its own line (docs/UI-2.0.md).
export async function saveCurrentToSlot(slot, report = null, { onConflict = null } = {}) {
  if (report) {
    const { n, speaker } = keyWords(slot);
    report(keySavingVerdict(n, speaker).text, 'busy');
  }
  // Refresh from the speaker first. On a hardware key press,
  // state.nowLocation / nowName often lag behind (the boxws event
  // arrives late). Without the refresh we would save "Station" as
  // the name or the previous station.
  try { await refreshStatus(); } catch {}
  if (!state.nowLocation) {
    if (report) reportKeyFailed(report, slot, t('preset.noCurrentStation'), 'warn');
    else showToast(t('preset.noCurrentStation'));
    return;
  }

  // Pandora, iHeartRadio or Deezer playing: the speaker's own client plays it and the
  // item lives only on the speaker, so the agent reads it from there and keeps
  // it on the key as the speaker's own item. No stream URL is involved.
  if (nativeServiceSaveable(state.nowSource)) {
    if (report) await saveNativeToSlot(slot, report, onConflict);
    else await saveNativeToSlot(slot);
    return;
  }

  // Which save path applies is a pure decision (savePresetCase in utils.js,
  // unit-tested): spotify / app-play / copy-slot / direct.
  const sourceSlot = activeSlotFromLocation(state.nowLocation);
  // A fresh app play is authoritative regardless of what the box reports right
  // now (native-switch lag / wake-resume race, #836). savePresetCase decides;
  // the 'app-play' branch below saves state.lastAppPlay with its real logo chain.
  // A single library track the app started from the Library, still playing:
  // saved with its media server like the Library star button does (#1065).
  const libraryMatch = libraryPlayMatches(state.lastLibraryPlay, state.nowLocation, decodeProxyUrl(state.nowLocation));
  let saveCase = savePresetCase(state.nowLocation, sourceSlot, state.lastAppPlay, Date.now(), APP_PLAY_FRESH_MS, state.queue, libraryMatch);

  // Case folder: a music-library folder plays as the speaker's queue. The
  // speaker only reports the current track, so the agent builds the FOLDER
  // preset from its live queue, the same one the Library star button stores
  // (#1030). When the agent says no folder plays after all (the queue ended a
  // moment ago), or it is too old to know the call, the save falls through to
  // the paths below as if no queue were known.
  if (saveCase === 'queue') {
    try {
      const fname = await SaveQueuePreset(state.currentBox.host, state.currentBox.port, slot);
      await announceSaved(slot, t('library.folderPresetSaved', { n: keyNum(slot, t), name: fname || state.nowName || '' }), report, fname || '');
      return;
    } catch (err) {
      if (!queueSaveFallsThrough(err)) {
        showPresetSaveError(err, slot, report, onConflict);
        return;
      }
      saveCase = savePresetCase(state.nowLocation, sourceSlot, state.lastAppPlay, Date.now(), APP_PLAY_FRESH_MS, null, libraryMatch);
    }
  }

  // Case Spotify: the speaker is playing a Spotify playlist (saveSpotifyToSlot).
  if (saveCase === 'spotify') {
    if (!report) {
      await saveSpotifyToSlot(slot);
      return;
    }
    // The preview: the notices (needs a login, needs Premium) join the
    // verdict, which waits for the read-back like every other save.
    const sr = keySpotifyReport(slot, report, onConflict);
    const box = state.currentBox;
    if (await saveSpotifyToSlot(slot, sr, box)) {
      const { n, speaker } = keyWords(slot, box);
      const same = !!box && !!state.currentBox && state.currentBox.host === box.host;
      const v = keyVerdict(n, speaker, same && keyHolds(state.presets, slot));
      report([v.text, ...sr.notes].join(' '), sr.notes.length && v.kind === 'ok' ? 'warn' : v.kind);
    }
    return;
  }

  // Case library track: the speaker plays the single music-library track the
  // app started from the Library. Saved through SaveLibraryPreset with the media
  // server, exactly what the Library star button stores, so the key shows its
  // "from <server>" line and plays straight from the server. The 'direct' path
  // below stored it as a plain stream and lost the server (#1065).
  if (saveCase === 'library') {
    const lib = state.lastLibraryPlay;
    const lname = lib.name || state.nowName || '(track)';
    try {
      // With the track's object on its server when the play knew it (#919).
      await saveLibraryTrackPreset(state.currentBox.host, state.currentBox.port, slot, {
        name: lname, url: lib.url, art: lib.art || '', source: lib.source || '',
        durationSec: lib.durationSec || 0, ref: lib.ref || null,
        artist: lib.artist || '', album: lib.album || '',
      });
      await announceSaved(slot, t('preset.savedToKey', { n: keyNum(slot, t), name: lname }), report, lname);
    } catch (err) {
      showPresetSaveError(err, slot, report, onConflict);
    }
    return;
  }

  // Case A: speaker is playing a proxy item
  // (location = /stream/<sourceSlot>). That happens when the
  // station was triggered via a hardware key or by selecting
  // another soft slot. In that case we copy the source preset
  // directly onto the target slot: name, URL, art logo one to one.
  // That bypasses state.nowIcon / state.nowName completely; on
  // hardware press both often still hold the previous station.
  // Same-slot saves (sourceSlot === slot) must take this path too: falling
  // through to Case B would store the box-visible /stream/<n> proxy URL and
  // permanently clobber the preset's origin URL (#252).
  if (saveCase === 'app-play' || saveCase === 'copy-slot') {
    // The app itself started an ad-hoc station moments ago, yet the box
    // reports a /stream/<slot> location: on a speaker that was asleep, an
    // agent-side wake resume racing the play can have put the PREVIOUS
    // preset back on (#252). Copying that preset here saved the OLD station
    // onto the key while the user's chosen one silently vanished. The app
    // knows exactly which station the user picked, so save its own record;
    // the plain copy below remains for the true hardware-key case, where the
    // app has no record of the play.
    const app = state.lastAppPlay;
    if (saveCase === 'app-play') {
      const aname = app.name || t('preset.placeholderSender');
      try {
        await SetPreset(
          state.currentBox.host, state.currentBox.port,
          slot, aname, app.url, app.icon || '', app.bitrate || 0, app.homepage || '', app.codec || ''
        );
        await announceSaved(slot, t('preset.savedToKey', { n: keyNum(slot, t), name: aname }), report, aname);
        if (app.uuid) {
          RadioVote(app.uuid).catch(() => {});
        }
      } catch (err) {
        showPresetSaveError(err, slot, report, onConflict);
      }
      return;
    }
    const src = state.presets.find(p => p.slot === sourceSlot);
    if (src && src.stream_url) {
      try {
        await SetPreset(
          state.currentBox.host, state.currentBox.port,
          slot, src.name, src.stream_url, src.art || '', src.bitrate || 0, src.homepage || '', src.codec || ''
        );
        await announceSaved(slot, t('preset.copiedToKey', { n: keyNum(slot, t), name: src.name }), report, src.name);
        return;
      } catch (err) {
        showPresetSaveError(err, slot, report, onConflict);
        return;
      }
    }
    // No stored preset to copy from (empty source slot) and no fresh app
    // play record: the only URL available is the box's own /stream/<n>
    // proxy location, which must never be saved as a preset.
    if (report) reportKeyFailed(report, slot, t('preset.sourceKeyEmpty'));
    else showError(t('preset.saveFailed', { err: 'source preset empty' }));
    return;
  }

  // Case station: a stream the app did not just start, or started longer ago
  // than APP_PLAY_FRESH_MS. The speaker agent keeps its own record of every
  // play with the whole logo chain, the homepage and the codec, and knows
  // which form of the stream the speaker reports; the now-playing below holds
  // one logo guess and neither of the others. Rebuilding the station from it
  // stored a directory's site icon in place of the station's logo, and the
  // phone page saved the same station differently (#1467). So the agent saves
  // it, through the same call as the phone page's hold. Only an agent or an
  // app build without that call falls back to the app's own save below.
  try {
    const saved = (await SavePlayingPreset(state.currentBox.host, state.currentBox.port, slot)) || {};
    const shown = saved.name || state.nowName || t('preset.placeholderSender');
    // A key's own stream is a copy of that key, and is announced as one.
    const toast = saved.kind === 'copy' ? 'preset.copiedToKey' : 'preset.savedToKey';
    await announceSaved(slot, t(toast, { n: keyNum(slot, t), name: shown }), report, saved.name || '');
    voteForWhatPlays();
    return;
  } catch (err) {
    if (!savePlayingFallsThrough(err)) {
      showPresetSaveError(err, slot, report, onConflict);
      return;
    }
  }

  // Case B: speaker is playing a stream that does NOT go through
  // our proxy (for example a station started directly via the radio
  // search). Use state.nowLocation / nowName / nowIcon as before.
  //
  // Unless it is a NATIVE radio preset, where the speaker fetches the stream
  // itself and its location is the ORION descriptor rather than a URL. Saving
  // that verbatim posts "/station?data=..." as the stream, which the speaker
  // rightly refuses:
  //
  //   status 422 {"code":"stream-url-invalid","error":"This selection can't be
  //   saved as a preset (no playable stream)."}
  //
  // Reported on #608, and it hit every hold-to-save on a speaker whose presets
  // had migrated to the native form: the "+" button kept working because that
  // path uses the app's own record of the station instead of the speaker's.
  // The descriptor carries the name, the logo and the stream URL, so unwrap it
  // and save what is actually playing. slotFromOrionStation already handles
  // the case where that stream URL is a per-slot proxy; this is the rest of
  // them, above all the /stream/raw form.
  const orion = orionStationPayload(state.nowLocation);
  if (orion && orion.streamUrl) {
    const oname = orion.name || state.nowName || t('preset.placeholderSender');
    // The descriptor's imageUrl is built for the SPEAKER, not for us: it is
    // the agent's loopback art proxy (or its /icon.png stand-in), which only
    // resolves on the box itself. Persisting it verbatim was the #696 bug:
    // every hold-saved key held art that is dead from the user's machine, the
    // tile's <img> fell through to the DuckDuckGo stream-host icon, and DDG's
    // 404 body is the grey chevron the webview renders without firing onerror
    // (see app_library.go). Unwrap to the real image URL; when that leaves
    // nothing (stand-in logo), try the now-playing icon the same way.
    const oart = appArtFromBoxArt(orion.imageUrl) || appArtFromBoxArt(state.nowIcon);
    try {
      await SetPreset(
        state.currentBox.host, state.currentBox.port,
        slot, oname, decodeProxyUrl(orion.streamUrl), oart,
        state.nowBitrate || 0, '', ''
      );
      await announceSaved(slot, t('preset.savedToKey', { n: keyNum(slot, t), name: oname }), report, oname);
    } catch (err) {
      showPresetSaveError(err, slot, report, onConflict);
    }
    return;
  }

  const name = state.nowName || t('preset.placeholderSender');
  // The codec is only known when this stream is the one the app itself
  // started (radio-browser reported it at play time); the box does not
  // report one.
  const appRec = state.lastAppPlay;
  const codec = (appRec && appRec.url === decodeProxyUrl(state.nowLocation)) ? (appRec.codec || '') : '';
  try {
    // state.nowIcon carries the box's <art> tag, which for anything the agent
    // wrapped is its loopback art-proxy URL: unwrap so the store keeps the
    // real image URL, never a URL only the box can fetch (#696, same poison
    // shape as the orion branch above).
    await SetPreset(
      state.currentBox.host, state.currentBox.port,
      slot, name, decodeProxyUrl(state.nowLocation), appArtFromBoxArt(state.nowIcon), state.nowBitrate || 0, '', codec
    );
    await announceSaved(slot, t('preset.savedToKey', { n: keyNum(slot, t), name }), report, name);
    voteForWhatPlays();
  } catch (err) {
    showPresetSaveError(err, slot, report, onConflict);
  }
}

// SPOTIFY_KEY_SAVE_REFUSALS are the speaker agent's refusals of a Spotify key
// that no account on the speaker could play (#2434, the agent's
// spotifysavegate.go). The agent decides: only it knows the stored logins,
// the refusals, the plans and which account its fallback would play a key
// with. Nothing is stored, so the app says what to do instead of "saved".
const SPOTIFY_KEY_SAVE_REFUSALS = {
  'spotify-key-no-login': 'preset.spotifyKeyNoLogin',
  'spotify-key-account-cannot-play': 'preset.spotifyKeyNoPlayableAccount',
};

// spotifyKeySaveRefusalKey is the message key for such a refusal ("status
// 422: {"code":"spotify-key-no-login",...}"), '' for anything else.
export function spotifyKeySaveRefusalKey(err) {
  const m = /status 422: .*"code"\s*:\s*"([a-z-]+)"/.exec(String(err && err.message ? err.message : err || ''));
  return m && Object.hasOwn(SPOTIFY_KEY_SAVE_REFUSALS, m[1]) ? SPOTIFY_KEY_SAVE_REFUSALS[m[1]] : '';
}

// spotifyKeyRefusalNote is such a refusal as a key tile says it (discussion
// #2434): text, two short lines in the key itself, without "Key 3 of Kitchen
// was not changed", since the note already sits in key 3; full, the steps,
// for the tooltip and the screen reader. A free or blocked account adds why.
// refusalKey is a spotifyKeySaveRefusalKey answer; null for anything else.
export function spotifyKeyRefusalNote(refusalKey) {
  if (!Object.values(SPOTIFY_KEY_SAVE_REFUSALS).includes(refusalKey)) return null;
  const why = refusalKey === SPOTIFY_KEY_SAVE_REFUSALS['spotify-key-account-cannot-play']
    ? `${t('preset.spotifyKeyRefusedAccount')} `
    : '';
  return { text: t('preset.spotifyKeyRefused'), full: why + t('preset.spotifyKeyRefusedHelp') };
}

// keySpotifyReport is how a Spotify save speaks in the UI 2.0 preview's key
// line: the errors there, the notices collected for the verdict that follows
// the read-back, and nothing at all for a speaker switched meanwhile. The
// agent's refusal of a key no account could play says so in two short lines
// and hands its steps over as the line's full text (report's third argument).
function keySpotifyReport(slot, report, onConflict = null) {
  const notes = [];
  return {
    notes,
    saved: () => {},
    notice: (key, _ms, params) => { notes.push(t(key, params)); },
    error: (key) => {
      const refusal = spotifyKeyRefusalNote(key);
      if (refusal) report(refusal.text, 'error', refusal.full);
      else reportKeyFailed(report, slot, t(key));
    },
    failed: (err) => showPresetSaveError(err, slot, report, onConflict),
    switched: () => report(null),
  };
}

// toastSpotifyReport is how a Spotify save speaks in the Music view: toasts,
// and the move offer for a selection that already sits on another key.
function toastSpotifyReport(slot) {
  return {
    saved: (name) => showToast(t('preset.savedToKey', { n: keyNum(slot, t), name })),
    notice: (key, ms, params) => showToast(t(key, params), ms),
    error: (key) => showError(t(key)),
    failed: (err) => showPresetSaveError(err, slot),
  };
}

// saveSpotifyToSlot is the Spotify case of saveCurrentToSlot: the speaker is
// playing a Spotify playlist. Save a REAL Spotify preset (type=spotify with the
// playlist URI), not a radio link to the raw stream. The latter showed the album
// cover instead of the Spotify logo and could not recall/shuffle the playlist.
// Needs the current context (playlist URI) from /spotify/info.
//
// report says how the outcome reaches the user (toastSpotifyReport by default;
// the UI 2.0 Spotify view reports in its own card). Resolves true once the
// speaker has stored the key, false otherwise.
//
// onBox is the speaker the save is for (the selected one by default). Both
// requests go to it, and a different speaker selected while its Spotify read
// was out ends the save: the playing state read after that read belongs to
// the new speaker, so saving would mix the two. report.switched, when given,
// says so; the toasts stay quiet, as a play does on a switch.
export async function saveSpotifyToSlot(slot, report = toastSpotifyReport(slot), onBox = state.currentBox) {
  const box = onBox;
  if (!box) return false;
  // We can only save a real, recallable Spotify preset when we know the
  // playlist/album/track context URI. The state.spotifyNow context is only
  // refreshed by a throttled (>3s) background poll, so at save time it can
  // lag or be momentarily empty even while a real playlist is playing. That
  // made a legitimate save fail with a false "no replayable playlist" (Pierre,
  // #45, was on Premium playing a playlist). Re-read the live context from the
  // speaker now instead of trusting the cache.
  // The URI itself is decided after the engine read below
  // (spotifySaveContextURI): the engine's context only counts while the
  // speaker is playing STR's engine stream.
  let engineCtx = state.spotifyNow ? state.spotifyNow.context : '';
  let acct = (state.spotifyNow && state.spotifyNow.account) || '';
  // Whether a key on THIS speaker could play at all. The same read already
  // happens here, so asking costs nothing. undefined means the speaker's
  // agent predates the field, and "cannot tell" must never become a warning.
  let canRecall;
  // And whether the account behind it can do an on-demand recall at all. A free
  // Spotify account cannot, so the key stores fine and then never plays: that is
  // the entitlement half of #976, which the login check alone never covered.
  let premiumRequired;
  // Whether the speaker could find out the plan at all. premiumRequired false
  // means EITHER Premium OR an unanswered question (Spotify answering 429 is
  // the common one, #1314), and only np.product tells them apart. undefined =
  // the speaker was not readable, which stays silent like every other gate.
  let planKnown;
  // Whether the agent judges the key itself before storing it (#2434), and
  // what the speaker said about its blocked accounts: the facts the key's
  // badge is drawn from (keySaveNotice).
  let gate = false;
  let info = null;
  let gateRead = 'unknown';
  try {
    const np = await SpotifyNowPlaying(box.host, box.port);
    noteSpotifyInfo(box.host, np);
    if (np) {
      gateRead = 'yes';
      if (np.context) engineCtx = np.context;
      if (np.account) acct = np.account;
      if (np.canRecall !== null && np.canRecall !== undefined) canRecall = !!np.canRecall;
      if (np.premiumRequired !== null && np.premiumRequired !== undefined) premiumRequired = !!np.premiumRequired;
      planKnown = !!np.product;
      gate = np.keySaveGate === true;
      info = blockInfoFromReply(np);
    }
  } catch { gateRead = 'no'; }
  if (!sameBoxIdentity(state.currentBox, box)) {
    if (report.switched) report.switched();
    return false;
  }
  // Fallback: go-librespot's /spotify/info can report an empty context even
  // while a real playlist is playing (it depends on how playback was started).
  // The box's own now-playing still carries the URI STR wrote into its
  // /playback/container/<base64 spotify:...> location, so decode that before
  // giving up (Pierre, #45: Premium, a playlist was playing, the box location
  // held spotify:playlist:..., but np.context came back empty so the save
  // wrongly failed).
  //
  // And the reverse (#1077 issue 15): on the speaker's OWN Spotify entry
  // (source SPOTIFY, same /playback/container location form) STR's engine is
  // not what plays, yet it can still hold an older, paused context. Taking
  // that saved the wrong album under the playing song's name, the duplicate
  // guard refused it as "already on key 6", and "Move" would have taken it
  // off key 6. So the speaker's own location decides there, and the engine
  // answer is used only for the account and the recall gates.
  const ctxUri = spotifySaveContextURI(state.nowSource, state.nowLocation, engineCtx);
  // Read before the save: the speaker switches its source for a moment once
  // the key is written, so a read afterwards would no longer say it (#2676).
  const ownEntry = spotifyPlaysOnOwnEntry(state.nowSource, state.nowLocation);
  if (!ctxUri) {
    // Spotify is playing but the speaker reported no playlist/album/track
    // context. This is NOT the same as a non-replayable station: a real
    // station carries a (non-replayable) context that the agent rejects on
    // save below. An empty context almost always means an out-of-date speaker
    // agent that cannot capture the context yet (the app updates separately
    // from the on-box agent) or a will_play event the agent missed. Guide the
    // user to update the speaker and replay the playlist rather than falsely
    // claiming there is no playlist.
    report.error('preset.spotifyContextUnknown');
    return false;
  }
  const sname = state.nowName || 'Spotify';
  try {
    await SaveSpotifyPreset(
      box.host, box.port,
      slot, sname, ctxUri, acct
    );
    report.saved(sname);
    // A plan the speaker had not read yet is usually only a moment away: when
    // a different account has just picked the speaker in Spotify, the engine
    // reads that account's plan a few hundred milliseconds after the switch,
    // and the read above can land in between (#1339: plan=premium remembered
    // 47 ms before the save, the hint shown anyway). The save itself takes
    // long enough for the plan to arrive, so ask once more before saying it
    // could not be checked. A failed re-read keeps the first answer.
    if (planKnown === false) {
      try {
        const again = await SpotifyNowPlaying(box.host, box.port);
        if (again) {
          if (again.canRecall !== null && again.canRecall !== undefined) canRecall = !!again.canRecall;
          if (again.premiumRequired !== null && again.premiumRequired !== undefined) premiumRequired = !!again.premiumRequired;
          planKnown = !!again.product;
          if (again.canRecall !== null && again.canRecall !== undefined) {
            gate = again.keySaveGate === true;
            info = blockInfoFromReply(again);
          }
        }
      } catch {}
    }
    // Whether the key just stored will play when it is pressed (#976). An
    // agent since #2434 refuses a key no account on the speaker could play
    // before anything is written (the catch below), so a key it stored plays
    // and the app adds nothing. An older agent stores the key either way, and
    // the app then judges the key as its badge does: by the key's account and
    // the speaker's fallback, not by the account logged in now, which told a
    // key another household account plays that it needed Premium.
    // keySaveNotice (spotifykeyblock.js) decides; "cannot tell" stays silent.
    // The plan hint is not a warning but a hint, once per app run: the key
    // may well be fine, but a free account would make it silent and nothing
    // else would say so.
    const notice = keySaveNotice({ gate, canRecall, premiumRequired, planKnown, info, account: acct, uri: ctxUri, planHintShown: spotifyPlanHintShown });
    // Saved from the speaker's own Spotify entry: the key plays it with the
    // (STR) entry's login, which may be another account (#2676).
    const own = ownEntrySaveNote({ ownEntry, account: acct, notice, label: spotifyAccountLabel(acct, state.spotifyAccountNames) });
    if (own) {
      report.notice(own.key, 12000, own.params);
    } else {
      if (notice === 'plan-unknown') spotifyPlanHintShown = true;
      if (notice !== 'none') report.notice(KEY_SAVE_NOTICE_TEXT[notice], notice === 'plan-unknown' ? 10000 : 12000);
    }
    // Which notice was shown, and what it was decided from. Without this a
    // report of "two different notices for one long press" cannot be read out
    // of a bundle at all (#976).
    // An older build has no such binding, and logging must never be the reason
    // a save reports a failure, so the rejection is swallowed.
    try {
      LogSpotifySaveGate(box.host, slot,
        canRecall === undefined ? 'unknown' : (canRecall ? 'yes' : 'no'),
        premiumRequired === undefined ? 'unknown' : (premiumRequired ? 'yes' : 'no'),
        (gateRead === 'yes' ? notice : notice + ' (speaker not readable)') + (gate ? ' (agent judged the key)' : '') + (own ? ' (saved from the speaker\'s own Spotify entry, note shown)' : ''))?.catch(() => {});
    } catch {}
    await loadPresets();
    return true;
  } catch (err) {
    // The agent validates the context and returns 422 spotify-uri-unplayable
    // for a genuinely non-replayable selection (a Spotify radio/station). Show
    // the precise "no replayable playlist" message for that; a generic failure
    // otherwise.
    const msg = String(err);
    const refused = spotifyKeySaveRefusalKey(msg);
    if (refused) {
      report.error(refused);
    } else if (/spotify-uri-unplayable|replayable playlist/i.test(msg)) {
      report.error('preset.spotifyNotSaveable');
    } else {
      report.failed(err);
    }
    return false;
  }
}
