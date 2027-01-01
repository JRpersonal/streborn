// "Update all speakers" in the UI 2.0 frame (updateall.js): one count and one
// set of words for the list's foot, the Speakers head (no longer the sidebar, #1587).
import { describe, it, expect, beforeAll } from 'vitest';
import { readFileSync } from 'node:fs';
import { paintUpdateAll, updateAllCount, updateAllTexts } from './updateall.js';
import { shellMarkup, speakersAreaHTML } from './markup.js';
import { setLocale } from '../i18n/index.js';
import en from '../i18n/bundles/en.json';
import de from '../i18n/bundles/de.json';

const BUNDLES = ['ar', 'de', 'en', 'es', 'fr', 'it', 'ja', 'lt', 'lv', 'nl', 'pl', 'cs', 'tr', 'uk', 'zh-Hant', 'zh-Hans', 'pt-BR', 'sv', 'da', 'nb', 'fi'];
const bundle = (l) => JSON.parse(readFileSync(new URL(`../i18n/bundles/${l}.json`, import.meta.url), 'utf8'));

beforeAll(() => setLocale('en'));

const box = (n, extra = {}) => ({ host: `192.0.2.${n}`, port: 8888, kind: 'STR', ...extra });

describe('updateAllCount', () => {
  it('counts reachable STR speakers with an update ready, as update-all does', () => {
    const boxes = [box(1), box(2, { offline: true }), box(3, { kind: 'stock' }), box(4), null];
    expect(updateAllCount(boxes, () => true)).toBe(2);
    expect(updateAllCount(boxes, (b) => b.host === '192.0.2.4')).toBe(1);
    expect(updateAllCount(boxes, undefined)).toBe(0);
    expect(updateAllCount(undefined, () => true)).toBe(0);
  });
});

describe('updateAllTexts', () => {
  it('says "Update all speakers" and how many need an update, singular and plural', () => {
    expect(updateAllTexts(1)).toEqual({ act: 'Update all speakers', due: '1 needs an update', label: 'Update all speakers, 1 needs an update' });
    expect(updateAllTexts(7)).toEqual({ act: 'Update all speakers', due: '7 need an update', label: 'Update all speakers, 7 need an update' });
  });

  it('reads the German words Jens asked for', () => {
    expect(de['updateAll.title']).toBe('Alle Lautsprecher aktualisieren');
    expect(de['ui2.updateAll.due.one']).toBe('1 braucht ein Update');
    expect(de['ui2.updateAll.due.many']).toBe('{{n}} brauchen ein Update');
    expect(de['updateAll.button']).toBe('Alle Lautsprecher aktualisieren ({{count}})');
  });

  it('has every key in all 14 bundles, the name holding the button words', () => {
    for (const l of BUNDLES) {
      const b = bundle(l);
      for (const k of ['ui2.updateAll.due.one', 'ui2.updateAll.due.many', 'ui2.updateAll.label.one', 'ui2.updateAll.label.many']) {
        expect(b[k], `${l} ${k}`).toBeTruthy();
        expect(b[k], `${l} ${k}`).not.toMatch(/—/);
      }
      expect(b['ui2.updateAll.due.many'], l).toContain('{{n}}');
      expect(b['ui2.updateAll.label.many'], l).toContain('{{n}}');
      // Label in name (WCAG 2.5.3): the accessible name starts with the words
      // on the button.
      expect(b['ui2.updateAll.label.one'].startsWith(b['updateAll.title']), l).toBe(true);
      expect(b['ui2.updateAll.label.many'].startsWith(b['updateAll.title']), l).toBe(true);
      // The old "n waiting" wording is gone.
      expect(b['ui2.speakers.list.waiting'], l).toBeUndefined();
    }
    expect(en['ui2.updateAll.due.many']).toBe('{{n}} need an update');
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

describe('paintUpdateAll', () => {
  it('is in the Speakers head as the gradient blue button of "Update now", hidden at first, and not in the sidebar', () => {
    for (const html of [speakersAreaHTML(), shellMarkup()]) {
      expect(html).toContain('<div class="spa-upd" id="ui2SpkUpdAll" hidden><button type="button" class="btn btn-primary ui2-upd-all" id="ui2SpkUpdAllBtn">');
      expect(html).toContain('<span class="ui2-upd-all-act"></span><span class="ui2-upd-all-due"></span>');
    }
    // Discussion #1587: one copy fewer, the sidebar's.
    expect(shellMarkup().match(/ui2-upd-all"/g)).toHaveLength(1);
  });

  it('is hidden at 0 and shows the words and the name with a count', () => {
    const act = fakeEl();
    const due = fakeEl();
    const els = { wrap: fakeEl(), btn: fakeEl(), act, due };
    els.wrap.hidden = true;
    paintUpdateAll(els, 3, false);
    expect(els.wrap.hidden).toBe(false);
    expect(act.textContent).toBe('Update all speakers');
    expect(due.textContent).toBe('3 need an update');
    expect(els.btn.getAttribute('aria-label')).toBe('Update all speakers, 3 need an update');
    expect(els.btn.hasAttribute('aria-disabled')).toBe(false);
    paintUpdateAll(els, 3, true);
    expect(act.textContent).toBe('An update is running.');
    expect(els.btn.getAttribute('aria-disabled')).toBe('true');
    paintUpdateAll(els, 1, false);
    expect(due.textContent).toBe('1 needs an update');
    expect(els.btn.hasAttribute('aria-disabled')).toBe(false);
    paintUpdateAll(els, 0, false);
    expect(els.wrap.hidden).toBe(true);
  });
});
