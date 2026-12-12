// Discussion #1587: the green confirmations of the UI 2.0 views latched. "Play
// folder", "+ Save to key" on a folder and on a track, "Playing on Kitchen"
// under a playing track and "Saved ... to <path>" on Help and info stayed until
// the view was left, and the Help line even came back on the next visit. A
// success now leaves on its own after a few seconds (feedback.js fadeOk); a
// warning or an error stays, and a newer line is never taken away by the fade
// of an older one. Checked without a DOM: the lines are stand-ins.
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { readdirSync, readFileSync } from 'node:fs';
import { fileSource, srcOf } from '../test/source.js';
import { state } from '../state.js';
import { KEY_NOTE_FADE_MS, OK_FADE_MS, fadeOk, isOkTone } from './feedback.js';
import { sectionReport } from './state.js';
import { libraryRowStatus } from '../librarynow.js';

const api = vi.hoisted(() => ({ save: null }));
vi.mock('../api.js', async (orig) => ({
  ...(await orig()),
  SaveDiagnosticBundle: (...args) => api.save(...args),
}));

beforeEach(() => { vi.useFakeTimers(); });
afterEach(() => { vi.useRealTimers(); });

describe('fadeOk', () => {
  it('clears a success after OK_FADE_MS, not before', () => {
    const clear = vi.fn();
    expect(fadeOk('ok', () => true, clear)).toBe(true);
    vi.advanceTimersByTime(OK_FADE_MS - 1);
    expect(clear).not.toHaveBeenCalled();
    vi.advanceTimersByTime(1);
    expect(clear).toHaveBeenCalledTimes(1);
  });

  it('is a few seconds, and shorter than a warning on a key', () => {
    expect(OK_FADE_MS).toBeGreaterThanOrEqual(3000);
    expect(OK_FADE_MS).toBeLessThanOrEqual(6000);
    expect(OK_FADE_MS).toBeLessThan(KEY_NOTE_FADE_MS);
  });

  it('counts "done" (Help and info) as a success too', () => {
    expect(isOkTone('ok')).toBe(true);
    expect(isOkTone('done')).toBe(true);
    for (const tone of ['busy', 'warn', 'error', 'working', '', undefined]) expect(isOkTone(tone), String(tone)).toBe(false);
  });

  it('never fades a warning, an error or a line still busy', () => {
    const clear = vi.fn();
    for (const tone of ['busy', 'warn', 'error']) expect(fadeOk(tone, () => true, clear)).toBe(false);
    vi.advanceTimersByTime(OK_FADE_MS * 10);
    expect(clear).not.toHaveBeenCalled();
  });

  it('leaves a newer line alone', () => {
    let shown = 'first';
    const clear = vi.fn();
    fadeOk('ok', () => shown === 'first', clear);
    shown = 'second';
    vi.advanceTimersByTime(OK_FADE_MS);
    expect(clear).not.toHaveBeenCalled();
  });

  it('takes its own time when given one', () => {
    const clear = vi.fn();
    fadeOk('done', () => true, clear, 8000);
    vi.advanceTimersByTime(OK_FADE_MS);
    expect(clear).not.toHaveBeenCalled();
    vi.advanceTimersByTime(8000 - OK_FADE_MS);
    expect(clear).toHaveBeenCalledTimes(1);
  });
});

describe('sectionReport', () => {
  // A section (a card, a row) that already holds its report line.
  function fakeSection() {
    const line = { dataset: {}, textContent: '', attrs: {}, setAttribute(k, v) { this.attrs[k] = v; } };
    const host = { querySelector: (sel) => (sel === ':scope > .u-report' ? line : null), appendChild() {} };
    return { anchor: { closest: () => host }, line };
  }

  beforeEach(() => { state.ui2Shell = {}; });
  afterEach(() => { state.ui2Shell = null; });

  it('empties a success line on its own, and the words were in a live region first', () => {
    const { anchor, line } = fakeSection();
    sectionReport(anchor, { tone: 'ok', text: 'Saved.' });
    expect(line.textContent).toBe('Saved.');
    expect(line.attrs.role).toBe('status');
    vi.advanceTimersByTime(OK_FADE_MS);
    expect(line.textContent).toBe('');
    expect(line.dataset.tone).toBeUndefined();
  });

  it('keeps an error and a warning', () => {
    for (const tone of ['error', 'warn']) {
      const { anchor, line } = fakeSection();
      sectionReport(anchor, { tone, text: 'Not saved.' });
      vi.advanceTimersByTime(OK_FADE_MS * 5);
      expect(line.textContent, tone).toBe('Not saved.');
    }
  });

  it('never takes away a newer report with the fade of an older success', () => {
    const { anchor, line } = fakeSection();
    sectionReport(anchor, { tone: 'ok', text: 'Saved.' });
    vi.advanceTimersByTime(OK_FADE_MS - 1000);
    sectionReport(anchor, { tone: 'error', text: 'The speaker refused it.' });
    vi.advanceTimersByTime(OK_FADE_MS);
    expect(line.textContent).toBe('The speaker refused it.');
    // A second success keeps its own full time.
    sectionReport(anchor, { tone: 'ok', text: 'Saved again.' });
    vi.advanceTimersByTime(OK_FADE_MS - 1);
    expect(line.textContent).toBe('Saved again.');
    vi.advanceTimersByTime(1);
    expect(line.textContent).toBe('');
  });
});

