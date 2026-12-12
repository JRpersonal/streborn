// Discussion #2434: a long save notice in a key's own line ran down the tile
// one or two words per line, because the line fell into the grid column
// "Key n" sits in, which a "Blocked" badge in the head shrinks to a few words.
// The line spans the whole tile, stops after two lines (no note stretches a
// tile by more than that, discussion #2434) and keeps the whole text as its
// tooltip and for a screen reader.
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));

describe('the key tile line in the UI 2.0 layout', () => {
  const css = readFileSync(join(here, 'ui2radio.css'), 'utf8');
  const rule = /html\.ui2 #view-box \.preset \.ui2-key-status \{([^}]*)\}/.exec(css)[1];

  it('spans the whole tile, not the column "Key n" sits in', () => {
    expect(rule).toMatch(/grid-column:\s*1\s*\/\s*-1/);
  });

  it('stops after two lines and breaks only words wider than the tile', () => {
    expect(rule).toMatch(/-webkit-line-clamp:\s*2;/);
    expect(rule).toMatch(/(^|[^-])line-clamp:\s*2;/);
    expect(rule).toMatch(/overflow:\s*hidden/);
    expect(rule).toMatch(/overflow-wrap:\s*break-word/);
    expect(rule).not.toMatch(/overflow-wrap:\s*anywhere/);
  });

  it('still takes no room while empty', () => {
    expect(css).toMatch(/html\.ui2 #view-box \.preset \.ui2-key-status:empty \{ display: none; \}/);
  });

  it('keeps the whole text as the tooltip', () => {
    const js = readFileSync(join(here, 'ui2radio.js'), 'utf8');
    const fn = js.slice(js.indexOf('function keyStatusLine('), js.indexOf('export function keyReport('));
    expect(fn).toContain('line.title = full || st.text');
    expect(fn).toContain("line.removeAttribute('title')");
  });
});

// The line's behaviour with a short note and its full text (keyReport's third
// argument): the short words show, the full text is the tooltip and is read
// out by a screen reader from a part only it sees, not from the hover alone.
describe('a short note with a full text of its own', () => {
  const HOST = '192.0.2.1';
  let tile;
  let state;
  let ui2;

  // A tile and its line, with just enough DOM for keyStatusLine.
  function fakeEl(tag) {
    const el = {
      tagName: tag, className: '', title: '', children: [], attrs: {},
      get textContent() { return this._text + this.children.map((c) => c.textContent).join(''); },
      set textContent(v) { this._text = String(v); this.children = []; },
      _text: '',
      setAttribute(k, v) { this.attrs[k] = String(v); },
      removeAttribute(k) { delete this.attrs[k]; if (k === 'title') this.title = ''; },
      appendChild(c) { this.children.push(c); return c; },
      querySelector(sel) { return sel === '.ui2-key-status' ? this.children.find((c) => c.className.startsWith('ui2-key-status')) || null : null; },
    };
    return el;
  }

  beforeEach(async () => {
    vi.resetModules();
    ({ state } = await import('../../state.js'));
    ui2 = await import('./ui2radio.js');
    state.ui2Shell = {};
    state.currentBox = { host: HOST, port: 8888, friendlyName: 'Bose 1' };
    state.presets = [];
    state.boxPresets = [];
    tile = fakeEl('div');
    tile.dataset = { slot: '3' };
    globalThis.document = {
      createElement: (tag) => fakeEl(tag),
      querySelectorAll: (sel) => (sel === '#presets .preset' ? [tile] : []),
    };
  });

  afterEach(() => {
    state.ui2Shell = null;
    delete globalThis.document;
  });

  it('shows the short words, gives the full text as the tooltip and to a screen reader', () => {
    ui2.keyReport(3)('Stream not saved to key.', 'error', 'Keys need Premium. Connect, start, save.');
    const line = tile.querySelector('.ui2-key-status');
    expect(line.attrs.role).toBe('status');
    expect(line.className).toBe('ui2-key-status is-error');
    expect(line._text).toBe('Stream not saved to key.');
    expect(line.title).toBe('Keys need Premium. Connect, start, save.');
    const more = line.children.find((c) => c.className === 'u-sr-only');
    expect(more).toBeTruthy();
    expect(more.textContent).toBe(' Keys need Premium. Connect, start, save.');
    // What the live region holds, and so what a screen reader reads: both.
    expect(line.textContent).toBe('Stream not saved to key. Keys need Premium. Connect, start, save.');
    expect(ui2.keyStatusOf(3)).toMatchObject({ kind: 'error', text: 'Stream not saved to key.', full: 'Keys need Premium. Connect, start, save.' });
  });

  it('keeps a plain note as it was: its own words are the tooltip, no hidden part', () => {
    ui2.keyReport(3)('Key 3 did not start on Bose 1.', 'error');
    const line = tile.querySelector('.ui2-key-status');
    expect(line.title).toBe('Key 3 did not start on Bose 1.');
    expect(line.children).toHaveLength(0);
    expect(ui2.keyStatusOf(3)).toMatchObject({ kind: 'error', text: 'Key 3 did not start on Bose 1.' });
    expect(ui2.keyStatusOf(3)).not.toHaveProperty('full');
  });

  it('drops the hidden part with the note', () => {
    ui2.keyReport(3)('Stream not saved to key.', 'error', 'Keys need Premium.');
    ui2.keyReport(3)(null);
    const line = tile.querySelector('.ui2-key-status');
    expect(line.textContent).toBe('');
    expect(line.children).toHaveLength(0);
    expect(line.title).toBe('');
  });
});
