// The network-install card's firmware gate: a speaker whose firmware is known
// to be too old goes straight to the firmware update, not into an install
// that must fail.
//
// Why. The card already knew: the app reads the speaker's version (9.0.41,
// outdated) from /info before Install STR. Pressing Install still started the
// install, which stopped seven seconds later at the red "firmware-too-old"
// error and only then offered the firmware update guide. An ST10 owner went
// through that nine times in a week before the ladder brought the speaker to
// 27.0.6 over the network (field bundle 2026-12-12).
//
// Now the card asks the backend (InstallFirmwareGate, the same rule as the
// install's own preflight and the stick's gate) when it is drawn and again on
// every press. While the firmware is too old the card shows a short line why
// and the firmware update guide (the step-by-step ladder where the speaker
// needs one) in place of the install form; its button checks the speaker
// again. Once the firmware is new enough the form comes back and Install STR
// works as before.
//
// The decisions are pure functions here (vitest covers them without a DOM);
// views/setup/hero.js renders and wires them.

import { t } from './i18n/index.js';
import { escapeHtml } from './utils.js';
import { firmwareGuideMount, firmwareGuideNeeded } from './fwguide.js';

// A gate answer stays good for this long: the card asks when it is drawn, and
// a press within this time needs no second /info read.
export const HERO_GATE_FRESH_MS = 20_000;

// heroGateFresh: whether the cached answer for host can stand for a press now.
//   cache: { host, at, gate } or null
export function heroGateFresh(cache, host, now) {
  return !!(cache && host && cache.host === host && typeof cache.at === 'number'
    && (now - cache.at) >= 0 && (now - cache.at) < HERO_GATE_FRESH_MS);
}

// heroInstallRoute decides what a press of the card's button does.
//   gate: the backend's answer, null when it does not block (or failed)
//   shown: the card already shows the firmware update (it was blocked before)
// Returns:
//   'guide'  the firmware is too old: show (or keep) the firmware update
//   'reveal' it was too old and is not any more: bring the install form back,
//            so the owner checks the name and Wi-Fi before the install
//   'install' start the install
export function heroInstallRoute(gate, shown) {
  if (gate && gate.blocked) return 'guide';
  return shown ? 'reveal' : 'install';
}

// heroSpeakerName is the name the card's line uses for the speaker.
export function heroSpeakerName(box, gate) {
  const b = box || {};
  return String(b.friendlyName || b.name || (gate && gate.model) || b.model || 'SoundTouch').trim();
}

// heroFwGateHtml is what the card shows in place of the install form: why
// the install cannot work yet, and the firmware update guide for the speaker.
export function heroFwGateHtml(gate, box) {
  if (!gate || !gate.blocked) return '';
  const b = box || {};
  const firmware = String(gate.firmware || '').trim();
  const line = `<div class="setup-warn" data-hero-gate="firmware-too-old">${escapeHtml(t('setup.heroFwTooOld', {
    name: heroSpeakerName(b, gate), firmware: firmware || t('common.unknown'),
  }))}</div>`;
  if (!firmwareGuideNeeded(firmware)) return line;
  return line + '<div class="fw-update-banner" data-hero-guide="1">'
    + firmwareGuideMount({
      model: gate.model || b.model || b.type || '',
      moduleType: gate.moduleType || '',
      variant: gate.variant || '',
      current: firmware,
      host: b.host || '',
    })
    + '</div>';
}

// heroFwStillText is the line under the button when a check again finds the
// same old firmware.
export function heroFwStillText(gate) {
  const firmware = String((gate && gate.firmware) || '').trim();
  return t('setup.heroFwStill', { firmware: firmware || t('common.unknown') });
}
