// What the firmware guide (fwguide.js) and the firmware ladder (fwladder.js)
// share: the translated reason for a failed update, and the first of the
// three ways to update, Bose's own SoundTouch app. A module of its own because
// fwguide.js imports fwladder.js, and the ladder needs both too.
//
// The order of the ways is the maintainer's (2026-12-10), the same as
// docs/FIRMWARE-UPDATE.md, section 2: Bose's SoundTouch app first (it still
// offers the update once the speaker is set up in it, seen 2026-11-22), then
// over the network through the speaker's own update page (ST Reborn's button,
// or the page by hand), and only then a USB stick.
import { t } from './i18n/index.js';
import { escapeHtml } from './utils.js';

// A flash error from the backend reads "FW_ERR:<code>: <English detail>"
// (fwErrToken in app_fwflash.go). The line on screen shows the sentence for
// the code in the user's language, never the English detail, which stays in
// the app log. Keep the codes in step with the fwErr* constants there.
export const FW_ERR_TOKEN = 'FW_ERR:';
export const FW_ERR_CODES = [
  'unreachable', 'alreadyLatest', 'tooOld', 'noFile', 'noChecksum', 'download', 'badFile',
  'agentNoPage', 'strTooOld', 'noPage', 'uploadStopped', 'refused', 'noRestart', 'notBack', 'notNext',
];

// fwErrorCode is the code of a coded flash error, '' for anything else.
export function fwErrorCode(err) {
  const msg = String((err && err.message) || err || '');
  const at = msg.indexOf(FW_ERR_TOKEN);
  if (at < 0) return '';
  const code = msg.slice(at + FW_ERR_TOKEN.length).split(':')[0].trim();
  return FW_ERR_CODES.includes(code) ? code : '';
}

// fwErrorText is the translated reason for a failed flash.
export function fwErrorText(err) {
  const code = fwErrorCode(err);
  return code ? t(`fwGuide.err.${code}`) : t('fwGuide.err.unknown');
}

// boseAppHtml is the first way: Bose's SoundTouch app. The place in the app is
// said only as far as STR's guide sources it ("open the settings, pick the
// speaker", docs/FIRMWARE-UPDATE.md, section 1): no invented menu names.
export function boseAppHtml() {
  return '<div class="fw-guide-route fw-guide-app" data-fwroute="app">'
    + `<div><b>${escapeHtml(t('fwGuide.r1Title'))}</b></div>`
    + `<div>${escapeHtml(t('fwGuide.r1Body'))}</div>`
    + `<div class="muted small">${escapeHtml(t('fwGuide.r1Next'))}</div>`
    + '</div>';
}
