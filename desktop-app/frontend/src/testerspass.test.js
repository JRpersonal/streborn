// The hidden toggle for a tester (testerspass.js): the hash, the
// normalisation, the stored state and the ribbon, without a DOM. The phrase
// itself is kept out of plain text here too, on purpose: it is decoded from
// base64 where a test needs it.
import { describe, it, expect, beforeEach, vi } from 'vitest';
import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';
import {
  TESTERS_PASS_HASH,
  TESTERS_PASS_KEY,
  applyTestersPass,
  isTestersPass,
  normalizePhrase,
  ribbonHTML,
  sha256Hex,
  stampHTML,
  testersPassOn,
  toggleTestersPass,
} from './testerspass.js';
import { setLocale } from './i18n/index.js';
import en from './i18n/bundles/en.json';

const PHRASE = Buffer.from('dGVzdCBwYXNzZWQ=', 'base64').toString('utf8');
const nodeSha = (s) => createHash('sha256').update(s, 'utf8').digest('hex');

function memoryStorage() {
  const m = new Map();
  return {
    getItem: (k) => (m.has(k) ? m.get(k) : null),
    setItem: (k, v) => { m.set(k, String(v)); },
    removeItem: (k) => { m.delete(k); },
    map: m,
  };
}

// A host node with just what applyTestersPass touches.
function fakeHost() {
  const classes = new Set();
  const children = [];
  return {
    classes,
    children,
    classList: {
      add: (...c) => c.forEach((x) => classes.add(x)),
      remove: (...c) => c.forEach((x) => classes.delete(x)),
      toggle: (c, on) => (on ? classes.add(c) : classes.delete(c)),
      contains: (c) => classes.has(c),
    },
    querySelector: (sel) => (sel.includes('.tp-ribbon') ? children.find((n) => n.cls === 'tp-ribbon') || null : null),
    querySelectorAll: () => [],
    insertAdjacentHTML: (_where, html) => {
      const n = { cls: html.includes('class="tp-ribbon"') ? 'tp-ribbon' : 'other', html };
      n.remove = () => children.splice(children.indexOf(n), 1);
      children.push(n);
    },
    getClientRects: () => [],
  };
}

beforeEach(() => {
  vi.stubGlobal('localStorage', memoryStorage());
  setLocale('en');
});

describe('the hash', () => {
  it('is the SHA-256 of the phrase, and the phrase is nowhere in the source', () => {
    expect(TESTERS_PASS_HASH).toBe(nodeSha(PHRASE));
    const src = readFileSync(new URL('./testerspass.js', import.meta.url), 'utf8').toLowerCase();
    expect(src).not.toContain(PHRASE);
    for (const f of ['./testerspass.css', './i18n/bundles/en.json', './views/music/search.js']) {
      expect(readFileSync(new URL(f, import.meta.url), 'utf8').toLowerCase(), f).not.toContain(PHRASE);
    }
  });

  it('matches node:crypto on short, multi-block and non-ASCII input', () => {
    const inputs = ['', 'a', 'abc', PHRASE, 'x'.repeat(55), 'y'.repeat(56), 'z'.repeat(64), 'q'.repeat(1000), 'Grüße, 日本語, عربى'];
    for (const s of inputs) expect(sha256Hex(s), JSON.stringify(s.slice(0, 20))).toBe(nodeSha(s));
  });
});

describe('the phrase', () => {
  it('is recognised trimmed, in any case and with any run of spaces', () => {
    const [a, b] = PHRASE.split(' ');
    for (const s of [PHRASE, `  ${PHRASE}  `, PHRASE.toUpperCase(), `${a}   ${b}`, `${a}\t${b}`, `${a[0].toUpperCase()}${a.slice(1)} ${b}`]) {
      expect(isTestersPass(s), JSON.stringify(s)).toBe(true);
    }
    expect(normalizePhrase(`  ${a.toUpperCase()} \n ${b} `)).toBe(PHRASE);
  });

  it('is not recognised with a letter more or less, glued together, or empty', () => {
    const [a, b] = PHRASE.split(' ');
    for (const s of ['', '   ', a, b, `${a}${b}`, `${a} ${b}!`, `${a}s ${b}`, `${b} ${a}`, 'rock', 'fip', null, undefined]) {
      expect(isTestersPass(s), JSON.stringify(s)).toBe(false);
    }
  });
});

describe('the stored state', () => {
  it('toggles on and off under its own key', () => {
    expect(testersPassOn()).toBe(false);
    expect(toggleTestersPass(null)).toBe(true);
    expect(localStorage.getItem(TESTERS_PASS_KEY)).toBe('1');
    expect(testersPassOn()).toBe(true);
    expect(toggleTestersPass(null)).toBe(false);
    expect(localStorage.getItem(TESTERS_PASS_KEY)).toBe(null);
  });

  it('survives storage that throws', () => {
    vi.stubGlobal('localStorage', { getItem: () => { throw new Error('blocked'); }, setItem: () => { throw new Error('blocked'); }, removeItem: () => {} });
    expect(testersPassOn()).toBe(false);
    expect(() => toggleTestersPass(null)).not.toThrow();
  });

  it('switches both hosts, the one off screen without a show', () => {
    const hosts = { ui2Support: fakeHost(), donateSide: fakeHost() };
    toggleTestersPass({ getElementById: (id) => hosts[id] || null });
    for (const h of Object.values(hosts)) {
      expect(h.classes.has('tp-passed')).toBe(true);
      expect(h.children.filter((n) => n.cls === 'tp-ribbon')).toHaveLength(1);
    }
    toggleTestersPass({ getElementById: (id) => hosts[id] || null });
    for (const h of Object.values(hosts)) {
      expect(h.classes.has('tp-passed')).toBe(false);
      expect(h.children).toHaveLength(0);
    }
  });

  it('applies the stored state at mount, once', () => {
    localStorage.setItem(TESTERS_PASS_KEY, '1');
    const h = fakeHost();
    applyTestersPass(h);
    applyTestersPass(h);
    expect(h.classes.has('tp-passed')).toBe(true);
    expect(h.children).toHaveLength(1);
  });
});

describe('the words', () => {
  it('come from the bundles, with the marks outside them', () => {
    expect(ribbonHTML()).toContain(en['testersPass.ribbon']);
    expect(ribbonHTML()).toContain(en['testersPass.ribbonTitle']);
    expect(ribbonHTML()).toContain('&#127941;');
    expect(stampHTML(true)).toContain(en['testersPass.stamp']);
    expect(stampHTML(true)).toContain('tp-confetti');
    expect(stampHTML(false)).toContain(en['testersPass.back']);
    expect(stampHTML(false)).not.toContain('tp-confetti');
  });

  it('are translated in German', () => {
    setLocale('de');
    expect(ribbonHTML()).toContain('Testlegende');
    setLocale('en');
  });
});
