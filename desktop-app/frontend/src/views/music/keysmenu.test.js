// The "More key actions" menu by the keys (discussion #2272): Transfer and
// Print stickers as entries of one menu button instead of two buttons under
// the keys. Checked here without a DOM: the markup's menu semantics, the
// arrow-key arithmetic, the aria-disabled switch, and that both entries keep
// their ids and handlers.
import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { setLocale, t } from '../../i18n/index.js';
import { isItemDisabled, keyActionsMenuHTML, nextIndex, setItemDisabled } from './keysmenu.js';
import { musicViewMarkup } from './markup.js';

setLocale('en');

// A stand-in for an element: attributes only.
const fakeEl = () => {
  const attrs = new Map();
  return {
    getAttribute: (k) => (attrs.has(k) ? attrs.get(k) : null),
    setAttribute: (k, v) => attrs.set(k, String(v)),
    removeAttribute: (k) => attrs.delete(k),
    hasAttribute: (k) => attrs.has(k),
  };
};

describe('keyActionsMenuHTML', () => {
  const html = keyActionsMenuHTML('<button role="menuitem">x</button>');

  it('is a menu button named "More key actions" with a closed menu', () => {
    expect(html).toMatch(/<button type="button" class="btn btn-mini key-actions-btn" id="keyActionsBtn" aria-haspopup="menu" aria-expanded="false" aria-controls="keyActionsMenu" aria-label="More key actions" title="More key actions">/);
    expect(html).toContain('<div class="key-actions-menu" id="keyActionsMenu" role="menu" aria-labelledby="keyActionsBtn" hidden>');
    // The icon says nothing of its own; the name is on the button.
    expect(html).toMatch(/<svg[^>]*aria-hidden="true"/);
  });

  it('carries the out-of-date dot of the stickers, hidden until they are', () => {
    expect(html).toContain('id="keyActionsStaleDot"');
    expect(html).toMatch(/class="sticker-stale-dot key-actions-dot hidden"/);
  });
});

describe('the Music view holds Transfer and Print stickers in the menu', () => {
  const view = musicViewMarkup();
  const menu = view.slice(view.indexOf('id="keyActionsMenu"'), view.indexOf('</div>', view.indexOf('id="keyActionsMenu"')));

  it('as menu entries with their old ids, out of the Tab order', () => {
    expect(menu).toMatch(/<button type="button" role="menuitem" tabindex="-1" class="key-actions-item" id="presetTransferBtn"/);
    expect(menu).toMatch(/<button class="key-actions-item sticker-print-btn" id="stickerPrintBtn" type="button" role="menuitem" tabindex="-1"/);
    expect(menu.indexOf('presetTransferBtn')).toBeLessThan(menu.indexOf('stickerPrintBtn'));
    expect(menu).toContain(`>${t('presets.transferBtn')}</span>`);
    expect(menu).toContain(`>${t('stickers.btn')}</span>`);
  });

  it('Transfer starts off the menu way (aria-disabled), never with the disabled attribute', () => {
    const at = menu.indexOf('id="presetTransferBtn"');
    const tag = menu.slice(menu.lastIndexOf('<button', at), menu.indexOf('>', at));
    expect(tag).toContain('aria-disabled="true"');
    expect(tag).not.toMatch(/\sdisabled(\s|>|$)/);
  });

  it('keeps the one-time sticker hint under the keys, outside the menu', () => {
    expect(menu).not.toContain('stickerHint');
    expect(view).toContain('id="stickerHint"');
  });

  it('shows no second Transfer or Print stickers button outside the menu', () => {
    expect(view.match(/id="presetTransferBtn"/g)).toHaveLength(1);
    expect(view.match(/id="stickerPrintBtn"/g)).toHaveLength(1);
  });
});

describe('nextIndex', () => {
  it('moves down and up, wrapping at both ends', () => {
    expect(nextIndex('ArrowDown', 0, 2)).toBe(1);
    expect(nextIndex('ArrowDown', 1, 2)).toBe(0);
    expect(nextIndex('ArrowUp', 0, 2)).toBe(1);
    expect(nextIndex('ArrowUp', 1, 2)).toBe(0);
  });

  it('starts at the first (down) or last (up) entry from outside the list', () => {
    expect(nextIndex('ArrowDown', -1, 3)).toBe(0);
    expect(nextIndex('ArrowUp', -1, 3)).toBe(2);
  });

  it('jumps with Home and End, and ignores other keys and an empty list', () => {
    expect(nextIndex('Home', 1, 3)).toBe(0);
    expect(nextIndex('End', 0, 3)).toBe(2);
    expect(nextIndex('a', 0, 3)).toBe(-1);
    expect(nextIndex('ArrowDown', -1, 0)).toBe(-1);
  });
});

describe('setItemDisabled', () => {
  it('switches an entry by aria-disabled, so the keyboard still reaches it', () => {
    const el = fakeEl();
    setItemDisabled(el, true);
    expect(el.getAttribute('aria-disabled')).toBe('true');
    expect(el.hasAttribute('disabled')).toBe(false);
    expect(isItemDisabled(el)).toBe(true);
    setItemDisabled(el, false);
    expect(el.hasAttribute('aria-disabled')).toBe(false);
    expect(isItemDisabled(el)).toBe(false);
    expect(() => setItemDisabled(null, true)).not.toThrow();
  });
});

describe('Transfer keeps its behaviour as a menu entry', () => {
  const src = readFileSync(new URL('./presets.js', import.meta.url), 'utf8');
  const fn = (name) => {
    const at = src.indexOf(name);
    return src.slice(at, src.indexOf('\n}', at));
  };

  it('is off by aria-disabled with no other speaker or while a copy runs', () => {
    expect(fn('export function updatePresetTransferRow')).toContain('setItemDisabled(btn, !ok || transferBusy);');
    expect(src).not.toMatch(/btn\.disabled\s*=/);
  });

  it('does nothing when chosen while off', () => {
    expect(fn('export function wirePresetTransferRow')).toContain('if (transferBusy || isItemDisabled(btn)) return;');
  });

  it('gives the keyboard back to the menu button after the review', () => {
    expect(fn('export function wirePresetTransferRow')).toContain('const back = $(KEY_ACTIONS_BTN) || btn;');
  });
});
