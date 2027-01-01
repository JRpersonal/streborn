// A Spotify key saved while the speaker plays through its OWN Spotify entry
// (the one without "(STR)") stores fine, and is played later with the login the
// (STR) entry holds. The speaker cannot say which account plays on its own
// entry (its now-playing names only "SpotifyConnectUserName"), so a key could
// end up on another household account than the one that started the playlist
// without anybody noticing (#2676). The save is not blocked, because for an
// account Spotify refuses on the (STR) entry it is the only way to get a
// playlist onto a key; the save says which login the key plays with instead.
import { describe, it, expect } from 'vitest';
import { readFileSync } from 'fs';
import { fileURLToPath } from 'url';
import { dirname, join } from 'path';
import { ownEntrySaveNote } from './spotifykeyblock.js';
import { spotifyPlaysOnOwnEntry } from './utils.js';

const here = dirname(fileURLToPath(import.meta.url));
const bundleDir = join(here, 'i18n', 'bundles');
const nativeLoc = '/playback/container/' + btoa('spotify:playlist:1olnmZsYtBu0DuIldoHD5a');
const engineLoc = 'http://192.0.2.1:8888/spotify/stream.ogg';

describe('spotifyPlaysOnOwnEntry', () => {
  it('is the speaker own entry for source SPOTIFY with a container location', () => {
    expect(spotifyPlaysOnOwnEntry('SPOTIFY', nativeLoc)).toBe(true);
  });
  it('is not for STR engine stream', () => {
    expect(spotifyPlaysOnOwnEntry('UPNP', engineLoc)).toBe(false);
  });
  it('is not for a radio station', () => {
    expect(spotifyPlaysOnOwnEntry('LOCAL_INTERNET_RADIO', 'http://radio.example/stream')).toBe(false);
  });
});

describe('ownEntrySaveNote', () => {
  it('names the (STR) login the key plays with', () => {
    const n = ownEntrySaveNote({ ownEntry: true, account: '31usufabcdefghijklmnopqr', label: 'Account 31usuf\u2026', notice: 'none' });
    expect(n).toEqual({ key: 'preset.spotifyKeyOwnEntryNamed', params: { account: 'Account 31usuf\u2026' } });
  });
  it('says it without a name when none can be shown', () => {
    expect(ownEntrySaveNote({ ownEntry: true, account: 'x', label: '', notice: 'none' }))
      .toEqual({ key: 'preset.spotifyKeyOwnEntry', params: {} });
  });
  it('stays out of a save from the (STR) entry', () => {
    expect(ownEntrySaveNote({ ownEntry: false, account: 'x', label: 'x', notice: 'none' })).toBeNull();
  });
  it('stays out when the key has no login at all', () => {
    expect(ownEntrySaveNote({ ownEntry: true, account: '', label: '', notice: 'none' })).toBeNull();
  });
  it('gives way to a warning, takes the place of the plan hint', () => {
    expect(ownEntrySaveNote({ ownEntry: true, account: 'x', label: 'x', notice: 'needs-premium' })).toBeNull();
    expect(ownEntrySaveNote({ ownEntry: true, account: 'x', label: 'x', notice: 'plan-unknown' })).not.toBeNull();
  });
});

describe('the note in every language', () => {
  const files = ['ar', 'da', 'de', 'en', 'es', 'fi', 'fr', 'it', 'ja', 'lt', 'lv', 'nb', 'nl', 'pl', 'cs', 'pt-BR', 'sv', 'tr', 'uk', 'zh-Hans', 'zh-Hant'];
  for (const lang of files) {
    it(lang, () => {
      const b = JSON.parse(readFileSync(join(bundleDir, `${lang}.json`), 'utf8'));
      expect(b['preset.spotifyKeyOwnEntryNamed']).toContain('{{account}}');
      expect(b['preset.spotifyKeyOwnEntryNamed']).toContain('(STR)');
      expect(b['preset.spotifyKeyOwnEntry']).toContain('(STR)');
      expect(b['preset.spotifyKeyOwnEntry']).not.toContain('{{');
    });
  }
});

describe('the phone page says it too', () => {
  const html = readFileSync(join(here, '..', '..', '..', 'internal', 'webui', 'assets', 'index.html'), 'utf8');
  it('reads the entry before the save and shows the note after it', () => {
    const fn = html.slice(html.indexOf('async function saveHeldSlot('));
    const body = fn.slice(0, fn.indexOf('\n}\n'));
    expect(body.indexOf('spotifyPlaysOnOwnEntry(src, loc)')).toBeGreaterThan(-1);
    expect(body.indexOf('spotifyPlaysOnOwnEntry(src, loc)')).toBeLessThan(body.indexOf("putPresetSlot(slot, body, '?save=live')"));
    expect(body).toContain('ownEntrySaveNote(ownEntry, body.account)');
  });
  it('carries the note in all 21 languages', () => {
    expect((html.match(/spOwnEntryNamed:"[^"]*\{account\}[^"]*"/g) || []).length).toBe(21);
    expect((html.match(/spOwnEntry:"[^"]*\(STR\)[^"]*"/g) || []).length).toBe(21);
  });
});
