// helpers/nowplaying.mjs: what a speaker can play, as one patch on the mock per
// source, and the measure of the now-playing area: what overlaps, what is cut,
// what leaves its box.

import { statusXml, MEDIA_SERVERS, LIBRARY_TREE, ROSTER } from '../../testkit/demo-data.mjs';
import { keyCapsHTML } from '../../src/presetrows.js';

const LR = ROSTER.livingRoom;
const SONG = { track: 'Gaslighting Myself into Liking Jazz', artist: 'A Quartet with a Long Name' };
const CLOCK = { positionSec: 155, durationSec: 410, seekable: false, clock: 'spotify' };
const RADIO_CLOCK = { positionSec: 4155, durationSec: 0, seekable: false, clock: 'upnp' };
const SPOTIFY_INFO = {
  bitrate: 320, ...SONG, cover: '', context: 'spotify:playlist:37i9dQZF1DXdemo000000', account: 'demo', premiumRequired: false,
  audioKeyRefused: false, product: 'premium', trackUri: '', albumUri: '',
};
const xml = (o) => statusXml({ deviceID: LR.deviceID, ...o });
const spotifyXml = (playState) => xml({ source: 'UPNP', playState, itemName: 'The most coffee shop playlist ever (R)', location: `http://${LR.host}:8888/spotify/stream.ogg` });
const pandoraXml = (playState) => xml({ source: 'PANDORA', playState, itemName: 'A Composer Radio', location: '100' })
  .replace('<playStatus>', '<track>Symphony No. 2 in E Minor</track><artist>A Symphony Orchestra</artist><album>Symphonies</album><stationName>A Composer Radio</stationName><playStatus>');
// The speaker's own Spotify, picked in the Spotify app: it names the song itself.
const ownSpotifyXml = (playState) => xml({ source: 'SPOTIFY', playState, itemName: 'My List', location: '/playback/container/c3BvdGlmeTpwbGF5bGlzdDpkZW1v' })
  .replace('<playStatus>', `<track>${SONG.track}</track><artist>${SONG.artist}</artist><playStatus>`);
const radioXml = (playState, source = 'INTERNET_RADIO') => xml({ source, playState, itemName: 'Best Of Rock.FM', location: 'http://demobox.local:8888/stream/2' });
const [TRACK, TRACK2] = LIBRARY_TREE.c1a.items;
const QUEUE = {
  active: true, slot: 0, pos: 1, shuffle: false, repeat: 'off', card: `queue:${MEDIA_SERVERS[0].udn}:c1a`,
  items: [TRACK, TRACK2].map((it) => ({ url: it.streamURL, title: it.title, artist: it.artist, album: it.album })),
};
const input = (source, itemName) => ({ Status: xml({ source, playState: '', itemName, location: '', art: '' }), TrackPosition: { positionSec: 0, durationSec: 0 } });
const spotify = (ps, extra = {}) => ({ Status: spotifyXml(ps), SpotifyNowPlaying: { ...SPOTIFY_INFO, ...extra }, StreamBitrate: 320, TrackPosition: CLOCK });
const radio = (ps, source) => ({ Status: radioXml(ps, source), StreamTitleInfo: { title: 'The Long Band Name - A Song Title of Some Length', swapped: false }, StreamBitrate: 320, TrackPosition: RADIO_CLOCK });

