// showpassword.js: the button beside a Wi-Fi password field that shows and
// hides what was typed. One helper for the three fields that have it (Set up
// from a stick, the network install card, Wi-Fi settings), so the icon and the
// name always say what the next press does: an open eye shows, a crossed-out
// eye hides.
import { EYE_ICON, EYE_OFF_ICON } from './glyphs.js';
import { t } from './i18n/index.js';
import { escapeAttr } from './utils.js';

const labelKey = (shown) => (shown ? 'setup.hidePassword' : 'settingsView.wlanShowPass');

export function showPasswordButtonHTML(id) {
  const name = escapeAttr(t(labelKey(false)));
  return `<button type="button" class="btn btn-icon-sm" id="${id}" title="${name}" aria-label="${name}">${EYE_ICON}</button>`;
}

// wireShowPassword makes btn switch input between hidden and shown.
export function wireShowPassword(btn, input) {
  if (!btn || !input) return;
  btn.onclick = () => {
    const shown = input.type === 'password';
    input.type = shown ? 'text' : 'password';
    btn.innerHTML = shown ? EYE_OFF_ICON : EYE_ICON;
    btn.title = t(labelKey(shown));
    btn.setAttribute('aria-label', btn.title);
  };
}
