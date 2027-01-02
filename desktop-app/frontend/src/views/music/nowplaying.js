// views/music/nowplaying.js: the transport actions, the DLNA queue controls, the
// now-playing bar, the balance line and the track progress bar.

import { GetQueue, Next, Pause, Prev, readBoxBalance, Resume, SeekTrack, SpotifyPlayMode, Stop, TrackPosition } from '../../api.js';
import { buttonRepeatMode, mergePlayModeAnswer, playModeUnsupported, spotifyPlayModesShown } from '../../spotifyplaymode.js';
import { loneRepeatShown, shownRepeat } from '../../playmodeinuse.js';
import { balanceSourceBox, inStereoPair, stereoPairsOf } from '../../groups.js';
import { t } from '../../i18n/index.js';
import { keyCapsHTML, keyWords, nowKeySlot, nowKeyTitle } from '../../presetrows.js';
import { localIsAuxSocket } from '../../sourceinputs.js';
import { spotifySongText } from '../../spotifynowplaying.js';
import { boxSongParts } from '../../boxsong.js';
import { nativeServiceLabel } from '../../nativeservice.js';
import { refusalFor, refusalHTML } from '../../spotifyrefused.js';
import { installRefusalSupport } from '../../spotifyrefusedsupport.js';
import { state } from '../../state.js';
import { isPlaying } from '../../boxes.js';
import { nowLine, playingLibraryURLs, queueNowItem } from '../../librarynow.js';
import { formatClock } from '../../format.js';
import { reportHook } from '../../shell2/state.js';
import { repeatLabelKey } from '../../shell2/library.js';
import { nowStateGlyph, nowStateLabel, stateLineHTML } from '../../stoppedstate.js';
import { PAUSE_ICON, PLAY_ICON, REPEAT_ICON, REPEAT_ONE_ICON } from '../../glyphs.js';
import { setClassIfChanged, setHTMLIfChanged, setTextIfChanged } from '../../domwrite.js';
import { applyTrackScroll, marqueeMayRun } from '../../marquee.js';
import { playButtonOffersPlay } from '../../playbutton.js';
import { linkNowCover, nowCoverCandidates, paintNowCover } from '../../nowcover.js';
import { spotifyContextURL, spotifyCoverLink } from '../../spotifylinks.js';
import { queueEndLabelKey } from '../../queueend.js';
import { titleSwapOffered } from '../../titleswap.js';
import {
  applyPositionReading,
  beginSeek,
  canSeek,
  failSeek,
  hasClock,
  resetProgress,
  seekKeyTargetSec,
  seekTargetSec,
  shownSec,
  stopClock,
} from '../../trackprogress.js';
import {
  $,
  balanceLabel,
  escapeHtml,
  libraryTrackMeta,
  agentLoneFile,
  presetRevChanged,
  proxiedRadioPlaying,
  queueReplyMerge,
  queueSlotCard,
  queueTrackMeta,
  showError,
  spotifyURIFromContainer,
} from '../../utils.js';
import { deps } from './deps.js';
import { keyFreeHead } from './keynote.js';
import { decodeProxyUrl, refreshPresetsIfChanged } from './presets.js';
import { renderPresets } from './presettiles.js';
import { powerOnFromPlay, sourceListCache } from './sources.js';
import { mstate } from './state.js';
import { refreshStatus } from './status.js';
import { paintPlayerThumb } from '../../savedsongs/thumb.js';

export async function action(kind) {
  if (!state.currentBox) return;
  // Play on a speaker in standby or with nothing loaded (#1920): the power
  // button's "on", which wakes it and resumes the last item. A refusal reads
  // like any Play the speaker did not take.
  if (kind === 'wake') {
    await powerOnFromPlay($('pauseBtn'), (e, box) => transportFailed('resume', e, box));
    return;
  }
  const fn = kind === 'pause' ? Pause
    : kind === 'resume' ? Resume
      : kind === 'next' ? Next
        : kind === 'prev' ? Prev
          : Stop;
  const box = state.currentBox;
  try { await fn(box.host, box.port); } catch (e) { transportFailed(kind === 'pause' || kind === 'resume' || kind === 'next' || kind === 'prev' ? kind : 'stop', e, box); }
  // A skip inside a folder: the agent answers once it has handed the speaker
  // the new track, so its queue names that track now, seconds before the
  // speaker's own now-playing does (#1874).
  if (kind === 'next' || kind === 'prev') refreshQueue();
  // Skip lands on a new track fast; poll a touch sooner so the title updates.
  setTimeout(refreshStatus, (kind === 'next' || kind === 'prev') ? 600 : 1000);
}

// queueAction runs a queue binding for the current box, then refreshes the
// status (which pulls a fresh GetQueue) so the transport controls reflect the
// new position / toggle state promptly.
export async function queueAction(fn) {
  if (!state.currentBox) return;
  const box = state.currentBox;
  try { await fn(box.host, box.port); } catch (e) { transportFailed('queue', e, box); }
  // The agent answers a skip once the speaker has the new track, so the queue
  // read right now names it, and the line follows at once instead of with the
  // speaker's own now-playing, which lags by seconds (#1874).
  refreshQueue();
  setTimeout(refreshStatus, 600);
}

// transportFailed is a transport or queue press the speaker refused. The UI
// 2.0 preview says it in the player, naming the speaker (the report hook
// mount.js sets); without the hook, the error dialog as always.
function transportFailed(kind, e, box) {
  const report = reportHook('transport');
  if (report) report({ kind, error: e, box });
  else showError(e);
}

// queueKeyFields joins the queue fields that pick the lit key besides the card,
// so refreshQueue can tell when they changed.
function queueKeyFields(q) {
  return q ? [q.slot, q.card_slot, q.slot_checked].join('|') : '';
}

