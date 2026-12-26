import { describe, expect, it } from 'vitest';
import { nowCoverCandidates } from './nowcover.js';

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
