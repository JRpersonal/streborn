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

// How to hide each wired field again, by its input.
const hiders = new WeakMap();

// wireShowPassword makes btn switch input between hidden and shown. It returns
// hide(), which hides the field again and sets the button back to "show".
export function wireShowPassword(btn, input) {
  if (!btn || !input) return () => {};
  const set = (shown) => {
    input.type = shown ? 'text' : 'password';
    btn.innerHTML = shown ? EYE_OFF_ICON : EYE_ICON;
    btn.title = t(labelKey(shown));
    btn.setAttribute('aria-label', btn.title);
  };
  btn.onclick = () => set(input.type === 'password');
  const hide = () => { if (input.type !== 'password') set(false); };
  hiders.set(input, hide);
  input.dataset.showPassword = '';
  return hide;
}

// hidePassword is that hide() for code that only has the input: a form that
// closes, opens or has saved. The eye counts for what was on screen when it was
// pressed, never for the next visit.
export function hidePassword(input) {
  const hide = input && hiders.get(input);
  if (hide) hide();
}

// hideShownPasswords hides every wired field under root. The forms stay in the
// page when the user turns to another view, speaker tab, wizard step or settings
// group, so each of those ways off the screen calls this. What was typed stays.
export function hideShownPasswords(root = document) {
  root.querySelectorAll('input[data-show-password]').forEach((input) => hidePassword(input));
}

// fillSavedPassword puts a password into the field that nobody typed (saved on
// this computer or on the stick). It always arrives hidden.
export function fillSavedPassword(input, password) {
  if (!input || !password) return;
  hidePassword(input);
  input.value = password;
}
