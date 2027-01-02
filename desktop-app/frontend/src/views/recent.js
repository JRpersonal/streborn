// views/recent.js — the "Recently played" view (#135).
//
// First view extracted out of the monolithic main.js: a self-contained module
// that pulls everything it needs from the shared modules (state, utils, i18n,
// api, logos). The main.js-local helpers it reuses so its RADIO cards behave
// EXACTLY like the radio search rows (play / save preset / favourite) are
// injected via initRecentView, so this file does not import back into main.js
// (which would create a cycle). New views should follow this pattern so main.js
// stops growing.
//
// Cross-source listening history: read each box's /api/recent ring, merge by
// time, and show each station once, at its newest listening (newest card on
// top, tracks of that newest session newest-first). The box keeps one session
// per station itself; the cross-speaker merge and rendering happen here in the
// app (App-First, keep the box light).

import { state } from '../state.js';
import { strBoxes } from '../boxes.js';
import { $, escapeHtml, escapeAttr, showError, showToast, confirmWarn, getBoxLabel, decodeXmlEntities, beginLibraryNowPlaying, friendlyErrorText } from '../utils.js';
import { t, getLocale } from '../i18n/index.js';
import { keyNum } from '../presetrows.js';
import { RecentPlayed, SaveSpotifyPreset, GetPresets, PlaySlot, PlayURL, BrowserOpenURL, ClearRecent, DeleteRecentCard, Status, ReplayFolderCard, PlayPandoraStation, isMissingBinding } from '../api.js';
import { logoImgTag, spotifyCoverImgTag } from '../logos.js';
import { stereoPairsOf } from '../groups.js';
import { pairDisplayName } from '../stereoNames.js';
import { spotifyAccountLabel } from '../spotifyaccountlabel.js';
import { recentSpotifySlots } from '../spotifynowplaying.js';
import { spotifyWebURL } from '../spotifylinks.js';
import { splitStreamTitle } from '../titleswap.js';
import { shell2Mounted } from '../shell2/mount.js';
import { keyButtonHTML } from '../shell2/keybtn.js';
import { listStateNow, noSpeakersState } from '../shell2/state.js';
import { loadingHTML } from '../shell2/library.js';
import { fadeOk, keyHolds, keySavingVerdict, keyVerdict, startingVerdict, verdictFromPlayState } from '../shell2/feedback.js';
import { claimPlay, onPlayClaim, ownsPlay, playLine, playLinesToDrop, speakerStopped, stoppedPlayLines } from '../shell2/playclaim.js';
import { nowPlayingSig, waitForPlayState } from './library.js';
import { keyNoteForPress, keyNoteText } from '../keyoutcome.js';
import { engineMissingFor, refreshEngineState, refuseKeyWithoutEngine } from '../enginestate.js';
import { groupCardsByDay } from './recentdays.js';
// The preview's look of this view; every rule sits under html.ui2.
import '../shell2/recent.css';
import { libraryFavFields } from '../libraryfav.js';
import { PLAY_ICON, PLUS_ICON, TRASH_ICON } from '../glyphs.js';
import { saved, loadSavedSongs, onSavedSongsChange } from '../savedsongs/store.js';
import { exportLine, isSongSaved, rowSong, savableCardSource, spotifySearchURL } from '../savedsongs/model.js';
import { thumbButtonHTML, setThumbPressed, toggleRowSong } from '../savedsongs/thumb.js';
import { renderSavedSongs } from '../savedsongs/view.js';

// Injected main.js helpers (see initRecentView). showSlotPicker is the shared
// modal; playStation/openPick/toggleFav/isFav are the exact radio-search-row
// actions, reused so the radio cards are pixel- and behaviour-identical.
// openPandoraPick is the Pandora station row's save-to-key action (#1101).
let deps = {
  showSlotPicker: null,
  playStation: null,
  openPick: null,
  toggleFav: null,
  isFav: null,
  openPandoraPick: null,
  // The now-playing bar and the status poll, so a replayed library track
  // replaces the previous station's song on the line at once instead of on
  // the next slow poll (#1394). Both live in views/music; main.js hands them in.
  renderNowPlayingBar() {},
  refreshStatus() {},
  // The quick check for a favourite removed on a phone (#1339), from
  // views/music/favorites.js. Resolves to whether it took a star away.
  pollFavRemovals: null,
};
export function initRecentView(d) {
  deps = { ...deps, ...d };
}

// recentStrBoxes returns the discovered STR speakers (skip unflashed stock ones).
function recentStrBoxes() {
  return strBoxes(state.boxes).filter((b) => b.host);
}

// recentBoxKey is the stable identity used both for the dropdown option values
// and the per-entry _boxKey tag, so a picked speaker matches its history.
function recentBoxKey(b) {
  return b.deviceID || (b.host + ':' + b.port);
}

// recentSelectedBoxes resolves the view scope (#221) to the speakers to read:
// every STR speaker when "All speakers" is chosen, the explicitly picked one
// otherwise, falling back to the app-wide current box (then the first speaker)
// so the view is never empty before the user touches the dropdown.
function recentSelectedBoxes() {
  const all = recentStrBoxes();
  if (state.recentAllBoxes) return all;
  if (state.recentBoxKey) {
    const found = all.find((b) => recentBoxKey(b) === state.recentBoxKey);
    if (found) return [found];
  }
  if (state.currentBox) return [state.currentBox];
  return all.length ? [all[0]] : [];
}

// recentBoxDisplayLabel is the speaker name shown on a played card. When the
// speaker is half of a live firmware stereo pair, the pair's own STR name is
// shown instead of the single box name (#775), so the history reads as one
// speaker exactly like the multi-room view names it. The name is kept app-side
// (stereoNames.js); its first lookup is async, so pairDisplayName repaints the
// list once the name lands. Falls back to the plain box label when the box is
// not paired or the pair has no stored name.
function recentBoxDisplayLabel(b) {
  const dev = String(b.deviceID || '').toUpperCase();
  if (dev) {
    const pair = stereoPairsOf(state.zoneLive || {}).find((p) =>
      (p.members || []).some((m) => String(m.deviceID || '').toUpperCase() === dev));
    if (pair) {
      const nm = pairDisplayName(pair, () => refreshRecentList());
      if (nm) return nm;
    }
  }
  return getBoxLabel(b);
}

// cardStation projects a recent card into the radio-station shape the search-row
// helpers (playStation/openPick/toggleFav/isFav, stationLogoCandidates) expect,
// so a radio card reuses them verbatim. CardKey is the stable favourite identity.
function cardStation(c) {
  // c.art from a real play is the pipe-separated stationLogoChain (the station's
  // own favicon first, then DuckDuckGo derivations). logoImgTag wants a SINGLE
  // favicon, so take the first candidate; passing the whole chain made it fall
  // through to the wrong stream-host favicon. The rest is rederived from hosts.
  const art = (c.art || '').split('|').map((x) => x.trim()).filter(Boolean);
  return {
    stationuuid: c.cardKey,
    name: c.name || '',
    url: c.url || '',
    url_resolved: c.url || '',
    favicon: art[0] || '',
    bitrate: 0,
    homepage: c.homepage || '',
    tags: '',
    country: '',
    countrycode: '',
  };
}

