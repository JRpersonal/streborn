// views/setup/installhelp.js: what an install screen says under its headline.
// The help checklist per failure code, the firmware update guide for a speaker
// whose firmware is too old, the "has not come back" checklist and the
// power-cycle advice. Markup and wiring only; the flow that decides which of
// them a screen gets is install.js. Extracted from views/setup.js.

import { $, escapeHtml, confirmWarn, isSoundTouch300 } from '../../utils.js';
import { t } from '../../i18n/index.js';
import { firmwareGuideMount, firmwareGuideNeeded, wireFirmwareGuides } from '../../fwguide.js';
import { firmwareLadderDeps } from '../../fwladderdeps.js';
import { checkSteps, isPortableSpeaker } from '../../speakercheck.js';
import {
  darkChecklistApplies,
  darkChecklistHtml,
  wireDarkChecklist,
} from '../../darkafterupdate.js';
import {
  GetFirmwareGuide,
  FlashBoseFirmware,
  EventsOn,
  BrowserOpenURL,
  ClipboardSetText,
} from '../../api.js';

// powerCycleAdviceHtml returns the post-install power-cycle advice as a ready-to-
// insert div, model-aware. A full power-cycle is what clears the coprocessor's
// undefined "light bar keeps sweeping" state that a normal restart leaves behind
// after an install (live-seen on ginger/SMSC ST300 and taigan). The battery
// Portable cannot be unplugged, so it gets the AUX button-combo variant (hold
// AUX, or hold AUX + volume-down); every mains-powered speaker keeps the
// unplug-from-the-wall advice.
export function powerCycleAdviceHtml(box) {
  const m = String((box && (box.model || box.type)) || '').toLowerCase().replace(/[\s_]+/g, '');
  const v = String((box && box.variant) || '').toLowerCase();
  // The SoundTouch 300 is not a "still stuck?" case: after an install or agent
  // OTA it ALWAYS sits in the alternating-yellow blink state, unreachable,
  // until it is unplugged once. As a muted tip people skipped it and thought
  // the soundbar was bricked (Michal 2026-07, Richard 2026-08-30), so for the
  // 300 this is a mandatory red step, not advice.
  if (isSoundTouch300(box)) {
    return `<div class="setup-warn setup-powercycle">${escapeHtml(t('update.st300PowerCycle'))}</div>`;
  }
  const isPortable = m.includes('portable') || v === 'taigan';
  const key = isPortable ? 'setup.powerCyclePortable' : 'setup.powerCycleAdvice';
  return `<div class="setup-powercycle muted small">${escapeHtml(t(key))}</div>`;
}

