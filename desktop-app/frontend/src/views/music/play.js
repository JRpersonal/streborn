// views/music/play.js: play(): recalling a preset key on the selected speaker (or
// its group master), the volume re-apply after a wake, and the friendly error
// text.

import { boxFetch, PlaySlot } from '../../api.js';
import { refuseKeyWithoutEngine } from '../../enginestate.js';
import { parsePlayRejection, resolveBoxByRef, sameBoxIdentity } from '../../groups.js';
import { t } from '../../i18n/index.js';
import { libraryFileGoneName, libraryFileGoneNotice, libraryServerOffName, libraryServerOffNotice } from '../../libraryserveroff.js';
import { isNativeServicePreset } from '../../nativeservice.js';
import { isServerOffRefusal } from '../../serveralive.js';
import { beginRecall } from '../../spotifynowplaying.js';
import { staleNoticeText } from '../../stalestereo.js';
import { state } from '../../state.js';
import { isRadioPreset, stationDnsKey, watchStationDns } from '../../stationdns.js';
import {
  optimisticQueue, optimisticSpotifyLocation, KEY_PRESS_REARM_MS, KEY_PRESS_WINDOW_MS, QUEUE_PRESS_HOLD_MS, QUEUE_PRESS_REARM_MS, showToast,
} from '../../utils.js';
import { notReadyMessageKey, noteWakeSucceeded } from '../../wakeescalation.js';
import { throttledSetVolume } from '../settings.js';
import { deps } from './deps.js';
import { effectivePlayTarget } from './group.js';
import { expireKeyBlocks } from './keyblocks.js';
import { scheduleLiveBitrate, scheduleLiveTitle } from './live.js';
import { renderNowPlayingBar } from './nowplaying.js';
import { BOX_LOOPBACK } from './presets.js';
import { renderPresets } from './presettiles.js';
import { refreshStatus } from './status.js';
import { currentPairTarget, musicVolEl, musicVolValEl, pairSetVolume, rereadMusicVolumeAfterWake } from './volume.js';
import { showVolumeValue } from './volumestep.js';
import { appMustReapplyWakeVolume } from './wakevolume.js';

// reapplyDesiredVolume re-sends the user's chosen volume after the box
// has woken from standby to play. Waking from standby resets the box to
// its own stored volume (often 30), which silently discards the level the
// user set while it was idle. We push the desired level again a couple of
// times across the wake window, reflect it in the slider right away, and
// hold off the slider-from-box sync for a few seconds so it cannot snap
// back to 30 in between. No-op until the user has actually set a volume.
//
// Only for an agent older than v1.13.0: a current one puts back the level
// set while the speaker slept, or the start volume, in its own restore after
// the wake, and this write landing before that restore kept a stale slider
// level instead of the start volume (#2181, wakevolume.js).
function reapplyDesiredVolume() {
  const v = state.desiredVolume;
  const box = state.currentBox;
  if (v == null || !box) return;
  if (!appMustReapplyWakeVolume(box.version)) return;
  // Reflect the level in the slider right away and hold off the
  // slider-from-box sync. Send the volume early, while the box is still
  // buffering (before audio output), so the stream is not briefly audible
  // at the box's woken default (30). This is safe now that the agent
  // serializes box commands (boxCmdMu): a volume PUT can no longer race the
  // play and waits for it via the mutex instead of colliding. A second PUT
  // a bit later makes sure it sticks if the first landed before the box
  // had fully woken.
  state.musicVolUntil = Date.now() + 5000;
  if (musicVolEl) {
    musicVolEl.value = String(v);
    showVolumeValue(musicVolValEl, String(v), t);
  }
  // A pair woke as two speakers, so both get the level the pair slider last
  // gave them; one level for both would undo the balance between the halves.
  const pairLevels = state.desiredPairLevels;
  const apply = () => {
    if (state.currentBox !== box) return;
    const target = pairLevels && currentPairTarget();
    if (target && target.key === pairLevels.key) {
      target.halves.forEach(b => {
        if (typeof pairLevels.levels[b.host] === 'number') pairSetVolume(b.host, b.port, pairLevels.levels[b.host]);
      });
      return;
    }
    throttledSetVolume(box.host, box.port, v);
  };
  setTimeout(apply, 250);
  setTimeout(apply, 1500);
}

