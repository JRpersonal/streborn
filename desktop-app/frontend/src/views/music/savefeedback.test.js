// A hold-to-save in the UI 2.0 preview reports in the held key's own line
// (phase 5): named with the key and the speaker, done only after the preset
// list read back from the speaker holds it. Without a report hook the current
// layout's toasts and dialogs are exactly what they were.
import { describe, it, expect, vi, beforeEach } from 'vitest';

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
// What the speaker's preset list holds after the save (loadPresets reads it).
const readBack = vi.hoisted(() => ({ list: [] }));

vi.mock('../../api.js', () => api);
vi.mock('./status.js', () => ({ refreshStatus: async () => {} }));
vi.mock('./presets.js', () => ({
  // The state module of this test's module registry (vi.resetModules).
  loadPresets: async () => { (await import('../../state.js')).state.presets = readBack.list.slice(); },
  decodeProxyUrl: (u) => u,
}));
vi.mock('../../utils.js', async (importOriginal) => ({
  ...(await importOriginal()),
  showToast: ui.showToast,
  showError: ui.showError,
  confirmWarn: ui.confirmWarn,
}));

const station = 'http://radio.example/jazz.mp3';
let save;
let state;

beforeEach(async () => {
  vi.resetModules();
  Object.values(api).forEach((f) => f.mockReset());
  Object.values(ui).forEach((f) => f.mockReset());
  api.RadioVote.mockResolvedValue();
  api.SetPreset.mockResolvedValue();
  readBack.list = [];
  ({ state } = await import('../../state.js'));
  (await import('../../i18n/index.js')).setLocale('en');
  state.currentBox = { host: '192.0.2.1', port: 8888, friendlyName: 'Kitchen' };
  state.boxes = [state.currentBox];
  state.presets = [];
  state.queue = null;
  state.lastLibraryPlay = null;
  state.lastAppPlay = null;
  state.nowSource = 'LOCAL_INTERNET_RADIO';
  state.nowName = 'Jazz Lounge';
  state.nowLocation = station;
  state.nowIcon = '';
  state.nowUUID = '';
  save = await import('./save.js');
});

describe('a hold-to-save without a report hook (the current layout)', () => {
  it('toasts the save, exactly as before', async () => {
    api.SavePlayingPreset.mockResolvedValue({ kind: 'stream', name: 'Jazz Lounge' });
    await save.saveCurrentToSlot(3);
    expect(ui.showToast).toHaveBeenCalledWith('Saved to key 3: Jazz Lounge');
    expect(ui.showError).not.toHaveBeenCalled();
  });

  it('shows a refusal in the error dialog, exactly as before', async () => {
    api.SavePlayingPreset.mockRejectedValue('status 500: disk full');
    await save.saveCurrentToSlot(3);
    expect(ui.showError).toHaveBeenCalledWith('Save failed: status 500: disk full');
    expect(ui.showToast).not.toHaveBeenCalled();
  });

  it('toasts "nothing plays", exactly as before', async () => {
    state.nowLocation = '';
    await save.saveCurrentToSlot(2);
    expect(ui.showToast).toHaveBeenCalledTimes(1);
    expect(ui.showError).not.toHaveBeenCalled();
  });
});