// refreshQueue pulls the box's current queue state and folds it into state.queue,
// then repaints the transport controls. Called from the status poll so it shares
// the existing cadence. Best-effort: a failed read just leaves the controls as is.
export async function refreshQueue() {
  const box = state.currentBox;
  if (!box) { state.queue = null; renderQueueControls(); return; }
  try {
    const q = await GetQueue(box.host, box.port);
    if (state.currentBox !== box) return; // box switched mid-fetch
    const before = queueSlotCard(state.queue);
    const beforeKeys = queueKeyFields(state.queue);
    // A reply that does not name the key just clicked yet (sent before the
    // agent started the queue) must not wipe the optimistic card (#978).
    const pending = Date.now() < (state.optimisticUntil || 0) ? state.optimisticQueueSlot : null;
    state.queue = queueReplyMerge(state.queue, q, pending);
    // A library-album key lights up from the queue card, which arrives here and
    // not with the status poll: repaint the keys when it changes, or the
    // highlight waited for an unrelated status change (#1190). Same for the
    // key a playing folder was just saved on (#1217), and for the agent's
    // checked card key: when a key was given another folder only card_slot
    // changes, card and slot stay as they were (#1525).
    const keysChanged = queueKeyFields(state.queue) !== beforeKeys;
    if ((queueSlotCard(state.queue) !== before || keysChanged) && state.presets.length > 0) renderPresets();
    // The agent's preset store was written (a save on this app, the phone, or
    // a hold on the speaker's own key): re-read the presets now instead of on
    // the slow recheck timer, which kept a held key unshown for up to 15 s
    // (#1217). The revision rides this reply, so it costs no request of its own.
    const rev = q ? q.preset_rev : undefined;
    if (presetRevChanged(state.presetRev, rev)) {
      mstate._lastPresetCheck = 0;
      refreshPresetsIfChanged();
    }
    if (typeof rev === 'number') state.presetRev = rev;
  } catch {
    // leave the last known queue state on screen
  }
  renderQueueControls();
  // The player line names a folder's running track from the queue, so it
  // follows a new reply at once (#1874). Cheap: it rewrites the DOM only when
  // the line changed.
  renderNowPlayingBar();
}

// spotifyPlayModesOn says whether the queue row's shuffle and repeat buttons
// act on a Spotify playlist right now (#2058, spotifyplaymode.js).
export function spotifyPlayModesOn() {
  const box = state.currentBox;
  const unsupported = !!(box && state.spotifyPlayModeUnsupported && state.spotifyPlayModeUnsupported[box.host]);
  return spotifyPlayModesShown({
    location: state.nowLocation,
    boxSpotify: !!state.nowBoxSpotify,
    playModes: state.spotifyPlayModes,
    unsupported,
    queueActive: !!(state.queue && state.queue.active),
  });
}

// spotifyPlayModeAction is a press of the shuffle ('shuffle') or repeat
// ('repeat') button while a Spotify playlist plays: the speaker's agent takes
// the step (the remote key's own) and answers the new state, which the
// buttons show at once. A speaker whose agent cannot do it loses the buttons.
export async function spotifyPlayModeAction(kind) {
  const box = state.currentBox;
  if (!box) return;
  // A now-playing reply asked for before this press describes the state
  // before it (status.js).
  state.spotifyPlayModePressAt = Date.now();
  try {
    const out = await SpotifyPlayMode(box.host, box.port, kind);
    if (state.currentBox !== box) return;
    state.spotifyPlayModes = mergePlayModeAnswer(state.spotifyPlayModes, out);
  } catch (e) {
    if (state.currentBox !== box) return;
    if (playModeUnsupported(e)) {
      state.spotifyPlayModeUnsupported = { ...(state.spotifyPlayModeUnsupported || {}), [box.host]: true };
    } else {
      transportFailed('queue', e, box);
    }
  }
  renderQueueControls();
}

// loneRepeatOn says whether the queue row offers repeat for a single library
// track that plays on its own (#2376, playmodeinuse.js).
export function loneRepeatOn() {
  const q = state.queue;
  if (!q || q.active) return false;
  const loc = state.nowLocation || '';
  return loneRepeatShown(q, loc, decodeProxyUrl(loc));
}

// renderQueueControls shows/hides the queue transport controls and reflects the
// shuffle/repeat/position state. Purely DOM-driven from state.queue, and from
// state.spotifyPlayModes while a Spotify playlist plays: then only the shuffle
// and repeat buttons show (Spotify skips with the track buttons beside Play).
// A single library track gets the repeat button alone, with off and
// Repeat-one: its agent plays it again at its end (#2376).
export function renderQueueControls() {
  const wrap = $('queueControls');
  if (!wrap) return;
  const q = state.queue;
  const active = !!(q && q.active);
  const spotify = !active && spotifyPlayModesOn();
  const lone = !active && !spotify && loneRepeatOn();
  wrap.classList.toggle('hidden', !active && !spotify && !lone);
  for (const id of ['queuePrevBtn', 'queueNextBtn', 'queuePos']) {
    const el = $(id);
    if (el) el.classList.toggle('hidden', spotify || lone);
  }
  const shuffleBtn = $('queueShuffleBtn');
  if (shuffleBtn) shuffleBtn.classList.toggle('hidden', lone);
  if (!active && !spotify && !lone) return;
  const pm = spotify ? state.spotifyPlayModes : null;
  if (shuffleBtn && !lone) shuffleBtn.classList.toggle('active', spotify ? !!pm.shuffle : !!q.shuffle);
  const repeatBtn = $('queueRepeatBtn');
  if (repeatBtn) {
    const mode = spotify ? buttonRepeatMode(pm.repeat) : shownRepeat(q.repeat, lone);
    repeatBtn.classList.toggle('active', mode !== 'off');
    // "Repeat one" has a 1 beside the loop, and the button's name says the mode.
    // Written only on a change: this runs on every status poll, and an icon
    // swapped between mouse down and mouse up loses the press.
    setHTMLIfChanged(repeatBtn, mode === 'one' ? REPEAT_ONE_ICON : REPEAT_ICON);
    repeatBtn.title = t(repeatLabelKey(mode));
    repeatBtn.setAttribute('aria-label', repeatBtn.title);
  }
  const pos = $('queuePos');
  if (pos && !spotify) {
    const items = q.items || [];
    const n = (typeof q.pos === 'number' && q.pos >= 0) ? q.pos + 1 : 0;
    // Only the position. The running song's artist and album (#1033) used to
    // follow here too, but since #1874 the now-playing line above carries
    // them, so the same names stood twice in the player (#1922).
    pos.textContent = (n > 0 && items.length > 0) ? t('queue.trackOf', { n, total: items.length }) : '';
  }
}

