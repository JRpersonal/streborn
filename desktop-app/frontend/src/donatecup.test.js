// The coffee cup in the donate card (donatecup.js): five taps step the card
// through its three looks, the look is kept in localStorage and on the Go
// side, and the Go copy wins at start. Without a DOM: the hosts are fakes with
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
import de from './i18n/bundles/de.json';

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
  it('cycle card, line, cup and back to the card', () => {
    expect(nextLook('card')).toBe('line');
    expect(nextLook('line')).toBe('cup');
    expect(nextLook('cup')).toBe('card');
    expect(nextLook('junk')).toBe('line');
  });

  it('read the first version\'s stored "1" as the line, and nothing else unknown', () => {
    expect(normalizeLook('1')).toBe('line');
    for (const v of ['card', 'line', 'cup']) expect(normalizeLook(v)).toBe(v);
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
    expect(tapCup(cup, null, TAPS * 100)).toBe('line');
    expect(localStorage.getItem(DONATE_CUP_KEY)).toBe('line');
    expect(SetDonateCard).toHaveBeenLastCalledWith('line');
  });

  it('start counting again after a pause', () => {
    const cup = fakeCup();
    let at = 0;
    for (let i = 0; i < TAPS - 1; i++) tapCup(cup, null, (at += 100));
    at += TAP_GAP_MS + 1;
    for (let i = 0; i < TAPS - 1; i++) expect(tapCup(cup, null, (at += 100))).toBe(null);
    expect(tapCup(cup, null, (at += 100))).toBe('line');
  });

  it('step through all three looks and keep each one, here and on the Go side', () => {
    const cup = fakeCup();
    let at = 0;
    const five = () => { let r = null; for (let i = 0; i < TAPS; i++) r = tapCup(cup, null, (at += 100)); at += TAP_GAP_MS * 2; return r; };
    expect(five()).toBe('line');
    expect(five()).toBe('cup');
    expect(localStorage.getItem(DONATE_CUP_KEY)).toBe('cup');
    expect(five()).toBe('card');
    expect(localStorage.getItem(DONATE_CUP_KEY)).toBe(null);
    expect(SetDonateCard.mock.calls.map((c) => c[0])).toEqual(['line', 'cup', 'card']);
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
    expect(donateLook()).toBe('line');
    expect(onCup.preventDefault).toHaveBeenCalled();
  });
});

describe('the hosts', () => {
  it('fold into the quiet line, then the cup alone, then come back whole', () => {
    const hosts = { ui2Support: fakeHost(), donateSide: fakeHost() };
    switchLook(docWith(hosts));
    for (const h of Object.values(hosts)) {
      expect(h.classes.has('dc-folded')).toBe(true);
      expect(h.classes.has('dc-cup-only')).toBe(false);
      expect(h.children.filter((n) => n.cls === 'dc-quiet')).toHaveLength(1);
    }
    switchLook(docWith(hosts));
    for (const h of Object.values(hosts)) {
      expect(h.classes.has('dc-folded')).toBe(true);
      expect(h.classes.has('dc-cup-only')).toBe(true);
      expect(h.children.filter((n) => n.cls === 'dc-quiet')).toHaveLength(1);
    }
    switchLook(docWith(hosts));
    for (const h of Object.values(hosts)) {
      expect(h.classes.has('dc-folded')).toBe(false);
      expect(h.classes.has('dc-cup-only')).toBe(false);
      expect(h.children).toHaveLength(0);
    }
  });

  it('take the stored look at mount, once', () => {
    localStorage.setItem(DONATE_CUP_KEY, 'cup');
    const h = fakeHost();
    applyDonateLook(h);
    applyDonateLook(h);
    expect(h.classes.has('dc-cup-only')).toBe(true);
    expect(h.children).toHaveLength(1);
  });

  it('survive storage that throws', () => {
    vi.stubGlobal('localStorage', { getItem: () => { throw new Error('blocked'); }, setItem: () => { throw new Error('blocked'); }, removeItem: () => { throw new Error('blocked'); } });
    expect(donateLook()).toBe('card');
    expect(() => switchLook(null)).not.toThrow();
    expect(donateLook()).toBe('line');
  });
});

describe('the Go copy', () => {
  it('wins at start and is copied into localStorage and onto the hosts', async () => {
    localStorage.setItem(DONATE_CUP_KEY, 'line');
    const hosts = { ui2Support: fakeHost() };
    applyDonateLook(hosts.ui2Support);
    GetDonateCard.mockResolvedValue('cup');
    expect(await syncDonateLook(docWith(hosts))).toBe('cup');
    expect(localStorage.getItem(DONATE_CUP_KEY)).toBe('cup');
    expect(hosts.ui2Support.classes.has('dc-cup-only')).toBe(true);
    expect(SetDonateCard).not.toHaveBeenCalled();
  });

  it('brings a folded card back after the WebView lost its storage', async () => {
    GetDonateCard.mockResolvedValue('line');
    const hosts = { donateSide: fakeHost() };
    applyDonateLook(hosts.donateSide);
    expect(hosts.donateSide.classes.has('dc-folded')).toBe(false);
    expect(await syncDonateLook(docWith(hosts))).toBe('line');
    expect(hosts.donateSide.classes.has('dc-folded')).toBe(true);
  });

  it('is filled from localStorage when it has none yet, the first version\'s "1" included', async () => {
    localStorage.setItem(DONATE_CUP_KEY, '1');
    GetDonateCard.mockResolvedValue('');
    expect(await syncDonateLook(docWith({}))).toBe('line');
    expect(SetDonateCard).toHaveBeenCalledWith('line');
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
    answer('cup');
    expect(await pending).toBe('line');
    expect(localStorage.getItem(DONATE_CUP_KEY)).toBe('line');
  });
});

describe('the words and the markup', () => {
  it('come from the bundles', () => {
    expect(quietHTML()).toContain(en['donateCup.thanks']);
    expect(quietHTML()).toContain('&#9749;');
    expect(cupAttrs()).toContain(`aria-label="${en['donateCup.cup']}"`);
    setLocale('de');
    expect(quietHTML()).toContain(de['donateCup.thanks']);
    setLocale('en');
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
