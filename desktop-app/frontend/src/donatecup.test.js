// The coffee cup in the donate card (donatecup.js): five taps fold the card
// into the lone cup, one tap on that cup brings it back, the look is kept in
// localStorage and on the Go side, and the Go copy wins at start. Without a DOM: the hosts are fakes with
// just what the module touches.
import { describe, it, expect, beforeEach, vi } from 'vitest';
import { readFileSync } from 'node:fs';

vi.mock('./api.js', () => ({
  GetDonateCard: vi.fn(),
  SetDonateCard: vi.fn(),
}));

import { GetDonateCard, SetDonateCard } from './api.js';
import {
  DONATE_CUP_KEY,
  TAPS,
  TAP_GAP_MS,
  applyDonateLook,
  cupAttrs,
  donateLook,
  nextLook,
  normalizeLook,
  quietHTML,
  resetTaps,
  switchLook,
  syncDonateLook,
  tapCup,
} from './donatecup.js';
import { setLocale } from './i18n/index.js';
import en from './i18n/bundles/en.json';

function memoryStorage() {
  const m = new Map();
  return {
    getItem: (k) => (m.has(k) ? m.get(k) : null),
    setItem: (k, v) => { m.set(k, String(v)); },
    removeItem: (k) => { m.delete(k); },
  };
}

// fakeCup: what the click handler finds as e.target.
function fakeCup() {
  const classes = new Set(['dc-cup']);
  return {
    classes,
    classList: {
      add: (...c) => c.forEach((x) => classes.add(x)),
      remove: (...c) => c.forEach((x) => classes.delete(x)),
      contains: (c) => classes.has(c),
    },
    offsetWidth: 10,
    closest: (sel) => (sel === '.dc-cup' ? cupRef.current : null),
  };
}
const cupRef = { current: null };

// A host node with just what applyDonateLook and the listeners touch. It is
// off screen (no client rects), so a switch happens without the scene.
function fakeHost() {
  const classes = new Set();
  const children = [];
  const listeners = {};
  const cup = fakeCup();
  return {
    classes,
    children,
    listeners,
    cup,
    classList: {
      add: (...c) => c.forEach((x) => classes.add(x)),
      remove: (...c) => c.forEach((x) => classes.delete(x)),
      toggle: (c, on) => (on ? classes.add(c) : classes.delete(c)),
      contains: (c) => classes.has(c),
    },
    querySelector: (sel) => (sel.includes('.dc-quiet') && !sel.includes(':not') ? children.find((n) => n.cls === 'dc-quiet') || null : null),
    querySelectorAll: () => [],
    insertAdjacentHTML: (_where, html) => {
      const n = { cls: html.includes('class="dc-quiet"') ? 'dc-quiet' : 'other', html };
      n.remove = () => children.splice(children.indexOf(n), 1);
      children.push(n);
    },
    addEventListener: (type, fn) => { listeners[type] = fn; },
    contains: () => true,
    getClientRects: () => [],
  };
}

const docWith = (hosts) => ({ getElementById: (id) => hosts[id] || null });

beforeEach(() => {
  vi.stubGlobal('localStorage', memoryStorage());
  GetDonateCard.mockReset();
  SetDonateCard.mockReset();
  SetDonateCard.mockResolvedValue(undefined);
  resetTaps();
  setLocale('en');
});

describe('the looks', () => {
  it('are two: the card and the cup', () => {
    expect(nextLook('card')).toBe('cup');
    expect(nextLook('cup')).toBe('card');
    expect(nextLook('junk')).toBe('cup');
  });

  it('read the stored "1" (PR #2637) and "line" (PR #2641) as the cup, and nothing else unknown', () => {
    expect(normalizeLook('1')).toBe('cup');
    expect(normalizeLook('line')).toBe('cup');
    expect(nextLook('line')).toBe('card');
    for (const v of ['card', 'cup']) expect(normalizeLook(v)).toBe(v);
    for (const v of [null, undefined, '', '0', 'Card', 'hidden']) expect(normalizeLook(v)).toBe(null);
  });

  it('start as the card on a fresh install', () => {
    expect(donateLook()).toBe('card');
  });
});