// The bindings each source and state answers with.
export const NOW = {
  'spotify playing': spotify('PLAY_STATE'),
  'spotify starting': spotify('BUFFERING_STATE'),
  'spotify paused': spotify('PAUSE_STATE'),
  'spotify refused': spotify('STOP_STATE', { accountRefused: true, accountRefusedName: 'Anna' }),
  'own spotify playing': { Status: ownSpotifyXml('PLAY_STATE'), TrackPosition: { ...CLOCK, clock: 'upnp' } },
  'pandora playing': { Status: pandoraXml('PLAY_STATE'), TrackPosition: CLOCK },
  'pandora starting': { Status: pandoraXml('BUFFERING_STATE'), TrackPosition: CLOCK },
  'radio playing': radio('PLAY_STATE'),
  'radio starting': radio('BUFFERING_STATE'),
  'radio paused': radio('PAUSE_STATE'),
  'tunein playing': radio('PLAY_STATE', 'TUNEIN'),
  'deezer playing': { Status: xml({ source: 'DEEZER', itemName: 'A Deezer Mix with a Long Name', location: '/playlist/1' }), TrackPosition: CLOCK },
  'library playing': { Status: xml({ source: 'UPNP', itemName: TRACK2.title, location: TRACK2.streamURL }), GetQueue: QUEUE, TrackPosition: { ...CLOCK, seekable: true, clock: 'upnp' } },
  'library server gone': { Status: xml({ source: 'UPNP', playState: 'STOP_STATE', itemName: TRACK2.title, location: TRACK2.streamURL }), GetQueue: { active: false, lastEnd: { reason: 'server_gone' } }, TrackPosition: { positionSec: 0, durationSec: 0 } },
  bluetooth: input('BLUETOOTH', ''),
  aux: input('AUX', 'AUX IN'),
  tv: input('PRODUCT', 'TV'),
  airplay: input('AIRPLAY', ''),
};

export const PANDORA_READY = { USServicesStatus: { value: { standIn: { us: true }, boxSources: { PANDORA: { status: 'READY', hasAccount: true } } } }, PandoraStations: { value: { stations: [] } } };

const REST = { GetQueue: {}, SpotifyNowPlaying: { ...SPOTIFY_INFO, track: '', artist: '', context: '', bitrate: 0 }, StreamTitleInfo: { title: '', swapped: false }, StreamBitrate: 0 };

// play makes the speaker play NOW[name]: from here on, once the next status
// poll has run.
export async function play(page, name) {
  await page.evaluate((spec) => {
    for (const [k, v] of Object.entries(spec)) window.__strMock.set(k, { value: v });
  }, { ...REST, ...NOW[name] });
}

// fromKey shows the key the music was started from on the line, as the app
// does for a key of the store (7 to 12: a key pressed twice).
export async function fromKey(page, slot) {
  await page.evaluate((caps) => {
    const main = document.querySelector('#statusMain');
    if (!main || !main.querySelector('.now') || main.querySelector('.now-key')) return;
    const el = document.createElement('small');
    el.className = 'now-key';
    el.innerHTML = caps;
    main.insertBefore(el, main.querySelector('.now-bitrate'));
  }, keyCapsHTML(slot));
}