// afterWakingPlay runs once a play on a speaker that was idle or in standby
// returned: an older agent gets the slider's level again, and the slider reads
// the level the speaker came back to a few seconds later, so it does not show
// the one from before standby until the next volume read (#2181).
function afterWakingPlay() {
  reapplyDesiredVolume();
  rereadMusicVolumeAfterWake(state.currentBox);
}

// presetPlayGen counts preset presses, so a lookup watch of an earlier press
// stops when the next press starts.
let presetPlayGen = 0;

// watchPresetDns looks, for a few seconds after a radio key started, whether
// the speaker could look up the station's address (stationdns.js). The press
// itself succeeded the moment the speaker took the command, so without this a
// station an ad-blocker or the router's name server blocks, or one whose
// address no longer exists, stayed silent and the app said nothing. Only a failed lookup is said here; every other
// station failure keeps its existing handling.
function watchPresetDns(box, p, gen) {
  if (!box || !isRadioPreset(p)) return;
  const startBox = state.currentBox;
  watchStationDns({
    fetchStatus: async () => {
      const r = await boxFetch(box, '/api/stream-status', {}, 4000);
      return r.ok ? r.json() : null;
    },
    url: p.stream_url,
    stillCurrent: () => gen === presetPlayGen && sameBoxIdentity(state.currentBox, startBox),
  }).then((fail) => {
    if (fail && gen === presetPlayGen) showToast(t(stationDnsKey(fail.reason)));
  }).catch(() => {});
}