// resetNowPlaying drops the cached now-playing line so switching speakers (in
// particular tapping a different box / a group member) starts from a neutral
// placeholder instead of showing the previously selected box's track until the
// next status poll lands. Without this the marquee kept the previous speaker's
// station + track for 5-10 s after a switch, and in a group it stuck on the
// member's pre-group selection (#207).
export function resetNowPlaying() {
  state.nowLocation = '';
  state.nowName = '';
  state.nowTitle = '';
  state.nowSource = '';
  state.nowSourceAccount = '';
  state.nowPlayState = '';
  state.nowIcon = '';
  state.nowBitrate = 0;
  state.spotifyNow = null;
  state.spotifyRecall = null;
  state.spotifyPlayModes = null;
  state.nowBoxSong = null;
  state.nowBoxSpotify = null;
  state.nowServiceArt = [];
  state.spotifyNowGen = (state.spotifyNowGen || 0) + 1;
  state.optimisticUntil = 0;
  state.lastStatusHTML = '';
  // The queue belongs to the speaker it was read from. refreshQueue keeps the
  // last reply when a read fails, and a speaker without the agent's queue
  // fails every read, so without this the previous speaker's folder stayed
  // the one that "plays" here for good: on the line, and as the folder the
  // UI 2.0 player's "Show in Library" opened.
  state.queue = null;
  // So does the reading: the next speaker may play the same song, and would
  // carry on from this one's time (#1587).
  stopClock(trackPos);
  trackPos.key = '';
  renderQueueControls();
}

// renderNowPlayingBar paints the now-playing status line purely from cached
// state (no network), so it can be called both from the status poll and from
// the live-title poller the moment a track arrives, instead of the track only
// appearing on the next poll. Since 2026-08-23 this bar is the only place the
// running title is shown. Guarded on the rendered HTML so it does not restart
// the marquee animation when nothing changed.
// spotifyContextLabelKey names what is playing by what the URI says it is. The
// line used to say "Playlist" for everything, so an album played from the Spotify
// app was announced as a playlist (#709). Anything unrecognised keeps the old
// word rather than inventing one.
function spotifyContextLabelKey(uri) {
  const kind = String(uri || '').split(':')[1] || '';
  if (kind === 'album') return 'status.albumLabel';
  if (kind === 'artist') return 'status.artistLabel';
  if (kind === 'show' || kind === 'episode') return 'status.podcastLabel';
  return 'status.playlistLabel';
}

// isUnreachable says whether the speaker you control is listed as offline. What
// it played last is not what plays then: no song, state word, key or clock.
// Until it is listed so, the last known line stays: a dropout of a minute looks
// just the same (#165, #1587). Only the song's clock stands still after two
// unanswered polls (trackprogress.js holdClock).
function isUnreachable() {
  return !!(state.currentBox && state.currentBox.offline);
}

// offlineHost is the chosen speaker while it is listed as offline, '' while it
// is not. offlineRound counts how often one was newly listed so. followedHost is
// the speaker chosen when followReach last ran.
let offlineHost = '';
let offlineRound = 0;
let followedHost = '';

// followReach runs with every new speaker list. A speaker that went offline
// loses what it played; one that is back is asked at once, so its display
// returns by itself and starts from what it says now. One newly listed as
// offline is asked once too: the list may be older than the speaker's return,
// and would blank it until the next poll. Another speaker chosen instead is
// asked by whoever chose it (selectBox).
export function followReach() {
  const chosen = state.currentBox ? state.currentBox.host : '';
  const same = chosen === followedHost;
  followedHost = chosen;
  const host = isUnreachable() ? chosen : '';
  if (host === offlineHost) return;
  offlineHost = host;
  if (host) {
    offlineRound++;
    renderNowPlayingBar();
    // The reading goes too: the same key pressed later is the same track by
    // name, and would carry on from the old time.
    resetTrackProgress('');
  }
  if (same && chosen) refreshStatus();
}

// statusAsk is taken when the chosen speaker is asked for its status, and
// takeStatusAnswer says whether the answer may be shown. One from the speaker
// chosen before says nothing about this one. While the speaker is
// listed as offline, an answer to a question from before that listing is about
// the past and is dropped. An answer to a later question is the proof that the
// speaker is back: the list says so only at its next look (once a minute, and
// not at all during an update), so its record is corrected here.
export function statusAsk() {
  return { host: state.currentBox.host, round: offlineRound };
}
export function takeStatusAnswer(ask) {
  const host = state.currentBox ? state.currentBox.host : '';
  if (ask.host !== host) return false;
  if (!isUnreachable()) return true;
  if (ask.round !== offlineRound) return false;
  for (const b of [state.currentBox, ...(state.boxes || [])]) {
    if (b && b.host === host) Object.assign(b, { offline: false, unreachable: false, offlineSinceSec: 0 });
  }
  offlineHost = '';
  deps.renderBoxSelect();
  return true;
}