// auditNow measures the now-playing area. Every verdict is a list of words,
// empty when all is well.
export function auditNow(rootSel) {
  const root = document.querySelector(rootSel);
  const q = (s) => [...root.querySelectorAll(s)];
  const seen = (el) => {
    const cs = getComputedStyle(el);
    const r = el.getBoundingClientRect();
    return r.width > 1.5 && r.height > 1.5 && cs.visibility !== 'hidden' && !cs.clipPath.includes('inset(50%)');
  };
  // The words' own width, in fractions of a pixel (of a key its caps, not the
  // words for a screen reader).
  const words = (el) => { const rg = document.createRange(); rg.selectNodeContents(el.querySelector('.kcaps') || el); return rg.getBoundingClientRect().width; };
  // A link's 40px target reaches over its own words on purpose: the box without
  // the padding is what is drawn. The key's padding only keeps its caps whole.
  const inner = (el) => {
    const r = el.getBoundingClientRect();
    const cs = getComputedStyle(el);
    if (!el.matches('.now, .now-key')) return r;
    const [t, b] = [cs.paddingTop, cs.paddingBottom].map((v) => parseFloat(v) * zoom);
    return { left: r.left, right: r.right, width: r.width, top: r.top + t, bottom: r.bottom - b };
  };
  const zoom = Number(getComputedStyle(document.body).zoom) || 1;
  const pieces = [];
  const add = (label, el) => { if (el && seen(el)) pieces.push({ label, el, r: inner(el) }); };
  add('title', q('.status-main > .now, .status-main > .muted')[0]);
  q('.status-main > small').forEach((el) => add(el.className.split(' ')[0], el));
  add('elapsed', q('#trackElapsed')[0]);
  add('bar', q('#trackBar')[0]);
  add('total', q('#trackTotal')[0]);
  add('link', q('#ui2GoSource')[0]);
  add('cover', q('#nowCover')[0]);
  add('swap', q('#titleSwapRow')[0]);
  add('refused', q('#spotifyRefusedRow')[0]);
  q('.controls > .btn').forEach((el) => add(el.id || el.className, el));
  q('#ui2MoreBtn, #muteBtn, #volDown, #volUp, #musicVolume, #musicVolumeVal, #ui2GroupVolSlot input, #ui2LevelsBtn, .ui2-player-power #powerBtn, .volume-control button').forEach((el) => { if (!pieces.some((p) => p.el === el)) add(el.id || el.className, el); });
  // The name of the group slider is drawn over the row's top: its words count,
  // not the box, which is as wide as the slider, nor the empty 2px over and
  // under the letters.
  const name = q('.ui2-player-groupvol .group-vol-label')[0];
  if (name && seen(name)) {
    const [box, rg] = [name.getBoundingClientRect(), document.createRange()];
    rg.selectNodeContents(name);
    const w = rg.getBoundingClientRect();
    pieces.push({ label: 'group-name', el: name, r: { left: Math.max(w.left, box.left), right: Math.min(w.right, box.right), top: w.top + 2 * zoom, bottom: w.bottom - 2 * zoom } });
  }
  const out = { overlap: [], cut: [], outside: [], pieces: {} };
  const round = (r) => [r.left, r.top, r.right, r.bottom].map((n) => Math.round(n * 10) / 10);
  for (const p of pieces) out.pieces[p.label] = round(p.r);
  for (let i = 0; i < pieces.length; i++) {
    for (let j = i + 1; j < pieces.length; j++) {
      const [a, b] = [pieces[i], pieces[j]];
      const x = Math.min(a.r.right, b.r.right) - Math.max(a.r.left, b.r.left);
      const y = Math.min(a.r.bottom, b.r.bottom) - Math.max(a.r.top, b.r.top);
      // The link's own 40px target may reach under the title; its words do not.
      if (a.label === 'title' && b.label === 'link' && y <= 14 * zoom) continue;
      // The group slider's name stands in the top of the slider's own row.
      if ([a, b].some((p) => p.label === 'group-name') && [a, b].some((p) => p.el.closest('.group-vol-row') && p.label !== 'group-name')) continue;
      if (x > 0.5 && y > 0.5) out.overlap.push(`${a.label} x ${b.label} (${Math.round(x)}x${Math.round(y)})`);
    }
  }
  for (const el of [...q('.status-main > small'), ...q('.ui2-go-source-text'), ...q('.track-time'), ...q('.status-main > .muted'), ...q('.ui2-player-groupvol .group-vol-label')]) {
    if (!seen(el) && !el.matches('.ui2-go-source-text')) continue;
    if (el.closest('[hidden]')) continue;
    const room = el.getBoundingClientRect().width;
    const need = words(el);
    if (need > room + 0.3) out.cut.push(`"${el.textContent}" ${Math.round(room)} of ${Math.round(need)}px`);
  }
  const zone = root.getBoundingClientRect();
  for (const p of pieces) {
    if (p.r.left < zone.left - 0.5 || p.r.right > zone.right + 0.5 || p.r.bottom > zone.bottom + 0.5 || p.r.top < zone.top - 0.5) out.outside.push(p.label);
  }
  const now = q('.status-main > .now')[0];
  out.titleRoom = now ? Math.round(now.getBoundingClientRect().width) : 0;
  out.stacked = root.classList.contains('is-stacked');
  out.rootH = Math.round(zone.height);
  return out;
}
