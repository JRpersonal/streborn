import { describe, expect, it } from 'vitest';
import { nowCoverCandidates, zoomBox } from './nowcover.js';

const pic = 'https://example.com/a.jpg';

describe('nowCoverCandidates', () => {
  it('takes the running song\'s cover before the key\'s picture, each once', () => {
    expect(nowCoverCandidates({ source: 'UPNP', playState: 'PLAY_STATE', cover: pic, icon: `https://example.com/k.png|${pic}` }))
      .toEqual([pic, 'https://example.com/k.png']);
  });
  it('shows none for an input or in standby', () => {
    for (const source of ['AUX', 'LOCAL', 'BLUETOOTH', 'STANDBY', '']) {
      expect(nowCoverCandidates({ source, playState: 'PLAY_STATE', icon: pic })).toEqual([]);
    }
  });
  it('skips what is not a web address', () => {
    expect(nowCoverCandidates({ source: 'SPOTIFY', playState: 'PLAY_STATE', icon: 'data:image/png;base64,AA' })).toEqual([]);
  });
});

describe('zoomBox', () => {
  const win = { width: 1000, height: 700 };
  it('opens above the bar at the bottom, below one at the top', () => {
    expect(zoomBox({ left: 100, top: 640, bottom: 684 }, 640, win)).toEqual({ size: 320, left: 100, top: 312 });
    expect(zoomBox({ left: 100, top: 60, bottom: 104 }, 300, win)).toEqual({ size: 300, left: 100, top: 112 });
  });
  it('keeps a small logo readable and stays inside the window', () => {
    expect(zoomBox({ left: 950, top: 640, bottom: 684 }, 48, win)).toEqual({ size: 160, left: 832, top: 472 });
    expect(zoomBox({ left: 4, top: 200, bottom: 244 }, 640, { width: 300, height: 250 })).toEqual({ size: 234, left: 8, top: 8 });
  });
});