// lastMarqueePlays is whether the speaker played when the marquee last ran
// over the line (marqueeMayRun).
let lastMarqueePlays;

export function renderNowPlayingBar() {
  const bar = $('statusBar');
  if (!bar) return;
  // Offline, what it played last is dropped. A press on it shows as on any
  // other speaker while it is under way; one that came to nothing leaves no
  // name behind.
  if (isUnreachable() && Date.now() >= (state.optimisticUntil || 0) && (state.nowPlayState || state.nowSource || state.nowName)) {
    resetNowPlaying();
    if (state.presets.length > 0) renderPresets(); // no key is lit any more
  }
  const ps = state.nowPlayState || '';
  const src = state.nowSource || '';
  const loc = state.nowLocation || '';
  const name = state.nowName || '';
  // Transport button doubles as Play/Pause: when the box is paused it offers
  // Play (resume from the paused position, like the Bose remote), otherwise
  // Pause (#202). In standby or with nothing loaded it offers Play as well,
  // and the press wakes the speaker with what it played last (#1920).
  const ppBtn = $('pauseBtn');
  // Only on a change: the same words every poll would rebuild the button
  // (domwrite.js, #2227).
  setHTMLIfChanged(ppBtn, playButtonOffersPlay(ps, src, isUnreachable())
    ? PLAY_ICON + ' ' + escapeHtml(t('controls.play'))
    : PAUSE_ICON + ' ' + escapeHtml(t('controls.pause')));
  // Track skip/previous: for a Spotify playlist, and for Bluetooth, AirPlay or
  // the speaker's own Spotify entry from a phone, where the agent sends the speaker the remote's Next/Prev key
  // (#1903). The DLNA folder queue has its own prev/next in #queueControls. The
  // buttons flank Play/Pause and hide for radio and single sources, which have
  // nothing to skip.
  const canSkip = /\/spotify\/stream/.test(loc) || /^(BLUETOOTH|AIRPLAY|SPOTIFY)$/i.test(src);
  const nextBtn = $('trackNextBtn');
  const prevBtn = $('trackPrevBtn');
  if (nextBtn) nextBtn.classList.toggle('hidden', !canSkip);
  if (prevBtn) prevBtn.classList.toggle('hidden', !canSkip);
  let displayName = name;
  // The app's own play that the speaker has not confirmed yet: the queue reply
  // on hand may still be the folder it replaced.
  const optimistic = Date.now() < (state.optimisticUntil || 0);
  const queueItem = queueNowItem(state.queue, { location: loc, optimistic });
  // Either Spotify: the one STR serves through its own proxy, or the one the
  // speaker serves itself after a phone picked it in Connect. Same line, two
  // sources for the song.
  // STR's own Spotify is drawn from ONE snapshot of one /spotify/info reply, so
  // song, artist and context always describe the same thing (#1077).
  const snap = state.spotifyNow;
  const song = state.nowBoxSpotify
    ? spotifySongText(state.nowBoxSpotify)
    : (/\/spotify\/stream/.test(loc) ? spotifySongText(snap) : '');
  // The playlist or album in the line, and the cover, open their Spotify page
  // (spotifylinks.js). On the speaker's own Spotify entry its location names
  // what plays; the engine's snapshot says nothing about that session.
  let songLineHTML = '';
  let coverLink = null;
  if (song) {
    const own = state.nowBoxSpotify ? spotifyURIFromContainer(loc) : '';
    const about = own ? { context: own } : (state.nowBoxSpotify ? {} : (snap || {}));
    const label = t(spotifyContextLabelKey(own || (snap ? snap.context : '') || spotifyURIFromContainer(loc)));
    // "Spotify" is what the speaker says while it knows no playlist name. It
    // is not one, so the song stands alone then (#1077).
    const list = name === 'Spotify' ? '' : name;
    displayName = list ? `${label}: "${list}" · ${song}` : song;
    const url = list ? spotifyContextURL(about.context, about.albumUri) : '';
    if (url) {
      songLineHTML = `${escapeHtml(label)}: <a href="#" class="now-link" data-url="${escapeHtml(url)}" title="${escapeHtml(t('status.openInSpotify'))}">"${escapeHtml(list)}"</a> · ${escapeHtml(song)}`;
    }
    coverLink = spotifyCoverLink(about);
  } else if (state.nowBoxSong && !optimistic) {
    // The speaker's own Pandora client names the song in its own answer
    // (discussion #2374, boxsong.js). It leads, with artist and album; the
    // station and the service stand muted behind it, as on the phone page
    // (#3067). Not during the app's own play the speaker has not confirmed
    // yet: the song is the one it replaces.
    const parts = boxSongParts(state.nowBoxSong, name);
    const lead = [parts.track, parts.by].filter(Boolean).join(' · ');
    const from = [parts.station, t('status.viaService', { service: nativeServiceLabel(src) })].filter(Boolean).join(' · ');
    displayName = `${lead} · ${from}`;
    songLineHTML = `${escapeHtml(lead)} · <span class="now-from">${escapeHtml(from)}</span>`;
  } else if (proxiedRadioPlaying(loc) && state.nowTitle) {
    // The same predicate as the title poller above, and it has to be the same
    // one: fixing only the poll would fetch a title that this line then refused
    // to print (#922).
    displayName = name ? `${t('status.stationLabel')}: "${name}" · ${state.nowTitle}` : state.nowTitle;
  } else if (queueItem) {
    // A folder playing as a queue: the track the agent handed the speaker,
    // with its artist and album, as its Library row names them. Not the
    // speaker's own title, which names the previous track for seconds after
    // a skip, and not the bare title with the artist and album only on the
    // queue line, which the UI 2.0 player folds away (#1874).
    displayName = nowLine(queueItem.title || name, queueTrackMeta(state.queue));
  } else {
    // A single library track: its artist and album, as the Library row named
    // them, next to the title the speaker reports, the way the queue line
    // names a folder's running song (#1394). A track this app did not start
    // itself (the phone page did, or the app was restarted) is named by the
    // speaker's agent instead (#1839).
    const libMeta = libraryTrackMeta(state.lastLibraryPlay, loc, decodeProxyUrl(loc))
      || libraryTrackMeta(agentLoneFile(state.queue), loc, decodeProxyUrl(loc));
    if (libMeta) displayName = name ? `${name} · ${libMeta}` : libMeta;
  }
  // The Library marks the row of the track that plays (#1874); it follows
  // this line, which is redrawn on every change of what plays. Its shuffle
  // and repeat buttons take the same lone-track verdict as More (#2376).
  deps.libraryNowPlaying(playingLibraryURLs({
    queue: state.queue,
    location: loc,
    decodedLocation: decodeProxyUrl(loc),
    playState: ps,
    optimistic,
  }), { loneTrack: loneRepeatOn() });
  // The per-station "artist and title are the wrong way round" switch, only
  // while a proxied station plays a two-part title (titleswap.js).
  const swapRow = $('titleSwapRow');
  if (swapRow) {
    const offered = !song && titleSwapOffered(proxiedRadioPlaying(loc), state.nowTitle);
    swapRow.classList.toggle('hidden', !offered);
    const box = $('titleSwapToggle');
    if (box && offered) box.checked = !!state.nowTitleSwapped;
  }
  // Spotify refuses the account on (STR): a short notice under the line for
  // as long as the speaker says so, never as a toast (spotifyrefused.js),
  // with the why, what still plays and the Spotify support step folded
  // under it. Rebuilt only when
  // the words change, so the poll never snaps an opened toggle shut.
  const refusedRow = $('spotifyRefusedRow');
  if (refusedRow) {
    const refusal = refusalFor(state);
    // A key of a free account leads with that, not with the account that is
    // signed in; '' while the note under the keys says it (keynote.js, #1077).
    const head = refusal ? keyFreeHead() : null;
    const refusedHTML = head === null ? refusalHTML(refusal, t)
      : head && refusalHTML({ ...refusal, free: false }, t, { head });
    refusedRow.classList.toggle('hidden', !refusedHTML);
    if (refusedRow.dataset.sig !== refusedHTML) {
      refusedRow.dataset.sig = refusedHTML;
      refusedRow.innerHTML = refusedHTML;
    }
    // The Spotify support buttons in it are wired once, by delegation.
    if (refusedHTML) installRefusalSupport();
  }
  // Match the source case-insensitively: the firmware is not consistent about
  // casing across models, and AirPlay in particular can read as AIRPLAY,
  // AirPlay2, etc. depending on the speaker (#122).
  const srcU = src.toUpperCase();
  const isAirplay = srcU.includes('AIRPLAY');
  // An awake speaker on a selected station in STOP_STATE is "stopped", not a
  // label-less line that read as paused (#1526, stoppedstate.js).
  const label = nowStateLabel(ps, srcU);
  let stateLabel = label.key ? t(label.key) : '';
  let stateClass = label.cls;
  // A folder that ended because its music server stopped answering says so
  // where "stopped" would stand, until anything plays again (#1890).
  const endKey = queueEndLabelKey(state.queue, ps, srcU);
  if (endKey) { stateLabel = t(endKey); stateClass = 'idle'; }
  // LOCAL is what a Cinemate calls the very same analogue input, so it gets
  // the same line rather than falling through to the generic "some source is
  // active" case, which is why a speaker playing through it showed nothing
  // useful at all (#491).
  // `name || generic`, not the generic outright. The box names its own socket
  // in <itemName> and the app had already parsed and stored it one line above,
  // then overwrote it here, so a speaker with two or three inputs showed the
  // same "AUX input" for all of them while the phone remote printed the real
  // name (#274). The generic label stays as the FALLBACK: a CineMate reported
  // no name at all and fell through to "some source is active", which was
  // worse than a generic one (#491).
  // On a Wave, LOCAL is the console's own CD, radio or Aux, not a socket STR
  // can name, so it gets a neutral label instead of "AUX input" (#1322).
  const npBox = state.currentBox;
  const auxGeneric = (srcU === 'LOCAL' && !localIsAuxSocket(npBox ? sourceListCache.get(npBox.host) : null, npBox ? npBox.model : ''))
    ? t('status.ownSource') : t('status.auxInput');
  if (srcU === 'AUX' || srcU === 'LOCAL') { displayName = name || auxGeneric; if (!stateLabel) { stateLabel = t('status.active'); stateClass = 'play'; } }
  else if (srcU === 'BLUETOOTH') { displayName = t('status.bluetooth'); if (!stateLabel) { stateLabel = t('status.active'); stateClass = 'play'; } }
  else if (isAirplay) { displayName = t('status.airplay'); if (!stateLabel) { stateLabel = t('status.active'); stateClass = 'play'; } }
  else if (srcU && srcU !== 'STANDBY' && srcU !== 'INVALID_SOURCE' && ps !== 'STOP_STATE' && !stateLabel && !displayName) {
    // The box has an active source STR does not specifically label (some models
    // report AirPlay/Spotify Connect/other inputs under a different name and
    // without a playStatus). Reflect it as active rather than letting it fall
    // through to a misleading "ready" while audio is actually playing. An
    // explicit STOP_STATE is excluded so a stopped box still reads as idle.
    stateLabel = t('status.active');
    stateClass = 'play';
  }
  const isStreamSrc = (ps === 'PLAY_STATE' || ps === 'BUFFERING_STATE' || ps === 'PAUSE_STATE') && srcU !== 'AUX' && srcU !== 'BLUETOOTH' && !isAirplay;
  // The bitrate readout only means something for a measured live stream: radio
  // through the proxy (/stream/...) or Spotify. A direct library file is played
  // straight to the box and STR never measures its rate, so it must not show a
  // number (a leftover radio value) or a misleading "- kbit/s" (#310). Until
  // the rate is measured the bar shows nothing rather than a unit with no
  // number in front of it (#1077, Issue 17).
  const measuredStream = /\/stream\//.test(state.nowLocation || '') || /\/spotify\/stream/.test(state.nowLocation || '');
  // Its tooltip says what the number is, for someone who never met "kbit/s".
  const brLabel = (isStreamSrc && measuredStream && state.nowBitrate > 0)
    ? ` <small class="now-bitrate" title="${escapeHtml(t('status.bitrateTitle'))}">${state.nowBitrate} kbit/s</small>`
    : '';
  bar.className = 'status-bar status-' + stateClass;
  paintNowCover($('nowCover'), nowCoverCandidates({ source: srcU, playState: ps, icon: state.nowIcon, service: optimistic ? [] : state.nowServiceArt, cover: song && !state.nowBoxSpotify && snap ? snap.cover : '' }));
  linkNowCover($('nowCover'), coverLink ? coverLink.url : '', coverLink ? t(coverLink.labelKey) : '');
  // Glyph reflects the actual transport state so play vs pause is not conveyed
  // by colour alone (accessibility): play arrow normally, pause bars when
  // paused, a stop square when stopped (#1526).
  const stateGlyph = nowStateGlyph(ps, srcU);
  // The key that is playing, as the caps the grid shows it with (#1110), in
  // words for a screen reader. Only an STR key: activePresetSlot is set for a key
  // of the store, never for a station started from a list or the box's own.
  const keySlot = nowKeySlot(state.activePresetSlot);
  // Its tooltip says which press on the remote that is ("key 1, pressed twice").
  const keyTag = keySlot
    ? ` <small class="now-key" title="${escapeHtml(nowKeyTitle(keySlot, t))}">${keyCapsHTML(keySlot)}<span class="visually-hidden">${escapeHtml(keyWords(keySlot, t))}</span></small>`
    : '';
  // "playing", "active", "paused" and "stopped" only repeat the glyph, so UI 2.0
  // may leave them out where they do not fit (.is-spare, shell2/bitratefit.js).
  // Any other word ("Music server not responding") is news; "stream starting"
  // is too, but for seconds only (.is-brief).
  const halted = !endKey && (ps === 'PAUSE_STATE' || ps === 'STOP_STATE');
  const wordAttrs = stateClass === 'play' ? 'class="now-state is-spare"'
    : `class="now-state${halted ? ' is-spare' : stateClass === 'buf' ? ' is-brief' : ''}" title="${escapeHtml(stateLabel)}"`;
  let statusHTML;
  if (displayName) {
    // displayName sits in a .track-inner so a too-long "Station: ... · track"
    // marquees inside .now. This bar is the full window wide, which is why it
    // is the one place that carries the running title (report 2026-08-23).
    statusHTML = `<span class="now" title="${escapeHtml(displayName)}"><span class="track-inner">${stateGlyph} ${songLineHTML || escapeHtml(displayName)}</span></span>${stateLabel ? ` <small ${wordAttrs}>${escapeHtml(stateLabel)}</small>` : ''}${keyTag}${brLabel}`;
  } else if (stateLabel) {
    statusHTML = stateLineHTML(stateLabel, endKey || label.key);
  } else if (state.currentBox && state.currentBox.offline) {
    // Not "stopped". A failed poll deliberately keeps the last known
    // now-playing rather than blanking the bar, and with nothing playing
    // that fell through to the stopped text (then "ready"), so a speaker that had gone off the
    // network was reported as an idle speaker waiting for input, for as long
    // as the app stayed open. The tile greys out but the status line said the
    // opposite (#165). Discovery already knows; this just stops contradicting it.
    statusHTML = `<span class="muted">${escapeHtml(t('status.unreachable'))}</span>`;
  } else {
    // Nothing playing is "stopped", the word the phone page uses too. It was
    // "ready" here and "Idle" there for the same speaker (#1034).
    statusHTML = `<span class="muted">${escapeHtml(t('status.stopped'))}</span>`;
  }
  // Only rewrite the DOM when the line changes, so the marquee animation is not
  // restarted on every poll (it would never get to scroll).
  // Written into .status-main, NOT into the bar itself: the elapsed time and
  // the progress bar are siblings inside the same bar now, and replacing the
  // bar's whole content would delete them on every status poll.
  // The title only scrolls while the speaker plays (marquee.js, #2227). A
  // change of that alone, with the line's words the same, still re-runs the
  // marquee on the line as it stands, so a pause parks it at once.
  const marqueePlays = marqueeMayRun(ps, srcU);
  // The time goes with the line that says so, not a second later on the clock's
  // own tick: the two together are wider than either line (shell2/bitratefit.js).
  if (!isPlaying(state.nowPlayState)) renderTrackProgress();
  const lineChanged = statusHTML !== state.lastStatusHTML;
  if (lineChanged) {
    state.lastStatusHTML = statusHTML;
    const main = $('statusMain');
    if (main) {
      // The next song redraws the line: the keyboard stays on its link.
      const onLink = !!document.activeElement && document.activeElement.matches('#statusMain .now-link');
      main.innerHTML = statusHTML;
      const link = onLink ? main.querySelector('.now-link') : null;
      if (link) link.focus();
    }
  }
  if (lineChanged || marqueePlays !== lastMarqueePlays) {
    lastMarqueePlays = marqueePlays;
    requestAnimationFrame(() => applyTrackScroll('.status-bar .now', marqueePlays));
  }
  // The 👍 next to the transport keeps the radio or library song that plays
  // (#2686), pressed when it is in the saved songs already.
  paintPlayerThumb();
  // The UI 2.0 player's "Show in Radio / Library / Spotify" button follows
  // what plays, from the same state this line was drawn from
  // (shell2/gotosource.js). The classic layout sets no hook.
  const goSource = reportHook('nowPlaying');
  if (goSource) {
    goSource({
      source: src,
      location: loc,
      decodedLocation: decodeProxyUrl(loc),
      queue: state.queue,
      lastLibraryPlay: state.lastLibraryPlay,
      optimistic,
    });
  }
}