// groupRecentCards turns a newest-first, box-tagged entry list into source
// cards, ONE card per station (cardKey), placed at its newest listening
// (a user wish, 2026-10-19). The agent already keeps a station once per
// speaker; this does the same across speakers for the "All speakers" view, and
// for a speaker whose agent still keeps the older history.
//
// The card belongs to the speaker that played the station last: play, the
// speaker label and the tracks come from that speaker's newest session. Every
// other speaker that has the station is listed in members, so a delete removes
// it from all of them and the card does not reappear from another speaker.
// A session is a run of the same cardKey in ONE speaker's own sequence;
// another speaker's rows interleaved by time do not split it. Tracks stay
// newest-first; an empty-track placeholder row yields a card with no tracks.
// Self-contained (no imports): the tests evaluate it on its own.
export function groupRecentCards(entries) {
  const cards = [];
  const byKey = new Map();
  const boxCur = new Map(); // boxKey -> cardKey of that box's previous (newer) row
  const left = new Set();   // "boxKey\n cardKey" whose newest session is over
  for (const e of entries) {
    if (!e || !e.cardKey) continue;
    const prev = boxCur.get(e._boxKey);
    if (prev !== undefined && prev !== e.cardKey) left.add(e._boxKey + '\n' + prev);
    boxCur.set(e._boxKey, e.cardKey);
    // An older session of a station this speaker played again later: the
    // newer session already stands for it.
    if (left.has(e._boxKey + '\n' + e.cardKey)) continue;

    const card = byKey.get(e.cardKey);
    if (card && card.boxKey === e._boxKey) {
      if (!card.homepage && e.homepage) card.homepage = e.homepage;
      if (!card.durationSec && e.durationSec > 0) card.durationSec = e.durationSec;
      if (!card.artist && e.artist) card.artist = e.artist;
      if (!card.album && e.album) card.album = e.album;
      // Dedup repeated titles within a session. Many stations flip the ICY title
      // between the song and talk/promo/contact lines (SWR3: "TALK mit ...",
      // "Kontakt zu SWR3: ..."), which otherwise fills the card with the same few
      // strings. Keep the newest occurrence of each distinct title only (entries
      // arrive newest-first), so each line shows once.
      if (e.track && !card._seen.has(e.track)) {
        card._seen.add(e.track);
        card.tracks.push({ track: e.track, ts: e.ts });
      }
      continue;
    }
    if (card) {
      // Same station on another speaker, heard earlier: remember the speaker
      // (its newest row identifies the card there for a delete), no tracks.
      if (!card.members.some((m) => m.boxKey === e._boxKey)) {
        card.members.push({ box: e._box, boxKey: e._boxKey, boxName: e._boxName, ts: e.ts });
      }
      continue;
    }
    const seen = new Set();
    if (e.track) seen.add(e.track);
    // A spotify: card is a Spotify card whatever the row says. An older agent
    // filed a Spotify URI pushed through the play-a-URL path as "radio" and
    // kept that label for the key recalls of the same playlist (#1077); as a
    // radio card it read "Radio" and its Play sent the URI to the speaker as
    // a stream, which the speaker refused.
    const source = /^spotify:/.test(e.cardKey) ? 'spotify' : e.source;
    // Spotify playable when its playlist URI matches a preset slot on its box.
    const playSlot = source === 'spotify' && e._spotifySlots
      ? e._spotifySlots[e.cardKey]
      : undefined;
    const c = {
      boxKey: e._boxKey, box: e._box, boxName: e._boxName,
      source, cardKey: e.cardKey, name: e.cardName,
      art: e.cardArt, url: e.cardURL, mime: e.mime, durationSec: e.durationSec || 0, account: e.account, ts: e.ts,
      // A single library track's artist and album (#1839); '' on every other card.
      artist: e.artist || '', album: e.album || '',
      itemType: e.itemType || '',
      homepage: e.homepage || '', playSlot,
      tracks: e.track ? [{ track: e.track, ts: e.ts }] : [],
      members: [{ box: e._box, boxKey: e._boxKey, boxName: e._boxName, ts: e.ts }],
      _seen: seen,
    };
    byKey.set(e.cardKey, c);
    cards.push(c);
  }
  return cards;
}

// loadRecentCards fetches /api/recent from the selected scope (this box vs all),
// tags each entry with its box, merges newest-first and groups into cards. It
// also fetches each box's presets so a Spotify card whose playlist is saved as a
// preset (= the box holds that account's token) can offer a play button that
// recalls the slot. One presets fetch per box on view-open: app-side, no box poll.
//
// It resolves to { cards, unanswered }: unanswered names the speakers whose
// history read failed, so the UI 2.0 preview can say whose history is missing
// instead of a list that silently lacks it. The current layout ignores it.
export async function loadRecentCards() {
  const boxes = recentSelectedBoxes();
  const unanswered = [];
  const results = await Promise.all(boxes.map(async (b) => {
    const boxKey = recentBoxKey(b);
    // friendlyName first: the backend always fills Name with a "str-<IP>" fallback,
    // so b.name is never empty. This matches the box switcher and the rest of the app.
    // A stereo pair shows its own STR name here instead of the single box (#775).
    const boxName = recentBoxDisplayLabel(b);
    let list = [];
    try { list = await RecentPlayed(b.host, b.port) || []; } catch { list = []; unanswered.push(boxName); }
    // Map Spotify playlist URI -> preset slot on this box. A match means the box
    // can recall (and holds the token), so the card gets a play button. Liked
    // Songs matches only the key of the account it was played under (#2229).
    let spotifySlots = recentSpotifySlots([]);
    try {
      spotifySlots = recentSpotifySlots(await GetPresets(b.host, b.port) || []);
    } catch { /* presets unreachable: no play buttons, save still works */ }
    return list.map((e) => ({ ...e, _box: b, _boxKey: boxKey, _boxName: boxName, _spotifySlots: spotifySlots(e) }));
  }));
  const merged = results.flat().sort((a, b) => (a.ts < b.ts ? 1 : a.ts > b.ts ? -1 : 0));
  return { cards: groupRecentCards(merged), unanswered };
}

function recentSourceLabel(src) {
  if (src === 'spotify') return t('recent.srcSpotify');
  if (src === 'upnp') return t('recent.srcLibrary');
  if (src === 'pandora') return 'Pandora';
  return t('recent.srcRadio');
}

function recentClock(ts) {
  const d = new Date(ts);
  if (isNaN(d.getTime())) return '';
  return d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
}

// cardOwnTime is the time of a card that has no song rows to carry one: a
// single file from the Library or from a key is the card itself, and so is a
// station that never named a song. Those cards showed no time at all while
// every song row did (#1592, 2026-11-04).
export function cardOwnTime(c) {
  if (!c || (c.tracks && c.tracks.length)) return '';
  const clock = recentClock(c.ts);
  return clock ? ` &middot; <span class="rc-card-time">${escapeHtml(clock)}</span>` : '';
}

// formatTrack splits an ICY title into artist + track, shows the artist
// emphasised (lead) and the track in dark grey (sub). The StreamTitle never
// labels which part is which, but the separator is a reliable tell across
// stations: " - " is the Shoutcast de-facto standard "Artist - Title", while
// " / " is "Title / Artist" (e.g. SWR3, verified live: "Don't let me go /
// Kelvin Jones"). We normalise both to artist-first so the lead line is always
// the artist. A dash wins over a slash, since a slash is also part of artist
// names ("Axwell / Ingrosso - More Than You Know"); see splitStreamTitle. No
// separator: shown as-is on the lead line.
function formatTrack(raw) {
  const { artist, track } = splitStreamTitle(raw);
  if (artist) {
    return `<span class="rc-tr-lead">${escapeHtml(artist)}</span>`
      + `<span class="rc-tr-sub">${escapeHtml(track)}</span>`;
  }
  return `<span class="rc-tr-lead">${escapeHtml((raw || '').trim())}</span>`;
}

// logoImg builds the card logo as an <img> with the same data-fallbacks cascade
// the preset/search tiles use (a global error-listener walks the chain). Spotify
// shows the playlist or album cover the agent stored on the card, with its glyph
// as the immediate image and the fallback, exactly like a Spotify preset key; it
// used to show the bare glyph always, so the only Spotify entry that ever had a
// cover was one mislabelled as radio (#1077). Radio/NAS derive favicons from the
// URL, ending on a monogram so a logo-less station still gets a clean letter
// tile instead of a blank box.
export function logoImg(c) {
  if (c.source === 'spotify') {
    return spotifyCoverImgTag(c.art, 'rc-logo');
  }
  // Radio/NAS reuse the exact search/preset tile path (logoImgTag), so they go
  // through the SAME global, async, non-blocking Go-resolved hydration that
  // validates the favicon and rejects DuckDuckGo's grey "no icon" chevron. The
  // previous raw data-fallbacks cascade could not reject that chevron and showed
  // the wrong favicon derived from the stream CDN host (the SWR3 case).
  // A Recently-played entry is a station the user played, so its homepage
  // may be asked for the icon it declares (logoImgTag).
  const tag = logoImgTag(cardStation(c), 'rc-logo', { allowHomepage: true });
  // UI 2.0: the station's name sits next to its logo, so the logo is
  // decoration and says so (an empty alt), instead of an unnamed image.
  return shell2Mounted() ? tag.replace('<img ', '<img alt="" ') : tag;
}

// cardWebURL returns the card's website, shown as a "website" link like the radio
// search rows. Radio: the station homepage captured at play time. Spotify: the
// open.spotify.com page derived from the playlist/album URI. Empty -> no link.
function cardWebURL(c) {
  if (c.source === 'spotify') return spotifyWebURL(c.cardKey);
  const hp = c.homepage || '';
  return /^https?:\/\//i.test(hp) ? hp : '';
}

// cardIsPlaying reports whether this card is the speaker's current source, so it
// gets the green "playing" highlight. Radio/NAS match the now-playing name or the
// exact stream URL. Spotify matches the live slot from the per-slot stream URL
// (or the remembered slot, so a next/prev that drops the slot still counts)
// against the card's preset slot, since nowName for Spotify is the song, not the
// playlist. Best-effort: a card with no matching preset slot cannot be matched.
//
// state.nowName / nowLocation describe the CURRENT speaker only, so a card from
// any other speaker can never match them: without this guard, viewing speaker
// B's history while speaker A plays a station that also sits in B's history put
// the badge on the wrong card (#710). A non-current speaker's cards simply show
// no badge; polling every box's now-playing just for it is not worth the box
// traffic.
export function cardIsPlaying(c) {
  if (!state.currentBox) return false;
  // A card that stands for several speakers (one card per station) counts for
  // each of them.
  const curKey = recentBoxKey(state.currentBox);
  const keys = (c.members && c.members.length) ? c.members.map((m) => m.boxKey) : [c.boxKey];
  if (!keys.includes(curKey)) return false;
  const loc = state.nowLocation || '';
  if (c.source === 'spotify') {
    if (!/\/spotify\/stream/.test(loc)) return false;
    const m = loc.match(/\/spotify\/stream-(\d+)\.ogg/);
    const liveSlot = m ? parseInt(m[1], 10) : state.nowSpotifySlot;
    return c.playSlot != null && liveSlot != null && c.playSlot === liveSlot;
  }
  // A folder card carries only its first track, so the name/URL match below
  // dropped the mark from the second track on and brought it back when the
  // queue wrapped (#1065). While a queue plays, the speaker names the card it
  // belongs to; match on that. An older agent without the field falls through.
  const q = state.queue;
  // A folder a key started files its rows under recent_card, which names the
  // folder too; card keeps naming the key (#1744). An older agent sends card only.
  if (String(c.cardKey || '').startsWith('queue:') && q && q.active && (q.recent_card || q.card)) {
    return (q.recent_card || q.card) === c.cardKey;
  }
  if (state.nowName && c.name && state.nowName === c.name) return true;
  return !!(c.url && loc && loc === c.url);
}