// INSTALL_HELP_STEPS maps a backend InstallResult.code (set in
// install_str.go) to the ordered list of concrete help steps to show under a
// failed install, so the user gets an actionable checklist instead of just the
// raw technical error. Each id resolves to a setup.help.<id> i18n key, so the
// guidance is localized in all bundles. The default covers the generic case
// and any future/unknown code.
const INSTALL_HELP_STEPS = {
  'install-timeout': ['freshBoot', 'wifi', 'stick', 'logs'],
  'install-error': ['freshBoot', 'wifi', 'logs'],
  'install-script-error': ['logs', 'freshBoot'],
  'ssh-handshake': ['freshBoot', 'wifi'],
  'ssh-probe': ['freshBoot', 'wifi', 'stick'],
  'stick-missing': ['st30Port', 'usbPicky', 'stickInserted', 'freshBoot', 'stick'],
  'agent-not-up': ['powerCycle', 'wifi', 'logs'],
  // The install ran, but the speaker answered nothing at any layer (no ping,
  // no ARP entry, no port) when the wait budget ran out: it is still
  // restarting or reconnecting to Wi-Fi, not proven failed (a SoundTouch 10
  // whose Wi-Fi came back minutes late, 2026-09-06). Wait and refresh first;
  // no power-cycle advice, that would interrupt a speaker that is likely
  // fine. The backend re-checks once by itself (install:late).
  'speaker-not-back': ['waitRefresh', 'wifi', 'logs'],
  // The speaker is running the firmware's OWN out-of-box setup: its Wi-Fi
  // light blinks fast and it leaves the network for minutes at a time (#873,
  // two independent SoundTouch 10 reports, 2026-09-06). STR is already on the
  // box and nothing here can end the state, so the checklist explains it and
  // says to wait. No power-cycle step: pulling the plug mid-setup is the one
  // action that can make it worse.
  'speaker-in-setup': ['setupPhase', 'setupWait', 'waitRefresh', 'logs'],
  'not-reachable': ['wifi', 'freshBoot'],
  'install-window-closed': ['freshBoot'],
  // The box answers UPnP on :8091 but not SSH / the Bose port / the STR agent:
  // it is on the network with a wedged control stack (the Portable "renderer up,
  // control crashed" state). A power-cycle clears the wedge; do NOT show the
  // 'wifi' step here (the default fallback does) - the box is already on Wi-Fi,
  // so re-onboarding advice would just mislead.
  'control-unresponsive': ['powerCycle', 'freshBoot', 'logs'],
  // Media read error: the speaker found install.sh but could not read it.
  // Usually a large stick force-formatted to FAT32 with a block size the
  // speaker can't read (the 64 GB case), or a faulty stick.
  'stick-io-error': ['reformatApp', 'usbPicky', 'smallerStick', 'differentStick', 'logs'],
  // The speaker's internal storage is full (ENOSPC during the NAND copy): the
  // stick is fine and reformatting would not help, so no stick advice here.
  // The result message names the cause; the report's '# nv usage' section
  // lists what occupies the space.
  'nand-full': ['logs'],
  // USB power dropout, not a faulty stick: the speaker's port could not keep the
  // stick powered under read load (dmesg VBUS_ERROR / error -110), so it
  // disconnected mid-install. The same stick installs fine on ST10/ST20, so the
  // remedy is a low-power stick or a powered hub, NOT "the stick is faulty".
  'stick-usb-power': ['usbPower', 'lowPowerStick', 'usbHub', 'logs'],
  // The speaker started but could not copy the agent binary off the stick into
  // its memory (run.sh stick->NAND copy hit an I/O error and there was no prior
  // NAND cache), so the agent never came up. A flaky/loose stick; the remedy is
  // a fresh stick firmly inserted, or the SSH repair that bypasses the stick.
  'stick-copy-failed': ['stickCopyFailed', 'stickInserted', 'differentStick', 'usbPicky', 'logs'],
  // The speaker's Bose firmware is far too old for the install to open it, so
  // the install stopped before touching it. The firmware guide renders above
  // this list; the one step is "update first, retrying only restarts it".
  'firmware-too-old': ['firmwareFirst', 'logs'],
  // The speaker answered, but named neither its model nor its firmware for the
  // whole wait: it is still starting up. The install stopped before the
  // unlock, so the one step is to wait and press Install again.
  'speaker-starting': ['waitRefresh', 'logs'],
  // The speaker restarted under the running network install (the SSH session
  // ended without an exit status). It comes back by itself, and pressing
  // Install again repeats the same restart (an ST20, twice, 2026-10-26), so
  // the steps say wait and send the logs, never retry, and name no stick.
  'repair-box-restarted': ['repairRestarted', 'netLogs'],
  // The speaker turned ST Reborn's stand-in account down itself (Bose error
  // 1038, no call to this PC), before and after a restart onto the local
  // responder: a speaker reset and never set up again (a Wave IV, five installs
  // across four releases, 2026-11-18 to 11-23). Nothing on the PC changes that,
  // so the steps send the owner to one setup in Bose's own SoundTouch app.
  'speaker-not-set-up': ['boseAppSetup', 'boseAppRetry', 'logs'],
  // The speaker is on its own setup Wi-Fi: home Wi-Fi first, by Bose's app.
  'speaker-setup-wifi': ['setupWifi', 'netLogs'],
  // The speaker is on the network and its settings are back: no Wi-Fi, cable
  // or stick step changes whether it opens its access.
  'restarting-after-unlock': ['netRetry', 'logs'],
  // The restore could not be confirmed, so STR did not restart the speaker; it
  // is still on the network and running. Retrying runs the restore again.
  'restore-failed': ['netRetry', 'logs'],
};

