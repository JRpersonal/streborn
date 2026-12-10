import { describe, expect, it } from 'vitest';
import { loneRepeatMode, loneRepeatShown, nextLoneRepeat, nextRepeat, playModeInUse, shownRepeat } from './playmodeinuse.js';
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

describe('shownRepeat and nextRepeat: one rule for every repeat control', () => {
  it('shows a lone track what repeat does to it, anything else the mode itself', () => {
    expect(shownRepeat('all', true)).toBe('one');
    expect(shownRepeat('one', true)).toBe('one');
    expect(shownRepeat('off', true)).toBe('off');
    expect(shownRepeat('all', false)).toBe('all');
    expect(shownRepeat('one', false)).toBe('one');
    expect(shownRepeat(undefined, false)).toBe('off');
    expect(shownRepeat('bogus', false)).toBe('off');
  });

  it('steps off, Repeat-all, Repeat-one in turn, and off and Repeat-one for a lone track', () => {
    expect(nextRepeat('off', false)).toBe('all');
    expect(nextRepeat('all', false)).toBe('one');
    expect(nextRepeat('one', false)).toBe('off');
    expect(nextRepeat(undefined, false)).toBe('all');
    expect(nextRepeat('off', true)).toBe('one');
    expect(nextRepeat('one', true)).toBe('off');
    expect(nextRepeat('all', true)).toBe('off');
  });

  it('every press on a lone track changes what the control shows', () => {
    for (const r of ['off', 'all', 'one']) {
      expect(shownRepeat(nextRepeat(r, true), true)).not.toBe(shownRepeat(r, true));
    }
  });
});

describe('#2376 follow-up: Library and More show one mode for one stream', () => {
  // The report: Repeat-all chosen in the Library, then a single track
  // played (by a click or by a key). The agent loops it on the sticky
  // Repeat-all; More showed Repeat-one, the Library still Repeat-all.
  const q = lone({ repeat: 'all' });
  const isLone = loneRepeatShown(q, url, url);

  it('both draw Repeat-one while the lone track loops', () => {
    expect(isLone).toBe(true);
    const more = shownRepeat(q.repeat, isLone);
    const library = shownRepeat(playModeInUse(q).repeat, isLone);
    expect(more).toBe('one');
    expect(library).toBe(more);
  });

  it('keeps Repeat-all as the mode the next folder play takes', () => {
    expect(playModeInUse(q).repeat).toBe('all');
  });

  it('both draw the running folder mode while a folder plays', () => {
    const folder = { active: true, shuffle: true, repeat: 'all' };
    const playing = loneRepeatShown(folder, url, url);
    expect(playing).toBe(false);
    expect(shownRepeat(playModeInUse(folder).repeat, playing)).toBe('all');
    expect(shownRepeat(folder.repeat, playing)).toBe('all');
  });

  it('the Library draws and steps repeat through the same rule as More', () => {
    // The lone verdict is More's own, handed over with the playing URLs.
    expect(srcContaining('deps.libraryNowPlaying(playingLibraryURLs({')).toContain('}), { loneTrack: loneRepeatOn() });');
    expect(srcOf('libraryNowPlaying')).toContain('followPlayModeInUse(opts.loneTrack === true)');
    expect(srcOf('libRepeatShown')).toContain('shownRepeat(libState.repeat, libState.loneTrack)');
    expect(srcOf('pressLibRepeat')).toContain('nextRepeat(libState.repeat, libState.loneTrack)');
    const paint = srcOf('paintPlayModeButtons');
    expect(paint).toContain('const repeat = libRepeatShown();');
    expect(paint).toContain('setRepeatButton(b, repeat)');
    expect(paint).toContain('classicRepeatLabel(repeat)');
    // The UI 2.0 folder bar and the classic toggle are drawn from it too.
    expect(srcOf('ui2FolderHTML')).toContain('repeat: libRepeatShown(),');
    expect(srcOf('renderLibrary')).toContain('classicRepeatLabel(libRepeatShown())');
    // Both layouts' presses go through the same step.
    expect(srcOf('wireLibraryUi2')).toContain("if (hit('.lib2-repeat')) { pressLibRepeat(); return; }");
    expect(srcOf('renderLibrary')).toContain('qRepeatBtn.onclick = () => pressLibRepeat();');
  });

  it('the Library repaints when a lone track starts or ends, not only when the mode moves', () => {
    const follow = srcOf('followPlayModeInUse');
    expect(follow).toContain('function followPlayModeInUse(lone)');
    expect(follow).toContain('if (!modeMoved && lone === libState.loneTrack) return;');
    expect(follow).toContain('libState.loneTrack = lone;');
  });

  it('a folder play and a folder key still take the Library preference, not the drawn mode', () => {
    expect(srcOf('libraryPlayFolder')).toContain("repeat: libState.repeat || 'off',");
    expect(srcOf('librarySaveFolderAsPreset')).toContain("repeat_mode: libState.repeat || 'off',");
  });
});

describe('the wiring that uses it', () => {
  it('the queue row offers repeat alone for a lone track, off and Repeat-one', () => {
    const render = srcOf('renderQueueControls');
    expect(render).toContain('loneRepeatOn()');
    expect(render).toContain('shownRepeat(q.repeat, lone)');
    // Skip, position and shuffle mean nothing for one track.
    expect(render).toContain("if (shuffleBtn) shuffleBtn.classList.toggle('hidden', lone)");
    expect(srcOf('loneRepeatOn')).toContain('loneRepeatShown(q, loc, decodeProxyUrl(loc))');
    expect(srcContaining("$('queueRepeatBtn').onclick")).toContain('nextRepeat(cur, loneRepeatOn())');
  });

  it('the Library buttons follow every queue answer, after a press settled', () => {
    expect(srcOf('libraryNowPlaying')).toContain('followPlayModeInUse(');
    const follow = srcOf('followPlayModeInUse');
    expect(follow).toContain('playModeInUse(state.queue)');
    expect(follow).toContain('PLAY_MODE_PRESS_HOLD_MS');
    expect(srcOf('pushQueueMode')).toContain('playModePressAt = Date.now()');
  });
});
