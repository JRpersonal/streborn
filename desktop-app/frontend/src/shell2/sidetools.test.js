// The foot of the sidebar's speaker section (sidetools.js): Search speakers
// again, moved here from the Radio title, with its busy state, its minimum
// time on screen and its result in words; and Update all speakers.
import { describe, it, expect, beforeAll, beforeEach, afterEach, vi } from 'vitest';
import { readFileSync } from 'node:fs';
import {
  RESCAN_MIN_MS, RESCAN_RESULT_MS, paintSideTools, rescanText, resetSideTools, resultText, sideToolsHTML, wireSideTools,
} from './sidetools.js';
import { configureStates, stateSearchBusy } from './state.js';
import { shellMarkup } from './markup.js';
import { setLocale } from '../i18n/index.js';
import en from '../i18n/bundles/en.json';

const css = readFileSync(new URL('./shell2.css', import.meta.url), 'utf8');
const radioCss = readFileSync(new URL('../views/music/ui2radio.css', import.meta.url), 'utf8');

beforeAll(() => setLocale('en'));

describe('sideToolsHTML', () => {
  it('is a named button with the round arrow, and a hidden Update all', () => {
    const html = sideToolsHTML();
    expect(html).toContain(`id="ui2SpkRescan" aria-label="${en['topbar.refreshTitle']}" title="${en['topbar.refreshTitle']}"`);
    expect(html).toContain('<span class="ui2-spk-rescan-icon"><svg');
    expect(html).toContain('<div class="ui2-side-upd" id="ui2SideUpdAll" hidden>');
    expect(html).toContain('class="btn btn-mini btn-primary ui2-upd-all" id="ui2SideUpdAllBtn"');
  });

  it('sits in the sidebar under the speaker lists, outside what the repaint replaces', () => {
    const html = shellMarkup();
    const lists = html.indexOf('id="ui2SpkLists"></div>');
    const tools = html.indexOf('id="ui2SpkTools"');
    const support = html.indexOf('id="ui2Support"');
    expect(lists).toBeGreaterThan(0);
    expect(tools).toBeGreaterThan(lists);
    expect(tools).toBeLessThan(support);
  });
});

describe('rescanText and resultText', () => {
  it('says its name, then that it searches, then what it found', () => {
    expect(rescanText({ busy: false, result: '' })).toBe(en['topbar.refreshTitle']);
    expect(rescanText({ busy: true, result: 'x' })).toBe(en['speaker.searching']);
    expect(rescanText({ busy: false, result: 'Speakers found: 4.' })).toBe('Speakers found: 4.');
    expect(resultText({ failed: false, n: 4 })).toBe('Speakers found: 4.');
    expect(resultText({ failed: false, n: 0 })).toBe(en['ui2.state.foundNone']);
    expect(resultText({ failed: true, n: 0 })).toBe(en['ui2.state.searchFailed']);
  });
});

// A few fake elements: the test runner has no DOM on purpose (vitest.config.js).
function fakeEl(kids = {}) {
  const attrs = new Map();
  const cls = new Set();
  const on = {};
  return {
    hidden: false,
    textContent: '',
    getAttribute: (k) => (attrs.has(k) ? attrs.get(k) : null),
    setAttribute: (k, v) => { attrs.set(k, String(v)); },
    removeAttribute: (k) => { attrs.delete(k); },
    hasAttribute: (k) => attrs.has(k),
    classList: {
      add: (...c) => c.forEach((x) => cls.add(x)),
      remove: (...c) => c.forEach((x) => cls.delete(x)),
      contains: (c) => cls.has(c),
      toggle: (c, f) => { if (f) cls.add(c); else cls.delete(c); },
    },
    addEventListener: (ev, fn) => { (on[ev] = on[ev] || []).push(fn); },
    removeEventListener: (ev, fn) => { on[ev] = (on[ev] || []).filter((f) => f !== fn); },
    click() { (on.click || []).forEach((fn) => fn()); },
    querySelector: (sel) => kids[sel] || null,
  };
}

