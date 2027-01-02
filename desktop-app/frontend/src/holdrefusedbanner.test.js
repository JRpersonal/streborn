// The "could not be kept" banner used to give Spotify advice for every
// refused long press, also on a speaker playing radio (#1217). The Spotify
// sentence now only shows when Spotify was playing.
import { describe, it, expect } from 'vitest';
import { holdRefusedBannerKey, holdRefusedLines, holdRefusedText } from './utils.js';
import { t, setLocale } from './i18n/index.js';

describe('hold refused banner text', () => {
  it('gives the Spotify advice only for a Spotify hold', () => {
    expect(holdRefusedBannerKey('SPOTIFY')).toBe('speaker.holdRefusedBanner');
    expect(holdRefusedBannerKey('spotify')).toBe('speaker.holdRefusedBanner');
  });

  it('states the refusal plainly for any other source', () => {
    setLocale('en');
    for (const src of ['LOCAL_INTERNET_RADIO', 'UPNP', 'TUNEIN', '', undefined]) {
      expect(holdRefusedBannerKey(src)).toBe('speaker.holdRefusedBannerGeneric');
    }
    const text = t(holdRefusedBannerKey('LOCAL_INTERNET_RADIO'), { name: 'Kitchen', slot: '6' });
    expect(text).toContain('key 6');
    expect(text).not.toContain('Spotify');
  });

  it('adds the key that already holds the station, where the speaker says it', () => {
    setLocale('en');
    const radio = { name: 'Kitchen', source: 'LOCAL_INTERNET_RADIO', slot: '3' };
    const plain = t('speaker.holdRefusedBannerGeneric', { name: 'Kitchen', slot: '3' });
    expect(holdRefusedText({ ...radio, onKey: '1' })).toBe(`${plain} This station is already on key 1.`);
    expect(holdRefusedText({ ...radio, onKey: '12' })).toContain('already on key 6 (twice).');
    // An older agent says nothing; a folder is no station.
    for (const onKey of [undefined, '', '0']) expect(holdRefusedText({ ...radio, onKey })).toBe(plain);
    expect(holdRefusedText({ ...radio, source: 'UPNP', onKey: '1' })).toBe(plain);
  });
});

describe('several speakers with a refused long press', () => {
  const box = (name, slot, onKey) => ({ name, holdRefusedSource: 'LOCAL_INTERNET_RADIO', holdRefusedSlot: slot, holdRefusedOnKey: onKey });
  const lines = (...boxes) => { setLocale('en'); return holdRefusedLines(boxes, (b) => b.name); };

  it('says of each speaker only what is true for it', () => {
    const out = lines(box('Kitchen', '3', '1'), box('Bedroom', '5', '2'), box('Hall', '3'));
    expect(out).toHaveLength(3);
    expect(out[0]).toMatch(/^Kitchen: .*key 3 .*already on key 1\.$/);
    expect(out[1]).toMatch(/^Bedroom: .*key 5 .*already on key 2\.$/);
    expect(out[2]).toMatch(/^Hall: .*key 3 /);
    expect(out[2]).not.toContain('already on');
  });

  it('names speakers with the same message together', () => {
    const out = lines(box('Kitchen', '3', '1'), box('Hall', '3', '1'));
    expect(out).toHaveLength(1);
    expect(out[0]).toMatch(/^Kitchen, Hall: /);
  });
});