// INSTALL_HELP_STEPS_NET is the OTA/network-install counterpart of the map
// above. A network install has no USB stick, so stick-troubleshooting steps
// (reseat / reformat / low-power stick) are wrong and confusing here; instead we
// steer the user to the things that actually matter over the network: the LAN
// cable, the Wi-Fi, the speaker being on the network, and a retry once it has
// finished restarting. Used whenever the failed install came from the OTA path.
const INSTALL_HELP_STEPS_NET = {
  'install-timeout': ['netOnNetwork', 'netWifi', 'netCable', 'netRetry', 'netLogs'],
  'install-error': ['netOnNetwork', 'netWifi', 'netCable', 'netRetry', 'netLogs'],
  'install-script-error': ['netRetry', 'netLogs'],
  'ssh-handshake': ['netWifi', 'netCable', 'netRetry'],
  'ssh-probe': ['netOnNetwork', 'netWifi', 'netCable', 'netRetry'],
  'agent-not-up': ['netRetry', 'netWifi', 'netLogs'],
  'speaker-not-back': ['waitRefresh', 'netWifi', 'netLogs'],
  'speaker-in-setup': ['setupPhase', 'setupWait', 'waitRefresh', 'netLogs'],
  'not-reachable': ['netOnNetwork', 'netWifi', 'netCable', 'netRetry'],
  'install-window-closed': ['netRetry'],
  'control-unresponsive': ['netRetry', 'netLogs'],
  'stick-copy-failed': ['netRetry', 'netLogs'],
  'firmware-too-old': ['firmwareFirst', 'netLogs'],
  'speaker-starting': ['waitRefresh', 'netLogs'],
  'repair-box-restarted': ['repairRestarted', 'netLogs'],
  'speaker-not-set-up': ['boseAppSetup', 'boseAppRetry', 'netLogs'],
  'speaker-setup-wifi': ['setupWifi', 'netLogs'],
  'restarting-after-unlock': ['netRetry', 'netLogs'],
  'restore-failed': ['netRetry', 'netLogs'],
};
const NET_HELP_DEFAULT = ['netOnNetwork', 'netWifi', 'netCable', 'netRetry', 'netLogs'];

// ST300_STUCK_CODES are the failure codes whose symptom on a SoundTouch 300 is
// its alternating-yellow blink state: the install ran, the soundbar rebooted
// into the blink, and every port on it is dead until somebody unplugs it once.
const ST300_STUCK_CODES = ['speaker-not-back', 'agent-not-up', 'install-timeout',
  'not-reachable', 'control-unresponsive'];

// outdatedFirmwareHtml is the firmware update guide, rendered where the owner
// of a still-stock speaker can actually reach it.
//
// The install-failure note told such an owner from 2026-08-10 that "the Firmware
// section in the speaker settings has the steps and the link". A stock speaker
// can never open it: the settings pane short-circuits a box with kind 'stock' to
// an empty state with a Setup button. So the steps live here, beside the
// failure, and they are the same steps the settings pane shows (fwguide.js).
//
// short comes from InstallResult.Firmware, and the model, moduleType and
// variant from the same InstallResult: install_str.go reads them off
// :8090/info before it touches the speaker, so they are available even when
// the speaker has since gone quiet. The box from discovery is the fallback for
// the model.
export function outdatedFirmwareHtml(box, short, result) {
  if (!firmwareGuideNeeded(short)) return '';
  const r = result || {};
  return `<div class="fw-update-banner" id="setupFwBanner">`
    + firmwareGuideMount({
      model: r.model || (box && (box.model || box.type)) || '',
      moduleType: r.moduleType || '',
      variant: r.variant || '',
      current: short,
      host: (box && box.host) || '',
    })
    + `</div>`;
}

// foldStickSection closes the "prepare a USB stick instead" section (the STR
// install stick). It is closed, never removed: the summary stays one click away.
export function foldStickSection() {
  const details = $('setupStickDetails');
  if (details) details.open = false;
}

