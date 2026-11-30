// shell2/keybtn.js: the one "Save to key" control of the UI 2.0 preview
// (#1286 phase 2). Radio, Library and Recently played all put something on one
// of the six keys of a speaker; they draw that action the same way: a "+",
// the sign the classic layout and Pandora use for it (#1587), and a name that
// starts with the words "Save to key" and adds what goes on which speaker
// ("Save to key: Jazz24 on Kitchen"), so a voice command finds the button by
// its tooltip.
//
// Pure: strings only, so vitest reads it without a DOM.

import { t } from '../i18n/index.js';
import { escapeAttr } from '../utils.js';

// The six keys on top of a speaker, two rows of three.
export const KEYS_ICON = '<svg viewBox="0 0 24 24" width="18" height="18" aria-hidden="true" focusable="false"><g fill="none" stroke="currentColor" stroke-width="1.8"><rect x="2.5" y="6" width="5" height="5" rx="1"/><rect x="9.5" y="6" width="5" height="5" rx="1"/><rect x="16.5" y="6" width="5" height="5" rx="1"/><rect x="2.5" y="13" width="5" height="5" rx="1"/><rect x="9.5" y="13" width="5" height="5" rx="1"/><rect x="16.5" y="13" width="5" height="5" rx="1"/></g></svg>';

// The "+" on the button, drawn like the other UI 2.0 icons.
export const PLUS_ICON = '<svg viewBox="0 0 24 24" width="18" height="18" aria-hidden="true" focusable="false"><path d="M12 5v14M5 12h14" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round"/></svg>';

// keyButtonName is the accessible name: the visible words first, then what
// and where. Without a speaker (none chosen yet) it names only what.
export function keyButtonName(name, speaker) {
  return speaker
    ? t('ui2.radio.putOnKeyName', { name, speaker })
    : `${t('ui2.radio.putOnKey')}: ${name}`;
}

// keyButtonHTML is the button. cls adds the view's own class (the hook its
// handler looks for), attrs any data-* or id the view needs, raw.
export function keyButtonHTML({ cls = '', attrs = '', name = '', speaker = '', extra = '' } = {}) {
  const label = keyButtonName(name, speaker);
  return `<button type="button" class="u-btn u-btn--secondary u-keybtn${cls ? ` ${cls}` : ''}" ${attrs} aria-label="${escapeAttr(label)}" title="${escapeAttr(label)}"${extra}>`
    + `${PLUS_ICON}</button>`;
}
