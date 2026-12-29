// shell2/speakers/keystrip.js: the six keys on a speaker's page, above its
// tabs (discussion #1278, after the order of DrDBanner's Reborn UI Lab: the
// name, the keys, then the settings). A press plays the key, as on Radio; an
// empty key opens the key editor on it. Keys 7 to 12 stay on Radio and in the
// editor.
//
// It draws from the shared state the Radio tiles use (state.presets, the
// speaker's own keys, state.activePresetSlot), so it asks the speaker
// nothing. That state belongs to the speaker you control: for any other
// speaker, and for one without keys, the strip stays away. The number in front
// of a name is drawn by speaker.css: the button's own name says "Key 2".

import { t } from '../../i18n/index.js';
import { state } from '../../state.js';
import { escapeAttr, escapeHtml } from '../../utils.js';
import { ROW_SIZE, keyLabel } from '../../presetrows.js';

// keyStripModel is what each of the six keys says: its slot, the name saved on
// it ('' for an empty one) and whether it plays.
export function keyStripModel(presets, boxPresets, activeSlot) {
  const out = [];
  for (let slot = 1; slot <= ROW_SIZE; slot++) {
    const own = (presets || []).find((p) => p && p.slot === slot);
    const native = own ? null : (boxPresets || []).find((p) => p && p.slot === slot && p.name);
    out.push({ slot, name: (own && own.name) || (native && native.name) || '', on: !!own && activeSlot === slot });
  }
  return out;
}

export function keyStripHTML(keys) {
  return (keys || []).map((k) => {
    const what = k.name || t('preset.empty');
    const label = `${keyLabel(k.slot, t)}: ${what}`;
    return `<button type="button" class="sps-key${k.on ? ' is-on' : ''}${k.name ? '' : ' is-empty'}" data-slot="${k.slot}"`
      + ` aria-label="${escapeAttr(label)}" title="${escapeAttr(what)}"${k.on ? ' aria-current="true"' : ''}>`
      + `<span class="sps-key-name">${escapeHtml(what)}</span></button>`;
  }).join('');
}

// paintKeyStrip draws the strip into el, only when it changed, and keeps the
// keyboard focus on the key it was on. show is false for a speaker without
// keys or one you do not control.
export function paintKeyStrip(el, show) {
  if (!el) return;
  const keys = show && (state.presets || []).length ? keyStripModel(state.presets, state.boxPresets, state.activePresetSlot) : [];
  const html = keyStripHTML(keys);
  el.hidden = !html;
  if (el.dataset.sig === html) return;
  el.dataset.sig = html;
  const held = el.contains(document.activeElement) ? document.activeElement.dataset.slot : '';
  el.innerHTML = html;
  if (held) {
    const again = el.querySelector(`[data-slot="${held}"]`);
    if (again) again.focus();
  }
}