// Stereo balance, read-only.
//
// Balance exists only while two speakers are paired, and only the MASTER of the
// pair reports it; ask the other one and it says it has none. The picker lists
// the two halves of a pair individually and marks neither as the master, so
// asking the selected speaker meant the balance simply vanished for whoever
// picked the other half, and the feature looked absent (reported 2026-08-06).
// balanceSourceBox therefore routes the question to the pair's master whichever
// half is selected. Range and centre come from the speaker (-7..+7, 0 centred
// on a SoundTouch 10) rather than from a constant, because a widely-copied
// community value of -50..+50 does not match what the firmware actually says.
//
// Shown, not settable yet. Every write ATTEMPT OVER HTTP hung and left the
// speaker's balance endpoint unresponsive until it was woken again. The
// WebSocket bus is reported to accept it (#70) and has never been tried,
// because STR's client there cannot send. Displaying it still earns its place, because a pair that was set
// off-centre in the old Bose app otherwise just sounds lopsided for no visible
// reason.
//
// Fetched on demand, never on the status poll: the speaker does not answer this
// while it is in deep standby, it simply hangs.
export async function refreshBalance() {
  const el = $('musicBalance');
  if (!el) return;
  const selected = state.currentBox;
  if (!selected || selected.kind === 'stock') { el.classList.add('hidden'); return; }
  // Resolve the pair that CONTAINS the selected box, not just the first: either
  // half of any pair must show that pair's balance (#70), which was only true
  // for the first pair while stereoPairOf returned it alone.
  const balPair = stereoPairsOf(state.zoneLive || {}).find(p => inStereoPair(selected, p)) || null;
  const box = balanceSourceBox(selected, balPair, state.boxes) || selected;
  if (box.kind === 'stock') { el.classList.add('hidden'); return; }
  const v = await readBoxBalance(box);
  if (v === null) { el.classList.add('hidden'); return; }
  el.textContent = balanceLabel(v);
  el.title = t('controls.balanceTitle');
  el.classList.remove('hidden');
}