describe('a hold-to-save with the preview\'s report hook', () => {
  it('says done only after the read-back holds the key, naming key and speaker', async () => {
    api.SavePlayingPreset.mockResolvedValue({ kind: 'stream', name: 'Jazz Lounge' });
    readBack.list = [{ slot: 3, name: 'Jazz Lounge' }];
    const report = vi.fn();
    await save.saveCurrentToSlot(3, report);
    expect(ui.showToast).not.toHaveBeenCalled();
    expect(ui.showError).not.toHaveBeenCalled();
    expect(report).toHaveBeenNthCalledWith(1, 'Saving it to key 3 of Kitchen...', 'busy');
    expect(report).toHaveBeenLastCalledWith('On key 3 of Kitchen. The speaker confirmed it.', 'ok');
  });

  it('does not call it done when the read-back does not hold it', async () => {
    api.SavePlayingPreset.mockResolvedValue({ kind: 'stream', name: 'Jazz Lounge' });
    readBack.list = [{ slot: 3, name: 'Rock FM' }];
    const report = vi.fn();
    await save.saveCurrentToSlot(3, report);
    expect(report).toHaveBeenLastCalledWith('Kitchen did not confirm key 3. Check the key and try again.', 'warn');
    expect(ui.showToast).not.toHaveBeenCalled();
  });

  it('puts a refusal into the key, not into the dialog', async () => {
    api.SavePlayingPreset.mockRejectedValue('status 500: disk full');
    const report = vi.fn();
    await save.saveCurrentToSlot(3, report);
    expect(ui.showError).not.toHaveBeenCalled();
    const [text, kind, full, whole] = report.mock.calls[report.mock.calls.length - 1];
    expect(kind).toBe('error');
    // The reason first on the tile (#2434), key and speaker in the full text,
    // which a line that is no tile shows whole.
    expect(text).toBe('Not changed: status 500: disk full');
    expect(full).toMatch(/^Key 3 of Kitchen was not changed: /);
    expect(whole).toBe(full);
  });

  it('says in the key that nothing plays', async () => {
    state.nowLocation = '';
    const report = vi.fn();
    await save.saveCurrentToSlot(2, report);
    expect(ui.showToast).not.toHaveBeenCalled();
    const [text, kind, full] = report.mock.calls[report.mock.calls.length - 1];
    expect(kind).toBe('warn');
    expect(text).toMatch(/^Not changed: /);
    expect(full).toMatch(/^Key 2 of Kitchen was not changed: /);
  });

  it('names a stereo pair as the pair, for the Spotify stream it plays (#1587, #1077 issue 27)', async () => {
    // The pair's keys live on its left half; the line names the pair, the way
    // the sidebar and the heading over the keys do, never the half.
    const left = { host: '192.0.2.11', port: 8888, deviceID: 'AA0000000001', friendlyName: 'Left half' };
    const right = { host: '192.0.2.12', port: 8888, deviceID: 'AA0000000002', friendlyName: 'Right half' };
    const pair = { stereo: { id: 'pair-1', masterDeviceID: left.deviceID, name: 'Kitchen pair', members: [
      { deviceID: left.deviceID, ip: left.host, role: 'LEFT' },
      { deviceID: right.deviceID, ip: right.host, role: 'RIGHT' },
    ] } };
    state.currentBox = left;
    state.boxes = [left, right];
    state.zoneLive = { [left.deviceID]: pair, [right.deviceID]: pair };
    state.nowSource = 'UPNP';
    state.nowName = 'Spotify';
    state.nowLocation = 'http://127.0.0.1:8888/spotify/stream.ogg';
    const liked = 'spotify:playlist:37i9dQZF1F5p3rmiWPIYgZ';
    api.SpotifyNowPlaying.mockResolvedValue({ context: liked, account: 'acct', canRecall: true, premiumRequired: false, product: 'premium' });
    api.SaveSpotifyPreset.mockResolvedValue();
    api.LogSpotifySaveGate.mockResolvedValue();
    readBack.list = [{ slot: 2, type: 'spotify', name: 'Spotify', uri: liked }];
    const report = vi.fn();
    await save.saveCurrentToSlot(2, report);
    expect(api.SaveSpotifyPreset).toHaveBeenCalledWith(left.host, left.port, 2, 'Spotify', liked, 'acct');
    expect(report).toHaveBeenNthCalledWith(1, 'Saving it to key 2 of Kitchen pair (stereo)...', 'busy');
    expect(report).toHaveBeenLastCalledWith('On key 2 of Kitchen pair (stereo). The speaker confirmed it.', 'ok');
  });

  it('keeps the move offer for a station already on another key', async () => {
    api.SavePlayingPreset.mockRejectedValue('status 409: {"error":"already-on-slot","slot":5,"name":"Jazz Lounge"}');
    ui.confirmWarn.mockResolvedValue(false);
    const report = vi.fn();
    await save.saveCurrentToSlot(3, report);
    expect(ui.showError).not.toHaveBeenCalled();
    expect(report).toHaveBeenLastCalledWith(null);
  });
});
