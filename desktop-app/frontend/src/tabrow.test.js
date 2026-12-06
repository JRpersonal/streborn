// The shared row of tabs (tabrow.js) that Music services and the UI 2.0
// Speakers area draw: the markup, the status line, the selection and the
// keys. The rows in a running app are pinned by
// e2e/specs/desktop-music-services-tabs.spec.mjs and
// e2e/specs/desktop-ui2-speakers-nav.spec.mjs.
import { describe, it, expect, vi } from 'vitest';
import { readFileSync } from 'node:fs';
import { markTabs, paintTabState, tabHTML, tabIndexFor, tabRowHTML, toneOf, wireTabRow } from './tabrow.js';

// A tab as small as the helpers need it: attributes, a dataset, a focus.
function fakeTab(id) {
  const attrs = {};
  return {
    id,
    dataset: {},
    tabIndex: -1,
    focused: false,
    setAttribute(k, v) { attrs[k] = String(v); },
    getAttribute(k) { return k in attrs ? attrs[k] : null; },
    removeAttribute(k) { delete attrs[k]; },
    focus() { this.focused = true; },
    closest() { return this; },
  };
}

function fakeRow(ids) {
  const tabs = ids.map(fakeTab);
  return { tabs, querySelectorAll: () => tabs, contains: (b) => tabs.includes(b) };
}

describe('the keys of a tab row', () => {
  it('moves with the arrows, wrapping, and Home and End', () => {
    expect(tabIndexFor('ArrowRight', 0, 5)).toBe(1);
    expect(tabIndexFor('ArrowRight', 4, 5)).toBe(0);
    expect(tabIndexFor('ArrowLeft', 0, 5)).toBe(4);
    expect(tabIndexFor('Home', 3, 5)).toBe(0);
    expect(tabIndexFor('End', 1, 5)).toBe(4);
    expect(tabIndexFor('ArrowDown', 1, 5)).toBe(-1);
    expect(tabIndexFor('ArrowRight', 0, 0)).toBe(-1);
    // Right to left: the arrows follow the reading direction.
    expect(tabIndexFor('ArrowLeft', 0, 5, true)).toBe(1);
    expect(tabIndexFor('ArrowRight', 0, 5, true)).toBe(4);
  });

  it('a click chooses the tab, an arrow the next one from the keyboard, other keys nothing', () => {
    const row = fakeRow(['a', 'b', 'c']);
    const choose = vi.fn();
    wireTabRow(row, '.t', choose);
    row.onclick({ target: row.tabs[1] });
    expect(choose).toHaveBeenLastCalledWith(row.tabs[1], { key: false });
    const press = (key, at) => {
      const e = { key, target: row.tabs[at], preventDefault: vi.fn() };
      row.onkeydown(e);
      return e;
    };
    expect(press('ArrowRight', 2).preventDefault).toHaveBeenCalled();
    expect(choose).toHaveBeenLastCalledWith(row.tabs[0], { key: true });
    press('End', 0);
    expect(choose).toHaveBeenLastCalledWith(row.tabs[2], { key: true });
    const calls = choose.mock.calls.length;
    expect(press('Enter', 0).preventDefault).not.toHaveBeenCalled();
    expect(choose.mock.calls.length).toBe(calls);
    // A click outside the row's tabs chooses nothing.
    row.onclick({ target: { closest: () => null } });
    expect(choose.mock.calls.length).toBe(calls);
  });
});

describe('the markup', () => {
  const tab = (o = {}) => tabHTML({
    id: 'xTab-a', cls: 'x-tab', nameId: 'xName-a', stateId: 'xState-a', nameHTML: 'Alpha', ...o,
  });

  it('a row is a tablist named by its heading', () => {
    expect(tabRowHTML({ id: 'xTabs', cls: 'x-tabs', labelledBy: 'xTitle', tabs: '<b></b>' }))
      .toBe('<div class="x-tabs tabrow" role="tablist" id="xTabs" aria-labelledby="xTitle"><b></b></div>');
    expect(tabRowHTML({ id: 'y' })).toBe('<div class="tabrow" role="tablist" id="y"></div>');
  });

  it('a tab: the name over the status line, named by both, the view\'s classes next to the shared ones', () => {
    expect(tab({ selected: true, controls: 'xPanel-a', attrs: 'data-k="a"', state: 'Ready', tone: 'ok' })).toBe(
      '<button type="button" role="tab" class="x-tab tabrow-tab" id="xTab-a" data-k="a" aria-controls="xPanel-a"'
      + ' aria-selected="true" tabindex="0" aria-labelledby="xName-a xState-a">'
      + '<span class="x-tab-name tabrow-name" id="xName-a">Alpha</span> '
      + '<span class="x-tab-state tabrow-state" id="xState-a" data-tone="ok">Ready</span></button>',
    );
  });

  it('an unselected tab is out of the Tab order; the status is escaped, the tone kept to the known ones', () => {
    const html = tab({ state: '<b>&', tone: 'loud', title: 'A "tip"' });
    expect(html).toContain('aria-selected="false" tabindex="-1"');
    expect(html).not.toContain('aria-controls');
    expect(html).toContain('data-tone="muted" title="A &quot;tip&quot;">&lt;b&gt;&amp;</span>');
    expect(toneOf('warn')).toBe('warn');
    expect(toneOf(undefined)).toBe('muted');
  });
});

describe('painting and selecting', () => {
  it('a status line takes its words, tone and tip, and drops the tip again', () => {
    const el = fakeTab('s');
    el.textContent = '';
    paintTabState(el, { text: 'Updates: 2', tone: 'warn', title: 'Two speakers' });
    expect(el.textContent).toBe('Updates: 2');
    expect(el.dataset.tone).toBe('warn');
    expect(el.getAttribute('title')).toBe('Two speakers');
    paintTabState(el, {});
    expect(el.textContent).toBe('');
    expect(el.dataset.tone).toBe('muted');
    expect(el.getAttribute('title')).toBeNull();
    expect(() => paintTabState(null, { text: 'x' })).not.toThrow();
  });

  it('one tab selected and the only Tab stop; focus puts the keyboard on it', () => {
    const row = fakeRow(['a', 'b', 'c']);
    markTabs(row, '.t', (b) => b.id === 'b');
    expect(row.tabs.map((b) => b.getAttribute('aria-selected'))).toEqual(['false', 'true', 'false']);
    expect(row.tabs.map((b) => b.tabIndex)).toEqual([-1, 0, -1]);
    expect(row.tabs.some((b) => b.focused)).toBe(false);
    markTabs(row, '.t', (b) => b.id === 'c', { focus: true });
    expect(row.tabs.map((b) => b.focused)).toEqual([false, false, true]);
    expect(() => markTabs(null, '.t', () => true)).not.toThrow();
  });
});

describe('one look for both rows', () => {
  const style = readFileSync(new URL('./style.css', import.meta.url), 'utf8');
  const shell = readFileSync(new URL('./shell2/shell2.css', import.meta.url), 'utf8');

  it('the shared classes carry the look, no row has a look of its own', () => {
    expect(style).toMatch(/\.tabrow-tab \{[^}]*border-bottom: 3px solid transparent/);
    expect(style).toMatch(/\.tabrow-tab\[aria-selected="true"\] \{ border-bottom-color: var\(--brand\); \}/);
    expect(shell).toMatch(/html\.ui2 \.tabrow \.tabrow-tab\[aria-selected="true"\] \{ border-bottom-color: var\(--u-accent\); \}/);
    for (const css of [style, shell]) expect(css).not.toMatch(/\.ms-tab(-name|-state)?[\s:[{]/);
  });
});
