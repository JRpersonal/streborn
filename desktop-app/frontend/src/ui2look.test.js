import { describe, it, expect, afterEach, beforeEach, vi } from 'vitest';
import {
  LOOK_SEEN_KEY, UI2_FEEDBACK_URL, lookHtml, mountUi2Look, resetUi2Look, settleUi2Look,
} from './ui2look.js';

// The one-time note about the new look: who gets it, and that either button
// ends it for good.

function fakeStorage(init = {}) {
  const m = new Map(Object.entries(init));
  return {
    getItem: (k) => (m.has(k) ? m.get(k) : null),
    setItem: (k, v) => { m.set(k, String(v)); },
  };
}

function fakeEl() {
  const classes = new Set(['hidden']);
  return {
    innerHTML: '',
    onclick: null,
    classList: { add: (c) => classes.add(c), remove: (c) => classes.delete(c) },
    setAttribute() {},
    get shown() { return !classes.has('hidden'); },
  };
}

function click(el, act) {
  el.onclick({ target: { closest: () => ({ dataset: { ui2Look: act } }) }, preventDefault: () => {} });
}

// One start of the app: at boot, then right before the first list is saved.
function start(s, { atSave = () => {} } = {}) {
  vi.stubGlobal('localStorage', s);
  resetUi2Look();
  const el = fakeEl();
  const calls = { kept: 0, classic: [], opened: [] };
  const show = () => mountUi2Look(el, {
    onKeep: () => { calls.kept++; },
    onClassic: (done) => { calls.classic.push(done); },
    openUrl: (u) => { calls.opened.push(u); },
  });
  show();
  atSave();
  settleUi2Look(show);
  s.setItem('cachedBoxes', '[]');
  return { el, calls };
}

describe('the note about the new look', () => {
  beforeEach(() => { resetUi2Look(); });
  afterEach(() => { vi.unstubAllGlobals(); });

  it('shows after an update until Keep was pressed', () => {
    const s = fakeStorage({ cachedBoxes: '[]' });
    expect(start(s).el.shown).toBe(true);
    const { el, calls } = start(s);
    expect(el.shown).toBe(true);
    click(el, 'keep');
    expect(calls.kept).toBe(1);
    expect(el.shown).toBe(false);
    expect(start(s).el.shown).toBe(false);
  });

  it('is over with Classic only once the switch really happens', () => {
    const s = fakeStorage({ cachedBoxes: '[]' });
    const { el, calls } = start(s);
    click(el, 'classic');
    expect(s.getItem(LOOK_SEEN_KEY)).toBe(null);
    calls.classic[0]();
    expect(s.getItem(LOOK_SEEN_KEY)).toBe('1');
    expect(start(s).el.shown).toBe(false);
  });

  it('never shows to a newcomer, not on the second start either', () => {
    const s = fakeStorage();
    expect(start(s).el.shown).toBe(false);
    expect(start(s).el.shown).toBe(false);
  });

  it('never shows to somebody who picked a layout', () => {
    for (const v of ['0', '1']) {
      expect(start(fakeStorage({ cachedBoxes: '[]', 'str.ui2Preview': v })).el.shown, v).toBe(false);
    }
  });

  it('gets a second look when the store comes back late', () => {
    const s = fakeStorage();
    const { el } = start(s, { atSave: () => s.setItem('cachedBoxes', '[]') });
    expect(el.shown).toBe(true);
  });

  it('stays away without a usable store', () => {
    const el = start({ getItem: () => { throw new Error('blocked'); }, setItem: () => {} }).el;
    expect(el.shown).toBe(false);
  });

  it('opens the feedback thread without closing', () => {
    const { el, calls } = start(fakeStorage({ cachedBoxes: '[]' }));
    click(el, 'feedback');
    expect(calls.opened).toEqual([UI2_FEEDBACK_URL]);
    expect(el.shown).toBe(true);
  });

  it('names the menu by its own label', () => {
    expect(lookHtml()).not.toContain('{{');
  });
});
