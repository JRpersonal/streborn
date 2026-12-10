// Transfer on Radio in the UI 2.0 preview: no button of its own in the keys'
// head line ("Keys", then the Once | Twice tabs), but the first entry of the
// "More key actions" menu that ends that line, before Print stickers. It runs
// the same flow as Transfer by the key editor, and its result line and review
// go under that head line. Checked without a DOM.
import { readFileSync } from 'node:fs';
import { describe, it, expect } from 'vitest';
import { setLocale } from '../../i18n/index.js';
import { fileSource } from '../../test/source.js';
import { KEY_ACTIONS_BOX, KEY_ACTIONS_MENU, TRANSFER_BTN, UI2_RADIO_TRANSFER_ITEM, keyActionsMenuHTML, radioTransferItemHTML } from './keysmenu.js';
import { placeRadioKeyActions, transferRow, ui2KeysHeadHTML } from './ui2radio.js';

setLocale('en');

describe('the keys\' head line on Radio', () => {
  const html = ui2KeysHeadHTML();

  it('has the heading and the keys\' description, and no Transfer button', () => {
    expect(html.indexOf('id="ui2KeysTitle"')).toBeLessThan(html.indexOf('id="ui2KeysHint"'));
    expect(html).not.toContain('<button');
    expect(html).not.toContain(UI2_RADIO_TRANSFER_ITEM);
    expect(html).not.toContain('ui2KeysTransferBtn');
    expect(html).not.toContain(`id="${TRANSFER_BTN}"`);
  });

  it('puts the Once | Twice tabs between the heading and the description', () => {
    expect(fileSource('views/music/ui2radio.js')).toContain("if (rowTabs) keys.insertBefore(rowTabs, keys.querySelector('#ui2KeysHint'));");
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
const fakeNode = (id) => ({ id, parentNode: null });

// world builds a classic row with Transfer and the menu (Print stickers in its
// list) and Radio's head line, and a document over them.
function world() {
  const row = fakeParent('classic row');
  const head = fakeParent('head');
  const title = fakeNode('ui2KeysTitle');
  const tabs = fakeNode('presetRowTabs');
  const hint = fakeNode('ui2KeysHint');
  for (const n of [title, tabs, hint]) head.insertBefore(n, null);
  const menu = fakeNode(KEY_ACTIONS_BOX);
  const list = { id: KEY_ACTIONS_MENU, html: ['<button id="stickerPrintBtn" role="menuitem">'] };
  list.insertAdjacentHTML = (where, markup) => {
    if (where === 'afterbegin') list.html.unshift(markup);
    else list.html.push(markup);
    if (markup.includes(`id="${UI2_RADIO_TRANSFER_ITEM}"`)) byId[UI2_RADIO_TRANSFER_ITEM] = { id: UI2_RADIO_TRANSFER_ITEM };
  };
  row.insertBefore(fakeNode(TRANSFER_BTN), null);
  row.insertBefore(menu, null);
  const byId = Object.fromEntries([title, tabs, hint, menu, list].map((n) => [n.id, n]));
  globalThis.document = {
    getElementById: (id) => byId[id] || null,
    querySelector: (sel) => (sel === '#view-box .ui2-keys-head' ? head : null),
  };
  return { row, head, list };
}

describe('the "More key actions" menu on Radio', () => {
  it('is the one menu of the page, moved to the end of the keys\' head line with Transfer first', () => {
    const { row, head, list } = world();
    try {
      placeRadioKeyActions();
      expect(head.children.map((n) => n.id)).toEqual(['ui2KeysTitle', 'presetRowTabs', KEY_ACTIONS_BOX, 'ui2KeysHint']);
      // The classic Transfer button stays behind (the key editor takes it).
      expect(row.children.map((n) => n.id)).toEqual([TRANSFER_BTN]);
      // Transfer, then Print stickers.
      expect(list.html).toEqual([radioTransferItemHTML(), '<button id="stickerPrintBtn" role="menuitem">']);
      // A second call moves nothing (a menu that has the keyboard keeps it)
      // and adds no second Transfer.
      let moves = 0;
      const insert = head.insertBefore;
      head.insertBefore = (...a) => { moves++; insert(...a); };
      placeRadioKeyActions();
      expect(moves).toBe(0);
      expect(list.html).toHaveLength(2);
    } finally {
      delete globalThis.document;
    }
  });

  it('is placed whenever Radio draws its keys, and the key editor does not take it', () => {
    const src = fileSource('views/music/ui2radio.js');
    const sync = src.slice(src.indexOf('export function syncUi2Keys()'));
    expect(sync.slice(0, sync.indexOf('\n}'))).toContain('placeRadioKeyActions();');
    expect(fileSource('shell2/speakers/keyeditor.js')).not.toContain("getElementById('keyActions')");
    expect(fileSource('shell2/speakers/keyeditor.js')).not.toContain('radioTransferItemHTML');
  });

  it('ends the line, opens its list toward the line\'s end and keeps its dot on the button', () => {
    const css = readFileSync(new URL('./ui2radio.css', import.meta.url), 'utf8');
    expect(css).toContain('html.ui2 .ui2-keys-head .key-actions { margin-inline-start: auto; }');
    expect(css).toMatch(/\.ui2-keys-head \.key-actions-menu \{[^}]*inset-inline-end: 0;/);
    expect(css).not.toContain('ui2-keys-transfer');
    expect(keyActionsMenuHTML('')).toContain('id="keyActionsStaleDot"');
  });
});

describe('transferRow', () => {
  const fake = (matches) => ({ closest: (sel) => matches[sel] || null });

  it('is the row the pressed button or entry sits in', () => {
    const kae = { name: 'kae' };
    const head = { name: 'radio head' };
    const row = { name: 'classic row' };
    expect(transferRow(fake({ '.kae-keys-head': kae, '.preset-copy-row': row }))).toBe(kae);
    // Radio's menu entry sits in the menu, in the head line.
    expect(transferRow(fake({ '.ui2-keys-head': head, '[role="menu"]': { name: 'menu' } }))).toBe(head);
    expect(transferRow(fake({ '.preset-copy-row': row }))).toBe(row);
    const lone = fake({});
    expect(transferRow(lone)).toBe(lone);
    expect(transferRow(null)).toBe(null);
  });

  it('places the review under Radio\'s head line too', () => {
    expect(fileSource('shell2/keycopyreview.js')).toContain("anchor.closest('.kae-keys-head') || anchor.closest('.ui2-keys-head') || anchor");
  });
});
