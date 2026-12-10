// #2446 (v1.15.0, UI 2.0, ST10): key 2 holds a music-library folder, key 3
// holds one song of that folder on its own. Key 2 started the folder and was
// lit; when the folder reached that song, key 3 lit as well, because the
// speaker's location (the song's media-server address) is exactly what key 3
// stores. The agent already names the key that started the queue (card_slot on
// GET /api/queue), so while that folder plays its key alone is lit, in the
// desktop app (both layouts share renderPresets) and on the phone page. Without
// a known key (a folder started from the Library) the address match decides.
import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { queueKeyOwningLight } from './utils.js';
import { srcOf } from './test/source.js';

// The reporter's keys 2x and 3x, from the bundle's preset store (address replaced).
const song = 'http://192.0.2.92:9790/minimserver/*/Media.localized/Music/Rush/Power*20Windows/08*20Mystic*20Rhythms.m4a';
const presets = [
  { slot: 1, type: 'radio', stream_url: 'https://radio.example/rush/icecast.audio' },
  { slot: 7, type: 'queue', name: 'Counterparts', stream_url: '' },
  { slot: 8, type: 'queue', name: 'Rush favorites', stream_url: '' },
  { slot: 9, type: 'radio', name: 'Mystic Rhythms', stream_url: song },
];
// The agent's GET /api/queue while key 8's folder plays.
const keyQueue = { active: true, card: 'queue:slot:8', card_slot: 8, slot_checked: true, url: song };
// The same folder started with "Play folder" in the Library: no key started it.
const libraryQueue = { active: true, card: 'queue:uuid:abc:64$1', slot_checked: true, url: song };

describe('queueKeyOwningLight', () => {
  it('names the key that started the folder while one of its songs plays', () => {
    expect(queueKeyOwningLight(presets, keyQueue, song)).toBe(8);
    // A file the agent wraps because the speaker cannot fetch it directly.
    expect(queueKeyOwningLight(presets, keyQueue, 'http://127.0.0.1:8888/stream/raw?u=aHR0cA')).toBe(8);
    // The optimistic window of the folder key's own press: no location yet.
    expect(queueKeyOwningLight(presets, keyQueue, '')).toBe(8);
  });

  it('names no key for a folder no key started, so the address match decides', () => {
    expect(queueKeyOwningLight(presets, libraryQueue, song)).toBe(null);
  });

  it('names no key once the queue stopped', () => {
    expect(queueKeyOwningLight(presets, { ...keyQueue, active: false }, song)).toBe(null);
    expect(queueKeyOwningLight(presets, null, song)).toBe(null);
  });

  it('steps aside for a station from another key and for a press on another key', () => {
    expect(queueKeyOwningLight(presets, keyQueue, 'http://127.0.0.1:8888/stream/1')).toBe(null);
    expect(queueKeyOwningLight(presets, keyQueue, 'http://192.0.2.1:8888/spotify/stream-4.ogg')).toBe(null);
    const desc = '/station?data=' + Buffer.from(JSON.stringify({ streamUrl: 'http://127.0.0.1:8888/stream/2' })).toString('base64');
    expect(queueKeyOwningLight(presets, keyQueue, desc)).toBe(null);
    expect(queueKeyOwningLight(presets, keyQueue, song, true)).toBe(null);
  });

  it('names no key when the key was given another folder', () => {
    // The agent then drops card_slot (#1525).
    expect(queueKeyOwningLight(presets, { ...keyQueue, card_slot: undefined }, song)).toBe(null);
  });
});

describe('the preset grid lets the queue key decide', () => {
  it('gates every other match on no queue key being known', () => {
    const grid = srcOf('renderPresets');
    expect(grid).toContain('queueKeyOwningLight(state.presets, state.queue, state.nowLocation,');
    expect(grid).toMatch(/queueLit \|\| \(queueKey === null && mayLight/);
    expect(grid).toMatch(/const bpActive = !!bp && queueKey === null/);
  });
});

// The phone page (internal/webui/assets/index.html), lifted the same way
// phonestoppedkey.test.js does it.
const here = dirname(fileURLToPath(import.meta.url));
const page = readFileSync(join(here, '..', '..', '..', 'internal', 'webui', 'assets', 'index.html'), 'utf8').replace(/\r\n/g, '\n');
function lift(signature) {
  const start = page.indexOf(signature);
  expect(start, `${signature} missing from the phone page`).toBeGreaterThan(-1);
  const end = page.indexOf('\n}\n', start);
  return page.slice(start, end + 2);
}
const phoneSrc = [
  lift('function playingSlot('),
  lift('function queueSlot('),
  lift('function queueTrackLoc('),
  lift('function nativeSlot('),
  lift('function markPlaying('),
].join('\n');

function phone(pending = { slot: 0, until: 0 }) {
  const lit = [];
  const fns = new Function('document', 'lastPresetList', 'env', 'setLit', 'setNow', 'T', 'atob', 'URL',
    `var pendingStart = env.pendingStart;
     function clearPendingStart() { pendingStart = { slot: 0, until: 0 }; }
     ${phoneSrc}; return { markPlaying };`)(
    { getElementById: () => ({}) },
    presets,
    { pendingStart: pending },
    (n) => lit.push(n),
    () => {},
    { cantStart: '', tapAgain: '' },
    (s) => Buffer.from(s, 'base64').toString('binary'),
    URL,
  );
  return { ...fns, lit };
}

describe('phone page', () => {
  it('keeps the folder key lit while one of its songs that another key holds plays', () => {
    const p = phone();
    p.markPlaying(song, keyQueue, 0, 'PLAY_STATE');
    expect(p.lit).toEqual([8]);
  });

  it('lights the song key when no key started the folder', () => {
    const p = phone();
    p.markPlaying(song, libraryQueue, 0, 'PLAY_STATE');
    expect(p.lit).toEqual([9]);
  });

  it('lights a station key over a queue the agent has not stopped yet', () => {
    const p = phone();
    p.markPlaying('http://127.0.0.1:8888/stream/1', keyQueue, 0, 'PLAY_STATE');
    expect(p.lit).toEqual([1]);
  });

  it('keeps a just-tapped key visible while the old folder still reads as active', () => {
    const p = phone({ slot: 9, until: Date.now() + 10000 });
    p.markPlaying(song, keyQueue, 0, 'PLAY_STATE');
    expect(p.lit).toEqual([9]);
  });
});
