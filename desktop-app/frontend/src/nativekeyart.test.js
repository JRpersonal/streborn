// A playing Deezer key flickered without end (user mail 2026-12-22, Windows
// app 1.21 and 1.22, a Deezer playlist on key 1 of an ST10): its tile kept
// switching between the letter tile and the running track's cover.
//
// The chain: a native-service key (type "native": Deezer, Pandora,
// iHeartRadio) saved without art was lit, so renderPresets adopted the
// speaker's <art>, the RUNNING track's cover, and tried to save it on the key.
// setPresetIfUnchanged refuses a native key (SetPreset is radio-only and would
// flatten it), but adopted the store it had just re-read and redrew the grid,
// where the key had no art again, so the adopt and the refused save ran again,
// round after round. Each round rebuilt the tile's <img>, which starts on the
// letter tile until ResolveStationLogo answers.
//
// Three fixes, pinned here; the browser run is
// e2e/specs/desktop-native-key-art.spec.mjs.
import { describe, it, expect } from 'vitest';
import { shouldAdoptPresetArt } from './utils.js';
import { keyLogoKeeper } from './keylogokeep.js';
import { srcOf } from './test/source.js';

const TRACK_COVER = 'https://cdn.example/track-cover.jpg';
const deezerKey = { slot: 1, type: 'native', name: 'Christmas Top 100', stream_url: '', source: 'Deezer', art: '',
  native: { source: 'DEEZER', location: 'playlist:1234567', type: 'playlist' } };
const pandoraKey = { slot: 5, type: 'native', name: 'Shuffle', stream_url: '', source: 'Pandora',
  native: { source: 'PANDORA', location: 'shuffle', type: 'stationurl' } };

describe('a native-service key never takes the playing cover', () => {
  it('a Deezer key without art does not adopt the running track cover', () => {
    expect(shouldAdoptPresetArt(TRACK_COVER, deezerKey)).toBe(false);
  });
  it('nor does a Pandora or iHeartRadio key', () => {
    expect(shouldAdoptPresetArt(TRACK_COVER, pandoraKey)).toBe(false);
    expect(shouldAdoptPresetArt(TRACK_COVER, { ...pandoraKey, source: 'iHeartRadio' })).toBe(false);
  });
  it('a radio key without a logo still adopts the station logo', () => {
    expect(shouldAdoptPresetArt('https://logo.example/station.png', { slot: 2, type: 'radio', art: '' })).toBe(true);
  });
});

describe('a refused metadata write does not redraw the keys', () => {
  it('returns before adopting the fresh list when the key is unchanged but not writable', () => {
    const guard = srcOf('setPresetIfUnchanged');
    const early = guard.indexOf('if (same && flattenable) return false;');
    expect(early, 'the early return for an unchanged, unwritable key is gone').toBeGreaterThan(-1);
    expect(early).toBeLessThan(guard.indexOf('renderPresets()'));
    expect(early).toBeLessThan(guard.indexOf('SetPreset('));
  });
});

// A fake <img>: replaceWith records what took its place.
const fakeImg = (name) => ({ name, replacedBy: null, replaceWith(other) { this.replacedBy = other; } });

describe('keyLogoKeeper', () => {
  it('keeps the element of an unchanged picture across a redraw', () => {
    const keep = keyLogoKeeper();
    const first = fakeImg('first');
    expect(keep.place(1, '<img a>', first)).toBe(first);
    const second = fakeImg('second');
    expect(keep.place(1, '<img a>', second)).toBe(first);
    expect(second.replacedBy).toBe(first);
    // And on the draw after that, still the first one.
    const third = fakeImg('third');
    expect(keep.place(1, '<img a>', third)).toBe(first);
    expect(third.replacedBy).toBe(first);
  });

  it('takes the new element when the picture changed, and keeps that one next', () => {
    const keep = keyLogoKeeper();
    const first = fakeImg('first');
    keep.place(1, '<img a>', first);
    const changed = fakeImg('changed');
    expect(keep.place(1, '<img b>', changed)).toBe(changed);
    expect(changed.replacedBy).toBe(null);
    const again = fakeImg('again');
    expect(keep.place(1, '<img b>', again)).toBe(changed);
  });

  it('never hands one key the picture of another', () => {
    const keep = keyLogoKeeper();
    const one = fakeImg('one');
    keep.place(1, '<img a>', one);
    const two = fakeImg('two');
    expect(keep.place(2, '<img a>', two)).toBe(two);
    expect(two.replacedBy).toBe(null);
  });

  it('passes a tile without a picture through', () => {
    expect(keyLogoKeeper().place(1, '<img a>', null)).toBe(null);
  });

  it('is what the key grid draws its pictures through', () => {
    expect(srcOf('renderPresets')).toContain("keyLogos.place(i, logo, div.querySelector('img.preset-logo'))");
  });
});