export async function play(slot) {
  const gen = ++presetPlayGen;
  // Was the box idle/standby before this play? Waking resets its volume,
  // so we re-apply the user's chosen level afterwards only in that case
  // (a normal preset switch while already playing keeps the live volume).
  const wasIdle = !state.nowPlayState || state.nowSource === 'STANDBY';
  // Was it playing? A press the speaker then does not answer gets a sentence
  // about a busy speaker, not the standby advice (#2376): "switch it on at the
  // speaker" reads as nonsense while its music goes on.
  const wasPlaying = state.nowSource !== 'STANDBY' &&
    (state.nowPlayState === 'PLAY_STATE' || state.nowPlayState === 'BUFFERING_STATE');
  // A preset recall supersedes any ad-hoc station the app started: drop the
  // record so a later long-press save goes back to trusting the box report.
  state.lastAppPlay = null;
  state.lastLibraryPlay = null;
  const p = state.presets.find(x => x.slot === slot);
  if (p) {
    // Optimistic UI: set BUFFERING_STATE immediately so the user
    // gets feedback. Sticky for 6 s. During that window refreshStatus
    // must not flip the preset back to grey when the speaker still
    // reports the old stream or an empty one.
    state.nowPlayState = 'BUFFERING_STATE';
    // A music-library album or folder key stores no stream URL, so the
    // optimistic location below is empty and nothing would name the key until
    // the agent's queue card arrived and the 6 s window ran out (#978): the key
    // lit about ten seconds after the click although the queue started within
    // a second. Name it through an optimistic queue card instead, and remember
    // what the speaker reported before the click so refreshStatus can end the
    // window as soon as the speaker reports something new.
    if (p.type === 'queue') {
      state.queue = optimisticQueue(state.queue, slot);
      state.optimisticQueueSlot = slot;
      state.optimisticQueuePrevLoc = state.nowLocation || '';
      // Held until the press returns (#1767): see queueRecallConfirmed.
      state.optimisticQueueInFlight = gen;
    } else {
      state.optimisticQueueSlot = null;
      state.optimisticQueueInFlight = 0;
    }
    // Spotify presets carry no stream_url (they recall by URI), so without
    // this the optimistic location is empty: the tile would not light up and
    // the click feels ignored until the box confirms several seconds later.
    // Point it at the per-slot Spotify stream the box will report, so the
    // highlight and the "starting" label appear instantly on the CLICKED key.
    // The generic stream.ogg carried no slot, which kept the previously
    // playing key lit as "starting" until the optimistic window ran out
    // (#1077); the slot URL also lets the early release in refreshStatus match.
    state.nowLocation = p.type === 'spotify'
      ? optimisticSpotifyLocation(BOX_LOOPBACK, slot)
      : (isNativeServicePreset(p) && p.native ? (p.native.location || '') : (p.stream_url || ''));
    if (p.type === 'spotify') state.nowSpotifySlot = slot;
    state.nowName = p.name || '';
    state.nowIcon = p.art || '';
    state.nowBitrate = p.bitrate || 0;
    state.nowTitle = ''; // clear so the new station does not briefly show the old track
    // Same for a Spotify song: drop it, start a new generation so any
    // /spotify/info reply still in flight is ignored, remember which context
    // the click wants, and ask again at the next status poll instead of up to
    // three seconds later. Until a reply about THIS preset arrives the line
    // shows the preset name alone (#1077, see spotifynowplaying.js).
    state.spotifyRecall = p.type === 'spotify'
      ? beginRecall(p.uri, state.spotifyNow, Date.now())
      : null;
    state.spotifyNow = null;
    state.spotifyNowGen = (state.spotifyNowGen || 0) + 1;
    state.lastSpotifyNowFetch = 0;
    scheduleLiveBitrate();
    scheduleLiveTitle();
    state.nowUUID = '';
    // A library key holds its card for as long as the press is in flight,
    // which on a sleeping speaker is about 8 s: the 6 s every other key uses
    // ran out first and showed the station the firmware resumes while it
    // wakes (#1767). queuePressReturned re-arms it once the press is back.
    // Any other key on a speaker that sleeps gets the same hold (#2722): the
    // wake alone took 4 s on an ST10, the music started a second after the
    // press returned, and the 6 s from the click ran out in between, so the
    // key went dark just as it began to play. keyPressReturned shortens it
    // again once the press is back.
    const pressAt = Date.now();
    state.optimisticUntil = pressAt + (p.type === 'queue' || wasIdle ? QUEUE_PRESS_HOLD_MS : KEY_PRESS_WINDOW_MS);
    state.optimisticBaseUntil = pressAt + KEY_PRESS_WINDOW_MS;
    delete state.presetErrors[slot];
    // A new press supersedes any retry the agent was making for a key that
    // got stuck (#2228): that key must not turn red later on its own.
    state.presetRetrying = {};
    state.stuckBuf = null;
    renderPresets();
    // Also repaint the now-playing status line from the optimistic state, not
    // just the preset tile: it reads purely from cached state, so without this
    // the "Stream is starting" label only appeared after PlaySlot returned and
    // the next refreshStatus ran, which on a cold soft recall lagged several
    // seconds behind the click. Now the status line tracks the tile instantly.
    renderNowPlayingBar();
  }
  try {
    if (p.type === 'spotify') {
      const pressed = state.currentBox;
      await refuseKeyWithoutEngine(pressed);
      // Another speaker was chosen, or another key pressed, while it was asked.
      if (gen !== presetPlayGen || !sameBoxIdentity(state.currentBox, pressed)) return;
    }
    await PlaySlot(state.currentBox.host, state.currentBox.port, slot);
    queuePressReturned(gen);
    keyPressReturned(gen);
    // The speaker took the command, so it is awake: any run of wake failures
    // it had is over, and the next one starts counting from the beginning.
    noteWakeSucceeded(state.currentBox.host);
    delete state.presetErrors[slot];
    if (wasIdle) afterWakingPlay();
    refreshStatus();
    followPlayStart(gen);
    watchPresetDns(state.currentBox, p, gen);
  } catch (e0) {
    let e = e0;
    // Newer agents reject a recall sent to a grouped follower with a
    // structured 409 ({"error":"box-grouped","master":...}): retry ONCE on
    // the group master, which distributes the audio to the group. Older
    // agents send a raw SOAP string and take the error path unchanged.
    const rej = parsePlayRejection(e0);
    if (rej.grouped) {
      const mb = resolveBoxByRef(rej.master, state.boxes) || effectivePlayTarget();
      if (mb && state.currentBox && mb.host !== state.currentBox.host) {
        try {
          if (p.type === 'spotify') await refuseKeyWithoutEngine(mb);
          await PlaySlot(mb.host, mb.port, slot);
          queuePressReturned(gen);
          keyPressReturned(gen);
          noteWakeSucceeded(mb.host);
          delete state.presetErrors[slot];
          if (wasIdle) afterWakingPlay();
          refreshStatus();
          followPlayStart(gen);
          watchPresetDns(mb, p, gen);
          return;
        } catch (e2) {
          e = e2; // surface the master's error, not the follower's rejection
        }
      }
    }
    const errStr = String(e);
    state.nowPlayState = '';
    state.nowLocation = '';
    state.optimisticUntil = 0;
    if (state.optimisticQueueInFlight === gen) state.optimisticQueueInFlight = 0;
    // A library key whose music server answers but no longer has the music
    // (#919) is labelled ahead of friendlyPlayError, for the reason it gives
    // for the server-off refusal: the raw body holds the preset's name.
    const goneServer = libraryFileGoneName(errStr);
    state.presetErrors[slot] = goneServer !== null
      ? t('play.errMusicFileGone')
      : friendlyPlayError(errStr, (state.currentBox && state.currentBox.host) || "", wasPlaying);
    if (errStr.toLowerCase().includes('spotify-not-logged-in')) expireKeyBlocks(state.currentBox && state.currentBox.host);
    // A server-off mark clears itself when that server announces itself
    // again (#1890, serveralive.js).
    state.presetServerOff[slot] = isServerOffRefusal(errStr);
    renderPresets();
    // The tile label is too small for the multi-step Spotify Connect how-to, so
    // also show it as a (localized) toast. Use the i18n help text, not the raw
    // English backend message, so non-English users get it in their language.
    if (errStr.toLowerCase().includes('spotify-not-logged-in')) {
      showToast(t('play.errSpotifyLoginHelp'));
    }
    // A Liked Songs key whose account has no login on the speaker: the tile
    // says so in short, the toast says how to bring the login back (#1077).
    if (errStr.toLowerCase().includes('spotify-key-account-no-login')) {
      // With this reason the key holds no list of its account's own, but no
      // account on the speaker can play it (#1587).
      showToast(t(/"reason"\s*:\s*"login-missing"/.test(errStr) ? 'keyNote.keyLoginMissing' : 'keyNote.keyAccountNoLogin'));
    }
    // Same for a free Spotify account: the tile only says it needs Premium, the
    // toast says why and how to get the presets playing again (#1636).
    if (errStr.toLowerCase().includes('spotify-premium-required')) {
      showToast(t('play.errSpotifyPremiumHelp'));
    }
    // A library key whose music server is off: the tile says so, the toast
    // names the server and what to do (#1339).
    const offServer = libraryServerOffName(errStr);
    if (offServer !== null) showToast(libraryServerOffNotice(offServer, t));
    // One whose server answers but no longer has the music: the toast says
    // why that usually happens and how to get the key playing again (#919).
    if (goneServer !== null) showToast(libraryFileGoneNotice(goneServer, t));
    // A key on a file of the speaker's USB stick above 48 kHz: the tile says
    // so in short, the toast in a sentence (#1136).
    if (errStr.includes('library-file-hires')) showToast(t('library.usbHiRes'));
    // Half of an old stereo pair: the whole sentence, with where to fix it.
    // "Not ready" on every key, for an hour, is what this replaces (2026-10-04).
    const stale = deps.stereoStaleForError(errStr, (state.currentBox && state.currentBox.host) || '');
    if (stale) showToast(staleNoticeText(stale, t));
    setTimeout(() => refreshStatus(), 2000);
  }
}