// foldStickOnGuideUse folds the STR install stick section as soon as the user
// works with the firmware guide or ladder in #setupResult. Both write a stick,
// and with the STR stick's own five steps and Prepare button open right below
// the ladder's card, an ST10 owner on 9.0.41 (2026-12-10) took that button for
// the next step of the firmware update. Listened to in the capture phase: the
// ladder redraws itself on a click, which detaches the clicked element before
// a bubbling listener up here would see where it came from.
export function foldStickOnGuideUse(result) {
  const el = result || $('setupResult');
  if (!el || el.dataset.foldStickOnGuide === '1') return;
  el.dataset.foldStickOnGuide = '1';
  el.addEventListener('click', (e) => {
    const target = e && e.target;
    if (!target || typeof target.closest !== 'function') return;
    if (!target.closest('.fw-guide')) return;
    if (!target.closest('button, a, select, input, label')) return;
    foldStickSection();
  }, true);
}

// wireOutdatedFirmwareLinks wires the guide's buttons (Bose download, copy and
// open the update page) and looks up Bose's file for the speaker.
//
// A firmware guide in #setupResult also folds the STR install stick section
// below it, so the two do not compete: the speaker cannot take STR before the
// firmware update anyway. opts.keepStickOpen leaves it open for now, for the
// stick's own Prepare button, whose note right below it explains why nothing
// was written (stick.js showGoNote); the section then folds once the user
// turns to the guide.
export function wireOutdatedFirmwareLinks(opts) {
  const result = $('setupResult');
  if (result && result.querySelector('.fw-guide')) {
    foldStickOnGuideUse(result);
    if (!(opts && opts.keepStickOpen)) foldStickSection();
  }
  wireFirmwareGuides(document, {
    getGuide: GetFirmwareGuide,
    openURL: BrowserOpenURL,
    copy: ClipboardSetText,
    flash: FlashBoseFirmware,
    onProgress: (cb) => EventsOn('firmware:progress', cb),
    confirm: confirmWarn,
    ladder: firmwareLadderDeps(),
  });
}

// installDarkChecklistHtml is the "has not come back" checklist for an
// install whose speaker answered nothing (darkafterupdate.js), unframed: the
// screen's own red headline already says the speaker did not come back.
// Empty for the SoundTouch 300 (darkChecklistApplies): its one step is the
// power cycle, and the checklist's Wi-Fi and factory reset lines are exactly
// the network steps installHelpHtml removes for that model.
export function installDarkChecklistHtml(box) {
  if (!darkChecklistApplies(box)) return '';
  return darkChecklistHtml({
    name: (box && (box.friendlyName || box.name || box.host)) || '',
    box: box || null,
    context: 'install',
    framed: false,
  });
}

// wireInstallDarkChecklist wires the checklist's firmware guide link.
export function wireInstallDarkChecklist() {
  wireDarkChecklist($('setupResult'), { openURL: BrowserOpenURL });
}

// NOT_BACK_CODE: an earlier install or update restarted the speaker and it has
// not answered since (hungafterrestart.go). The network steps would send its
// owner looking in the wrong place; it takes hours without power.
const NOT_BACK_CODE = 'not-back-after-restart';

// DID_NOT_RESTART_CODE: the speaker is up but ignored the restart that opens
// the install access. A power cycle does what the command did not.
const DID_NOT_RESTART_CODE = 'speaker-did-not-restart';

// INSTALL_FAIL_TEXT names the failure codes whose result message is replaced
// on screen by a sentence from the language bundle. The install's own message
// (install_str.go) is English only: an ST10 owner on 9.0.41 with the German
// interface read "Installation fehlgeschlagen: The speaker at ... runs Bose
// firmware 9.0.41, which is too old ..." (2026-12-11). Only codes whose advice
// the checklist and the firmware guide on the same screen already give in full
// (or that the sentence itself carries) are here; every other code keeps the
// English message, which says more than a short sentence could. The English
// message still goes into the failure report and the install log below.
const INSTALL_FAIL_TEXT = {
  'firmware-too-old': 'setup.fail.firmwareTooOld',
  'speaker-starting': 'setup.fail.speakerStarting',
  [DID_NOT_RESTART_CODE]: 'setup.fail.speakerDidNotRestart',
  'speaker-not-set-up': 'setup.fail.speakerNotSetUp',
  'speaker-setup-wifi': 'setup.fail.speakerSetupWifi',
  // The speaker check's own words: it finds the same speaker (speakercheck.js).
  [NOT_BACK_CODE]: 'speakerCheck.lead.restartHung',
};

