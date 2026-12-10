// Radio's own Transfer in the UI 2.0 preview: a compact button at the end of
// the keys' head line ("Keys", then the Once | Twice tabs), wired to the same
// flow as Transfer by the key editor, and its result line and review under
// that head line. Checked without a DOM.
import { readFileSync } from 'node:fs';
import { describe, it, expect } from 'vitest';
import { setLocale, t } from '../../i18n/index.js';
import { fileSource } from '../../test/source.js';
import { KEY_ACTIONS_BOX, TRANSFER_BTN, TRANSFER_ICON, UI2_RADIO_TRANSFER_BTN, keyActionsMenuHTML } from './keysmenu.js';
import { placeRadioKeyActions, transferRow, ui2KeysHeadHTML } from './ui2radio.js';

setLocale('en');

describe('the keys\' head line on Radio', () => {
  const html = ui2KeysHeadHTML();
  const at = html.indexOf(`id="${UI2_RADIO_TRANSFER_BTN}"`);
  const tag = html.slice(html.lastIndexOf('<button', at), html.indexOf('>', at) + 1);

  it('has a Transfer button after the heading, with the icon and the short label', () => {
    expect(at).toBeGreaterThan(html.indexOf('id="ui2KeysTitle"'));
    expect(at).toBeLessThan(html.indexOf('id="ui2KeysHint"'));
    expect(tag).toMatch(/class="u-btn u-btn--secondary ui2-keys-transfer"/);
    expect(html).toContain(TRANSFER_ICON);
    expect(html).toContain(`<span class="preset-transfer-label">${t('presets.transferBtn')}</span>`);
  });

  it('starts hidden and off until there is a speaker to copy to; no second id', () => {
    expect(tag).toContain(' hidden');
    expect(tag).toContain('aria-disabled="true"');
    expect(tag).not.toMatch(/\sdisabled(\s|>|$)/);
    expect(UI2_RADIO_TRANSFER_BTN).not.toBe(TRANSFER_BTN);
    expect(html).not.toContain(`id="${TRANSFER_BTN}"`);
  });

  it('puts the Once | Twice tabs between the heading and Transfer', () => {
    expect(fileSource('views/music/ui2radio.js')).toContain('if (rowTabs) keys.insertBefore(rowTabs, transfer);');
  });
});

// A minimal stand-in for a parent node with ordered children.
function fakeParent(name) {
  const p = { name, children: [] };
  p.insertBefore = (node, ref) => {
    if (node.parentNode) node.parentNode.children.splice(node.parentNode.children.indexOf(node), 1);
    const at = ref ? p.children.indexOf(ref) : -1;
    if (at < 0) p.children.push(node);
    else p.children.splice(at, 0, node);
    node.parentNode = p;
  };
  return p;
}
const fakeNode = (id) => ({
  id,
  parentNode: null,
  get nextSibling() { const c = this.parentNode.children; return c[c.indexOf(this) + 1] || null; },
  get previousElementSibling() { const c = this.parentNode.children; return c[c.indexOf(this) - 1] || null; },
});

describe('the "More key actions" menu on Radio', () => {
  it('is the one menu of the page, moved right after Transfer in the keys\' head line', () => {
    const row = fakeParent('classic row');
    const head = fakeParent('head');
    const title = fakeNode('ui2KeysTitle');
    const transfer = fakeNode(UI2_RADIO_TRANSFER_BTN);
    const hint = fakeNode('ui2KeysHint');
    const menu = fakeNode(KEY_ACTIONS_BOX);
    for (const n of [title, transfer, hint]) head.insertBefore(n, null);
    row.insertBefore(fakeNode(TRANSFER_BTN), null);
    row.insertBefore(menu, null);
    const byId = Object.fromEntries([title, transfer, hint, menu].map((n) => [n.id, n]));
    globalThis.document = {
      getElementById: (id) => byId[id] || null,
      querySelector: (sel) => (sel === '#view-box .ui2-keys-head' ? head : null),
    };
    try {
      placeRadioKeyActions();
      expect(head.children.map((n) => n.id)).toEqual(['ui2KeysTitle', UI2_RADIO_TRANSFER_BTN, KEY_ACTIONS_BOX, 'ui2KeysHint']);
      expect(row.children.map((n) => n.id)).toEqual([TRANSFER_BTN]);
      // A second call moves nothing (a menu that has the keyboard keeps it).
      let moves = 0;
      const insert = head.insertBefore;
      head.insertBefore = (...a) => { moves++; insert(...a); };
      placeRadioKeyActions();
      expect(moves).toBe(0);
    } finally {
      delete globalThis.document;
    }
  });

  it('is placed whenever Radio draws its keys, and the key editor no longer takes it', () => {
    const src = fileSource('views/music/ui2radio.js');
    const sync = src.slice(src.indexOf('export function syncUi2Keys()'));
    expect(sync.slice(0, sync.indexOf('\n}'))).toContain('placeRadioKeyActions();');
    expect(fileSource('shell2/speakers/keyeditor.js')).not.toContain("getElementById('keyActions')");
  });

  it('opens its list toward the line\'s end and keeps its dot on the button', () => {
    const css = readFileSync(new URL('./ui2radio.css', import.meta.url), 'utf8');
    expect(css).toMatch(/\.ui2-keys-head \.key-actions-menu \{[^}]*inset-inline-end: 0;/);
    expect(css).toContain('.ui2-keys-transfer[hidden] + .key-actions { margin-inline-start: auto; }');
    expect(keyActionsMenuHTML('')).toContain('id="keyActionsStaleDot"');
  });
});

describe('transferRow', () => {
  const fake = (matches) => ({ closest: (sel) => matches[sel] || null });

  it('is the row the pressed button sits in', () => {
    const kae = { name: 'kae' };
    const head = { name: 'radio head' };
    const row = { name: 'classic row' };
    expect(transferRow(fake({ '.kae-keys-head': kae, '.preset-copy-row': row }))).toBe(kae);
    expect(transferRow(fake({ '.ui2-keys-head': head }))).toBe(head);
    expect(transferRow(fake({ '.preset-copy-row': row }))).toBe(row);
    const lone = fake({});
    expect(transferRow(lone)).toBe(lone);
    expect(transferRow(null)).toBe(null);
  });

  it('places the review under Radio\'s head line too', () => {
    expect(fileSource('shell2/keycopyreview.js')).toContain("anchor.closest('.kae-keys-head') || anchor.closest('.ui2-keys-head') || anchor");
  });
});