function recentCardHTML(c, i, nowPlaying) {
  // Pandora is played by the speaker's own client, so its card has play and
  // save-to-key like the Find tab's Pandora rows, but no radio favourite.
  const isRadio = c.source !== 'spotify' && c.source !== 'pandora';
  const webUrl = cardWebURL(c);
  // Always show which box played it (Jens) plus the source, Spotify account and,
  // like the radio search rows, a "website" link.
  // The Spotify account goes through the same shortener as the preset tile.
  // It did not, and that was half a fix: the tile was shortened on 2026-10-01
  // because a full canonical Spotify user id had reached a support mail and was
  // about to reach a public screenshot, and this card was never touched. It
  // then appeared in a public screenshot anyway, on 2026-10-02. One identifier,
  // two places, and only one of them was looked at.
  const accountLabel = c.account ? spotifyAccountLabel(c.account, state.spotifyAccountNames) : '';
  // Every speaker that played this station, the most recent one first.
  const boxNames = [...new Set((c.members && c.members.length ? c.members.map((m) => m.boxName) : [c.boxName]).filter(Boolean))];
  const sub = `<span class="rc-src">${escapeHtml(recentSourceLabel(c.source))}</span>`
    + (accountLabel ? ` &middot; ${escapeHtml(accountLabel)}` : '')
    + (boxNames.length ? ` &middot; <span class="rc-box">${escapeHtml(boxNames.join(', '))}</span>` : '')
    + (webUrl ? ` &middot; <a href="#" class="rc-site" id="recSite${i}" title="${escapeAttr(t('search.openWebsite'))}">${escapeHtml(t('footer.website'))}</a>` : '')
    + cardOwnTime(c);
  // Every song row, radio, library, Spotify or Pandora, gets its search on
  // Spotify and the 👍 that saves it (#2686), pressed when it is in the saved
  // songs already (Jens, 2026-12-21).
  const thumbs = savableCardSource(c.source) && saved.supported !== false;
  const tracks = c.tracks.length
    ? `<div class="rc-tracks">` + c.tracks.map((tr, j) =>
        `<div class="rc-track"><span class="rc-tr-main">${formatTrack(tr.track)}</span>`
        + `<span class="rc-tr-time">${escapeHtml(recentClock(tr.ts))}</span>`
        + (thumbs ? rowSearchHTML(c, i, tr, j) + rowThumbHTML(c, i, tr, j) : '') + `</div>`).join('') + `</div>`
    : '';
  // Buttons identical to the radio search rows: play, save-to-preset, favourite.
  // Spotify is not radio-favouritable, so it gets save plus, when the box holds
  // the token for this playlist (a Spotify preset with the same URI exists), a
  // play button that recalls that slot.
  let actions;
  if (shell2Mounted()) {
    actions = ui2CardActions(c, i, isRadio);
  } else if (isRadio) {
    const fav = deps.isFav ? deps.isFav(cardStation(c)) : false;
    actions = `<button class="btn btn-mini rc-play" id="recPlay${i}" title="${escapeAttr(t('search.playNow'))}" aria-label="${escapeAttr(t('search.playNow'))}">${PLAY_ICON}</button>`
      + `<button class="btn btn-mini rc-pick" id="recPick${i}" title="${escapeAttr(t('search.assignToKey'))}">${PLUS_ICON}</button>`
      + `<button class="btn btn-mini rc-fav${fav ? ' is-fav' : ''}" id="recFav${i}" title="${escapeAttr(fav ? t('search.removeFav') : t('search.addFav'))}">${fav ? '&#9733;' : '&#9734;'}</button>`;
  } else {
    const canPlay = c.source === 'pandora' ? !!c.url : c.playSlot != null;
    actions = (canPlay
      ? `<button class="btn btn-mini rc-play" id="recPlay${i}" title="${escapeAttr(t('search.playNow'))}" aria-label="${escapeAttr(t('search.playNow'))}">${PLAY_ICON}</button>`
      : '')
      + `<button class="btn btn-mini rc-pick" id="recPick${i}" title="${escapeAttr(t('search.assignToKey'))}">${PLUS_ICON}</button>`;
  }
  // Remove-this-card button: drops the card from the box's history.
  if (!shell2Mounted()) actions += `<button class="btn btn-mini rc-del" id="recDel${i}" title="${escapeAttr(t('recent.removeCard'))}" aria-label="${escapeAttr(t('recent.removeCard'))}">${TRASH_ICON}</button>`;
  // nowPlaying is decided by the caller (the newest matching card only, #761),
  // not per-card, so a station in history several times lights up once.
  // "Now playing" badge, reusing the preset tile's own state label so the wording
  // matches the preset card exactly (and is already translated in every bundle).
  const nowBadge = nowPlaying
    ? ` <span class="rc-now-badge">${PLAY_ICON} ${escapeHtml(t('preset.statePlay'))}</span>`
    : '';
  // The preview finds a card by its identity (data-ck), not by its place in the
  // list: a repaint can shift every index while an action is out.
  const ck = shell2Mounted() ? ` data-ck="${escapeAttr(c.cardKey || '')}"` : '';
  return `<div class="recent-card rc-${escapeAttr(c.source)}${nowPlaying ? ' rc-now' : ''}"${ck}>`
    + `<div class="rc-head">${logoImg(c)}`
    + `<div class="rc-meta"><div class="rc-name">${escapeHtml(c.name || recentSourceLabel(c.source))}${nowBadge}</div>`
    + `<div class="rc-sub">${sub}</div></div>`
    + `<div class="rc-actions">${actions}</div></div>${tracks}`
    // UI 2.0: a failed action reports in its own card (rule 3), not in a modal.
    + (shell2Mounted() ? cardErrorLine(c, i) : '')
    + `</div>`;
}

// SEARCH_ICON is the magnifier of a song row's search on Spotify.
const SEARCH_ICON = '<svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true" focusable="false"><circle cx="11" cy="11" r="7"/><line x1="16.5" y1="16.5" x2="21" y2="21"/></svg>';

// rowSearchHTML is a song row's search on Spotify: the song's artist and
// title in Spotify's search, as the Saved songs list offers it.
function rowSearchHTML(c, i, tr, j) {
  const song = rowSong(c, tr.track, splitStreamTitle);
  if (!song.title) return '';
  const label = `${t('savedSongs.searchSpotify')}: ${exportLine(song)}`;
  return `<button type="button" class="ss-thumb rc-spsearch" data-ci="${i}" data-ti="${j}" aria-label="${escapeAttr(label)}" title="${escapeAttr(t('savedSongs.searchSpotify'))}">${SEARCH_ICON}</button>`;
}

// rowThumbHTML is a song row's 👍 (#2686).
function rowThumbHTML(c, i, tr, j) {
  const song = rowSong(c, tr.track, splitStreamTitle);
  if (!song.title) return '';
  return thumbButtonHTML(isSongSaved(saved.songs, song.artist, song.title), ` data-ci="${i}" data-ti="${j}"`, 'rc-thumb');
}

// repaintRowThumbs brings every 👍 in the list up to date after the saved
// songs changed (a save here, on the phone or with the remote's key).
function repaintRowThumbs() {
  const listEl = $('recentList');
  if (!listEl) return;
  listEl.querySelectorAll('button.rc-thumb').forEach((btn) => {
    const c = paintedCards[Number(btn.dataset.ci)];
    const tr = c && c.tracks[Number(btn.dataset.ti)];
    if (!tr) return;
    const song = rowSong(c, tr.track, splitStreamTitle);
    setThumbPressed(btn, isSongSaved(saved.songs, song.artist, song.title));
  });
}

// wireRowThumbs answers a click on a song row's 👍: save it on the speaker
// that played it, or take it back out.
const thumbWired = new WeakSet();
function wireRowThumbs(listEl) {
  if (!listEl || typeof listEl.addEventListener !== 'function' || thumbWired.has(listEl)) return;
  thumbWired.add(listEl);
  listEl.addEventListener('click', (e) => {
    const btn = e.target.closest('button.rc-thumb, button.rc-spsearch');
    if (!btn) return;
    e.preventDefault();
    const c = paintedCards[Number(btn.dataset.ci)];
    const tr = c && c.tracks[Number(btn.dataset.ti)];
    if (!tr) return;
    if (btn.classList.contains('rc-spsearch')) {
      try { BrowserOpenURL(spotifySearchURL(rowSong(c, tr.track, splitStreamTitle))); } catch {}
      return;
    }
    toggleRowSong(btn, rowSong(c, tr.track, splitStreamTitle), c.box || state.currentBox);
  });
}

