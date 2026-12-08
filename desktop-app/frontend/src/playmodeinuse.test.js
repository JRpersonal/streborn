import { describe, expect, it } from 'vitest';
import { loneRepeatMode, loneRepeatShown, nextLoneRepeat, playModeInUse } from './playmodeinuse.js';
import { srcContaining, srcOf } from './test/source.js';

const url = 'http://192.0.2.10:9790/minimserver/*/Music/03*20Manhattan*20Project.m4a';
const lone = (over = {}) => ({ active: false, repeat: 'one', shuffle: false, mode_sticky: true, file: { url, title: 'Manhattan Project', watched: true }, ...over });

describe('playModeInUse (#2269, #2376)', () => {
  it('takes a running folder queue as it runs', () => {
    expect(playModeInUse({ active: true, shuffle: true, repeat: 'all' })).toEqual({ shuffle: true, repeat: 'all' });
    // A folder key with many tracks runs with repeat off while the sticky
    // mode stays on Repeat-one: the run is what is in use.
    expect(playModeInUse({ active: true, shuffle: false, repeat: 'off' })).toEqual({ shuffle: false, repeat: 'off' });
  });

  it('takes the sticky mode an idle answer marks', () => {
    expect(playModeInUse({ active: false, shuffle: false, repeat: 'one', mode_sticky: true })).toEqual({ shuffle: false, repeat: 'one' });
  });

  it('says nothing for an older agent idle answer, or no answer', () => {
    expect(playModeInUse({ active: false, shuffle: false, repeat: 'off' })).toBe(null);
    expect(playModeInUse(null)).toBe(null);
    expect(playModeInUse('x')).toBe(null);
  });

  it('reads an unknown repeat word as off', () => {
    expect(playModeInUse({ active: true, repeat: 'bogus' })).toEqual({ shuffle: false, repeat: 'off' });
  });
});

describe('loneRepeatShown (#2376)', () => {
  it('offers repeat while the speaker plays the watched lone file', () => {
    expect(loneRepeatShown(lone(), url, url)).toBe(true);
    // Through an agent relay the decoded location names the file.
    expect(loneRepeatShown(lone(), 'http://127.0.0.1:8888/stream/raw?u=x', url)).toBe(true);
  });

  it('does not offer it when nothing would play the file again', () => {
    // No end watch follows it (agent restart, or the watch ended).
    expect(loneRepeatShown(lone({ file: { url, watched: false } }), url, url)).toBe(false);
    expect(loneRepeatShown(lone({ file: { url } }), url, url)).toBe(false);
    // An agent that does not report the sticky mode would show a wrong state.
    expect(loneRepeatShown(lone({ mode_sticky: undefined }), url, url)).toBe(false);
  });

  it('does not offer it while the speaker plays something else', () => {
    expect(loneRepeatShown(lone(), 'http://radio.example/live.mp3', '')).toBe(false);
    expect(loneRepeatShown(lone(), '', '')).toBe(false);
  });

  it('leaves a running folder to the queue row', () => {
    expect(loneRepeatShown(lone({ active: true }), url, url)).toBe(false);
    expect(loneRepeatShown(null, url, url)).toBe(false);
  });
});

describe('lone track repeat steps', () => {
  it('shows a sticky Repeat-all as Repeat-one: it loops the track just the same', () => {
    expect(loneRepeatMode('all')).toBe('one');
    expect(loneRepeatMode('one')).toBe('one');
    expect(loneRepeatMode('off')).toBe('off');
    expect(loneRepeatMode(undefined)).toBe('off');
  });

  it('steps between off and Repeat-one, never Repeat-all', () => {
    expect(nextLoneRepeat('off')).toBe('one');
    expect(nextLoneRepeat('one')).toBe('off');
    expect(nextLoneRepeat('all')).toBe('off');
  });
});

describe('the wiring that uses it', () => {
  it('the queue row offers repeat alone for a lone track, off and Repeat-one', () => {
    const render = srcOf('renderQueueControls');
    expect(render).toContain('loneRepeatOn()');
    expect(render).toContain('loneRepeatMode(q.repeat)');
    // Skip, position and shuffle mean nothing for one track.
    expect(render).toContain("if (shuffleBtn) shuffleBtn.classList.toggle('hidden', lone)");
    expect(srcOf('loneRepeatOn')).toContain('loneRepeatShown(q, loc, decodeProxyUrl(loc))');
    expect(srcContaining("$('queueRepeatBtn').onclick")).toContain('loneRepeatOn() ? nextLoneRepeat(cur)');
  });

  it('the Library buttons follow every queue answer, after a press settled', () => {
    expect(srcOf('libraryNowPlaying')).toContain('followPlayModeInUse()');
    const follow = srcOf('followPlayModeInUse');
    expect(follow).toContain('playModeInUse(state.queue)');
    expect(follow).toContain('PLAY_MODE_PRESS_HOLD_MS');
    expect(srcOf('pushQueueMode')).toContain('playModePressAt = Date.now()');
  });
});
