// The speaker you control going offline and coming back (#1587): how often it
// is asked for that, and which answers count. The screen is covered by
// e2e/specs/desktop-now-playing-offline.spec.mjs; here only the bookkeeping,
// with the real nowplaying.js and a counted refreshStatus.
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';

const status = vi.hoisted(() => ({ refreshStatus: vi.fn() }));
vi.mock('./status.js', () => status);
vi.mock('./presettiles.js', () => ({ renderPresets: () => {} }));

const A = { host: '192.0.2.10', port: 8888, deviceID: 'A' };
const B = { host: '192.0.2.11', port: 8888, deviceID: 'B' };

let state;
let np;
let redraws;

beforeEach(async () => {
  vi.resetModules();
  vi.stubGlobal('document', { getElementById: () => null, querySelector: () => null, querySelectorAll: () => [] });
  status.refreshStatus.mockReset();
  ({ state } = await import('../../state.js'));
  np = await import('./nowplaying.js');
  const { deps } = await import('./deps.js');
  redraws = 0;
  // As main.js does: every redraw of the speaker list ends in followReach.
  deps.renderBoxSelect = () => { redraws++; np.followReach(); };
  state.presets = [];
  list(A);
  np.followReach();
  status.refreshStatus.mockReset();
}, 60_000);
afterEach(() => vi.unstubAllGlobals());

// list is a new speaker list with cur chosen.
function list(cur, ...offline) {
  state.boxes = [A, B].map((b) => ({ ...b, offline: offline.includes(b) }));
  state.currentBox = state.boxes.find((b) => b.host === cur.host);
}
const asked = () => status.refreshStatus.mock.calls.length;

describe('how often a speaker is asked', () => {
  it('once when it is newly listed as offline, once when it is back, never in between', () => {
    list(A, A); np.followReach();
    expect(asked()).toBe(1);
    list(A, A); np.followReach(); np.followReach();
    expect(asked()).toBe(1);
    list(A); np.followReach();
    expect(asked()).toBe(2);
    np.followReach();
    expect(asked()).toBe(2);
  });

  it('not for another speaker chosen instead: whoever chose it asks', () => {
    list(A, A); np.followReach();
    status.refreshStatus.mockReset();
    list(B, A); np.followReach();
    expect(asked()).toBe(0);
    list(A, A); np.followReach();
    expect(asked()).toBe(0);
  });

  it('not again after its answer has shown that it is back', () => {
    list(A, A); np.followReach();
    status.refreshStatus.mockReset();
    expect(np.takeStatusAnswer(np.statusAsk())).toBe(true);
    expect(redraws).toBe(1);
    np.followReach();
    expect(asked()).toBe(0);
    // An older list that still calls it offline is a new round.
    list(A, A); np.followReach();
    expect(asked()).toBe(1);
  });
});

describe('which answers count', () => {
  it('not one from the speaker chosen before, whether this one is offline or not', () => {
    const ask = np.statusAsk();
    list(B); np.followReach();
    expect(np.takeStatusAnswer(ask)).toBe(false);
    list(B, B); np.followReach();
    expect(np.takeStatusAnswer({ ...np.statusAsk(), host: A.host })).toBe(false);
    expect(state.currentBox.offline).toBe(true);
    state.currentBox = null;
    expect(np.takeStatusAnswer(ask)).toBe(false);
  });

  it('one that proves the speaker is back corrects its record in the list too', () => {
    list(A, A);
    state.currentBox = { ...state.currentBox };
    np.followReach();
    expect(np.takeStatusAnswer(np.statusAsk())).toBe(true);
    expect(state.currentBox.offline).toBe(false);
    expect(state.boxes[0].offline).toBe(false);
  });
});

it('a reset forgets the song of the speaker\'s own Spotify', () => {
  state.nowBoxSpotify = { track: 'x' };
  np.resetNowPlaying();
  expect(state.nowBoxSpotify).toBe(null);
});
