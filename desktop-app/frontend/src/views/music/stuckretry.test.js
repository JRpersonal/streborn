// #2228: a Spotify key on an ST10 stereo pair painted red "The speaker did not
// start playing. Press the key again." 30 s after the press, although the agent
// recalled the key on its own once the speaker gave up (about a minute after
// the press) and the music then played. Field trace, agent log of the master:
//
//   08:13:40.663  preset slot recall (app): request  slot=1
//   08:13:42.427  spotify: box attached to Ogg stream
//   08:14:44.419  spotify: box detached from Ogg stream  attachedMs=61991
//   08:14:45.072  PlaybackFailure ERROR_SLAVE_PLAYBACK_FAILURE (the follower
//                 logged "Could not obtain first-frame 1")
//   08:14:46.652  re-push: box dropped the Spotify stream while idle,
//                 recalling the preset cleanly
//   08:14:50      the follower's display leaves "loading" (music)
//
// Run for real: refreshStatus against a mocked Status, on the timeline above.
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';

const api = vi.hoisted(() => ({ xml: '' }));
vi.mock('../../api.js', async (orig) => ({
  ...(await orig()),
  Status: vi.fn(async () => api.xml),
  SpotifyNowPlaying: vi.fn(async () => null),
}));
const tiles = vi.hoisted(() => ({ renderPresets: vi.fn() }));
vi.mock('./presettiles.js', () => tiles);
vi.mock('./nowplaying.js', () => ({
  pollTrackPosition: () => {},
  refreshQueue: () => {},
  renderNowPlayingBar: () => {},
  renderQueueControls: () => {},
  resetTrackProgress: () => {},
  statusAsk: () => ({}),
  takeStatusAnswer: () => true,
  trackPos: { key: '', at: 0 },
}));
vi.mock('./presets.js', () => ({ refreshPresetsIfChanged: () => {} }));
vi.mock('./sources.js', () => ({ highlightActiveSource: () => {} }));
vi.mock('./volume.js', () => ({ syncMusicTabVolumeFromBox: () => {} }));
vi.mock('./live.js', () => ({ scheduleLiveBitrate: () => {}, scheduleLiveTitle: () => {} }));
vi.mock('../../shell2/mount.js', () => ({ renderShellSpeakers: () => {} }));
vi.mock('../../i18n/index.js', () => ({ t: (k) => k }));

const BOX = { host: '192.0.2.10', port: 8888, deviceID: 'device-id-here', kind: 'STR' };
const SPOT = 'http://127.0.0.1:8888/spotify/stream-1.ogg';

function now(ps, src = 'UPNP', loc = SPOT) {
  const play = ps ? `<playStatus>${ps}</playStatus>` : '';
  return `<nowPlaying deviceID="device-id-here" source="${src}"><ContentItem source="${src}" location="${loc}"><itemName>Liked Songs</itemName></ContentItem>${play}</nowPlaying>`;
}

let state;
let refreshStatus;
let stuck;

beforeEach(async () => {
  vi.useFakeTimers();
  vi.setSystemTime(0);
  vi.resetModules();
  tiles.renderPresets.mockReset();
  ({ state } = await import('../../state.js'));
  state.currentBox = BOX;
  state.view = 'box';
  state.presets = [
    { slot: 1, type: 'spotify', name: 'Liked Songs', uri: 'spotify:playlist:abc' },
    { slot: 2, type: 'radio', name: 'Station', stream_url: 'http://radio.example/stream' },
  ];
  state.presetErrors = {};
  state.presetRetrying = {};
  state.optimisticUntil = 0;
  state.stuckBuf = null;
  // renderPresets is mocked: the lit key is what it would have computed.
  state.activePresetSlot = 1;
  ({ refreshStatus } = await import('./status.js'));
  stuck = await import('../../stuckbuffering.js');
});

afterEach(() => {
  vi.useRealTimers();
});

async function pollAt(ms, xml) {
  vi.setSystemTime(ms);
  api.xml = xml;
  await refreshStatus();
}

describe('a stuck Spotify key waits for the agent retry (#2228)', () => {
  it('says STR is trying again instead of painting the key red, and clears on play', async () => {
    for (let t = 0; t <= 30000; t += 5000) await pollAt(t, now('BUFFERING_STATE'));
    expect(state.presetErrors[1]).toBeUndefined();
    expect(stuck.retryPending(state.presetRetrying[1], 30000)).toBe(true);
    expect(tiles.renderPresets).toHaveBeenCalled();

    // The speaker gives up and drops the source; the agent recalls the key.
    state.activePresetSlot = null;
    await pollAt(64000, now('', 'INVALID_SOURCE', ''));
    await pollAt(68000, now('BUFFERING_STATE'));
    expect(state.presetErrors[1]).toBeUndefined();
    expect(stuck.anyRetryPending(state.presetRetrying, 68000)).toBe(true);

    // The retry plays: the mark is gone and nothing turns red later.
    await pollAt(72000, now('PLAY_STATE'));
    expect(state.presetRetrying[1]).toBeUndefined();
    expect(state.presetErrors[1]).toBeUndefined();
    await pollAt(200000, now('PLAY_STATE'));
    expect(state.presetErrors[1]).toBeUndefined();
  });

  it('turns red when the retry has not got it playing within the grace', async () => {
    for (let t = 0; t <= 30000; t += 5000) await pollAt(t, now('BUFFERING_STATE'));
    const end = 30000 + stuck.SPOTIFY_RETRY_GRACE_MS;
    await pollAt(end - 1000, now('BUFFERING_STATE'));
    expect(state.presetErrors[1]).toBeUndefined();
    await pollAt(end, now('STOP_STATE'));
    expect(state.presetErrors[1]).toBe('preset.errNoStart');
    expect(state.presetRetrying[1]).toBeUndefined();
  });

  it('drops the mark without an error when the speaker went to standby', async () => {
    for (let t = 0; t <= 30000; t += 5000) await pollAt(t, now('BUFFERING_STATE'));
    await pollAt(30000 + stuck.SPOTIFY_RETRY_GRACE_MS, now('', 'STANDBY', ''));
    expect(state.presetErrors[1]).toBeUndefined();
    expect(state.presetRetrying[1]).toBeUndefined();
  });

  it('keeps the immediate error for a radio key, which the agent does not recall', async () => {
    state.activePresetSlot = 2;
    const loc = 'http://192.0.2.10:8888/stream/2';
    for (let t = 0; t <= 30000; t += 5000) await pollAt(t, now('BUFFERING_STATE', 'UPNP', loc));
    expect(state.presetErrors[2]).toBe('preset.errNoStart');
    expect(state.presetRetrying[2]).toBeUndefined();
  });
});

describe('retry helpers', () => {
  it('only a Spotify key is retried by the agent', () => {
    expect(stuck.agentRetriesKey({ type: 'spotify' })).toBe(true);
    expect(stuck.agentRetriesKey({ type: 'radio' })).toBe(false);
    expect(stuck.agentRetriesKey(undefined)).toBe(false);
  });

  it('lists the run-out slots and keeps the pending ones', () => {
    const m = { 1: 1000, 3: 5000 };
    expect(stuck.retriesRunOut(m, 2000)).toEqual([1]);
    expect(stuck.anyRetryPending(m, 2000)).toBe(true);
    expect(stuck.anyRetryPending(m, 5000)).toBe(false);
    expect(stuck.anyRetryPending(undefined, 0)).toBe(false);
    expect(stuck.retriesRunOut(undefined, 0)).toEqual([]);
  });
});
