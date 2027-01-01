// Discussion #1077, issue 46: the refusal of an account stayed in the app
// after the speaker had left Spotify, so the next Spotify key showed the old
// notice until the speaker answered about that key.
import { describe, it, expect, vi, beforeEach } from 'vitest';

const api = vi.hoisted(() => ({ xml: '', info: null }));
vi.mock('../../api.js', async (orig) => ({
  ...(await orig()),
  Status: vi.fn(async () => api.xml),
  SpotifyNowPlaying: vi.fn(async () => api.info),
}));
vi.mock('./presettiles.js', () => ({ renderPresets: () => {} }));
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

const SPOT = 'http://127.0.0.1:8888/spotify/stream-1.ogg';
const RADIO = 'http://192.0.2.10:8888/stream/2';

let state;
let refreshStatus;
let refusalFor;
let keyNoteSpeaker;

beforeEach(async () => {
  vi.resetModules();
  ({ state } = await import('../../state.js'));
  state.currentBox = { host: '192.0.2.10', port: 8888, deviceID: 'device-id-here', kind: 'STR', name: 'Kitchen' };
  state.view = 'box';
  state.presets = [];
  ({ refreshStatus } = await import('./status.js'));
  ({ refusalFor } = await import('../../spotifyrefused.js'));
  ({ keyNoteSpeaker } = await import('./keynote.js'));
});

async function poll(loc) {
  api.xml = `<nowPlaying deviceID="device-id-here" source="UPNP"><ContentItem source="UPNP" location="${loc}"><itemName>Mix</itemName></ContentItem><playStatus>PLAY_STATE</playStatus></nowPlaying>`;
  state.lastSpotifyNowFetch = 0;
  await refreshStatus();
  await Promise.resolve();
  await Promise.resolve();
}

describe('the refusal notice after the speaker left Spotify', () => {
  it('is not shown for the next Spotify key before the speaker has answered about it', async () => {
    api.info = { accountRefused: true, stereo: { advertise: 'Bose (Kitchen) (STR)' } };
    await poll(SPOT);
    expect(refusalFor(state)).not.toBeNull();
    expect(keyNoteSpeaker(state.currentBox)).toBe('Bose (Kitchen)');

    await poll(RADIO);
    state.nowLocation = SPOT; // what a click on the next Spotify key sets
    expect(refusalFor(state)).toBeNull();
    // The key's note still names the speaker the way the Spotify app does.
    expect(keyNoteSpeaker(state.currentBox)).toBe('Bose (Kitchen)');

    // Refused again: shown.
    await poll(SPOT);
    expect(refusalFor(state)).not.toBeNull();
  });
});