let thumbsUnsub = null;

// cardPlayBox is the speaker a card's play button acts on: a radio card plays
// through the radio search's path, on the speaker you control; every other
// card replays on the speaker that played it, which holds its Spotify key, its
// Pandora login or its library track.
export function cardPlayBox(c) {
  const isRadio = c.source !== 'spotify' && c.source !== 'pandora' && c.source !== 'upnp';
  return isRadio ? state.currentBox : (c.box || state.currentBox);
}

// cardKeyBox is the speaker whose keys the "put on a key" picker writes:
// Spotify saves on the card's own speaker (saveSpotifyCard), radio and Pandora
// on the speaker you control (openPick, openPandoraPick).
export function cardKeyBox(c) {
  return c.source === 'spotify' ? (c.box || state.currentBox) : state.currentBox;
}

// ui2CardActions draws a card's buttons in the UI 2.0 preview: the same
// actions as the current layout, as 40px icon buttons whose names say the
// station and the speaker they act on (rule 1). The favourite star is
// app-wide, so it names no speaker; the remove button names every speaker
// whose history loses the card.
function ui2CardActions(c, i, isRadio) {
  const name = c.name || recentSourceLabel(c.source);
  const label = (b) => (b ? recentBoxDisplayLabel(b) : '');
  const btn = (cls, id, text, glyph, extra = '') =>
    `<button type="button" class="u-btn u-btn--icon ${cls}" id="${id}" aria-label="${escapeAttr(text)}" title="${escapeAttr(text)}"${extra}>${glyph}</button>`;
  const canPlay = isRadio || (c.source === 'pandora' ? !!c.url : c.playSlot != null);
  let html = '';
  const busy = playsInFlight.has(c.cardKey) ? ' aria-disabled="true" aria-busy="true"' : '';
  if (canPlay) html += btn('rc-play', 'recPlay' + i, t('ui2.recent.playOn', { name, speaker: label(cardPlayBox(c)) }), PLAY_ICON, busy);
  // The same "Save to key" control as Radio and Library (shell2/keybtn.js).
  html += keyButtonHTML({ cls: 'rc-pick', attrs: `id="recPick${i}"`, name, speaker: label(cardKeyBox(c)) });
  if (isRadio) {
    const fav = deps.isFav ? deps.isFav(cardStation(c)) : false;
    html += btn('rc-fav' + (fav ? ' is-fav' : ''), 'recFav' + i, favLabel(name, fav), fav ? '&#9733;' : '&#9734;', ` aria-pressed="${fav}"`);
  }
  const speakers = [...new Set((c.members && c.members.length ? c.members.map((m) => m.boxName) : [c.boxName]).filter(Boolean))];
  html += btn('rc-del', 'recDel' + i, t('ui2.recent.removeFrom', { name, speakers: speakers.join(', ') }), TRASH_ICON);
  return html;
}

// favLabel is the favourite star's name. The current layout keeps its short
// tooltip; the preview names the station, since the star is an icon only.
function favLabel(name, fav) {
  if (!shell2Mounted()) return fav ? t('search.removeFav') : t('search.addFav');
  return t(fav ? 'ui2.recent.favRemove' : 'ui2.recent.favAdd', { name });
}

// cardErrors keeps the last failed action of each card (by cardKey) in the
// preview, so the 30 s repaint does not wipe the message before it was read.
// The card's next action clears it.
const cardErrors = new Map();

// playsInFlight holds the cards (by cardKey) whose play the speaker has not
// answered yet in the preview, so a repainted card keeps its busy button.
const playsInFlight = new Set();

// cardEl finds a card of the preview on screen by its identity.
function cardEl(c) {
  if (typeof document === 'undefined') return null;
  return [...document.querySelectorAll('#recentList .recent-card')].find((el) => el.dataset.ck === (c.cardKey || '')) || null;
}

// cardErrLine is the card's error line as it is on screen now.
function cardErrLine(c) {
  const card = shell2Mounted() ? cardEl(c) : null;
  return card ? card.querySelector('.rc-err') : null;
}

// showCardError reports a failed card action. The preview writes it into the
// card's own error line (rule 3, errors where they happen); the current layout
// keeps its error dialog.
function showCardError(c, err) {
  const line = cardErrLine(c);
  if (!line) { showError(err); return; }
  const msg = friendlyErrorText(String(err && err.message ? err.message : err || t('modal.unknownError')));
  cardStatus.delete(c.cardKey);
  cardErrors.set(c.cardKey, msg);
  line.className = 'rc-err';
  line.textContent = msg;
}

// clearCardError empties the card's error line as its next action starts, and
// makes the line an alert again for that action's answer.
function clearCardError(c) {
  cardErrors.delete(c.cardKey);
  cardStatus.delete(c.cardKey);
  const line = cardErrLine(c);
  if (line) { line.className = 'rc-err'; line.textContent = ''; line.setAttribute('role', 'alert'); }
}

// cardStatus keeps the last verdict of each card's play or key action in the
// preview ({ kind, text }; kind busy, ok, warn or error), so the 30 s repaint
// keeps "Starting on Kitchen..." or "Playing on Kitchen" on the card.
const cardStatus = new Map();

// setCardStatus writes a verdict into the card's line (the error line, with
// a tone): "Starting on Kitchen...", then "Playing on Kitchen" only once the
// speaker reported it, or "Sent to Kitchen. It has not started yet." A
// status, not an alert, unless it is an error. A success leaves on its own
// after a few seconds (feedback.js fadeOk, discussion #1587): the card's
// now-playing badge and the player say what plays; a newer line keeps its own
// time.
function setCardStatus(c, st) {
  cardErrors.delete(c.cardKey);
  // A "Playing on" line remembers when it was set, so a stop seen before it
  // does not take it away (stoppedPlayLines).
  if (st && st.kind === 'ok' && st.playHost && typeof st.okAt !== 'number') st = { ...st, okAt: Date.now() };
  if (st) cardStatus.set(c.cardKey, st); else cardStatus.delete(c.cardKey);
  if (st) fadeOk(st.kind, () => cardStatus.get(c.cardKey) === st, () => setCardStatus(c, null));
  const line = cardErrLine(c);
  if (!line) return;
  line.className = `rc-err${st && st.kind ? ` rc-err--${st.kind}` : ''}`;
  line.setAttribute('role', st && st.kind === 'error' ? 'alert' : 'status');
  line.textContent = (st && st.text) || '';
}

// cardOwner is a card's name in the play claims (shell2/playclaim.js).
const cardOwner = (cardKey) => `recent:${cardKey || ''}`;

// A play on a speaker (from a card here or a station row in Radio) ends the
// play line of every other card about that speaker: only one card says
// "Playing on Kitchen".
onPlayClaim((host, owner) => {
  const keep = String(owner || '').startsWith('recent:') ? owner.slice(7) : null;
  for (const cardKey of playLinesToDrop(cardStatus, host, keep)) setCardStatus({ cardKey }, null);
});

// stoppedSeen is when the current speaker was first seen stopped by a repaint
// of the list, 0 while it plays.
let stoppedSeen = { host: '', at: 0 };

// dropOutdatedPlayLines keeps the "Playing" line on the card the speaker
// plays: when the current speaker plays a card of the list (playing, the
// card cardIsPlaying picked), a confirmed play line about that speaker on
// any other card is dropped.
//
// A speaker that has stood stopped (or in standby) through the grace ends the
// line too: the list repaints every 30 s, so a stop seen on one repaint takes
// the line away on a later one, and a short stop while it switches does not.
function dropOutdatedPlayLines(playing) {
  const host = state.currentBox ? state.currentBox.host : '';
  if (!host) return;
  const now = Date.now();
  if (speakerStopped({ playState: state.nowPlayState, source: state.nowSource })) {
    if (stoppedSeen.host !== host || !stoppedSeen.at) stoppedSeen = { host, at: now };
  } else {
    stoppedSeen = { host, at: 0 };
  }
  if (stoppedSeen.host === host) {
    for (const cardKey of stoppedPlayLines(cardStatus, host, stoppedSeen.at, now)) cardStatus.delete(cardKey);
  }
  if (!playing) return;
  for (const [cardKey, st] of [...cardStatus]) {
    if (cardKey !== playing.cardKey && st && st.kind === 'ok' && st.playHost === host) cardStatus.delete(cardKey);
  }
}