describe('the taps', () => {
  it('switch on the fifth quick tap, not before', () => {
    const cup = fakeCup();
    for (let i = 1; i < TAPS; i++) expect(tapCup(cup, null, i * 100)).toBe(null);
    expect(donateLook()).toBe('card');
    expect(tapCup(cup, null, TAPS * 100)).toBe('cup');
    expect(localStorage.getItem(DONATE_CUP_KEY)).toBe('cup');
    expect(SetDonateCard).toHaveBeenLastCalledWith('cup');
  });

  it('start counting again after a pause', () => {
    const cup = fakeCup();
    let at = 0;
    for (let i = 0; i < TAPS - 1; i++) tapCup(cup, null, (at += 100));
    at += TAP_GAP_MS + 1;
    for (let i = 0; i < TAPS - 1; i++) expect(tapCup(cup, null, (at += 100))).toBe(null);
    expect(tapCup(cup, null, (at += 100))).toBe('cup');
  });

  it('fold with five, unfold with one, and keep each look, here and on the Go side', () => {
    const cup = fakeCup();
    let at = 0;
    for (let i = 0; i < TAPS - 1; i++) tapCup(cup, null, (at += 100));
    expect(tapCup(cup, null, (at += 100))).toBe('cup');
    expect(localStorage.getItem(DONATE_CUP_KEY)).toBe('cup');
    // One tap on the folded line after a pause opens it.
    at += TAP_GAP_MS + 1;
    expect(tapCup(cup, null, at)).toBe('card');
    expect(localStorage.getItem(DONATE_CUP_KEY)).toBe(null);
    // And the next fold needs five fresh taps again.
    at += TAP_GAP_MS + 1;
    for (let i = 0; i < TAPS - 1; i++) expect(tapCup(cup, null, (at += 100))).toBe(null);
    expect(tapCup(cup, null, (at += 100))).toBe('cup');
    at += TAP_GAP_MS * 10;
    expect(tapCup(cup, null, at)).toBe('card');
    expect(SetDonateCard.mock.calls.map((c) => c[0])).toEqual(['cup', 'card', 'cup', 'card']);
  });

  it('stay folded on a sixth or seventh tap of the same burst, and open on the next after a pause', () => {
    const cup = fakeCup();
    let at = 0;
    for (let i = 0; i < TAPS - 1; i++) tapCup(cup, null, (at += 300));
    expect(tapCup(cup, null, (at += 300))).toBe('cup');
    // The sixth and seventh click, each within the gap of the one before:
    // swallowed, and each one keeps the burst going.
    expect(tapCup(cup, null, (at += 300))).toBe(null);
    expect(tapCup(cup, null, (at += TAP_GAP_MS))).toBe(null);
    expect(donateLook()).toBe('cup');
    expect(localStorage.getItem(DONATE_CUP_KEY)).toBe('cup');
    // After a pause one tap opens it.
    expect(tapCup(cup, null, (at += TAP_GAP_MS + 1))).toBe('card');
    expect(SetDonateCard.mock.calls.map((c) => c[0])).toEqual(['cup', 'card']);
  });

  it('unfold a card stored folded by an older build with one tap', () => {
    localStorage.setItem(DONATE_CUP_KEY, 'line');
    expect(donateLook()).toBe('cup');
    expect(tapCup(fakeCup(), null, 100)).toBe('card');
  });

  it('come from clicks and from Enter or Space on the cup, never from the donate buttons', () => {
    const host = fakeHost();
    applyDonateLook(host, 'card');
    cupRef.current = host.cup;
    const onCup = { target: host.cup, preventDefault: vi.fn() };
    const onButton = { target: { closest: () => null }, preventDefault: vi.fn() };
    // The buttons: any number of clicks, no switch.
    for (let i = 0; i < 10; i++) host.listeners.click(onButton);
    expect(donateLook()).toBe('card');
    // Two clicks, Enter, Space, and an ignored letter and key repeat.
    host.listeners.click(onCup);
    host.listeners.click(onCup);
    host.listeners.keydown({ ...onCup, key: 'Enter' });
    host.listeners.keydown({ ...onCup, key: 'a' });
    host.listeners.keydown({ ...onCup, key: ' ', repeat: true });
    host.listeners.keydown({ ...onCup, key: ' ' });
    expect(donateLook()).toBe('card');
    host.listeners.click(onCup);
    expect(donateLook()).toBe('cup');
    expect(onCup.preventDefault).toHaveBeenCalled();
    // Folded: one more Enter in the same burst keeps it folded; after a
    // pause one Enter brings the card back.
    host.listeners.keydown({ ...onCup, key: 'Enter' });
    expect(donateLook()).toBe('cup');
    const later = globalThis.performance.now() + TAP_GAP_MS * 3;
    const spy = vi.spyOn(globalThis.performance, 'now').mockReturnValue(later);
    host.listeners.keydown({ ...onCup, key: 'Enter' });
    spy.mockRestore();
    expect(donateLook()).toBe('card');
  });
});

describe('the hosts', () => {
  it('fold into the lone cup, then come back whole', () => {
    const hosts = { ui2Support: fakeHost(), donateSide: fakeHost() };
    switchLook(docWith(hosts));
    for (const h of Object.values(hosts)) {
      expect(h.classes.has('dc-folded')).toBe(true);
      expect(h.children.filter((n) => n.cls === 'dc-quiet')).toHaveLength(1);
    }
    switchLook(docWith(hosts));
    for (const h of Object.values(hosts)) {
      expect(h.classes.has('dc-folded')).toBe(false);
      expect(h.children).toHaveLength(0);
    }
  });

  it('take the stored look at mount, once', () => {
    localStorage.setItem(DONATE_CUP_KEY, 'cup');
    const h = fakeHost();
    applyDonateLook(h);
    applyDonateLook(h);
    expect(h.classes.has('dc-folded')).toBe(true);
    expect(h.children).toHaveLength(1);
  });

  it('survive storage that throws', () => {
    vi.stubGlobal('localStorage', { getItem: () => { throw new Error('blocked'); }, setItem: () => { throw new Error('blocked'); }, removeItem: () => { throw new Error('blocked'); } });
    expect(donateLook()).toBe('card');
    expect(() => switchLook(null)).not.toThrow();
    expect(donateLook()).toBe('cup');
  });
});

