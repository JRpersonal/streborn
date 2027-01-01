// What goes on a sticker, read from a speaker's presets, and what this
// computer remembers about the stickers.
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { collectSpeakers } from './collect.js';
import { layoutStickers } from './layout.js';
import {
  changedKeys,
  changedPlan,
  checkSheet,
  chosenSpeakers,
  forgetReadings,
  finishHint,
  hintState,
  housingOf,
  keyLook,
  keysFingerprint,
  largeTextOn,
  logoRequest,
  noteSpeakerKeys,
  offerHint,
  presetKind,
  printedFingerprints,
  printedLooks,
  printedRecord,
  rememberPrinted,
  setHousing,
  setLargeText,
  setStickerChosen,
  sheetHasTwice,
  speakerId,
  stickerChosen,
  stickerKeys,
  stickersStale,
} from './data.js';

function fakeStorage() {
  const m = new Map();
  return { getItem: (k) => (m.has(k) ? m.get(k) : null), setItem: (k, v) => m.set(k, String(v)), removeItem: (k) => m.delete(k) };
}
const broken = { getItem() { throw new Error('blocked'); }, setItem() { throw new Error('blocked'); } };

const KITCHEN = { host: '192.0.2.1', port: 8888, deviceID: 'AABBCCDDEEFF', friendlyName: 'Kitchen', model: 'SoundTouch 20', kind: 'STR', presetRows: '2' };
const OFFICE = { host: '192.0.2.2', port: 8888, deviceID: '112233445566', friendlyName: 'Office', model: 'SoundTouch 10', kind: 'STR' };
const PRESETS = [
  { slot: 1, name: 'Jazz FM', type: 'radio', stream_url: 'https://stream.example.com/jazz', homepage: 'https://jazz.example.com/', art: 'https://jazz.example.com/logo.png' },
  { slot: 3, name: 'Road Trip', type: 'spotify', uri: 'spotify:playlist:abc', art: 'https://covers.example.com/road.jpg' },
  { slot: 4, name: 'Album', type: 'queue', items: [{ art: 'http://192.0.2.9:9790/cover.jpg' }] },
  { slot: 7, name: 'News', type: 'radio', stream_url: 'https://stream.example.com/news' },
  { slot: 9, name: 'Evening', type: 'spotify', uri: 'spotify:playlist:def' },
];

describe('stickerKeys', () => {
  it('puts slots 1 to 6 on the keys and 7 to 12 on the same keys pressed twice', () => {
    const keys = stickerKeys(KITCHEN, PRESETS);
    expect(keys.map((k) => k.n)).toEqual([1, 2, 3, 4, 5, 6]);
    expect(keys.map((k) => k.name)).toEqual(['Jazz FM', '', 'Road Trip', 'Album', '', '']);
    expect(keys.map((k) => k.kind)).toEqual(['station', 'station', 'playlist', 'playlist', 'station', 'station']);
    expect(keys[0].twice).toEqual({ name: 'News', kind: 'station' });
    expect(keys[2].twice).toEqual({ name: 'Evening', kind: 'playlist' });
    expect(keys[1].twice).toBeNull();
  });

  it('leaves the second row off a speaker that does not keep one', () => {
    const oneRow = PRESETS.filter((p) => p.slot <= 6);
    expect(stickerKeys(OFFICE, oneRow).every((k) => k.twice === null)).toBe(true);
    // A store that already holds a row-2 key proves the speaker keeps them.
    expect(stickerKeys(OFFICE, PRESETS)[0].twice).toEqual({ name: 'News', kind: 'station' });
  });

  it('gives six empty keys for a speaker with nothing saved', () => {
    for (const presets of [[], null, undefined]) {
      expect(stickerKeys(KITCHEN, presets).map((k) => [k.n, k.name, k.twice])).toEqual([1, 2, 3, 4, 5, 6].map((n) => [n, '', null]));
    }
  });

  it('ignores a slot without a name', () => {
    expect(stickerKeys(KITCHEN, [{ slot: 2, name: '' }])[1].name).toBe('');
  });

  it('calls a Spotify key and a library album a playlist', () => {
    expect(presetKind({ type: 'spotify' })).toBe('playlist');
    expect(presetKind({ type: 'queue' })).toBe('playlist');
    expect(presetKind({ type: 'radio' })).toBe('station');
    expect(presetKind({})).toBe('station');
  });
});