// spotifyPressVerdict is the line of a replayed Spotify card once the wait is
// over: the speaker's own word on the key press when it refused it (note,
// keyNoteForPress: Spotify refuses the account, no login, Spotify not
// reachable), else the play verdict. Without the note, a refused start kept
// "Sent to Kitchen. It has not started yet." on the card until the view was
// left (discussion #2464).
export function spotifyPressVerdict(speaker, verdict, note, tr = t) {
  if (note) {
    const words = keyNoteText(note, tr, { speaker, engineMissing: note.host ? engineMissingFor(note.host) : undefined });
    if (words) return { kind: 'error', text: words.text };
  }
  return verdictFromPlayState(speaker, verdict);
}

// cardStatusReport is the report hook a card hands to a play or key action in
// the preview: report(text, kind) lands in the card's line.
function cardStatusReport(c) {
  return (text, kind = 'ok') => setCardStatus(c, text ? { kind, text } : null);
}

// cardErrorLine is the card's error line. Empty, it is an alert that speaks
// the next failure; repainted with a kept message, it is plain text, so a
// screen reader does not hear the same error again on every refresh.
function cardErrorLine(c, i) {
  const msg = cardErrors.get(c.cardKey) || '';
  const st = msg ? null : cardStatus.get(c.cardKey);
  if (st) return `<div class="rc-err${st.kind ? ` rc-err--${escapeAttr(st.kind)}` : ''}" id="recErr${i}">${escapeHtml(st.text || '')}</div>`;
  return `<div class="rc-err" id="recErr${i}"${msg ? '' : ' role="alert"'}>${escapeHtml(msg)}</div>`;
}

// replayFolderCard starts a folder card as a whole queue again. Returns true when
// it took the play, false when this card is not a folder card or the speaker
// cannot do it yet, in which case the caller replays the single stored track.
//
// The UI 2.0 preview hands in a copy of the card that carries ui2Quiet (no
// toast: the card's own line follows the speaker's answer) and ui2OnError (a
// refusal goes to the card's line, showCardError, not the dialog).
async function replayFolderCard(c, box) {
  if (!box || !String(c.cardKey || '').startsWith('queue:')) return false;
  const art = (c.art || '').split('|')[0].trim();
  try {
    await ReplayFolderCard(box.host, box.port, c.cardKey, c.name || '', art);
    if (!c.ui2Quiet) showToast(t('recent.playing', { name: c.name || '' }));
    return true;
  } catch (err) {
    const msg = String(err && err.message ? err.message : err);
    if (isMissingBinding(err) || msg.includes('folder_replay_unsupported')) return false;
    // A real refusal (server offline, folder gone) is the user's answer. Playing
    // the one stored track instead would hide it and look like the old bug.
    if (typeof c.ui2OnError === 'function') c.ui2OnError(err);
    else showError(err);
    return true;
  }
}

// replayLibraryTrack plays a network-library card's stored file directly, with
// its MIME and its length. The length is what makes the speaker report a total,
// so without it a replayed track showed no progress bar while the same track
// from the Library did (#845). 0 (a card recorded before the length was kept)
// still plays, just without the bar. The artist and album the card or the
// favourite keeps go along for the line next to the title (#1839); one that
// keeps none sends none, and the speaker's agent fills in what it still knows.
async function replayLibraryTrack(c, box, art) {
  const dur = c.durationSec > 0 ? Math.round(c.durationSec) : 0;
  await PlayURL(box.host, box.port, c.url, c.name || '', art, '', c.mime || '', '', '', dur, c.artist || '', c.album || '');
  // The bar describes the selected speaker, so only a replay on that speaker
  // moves the line (a card can belong to another one). Same instant change as
  // a Library click (#1394).
  if (state.currentBox && box.host === state.currentBox.host) {
    beginLibraryNowPlaying(state, { url: c.url, name: c.name || '', art }, Date.now());
    deps.renderNowPlayingBar();
    setTimeout(deps.refreshStatus, 1500);
  }
}

// replayLibraryCard replays a network-library (NAS) card, from Recently played
// or from Favourites (#1605). It must go the DIRECT library way, not the radio
// path: that runs the file through the stream proxy built for endless radio,
// which loops forever on a finite file (#817) and files it under Radio.
// PlayURL with the stored MIME makes the box play it straight instead.
// A FOLDER card is not a track. Its key names the media server and the
// container, so the speaker can rebuild the whole queue; the stored URL is only
// its first track, and playing that clears the queue, which is why a replayed
// folder used to play one song and then stop with the indicator sitting amber
// (#978). Falls back to the single track when the speaker's agent is older
// than the endpoint.
export async function replayLibraryCard(c, box) {
  if (!box) return;
  const art = (c.art || '').split('|')[0].trim();
  if (await replayFolderCard(c, box)) return;
  await replayLibraryTrack(c, box, art);
  if (!c.ui2Quiet) showToast(t('recent.playing', { name: c.name || '' }));
}

// replayPandoraCard starts a Pandora card on the speaker's own Pandora client,
// exactly like the Find tab's Pandora row. The stored item type lets the agent
// rebuild the item when it no longer holds the station list (#1101).
async function replayPandoraCard(c, box) {
  await PlayPandoraStation(box.host, box.port, c.url, c.name || '', c.itemType || '');
}

function wireCard(c, i) {
  const playBtn = document.getElementById('recPlay' + i);
  const pickBtn = document.getElementById('recPick' + i);
  const favBtn = document.getElementById('recFav' + i);
  const siteBtn = document.getElementById('recSite' + i);
  if (siteBtn) {
    siteBtn.onclick = (e) => {
      e.preventDefault();
      const url = cardWebURL(c);
      if (url) { try { BrowserOpenURL(url); } catch {} }
    };
  }
  if (playBtn) {
    playBtn.onclick = async () => {
      // UI 2.0: the button is busy until the speaker answered, so a second
      // click cannot start the same station twice and nothing claims "playing"
      // before the speaker took it (rule 2). The current layout is unchanged.
      // aria-disabled rather than disabled: a disabled button drops the
      // keyboard focus to the page.
      const busy = shell2Mounted();
      if (busy) {
        if (playsInFlight.has(c.cardKey)) return;
        playsInFlight.add(c.cardKey);
        clearCardError(c);
        setPlayBusy(c, playBtn, true);
      }
      // The preview's card line follows the play: "Starting on Kitchen...",
      // then "Playing on Kitchen" only once the speaker reports it (rule 2).
      const box = cardPlayBox(c);
      const speaker = box ? recentBoxDisplayLabel(box) : '';
      const host = box ? box.host : '';
      const what = { url: c.url || '', name: c.name || '' };
      const owner = cardOwner(c.cardKey);
      let took = false;
      if (busy) { setCardStatus(c, playLine(startingVerdict(speaker), host, what)); claimPlay(host, owner); }
      // What the speaker plays before the press: "Playing on X" is said only
      // once it plays this card, not because it plays on (waitForPlayState).
      const before = busy && box ? await nowPlayingSig(box) : '';
      const pressedAt = Date.now();
      try {
        if (c.source === 'spotify') {
          // Token present (matched a preset slot): recall it, same as a preset.
          await refuseKeyWithoutEngine(c.box);
          await PlaySlot(c.box.host, c.box.port, c.playSlot);
          if (!busy) showToast(t('recent.playing', { name: c.name || '' }));
          took = true;
        } else if (c.source === 'pandora') {
          await replayPandoraCard(c, c.box || state.currentBox);
          if (!busy) showToast(t('recent.playing', { name: c.name || '' }));
          took = true;
        } else if (c.source === 'upnp') {
          if (busy) {
            // A copy of the card that keeps quiet and sends a refusal to
            // this card's line (replayFolderCard).
            let refused = false;
            const quiet = { ...c, ui2Quiet: true, ui2OnError: (err) => { refused = true; showCardError(c, err); } };
            await replayLibraryCard(quiet, c.box || state.currentBox);
            took = !refused;
          } else {
            await replayLibraryCard(c, c.box || state.currentBox);
          }
        } else {
          let failed = false;
          const opts = busy ? {
            report: (msg, kind) => {
              // Another card or row took the speaker over meanwhile.
              if (!ownsPlay(host, owner)) return;
              if (kind === 'info') { setCardStatus(c, playLine({ kind: 'busy', text: msg }, host, what)); return; }
              failed = true;
              setCardStatus(c, { kind: 'error', text: t('ui2.radio.playFailed', { speaker, reason: msg }) });
            },
          } : undefined;
          const ok = await deps.playStation(cardStation(c), opts);
          took = !!ok && !failed;
          // A play dropped because another speaker was chosen meanwhile: nothing to say.
          if (busy && !ok && !failed) setCardStatus(c, null);
        }
      } catch (err) { showCardError(c, err); } finally {
        if (busy) { playsInFlight.delete(c.cardKey); setPlayBusy(c, playBtn, false); }
      }
      if (busy && took && box) {
        // A Spotify card plays through its key: the speaker notes it when that
        // press was refused, and the wait stops there (keyNoteForPress).
        let note = null;
        // Read whether the speaker has its engine, so a not-reachable answer
        // can say the engine is missing instead (enginestate.js, #2694).
        if (c.source === 'spotify') refreshEngineState(box);
        const stopOn = c.source === 'spotify'
          ? (xml) => { note = keyNoteForPress(xml, c.playSlot, pressedAt, Date.now()); return !!note; }
          : undefined;
        const verdict = await waitForPlayState(box, Date.now() + 26000, { before, url: c.url || '', name: c.name || '', stopOn });
        // The speaker gave up before its note was read: one more look.
        if (stopOn && !note && verdict !== 'playing' && verdict !== 'gone') {
          try { stopOn(await Status(box.host, box.port)); } catch { /* no answer: the play verdict stands */ }
        }
        // A later play on the same speaker owns its line now: this card says nothing.
        setCardStatus(c, ownsPlay(host, owner) ? playLine(spotifyPressVerdict(speaker, verdict, note && { ...note, host: box.host }), host, what) : null);
      }
    };
  }
  if (pickBtn) {
    pickBtn.onclick = () => {
      if (c.source === 'spotify') return saveSpotifyCard(c);
      if (c.source === 'pandora') {
        if (deps.openPandoraPick) deps.openPandoraPick({ location: c.url, name: c.name || '', type: c.itemType || '' });
        return;
      }
      // radio: identical to the search "+" action; the preview reports the
      // key in the card's line, done only after the speaker's read-back.
      if (shell2Mounted()) { clearCardError(c); deps.openPick(cardStation(c), cardStatusReport(c)); return undefined; }
      deps.openPick(cardStation(c));
      return undefined;
    };
  }
  if (favBtn) {
    favBtn.onclick = () => {
      // A library card keeps its library identity on the favourite, so
      // Favourites plays it the library way too (#1605).
      const nowFav = deps.toggleFav({ ...cardStation(c), ...libraryFavFields(c) });
      favBtn.classList.toggle('is-fav', nowFav);
      favBtn.innerHTML = nowFav ? '&#9733;' : '&#9734;';
      favBtn.title = favLabel(c.name || recentSourceLabel(c.source), nowFav);
      if (shell2Mounted()) { favBtn.setAttribute('aria-label', favBtn.title); favBtn.setAttribute('aria-pressed', String(nowFav)); }
    };
  }
  const delBtn = document.getElementById('recDel' + i);
  if (delBtn) {
    delBtn.onclick = async () => {
      // The preview keeps the button focusable while it works (aria-disabled),
      // so the repaint after the removal can put the keyboard on the card that
      // took its place.
      const ui2 = shell2Mounted();
      if (ui2 && delBtn.getAttribute('aria-disabled') === 'true') return;
      if (ui2) delBtn.setAttribute('aria-disabled', 'true'); else delBtn.disabled = true;
      clearCardError(c);
      try {
        await deleteRecentStation(c, DeleteRecentCard, state.currentBox);
        await refreshRecentList();
      } catch (err) {
        showCardError(c, err);
        if (ui2) delBtn.removeAttribute('aria-disabled'); else delBtn.disabled = false;
      }
    };
  }
}