describe('Search speakers again', () => {
  let discover;
  let resolveDiscover;
  let boxes;
  let checks;
  let updates;
  let count;
  let ids;
  beforeEach(() => {
    vi.useFakeTimers();
    const text = fakeEl();
    text.textContent = en['topbar.refreshTitle'];
    const icon = fakeEl();
    const updBtn = fakeEl({ '.ui2-upd-all-act': fakeEl(), '.ui2-upd-all-due': fakeEl() });
    ids = {
      ui2SpkLists: fakeEl(),
      ui2SpkRescan: fakeEl({ '.ui2-spk-rescan-text': text, '.ui2-spk-rescan-icon': icon }),
      ui2SideUpdAll: fakeEl(),
      ui2SideUpdAllBtn: updBtn,
    };
    ids.ui2SideUpdAll.hidden = true;
    const root = { querySelector: (sel) => ids[sel.slice(1)] || null };
    boxes = [];
    checks = 0;
    updates = 0;
    count = 0;
    discover = vi.fn(() => new Promise((r) => { resolveDiscover = r; }));
    configureStates({ discoverBoxes: discover, boxes: () => boxes, repaint: () => paintSideTools() });
    wireSideTools(root, {
      checkAppUpdate: () => { checks += 1; },
      updateAll: () => { updates += 1; },
      updateCount: () => count,
      lists: () => ids.ui2SpkLists,
    });
  });
  afterEach(() => {
    resetSideTools();
    vi.useRealTimers();
  });

  const btn = () => ids.ui2SpkRescan;
  const words = () => btn().querySelector('.ui2-spk-rescan-text').textContent;

  it('searches once, busy for at least the minimum, then says what it found', async () => {
    btn().click();
    expect(discover).toHaveBeenCalledTimes(1);
    // Like the old arrow, it asks again whether a newer app exists (#597).
    expect(checks).toBe(1);
    expect(stateSearchBusy()).toBe(true);
    expect(btn().getAttribute('aria-busy')).toBe('true');
    expect(btn().getAttribute('aria-disabled')).toBe('true');
    expect(btn().classList.contains('is-busy')).toBe(true);
    expect(ids.ui2SpkLists.getAttribute('aria-busy')).toBe('true');
    expect(words()).toBe(en['speaker.searching']);
    // A second press while it runs starts nothing.
    btn().click();
    expect(discover).toHaveBeenCalledTimes(1);
    // The search answers at once: the busy state still holds.
    boxes = [{ host: '192.0.2.1' }, { host: '192.0.2.2' }, { host: '192.0.2.3', offline: true }];
    resolveDiscover([]);
    await vi.advanceTimersByTimeAsync(RESCAN_MIN_MS - 100);
    expect(stateSearchBusy()).toBe(true);
    expect(btn().getAttribute('aria-busy')).toBe('true');
    await vi.advanceTimersByTimeAsync(200);
    expect(stateSearchBusy()).toBe(false);
    expect(btn().hasAttribute('aria-busy')).toBe(false);
    expect(btn().hasAttribute('aria-disabled')).toBe(false);
    expect(ids.ui2SpkLists.hasAttribute('aria-busy')).toBe(false);
    expect(words()).toBe('Speakers found: 2.');
    // The arrow finishes the turn it is in, then stops (no layout here, so
    // the fallback ends it).
    expect(btn().classList.contains('is-stopping')).toBe(true);
    expect(btn().classList.contains('is-busy')).toBe(true);
    await vi.advanceTimersByTimeAsync(1400);
    expect(btn().classList.contains('is-busy')).toBe(false);
    // The result goes back to the name after a while.
    await vi.advanceTimersByTimeAsync(RESCAN_RESULT_MS);
    expect(words()).toBe(en['topbar.refreshTitle']);
  });

  it('says so when the search fails', async () => {
    discover.mockImplementationOnce(() => Promise.reject(new Error('boom')));
    btn().click();
    await vi.advanceTimersByTimeAsync(RESCAN_MIN_MS + 50);
    expect(words()).toBe(en['ui2.state.searchFailed']);
  });

  it('offers Update all speakers only while speakers need one, and runs the update-all path', () => {
    expect(ids.ui2SideUpdAll.hidden).toBe(true);
    count = 2;
    paintSideTools();
    expect(ids.ui2SideUpdAll.hidden).toBe(false);
    expect(ids.ui2SideUpdAllBtn.getAttribute('aria-label')).toBe('Update all speakers, 2 need an update');
    ids.ui2SideUpdAllBtn.click();
    expect(updates).toBe(1);
    count = 0;
    paintSideTools();
    expect(ids.ui2SideUpdAll.hidden).toBe(true);
  });
});

describe('the look', () => {
  it('turns the arrow only without reduced motion, eased, and dims it with reduced motion', () => {
    expect(css).toMatch(/@media \(prefers-reduced-motion: no-preference\) \{\s*html\.ui2 \.ui2-spk-rescan\.is-busy \.ui2-spk-rescan-icon \{ animation: spin 1\.1s cubic-bezier/);
    expect(css).toMatch(/@media \(prefers-reduced-motion: reduce\) \{\s*html\.ui2 \.ui2-spk-rescan\.is-busy \.ui2-spk-rescan-icon \{ opacity: 0\.5; \}/);
    // One line of words: changing them moves nothing.
    expect(css).toMatch(/\.ui2-spk-rescan-text \{[^}]*white-space: nowrap/);
  });

  it('takes the arrow off the Radio title in the preview', () => {
    expect(radioCss).toMatch(/html\.ui2 #view-box #refreshBtn,/);
    expect(radioCss).not.toMatch(/html\.ui2 #view-box #refreshBtn \{/);
  });
});