describe('logoRequest', () => {
  it('hands a station to the logo lookup with its own art and its hosts', () => {
    const r = logoRequest(PRESETS[0]);
    expect(r.direct).toBe('https://jazz.example.com/logo.png');
    expect(r.lookup.fav).toBe('https://jazz.example.com/logo.png');
    expect(r.lookup.brand).toBe('jazz.example.com');
    expect(r.lookup.hosts).toContain('jazz.example.com');
  });

  it('takes only the stored cover for a Spotify key', () => {
    expect(logoRequest(PRESETS[1])).toEqual({ inline: '', direct: 'https://covers.example.com/road.jpg', lookup: null });
  });

  it('takes the first track cover for a library album', () => {
    expect(logoRequest(PRESETS[2]).lookup.fav).toBe('http://192.0.2.9:9790/cover.jpg');
  });

  it('unwraps art that went through the speaker art proxy and drops speaker-local art', () => {
    const real = 'https://jazz.example.com/logo.png';
    const wrapped = 'http://127.0.0.1:8888/art?u=' + btoa(real).replace(/=+$/, '').replace(/\+/g, '-').replace(/\//g, '_');
    expect(logoRequest({ type: 'radio', art: wrapped }).direct).toBe(real);
    expect(logoRequest({ type: 'radio', art: 'http://127.0.0.1:8888/icon.png' }).direct).toBe('');
  });

  it('skips an icon service entry of an older chain and uses a data URI as it is', () => {
    const r = logoRequest({ type: 'radio', art: 'https://icons.duckduckgo.com/ip3/example.com.ico|https://example.com/l.png' });
    expect(r.direct).toBe('https://example.com/l.png');
    expect(logoRequest({ type: 'radio', art: 'data:image/png;base64,AAAA' }).inline).toBe('data:image/png;base64,AAAA');
  });

  it('answers for a missing preset', () => {
    expect(logoRequest(null)).toEqual({ inline: '', direct: '', lookup: null });
  });
});

describe('fingerprint and the out-of-date marker', () => {
  beforeEach(() => forgetReadings());

  it('is equal for the same assignment and differs for a renamed, moved or new key', () => {
    const base = keysFingerprint(stickerKeys(KITCHEN, PRESETS));
    expect(keysFingerprint(stickerKeys(KITCHEN, PRESETS.slice().reverse()))).toBe(base);
    const renamed = PRESETS.map((p) => (p.slot === 1 ? { ...p, name: 'Jazz 24' } : p));
    const moved = PRESETS.map((p) => (p.slot === 1 ? { ...p, slot: 2 } : p));
    const twice = [...PRESETS, { slot: 8, name: 'Talk', type: 'radio' }];
    for (const other of [renamed, moved, twice]) expect(keysFingerprint(stickerKeys(KITCHEN, other))).not.toBe(base);
  });

  it('does not depend on the logo', () => {
    const keys = stickerKeys(KITCHEN, PRESETS);
    const withLogo = keys.map((k) => ({ ...k, logo: 'data:image/png;base64,AAAA' }));
    expect(keysFingerprint(withLogo)).toBe(keysFingerprint(keys));
  });

  it('marks nothing before the first sheet was saved', () => {
    const storage = fakeStorage();
    noteSpeakerKeys(KITCHEN, PRESETS, storage);
    expect(stickersStale()).toBe(false);
  });

  it('marks a speaker whose keys changed after printing, until it is printed again', () => {
    const storage = fakeStorage();
    rememberPrinted({ [speakerId(KITCHEN)]: keysFingerprint(stickerKeys(KITCHEN, PRESETS)) }, storage);
    noteSpeakerKeys(KITCHEN, PRESETS, storage);
    expect(stickersStale()).toBe(false);

    const changed = PRESETS.map((p) => (p.slot === 1 ? { ...p, name: 'Jazz 24' } : p));
    noteSpeakerKeys(KITCHEN, changed, storage);
    expect(stickersStale()).toBe(true);
    // Looking at another speaker that is unchanged does not clear it.
    noteSpeakerKeys(OFFICE, [], storage);
    expect(stickersStale()).toBe(true);

    rememberPrinted({ [speakerId(KITCHEN)]: keysFingerprint(stickerKeys(KITCHEN, changed)) }, storage);
    noteSpeakerKeys(KITCHEN, changed, storage);
    expect(stickersStale()).toBe(false);
  });

  it('clears the mark when the key goes back to what was printed', () => {
    const storage = fakeStorage();
    rememberPrinted({ [speakerId(KITCHEN)]: keysFingerprint(stickerKeys(KITCHEN, PRESETS)) }, storage);
    noteSpeakerKeys(KITCHEN, [], storage);
    expect(stickersStale()).toBe(true);
    noteSpeakerKeys(KITCHEN, PRESETS, storage);
    expect(stickersStale()).toBe(false);
  });

  it('keeps what was remembered for speakers that were not on the new sheet', () => {
    const storage = fakeStorage();
    rememberPrinted({ a: '1', b: '2' }, storage);
    rememberPrinted({ b: '3' }, storage);
    expect(printedFingerprints(storage)).toEqual({ a: '1', b: '3' });
  });

  it('survives storage that throws or holds rubbish', () => {
    expect(() => noteSpeakerKeys(KITCHEN, PRESETS, broken)).not.toThrow();
    expect(printedFingerprints(broken)).toEqual({});
    const storage = fakeStorage();
    storage.setItem('str.stickerPrinted', '[1,2');
    expect(printedFingerprints(storage)).toEqual({});
  });
});

describe('housing colour', () => {
  it('is white until chosen, dark for the Portable', () => {
    const storage = fakeStorage();
    expect(housingOf('a', storage, 'SoundTouch 10')).toBe('white');
    expect(housingOf('a', storage, 'SoundTouch 30')).toBe('white');
    expect(housingOf('a', storage, 'Wave SoundTouch')).toBe('white');
    expect(housingOf('a', storage)).toBe('white');
    expect(housingOf('a', storage, 'SoundTouch Portable')).toBe('dark');
    expect(housingOf('a', broken, 'SoundTouch 20')).toBe('white');
  });

  it('is what the user chose, per speaker', () => {
    const storage = fakeStorage();
    setHousing('a', 'dark', storage);
    expect(housingOf('a', storage, 'SoundTouch 20')).toBe('dark');
    expect(housingOf('b', storage, 'SoundTouch 20')).toBe('white');
    setHousing('p', 'white', storage);
    expect(housingOf('p', storage, 'SoundTouch Portable')).toBe('white');
    setHousing('a', 'white', storage);
    expect(housingOf('a', storage, 'SoundTouch 20')).toBe('white');
  });
});

describe('choosing the speakers', () => {
  it('has every speaker on the sheet until one is left off, and keeps that per speaker', () => {
    const storage = fakeStorage();
    expect(stickerChosen('a', storage)).toBe(true);
    setStickerChosen('a', false, storage);
    expect(stickerChosen('a', storage)).toBe(false);
    expect(stickerChosen('b', storage)).toBe(true);
    setStickerChosen('a', true, storage);
    expect(stickerChosen('a', storage)).toBe(true);
    // Blocked storage: everyone on the sheet, and no throw.
    expect(stickerChosen('a', broken)).toBe(true);
    expect(() => setStickerChosen('a', false, broken)).not.toThrow();
  });

  it('puts only the chosen speakers on the sheet, in their order', () => {
    const speakers = [
      { id: 'k', name: 'Kitchen', chosen: true },
      { id: 'l', name: 'Living room', chosen: false },
      { id: 'b', name: 'Bedroom' },
      { id: 'o', name: 'Office', chosen: true },
    ];
    expect(chosenSpeakers(speakers).map((sp) => sp.name)).toEqual(['Kitchen', 'Bedroom', 'Office']);
    expect(chosenSpeakers(speakers.map((sp) => ({ ...sp, chosen: false })))).toEqual([]);
    expect(chosenSpeakers(null)).toEqual([]);
  });

  it('leaves a left-off speaker out of the layout: no sticker and no remote sticker', () => {
    const measure = (text, { size }) => Array.from(String(text)).length * size * 0.5;
    const keys = [{ n: 1, name: 'Jazz FM', kind: 'station', logo: null, twice: null }];
    const speakers = ['Kitchen', 'Living room', 'Bedroom'].map((name, i) => ({
      id: String(i), name, model: 'SoundTouch 10', housing: 'white', keys, qr: 'data:image/png;base64,AAAA', chosen: i !== 1,
    }));
    const { pages } = layoutStickers(chosenSpeakers(speakers), { measure, texts: { remote: 'Remote' } });
    const pieces = pages.flatMap((pg) => pg.pieces);
    const remote = pieces.filter((p) => p.part === 'remote');
    const own = pieces.filter((p) => p.part !== 'remote');
    const textsOf = (list) => list.flatMap((p) => p.texts.map((x) => x.text));
    expect(remote).toHaveLength(2);
    expect(textsOf(remote)).toEqual(expect.arrayContaining(['Kitchen', 'Bedroom']));
    expect(textsOf(remote)).not.toContain('Living room');
    expect(textsOf(own)).toEqual(expect.arrayContaining(['Kitchen', 'Bedroom']));
    expect(textsOf(own)).not.toContain('Living room');
  });

  it('reads the choice for every speaker it collects', async () => {
    const storage = fakeStorage();
    setStickerChosen(speakerId(OFFICE), false, storage);
    const a = {
      GetPresets: async () => [], PhoneAddressFor: async () => null, PhoneQR: async () => 'data:image/png;base64,AAAA',
      ResolveStationLogo: async () => '', StickerImage: async () => '',
    };
    const { speakers } = await collectSpeakers([KITCHEN, OFFICE], a, storage);
    expect(speakers.map((sp) => [sp.name, sp.chosen])).toEqual([['Kitchen', true], ['Office', false]]);
    expect(chosenSpeakers(speakers).map((sp) => sp.name)).toEqual(['Kitchen']);
  });
});

describe('large text', () => {
  it('is on until unticked, is kept, and is on where storage is blocked', () => {
    const storage = fakeStorage();
    expect(largeTextOn(storage)).toBe(true);
    setLargeText(false, storage);
    expect(largeTextOn(storage)).toBe(false);
    setLargeText(true, storage);
    expect(largeTextOn(storage)).toBe(true);
    // A stored off still wins over the default.
    setLargeText(false, storage);
    expect(largeTextOn(storage)).toBe(false);
    expect(largeTextOn(broken)).toBe(true);
    expect(() => setLargeText(true, broken)).not.toThrow();
  });
});

describe('the one-time hint', () => {
  it('shows from the first saved preset until it is closed, then never again', () => {
    const storage = fakeStorage();
    expect(hintState(storage)).toBe('');
    offerHint(storage);
    expect(hintState(storage)).toBe('show');
    offerHint(storage);
    expect(hintState(storage)).toBe('show');
    finishHint(storage);
    expect(hintState(storage)).toBe('done');
    offerHint(storage);
    expect(hintState(storage)).toBe('done');
  });

  it('is not offered to someone who already used the stickers', () => {
    const storage = fakeStorage();
    finishHint(storage);
    offerHint(storage);
    expect(hintState(storage)).toBe('done');
  });

  it('stays away where nothing can be remembered', () => {
    offerHint(broken);
    expect(hintState(broken)).toBe('done');
  });

  describe('is offered by a save, whichever way the key was saved', () => {
    beforeEach(() => forgetReadings());
    const added = [...PRESETS, { slot: 2, name: 'Talk', type: 'radio', stream_url: 'https://stream.example.com/talk' }];

    it('not by the first reading of a speaker, nor by reading another speaker', () => {
      const storage = fakeStorage();
      noteSpeakerKeys(KITCHEN, PRESETS, storage);
      noteSpeakerKeys(OFFICE, [], storage);
      noteSpeakerKeys(KITCHEN, PRESETS, storage);
      expect(hintState(storage)).toBe('');
    });

    it('by a key that was filled, or plays something else, since the last reading', () => {
      const storage = fakeStorage();
      noteSpeakerKeys(KITCHEN, PRESETS, storage);
      noteSpeakerKeys(KITCHEN, added, storage);
      expect(hintState(storage)).toBe('show');

      forgetReadings();
      const other = fakeStorage();
      noteSpeakerKeys(KITCHEN, PRESETS, other);
      noteSpeakerKeys(KITCHEN, PRESETS.map((p) => (p.slot === 3 ? { ...p, uri: 'spotify:playlist:xyz' } : p)), other);
      expect(hintState(other)).toBe('show');
    });

    it('not by a rename', () => {
      const storage = fakeStorage();
      noteSpeakerKeys(KITCHEN, PRESETS, storage);
      noteSpeakerKeys(KITCHEN, PRESETS.map((p) => (p.slot === 1 ? { ...p, name: 'Jazz 24' } : p)), storage);
      expect(hintState(storage)).toBe('');
    });

    it('not by a key that was only cleared', () => {
      const storage = fakeStorage();
      noteSpeakerKeys(KITCHEN, added, storage);
      noteSpeakerKeys(KITCHEN, PRESETS, storage);
      expect(hintState(storage)).toBe('');
    });

    it('not again once it was closed', () => {
      const storage = fakeStorage();
      finishHint(storage);
      noteSpeakerKeys(KITCHEN, PRESETS, storage);
      noteSpeakerKeys(KITCHEN, added, storage);
      expect(hintState(storage)).toBe('done');
    });
  });
});

describe('collectSpeakers', () => {
  const QR = 'data:image/png;base64,QRQR';
  const LOGO = 'data:image/jpeg;base64,LOGO';
  const api = (over = {}) => ({
    GetPresets: vi.fn(async () => PRESETS),
    PhoneAddressFor: vi.fn(async (host, port) => ({ url: `http://kitchen.example.net:${port}/`, addressUrl: `http://${host}:${port}/` })),
    PhoneQR: vi.fn(async () => QR),
    ResolveStationLogo: vi.fn(async (fav) => fav),
    StickerImage: vi.fn(async () => LOGO),
    ...over,
  });

  it('reads the keys, the code for the proven address and the logos of a speaker', async () => {
    const a = api();
    const storage = fakeStorage();
    setHousing(speakerId(KITCHEN), 'white', storage);
    const { speakers, skipped } = await collectSpeakers([KITCHEN], a, storage);
    expect(skipped).toEqual([]);
    expect(speakers).toHaveLength(1);
    const sp = speakers[0];
    expect(sp).toMatchObject({ id: 'AABBCCDDEEFF', name: 'Kitchen', model: 'SoundTouch 20', housing: 'white', qr: QR });
    // The code carries the name the backend proved, not the bare address.
    expect(a.PhoneQR).toHaveBeenCalledWith('http://kitchen.example.net:8888/');
    expect(sp.keys.map((k) => k.logo)).toEqual([LOGO, null, LOGO, LOGO, null, null]);
    expect(sp.keys.every((k) => !('preset' in k))).toBe(true);
    // The Spotify cover goes straight to the fetch, a station through the lookup first.
    expect(a.StickerImage).toHaveBeenCalledWith('https://covers.example.com/road.jpg');
    expect(a.ResolveStationLogo).toHaveBeenCalledWith('https://jazz.example.com/logo.png', 'jazz.example.com', expect.any(Array), true);
  });

  it('takes a cover the lookup already returned as a data URI without fetching it', async () => {
    const a = api({ ResolveStationLogo: vi.fn(async () => 'data:image/jpeg;base64,LAN') });
    const { speakers } = await collectSpeakers([{ ...KITCHEN }], a, fakeStorage());
    expect(speakers[0].keys[3].logo).toBe('data:image/jpeg;base64,LAN');
  });

  it('walks the lookup chain and falls back to the letter tile', async () => {
    const a = api({
      ResolveStationLogo: vi.fn(async () => 'https://a.example.com/x.png|https://b.example.com/y.png'),
      StickerImage: vi.fn(async (u) => (u === 'https://b.example.com/y.png' ? LOGO : '')),
    });
    const { speakers } = await collectSpeakers([KITCHEN], a, fakeStorage());
    expect(speakers[0].keys[0].logo).toBe(LOGO);
    // The Spotify cover could not be fetched: no picture, the tile shows the symbol.
    expect(speakers[0].keys[2].logo).toBeNull();
  });

  it('keeps the sheet when a logo call throws', async () => {
    const a = api({
      ResolveStationLogo: vi.fn(async () => { throw new Error('down'); }),
      StickerImage: vi.fn(async () => { throw new Error('down'); }),
    });
    const { speakers } = await collectSpeakers([KITCHEN], a, fakeStorage());
    expect(speakers[0].keys.every((k) => k.logo === null)).toBe(true);
  });

  it('refuses anything from the fetch that is not an image data URI', async () => {
    const a = api({ StickerImage: vi.fn(async () => 'https://example.com/x.png') });
    const { speakers } = await collectSpeakers([KITCHEN], a, fakeStorage());
    expect(speakers[0].keys[0].logo).toBeNull();
  });

  it('skips a speaker that does not answer and names it, without failing the rest', async () => {
    const a = api({ GetPresets: vi.fn(async (host) => { if (host === OFFICE.host) throw new Error('timeout'); return PRESETS; }) });
    const { speakers, skipped } = await collectSpeakers([KITCHEN, OFFICE], a, fakeStorage());
    expect(speakers.map((s) => s.name)).toEqual(['Kitchen']);
    expect(skipped).toEqual(['Office']);
  });

  it('skips a speaker without a code, an offline one unasked, and never a Bose original', async () => {
    const a = api({ PhoneQR: vi.fn(async (url) => { if (url.includes(':17008')) throw new Error('no'); return QR; }) });
    const boxes = [
      KITCHEN,
      { ...OFFICE, port: 17008 },
      { host: '192.0.2.3', friendlyName: 'Den', kind: 'STR', offline: true },
      { host: '192.0.2.4', friendlyName: 'Stock', kind: 'stock' },
    ];
    const { speakers, skipped } = await collectSpeakers(boxes, a, fakeStorage());
    expect(speakers.map((s) => s.name)).toEqual(['Kitchen']);
    expect(skipped).toEqual(['Office', 'Den']);
    expect(a.GetPresets).not.toHaveBeenCalledWith('192.0.2.3', expect.anything());
    expect(a.GetPresets).not.toHaveBeenCalledWith('192.0.2.4', expect.anything());
  });
});

// #2560: "only presets 1-6 when all 12 are assigned" on a Wave SoundTouch.
// Keys 11 to 66 are the six keys pressed twice: they print on the same sticker,
// as the "11" line under each key's name, on every model's sticker and on the
// remote sticker, never on a page of their own.
describe('keys pressed twice on the sheet (#2560)', () => {
  const measure = (text, { size }) => Array.from(String(text)).length * size * 0.5;
  const NAMES = ['BBC Radio 1', 'Rock FM', 'NPR News', 'Jazz24', 'Radio Paradise', 'FIP',
    'Radio Swiss Jazz', 'Deutschlandfunk', 'KEXP', 'Classic FM', 'WDR 2', 'SWR3'];
  const TWELVE = NAMES.map((name, i) => ({ slot: i + 1, name, type: 'radio', stream_url: `https://stream.example.com/${i + 1}` }));
  const api = (presets) => ({
    GetPresets: async () => presets,
    PhoneAddressFor: async () => null,
    PhoneQR: async () => 'data:image/png;base64,AAAA',
    ResolveStationLogo: async () => '',
    StickerImage: async () => '',
  });
  const MODELS = ['Wave SoundTouch', 'Wave SoundTouch music system IV', 'SoundTouch 300', 'SoundTouch 10', 'SoundTouch 20', 'SoundTouch 30', 'SoundTouch Portable'];

  for (const model of MODELS) {
    for (const large of [false, true]) {
      it(`prints all twelve on the ${model} sticker and its remote sticker${large ? ' in large text' : ''}`, async () => {
        // An agent that keeps both rows; the Wave's record as discovery has it.
        const box = { host: '192.0.2.7', port: 8888, deviceID: 'device-id-here', friendlyName: 'Wave', model, kind: 'STR', presetRows: '2' };
        const { speakers } = await collectSpeakers([box], api(TWELVE), fakeStorage());
        expect(speakers[0].keys.map((k) => [k.name, k.twice && k.twice.name])).toEqual(NAMES.slice(0, 6).map((n, i) => [n, NAMES[i + 6]]));
        const { pages } = layoutStickers(speakers, { measure, large, texts: { remote: 'Remote' } });
        const pieces = pages.flatMap((pg) => pg.pieces);
        for (const part of [pieces.filter((p) => p.part !== 'remote'), pieces.filter((p) => p.part === 'remote')]) {
          const texts = part.flatMap((p) => p.texts.map((x) => x.text)).join(' ');
          // A long name may be cut with an ellipsis in a narrow cell; it is there.
          for (const name of NAMES) expect(texts).toContain(name.slice(0, 10));
          expect(part.flatMap((p) => p.texts).filter((x) => /^([1-6])\1$/.test(x.text))).toHaveLength(6);
        }
      });
    }
  }

  it('the dialog says where they are while a speaker on the sheet has one', async () => {
    const { speakers } = await collectSpeakers([KITCHEN, OFFICE], {
      ...api([]),
      GetPresets: async (host) => (host === KITCHEN.host ? TWELVE : TWELVE.slice(0, 6)),
    }, fakeStorage());
    expect(sheetHasTwice(speakers)).toBe(true);
    // Only the speaker without keys pressed twice on the sheet: no note.
    expect(sheetHasTwice(speakers.map((sp) => ({ ...sp, chosen: sp.name !== 'Kitchen' })))).toBe(false);
    expect(sheetHasTwice([])).toBe(false);
    expect(sheetHasTwice(null)).toBe(false);
    // A key that holds something only when pressed twice counts too.
    const onlyTwice = await collectSpeakers([KITCHEN], api([{ slot: 8, name: 'News', type: 'radio' }]), fakeStorage());
    expect(sheetHasTwice(onlyTwice.speakers)).toBe(true);
  });
});

describe('only what changed since the last sheet', () => {
  beforeEach(() => forgetReadings());

  const LOGO = 'data:image/png;base64,AAAA';
  const OTHER_LOGO = 'data:image/png;base64,BBBB';
  const all = () => true;
  // A speaker as the dialog has it: its keys with their logos resolved.
  const sp = (box, presets, logos = {}) => ({
    id: speakerId(box), name: box.friendlyName, model: box.model, housing: 'white', chosen: true, qr: LOGO,
    keys: stickerKeys(box, presets).map(({ preset: _preset, ...k }) => ({ ...k, logo: logos[k.n] || null })),
  });
  const printed = (sheet, storage, drawn = all) => {
    const rec = printedRecord(sheet, drawn);
    rememberPrinted(rec.fingerprints, storage, rec.looks);
  };
  const rename = (slot, name) => PRESETS.map((p) => (p.slot === slot ? { ...p, name } : p));

  it('describes a key by what its cell shows: the logo when it is painted, else the list symbol or the letter', () => {
    const k = { n: 3, name: 'Road Trip', kind: 'playlist', logo: LOGO, twice: { name: 'Evening', kind: 'playlist' } };
    const look = keyLook(k, all);
    expect(look[0]).toBe('Road Trip');
    expect(look[1]).toMatch(/^logo:/);
    expect(look.slice(2)).toEqual(['Evening', 'list']);
    // A logo that does not decode prints as the list symbol, a station's as its letter.
    expect(keyLook(k, () => false)[1]).toBe('list');
    expect(keyLook({ ...k, kind: 'station' }, () => false)[1]).toBe('letter');
    expect(keyLook({ ...k, logo: OTHER_LOGO }, all)[1]).not.toBe(look[1]);
    expect(keyLook({ n: 2, name: '', kind: 'station', logo: null, twice: null }, all)).toEqual(['', 'letter', '', '']);
  });

  it('is not offered before a sheet was saved', () => {
    const storage = fakeStorage();
    const kitchen = sp(KITCHEN, rename(1, 'Jazz 24'));
    expect(changedKeys(kitchen, all, storage)).toBeNull();
    expect(changedPlan([kitchen], all, storage)).toEqual({ offered: false, count: 0, sheet: [] });
  });

  it('is not offered when nothing changed since the sheet', () => {
    const storage = fakeStorage();
    const kitchen = sp(KITCHEN, PRESETS, { 1: LOGO });
    printed([kitchen], storage);
    expect(changedKeys(kitchen, all, storage).keys).toEqual([]);
    expect(changedPlan([kitchen], all, storage).offered).toBe(false);
  });

  it('is never offered for a sheet saved by a version that kept only the fingerprint', () => {
    const storage = fakeStorage();
    // What earlier versions remembered: the fingerprint and nothing per key.
    rememberPrinted({ [speakerId(KITCHEN)]: keysFingerprint(stickerKeys(KITCHEN, PRESETS)) }, storage);
    const kitchen = sp(KITCHEN, rename(1, 'Jazz 24'));
    expect(printedLooks(kitchen.id, storage)).toBeNull();
    expect(changedPlan([kitchen], all, storage).offered).toBe(false);
    // Nor when such a version saved a sheet again after this one: its
    // fingerprint no longer matches the one kept with the keys.
    printed([sp(KITCHEN, PRESETS)], storage);
    expect(printedLooks(kitchen.id, storage)).not.toBeNull();
    rememberPrinted({ [kitchen.id]: keysFingerprint(kitchen.keys) }, storage);
    expect(printedLooks(kitchen.id, storage)).toBeNull();
  });

  it('ignores what it cannot read', () => {
    const storage = fakeStorage();
    printed([sp(KITCHEN, PRESETS)], storage);
    storage.setItem('str.stickerPrintedKeys', JSON.stringify({ [speakerId(KITCHEN)]: { v: 1, fp: printedFingerprints(storage)[speakerId(KITCHEN)], keys: [['a']] } }));
    expect(printedLooks(speakerId(KITCHEN), storage)).toBeNull();
    storage.setItem('str.stickerPrintedKeys', '{not json');
    expect(printedLooks(speakerId(KITCHEN), storage)).toBeNull();
    expect(changedPlan([sp(KITCHEN, PRESETS)], all, broken).offered).toBe(false);
  });

  it('finds exactly the keys whose cell would print differently', () => {
    const storage = fakeStorage();
    printed([sp(KITCHEN, PRESETS, { 1: LOGO, 3: LOGO })], storage);
    // Key 1 renamed, key 2 filled, key 3 another cover; the rest unchanged
    // but read in another order.
    const now = [...rename(1, 'Jazz 24'), { slot: 2, name: 'Talk', type: 'radio' }].reverse();
    const ch = changedKeys(sp(KITCHEN, now, { 1: LOGO, 3: OTHER_LOGO }), all, storage);
    expect(ch.keys).toEqual([1, 2, 3]);
  });

  it('does not count a change the sticker does not show', () => {
    const storage = fakeStorage();
    printed([sp(KITCHEN, PRESETS, { 1: LOGO })], storage);
    // Another stream behind the same name and logo prints the same cell.
    const now = PRESETS.map((p) => (p.slot === 1 ? { ...p, stream_url: 'https://other.example.com/jazz' } : p));
    expect(changedKeys(sp(KITCHEN, now, { 1: LOGO }), all, storage).keys).toEqual([]);
  });

  it('does not count a logo that cannot be loaded now: that says nothing about the picture', () => {
    const storage = fakeStorage();
    printed([sp(KITCHEN, PRESETS, { 1: LOGO })], storage);
    expect(changedKeys(sp(KITCHEN, PRESETS, { 1: LOGO }), () => false, storage).keys).toEqual([]);
    expect(changedKeys(sp(KITCHEN, PRESETS), all, storage).keys).toEqual([]);
    // The rest of such a key is still compared.
    expect(changedKeys(sp(KITCHEN, rename(1, 'Jazz 24')), all, storage).keys).toEqual([1]);
  });

  it('counts a logo that loads now where the last sheet printed the letter', () => {
    const storage = fakeStorage();
    // The logo did not load when the sheet was saved: the letter was printed.
    printed([sp(KITCHEN, PRESETS, { 1: LOGO })], storage, () => false);
    expect(changedKeys(sp(KITCHEN, PRESETS, { 1: LOGO }), all, storage).keys).toEqual([1]);
  });

  it('compares a key with nothing to look up by its letter or list symbol', () => {
    const storage = fakeStorage();
    // A Spotify key without a cover has no picture to load: its symbol is certain.
    // Printed as a station whose logo did not load: its letter.
    const asStation = PRESETS.map((p) => (p.slot === 3 ? { ...p, type: 'radio', uri: '', art: '' } : p));
    printed([sp(KITCHEN, asStation)], storage, () => false);
    const bare = PRESETS.map((p) => (p.slot === 3 ? { ...p, art: '' } : p));
    expect(changedKeys(sp(KITCHEN, bare), all, storage).keys).toEqual([3]);
    // The keys view knows it too, without any logo.
    expect(changedKeys({ id: speakerId(KITCHEN), keys: stickerKeys(KITCHEN, bare) }, undefined, storage).keys).toEqual([3]);
  });

  describe('the out-of-date marker agrees with the button', () => {
    it('lights for a logo that changed, once the dialog has seen it, and stays lit in the keys view', () => {
      const storage = fakeStorage();
      printed([sp(KITCHEN, PRESETS, { 1: LOGO })], storage);
      // The keys view has no logos: it cannot know yet.
      noteSpeakerKeys(KITCHEN, PRESETS, storage);
      expect(stickersStale()).toBe(false);
      const plan = checkSheet([sp(KITCHEN, PRESETS, { 1: OTHER_LOGO })], all, storage);
      expect(plan.count).toBe(1);
      expect(stickersStale()).toBe(true);
      noteSpeakerKeys(KITCHEN, PRESETS, storage);
      expect(stickersStale()).toBe(true);
    });

    it('stays dark for a logo that could not be loaded, as the button does not count it', () => {
      const storage = fakeStorage();
      printed([sp(KITCHEN, PRESETS, { 1: LOGO })], storage);
      checkSheet([sp(KITCHEN, PRESETS, { 1: OTHER_LOGO })], all, storage);
      expect(stickersStale()).toBe(true);
      // The next check cannot load it: unknown again, for both.
      const plan = checkSheet([sp(KITCHEN, PRESETS, { 1: OTHER_LOGO })], () => false, storage);
      expect(plan.offered).toBe(false);
      expect(stickersStale()).toBe(false);
      noteSpeakerKeys(KITCHEN, PRESETS, storage);
      expect(stickersStale()).toBe(false);
    });

    it('never lights while the button would count no key, also where the fingerprint differs', () => {
      const storage = fakeStorage();
      printed([sp(KITCHEN, PRESETS, { 1: LOGO })], storage);
      // A station turned into a library album under the same name and logo:
      // another fingerprint, the same cell.
      const now = PRESETS.map((p) => (p.slot === 1 ? { ...p, type: 'queue' } : p));
      expect(keysFingerprint(stickerKeys(KITCHEN, now))).not.toBe(printedFingerprints(storage)[speakerId(KITCHEN)]);
      const plan = checkSheet([sp(KITCHEN, now, { 1: LOGO })], all, storage);
      expect(plan.offered).toBe(false);
      expect(stickersStale()).toBe(false);
      noteSpeakerKeys(KITCHEN, now, storage);
      expect(stickersStale()).toBe(false);
    });

    it('lights in the keys view for a renamed key, with the button counting it', () => {
      const storage = fakeStorage();
      printed([sp(KITCHEN, PRESETS, { 1: LOGO })], storage);
      const now = [...PRESETS, { slot: 2, name: 'Talk', type: 'radio' }];
      noteSpeakerKeys(KITCHEN, now, storage);
      expect(stickersStale()).toBe(true);
      expect(checkSheet([sp(KITCHEN, now, { 1: LOGO })], all, storage).count).toBe(1);
      expect(stickersStale()).toBe(true);
    });

    it('keeps the fingerprint for a sheet saved by an earlier version, and leaves unticked speakers alone', () => {
      const storage = fakeStorage();
      rememberPrinted({ [speakerId(KITCHEN)]: keysFingerprint(stickerKeys(KITCHEN, PRESETS)) }, storage);
      const now = PRESETS.map((p) => (p.slot === 1 ? { ...p, type: 'queue' } : p));
      noteSpeakerKeys(KITCHEN, now, storage);
      expect(stickersStale()).toBe(true);
      // Not on the sheet: no logos were loaded for it, its marker stays.
      checkSheet([{ ...sp(KITCHEN, now, { 1: LOGO }), chosen: false }], all, storage);
      expect(stickersStale()).toBe(true);
      // On the sheet: still the fingerprint, the button is not offered.
      expect(checkSheet([sp(KITCHEN, now, { 1: LOGO })], all, storage).offered).toBe(false);
      expect(stickersStale()).toBe(true);
    });
  });

  it('puts only the speakers with a changed key on the sheet, their remote sticker only when a name changed', () => {
    const storage = fakeStorage();
    const DEN = { ...OFFICE, deviceID: 'den', friendlyName: 'Den' };
    printed([sp(KITCHEN, PRESETS, { 1: LOGO }), sp(OFFICE, []), sp(DEN, [])], storage);
    const renamed = sp(KITCHEN, rename(3, 'Long Drive'), { 1: LOGO });
    const den = sp(DEN, [{ slot: 2, name: 'Jazz', type: 'radio' }]);
    let plan = changedPlan([renamed, sp(OFFICE, []), den], all, storage);
    expect(plan.sheet.map((s) => [s.name, s.changed, s.remote, s.keysOnly])).toEqual([['Kitchen', [3], true, true], ['Den', [2], true, true]]);
    expect(plan.count).toBe(2);
    expect(plan.offered).toBe(true);
    // Only a new logo: the key sticker again, not the remote sticker, which
    // shows no logos.
    plan = changedPlan([sp(KITCHEN, PRESETS, { 1: OTHER_LOGO })], all, storage);
    expect(plan.sheet.map((s) => [s.changed, s.remote])).toEqual([[[1], false]]);
    // A speaker left off the sheet is not on this one either.
    expect(changedPlan([{ ...renamed, chosen: false }], all, storage).offered).toBe(false);
  });

  it('is up to date after the sheet of only what changed was saved, and the marker clears', () => {
    const storage = fakeStorage();
    const office = sp(OFFICE, [{ slot: 1, name: 'News', type: 'radio' }]);
    printed([sp(KITCHEN, PRESETS, { 1: LOGO }), office], storage);
    const changed = rename(1, 'Jazz 24');
    noteSpeakerKeys(KITCHEN, changed, storage);
    expect(stickersStale()).toBe(true);
    const now = [sp(KITCHEN, changed, { 1: LOGO }), office];
    const plan = changedPlan(now, all, storage);
    expect(plan.sheet.map((s) => s.id)).toEqual([speakerId(KITCHEN)]);
    const officeLooks = printedLooks(office.id, storage);
    // What the dialog does once that sheet is saved.
    printed(plan.sheet, storage);
    expect(changedPlan(now, all, storage).offered).toBe(false);
    expect(printedLooks(office.id, storage)).toEqual(officeLooks);
    noteSpeakerKeys(KITCHEN, changed, storage);
    expect(stickersStale()).toBe(false);
  });

  it('lays out only the key stickers and the remote stickers that changed', () => {
    const measure = (text, { size }) => String(text).length * size * 0.5;
    const storage = fakeStorage();
    printed([sp(KITCHEN, PRESETS, { 1: LOGO }), sp(OFFICE, [{ slot: 1, name: 'News', type: 'radio' }])], storage);
    const plan = changedPlan([sp(KITCHEN, PRESETS, { 1: OTHER_LOGO }), sp(OFFICE, [{ slot: 1, name: 'Talk', type: 'radio' }])], all, storage);
    for (const large of [false, true]) {
      const { pages } = layoutStickers(plan.sheet, { measure, large, texts: { instruction: 'Cut', control: '100 mm' } });
      const pieces = pages.flatMap((p) => p.pieces).map((p) => [plan.sheet[p.speaker].name, p.part]);
      // Kitchen: a new logo, so its sticker but not its remote sticker.
      // Office: a new name, so both arcs (one sticker) and its remote
      // sticker, never its code piece.
      expect(pieces).toEqual([['Kitchen', 'main'], ['Office', 'back'], ['Office', 'front'], ['Office', 'remote']]);
      expect(pages.every((p) => p.guide.length === 0)).toBe(true);
    }
  });
});
