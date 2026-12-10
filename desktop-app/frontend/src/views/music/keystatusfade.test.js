// Discussion #2434: after a Spotify save the key tile's line said "saved,
// but the key will not play" and was still there half an hour later. A key's
// line answers one action: a done leaves after a few seconds, a warning or an
// error after KEY_NOTE_FADE_MS, and any answer leaves at once when the key's
// content or its badge changes. "Saving" waits for its verdict. Checked
// without a DOM: a tile and its line are stand-ins.
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { state } from '../../state.js';
import { KEY_NOTE_FADE_MS } from '../../shell2/feedback.js';
import { resetKeyBlocks, noteSpotifyInfo } from './keyblocks.js';
import { KEY_OK_FADE_MS, keyContentSig, keyReport, keyStatusLine, keyStatusOf } from './ui2radio.js';

const HOST = '192.0.2.1';

// A tile of slot with its status line, as keyStatusLine finds them.
function fakeTile(slot) {
  const line = {
    className: '', textContent: '', title: '',
    setAttribute() {}, removeAttribute(name) { if (name === 'title') this.title = ''; },
  };
  return { dataset: { slot: String(slot) }, line, querySelector: (sel) => (sel === '.ui2-key-status' ? line : null), appendChild() {} };
}

let tile;
beforeEach(() => {
  vi.useFakeTimers();
  resetKeyBlocks();
  state.ui2Shell = {};
  state.currentBox = { host: HOST, port: 8888, friendlyName: 'Kitchen' };
  state.presets = [{ slot: 2, name: 'Creed Popular', type: 'spotify', uri: 'spotify:artist:x', account: 'acct' }];
  state.boxPresets = [];
  tile = fakeTile(2);
  globalThis.document = { querySelectorAll: (sel) => (sel === '#presets .preset' ? [tile] : []) };
});

afterEach(() => {
  vi.useRealTimers();
  state.ui2Shell = null;
  delete globalThis.document;
});

describe('a key line after an action', () => {
  it('lets a warning go after KEY_NOTE_FADE_MS, not never', () => {
    keyReport(2)('Key 2 on Kitchen saved. The key will not play.', 'warn');
    expect(tile.line.textContent).toContain('will not play');
    vi.advanceTimersByTime(KEY_NOTE_FADE_MS - 1);
    expect(keyStatusOf(2)).not.toBeNull();
    vi.advanceTimersByTime(1);
    expect(keyStatusOf(2)).toBeNull();
    expect(tile.line.textContent).toBe('');
    expect(tile.line.title).toBe('');
  });

  it('lets an error go too, and a done sooner', () => {
    keyReport(2)('Key 2 did not start on Kitchen.', 'error');
    vi.advanceTimersByTime(KEY_NOTE_FADE_MS);
    expect(keyStatusOf(2)).toBeNull();
    keyReport(2)('Key 2 on Kitchen saved.', 'ok');
    vi.advanceTimersByTime(KEY_OK_FADE_MS);
    expect(keyStatusOf(2)).toBeNull();
    expect(KEY_OK_FADE_MS).toBeLessThan(KEY_NOTE_FADE_MS);
  });

  it('keeps "saving" until its verdict replaces it', () => {
    const report = keyReport(2);
    report('Saving it to key 2 on Kitchen...', 'busy');
    vi.advanceTimersByTime(KEY_NOTE_FADE_MS * 3);
    expect(keyStatusOf(2)).toMatchObject({ kind: 'busy' });
    // The key changes under it while the save is out: still saving.
    state.presets = [{ slot: 2, name: 'New', type: 'spotify', uri: 'spotify:playlist:y', account: 'acct' }];
    redraw();
    expect(keyStatusOf(2)).toMatchObject({ kind: 'busy' });
    report('Key 2 on Kitchen saved. The key will not play.', 'warn');
    expect(keyStatusOf(2)).toMatchObject({ kind: 'warn' });
  });

  it('leaves the moment the key holds something else', () => {
    keyReport(2)('Key 2 on Kitchen saved. The key will not play.', 'warn');
    // A poll draws the same key again: the line stays.
    redraw();
    expect(keyStatusOf(2)).not.toBeNull();
    state.presets = [{ slot: 2, name: 'Radio 1', type: 'radio', stream_url: 'http://radio.example/1' }];
    redraw();
    expect(keyStatusOf(2)).toBeNull();
    expect(tile.line.textContent).toBe('');
  });

  it('leaves the moment the key\'s badge comes or goes', () => {
    keyReport(2)('Key 2 on Kitchen saved. The key will not play.', 'warn');
    redraw();
    expect(keyStatusOf(2)).not.toBeNull();
    // The speaker now says the key's account is refused and nothing plays
    // the key: the badge says that for as long as it is true.
    noteSpotifyInfo(HOST, { account: 'acct', canRecall: true, blockedAccounts: [{ account: 'acct', kind: 'refused', free: true }] });
    redraw();
    expect(keyStatusOf(2)).toBeNull();
  });

  it('a newer answer keeps its own time', () => {
    const report = keyReport(2);
    report('first', 'warn');
    vi.advanceTimersByTime(KEY_NOTE_FADE_MS - 1000);
    report('second', 'warn');
    vi.advanceTimersByTime(1000);
    expect(keyStatusOf(2)).toMatchObject({ text: 'second' });
    vi.advanceTimersByTime(KEY_NOTE_FADE_MS);
    expect(keyStatusOf(2)).toBeNull();
  });
});

describe('keyContentSig', () => {
  it('changes with what the key holds, not with what the tile shows while it plays', () => {
    const a = keyContentSig(HOST, 2);
    expect(keyContentSig(HOST, 2, [{ ...state.presets[0], art: 'http://logo.example/a.png', bitrate: 320 }])).toBe(a);
    expect(keyContentSig(HOST, 2, [{ ...state.presets[0], account: 'other' }])).not.toBe(a);
    expect(keyContentSig(HOST, 2, [])).toBe('empty');
    expect(keyContentSig(HOST, 2, [], [{ slot: 2, name: 'Deezer Mix', source: 'DEEZER', location: 'deezer:mix' }])).not.toBe('empty');
  });
});

// redraw is what syncUi2Keys does after every renderPresets: the tile is
// drawn again and keyStatusLine fills its line from the kept answer.
function redraw() {
  keyStatusLine(tile, state.currentBox, 2);
}
