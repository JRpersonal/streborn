// The sidebar's own speaker actions (sidetools.js): Search speakers again,
// moved from the Radio title to the end of the logo's row, with its busy
// state and its minimum time on screen. Update all speakers is no longer in
// the sidebar (discussion #1587).
import { describe, it, expect, beforeAll, beforeEach, afterEach, vi } from 'vitest';
import { readFileSync } from 'node:fs';
import {
  RESCAN_MIN_MS, paintSideTools, rescanHTML, resetSideTools, wireSideTools,
} from './sidetools.js';
import { configureStates, stateSearchAgain, stateSearchBusy } from './state.js';
import { shellMarkup } from './markup.js';
import { setLocale } from '../i18n/index.js';
import en from '../i18n/bundles/en.json';

const css = readFileSync(new URL('./shell2.css', import.meta.url), 'utf8');
const radioCss = readFileSync(new URL('../views/music/ui2radio.css', import.meta.url), 'utf8');

beforeAll(() => setLocale('en'));

describe('the markup', () => {
  it('is an icon button named Search speakers again', () => {
    const html = rescanHTML();
    expect(html).toContain(`id="ui2SpkRescan" aria-label="${en['topbar.refreshTitle']}" title="${en['topbar.refreshTitle']}"`);
    expect(html).toContain('<span class="ui2-spk-rescan-icon"><svg');
  });

  it('puts Search again in the logo\'s row, outside what the repaint replaces', () => {
    const html = shellMarkup();
    const top = html.indexOf('<div class="ui2-side-top">');
    const rescan = html.indexOf('id="ui2SpkRescan"');
    const speakers = html.indexOf('id="ui2Speakers"');
    expect(rescan).toBeGreaterThan(top);
    expect(rescan).toBeLessThan(speakers);
  });

  // Discussion #1587: the sidebar's big blue "Update all speakers" repeated
  // the update card, the Speakers area's own button and every row's Update
  // badge, and dominated the screen. It must not come back.
  it('has no Update all speakers in the sidebar, it stays in the Speakers area', () => {
    const html = shellMarkup();
    const side = html.slice(html.indexOf('id="ui2Sidebar"'), html.indexOf('id="ui2Tabs"'));
    expect(side).not.toContain('ui2-upd-all');
    expect(side).not.toContain('ui2SideUpdAll');
    const area = html.slice(html.indexOf('id="ui2SpkArea"'));
    expect(area).toContain('id="ui2SpkUpdAllBtn"');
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
  let ids;
  beforeEach(() => {
    vi.useFakeTimers();
    const icon = fakeEl();
    ids = {
      ui2SpkLists: fakeEl(),
      ui2SpkRescan: fakeEl({ '.ui2-spk-rescan-icon': icon }),
    };
    const root = { querySelector: (sel) => ids[sel.slice(1)] || null };
    boxes = [];
    checks = 0;
    discover = vi.fn(() => new Promise((r) => { resolveDiscover = r; }));
    configureStates({ discoverBoxes: discover, boxes: () => boxes, repaint: () => paintSideTools() });
    wireSideTools(root, {
      checkAppUpdate: () => { checks += 1; },
      lists: () => ids.ui2SpkLists,
    });
  });
  afterEach(() => {
    resetSideTools();
    vi.useRealTimers();
  });

  const btn = () => ids.ui2SpkRescan;

  it('searches once, busy for at least the minimum, then lets the arrow finish its turn', async () => {
    btn().click();
    expect(discover).toHaveBeenCalledTimes(1);
    // Like the old arrow, it asks again whether a newer app exists (#597).
    expect(checks).toBe(1);
    expect(stateSearchBusy()).toBe(true);
    expect(btn().getAttribute('aria-busy')).toBe('true');
    expect(btn().getAttribute('aria-disabled')).toBe('true');
    expect(btn().classList.contains('is-busy')).toBe(true);
    expect(ids.ui2SpkLists.getAttribute('aria-busy')).toBe('true');
    // A second press while it runs starts nothing.
    btn().click();
    expect(discover).toHaveBeenCalledTimes(1);
    // The search answers at once: the busy state still holds.
    resolveDiscover([]);
    await vi.advanceTimersByTimeAsync(RESCAN_MIN_MS - 100);
    expect(stateSearchBusy()).toBe(true);
    expect(btn().getAttribute('aria-busy')).toBe('true');
    await vi.advanceTimersByTimeAsync(200);
    expect(stateSearchBusy()).toBe(false);
    expect(btn().hasAttribute('aria-busy')).toBe(false);
    expect(btn().hasAttribute('aria-disabled')).toBe(false);
    expect(ids.ui2SpkLists.hasAttribute('aria-busy')).toBe(false);
    // The arrow finishes the turn it is in, then stops (no layout here, so
    // the fallback ends it).
    expect(btn().classList.contains('is-stopping')).toBe(true);
    expect(btn().classList.contains('is-busy')).toBe(true);
    await vi.advanceTimersByTimeAsync(1400);
    expect(btn().classList.contains('is-busy')).toBe(false);
    expect(btn().classList.contains('is-stopping')).toBe(false);
  });

  it('counts what it found, the speakers that answer', async () => {
    boxes = [{ host: '192.0.2.1' }, { host: '192.0.2.2' }, { host: '192.0.2.3', offline: true }];
    const run = stateSearchAgain({ minMs: RESCAN_MIN_MS });
    resolveDiscover([]);
    await vi.advanceTimersByTimeAsync(RESCAN_MIN_MS + 10);
    expect(await run).toEqual({ failed: false, n: 2 });
  });

  it('reports a failed search', async () => {
    discover.mockImplementationOnce(() => Promise.reject(new Error('boom')));
    const run = stateSearchAgain({ minMs: RESCAN_MIN_MS });
    await vi.advanceTimersByTimeAsync(RESCAN_MIN_MS + 10);
    expect((await run).failed).toBe(true);
  });
});

describe('the look', () => {
  it('turns the arrow only without reduced motion, eased, and keeps it still and dimmed with reduced motion', () => {
    expect(css).toMatch(/@media \(prefers-reduced-motion: no-preference\) \{\s*html\.ui2 \.ui2-spk-rescan\.is-busy \.ui2-spk-rescan-icon \{ animation: spin 1\.1s cubic-bezier/);
    expect(css).toMatch(/@media \(prefers-reduced-motion: reduce\) \{\s*html\.ui2 \.ui2-spk-rescan\.is-busy \.ui2-spk-rescan-icon \{ opacity: 0\.6; \}/);
    // Busy reads without motion too: the accent arrow on the tinted disc.
    expect(css).toMatch(/\.ui2-spk-rescan\[aria-busy="true"\] \{[^}]*background: var\(--u-tint\);[^}]*color: var\(--u-accent\)/);
    // No taller than the logo's row: the speaker list keeps its height.
    expect(css).toMatch(/\.ui2-spk-rescan \{[^}]*height: 32px;[^}]*margin-block: -2px;/);
  });

  it('takes the arrow off the Radio title in the preview', () => {
    expect(radioCss).toMatch(/html\.ui2 #view-box #refreshBtn,/);
    expect(radioCss).not.toMatch(/html\.ui2 #view-box #refreshBtn \{/);
  });
});