// nativeServiceDown names the label for a native-service key the speaker
// cannot start right now, or '' when l (the lowercased error) is not one
// (#1763). Two refusals mean that:
//   - native-service-unavailable: the agent saw the speaker list the service
//     as UNAVAILABLE and did not even try;
//   - native-select-refused carrying the firmware's GENERAL_PANDORA_ERROR
//     (code 1008): the speaker tried and its Pandora client did not answer.
// Any other native-select-refused keeps the plain "speaker refused".
export function nativeServiceDown(l) {
  const s = String(l || '').toLowerCase();
  if (s.includes('native-service-unavailable')) {
    // The agent names the service in "source" (internal/webui playback.go);
    // read that field, not any "iheart" in the preset's name.
    return /"source"\s*:\s*"iheart/.test(s) ? 'play.errNativeServiceUnavailable' : 'play.errPandoraUnavailable';
  }
  if (s.includes('native-select-refused') && (s.includes('general_pandora_error') || /\b1008\b/.test(s))) {
    return 'play.errPandoraUnavailable';
  }
  return '';
}

// queuePressReturned ends the in-flight hold of library key press gen and
// gives the status poll QUEUE_PRESS_REARM_MS more to see the queue's first
// track before the optimistic card is let go (#1767). A newer press owns the
// state, so a stale return changes nothing.
function queuePressReturned(gen) {
  if (state.optimisticQueueInFlight !== gen || gen !== presetPlayGen) return;
  state.optimisticQueueInFlight = 0;
  if (state.optimisticQueueSlot != null) state.optimisticUntil = Date.now() + QUEUE_PRESS_REARM_MS;
}

