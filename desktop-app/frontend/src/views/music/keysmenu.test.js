// Transfer and the "More key actions" menu by the keys: Transfer is a small
// button of its own, the menu holds Print stickers (discussion #2272, then
// Transfer out of the menu so people find it); on Radio in the UI 2.0 preview
// the menu holds Transfer too, as an entry of its own. Checked here without a
// DOM: the markup, the menu semantics, the arrow-key arithmetic, the
// aria-disabled switch, and that both keep their ids and handlers.
import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { setLocale, t } from '../../i18n/index.js';
import {
  TRANSFER_BTN, TRANSFER_ICON, UI2_RADIO_TRANSFER_ITEM, isItemDisabled, keyActionsMenuHTML, nextIndex, radioTransferItemHTML, setItemDisabled, transferButtonHTML,
} from './keysmenu.js';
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

describe('the Music view shows Transfer as a button and keeps Print stickers in the menu', () => {
  const view = musicViewMarkup();
  const rowAt = view.indexOf('<div class="preset-copy-row">');
  const row = view.slice(rowAt, view.indexOf('id="stickerHint"'));
  const menuAt = view.indexOf('id="keyActionsMenu"');
  const menu = view.slice(menuAt, view.indexOf('</div>', menuAt));
  const transferTag = () => {
    const at = view.indexOf('id="presetTransferBtn"');
    return view.slice(view.lastIndexOf('<button', at), view.indexOf('>', at) + 1);
  };

  it('Transfer is a visible small button under the keys, before the menu, not in it', () => {
    expect(rowAt).toBeGreaterThan(-1);
    expect(row).toContain('id="presetTransferBtn"');
    expect(row.indexOf('id="presetTransferBtn"')).toBeLessThan(row.indexOf('id="keyActions"'));
    expect(menu).not.toContain('presetTransferBtn');
    const tag = transferTag();
    expect(tag).toMatch(/class="btn btn-mini preset-transfer-btn"/);
    expect(tag).not.toContain('role="menuitem"');
    expect(tag).not.toContain('tabindex="-1"');
    expect(row).toContain(`>${t('presets.transferBtn')}</span>`);
  });

  it('the menu holds Print stickers only, with its old id, out of the Tab order', () => {
    expect(menu.match(/role="menuitem"/g)).toHaveLength(1);
    expect(menu).toMatch(/<button class="key-actions-item sticker-print-btn" id="stickerPrintBtn" type="button" role="menuitem" tabindex="-1"/);
    expect(menu).toContain(`>${t('stickers.btn')}</span>`);
  });

  it('Transfer starts off by aria-disabled, never with the disabled attribute', () => {
    const tag = transferTag();
    expect(tag).toContain('aria-disabled="true"');
    expect(tag).not.toMatch(/\sdisabled(\s|>|$)/);
  });

  it('keeps the one-time sticker hint under the keys, outside the menu', () => {
    expect(menu).not.toContain('stickerHint');
    expect(view).toContain('id="stickerHint"');
  });

  it('shows one Transfer and one Print stickers button', () => {
    expect(view.match(/id="presetTransferBtn"/g)).toHaveLength(1);
    expect(view.match(/id="stickerPrintBtn"/g)).toHaveLength(1);
  });

  it('transferButtonHTML is that button', () => {
    expect(row).toContain(transferButtonHTML());
    expect(transferButtonHTML()).toContain(`id="${TRANSFER_BTN}"`);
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

describe('Transfer keeps its behaviour as a button of its own', () => {
  const src = readFileSync(new URL('./presets.js', import.meta.url), 'utf8');
  const fn = (name) => {
    const at = src.indexOf(name);
    return src.slice(at, src.indexOf('\n}', at));
  };

  it('is off by aria-disabled with no other speaker or while a copy runs', () => {
    expect(fn('export function updatePresetTransferRow')).toContain('setItemDisabled(btn, !ok || transferBusy);');
    expect(src).not.toMatch(/btn\.disabled\s*=/);
  });

  it('does nothing when pressed while off', () => {
    expect(fn('export async function startTransfer')).toContain('if (transferBusy || isItemDisabled(btn)) return;');
  });

  it('gives the keyboard back to the Transfer button pressed after the review, or to the menu button for a menu entry', () => {
    const flow = fn('export async function startTransfer');
    expect(flow).toContain('const home = transferFocusHome(btn);');
    expect(flow).toMatch(/reviewed !== 'closed'[^\n]*home\.focus\(\)/);
    const home = fn('function transferFocusHome');
    expect(home).toContain("origin.closest('[role=\"menu\"]')");
    expect(home).toContain('$(KEY_ACTIONS_BTN)');
  });
});

describe('Radio\'s Transfer entry in the menu (UI 2.0 preview)', () => {
  const html = radioTransferItemHTML();
  const tag = html.slice(0, html.indexOf('>') + 1);

  it('is a menu entry with its own id, the Transfer icon and words', () => {
    expect(tag).toContain(`id="${UI2_RADIO_TRANSFER_ITEM}"`);
    expect(tag).toContain('role="menuitem"');
    expect(tag).toContain('tabindex="-1"');
    expect(tag).toMatch(/class="key-actions-item preset-transfer-item"/);
    expect(html).toContain(TRANSFER_ICON);
    expect(html).toContain(`<span class="key-actions-label preset-transfer-label">${t('presets.transferBtn')}</span>`);
    expect(UI2_RADIO_TRANSFER_ITEM).not.toBe(TRANSFER_BTN);
    expect(html).not.toContain(`id="${TRANSFER_BTN}"`);
  });

  it('starts off by aria-disabled, never with the disabled attribute, and is not hidden', () => {
    expect(tag).toContain('aria-disabled="true"');
    expect(tag).not.toMatch(/\sdisabled(\s|>|$)/);
    expect(tag).not.toMatch(/\shidden(\s|>|$)/);
  });

  it('is not in the classic layout\'s menu', () => {
    expect(musicViewMarkup()).not.toContain(UI2_RADIO_TRANSFER_ITEM);
  });
});

describe('the UI 2.0 key editor shows Transfer and Print stickers as buttons, no menu', () => {
  const src = readFileSync(new URL('../../shell2/speakers/keyeditor.js', import.meta.url), 'utf8');
  const at = src.indexOf('function placeKeyActions()');
  const fn = src.slice(at, src.indexOf('\n}', at));

  it('moves Transfer first into the slot by the keys\' heading, before its own Print stickers', () => {
    expect(fn).toContain("getElementById('presetTransferBtn')");
    expect(fn).toContain('slot.insertBefore(transferBtn, slot.firstChild)');
    expect(src).toContain('<div class="kae-key-actions" id="kaeKeyActions">$' + '{stickerEditorButtonHTML()}</div>');
  });

  it('leaves the "More key actions" menu where it is (Radio takes it)', () => {
    expect(fn).not.toContain("'keyActions'");
    expect(fn).not.toContain('KEY_ACTIONS');
    expect(src).not.toContain('keyActionsMenuHTML');
  });

  it('brings a freshly drawn Print stickers up to date (its dot, its handler)', () => {
    expect(fn).toContain("slot.querySelector('#kaeStickerBtn')");
    expect(fn).toMatch(/\(moved \|\| fresh\) && typeof deps\.syncKeyActions === 'function'\) deps\.syncKeyActions\(\)/);
  });
});