describe('Library lines', () => {
  it('a playing track row has no "Playing on" line: its colour and bars say it', () => {
    expect(libraryRowStatus(null, true)).toBe(null);
    const err = { tone: 'error', text: 'did not start' };
    expect(libraryRowStatus(err, true)).toBe(null);
    expect(libraryRowStatus(err, false)).toBe(err);
  });

  it('every line of a row or the folder bar fades when it is a success, from the store too', () => {
    const fn = srcOf('setLibStatus');
    expect(fn).toContain('fadeOk(st.tone, () => libState.ui2.status.get(key) === st, () => setLibStatus(key, null));');
  });

  it('"Play folder" says nothing more once the folder plays, but keeps the hi-res note', () => {
    const fn = srcOf('libraryPlayFolder');
    expect(fn).not.toContain("{ tone: 'ok', text: t('ui2.library.folderPlaying'");
    expect(fn).toMatch(/hiResNote\s*\n?\s*\? \{ tone: 'warn', text: `\$\{t\('ui2\.library\.folderPlaying'[^\n]*\n\s*: null\);/);
  });

  it('the line "Playing on <speaker>" under a row is gone from every bundle', () => {
    const dir = new URL('../i18n/bundles/', import.meta.url);
    const names = readdirSync(dir).filter((f) => f.endsWith('.json'));
    expect(names.length).toBeGreaterThanOrEqual(14);
    for (const f of names) expect(JSON.parse(readFileSync(new URL(f, dir), 'utf8')), f).not.toHaveProperty(['ui2.library.playingOn']);
  });
});

describe('other success lines fade the same way', () => {
  it('a station row in Radio and a card in Recent', () => {
    expect(srcOf('setStatus')).toContain('fadeOk(st.kind, () => status.get(key) === st, () => setStatus(key, null));');
    expect(srcOf('setCardStatus')).toContain('fadeOk(st.kind, () => cardStatus.get(c.cardKey) === st, () => setCardStatus(c, null));');
  });

  it('the key tiles and the key editor take the same time for a success', () => {
    expect(fileSource('views/music/ui2radio.js')).toContain('export const KEY_OK_FADE_MS = OK_FADE_MS;');
    expect(srcOf('fadeResult')).toContain('isOkTone(result.tone) ? OK_FADE_MS : KEY_NOTE_FADE_MS');
  });
});

describe('Help and info: the diagnostic logs line', () => {
  // The page root with its two lines and the save button.
  function fakeRoot() {
    const els = {
      '#hlpLogsStatus': { textContent: '', dataset: {} },
      '#hlpSaveLogs': { setAttribute() {}, removeAttribute() {} },
      '#hlpUpdateStatus': { textContent: '', dataset: {}, isConnected: true },
    };
    let onClick = null;
    return {
      els,
      addEventListener: (type, fn) => { if (type === 'click') onClick = fn; },
      querySelector: (sel) => els[sel] || null,
      contains: () => true,
      click(act) { onClick({ target: { closest: () => ({ dataset: { act } }) } }); },
    };
  }

  async function freshHelp() {
    vi.resetModules();
    return import('./help/help.js');
  }

  it('"Saved ... to <path>" leaves on its own, after a little longer than a plain success', async () => {
    const help = await freshHelp();
    expect(help.LOGS_DONE_FADE_MS).toBeGreaterThan(OK_FADE_MS);
    api.save = async () => ({ savePath: 'C:\\x\\str.zip', bytes: 2048 });
    const root = fakeRoot();
    expect(help.mountHelp(root, {})).toBe(true);
    root.click('saveLogs');
    await vi.advanceTimersByTimeAsync(0);
    const line = root.els['#hlpLogsStatus'];
    expect(line.dataset.kind).toBe('done');
    expect(line.textContent).toContain('C:\\x\\str.zip');
    vi.advanceTimersByTime(help.LOGS_DONE_FADE_MS - 1);
    expect(line.textContent).toContain('C:\\x\\str.zip');
    vi.advanceTimersByTime(1);
    expect(line.textContent).toBe('');
  });

  it('an error stays', async () => {
    const help = await freshHelp();
    api.save = async () => { throw new Error('disk full'); };
    const root = fakeRoot();
    help.mountHelp(root, {});
    root.click('saveLogs');
    await vi.advanceTimersByTimeAsync(0);
    vi.advanceTimersByTime(help.LOGS_DONE_FADE_MS * 3);
    expect(root.els['#hlpLogsStatus'].dataset.kind).toBe('error');
    expect(root.els['#hlpLogsStatus'].textContent).toContain('disk full');
  });

  it('a visit after leaving the page opens without the answers of the last one', async () => {
    const help = await freshHelp();
    const done = { state: 'done', path: 'C:\\x\\str.zip', size: 2 };
    const current = { state: 'current' };
    expect(help.helpAnswersLeft(done, current)).toEqual({ logs: { state: 'idle' }, update: { state: 'idle' } });
    // What still matters stays: a save still running, a failure, an update to install.
    const working = { state: 'working' };
    const failed = { state: 'error', error: 'disk full' };
    const avail = { state: 'available', version: 'v9.9.9' };
    expect(help.helpAnswersLeft(working, avail)).toEqual({ logs: working, update: avail });
    expect(help.helpAnswersLeft(failed, { state: 'failed' })).toEqual({ logs: failed, update: { state: 'failed' } });
    // And leaving does it: any other view than help.
    expect(srcOf('syncHelpView')).toContain('({ logs, update } = helpAnswersLeft(logs, update));');
  });
});
