// The ways into the sticker dialog by the keys (stickers/dialog.js): the
// entry in the "More key actions" menu (current layout, Radio in the UI 2.0
// preview) and the button of its own by the heading of Speakers > Keys and
// alarms. Each wears the out-of-date dot when a key changed since the last
// sheet, and so does the menu button. Checked with a few stand-in elements:
// the tests run without a DOM.
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { setLocale, t } from '../i18n/index.js';
import {
  STICKER_EDITOR_BTN, STICKER_ENTRIES, STICKER_MENU_ENTRY,
  stickerButtonHTML, stickerEditorButtonHTML, syncStickerEntry,
} from './dialog.js';
import { forgetReadings, keysFingerprint, noteSpeakerKeys, rememberPrinted, speakerId, stickerKeys } from './data.js';

setLocale('en');

const KITCHEN = { host: '192.0.2.1', port: 8888, deviceID: 'AABBCCDDEEFF', friendlyName: 'Kitchen', model: 'SoundTouch 20', kind: 'STR' };
const PRESETS = [{ slot: 1, name: 'Jazz FM', type: 'radio', stream_url: 'https://stream.example.com/jazz' }];

function fakeStorage() {
  const m = new Map();
  return { getItem: (k) => (m.has(k) ? m.get(k) : null), setItem: (k, v) => m.set(k, String(v)), removeItem: (k) => m.delete(k) };
}

function fakeEl() {
  const cls = new Set(['hidden']);
  return {
    dataset: {},
    title: '',
    textContent: '',
    onclick: null,
    classList: {
      toggle: (c, on) => { if (on) cls.add(c); else cls.delete(c); },
      contains: (c) => cls.has(c),
    },
  };
}

// page puts stand-ins for the given ids into a fake document.
function page(ids) {
  const els = Object.fromEntries(ids.map((id) => [id, fakeEl()]));
  globalThis.document = { getElementById: (id) => els[id] || null };
  return els;
}

const shown = (el) => !el.classList.contains('hidden');

function makeStale(stale) {
  const storage = fakeStorage();
  rememberPrinted({ [speakerId(KITCHEN)]: keysFingerprint(stickerKeys(KITCHEN, PRESETS)) }, storage);
  const keys = stale ? PRESETS.map((p) => ({ ...p, name: 'Jazz 24' })) : PRESETS;
  noteSpeakerKeys(KITCHEN, keys, storage);
}

describe('the ways into the sticker dialog by the keys', () => {
  beforeEach(() => forgetReadings());
  afterEach(() => { delete globalThis.document; });

  it('have ids of their own, each with its own dot and sentence', () => {
    const ids = STICKER_ENTRIES.flatMap((e) => [e.id, e.dot, e.text]);
    expect(new Set(ids).size).toBe(ids.length);
    const menu = stickerButtonHTML();
    const own = stickerEditorButtonHTML();
    expect(menu).toContain(`id="${STICKER_MENU_ENTRY}"`);
    expect(menu).toContain('role="menuitem"');
    expect(own).toContain(`id="${STICKER_EDITOR_BTN}"`);
    // The key editor's is a plain button in sight, not a menu entry.
    expect(own).not.toContain('role="menuitem"');
    expect(own).not.toContain('tabindex="-1"');
    expect(own).toContain(t('stickers.btn'));
    for (const html of [menu, own]) expect(html).toMatch(/class="sticker-stale-dot hidden"/);
    expect(own).not.toContain(`id="${STICKER_ENTRIES[0].dot}"`);
  });

  it('all wear the dot when a key changed since the last sheet, and lose it once printed', () => {
    const els = page(['stickerPrintBtn', 'stickerStaleDot', 'stickerStaleText', 'keyActionsStaleDot',
      'kaeStickerBtn', 'kaeStickerStaleDot', 'kaeStickerStaleText']);
    makeStale(true);
    syncStickerEntry();
    for (const id of ['stickerStaleDot', 'keyActionsStaleDot', 'kaeStickerStaleDot']) expect(shown(els[id]), id).toBe(true);
    for (const id of ['stickerStaleText', 'kaeStickerStaleText']) expect(els[id].textContent).toBe(` (${t('stickers.stale')})`);
    for (const id of ['stickerPrintBtn', 'kaeStickerBtn']) {
      expect(els[id].title).toBe(t('stickers.stale'));
      expect(typeof els[id].onclick).toBe('function');
    }

    makeStale(false);
    syncStickerEntry();
    for (const id of ['stickerStaleDot', 'keyActionsStaleDot', 'kaeStickerStaleDot']) expect(shown(els[id]), id).toBe(false);
    expect(els.kaeStickerStaleText.textContent).toBe('');
    expect(els.kaeStickerBtn.title).toBe(t('stickers.btnTitle'));
  });

  it('marks the key editor\'s button alone when it is the only way in on the page', () => {
    const els = page(['kaeStickerBtn', 'kaeStickerStaleDot', 'kaeStickerStaleText']);
    makeStale(true);
    syncStickerEntry();
    expect(shown(els.kaeStickerStaleDot)).toBe(true);
  });

  it('marks the menu button even with the menu entry not drawn', () => {
    const els = page(['keyActionsStaleDot']);
    makeStale(true);
    syncStickerEntry();
    expect(shown(els.keyActionsStaleDot)).toBe(true);
  });
});