// Track progress (#399). The speaker's own AVTransport clock is the source of
// truth, polled on the status cadence; between polls the bar advances locally
// so it moves smoothly instead of stepping every few seconds.
//
// Two rules keep it honest. It never runs backwards on its own: now_playing and
// the transport can disagree for a second around a track change, and a bar that
// jumps back reads as a bug even when the number is momentarily right. And a
// track change resets it hard, because that is the one moment when going back
// to zero is correct.
//
// Nothing shows until the speaker or the Spotify engine gave a reading for the
// track (hasClock), and a source with no position (Bluetooth, AUX, AirPlay, a
// TV input) never gives one. The time used to count up from the moment the
// app saw the track whether anybody had read a clock or not (#2253).
export const trackPos = { sec: 0, dur: 0, at: 0, key: '', resetAt: 0, read: false, polling: false };

export function resetTrackProgress(key) {
  resetProgress(trackPos, key, Date.now());
  renderTrackProgress();
}

// It runs every second for as long as the app is open, so it writes only what
// changed: the time, and the bar's width.
export function renderTrackProgress() {
  const wrap = $('trackProgress');
  if (!wrap) return;
  const playing = isPlaying(state.nowPlayState);
  if (!playing || !hasClock(trackPos)) { setClassIfChanged(wrap, 'hidden', true); return; }
  // Interpolate forward from the last reading while the speaker is playing.
  // While the bar is being dragged it shows where the pointer is instead.
  // Never past the end of a track with a known length (11:12 of 8:19, #1587).
  const shown = seekDragSec >= 0 ? seekDragSec : shownSec(trackPos, state.nowPlayState === 'PLAY_STATE', Date.now());
  setClassIfChanged(wrap, 'hidden', false);
  const elapsed = $('trackElapsed');
  // How wide it gets, for the measure of the line (.is-fitting, shell2.css).
  elapsed.dataset.room = trackPos.dur > 0 ? formatClock(trackPos.dur) : '00:00';
  setTextIfChanged(elapsed, formatClock(shown));
  const bar = $('trackBar');
  const fill = $('trackBarFill');
  if (trackPos.dur > 0) {
    // A track with a known length: show the bar and the total.
    setClassIfChanged(bar, 'hidden', false);
    fill.style.width = Math.min(100, (shown / trackPos.dur) * 100).toFixed(1) + '%';
    setTextIfChanged($('trackTotal'), formatClock(trackPos.dur));
  } else {
    // Radio has no end. Elapsed time only, no bar to fill.
    setClassIfChanged(bar, 'hidden', true);
    setTextIfChanged($('trackTotal'), '');
  }
  paintSeekable(bar, shown);
}