// setPlayBusy marks a card's play button busy or free: the button the click
// came from and, after a repaint, the one now on screen for the same card.
function setPlayBusy(c, btn, on) {
  const card = cardEl(c);
  const cur = card ? card.querySelector('.rc-play') : null;
  for (const b of new Set([btn, cur].filter(Boolean))) {
    if (on) { b.setAttribute('aria-disabled', 'true'); b.setAttribute('aria-busy', 'true'); } else { b.removeAttribute('aria-disabled'); b.removeAttribute('aria-busy'); }
  }
}

// deleteRecentStation removes a card's station from every speaker it stands
// for, each identified by its own newest row, so the station does not come
// back from another speaker on the next refresh. A speaker that is unreachable
// does not stop the others; the first error is reported once all were tried.
export async function deleteRecentStation(c, del, fallbackBox) {
  const members = (c.members && c.members.length)
    ? c.members
    : [{ box: c.box || fallbackBox, ts: c.ts }];
  let firstErr = null;
  for (const m of members) {
    const box = m.box || fallbackBox;
    if (!box) continue;
    try { await del(box.host, box.port, c.cardKey, m.ts); } catch (err) { if (!firstErr) firstErr = err; }
  }
  if (firstErr) throw firstErr;
}

function saveSpotifyCard(c) {
  const box = c.box || state.currentBox;
  if (!box || !deps.showSlotPicker) return;
  // The preview reports in the card's line: a refusal there instead of the
  // dialog, and "On key 3 of Kitchen" only after the speaker's read-back.
  const report = shell2Mounted() ? cardStatusReport(c) : null;
  if (report) clearCardError(c);
  deps.showSlotPicker({
    title: t('recent.saveTitle'),
    subtitle: c.name || '',
    // A card can belong to another speaker than the selected one, and the picker
    // needs to know which speaker it is writing to: a refusal there is answered
    // with a move on that same speaker.
    box,
    ...(report ? { report } : {}),
    onPick: async (i) => {
      if (report) {
        const n = keyNum(i, t);
        const speaker = recentBoxDisplayLabel(box);
        report(keySavingVerdict(n, speaker).text, 'busy');
        await SaveSpotifyPreset(box.host, box.port, i, c.name || '', c.url, c.account || '');
        let fresh = null;
        try { fresh = await GetPresets(box.host, box.port); } catch { fresh = null; }
        const v = keyVerdict(n, speaker, keyHolds(fresh, i, c.name || ''));
        report(v.text, v.kind);
        return;
      }
      await SaveSpotifyPreset(box.host, box.port, i, c.name || '', c.url, c.account || '');
      showToast(t('recent.saved', { name: c.name || '' }));
    },
  });
}

// recentTimer drives the auto-refresh while the Recently-played tab is open, so
// a freshly played station/song shows up (and the green "now playing" mark
// follows the speaker) without the user re-opening the tab. Cleared on
// navigate-away and on re-entry so timers never stack.
let recentTimer = null;
// favTimer asks the selected speaker every few seconds whether a favourite was
// removed on a phone, so the star here goes out within seconds instead of
// after the minute-long full sync plus this view's 30 s repaint (#1339).
let favTimer = null;
function stopRecentAutoRefresh() {
  if (recentTimer) { clearInterval(recentTimer); recentTimer = null; }
  if (favTimer) { clearInterval(favTimer); favTimer = null; }
}

// RECENT_FAV_POLL_MS is how often the open view checks for a phone removal.
// One small read of one speaker, answered from the agent's memory, and only
// while this tab is the one on screen and the window is visible.
export const RECENT_FAV_POLL_MS = 5000;

// recentFavPollDue says whether a fav-removal check may run right now.
export function recentFavPollDue({ view, visibility }) {
  return view === 'recent' && visibility === 'visible';
}

// The cards last painted, so a star can be repainted without fetching the
// history from every speaker again.
let paintedCards = [];

// repaintRecentFavStars brings every radio card's star in line with the
// favourites store. Called when a phone removal took a star off the list.
// lookup is injectable for the tests (the suite runs without a DOM).
export function repaintRecentFavStars(lookup = (id) => document.getElementById(id)) {
  if (!deps.isFav) return 0;
  let n = 0;
  paintedCards.forEach((c, i) => {
    const btn = lookup('recFav' + i);
    if (!btn) return;
    const fav = !!deps.isFav(cardStation(c));
    if (btn.classList.contains('is-fav') === fav) return;
    btn.classList.toggle('is-fav', fav);
    btn.innerHTML = fav ? '&#9733;' : '&#9734;';
    btn.title = favLabel(c.name || recentSourceLabel(c.source), fav);
    if (shell2Mounted()) { btn.setAttribute('aria-label', btn.title); btn.setAttribute('aria-pressed', String(fav)); }
    n++;
  });
  return n;
}

// setPaintedRecentCards is the tests' way to stand in for a painted list.
export function setPaintedRecentCards(cards) {
  paintedCards = Array.isArray(cards) ? cards : [];
}

