// Discussion #2434: the speaker agent refuses a Spotify key that no account on
// the speaker could play, before anything is stored. The app says what to do,
// in the key's line (UI 2.0) or the error dialog (current layout), never
// "saved".
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const api = vi.hoisted(() => ({
  LogSpotifySaveGate: vi.fn(),
  MovePreset: vi.fn(),
  RadioVote: vi.fn(),
  SaveLibraryPreset: vi.fn(),
  SaveNativePreset: vi.fn(),
  SavePlayingPreset: vi.fn(),
  SaveQueuePreset: vi.fn(),
  SaveSpotifyPreset: vi.fn(),
  SetPreset: vi.fn(),
  SpotifyNowPlaying: vi.fn(),
}));
const ui = vi.hoisted(() => ({ showToast: vi.fn(), showError: vi.fn(), confirmWarn: vi.fn() }));

vi.mock('../../api.js', () => api);
vi.mock('./status.js', () => ({ refreshStatus: async () => {} }));
vi.mock('./presets.js', () => ({ loadPresets: async () => {}, decodeProxyUrl: (u) => u }));
vi.mock('../../utils.js', async (importOriginal) => ({
  ...(await importOriginal()),
  showToast: ui.showToast,
  showError: ui.showError,
  confirmWarn: ui.confirmWarn,
}));

const here = dirname(fileURLToPath(import.meta.url));
const URI = 'spotify:list:popular-release-segments-main-roles:artist_0abcdefghijklmnopqrstu';
const NO_LOGIN = 'status 422: {"code":"spotify-key-no-login","error":"No Spotify account on this speaker can play this key.","reason":"no-account"}\n';
const CANNOT_PLAY = 'status 422: {"code":"spotify-key-account-cannot-play","error":"The Spotify account on this speaker cannot play keys here.","reason":"refused"}\n';

let save;
let state;
let en;

beforeEach(async () => {
  vi.resetModules();
  Object.values(api).forEach((f) => f.mockReset());
  Object.values(ui).forEach((f) => f.mockReset());
  ({ state } = await import('../../state.js'));
  (await import('../../i18n/index.js')).setLocale('en');
  en = JSON.parse(readFileSync(join(here, '../../i18n/bundles/en.json'), 'utf8'));
  state.currentBox = { host: '192.0.2.1', port: 8888, friendlyName: 'Bose 1' };
  state.boxes = [state.currentBox];
  state.presets = [];
  state.queue = null;
  state.lastLibraryPlay = null;
  state.lastAppPlay = null;
  // The phone plays to the speaker's own entry (source SPOTIFY), as in #2434.
  state.nowSource = 'SPOTIFY';
  state.nowName = 'Creed Popular';
  state.nowLocation = `/playback/container/${btoa(URI)}`;
  state.nowIcon = '';
  api.SpotifyNowPlaying.mockResolvedValue({ context: '', account: 'acct', canRecall: true, premiumRequired: true, product: 'free' });
  api.LogSpotifySaveGate.mockResolvedValue();
  save = await import('./save.js');
});

describe('the agent refuses a Spotify key no account could play', () => {
  it('maps both codes to their messages and nothing else', () => {
    expect(save.spotifyKeySaveRefusalKey(NO_LOGIN)).toBe('preset.spotifyKeyNoLogin');
    expect(save.spotifyKeySaveRefusalKey(new Error(CANNOT_PLAY))).toBe('preset.spotifyKeyNoPlayableAccount');
    expect(save.spotifyKeySaveRefusalKey('status 422: {"code":"spotify-uri-unplayable"}')).toBe('');
    expect(save.spotifyKeySaveRefusalKey('status 409: {"code":"already-on-slot","slot":12}')).toBe('');
  });

  it('says what to do in the error dialog of the current layout, and no "saved" notice', async () => {
    api.SaveSpotifyPreset.mockRejectedValue(CANNOT_PLAY);
    const ok = await save.saveSpotifyToSlot(2);
    expect(ok).toBe(false);
    expect(ui.showError).toHaveBeenCalledWith(en['preset.spotifyKeyNoPlayableAccount']);
    expect(ui.showToast).not.toHaveBeenCalled();
    expect(api.LogSpotifySaveGate).not.toHaveBeenCalled();
  });

  it('says it in the key line of the UI 2.0 layout', async () => {
    api.SaveSpotifyPreset.mockRejectedValue(NO_LOGIN);
    const report = vi.fn();
    await save.saveCurrentToSlot(2, report);
    const [text, kind] = report.mock.calls.at(-1);
    expect(kind).toBe('error');
    expect(text).toContain(en['preset.spotifyKeyNoLogin']);
    expect(text).not.toContain('confirmed');
  });

  it('every language says where to connect', () => {
    for (const code of ['en', 'de', 'fr', 'es', 'it', 'ja', 'uk', 'nl', 'pl', 'lt', 'lv', 'tr', 'ar', 'zh-Hant']) {
      const b = JSON.parse(readFileSync(join(here, `../../i18n/bundles/${code}.json`), 'utf8'));
      for (const k of ['preset.spotifyKeyNoLogin', 'preset.spotifyKeyNoPlayableAccount']) {
        expect(b[k], `${code} ${k}`).toBeTruthy();
        expect(b[k], `${code} ${k}`).toContain('(STR)');
      }
    }
  });
});