// Jumping inside the track (discussion #1207). The bar is a slider only while
// the speaker says the track is seekable (a music-library file it fetches
// itself); for radio and everything else it stays the plain, inert bar it
// was, with no pointer cursor, no focus stop and no role.
//
// seekDragSec is the second under the pointer while the bar is held, -1
// otherwise.
let seekDragSec = -1;

function paintSeekable(bar, shown) {
  const on = canSeek(trackPos);
  setClassIfChanged(bar, 'seekable', on);
  setClassIfChanged(bar, 'seeking', on && seekDragSec >= 0);
  if (!on) {
    seekDragSec = -1;
    for (const a of ['role', 'tabindex', 'aria-valuemin', 'aria-valuemax', 'aria-valuenow', 'aria-valuetext', 'aria-labelledby']) {
      bar.removeAttribute(a);
    }
    return;
  }
  // Named by the track line beside it, read out as "1:05 / 3:40": no words of
  // its own, so nothing to translate.
  bar.setAttribute('role', 'slider');
  bar.setAttribute('tabindex', '0');
  bar.setAttribute('aria-labelledby', 'statusMain');
  bar.setAttribute('aria-valuemin', '0');
  bar.setAttribute('aria-valuemax', String(trackPos.dur));
  bar.setAttribute('aria-valuenow', String(Math.round(Math.min(shown, trackPos.dur))));
  bar.setAttribute('aria-valuetext', formatClock(shown) + ' / ' + formatClock(trackPos.dur));
}