describe('the Go copy', () => {
  it('wins at start and is copied into localStorage and onto the hosts', async () => {
    const hosts = { ui2Support: fakeHost() };
    applyDonateLook(hosts.ui2Support);
    GetDonateCard.mockResolvedValue('cup');
    expect(await syncDonateLook(docWith(hosts))).toBe('cup');
    expect(localStorage.getItem(DONATE_CUP_KEY)).toBe('cup');
    expect(hosts.ui2Support.classes.has('dc-folded')).toBe(true);
    expect(SetDonateCard).not.toHaveBeenCalled();
  });

  it('brings a folded card back after the WebView lost its storage', async () => {
    GetDonateCard.mockResolvedValue('cup');
    const hosts = { donateSide: fakeHost() };
    applyDonateLook(hosts.donateSide);
    expect(hosts.donateSide.classes.has('dc-folded')).toBe(false);
    expect(await syncDonateLook(docWith(hosts))).toBe('cup');
    expect(hosts.donateSide.classes.has('dc-folded')).toBe(true);
  });

  it('is filled from localStorage when it has none yet, an older build\'s "1" or "line" as the cup', async () => {
    for (const old of ['1', 'line']) {
      resetTaps();
      SetDonateCard.mockClear();
      localStorage.setItem(DONATE_CUP_KEY, old);
      GetDonateCard.mockResolvedValue('');
      expect(await syncDonateLook(docWith({}))).toBe('cup');
      expect(SetDonateCard).toHaveBeenCalledWith('cup');
    }
  });

  it('reads an older build\'s "line" from the Go side as the cup', async () => {
    GetDonateCard.mockResolvedValue('line');
    expect(await syncDonateLook(docWith({}))).toBe('cup');
    expect(localStorage.getItem(DONATE_CUP_KEY)).toBe('cup');
  });

  it('is not written for the plain card', async () => {
    GetDonateCard.mockResolvedValue('');
    expect(await syncDonateLook(docWith({}))).toBe('card');
    expect(SetDonateCard).not.toHaveBeenCalled();
  });

  it('missing (an older build) leaves the localStorage look', async () => {
    localStorage.setItem(DONATE_CUP_KEY, 'cup');
    GetDonateCard.mockRejectedValue(Object.assign(new Error('missing'), { code: 'MISSING_BINDING' }));
    expect(await syncDonateLook(docWith({}))).toBe('cup');
  });

  it('loses to taps made while it was still answering', async () => {
    let answer;
    GetDonateCard.mockReturnValue(new Promise((r) => { answer = r; }));
    const pending = syncDonateLook(docWith({}));
    switchLook(null);
    answer('card');
    expect(await pending).toBe('cup');
    expect(localStorage.getItem(DONATE_CUP_KEY)).toBe('cup');
  });
});

describe('the words and the markup', () => {
  it('fold into the cup and the card\'s words, named from the bundles', () => {
    expect(quietHTML()).toContain('&#9749;');
    expect(quietHTML()).toContain(`aria-label="${en['donateCup.cup']}"`);
    expect(quietHTML()).toContain('class="dc-quiet-text"');
    expect(quietHTML().replace(/<[^>]*>/g, '')).toBe(`&#9749;${en['footer.donateSlogan'].replace(/'/g, '&#39;')}`);
    expect(en['donateCup.thanks']).toBeUndefined();
  });

  it('make the cup in both cards focusable, without a hint in its name', () => {
    expect(cupAttrs()).toMatch(/tabindex="0"/);
    expect(cupAttrs()).toMatch(/role="button"/);
    expect(en['donateCup.cup'].toLowerCase()).not.toMatch(/tap|click|hide|fold/);
    const markup = readFileSync(new URL('./shell2/markup.js', import.meta.url), 'utf8');
    expect(markup).toMatch(/class="ui2-support-cup dc-cup" \$\{cupAttrs\(\)\}/);
    const main = readFileSync(new URL('./main.js', import.meta.url), 'utf8');
    expect(main).toMatch(/class="donate-icon dc-cup" \$\{cupAttrs\(\)\}/);
  });

  it('keep the old secret phrase hook out of the search', () => {
    const search = readFileSync(new URL('./views/music/search.js', import.meta.url), 'utf8');
    expect(search).not.toMatch(/testerspass|donatecup|searchOrPass/i);
  });
});
