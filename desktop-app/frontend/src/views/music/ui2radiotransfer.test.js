// Radio's own Transfer in the UI 2.0 preview: a compact button at the end of
// the keys' head line ("Keys", then the Once | Twice tabs), wired to the same
// flow as Transfer by the key editor, and its result line and review under
// that head line. Checked without a DOM.
import { describe, it, expect } from 'vitest';
import { setLocale, t } from '../../i18n/index.js';
import { fileSource } from '../../test/source.js';
import { TRANSFER_BTN, TRANSFER_ICON, UI2_RADIO_TRANSFER_BTN } from './keysmenu.js';
import { transferRow, ui2KeysHeadHTML } from './ui2radio.js';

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