// installFailureText is the localized sentence for a failed install's result
// (InstallResult: code, firmware), or '' when the code has none and the
// English message stays the headline. box is the speaker, for its name.
export function installFailureText(result, box) {
  const r = result || {};
  const key = INSTALL_FAIL_TEXT[r.code];
  if (!key) return '';
  const b = box || {};
  return t(key, { version: r.firmware || '?', name: b.friendlyName || b.name || b.model || b.host || 'SoundTouch' });
}

// installHelpHtml renders the localized help checklist for a failure code.
// isNetwork picks the OTA-appropriate step list (no USB-stick advice), and box
// is needed because on one model the code alone gives the wrong instructions.
export function installHelpHtml(code, isNetwork, box) {
  // A blinking SoundTouch 300 is not a network problem, and the checklist must
  // not suggest it is. The headline above it has said "unplug the soundbar"
  // since v0.9.84 and the red step is rendered beside this list on all three
  // screens, but the checklist still said check the speaker is on the network,
  // check the Wi-Fi, check the cable. The third 300 owner in a week
  // (2026-09-24) did exactly that, twice: factory-reset the soundbar and
  // re-entered his Wi-Fi in the Bose app, while the one action that would have
  // finished his install was a ten-second power interrupt. So for this model on
  // these codes the network steps are REMOVED, not merely demoted.
  if (isSoundTouch300(box) && ST300_STUCK_CODES.indexOf(code) >= 0) {
    const only = `<li>${escapeHtml(t('setup.help.' + (isNetwork ? 'netLogs' : 'logs')))}</li>`;
    return `<div class="setup-help"><b>${escapeHtml(t('setup.helpTitle'))}</b><ul>${only}</ul>`
      + `<p class="small">${escapeHtml(t('setup.helpLogsInstruction'))}</p></div>`;
  }
  if (code === NOT_BACK_CODE || code === DID_NOT_RESTART_CODE) {
    const first = code === NOT_BACK_CODE
      ? checkSteps({ verdict: 'restart-hung' }, box)
      : [isPortableSpeaker(box) ? 'speakerCheck.step.restartPortableFirst' : 'speakerCheck.step.unplugFirst', 'setup.help.netRetry'];
    const keys = [...first, 'setup.help.' + (isNetwork ? 'netLogs' : 'logs')];
    return `<div class="setup-help"><b>${escapeHtml(t('setup.helpTitle'))}</b><ul>`
      + keys.map((k) => `<li>${escapeHtml(t(k))}</li>`).join('')
      + `</ul><p class="small">${escapeHtml(t('setup.helpLogsInstruction'))}</p></div>`;
  }
  const steps = isNetwork
    ? (INSTALL_HELP_STEPS_NET[code] || NET_HELP_DEFAULT)
    : (INSTALL_HELP_STEPS[code] || ['freshBoot', 'wifi', 'stick', 'logs']);
  const items = steps.map(s => `<li>${escapeHtml(t('setup.help.' + s))}</li>`).join('');
  // No save button here any more: the failure report block below the checklist
  // now carries it, and it is rendered on ALL THREE failure paths rather than
  // only this one. Two buttons doing the same thing on one screen is how the
  // other two paths ended up with none.
  return `<div class="setup-help"><b>${escapeHtml(t('setup.helpTitle'))}</b><ul>${items}</ul>`
    + `<p class="small">${escapeHtml(t('setup.helpLogsInstruction'))}</p></div>`;
}

// accessWaitHint is the line under the access step while a speaker that did not
// open its access in time gets its settings back and is watched on. unplug asks
// the owner to restart the speaker by hand when it ignored the restart command
// (confirmRestart; box tells a Portable with its battery apart); otherwise
// remainingMs names the minutes left (recoverFailedUnlock).
export function accessWaitHint(p, box) {
  if (!p || p.phase !== 'access') return '';
  if (p.unplug) return escapeHtml(t(isPortableSpeaker(box) ? 'setup.unplugForRestartPortable' : 'setup.unplugForRestart'));
  const left = p.remainingMs || 0;
  return left > 0 ? escapeHtml(t('setup.accessLate', { min: Math.ceil(left / 60000) })) : '';
}