// keyPressReturned ends the in-flight hold of any other key press gen: the
// window runs to whichever comes later, the 6 s from the click or
// KEY_PRESS_REARM_MS after the press came back, for the status poll to see the
// speaker play (#2722). A window the status poll already confirmed (0) stays
// closed, and a newer press owns the state.
function keyPressReturned(gen) {
  if (gen !== presetPlayGen || state.optimisticQueueSlot != null) return;
  const now = Date.now();
  if (!(now < (state.optimisticUntil || 0))) return;
  state.optimisticUntil = Math.max(state.optimisticBaseUntil || 0, now + KEY_PRESS_REARM_MS);
}

// followPlayStart reads the status every 1.5 s after key press gen came back,
// until the speaker says it plays, at most FOLLOW_READS times. The poll's own
// next round was timed while the speaker still slept, up to 15 s away: an ST10
// played 7.5 s after the press and the key said "now playing" 11 s later
// (#2722). A newer press takes over.
const FOLLOW_MS = 1500;
const FOLLOW_READS = 8;
function followPlayStart(gen, left = FOLLOW_READS) {
  setTimeout(async () => {
    if (gen !== presetPlayGen || !state.currentBox) return;
    try { await refreshStatus(); } catch { /* the next read tries again */ }
    if (left > 1 && state.nowPlayState !== 'PLAY_STATE') followPlayStart(gen, left - 1);
  }, FOLLOW_MS);
}

// friendlyPlayError turns a technical error string into a short
// user-facing hint shown on the preset label.
//
// host is passed so a speaker that keeps refusing to wake gets a DIFFERENT
// sentence on the third attempt than on the first. One sentence for every
// attempt is a dead end: a reporter read the same line over eighty times
// (2026-09-29) and had nowhere to go from it. wasPlaying says the speaker was
// playing when the key was pressed, which takes the standby ladder out of it.
function friendlyPlayError(s, host, wasPlaying) {
  const l = String(s).toLowerCase();
  // First: this refusal is the agent's raw JSON body, and the preset's name in
  // it could hold any of the words the checks below look for (#1339).
  if (libraryServerOffName(s) !== null) return t('play.errMusicServerOff');
  // A key on a file of the speaker's USB stick above 48 kHz (#1136).
  if (l.includes('library-file-hires')) return t('play.errHiRes');
  // Before box_not_ready: a speaker stuck as half of an old stereo pair is
  // "not ready" forever, and the escalation ladder below would send its owner to
  // pull the plug and mail logs, neither of which helps.
  if (deps.stereoStaleForError(s, host)) return t('play.errStereoStale');
  if (l.includes('box_not_ready')) return t(notReadyMessageKey(host, wasPlaying));
  // A Pandora or iHeartRadio key the speaker's own client cannot start right
  // now (#1763). Ahead of the "refused" check below, which the code itself
  // would match.
  const native = nativeServiceDown(l);
  if (native) return t(native);
  // Spotify recall refused because the speaker was never picked as the Spotify
  // Connect device (no go-librespot credential). Key off the stable backend code,
  // not the English message, so rewording the backend never breaks this (#45).
  if (l.includes('spotify-key-account-no-login')) return t('play.errSpotifyKeyAccountNoLogin');
  // The engine is not on the speaker, the update brings it back (#2694).
  if (l.includes('spotify-engine-missing')) return t('keyNote.engineMissing');
  if (l.includes('spotify-not-logged-in')) return t('play.errSpotifyLogin');
  if (l.includes('spotify-premium-required')) return t('play.errSpotifyPremium');
  // Fallback for a refusal that names Premium without the code. Kept after the
  // not-logged-in check, whose message also mentions Premium.
  if (l.includes('premium')) return t('play.errSpotifyPremium');
  if (l.includes('no such host') || l.includes('lookup')) return t('play.errNoInternet');
  if (l.includes('timeout') || l.includes('deadline')) return t('play.errSpeakerTimeout');
  if (l.includes('refused')) return t('play.errSpeakerRefused');
  if (l.includes('402') || l.includes('no uri')) return t('play.errNotPlayable');
  if (l.includes('500')) return t('play.errServer500');
  if (l.includes('konnte nicht') || l.includes('could not')) {
    // Backend returns a localised 'detail' string on UPnP failures.
    return t('play.errUnreachable');
  }
  return t('play.errGeneric');
}