function barIsRTL(bar) {
  return getComputedStyle(bar).direction === 'rtl';
}

function pointerSec(bar, e) {
  const r = bar.getBoundingClientRect();
  return seekTargetSec(e.clientX, r.left, r.width, trackPos.dur, barIsRTL(bar));
}

// seekTo shows the target at once and asks the speaker; the next readings
// then follow the real position (applyPositionReading). A refusal puts the
// clock back where the track really is.
async function seekTo(sec) {
  const box = state.currentBox;
  if (!box || sec < 0 || !canSeek(trackPos)) return;
  const key = trackPos.key;
  beginSeek(trackPos, sec, Date.now());
  renderTrackProgress();
  try {
    await SeekTrack(box.host, box.port, sec);
  } catch {
    // The speaker did not jump (it was paused meanwhile, the track changed,
    // an older agent): no message, the bar simply goes back to the truth.
    if (state.currentBox === box && trackPos.key === key) failSeek(trackPos);
  }
  if (state.currentBox !== box) return;
  renderTrackProgress();
  pollTrackPosition();
}

// mountTrackSeek wires the bar once. Every handler asks canSeek again, so the
// same listeners are inert for radio.
export function mountTrackSeek() {
  const bar = $('trackBar');
  if (!bar || bar.dataset.seekWired) return;
  bar.dataset.seekWired = '1';
  bar.addEventListener('pointerdown', (e) => {
    if (!canSeek(trackPos) || (e.pointerType === 'mouse' && e.button !== 0)) return;
    e.preventDefault();
    try { bar.setPointerCapture(e.pointerId); } catch { /* not capturable: the click still lands on release */ }
    seekDragSec = pointerSec(bar, e);
    renderTrackProgress();
  });
  bar.addEventListener('pointermove', (e) => {
    if (seekDragSec < 0) return;
    seekDragSec = pointerSec(bar, e);
    renderTrackProgress();
  });
  bar.addEventListener('pointerup', (e) => {
    if (seekDragSec < 0) return;
    const sec = pointerSec(bar, e);
    seekDragSec = -1;
    seekTo(sec);
  });
  bar.addEventListener('pointercancel', () => {
    seekDragSec = -1;
    renderTrackProgress();
  });
  bar.addEventListener('keydown', (e) => {
    if (!canSeek(trackPos)) return;
    const sec = seekKeyTargetSec(trackPos, e.key, barIsRTL(bar), state.nowPlayState === 'PLAY_STATE', Date.now());
    if (sec < 0) return;
    e.preventDefault();
    seekTo(sec);
  });
}

export async function pollTrackPosition() {
  // No view gate here any more. The bar this feeds is on screen in every tab,
  // and refreshStatus decides what a tick is allowed to cost (#845).
  if (trackPos.polling || !state.currentBox) return;
  const playing = isPlaying(state.nowPlayState);
  if (!playing) { stopClock(trackPos); renderTrackProgress(); return; }
  trackPos.polling = true;
  // A reading that lands after the track changed describes the old track.
  // refreshStatus fires this poll before its own status read, so around a
  // track change that is the normal order, not a rare race (#845).
  const keyAtStart = trackPos.key;
  const { host, port } = state.currentBox;
  try {
    // One object, read by field name. It used to be destructured as a pair,
    // which Wails cannot return: a bound method with two results keeps the
    // first and treats the second as an error, so the answer arrived as a
    // plain number and destructuring it threw on every single tick. The catch
    // below swallowed that, so the duration stayed 0, no bar was ever drawn,
    // and the elapsed clock was pure extrapolation rather than a reading.
    const p = await TrackPosition(host, port);
    // Another speaker was chosen meanwhile: it may play the very same track.
    if (!state.currentBox || state.currentBox.host !== host) return;
    // A failed read, a stale one, or a momentary zero length keeps the last
    // reading; see trackprogress.js. Hiding the bar on any of those is what
    // made it blink out for a poll during playback (#845).
    applyPositionReading(trackPos, p, keyAtStart, Date.now());
  } catch {
    // leave the last reading in place
  } finally {
    trackPos.polling = false;
    renderTrackProgress();
  }
}