// refreshRecentList re-fetches and repaints only the card list (not the header /
// scope chips), so the auto-refresh does not disturb the controls. /api/recent
// is a cheap in-RAM read on the box; this only runs while the tab is visible.
// Exported so main.js's status poll can repaint it the instant the speaker's
// source changes from another controller, instead of waiting for the 30 s timer
// (#810).
// syncCurrentNowPlaying refreshes state.nowLocation/nowName from the scoped box
// so the "now playing" mark tracks the speaker while this tab is open. The
// box-view status poll (main.js refreshStatus) returns early on any non-box
// view, so on the Recently-played tab nothing updated now-playing and a station
// changed from another controller (the phone ST Remote) left the badge on the
// old card until the user switched screens (#810; the earlier repaint-in-
// refreshStatus fix was unreachable because that function is box-view only).
// Parse mirrors refreshStatus. Current-box only, since the mark is scoped to it.
async function syncCurrentNowPlaying() {
  const box = state.currentBox;
  if (!box) return;
  try {
    const xml = await Status(box.host, box.port);
    if (state.view !== 'recent') return;
    // Listed as offline meanwhile: whether it is back is the status poll's call.
    if (state.currentBox && state.currentBox.offline) return;
    if (Date.now() < (state.optimisticUntil || 0)) return; // let a fresh local click settle first
    state.nowName = decodeXmlEntities((xml.match(/<stationName>([^<]+)<\/stationName>/) || [])[1]
      || (xml.match(/<itemName>([^<]+)<\/itemName>/) || [])[1] || '');
    state.nowLocation = decodeXmlEntities((xml.match(/location="([^"]+)"/) || [])[1] || '');
    state.nowSource = (xml.match(/source="([^"]+)"/) || [])[1] || '';
  } catch { /* box busy or rebooting: keep the last known mark */ }
}

export async function refreshRecentList() {
  if (state.view !== 'recent') { stopRecentAutoRefresh(); return; }
  await syncCurrentNowPlaying();
  const { cards, unanswered } = await loadRecentCards();
  const listEl = $('recentList');
  if (!listEl || state.view !== 'recent') { stopRecentAutoRefresh(); return; } // navigated away mid-fetch
  const keep = shell2Mounted() ? recentFocusMark(listEl) : null;
  // The preview names the speakers that did not answer, above the list, with
  // Try again (rule 2: a list missing a speaker says so).
  const note = shell2Mounted() ? unansweredNoteHTML(unanswered) : '';
  if (!cards.length) {
    paintedCards = [];
    listEl.innerHTML = shell2Mounted()
      ? note + ui2EmptyHTML()
      : `<div class="recent-empty">${escapeHtml(t('recent.empty'))}</div>`;
    wireRecentStateButtons(listEl);
    restoreRecentFocus(listEl, keep);
    return;
  }
  // Only ONE card wears the now-playing badge: the NEWEST card of the current
  // source. Each station is one card now, but two stations can share a name
  // (cardIsPlaying is name-matched for radio), and before that a station played
  // several times lit up every one of its cards (#761). Cards are newest-first,
  // so the first match is the running session.
  const playingIdx = cards.findIndex(cardIsPlaying);
  if (shell2Mounted()) dropOutdatedPlayLines(cards[playingIdx]);
  paintedCards = cards;
  listEl.innerHTML = shell2Mounted()
    ? note + ui2DaysHTML(cards, playingIdx)
    : cards.map((c, i) => recentCardHTML(c, i, i === playingIdx)).join('');
  cards.forEach((c, i) => wireCard(c, i));
  wireRecentStateButtons(listEl);
  wireRowThumbs(listEl);
  restoreRecentFocus(listEl, keep);
}

// unansweredNoteHTML is the preview's note above the list for speakers whose
// history could not be read, with Try again. Empty when every one answered.
export function unansweredNoteHTML(names) {
  if (!names || !names.length) return '';
  return `<div class="rc-unanswered" role="status"><p class="rc-unanswered-text">${escapeHtml(t('ui2.feedback.recentUnanswered', { names: names.join(', ') }))}</p>`
    + `<button type="button" class="u-btn u-btn--secondary" id="recentUnansweredRetry">${escapeHtml(t('ui2.feedback.tryAgain'))}</button></div>`;
}

// wireRecentStateButtons wires the preview's state buttons in the list: Try
// again under the unanswered note, and the empty history's way to Radio,
// Library and Spotify.
function wireRecentStateButtons(listEl) {
  const retry = listEl.querySelector('#recentUnansweredRetry');
  if (retry) {
    retry.onclick = async () => {
      if (retry.getAttribute('aria-disabled') === 'true') return;
      retry.setAttribute('aria-disabled', 'true');
      await refreshRecentList();
      // The note is drawn again (or gone): the keyboard goes to its button,
      // or to the list's first control.
      const again = $('recentUnansweredRetry') || listEl.querySelector('.recent-card button, .rc-empty-acts button');
      if (again) again.focus();
    };
  }
  listEl.querySelectorAll('.rc-empty-acts [data-view]').forEach((b) => {
    b.onclick = () => goToView(b.dataset.view);
  });
}

// goToView opens another view of the preview the way its tab does
// (the same switchView behind the same button), so nothing here needs main.js.
function goToView(view) {
  if (typeof deps.switchView === 'function') { deps.switchView(view); return; }
  const nav = [...document.querySelectorAll('#ui2Shell .ui2-nav-item[data-view]')].find((b) => b.dataset.view === view);
  if (nav) nav.click();
}

// RECENT_CONTROLS are a card's controls, in their order on the card.
const RECENT_CONTROLS = ['rc-play', 'rc-pick', 'rc-fav', 'rc-del', 'rc-site'];

// recentFocusMark notes which control of which card has the keyboard before
// the preview repaints the list: the card's identity, the control and the
// card's place, for when the card itself is gone (removed from the history).
export function recentFocusMark(listEl, active = typeof document !== 'undefined' ? document.activeElement : null) {
  if (!listEl || !active || !listEl.contains(active)) return null;
  const card = active.closest('.recent-card');
  if (!card) return null;
  const cls = RECENT_CONTROLS.find((x) => active.classList.contains(x)) || '';
  const pos = [...listEl.querySelectorAll('.recent-card')].indexOf(card);
  return { ck: card.dataset.ck || '', cls, pos };
}

// recentFocusTarget is where the keyboard goes after the repaint: the same
// control on the same card; for a card that left, the card now in its place
// (or the last one); for a list that went empty, fallback (the Clear button).
export function recentFocusTarget(listEl, mark, fallback = null) {
  if (!listEl || !mark) return null;
  const cards = [...listEl.querySelectorAll('.recent-card')];
  let card = cards.find((el) => el.dataset.ck === mark.ck) || null;
  const same = !!card;
  if (!card && cards.length) card = cards[Math.min(Math.max(mark.pos, 0), cards.length - 1)];
  if (!card) return fallback;
  const ctl = (same && mark.cls && card.querySelector('.' + mark.cls))
    || card.querySelector(RECENT_CONTROLS.map((x) => '.' + x).join(', '));
  return ctl || fallback;
}

function restoreRecentFocus(listEl, mark) {
  if (!mark) return;
  const target = recentFocusTarget(listEl, mark, $('recentClear'));
  if (!target) return;
  try { target.focus({ preventScroll: true }); } catch { target.focus(); }
}

// ui2DaysHTML paints the cards of the UI 2.0 preview under one heading per
// day ("Today", "Yesterday", then the date in the app's language), each card
// under the day of its newest listening (views/recentdays.js). The cards keep
// their index, so wireCard and the star repaint find their buttons.
function ui2DaysHTML(cards, playingIdx) {
  const labels = { today: t('ui2.recent.today'), yesterday: t('ui2.recent.yesterday'), earlier: t('ui2.recent.earlier') };
  return groupCardsByDay(cards, { locale: getLocale(), labels }).map((g, n) =>
    `<section class="rc-day" aria-labelledby="recDay${n}">`
    + `<h3 class="rc-day-head" id="recDay${n}">${escapeHtml(g.label)}</h3>`
    + `<div class="rc-day-list">${g.items.map(({ card, index }) => recentCardHTML(card, index, index === playingIdx)).join('')}</div>`
    + `</section>`).join('');
}

// ui2EmptyHTML explains an empty history in the preview: what fills it, for
// the speaker (or all of them) the view shows.
function ui2EmptyHTML() {
  // No speaker with STR (phase 5): no history can exist yet, so the state
  // says why (no speaker found, the search failed, only Bose originals) and
  // offers the next step instead of "nothing played".
  if (!recentStrBoxes().length) {
    const stock = (state.boxes || []).some((b) => b && b.kind === 'stock' && !b.offline);
    const st = listStateNow();
    return stock
      ? noSpeakersState('noStr', { id: 'rcState', title: t('speaker.stockConfirmTitle'), body: t('speaker.stockTooltip'), actions: ['setup'], level: 3 })
      : noSpeakersState(st.phase, { id: 'rcState', error: st.error, level: 3 });
  }
  const boxes = recentSelectedBoxes();
  const body = (state.recentAllBoxes || boxes.length !== 1)
    ? t('ui2.recent.emptyAll')
    : t('ui2.recent.emptyOne', { speaker: recentBoxDisplayLabel(boxes[0]) });
  return `<div class="recent-empty rc-empty2"><p class="rc-empty-title">${escapeHtml(t('ui2.recent.emptyTitle'))}</p>`
    + `<p class="rc-empty-body">${escapeHtml(body)}</p>${ui2EmptyActionsHTML()}</div>`;
}

// ui2EmptyActionsHTML is the empty history's way forward: the three places
// where something to listen to is started.
function ui2EmptyActionsHTML() {
  const btn = (view, key, primary) => `<button type="button" class="u-btn ${primary ? 'u-btn--primary' : 'u-btn--secondary'}" data-view="${view}">${escapeHtml(t(key))}</button>`;
  return `<div class="rc-empty-acts">${btn('box', 'ui2.feedback.openRadio', true)}${btn('library', 'ui2.feedback.openLibrary')}${btn('spotify', 'ui2.feedback.openSpotify')}</div>`;
}

// recentTabsHTML is the switch between Recently played and Saved songs.
function recentTabsHTML() {
  const savedTab = state.recentTab === 'saved';
  const tab = (id, key, on, panel) => `<button type="button" role="tab" class="ss-tab" id="${id}" aria-selected="${on ? 'true' : 'false'}" tabindex="${on ? '0' : '-1'}" aria-controls="${panel}">${escapeHtml(t(key))}</button>`;
  return `<div class="ss-tabs" role="tablist" aria-label="${escapeAttr(t('recent.title'))}">`
    + tab('recentTabRecent', 'savedSongs.tabRecent', !savedTab, 'recentList')
    + tab('recentTabSaved', 'savedSongs.tabSaved', savedTab, 'savedSongsPane')
    + `</div>`;
}

// wireRecentTabs switches the tab on a click and with the arrow keys.
function wireRecentTabs() {
  const go = (tab) => {
    if ((state.recentTab || 'recent') === tab) return;
    state.recentTab = tab;
    renderRecent().then(() => {
      const el = $(tab === 'saved' ? 'recentTabSaved' : 'recentTabRecent');
      if (el) el.focus();
    });
  };
  const a = $('recentTabRecent');
  const b = $('recentTabSaved');
  if (a) a.onclick = () => go('recent');
  if (b) b.onclick = () => go('saved');
  [a, b].forEach((el) => {
    if (!el) return;
    el.onkeydown = (e) => {
      if (e.key === 'ArrowRight' || e.key === 'ArrowLeft') {
        e.preventDefault();
        go(state.recentTab === 'saved' ? 'recent' : 'saved');
      }
    };
  });
}

// recentFollowsShellPick is called when a speaker is chosen in the UI 2.0
// sidebar while this view is open: the history follows it, the same as it
// follows the speaker you control before a speaker was picked here, and the
// buttons name the new speaker. "All speakers" stays as chosen.
export function recentFollowsShellPick() {
  if (!shell2Mounted() || state.view !== 'recent') return;
  if (!state.recentAllBoxes) state.recentBoxKey = null;
  renderRecent();
}

// renderRecent paints the view into #view-recent. Called from main.js's
// switchView when the Recently-played tab is opened.
export async function renderRecent() {
  const root = $('view-recent');
  if (!root) return;
  stopRecentAutoRefresh(); // re-entry / scope toggle: never stack timers
  // Two tabs (#2686): what was heard, and the songs kept with the thumbs up.
  const tabs = recentTabsHTML();
  if (state.recentTab === 'saved') {
    root.innerHTML = tabs + `<div class="ss-pane" id="savedSongsPane" role="tabpanel" aria-labelledby="recentTabSaved"></div>`;
    wireRecentTabs();
    await renderSavedSongs($('savedSongsPane'));
    return;
  }
  // The list's 👍 follow the saved songs; read them once when the tab opens.
  if (thumbsUnsub) thumbsUnsub();
  thumbsUnsub = onSavedSongsChange(() => { if (state.view === 'recent' && state.recentTab !== 'saved') repaintRowThumbs(); });
  loadSavedSongs().then(() => repaintRowThumbs()).catch(() => {});
  const boxesList = recentStrBoxes();
  const multi = boxesList.length > 1;
  // Speaker picker (#221): a dropdown so it is explicit WHICH speaker's history
  // is shown (the old "This speaker" chip implicitly followed the Music tab), plus
  // an "All speakers" merge. The currently scoped speaker is preselected.
  const selectedBoxes = recentSelectedBoxes();
  const selectedKey = (!state.recentAllBoxes && selectedBoxes.length === 1)
    ? recentBoxKey(selectedBoxes[0]) : '';
  const ui2 = shell2Mounted();
  let html = `<div class="recent-head"><h2 class="recent-title">${escapeHtml(t('recent.title'))}<span class="str-badge" title="${escapeAttr(t('common.strOnlyHint'))}">${escapeHtml(t('common.strOnly'))}</span></h2>`;
  if (multi && ui2) {
    // The preview chooses the speaker in the sidebar; here is only the scope:
    // that speaker's history, or every speaker's. Two pressed / not pressed
    // buttons under a visible label, not a second speaker picker.
    const one = recentSelectedBoxes()[0] || state.currentBox;
    const oneName = one ? recentBoxDisplayLabel(one) : t('recent.thisBox');
    const all = !!state.recentAllBoxes;
    html += `<div class="recent-scope rc-scope2" role="group" aria-labelledby="recentScopeLabel">`
      + `<span class="rc-scope-label" id="recentScopeLabel">${escapeHtml(t('ui2.recent.scopeLabel'))}</span>`
      + `<button type="button" class="rc-scope-btn" id="recentScopeOne" aria-pressed="${all ? 'false' : 'true'}">${escapeHtml(oneName)}</button>`
      + `<button type="button" class="rc-scope-btn" id="recentScopeAll" aria-pressed="${all ? 'true' : 'false'}">${escapeHtml(t('recent.allBoxes'))}</button>`
      + '</div>';
  } else if (multi) {
    const opts = `<option value="__all__"${state.recentAllBoxes ? ' selected' : ''}>${escapeHtml(t('recent.allBoxes'))}</option>`
      + boxesList.map((b) => {
        const k = recentBoxKey(b);
        const sel = (!state.recentAllBoxes && k === selectedKey) ? ' selected' : '';
        return `<option value="${escapeAttr(k)}"${sel}>${escapeHtml(getBoxLabel(b))}</option>`;
      }).join('');
    html += `<div class="recent-scope"><select class="recent-box-select" id="recentBoxSelect" `
      + `title="${escapeAttr(t('recent.thisBox'))}">${opts}</select></div>`;
  }
  // Clear the whole list. Clears every box in the current scope.
  html += ui2
    ? `<button type="button" class="u-btn u-btn--secondary recent-clear" id="recentClear">${escapeHtml(t('recent.clearAll'))}</button>`
    : `<button class="btn btn-mini recent-clear" id="recentClear" title="${escapeAttr(t('recent.clearAll'))}">${escapeHtml(t('recent.clearAll'))}</button>`;
  html += `</div><div class="recent-sub muted">${escapeHtml(t('recent.subtitle'))}</div>`
    // UI 2.0: what clearing could not do is said under the header (rule 3).
    + (ui2 ? `<div class="rc-clear-err" id="recentClearErr" role="alert"></div>` : '')
    + `<div class="recent-list" id="recentList">${ui2
      ? loadingHTML(t('recent.loading'))
      : `<div class="muted recent-loading">${escapeHtml(t('recent.loading'))}</div>`}</div>`;
  root.innerHTML = tabs + html;
  wireRecentTabs();

  const sel = $('recentBoxSelect');
  if (sel) sel.onchange = () => {
    if (sel.value === '__all__') {
      state.recentAllBoxes = true;
    } else {
      state.recentAllBoxes = false;
      state.recentBoxKey = sel.value;
    }
    renderRecent();
  };
  // The preview's scope: one speaker follows the sidebar (no key of its own).
  const scope = (all, id) => {
    const btn = $(id);
    if (!btn) return;
    btn.onclick = async () => {
      if (!!state.recentAllBoxes === all) return;
      state.recentAllBoxes = all;
      state.recentBoxKey = null;
      // renderRecent draws the header before it waits for the list, so the
      // keyboard lands on the new button at once.
      const done = renderRecent();
      const again = $(id);
      if (again) again.focus();
      await done;
    };
  };
  scope(false, 'recentScopeOne');
  scope(true, 'recentScopeAll');

  const clr = $('recentClear');
  if (clr) clr.onclick = async () => {
    if (clr.getAttribute('aria-disabled') === 'true') return;
    const ok = await confirmWarn(t('recent.clearConfirmTitle'), t('recent.clearConfirmBody'));
    if (!ok) return;
    const boxes = recentSelectedBoxes();
    // The preview keeps the button focusable while it works (aria-disabled).
    if (ui2) clr.setAttribute('aria-disabled', 'true'); else clr.disabled = true;
    const failed = [];
    for (const b of boxes) { try { await ClearRecent(b.host, b.port); } catch { failed.push(recentBoxDisplayLabel(b)); /* skip unreachable box */ } }
    await refreshRecentList();
    if (ui2) clr.removeAttribute('aria-disabled'); else clr.disabled = false;
    // The preview names the speakers whose list stayed, instead of a list that
    // silently comes back on the next refresh (rule 2).
    const errLine = $('recentClearErr');
    if (errLine) errLine.textContent = failed.length ? t('ui2.recent.clearFailed', { speakers: failed.join(', ') }) : '';
  };

  await refreshRecentList();
  // Auto-refresh every 30s while the tab stays open. The interval self-cancels
  // once the user leaves the Recently-played view.
  recentTimer = setInterval(() => {
    if (state.view !== 'recent') { stopRecentAutoRefresh(); return; }
    refreshRecentList();
  }, 30000);
  // A favourite removed on a phone: check once now (the tab was just opened)
  // and then every few seconds while it stays on screen (#1339).
  if (deps.pollFavRemovals) {
    const pollFav = () => {
      if (state.view !== 'recent') { stopRecentAutoRefresh(); return; }
      if (!recentFavPollDue({ view: state.view, visibility: document.visibilityState })) return;
      deps.pollFavRemovals().catch(() => {});
    };
    pollFav();
    favTimer = setInterval(pollFav, RECENT_FAV_POLL_MS);
  }
}
