// The firmware ladder: the step-by-step update for a speaker whose firmware is
// too old to take Bose's last version in one jump.
//
// Why it exists. A SoundTouch 20 Series I on 5.x went 5.x -> 06.02.01 ->
// 07.00.37 by USB stick, while 06.02.01 -> 27.0.6 in one go stalled on an empty
// progress bar. Very old firmware needs the updates Bose once shipped in
// between, one after the other. Those in-between files are no longer on Bose's
// host; the Internet Archive keeps copies. The backend (app_fwladder.go,
// bosefw/ladder.go) knows the route and the fingerprint of every file, fetches a
// file only when the user clicks, checks it, and writes it to the user's USB
// stick. The last step is Bose's own file, through the normal guide's one-click
// update (fwguide.js).
//
// The order of the ways (maintainer, 2026-12-10): Bose's SoundTouch app
// first (screen A says so before the steps), then each step over the network
// through the speaker's own update page (screen N, FlashFirmwareStep), and
// only when that page does not answer or refuses the file, the USB stick for
// that step (screens B and C). The network route is marked untested on
// screens A and N except for the steps a field report saw going in over the
// network (networkVerified): the whole SoundTouch 10 ladder, 2026-12-12.
//
// How long it takes (same report): about 25 minutes for three steps, each one
// downloading its file, sending it to the speaker's update page at about 300
// kB/s and waiting for a restart of about 40 s. Screens A and N give the
// estimate from the file sizes before the start (ladderNetMinutes,
// netStepMinutes), and screen N counts the bytes sent and the time since the
// start while a step runs.
//
// Screens, as in the design:
//   A  the plan: "Your speaker needs an update in N steps", the warning, Start
//   N  send one step over the network; the stick folded below it
//   B  prepare the USB stick for one step
//   C  install it on the speaker, then "Done, check again"
//   D  the last step: the normal guide (one click over the network), with the
//      stick as the other route
// plus the small ones: the version picker (when the speaker cannot be read),
// the Bluetooth question (ST20/30 on 9 to 14 without moduleType), the probable
// route of a model outside the checked ladder, and "no known path yet".
//
// The checked ladder covers the SoundTouch 20, 30 and Portable on the older
// (scm) hardware and the Bluetooth chassis of the newer (sm2) hardware: the
// SoundTouch 10, the SoundTouch 20 and 30 with Bluetooth, the SA-5, the
// SoundTouch 300, the Wireless Link adapter, and the Wave IV from 14.0.33.
// Every other family docs/FIRMWARE-UPDATE.md covers (first generation Wave,
// SA-4 and Stereo JC, CineMate) gets its documented route as a list (backend
// status "route"): the steps are not checked and their files have no known
// fingerprint, so the app prepares no
// stick for them and links the guide instead. Below 15 no screen offers Bose's
// last file in one jump (the docs: it stalls on an empty progress bar), and
// FlashBoseFirmware refuses it too.
//
// Rendering is pure (ladderView, ladderHtml and the helpers below are tested in
// fwladder.test.js without a DOM); wireFirmwareLadders does the clicking with
// the backend calls passed in.
import { t } from './i18n/index.js';
import { escapeHtml, neverReadsStick } from './utils.js';
import { boseAppHtml, fwErrorCode, fwErrorText } from './fwcommon.js';
import { busyRefusalText } from './update/shared.js';

export const LADDER_MODELS = ['soundtouch 20', 'soundtouch 30', 'soundtouch portable'];
// SM2_LADDER_MODELS have a checked ladder on the newer (sm2) hardware, and
// Bose built them on nothing else, so a missing moduleType counts (keys as
// modelKey folds them). The SoundTouch 20 and 30 have one there too, and the
// Wave IV from WAVE_SM2_FROM on, but those exist on both hardware generations
// and need the speaker to say sm2.
export const SM2_LADDER_MODELS = ['soundtouch 10', 'soundtouch sa-5', 'soundtouch 300', 'wireless link'];
export const WAVE_SM2_FROM = '14.0.33';
export const FIRMWARE_DOCS_URL = 'https://github.com/JRpersonal/streborn/blob/main/docs/FIRMWARE-UPDATE.md';
// The guide's sections the screens point at: the ladder, the other models'
// routes, and what an empty progress bar means.
export const FIRMWARE_LADDER_URL = `${FIRMWARE_DOCS_URL}#7-very-old-firmware-the-step-by-step-ladder`;
export const FIRMWARE_OTHER_MODELS_URL = `${FIRMWARE_DOCS_URL}#other-models-no-checked-ladder-yet`;
export const FIRMWARE_STALL_URL = `${FIRMWARE_DOCS_URL}#6-what-you-see-while-it-updates`;
// Route B, the speaker's own update page: the other way for a model that does
// not read a USB stick when it starts.
export const FIRMWARE_ROUTE_B_URL = `${FIRMWARE_DOCS_URL}#4-route-b-boses-update-page-on-the-speakers-own-wi-fi`;
// The Internet Archive collection the guide links. STR links it and never
// copies a file from it.
export const ARCHIVE_COLLECTION_URL = 'https://archive.org/details/bose-soundtouch-software-and-firmware';
// The ladder takes over below this major version. From 15 on, Bose's last file
// goes on directly and the normal guide runs unchanged.
export const LADDER_BELOW_MAJOR = 15;

// The version picker, for a speaker the app cannot read. Each choice stands
// for a version that gives the same steps as the whole range.
export const MANUAL_VERSIONS = [
  { id: '2', label: '2.x', version: '2.0.0' },
  { id: '5', label: '5.x', version: '5.0.0' },
  { id: '6', label: '6.x', version: '6.0.0' },
  { id: '7-13', labelKey: 'fwLadder.v7to13', version: '7.0.37' },
  { id: '14.0.15', label: '14.0.15', version: '14.0.15' },
  { id: '14.0.33', label: '14.0.33', version: '14.0.33' },
  { id: '15', labelKey: 'fwLadder.v15', version: '15.0.20' },
];
const MANUAL_MODELS = [
  { model: 'SoundTouch 10', label: 'SoundTouch 10' },
  { model: 'SoundTouch 20', label: 'SoundTouch 20' },
  { model: 'SoundTouch 30', label: 'SoundTouch 30' },
  { model: 'SoundTouch Portable', label: 'SoundTouch Portable' },
  { model: 'SoundTouch 300', label: 'SoundTouch 300' },
  { model: 'SoundTouch SA-5', label: 'SoundTouch SA-5' },
  { model: 'SoundTouch Wireless Link adapter', label: 'SoundTouch Wireless Link adapter' },
  { model: '', labelKey: 'fwLadder.manualOther' },
];

function major(v) {
  const m = String(v || '').trim().match(/^(\d+)\./);
  return m ? parseInt(m[1], 10) : null;
}

function tuple(v) {
  const m = String(v || '').trim().match(/^(\d+)(?:\.(\d+))?(?:\.(\d+))?/);
  if (!m) return null;
  return [parseInt(m[1], 10), parseInt(m[2] || '0', 10), parseInt(m[3] || '0', 10)];
}

// versionReached reports whether a speaker on `have` has finished the step to
// `target` (both as dotted versions, "7.0.37" or "07.00.37").
export function versionReached(have, target) {
  const a = tuple(have);
  const b = tuple(target);
  if (!a || !b) return false;
  for (let i = 0; i < 3; i++) {
    if (a[i] !== b[i]) return a[i] > b[i];
  }
  return true;
}

// floorVersion keeps a picked version from going below one the speaker itself
// reported. A USB step that did not start leaves the speaker where it was, so
// a pick under the version it last named can only be a slip, and a ladder
// planned from it starts with a downgrade. Field case 2026-11-04: a SoundTouch
// 20 read as 9.0.41 was off the network after a stick attempt, the picker
// stood on its first entry "2.x", and one click on the button planned
// 06.02.01, which the app then wrote to the stick.
export function floorVersion(picked, seen) {
  if (!picked || !seen || !tuple(seen)) return picked;
  return versionReached(seen, picked) && !sameVersion(seen, picked) ? seen : picked;
}

// sameVersion: both name the same major.minor.patch.
function sameVersion(a, b) {
  return versionReached(a, b) && versionReached(b, a);
}

function inFamily(model) {
  return LADDER_MODELS.includes(String(model || '').trim().toLowerCase());
}

// modelKey folds the names a speaker may report onto one key, as the backend
// does (bosefw modelKey): a Wave can say "Wave SoundTouch music system IV",
// the adapter "SoundTouch Wireless Link Adapter".
export function modelKey(model) {
  const m = String(model || '').trim().toLowerCase();
  if (m.startsWith('wave soundtouch')) return 'wave soundtouch';
  if (m.includes('wireless link')) return 'wireless link';
  return m;
}

// ladderApplies: below 15.x the speaker is on a checked stick ladder: the
// first generation SoundTouch 20/30/Portable, or the Bluetooth chassis of the
// newer hardware (SM2_LADDER_MODELS, a SoundTouch 20 or 30 that says sm2, a
// Wave IV from 14.0.33). A SoundTouch 20 or 30 without a moduleType goes to
// the ladder too, which asks about the Bluetooth button.
export function ladderApplies(ident) {
  const id = ident || {};
  const mj = major(id.current);
  if (mj === null || mj >= LADDER_BELOW_MAJOR) return false;
  const mt = String(id.moduleType || '').trim().toLowerCase();
  const key = modelKey(id.model);
  if (SM2_LADDER_MODELS.includes(key)) return mt !== 'scm';
  if (key === 'wave soundtouch') return mt === 'sm2' && versionReached(id.current, WAVE_SM2_FROM);
  if (mt === 'sm2') return key === 'soundtouch 20' || key === 'soundtouch 30';
  return inFamily(id.model);
}

// stepsNeeded: a readable firmware below 15.x. Bose's last file does not go
// on in one jump from there for any model, so firmwareGuideMount hands every
// such speaker to the ladder, which asks the backend for the route.
export function stepsNeeded(ident) {
  const mj = major((ident || {}).current);
  return mj !== null && mj < LADDER_BELOW_MAJOR;
}

// noLadderYet: below 15.x but not on the checked stick ladder. Those get the
// documented route as a list, or "no known path yet".
export function noLadderYet(ident) {
  return stepsNeeded(ident) && !ladderApplies(ident);
}

// isBatteryModel: the Portable runs on a battery that cannot be removed.
// Unplugging it does not switch it off, so it stays on its adapter and the
// power button does the switching.
export function isBatteryModel(model) {
  return String(model || '').trim().toLowerCase() === 'soundtouch portable';
}

// powerOffKey is the first instruction on screen C: unplug a mains speaker,
// switch a battery speaker off with its button while it stays plugged in.
export function powerOffKey(model) {
  return isBatteryModel(model) ? 'fwLadder.c1Battery' : 'fwLadder.c1';
}

// usbUpdateKey is the instruction that starts the USB stick update. 4 and
// Volume minus while plugging the power back in is confirmed on Series I and
// II SoundTouch 20s and reported by the community for the 30. The SoundTouch
// 10 takes the other order: the first owner to run the ladder on one (mail,
// 2026-11-23) held the keys while plugging in and the speaker froze with every
// light on; power first, then the keys for about five seconds, started the
// update. The Portable cannot be started by plugging in, and the combination
// is not confirmed on it (design risk 4): it gets its own sentence with the
// power button, and usbUpdateUnconfirmed adds the "not confirmed" line. Every
// other model gets the generic sentence rather than invented buttons.
export function usbUpdateKey(model) {
  const m = String(model || '').trim().toLowerCase();
  if (isBatteryModel(m)) return 'fwLadder.c3Battery';
  if (isMicroUsbOnly(m)) return 'fwLadder.c3Ten';
  if (['soundtouch 20', 'soundtouch 30'].includes(m)) {
    return 'fwLadder.c3FourVol';
  }
  return 'fwLadder.c3Generic';
}

// usbUpdateUnconfirmed: the button combination is not confirmed on this model,
// and screen C says so (docs/FIRMWARE-UPDATE.md, section 5). The SoundTouch 10
// is confirmed since 2026-11-23, with its own order (usbUpdateKey).
export function usbUpdateUnconfirmed(model) {
  return isBatteryModel(model);
}

// hasNoDisplay: models without a display show the USB update with their
// lights only (docs/FIRMWARE-UPDATE.md, section 6), so no screen asks them
// about a hand symbol or a progress bar.
export function hasNoDisplay(model) {
  return ['soundtouch 10', 'soundtouch sa-5', 'soundtouch 300', 'wireless link'].includes(modelKey(model));
}

// noStickStart: a model STR's notes say never reads a USB stick when it starts
// (utils.js neverReadsStick, docs/MODELS.md: the SoundTouch 300, SA-5, Wave
// and the Wireless Link adapter among them). The ladder still prepares the
// checked file on a stick, but screens A and C say the stick start is not
// confirmed there and name the speaker's own update page (Route B) as the
// other way to put the same Update.stu on.
export function noStickStart(model) {
  return neverReadsStick({ model: String(model || '') });
}

// knownStickKeys: the models whose USB update start (4 and Volume minus) and
// reset (1 and Volume minus) come from owners and community guides. Every
// other model gets no invented buttons.
function knownStickKeys(model) {
  return ['soundtouch 10', 'soundtouch 20', 'soundtouch 30', 'soundtouch portable'].includes(modelKey(model));
}

// isMicroUsbOnly: the SoundTouch 10's only USB port is a small micro-USB
// socket. A stick goes in through a micro-USB OTG adapter (or is an OTG
// stick); a plain micro-USB cable does not work. Screen C says so in place of
// the generic port line.
export function isMicroUsbOnly(model) {
  return String(model || '').trim().toLowerCase() === 'soundtouch 10';
}

// notStartedStartKey is the first point of the "the update did not start"
// checklist: the same button combination as screen C, stressed that the
// buttons are held before the power comes on and until the hand appears. The
// only model with known keys and no display is the SoundTouch 10, so the
// lights sentence carries its order: power first, then the keys.
export function notStartedStartKey(model) {
  if (isBatteryModel(model)) return 'fwLadder.nsKeysBattery';
  if (!knownStickKeys(model)) return 'fwLadder.nsKeysGeneric';
  return hasNoDisplay(model) ? 'fwLadder.nsKeysLights' : 'fwLadder.nsKeys';
}

// notStartedResetKey is the last point of that checklist: Bose's factory
// reset with 1 and Volume minus where it is known, the manual's otherwise.
export function notStartedResetKey(model) {
  if (!knownStickKeys(model)) return 'darkCheck.resetGeneric';
  return hasNoDisplay(model) ? 'fwLadder.nsResetLights' : 'fwLadder.nsReset';
}

// noStickNote is the line a noStickStart model gets on screens A and C, with
// the link to Route B.
function noStickNote(model) {
  if (!noStickStart(model)) return '';
  return `<div class="fw-ladder-note small" data-ladder-note="no-stick">${esc(t('fwLadder.noStick'))} `
    + `${openLink(FIRMWARE_ROUTE_B_URL, t('fwLadder.routeBLink'))}</div>`;
}

// portSetupB: a SoundTouch 20 or 30 of the older hardware (moduleType scm,
// no Bluetooth button) gets the socket named. A Series I SoundTouch 20 has two
// on the back, SETUP A (micro-USB) and SETUP B (USB-A), and Bose's own USB
// update instructions use SETUP B; the hint used to say the port "may be
// micro-USB" and need an OTG adapter, which sent owners to the wrong socket
// (docs/FIRMWARE-UPDATE.md, "The port").
export function portSetupB(model, moduleType) {
  const m = String(model || '').trim().toLowerCase();
  const mt = String(moduleType || '').trim().toLowerCase();
  return mt === 'scm' && (m === 'soundtouch 20' || m === 'soundtouch 30');
}

// fallbacksFor is the list of smaller steps the plan offers after stepId
// stalled. A step at or below the speaker's version would be a downgrade, so
// it never shows, whatever the plan was built from. A list left with nothing
// but the stalled step itself is no smaller route: empty.
export function fallbacksFor(plan, stepId) {
  const raw = plan && plan.fallbacks && plan.fallbacks[stepId];
  if (!Array.isArray(raw)) return [];
  const cur = plan.current;
  const fb = raw.filter(s => !(cur && versionReached(cur, s.version)));
  return fb.some(s => s.id !== stepId) ? fb : [];
}

// activeSteps is the list the user works through: the plan's steps, or, after
// a stall where the user chose smaller steps, the fallback sub-ladder followed
// by the rest of the plan.
export function activeSteps(plan, st) {
  const steps = (plan && Array.isArray(plan.steps)) ? plan.steps : [];
  const fbFor = st && st.fallbackFor;
  const fb = fbFor ? fallbacksFor(plan, fbFor) : [];
  if (!fb.length) return steps;
  const at = steps.findIndex(s => s.id === fbFor);
  if (at < 0) return steps;
  return [...fb, ...steps.slice(at + 1)];
}

// currentStep is the step on screen: the saved one while it is still ahead,
// otherwise the first one.
export function currentStep(plan, st) {
  const steps = activeSteps(plan, st);
  if (!steps.length) return null;
  const saved = st && st.stepId && steps.find(s => s.id === st.stepId);
  return saved || steps[0];
}

// ladderView decides which screen shows. net is false when the step cannot go
// over the network (no address for the speaker): a saved network screen then
// shows the stick screen.
export function ladderView(plan, st, net) {
  if (!plan) return 'loading';
  const s = st || {};
  if (s.manual) return 'manual';
  switch (plan.status) {
    case 'needs-version': return 'manual';
    case 'needs-bluetooth': return 'bluetooth';
    case 'unsupported': return 'unsupported';
    case 'route': return 'route';
    case 'uptodate': return 'done';
    case 'final': return s.finalByStick ? (s.screen === 'C' ? 'C' : 'B') : 'D';
    case 'ladder': break;
    default: return 'error';
  }
  if (!s.started) return 'A';
  const step = currentStep(plan, s);
  if (!step) return 'done';
  if (step.source === 'bose' && !s.finalByStick) return 'D';
  if (s.screen === 'C') return 'C';
  return s.screen === 'N' && net !== false ? 'N' : 'B';
}

// NET_TO_STICK are the network failures that send a step to the USB stick:
// the update page did not answer, or did not take the file. Everything else
// (a download that broke off, a speaker still restarting) is tried again or
// checked again first, with the stick still one click away.
export const NET_TO_STICK = ['unreachable', 'noPage', 'agentNoPage', 'strTooOld', 'refused', 'uploadStopped'];

// netFallsBackToStick: whether a failed network step goes on by stick at once.
// A missing backend call (an older build) counts as "no update page".
export function netFallsBackToStick(err) {
  const code = fwErrorCode(err);
  if (code) return NET_TO_STICK.includes(code);
  return /not available in this build/.test(String((err && err.message) || err || ''));
}

// ladderClickCount is the design's click budget, without the speaker's own
// buttons: 2 on screen A, 3 per stick step (pick the stick, Prepare, Check
// again), 2 for the final one-click update.
export function ladderClickCount(plan) {
  const n = ((plan && plan.steps) || []).filter(s => s.source === 'archive').length;
  return 2 + n * 3 + 2;
}

// ladderMinutes is the honest range: 10 to 20 minutes per step on the speaker.
export function ladderMinutes(plan) {
  const n = ((plan && plan.steps) || []).length;
  return { min: n * 10, max: n * 20 };
}

// The network route's pace, as measured in the field (2026-12-12, an ST10
// from 9.0.41 to 27.0.6 in three steps, about 24 minutes): the speaker's
// update page takes the file at about 300 kB/s; 250 kB/s is the slow end the
// estimate allows for. Around the upload each step downloads and checks its
// file and waits for the speaker's restart (about 40 s there): 2 to 4 minutes.
export const NET_UPLOAD_FAST_BPS = 300_000;
export const NET_UPLOAD_SLOW_BPS = 250_000;
const NET_STEP_EXTRA_MIN = { min: 2, max: 4 };
// A step whose size the plan does not give is counted as large as the
// largest file of the ladders (Bose's 27.0.6 for the scm family, 106 MB).
const NET_STEP_DEFAULT_BYTES = 106_000_000;

function netStepRaw(step) {
  const size = step && Number(step.innerSize) > 0 ? Number(step.innerSize) : NET_STEP_DEFAULT_BYTES;
  return {
    min: size / NET_UPLOAD_FAST_BPS / 60 + NET_STEP_EXTRA_MIN.min,
    max: size / NET_UPLOAD_SLOW_BPS / 60 + NET_STEP_EXTRA_MIN.max,
  };
}

// netStepMinutes is one network step's range in whole minutes: an 80 MB step
// takes 6 to 10, a 96 MB one 7 to 11.
export function netStepMinutes(step) {
  const r = netStepRaw(step);
  return { min: Math.max(1, Math.floor(r.min)), max: Math.ceil(r.max) };
}

// ladderNetMinutes is the whole ladder over the network, rounded out to five
// minutes so it promises no precision it does not have: the ST10's three steps
// (80, 92 and 96 MB) come to 20 to 30 minutes.
export function ladderNetMinutes(steps) {
  const list = Array.isArray(steps) ? steps : [];
  if (!list.length) return { min: 0, max: 0 };
  let lo = 0;
  let hi = 0;
  for (const s of list) {
    const r = netStepRaw(s);
    lo += r.min;
    hi += r.max;
  }
  return { min: Math.max(5, Math.floor(lo / 5) * 5), max: Math.ceil(hi / 5) * 5 };
}

// netTested: every one of the steps was seen going in over the network on a
// real speaker.
export function netTested(steps) {
  const list = Array.isArray(steps) ? steps : [];
  return list.length > 0 && list.every(s => s && s.networkVerified);
}

// uploadMinutesLeft is the time still to go for the upload, in whole minutes,
// from the pace so far. Until that pace means anything (the first 20 seconds
// or the first megabyte) it assumes the slow end, 250 kB/s. null without a
// size.
export function uploadMinutesLeft(done, total, elapsedMs) {
  const d = Number(done) || 0;
  const n = Number(total) || 0;
  if (n <= 0) return null;
  const left = Math.max(0, n - d);
  const secs = (Number(elapsedMs) || 0) / 1000;
  let bps = NET_UPLOAD_SLOW_BPS;
  if (secs >= 20 && d >= 1_000_000) bps = d / secs;
  return Math.max(1, Math.ceil(left / bps / 60));
}

// formatElapsed: "0:42", "7:05", "1:02:10".
export function formatElapsed(ms) {
  const total = Math.max(0, Math.floor((Number(ms) || 0) / 1000));
  const h = Math.floor(total / 3600);
  const m = Math.floor((total % 3600) / 60);
  const sec = String(total % 60).padStart(2, '0');
  return h ? `${h}:${String(m).padStart(2, '0')}:${sec}` : `${m}:${sec}`;
}

// stickVerdict mirrors sticksetup.FirmwareStickProblem for the screen: the
// backend checks again before it writes anything. An Update.stu already on the
// stick is replaced by the write, and STR's own install files come off the
// stick before it, so the space of both counts as free, as there.
//   check: the CheckStick answer; need: the file size in bytes
export function stickVerdict(check, need) {
  const c = check || {};
  const warnLarge = !!c.tooLarge;
  // warnOther: the stick holds files besides Update.stu (STR's own install
  // files do not count, the backend removes them). A hint only, never a block:
  // the Bose updater is most reliable on an otherwise empty stick.
  const warnOther = !!c.otherFiles;
  if (!c.ok) return { ok: false, problem: c.reason || 'not-writable', warnLarge, warnOther };
  if (c.clusterTooBig) return { ok: false, problem: 'cluster-too-big', warnLarge, warnOther };
  const free = (c.freeBytes || 0) + (c.existingFirmwareBytes || 0) + (c.strPayloadBytes || 0);
  if (free < (need || 0) + 10 * 1000 * 1000) return { ok: false, problem: 'no-space', warnLarge, warnOther };
  return { ok: true, problem: '', warnLarge, warnOther };
}

// formatBytes: "7.5 GB" / "512 MB".
export function formatBytes(n) {
  const b = Number(n) || 0;
  if (b >= 1e9) return `${(b / 1e9).toFixed(1)} GB`;
  return `${Math.round(b / 1e6)} MB`;
}

// ladderProgressText turns one "fwladder:progress" event into the line under
// the Prepare button. opts.uploadMs is how long the upload has been running:
// with it and the event's byte counts, the upload line says how much is sent
// and about how many minutes are left.
export function ladderProgressText(p, opts) {
  const e = p || {};
  const pct = typeof e.pct === 'number' && e.pct >= 0 ? `${e.pct} %` : '';
  if (e.phase === 'upload' && opts && typeof opts.uploadMs === 'number' && Number(e.total) > 0 && Number(e.done) > 0) {
    const left = uploadMinutesLeft(e.done, e.total, opts.uploadMs);
    return t('fwLadder.pUploadLeft', {
      pct: pct || '0 %', done: formatBytes(Math.min(e.done, e.total)), total: formatBytes(e.total), min: left,
    });
  }
  switch (e.phase) {
    case 'verify': return t('fwLadder.pVerify');
    case 'download': return t('fwLadder.pDownload', { pct }).trim();
    case 'extract': return t('fwLadder.pExtract', { pct }).trim();
    case 'write': return t('fwLadder.pWrite', { pct }).trim();
    case 'eject': return t('fwLadder.pEject');
    // The network step's own phases, worded as the one-click update's.
    case 'upload': return t('fwGuide.autoUpload', { pct }).trim();
    case 'install': return t('fwGuide.autoInstall');
    case 'checking': return t('fwLadder.checking');
    case 'done': return t('fwLadder.pDone');
    default: return t('fwLadder.pStart');
  }
}

const STICK_PROBLEMS = ['gone', 'too-small', 'read-only', 'not-writable', 'macos-privacy', 'not-fat32', 'cluster-too-big', 'no-space'];

export function stickProblemText(problem) {
  const p = STICK_PROBLEMS.includes(problem) ? problem : 'not-writable';
  return t(`fwLadder.stick.${p}`);
}

// ladderErrorText explains a failed "Prepare stick" (FirmwareStickResult).
export function ladderErrorText(res) {
  const r = res || {};
  switch (r.code) {
    case 'fingerprint': return t('fwLadder.w7');
    case 'stick': return stickProblemText(r.detail);
    case 'download': return t('fwLadder.errDownload');
    case 'write': return t('fwLadder.errWrite');
    case 'cancelled': return t('fwLadder.errCancelled');
    case 'busy': return t('fwLadder.errBusy');
    case 'file-type': return t('fwLadder.errFileType');
    default: return t('fwLadder.errOther', { error: r.detail || r.code || '?' });
  }
}

// ---- persisted state, per speaker ----

const STORE_PREFIX = 'str.fwladder.';

// ladderKey: the speaker's own ID when known, else its address, else the model.
export function ladderKey(plan, ident) {
  const id = ident || {};
  return String((plan && plan.deviceId) || id.host || id.model || 'speaker').trim();
}

// ladderKeys: every key the state is saved under, the speaker's ID first. The
// state also goes under the address, so it is found again after a restart
// even when the speaker cannot be read then (no ID in the plan).
export function ladderKeys(plan, ident) {
  const id = ident || {};
  const keys = [ladderKey(plan, id), String(id.host || id.model || 'speaker').trim()];
  return keys.filter((k, i) => k && keys.indexOf(k) === i);
}

// loadLadderStateAny returns the first saved state among keys.
export function loadLadderStateAny(keys, storage) {
  for (const k of keys || []) {
    const v = loadLadderState(k, storage);
    if (v) return v;
  }
  return null;
}

// The part of the state worth keeping across an app restart or a speaker
// reboot. Progress, drives and results are always fresh.
export function persistable(st) {
  const s = st || {};
  return {
    started: !!s.started,
    ack: !!s.ack,
    stepId: s.stepId || '',
    screen: s.screen === 'C' || s.screen === 'N' ? s.screen : 'B',
    fallbackFor: s.fallbackFor || '',
    finalByStick: !!s.finalByStick,
    seen: s.seen || '',
    stickDrive: s.stickDrive || '',
    viaStick: s.viaStick || '',
  };
}

export function loadLadderState(key, storage) {
  try {
    const store = storage || (typeof localStorage !== 'undefined' ? localStorage : null);
    if (!store) return null;
    const raw = store.getItem(STORE_PREFIX + key);
    if (!raw) return null;
    const v = JSON.parse(raw);
    return v && typeof v === 'object' ? persistable(v) : null;
  } catch {
    return null;
  }
}

export function saveLadderState(key, st, storage) {
  try {
    const store = storage || (typeof localStorage !== 'undefined' ? localStorage : null);
    if (!store) return;
    store.setItem(STORE_PREFIX + key, JSON.stringify(persistable(st)));
  } catch {
    // Private window or blocked storage: the guide still works, it just
    // starts over after a restart.
  }
}

// resumeState merges a saved state into a fresh plan: a saved step that is no
// longer ahead (the speaker has moved on) falls back to the plan's first step.
export function resumeState(plan, saved) {
  if (!saved) return {};
  const st = { ...saved };
  const steps = activeSteps(plan, st);
  if (st.stepId && !steps.some(s => s.id === st.stepId)) {
    st.stepId = '';
    st.screen = 'B';
  }
  if (st.fallbackFor && !fallbacksFor(plan, st.fallbackFor).length) st.fallbackFor = '';
  return st;
}

// resumeOnNet sends a resumed step back to the network screen when nothing
// says the stick was chosen for it in a build that offers the network route.
// viaStick holds the step a stick screen was opened for; a state saved before
// the network route existed has none. An ST10 owner on 9.0.41 (2026-12-11)
// had prepared a stick for 14.00.33 in v1.15.0, and v1.16.0 resumed him on
// "the stick is ready" (screen C) for a stick wiped since, with the network
// update for the same step two screens away and never seen. A deliberate
// stick choice in this build (the stick fold, a page that did not take the
// file, "Prepare the stick again") records the step and stays on the stick.
//   net: whether this speaker can take a step over the network
export function resumeOnNet(plan, st, net) {
  const s = st || {};
  if (!net || !s.started || s.finalByStick) return s;
  if (s.screen !== 'B' && s.screen !== 'C') return s;
  if (!plan || plan.status !== 'ladder') return s;
  const step = currentStep(plan, s);
  if (!step || step.source === 'bose') return s;
  if (s.viaStick === step.id) return s;
  return { ...s, screen: 'N' };
}

// ---- rendering ----

function esc(s) { return escapeHtml(s); }

function badge(step) {
  const src = step.source === 'bose' ? t('fwLadder.badgeBose') : t('fwLadder.badgeArchive');
  const tested = step.liveVerified ? t('fwLadder.tested') : t('fwLadder.untested');
  return `<span class="fw-ladder-badge">${esc(src)}</span> `
    + `<span class="fw-ladder-badge ${step.liveVerified ? 'fw-ladder-tested' : 'fw-ladder-untested'}">${esc(tested)}</span>`;
}

function stepLabel(step) {
  return step.source === 'bose' ? t('fwLadder.stepBose', { version: step.version }) : step.version;
}

// netBadge marks the network route as untried on real hardware, in the same
// badge style as a step's own "not tested" mark, or as tried when a field
// report saw the step(s) go in over the network.
function netBadge(tested) {
  if (tested) {
    return `<span class="fw-ladder-badge fw-ladder-tested" data-ladder-note="net-tested">${esc(t('fwLadder.netTested'))}</span>`;
  }
  return `<span class="fw-ladder-badge fw-ladder-untested" data-ladder-note="net-untested">${esc(t('fwLadder.netUntested'))}</span>`;
}

// keepPoweredHtml is said before every network start: the speaker restarts on
// its own, and power or Wi-Fi lost mid-step is the one way to break it.
function keepPoweredHtml() {
  return `<div class="fw-ladder-warn" data-ladder-note="keep-powered">${esc(t('fwLadder.keepPowered'))}</div>`;
}

function screenA(plan, st, net) {
  const steps = plan.steps || [];
  const n = steps.length;
  const mins = ladderMinutes(plan);
  const netMins = ladderNetMinutes(steps);
  // Over the network the estimate comes from the file sizes; by stick it is
  // the old honest range, plus the stick's own minutes.
  const time = net
    ? `<div class="small" data-ladder-note="net-time">${esc(t('fwLadder.netTime', { min: netMins.min, max: netMins.max }))}</div>`
      + keepPoweredHtml()
    : `<div class="muted small">${esc(t('fwLadder.time', { min: mins.min, max: mins.max }))}</div>`;
  const list = steps.map(s => `<li><b>${esc(stepLabel(s))}</b> ${badge(s)}</li>`).join('');
  const now = plan.versionFrom === 'manual' ? 'fwLadder.nowManual' : 'fwLadder.now';
  return `<b>${esc(t('fwLadder.title', { n }))}</b>`
    + `<div>${esc(t(now, { version: plan.current || '?' }))}</div>`
    // The first way is Bose's own app; the steps below are the second.
    + boseAppHtml()
    + `<div class="fw-guide-route" data-fwroute="steps"><b>${esc(t('fwLadder.r2Title'))}</b></div>`
    + `<ol class="fw-ladder-steps">${list}</ol>`
    + (net ? `<div class="small" data-ladder-note="net">${esc(t('fwLadder.netNote'))} ${netBadge(netTested(steps))}</div>` : '')
    + time
    + (plan.oldStart ? `<div class="fw-ladder-note">${esc(t('fwLadder.oldStart'))}</div>` : '')
    // Said before the start, so the owner has the adapter at hand for step 1.
    + (isMicroUsbOnly(plan.model) ? `<div class="fw-ladder-note" data-ladder-note="micro-usb">${esc(t('fwLadder.w4St10'))}</div>` : '')
    + noStickNote(plan.model)
    + `<div class="fw-ladder-warn">${esc(t('fwLadder.w1', { n }))}</div>`
    + `<label class="fw-ladder-ack"><input type="checkbox" data-ladder="ack"${st.ack ? ' checked' : ''}> ${esc(t('fwLadder.w1Check'))}</label>`
    + `<div class="fw-guide-dl"><button type="button" class="btn btn-mini btn-primary" data-ladder="start"${st.ack ? '' : ' disabled'}>${esc(t('fwLadder.start'))}</button></div>`
    + `<div><a href="#" class="link small" data-ladder="manual">${esc(t('fwLadder.notFound'))}</a></div>`;
}

function justDoneHtml(st) {
  if (!st || !st.justDone) return '';
  // Over the network there is no stick to take out.
  const key = st.justDoneNet ? 'fwLadder.reachedNet' : 'fwLadder.reached';
  return `<div class="small fw-ladder-ok">${esc(t(key, { version: st.justDone }))}</div>`;
}

function stepHeader(plan, st, step) {
  const steps = activeSteps(plan, st);
  const k = steps.findIndex(s => s.id === step.id) + 1;
  return `<b>${esc(t('fwLadder.stepTitle', { k: k || 1, n: steps.length || 1, version: step.version }))}</b> ${badge(step)}`;
}

function driveOptions(st) {
  const drives = st.drives || [];
  if (!drives.length) return '';
  return drives.map(d => {
    const name = d.label ? `${d.label} (${d.path})` : d.path;
    const label = `${name}, ${formatBytes(d.totalBytes)}${d.filesystem ? `, ${d.filesystem}` : ''}`;
    return `<option value="${esc(d.path)}"${d.path === st.drive ? ' selected' : ''}>${esc(label)}</option>`;
  }).join('');
}

function stickStatusHtml(st, step) {
  if (!st.drive) return '';
  if (st.checking) return `<div class="muted small">${esc(t('fwLadder.checkingStick'))}</div>`;
  if (!st.check) return '';
  const v = stickVerdict(st.check, step.innerSize);
  let out = '';
  if (v.warnLarge) out += `<div class="fw-ladder-note small">${esc(t('fwLadder.w3Large'))}</div>`;
  if (v.warnOther) out += `<div class="fw-ladder-note small" data-ladder-note="other-files">${esc(t('fwLadder.otherFiles'))}</div>`;
  if (v.ok) return out + `<div class="small fw-ladder-ok">${esc(t('fwLadder.stickOk'))}</div>`;
  out += `<div class="small setup-err">${esc(stickProblemText(v.problem))}</div>`;
  if (v.problem === 'not-fat32' || v.problem === 'cluster-too-big') {
    out += `<div class="fw-guide-dl"><button type="button" class="btn btn-mini" data-ladder="format">${esc(t('fwLadder.format'))}</button></div>`;
  }
  return out;
}

// uploadOpts is what the upload line needs from the session: how long the
// upload has run (the first upload event set uploadStartedAt).
function uploadOpts(st, now) {
  if (!st || !st.uploadStartedAt) return undefined;
  return { uploadMs: (now || Date.now()) - st.uploadStartedAt };
}

// elapsedText is the line under a running network step: the time since its
// start.
export function elapsedText(st, now) {
  if (!st || !st.netStartedAt) return '';
  return t('fwLadder.elapsed', { time: formatElapsed((now || Date.now()) - st.netStartedAt) });
}

// screenN sends one step over the network: ST Reborn downloads and checks the
// step's file, and the speaker's own update page takes it (FlashFirmwareStep).
// The USB stick for the same step stays folded below, the last way.
function screenN(plan, st, step, ident) {
  const model = plan.model || (ident && ident.model) || '';
  const busy = !!st.netBusy;
  let status = '';
  if (busy) status = esc(ladderProgressText(st.progress, uploadOpts(st)));
  else if (st.netError) status = `<span class="setup-err">${esc(st.netError)}</span>`;
  let same = '';
  if (st.netSame) {
    // The speaker answered again on its old version. It may still be busy
    // installing (several restarts are normal), so check again before the
    // stick is suggested.
    same = `<div class="small setup-err" data-ladder-note="net-same">${esc(t('fwLadder.netSame', { version: st.netSame }))}</div>`;
  }
  const again = st.netSame || st.netWait;
  const mins = netStepMinutes(step);
  return justDoneHtml(st) + stepHeader(plan, st, step)
    + `<div><b>${esc(t('fwLadder.netTitle'))}</b> ${netBadge(!!step.networkVerified)}</div>`
    + `<div class="muted small">${esc(t(step.source === 'archive' ? 'fwLadder.netIntro' : 'fwLadder.netIntroBose'))}</div>`
    + `<div class="small" data-ladder-note="net-step-time">${esc(t('fwLadder.netStepTime', {
      min: mins.min, max: mins.max, size: formatBytes(step.innerSize || NET_STEP_DEFAULT_BYTES),
    }))}</div>`
    + (isBatteryModel(model) ? `<div class="small"><b>${esc(t('fwGuide.autoConfirmBattery'))}</b></div>` : '')
    + '<div class="fw-guide-dl">'
    + `<button type="button" class="btn btn-mini btn-primary" data-ladder="net-go"${busy ? ' disabled' : ''}>${esc(t(st.netError ? 'fwLadder.netRetry' : 'fwLadder.netGo'))}</button>`
    + (again && !busy ? ` <button type="button" class="btn btn-mini" data-ladder="net-recheck">${esc(t('fwLadder.recheck'))}</button>` : '')
    + '</div>'
    + `<div class="fw-ladder-status small" aria-live="polite">${status}</div>`
    + (busy && st.netStartedAt ? `<div class="muted small fw-ladder-elapsed" data-ladder-note="elapsed">${esc(elapsedText(st))}</div>` : '')
    + same
    + keepPoweredHtml()
    + `<details class="fw-ladder-stickfold"${st.netSame ? ' open' : ''}>`
    + `<summary><b>${esc(t('fwGuide.r3Sum'))}</b></summary>`
    + `<div class="muted small">${esc(t('fwLadder.stickFoldBody'))}</div>`
    + noStickNote(model)
    + `<div class="fw-guide-dl"><button type="button" class="btn btn-mini" data-ladder="use-stick"${busy ? ' disabled' : ''}>${esc(t('fwLadder.prepTitle'))}</button></div>`
    + '</details>';
}

function screenB(plan, st, step, net) {
  const v = st.check ? stickVerdict(st.check, step.innerSize) : { ok: false };
  const busy = !!st.busy;
  const drives = driveOptions(st);
  const picker = drives
    ? `<select data-ladder="drive" aria-label="${esc(t('fwLadder.drive'))}"><option value="">${esc(t('fwLadder.pickDrive'))}</option>${drives}</select>`
    : `<span class="muted small">${esc(st.drivesLoading ? t('fwLadder.lookingDrives') : t('fwLadder.noDrives'))}</span>`;
  let status = '';
  if (busy) status = esc(ladderProgressText(st.progress));
  else if (st.result && !st.result.ok) status = `<span class="setup-err">${esc(ladderErrorText(st.result))}</span>`;
  const archive = step.source === 'archive';
  // Why this step is on the stick: the update page did not take it.
  const why = st.netToStick
    ? `<div class="small setup-err" data-ladder-note="net-to-stick">${esc(t('fwLadder.netToStick', { error: st.netToStick }))}</div>`
    : '';
  return justDoneHtml(st) + stepHeader(plan, st, step)
    + why
    + `<div><b>${esc(t('fwLadder.prepTitle'))}</b></div>`
    + `<div class="muted small">${esc(t(archive ? 'fwLadder.prepIntro' : 'fwLadder.prepIntroBose'))}</div>`
    + `<div class="fw-guide-dl"><label class="small">${esc(t('fwLadder.drive'))}</label> ${picker} `
    + `<button type="button" class="btn btn-mini" data-ladder="refresh"${busy ? ' disabled' : ''}>${esc(t('fwLadder.refresh'))}</button></div>`
    + stickStatusHtml(st, step)
    + '<div class="fw-guide-dl">'
    + `<button type="button" class="btn btn-mini btn-primary" data-ladder="prepare"${v.ok && !busy ? '' : ' disabled'}>${esc(t('fwLadder.prepare'))}</button>`
    + (busy ? ` <button type="button" class="btn btn-mini" data-ladder="cancel">${esc(t('fwLadder.cancel'))}</button>` : '')
    + '</div>'
    + `<div class="fw-ladder-status small" aria-live="polite">${status}</div>`
    + `<div class="small"><a href="#" class="link" data-ladder="have-file">${esc(t('fwLadder.haveFile'))}</a>`
    + (archive ? ` · <a href="#" class="link" data-ladder="open-source">${esc(t('fwLadder.openArchive'))}</a>` : '')
    + '</div>'
    + (net && !busy && !st.finalByStick ? `<div class="small"><a href="#" class="link" data-ladder="net-retry">${esc(t('fwLadder.netBack'))}</a></div>` : '');
}

// stalledHelp is what follows "the speaker still reports firmware X". An
// unchanged version has two causes with opposite remedies: the update ran and
// its bar stayed empty (a smaller in-between file is the documented way round),
// or the speaker never entered the USB update and booted normally (no hand on
// the display, back on the network within a minute or two). A smaller file
// cannot fix a start that never happened, so the guide asks first, and only
// the "it ran" answer offers smaller steps.
function stalledHelp(plan, st, step, model) {
  const started = st.recheck && st.recheck.started;
  if (started === true) {
    const fb = !st.fallbackFor && fallbacksFor(plan, step.id).length > 0;
    return `<div class="fw-ladder-warn">${esc(t('fwLadder.w6'))}</div>`
      + '<div class="fw-guide-dl">'
      + `<button type="button" class="btn btn-mini" data-ladder="retry">${esc(t('fwLadder.retry'))}</button>`
      + (fb ? ` <button type="button" class="btn btn-mini" data-ladder="smaller">${esc(t('fwLadder.smaller'))}</button>` : '')
      + '</div>';
  }
  if (started === false) {
    return `<div class="fw-ladder-warn" data-ladder-note="not-started">${esc(t('fwLadder.notStarted'))}`
      + '<ul class="fw-guide-steps">'
      + `<li>${esc(t(notStartedStartKey(model)))}</li>`
      + `<li>${esc(t('fwLadder.nsPort'))}</li>`
      + `<li>${esc(t('fwLadder.nsStick'))}</li>`
      + `<li>${esc(t(notStartedResetKey(model)))}</li>`
      + '</ul></div>'
      + '<div class="fw-guide-dl">'
      + `<button type="button" class="btn btn-mini" data-ladder="retry">${esc(t('fwLadder.retry'))}</button>`
      + '</div>';
  }
  return `<div><b>${esc(t(hasNoDisplay(model) ? 'fwLadder.startedQLights' : 'fwLadder.startedQ'))}</b></div>`
    + `<div class="muted small">${esc(t('fwLadder.startedWhy'))}</div>`
    + '<div class="fw-guide-dl">'
    + `<button type="button" class="btn btn-mini" data-ladder="started-yes">${esc(t('fwLadder.startedYes'))}</button> `
    + `<button type="button" class="btn btn-mini" data-ladder="started-no">${esc(t('fwLadder.startedNo'))}</button>`
    + '</div>';
}

// stickReadyHtml opens screen C by saying what the last click did: the stick
// is written. Screen C used to start straight with "install it on the
// speaker", and an ST10 owner on 9.0.41 (2026-12-10) read that card, with the
// STR install stick section open below it, as "the stick is still to be
// prepared" and went for the STR stick's button instead. The drive is the one
// the stick was written on; a state saved before it was kept has none.
function stickReadyHtml(st, step) {
  const drive = st.stickDrive || '';
  const line = drive
    ? t('fwLadder.stickReady', { drive, version: step.version })
    : t('fwLadder.stickReadyNoDrive', { version: step.version });
  return `<div class="small fw-ladder-ok" data-ladder-note="stick-ready">${esc(line)}</div>`
    + (st.ejectedByHand ? `<div class="small fw-ladder-note">${esc(t('fwLadder.ejectByHand'))}</div>` : '');
}

function screenC(plan, st, step, ident, net) {
  const model = plan.model || (ident && ident.model) || '';
  let check = '';
  if (st.rechecking) check = `<div class="small">${esc(t('fwLadder.checking'))}</div>`;
  else if (st.recheck && st.recheck.state === 'same') {
    check = `<div class="small setup-err">${esc(t('fwLadder.stalled', { version: st.recheck.version || '?' }))}</div>`
      + stalledHelp(plan, st, step, model);
  } else if (st.recheck && st.recheck.state === 'unknown') {
    check = `<div class="small">${esc(t('fwLadder.notFoundAfter'))}</div>` + versionPicker('recheck-version');
  }
  return stepHeader(plan, st, step)
    + stickReadyHtml(st, step)
    // The network route stays one click away here too: the stick may have
    // been wiped or lent since it was written, and screen C was the only
    // screen without a way back to it (an ST10 owner, 2026-12-11).
    + (net && !st.finalByStick && !st.rechecking
      ? `<div class="small" data-ladder-note="net-from-c"><a href="#" class="link" data-ladder="net-retry">${esc(t('fwLadder.netBack'))}</a></div>`
      : '')
    + `<div><b>${esc(t('fwLadder.installTitle'))}</b></div>`
    + '<ol class="fw-guide-steps">'
    + `<li>${esc(t(powerOffKey(model)))}</li>`
    + `<li>${esc(t('fwLadder.c2'))}`
    + (isMicroUsbOnly(model)
      ? `<div class="fw-ladder-note small" data-ladder-note="micro-usb">${esc(t('fwLadder.w4St10'))}</div>`
      : `<div class="muted small">${esc(t('fwLadder.w4'))}`
        + (portSetupB(model, plan.moduleType || (ident && ident.moduleType)) ? ` ${esc(t('fwLadder.w4Scm'))}` : '')
        + '</div>')
    + noStickNote(model)
    + '</li>'
    + `<li>${esc(t(usbUpdateKey(model)))}`
    + (usbUpdateUnconfirmed(model) ? `<div class="muted small">${esc(t('fwLadder.c3Unconfirmed'))}</div>` : '')
    + '</li>'
    + `<li>${esc(t('fwLadder.c4'))}</li>`
    + `<li>${esc(t('fwLadder.c5'))}</li>`
    + '</ol>'
    + `<div class="fw-ladder-warn">${esc(t('fwLadder.w2'))}`
    + (isBatteryModel(model) ? ` <b>${esc(t('fwLadder.w2Battery'))}</b>` : '') + '</div>'
    + `<div class="muted small">${esc(t('fwLadder.w5'))}</div>`
    + `<div class="fw-guide-dl"><button type="button" class="btn btn-mini btn-primary" data-ladder="recheck"${st.rechecking ? ' disabled' : ''}>${esc(t('fwLadder.recheck'))}</button>`
    + ` <a href="#" class="link small" data-ladder="back-stick">${esc(t('fwLadder.backToStick'))}</a></div>`
    + check;
}

function versionPicker(act) {
  // No version stands preselected: the first entry is the oldest, and a
  // click on the button without a choice must not plan from it.
  const opts = `<option value="" selected>${esc(t('fwLadder.manualPick'))}</option>`
    + MANUAL_VERSIONS.map(v => `<option value="${esc(v.id)}">${esc(v.labelKey ? t(v.labelKey) : v.label)}</option>`).join('');
  return `<div class="fw-guide-dl"><select data-ladder-field="version" aria-label="${esc(t('fwLadder.manualVersion'))}">${opts}</select>`
    + ` <button type="button" class="btn btn-mini btn-primary" data-ladder="${act}">${esc(t('fwLadder.manualGo'))}</button></div>`;
}

function screenManual(plan, st, ident) {
  const model = String((plan && plan.model) || (ident && ident.model) || '').trim();
  const known = MANUAL_MODELS.some(m => m.model && m.model.toLowerCase() === model.toLowerCase());
  const models = MANUAL_MODELS.map((m) => {
    const sel = m.model ? m.model.toLowerCase() === model.toLowerCase() : !known;
    return `<option value="${esc(m.model)}"${sel ? ' selected' : ''}>${esc(m.labelKey ? t(m.labelKey) : m.label)}</option>`;
  }).join('');
  return `<b>${esc(t('fwLadder.manualTitle'))}</b>`
    + `<div class="muted small">${esc(t('fwLadder.manualHow'))}</div>`
    + `<div class="fw-guide-dl"><label class="small">${esc(t('fwLadder.manualModel'))}</label> `
    + `<select data-ladder-field="model" aria-label="${esc(t('fwLadder.manualModel'))}">${models}</select></div>`
    + `<div class="fw-guide-dl"><label class="small">${esc(t('fwLadder.manualVersion'))}</label></div>`
    + versionPicker('manual-go')
    + (st && st.manualError ? `<div class="small setup-err">${esc(st.manualError)}</div>` : '');
}

function openLink(url, label, cls) {
  return `<a href="#" class="${cls || 'link'}" data-ladder="open-url" data-url="${esc(url)}">${esc(label)}</a>`;
}

// screenRoute is the documented, unchecked route for a model outside the
// checked ladder: the steps as a list, why the app cannot prepare the stick
// for them, which archive folder the guide names and which files in it are
// another model's, and the guide.
function screenRoute(plan) {
  const steps = plan.steps || [];
  const list = steps.map(s => `<li><b>${esc(stepLabel(s))}</b> ${badge(s)}</li>`).join('');
  const now = plan.versionFrom === 'manual' ? 'fwLadder.nowManual' : 'fwLadder.now';
  const avoid = Array.isArray(plan.avoid) ? plan.avoid : [];
  return `<b>${esc(t('fwLadder.routeTitle', { n: steps.length }))}</b>`
    + `<div>${esc(t(now, { version: plan.current || '?' }))}</div>`
    + boseAppHtml()
    + `<ol class="fw-ladder-steps">${list}</ol>`
    + `<div class="fw-ladder-warn" data-ladder-note="route">${esc(t('fwLadder.routeWhy'))}</div>`
    + (plan.folder ? `<div class="small" data-ladder-note="folder">${esc(t('fwLadder.routeFolder', { folder: plan.folder }))}</div>` : '')
    + (avoid.length ? `<div class="small fw-ladder-note" data-ladder-note="avoid">${esc(t('fwLadder.routeAvoid', { files: avoid.join(', ') }))}</div>` : '')
    + `<div class="small">${esc(t('fwLadder.routeAsk'))}</div>`
    + '<div class="fw-guide-dl">'
    + openLink(FIRMWARE_OTHER_MODELS_URL, t('fwLadder.docs'), 'btn btn-mini btn-primary') + ' '
    + openLink(ARCHIVE_COLLECTION_URL, t('fwLadder.routeArchive'), 'btn btn-mini')
    + '</div>';
}

const NO_PATH_KEYS = {
  model: 'fwLadder.noPathModel',
  'no-source': 'fwLadder.noPathSource',
  generation: 'fwLadder.noPathGeneration',
};

// noPathKey is the sentence for an "unsupported" plan's reason. An unknown
// reason reads as "no known path for this model".
export function noPathKey(reason) {
  return NO_PATH_KEYS[reason] || NO_PATH_KEYS.model;
}

// screenNoPath says honestly that no route is known for this speaker, warns
// against the one jump, and points at the guide. It never shows the
// single-step guide: from below 15 that would propose the jump that stalls.
function screenNoPath(plan) {
  return '<div class="fw-ladder-none">'
    + `<b>${esc(t('fwLadder.noPathTitle'))}</b>`
    + (plan.current ? `<div>${esc(t('fwLadder.now', { version: plan.current }))}</div>` : '')
    + boseAppHtml()
    + `<div>${esc(t(noPathKey(plan.reason)))}</div>`
    + `<div class="fw-ladder-warn">${esc(t('fwLadder.noDirect'))}</div>`
    + `<div class="small">${esc(t('fwLadder.noPathAsk'))}</div>`
    + `<div class="fw-guide-dl">${openLink(FIRMWARE_OTHER_MODELS_URL, t('fwLadder.docs'), 'btn btn-mini btn-primary')}</div>`
    + '</div>';
}

function screenBluetooth() {
  return `<b>${esc(t('fwLadder.btQuestion'))}</b>`
    + `<div class="muted small">${esc(t('fwLadder.btWhy'))}</div>`
    + '<div class="fw-guide-dl">'
    + `<button type="button" class="btn btn-mini" data-ladder="bt-yes">${esc(t('fwLadder.yes'))}</button> `
    + `<button type="button" class="btn btn-mini" data-ladder="bt-no">${esc(t('fwLadder.no'))}</button>`
    + '</div>';
}

// ladderHtml renders one screen.
//   ident: the mount's identity; plan: the backend's LadderPlan (or null);
//   st: the session state; guideMount(ident): the plain guide for screen D and
//   the unsupported case (passed in so this module does not import fwguide.js).
export function ladderHtml(ident, plan, st, guideMount) {
  const s = st || {};
  // A step goes over the network only to a speaker with an address; the
  // controller also says false when the backend has no such call.
  const net = ident && typeof ident.net === 'boolean' ? ident.net : !!(ident && ident.host);
  const view = ladderView(plan, s, net);
  const gm = typeof guideMount === 'function' ? guideMount : () => '';
  const plainIdent = { ...(ident || {}), current: (plan && plan.current) || (ident && ident.current) || '' };
  switch (view) {
    case 'loading':
      return `<div class="muted small">${esc(t('fwLadder.loading'))}</div>`;
    case 'manual':
      return screenManual(plan, s, ident);
    case 'bluetooth':
      return screenBluetooth();
    case 'unsupported':
      return screenNoPath(plan);
    case 'route':
      return screenRoute(plan);
    case 'error':
      return gm(plainIdent);
    case 'done':
      return `<div class="fw-ladder-ok">${esc(t(s.started ? 'fwLadder.doneAll' : 'fwLadder.upToDate'))}</div>`;
    case 'A':
      return screenA(plan, s, net);
    case 'D': {
      // The guide's own last way, the folded USB stick, is this ladder's
      // stick preparation for Bose's file (data-ladder="final-stick"). Bose's
      // app is not offered again once the steps are under way.
      const fin = currentStep(plan, s) || {};
      const gid = {
        ...plainIdent, moduleType: plan.moduleType || (ident && ident.moduleType) || '', inLadder: true, noApp: !!s.started,
      };
      delete gid.net;
      return justDoneHtml(s) + (plan.status === 'ladder' ? stepHeader(plan, s, fin) : `<b>${esc(t('fwLadder.finalTitle'))}</b>`)
        + gm(gid);
    }
    case 'N':
    case 'B':
    case 'C': {
      const step = currentStep(plan, s);
      if (!step) return '';
      if (view === 'N') return screenN(plan, s, step, ident);
      return view === 'B' ? screenB(plan, s, step, net) : screenC(plan, s, step, ident, net);
    }
    default:
      return '';
  }
}

// ---- mounting and wiring ----

function identKey(id) {
  return [id.model, id.moduleType, id.variant, id.current, id.host].map(v => String(v || '')).join('|');
}

// Session state per mount identity, so a redrawn screen keeps its place.
const sessions = new Map();

export function firmwareLadderMount(ident, guideMount) {
  const id = {
    model: (ident && ident.model) || '',
    moduleType: (ident && ident.moduleType) || '',
    variant: (ident && ident.variant) || '',
    current: (ident && ident.current) || '',
    context: (ident && ident.context) || '',
    host: (ident && ident.host) || '',
  };
  const sess = sessions.get(identKey(id));
  const body = ladderHtml(id, sess ? sess.plan : null, sess ? sess.st : {}, guideMount);
  return `<div class="fw-guide fw-ladder" data-fwladder="${esc(JSON.stringify(id))}">${body}</div>`;
}

// wireFirmwareLadders wires every ladder under root.
//   deps.ladder: { getLadder(host), getLadderManual(model, moduleType, version,
//     bluetooth), prepareStick(stepId, drive), prepareStickFromFile(stepId,
//     drive, path), pickFile(), cancelStick(), recheck(host), listDrives(),
//     checkStick(path), formatStick(path), onProgress(cb) -> off,
//     flashStep(host, stepId) -> Promise<{ before, after, via }> (optional:
//     without it every step goes by stick) }
//   deps.openURL(url), deps.confirm(title, html, opts)
//   hooks.guideMount(ident) -> html, hooks.wireGuides(el)
export function wireFirmwareLadders(root, deps, hooks) {
  if (!root || !root.querySelectorAll || !deps || !deps.ladder) return;
  root.querySelectorAll('.fw-ladder[data-fwladder]').forEach((el) => {
    if (el.dataset.fwLadderWired) return;
    el.dataset.fwLadderWired = '1';
    let id;
    try { id = JSON.parse(el.dataset.fwladder); } catch { return; }
    const key = identKey(id);
    let sess = sessions.get(key);
    if (!sess) {
      sess = { plan: null, st: {}, loading: false };
      sessions.set(key, sess);
    }
    const ctl = new LadderController(el, id, sess, deps, hooks || {});
    el.addEventListener('click', e => ctl.onClick(e));
    el.addEventListener('change', e => ctl.onChange(e));
    ctl.render();
    if (!sess.plan && !sess.loading) ctl.load();
  });
}

const MANUAL_BY_ID = Object.fromEntries(MANUAL_VERSIONS.map(v => [v.id, v.version]));

// NET_CLEAR resets what the network screen says about its last try.
const NET_CLEAR = { netError: '', netSame: '', netWait: false, netToStick: '' };

class LadderController {
  constructor(el, id, sess, deps, hooks) {
    this.el = el;
    this.id = id;
    this.sess = sess;
    this.deps = deps;
    this.L = deps.ladder;
    this.hooks = hooks;
    // A step goes over the network when the speaker has an address and the
    // backend has the call (FlashFirmwareStep); otherwise straight by stick.
    this.net = !!id.host && typeof this.L.flashStep === 'function';
  }

  get st() { return this.sess.st; }

  // firstScreen is where a step starts: over the network when it can,
  // otherwise on the stick.
  firstScreen() { return this.net ? 'N' : 'B'; }

  set(patch) {
    Object.assign(this.sess.st, patch);
    // Which step the stick was chosen for (resumeOnNet): a stick screen
    // records it, the network screen clears it.
    if (patch && (patch.screen === 'B' || patch.screen === 'C')) {
      const step = this.sess.plan ? currentStep(this.sess.plan, this.sess.st) : null;
      this.sess.st.viaStick = step ? step.id : (this.sess.st.stepId || '');
    } else if (patch && patch.screen === 'N') {
      this.sess.st.viaStick = '';
    }
    if (this.sess.plan) {
      for (const k of ladderKeys(this.sess.plan, this.id)) saveLadderState(k, this.sess.st);
    }
    this.render();
  }

  render() {
    if (this.el.isConnected === false) return;
    const prevView = this.view;
    this.view = ladderView(this.sess.plan, this.st, this.net);
    this.el.innerHTML = ladderHtml({ ...this.id, net: this.net }, this.sess.plan, this.st, this.hooks.guideMount);
    if (this.hooks.wireGuides && (this.view === 'D' || this.view === 'error')) {
      this.hooks.wireGuides(this.el);
    }
    if (this.view === 'B' && prevView !== 'B' && !this.st.drives && !this.st.drivesLoading) this.refreshDrives();
  }

  async load(planner) {
    this.sess.loading = true;
    let plan = null;
    try {
      if (planner) {
        plan = await planner();
      } else {
        if (this.id.host) plan = await this.L.getLadder(this.id.host);
        if ((!plan || plan.status === 'needs-version') && this.id.current) {
          const deviceId = plan && plan.deviceId;
          plan = await this.L.getLadderManual(this.id.model, this.id.moduleType, this.id.current, '');
          if (plan && deviceId) plan.deviceId = deviceId;
          if (plan) plan.versionFrom = 'mount';
        }
      }
    } catch {
      plan = { status: 'error', steps: [] };
    }
    this.sess.loading = false;
    if (!plan) plan = { status: 'error', steps: [] };
    const prevDevice = this.sess.plan && this.sess.plan.deviceId;
    if (prevDevice && !plan.deviceId) plan.deviceId = prevDevice;
    this.sess.plan = plan;
    if (!planner) {
      this.sess.st = { ...resumeOnNet(plan, resumeState(plan, loadLadderStateAny(ladderKeys(plan, this.id))), this.net) };
    } else {
      this.sess.st = { ...this.st, ...resumeState(plan, persistable(this.st)), manual: false };
    }
    // A version read off the speaker (home or setup network) is the floor for
    // any version picked by hand later (floorVersion).
    if (plan.current && (plan.versionFrom === 'lan' || plan.versionFrom === 'setup-ap')) {
      this.sess.st.seen = plan.current;
      for (const k of ladderKeys(plan, this.id)) saveLadderState(k, this.sess.st);
    }
    this.render();
  }

  field(name) {
    const f = this.el.querySelector(`[data-ladder-field="${name}"]`);
    return f ? f.value : '';
  }

  onChange(e) {
    const a = e.target && e.target.dataset && e.target.dataset.ladder;
    if (a === 'ack') this.set({ ack: !!e.target.checked });
    else if (a === 'drive') this.pickDrive(e.target.value);
  }

  onClick(e) {
    const btn = e.target.closest && e.target.closest('[data-ladder]');
    if (!btn || !this.el.contains(btn)) return;
    const a = btn.dataset.ladder;
    if (a === 'ack' || a === 'drive') return;
    e.preventDefault();
    const plan = this.sess.plan;
    const model = (plan && plan.model) || this.id.model;
    switch (a) {
      case 'start': {
        const first = currentStep(plan, this.st);
        this.set({ started: true, stepId: first ? first.id : '', screen: this.firstScreen(), result: null, recheck: null, ...NET_CLEAR });
        break;
      }
      case 'net-go': this.netGo(); break;
      case 'net-recheck': this.netRecheck(''); break;
      case 'use-stick':
        this.set({ screen: 'B', ...NET_CLEAR, result: null, recheck: null, drives: null, check: null });
        break;
      case 'net-retry':
        this.set({ screen: 'N', ...NET_CLEAR, result: null, recheck: null });
        break;
      case 'manual': this.set({ manual: true }); break;
      case 'manual-go': {
        // "Another model" sends no model: the backend then plans the
        // unsupported case (or, from 15 on, the normal guide), never the
        // detected model's ladder.
        const m = this.field('model');
        const v = floorVersion(MANUAL_BY_ID[this.field('version')] || '', this.st.seen);
        if (!v) {
          this.set({ manualError: t('fwLadder.manualPick') });
          break;
        }
        this.set({ manualError: '' });
        this.load(() => this.L.getLadderManual(m, '', v, ''));
        break;
      }
      case 'bt-yes':
      case 'bt-no':
        this.load(() => this.L.getLadderManual(model, '', (plan && plan.current) || this.id.current, a === 'bt-yes' ? 'yes' : 'no'));
        break;
      case 'refresh': this.refreshDrives(); break;
      case 'format': this.format(); break;
      case 'prepare': this.prepare(''); break;
      case 'have-file': this.haveFile(); break;
      case 'cancel': try { this.L.cancelStick(); } catch { /* nothing running */ } break;
      case 'open-url':
        if (btn.dataset.url) { try { this.deps.openURL(btn.dataset.url); } catch { /* no browser */ } }
        break;
      case 'open-source': {
        const s = currentStep(plan, this.st);
        if (s && s.url) { try { this.deps.openURL(s.url); } catch { /* no browser */ } }
        break;
      }
      case 'recheck': this.recheck(); break;
      case 'recheck-version': this.applyVersion(MANUAL_BY_ID[this.field('version')] || '', 'manual'); break;
      case 'started-yes':
      case 'started-no':
        // The answer lives with the recheck, so a new check asks again.
        if (this.st.recheck) this.set({ recheck: { ...this.st.recheck, started: a === 'started-yes' } });
        break;
      case 'retry': this.set({ screen: 'B', recheck: null, result: null, check: null, drives: null }); break;
      case 'smaller': {
        const s = currentStep(plan, this.st);
        const fb = s ? fallbacksFor(plan, s.id) : [];
        if (fb.length) {
          this.set({ fallbackFor: s.id, stepId: fb[0].id, screen: this.firstScreen(), recheck: null, result: null, check: null, drives: null, ...NET_CLEAR });
        }
        break;
      }
      case 'back-stick': this.set({ screen: 'B', recheck: null, result: null, drives: null }); break;
      case 'final-stick': {
        const steps = activeSteps(plan, this.st);
        const fin = steps.find(s => s.source === 'bose');
        this.set({ started: true, finalByStick: true, stepId: fin ? fin.id : this.st.stepId, screen: 'B', result: null, drives: null });
        break;
      }
      default: break;
    }
  }

  async refreshDrives() {
    this.st.drivesLoading = true;
    this.render();
    let drives = [];
    try { drives = (await this.L.listDrives()) || []; } catch { drives = []; }
    const keep = drives.some(d => d.path === this.st.drive) ? this.st.drive : (drives.length === 1 ? drives[0].path : '');
    Object.assign(this.st, { drives, drivesLoading: false, drive: keep, check: null });
    this.render();
    if (keep) this.pickDrive(keep);
  }

  async pickDrive(path) {
    Object.assign(this.st, { drive: path, check: null, checking: !!path, result: null });
    this.render();
    if (!path) return;
    let check = null;
    try { check = await this.L.checkStick(path); } catch { check = { ok: false, reason: 'gone' }; }
    if (this.st.drive !== path) return;
    Object.assign(this.st, { check, checking: false });
    this.render();
  }

  async format() {
    const d = (this.st.drives || []).find(x => x.path === this.st.drive);
    if (!d) return;
    if (this.deps.confirm) {
      const ok = await this.deps.confirm(t('fwLadder.w3Title'),
        `<p>${esc(t('fwLadder.w3', { label: d.label || d.path, size: formatBytes(d.totalBytes) }))}</p>`,
        { confirmLabel: t('fwLadder.format') });
      if (!ok) return;
    }
    Object.assign(this.st, { checking: true });
    this.render();
    try { await this.L.formatStick(d.path); } catch (err) {
      Object.assign(this.st, { checking: false, result: { ok: false, code: 'other', detail: String((err && err.message) || err || '') } });
      this.render();
      return;
    }
    await this.refreshDrives();
  }

  async haveFile() {
    let p = '';
    try { p = await this.L.pickFile(); } catch { p = ''; }
    if (p) this.prepare(p);
  }

  async prepare(localPath) {
    const step = currentStep(this.sess.plan, this.st);
    if (!step || !this.st.drive || this.st.busy) return;
    Object.assign(this.st, { busy: true, progress: { phase: 'start' }, result: null, justDone: '' });
    this.render();
    const off = this.L.onProgress ? this.L.onProgress((p) => {
      if (!p || p.stepId !== step.id || !this.st.busy) return;
      this.st.progress = p;
      const line = this.el.querySelector('.fw-ladder-status');
      if (line) line.textContent = ladderProgressText(p);
    }) : null;
    let res;
    try {
      res = localPath
        ? await this.L.prepareStickFromFile(step.id, this.st.drive, localPath)
        : await this.L.prepareStick(step.id, this.st.drive);
    } catch (err) {
      res = { ok: false, code: 'other', detail: String((err && err.message) || err || '') };
    } finally {
      if (typeof off === 'function') off();
    }
    this.st.busy = false;
    if (res && res.ok) {
      this.set({ screen: 'C', result: res, recheck: null, ejectedByHand: !res.ejected, stickDrive: this.st.drive, drives: null, check: null });
    } else {
      this.set({ result: res || { ok: false, code: 'other' } });
    }
  }

  async recheck() {
    Object.assign(this.st, { rechecking: true, recheck: null });
    this.render();
    let r = null;
    try { r = await this.L.recheck(this.id.host || ''); } catch { r = null; }
    this.st.rechecking = false;
    if (!r || !r.found || !r.version) {
      this.set({ recheck: { state: 'unknown' } });
      return;
    }
    this.st.seen = r.version;
    this.applyVersion(r.version, 'recheck');
  }

  // applyVersion moves the ladder on when the speaker reached the step, and
  // asks whether the USB update started when it did not (stalledHelp).
  async applyVersion(version, from) {
    const plan = this.sess.plan;
    const step = currentStep(plan, this.st);
    if (from === 'manual') version = floorVersion(version, this.st.seen);
    if (!step || !version) return;
    const model = plan.model || this.id.model;
    const moduleType = plan.moduleType || this.id.moduleType;
    if (!versionReached(version, step.version)) {
      // The plan may come from a version the user picked ("7 to 13"). Its
      // smaller steps would then start below where the speaker really is, so
      // the plan is built again from the version the speaker reports before
      // any smaller steps are offered.
      if (!sameVersion(version, plan.current)) {
        await this.load(() => this.L.getLadderManual(model, moduleType, version, ''));
        const now = currentStep(this.sess.plan, this.st);
        if (!now || now.id !== step.id) {
          // The new plan has no such step: go on with its own next one.
          this.set({ stepId: now ? now.id : '', screen: this.firstScreen(), recheck: null, result: null, drives: null, check: null, ...NET_CLEAR });
          return;
        }
      }
      if (from === 'net') {
        // Over the network the speaker may still be installing: the network
        // screen says so and offers a check again and the stick.
        this.set({ ...NET_CLEAR, netSame: version });
        return;
      }
      this.set({ recheck: { state: 'same', version, from } });
      return;
    }
    await this.load(() => this.L.getLadderManual(model, moduleType, version, ''));
    const next = currentStep(this.sess.plan, { ...this.st, stepId: '' });
    this.set({
      stepId: next ? next.id : '', screen: this.firstScreen(), recheck: null, result: null, justDone: version,
      justDoneNet: from === 'net', drives: null, check: null, ...NET_CLEAR,
    });
  }

  // netGo sends the step on screen over the network (FlashFirmwareStep):
  // download and check, upload to the speaker's update page, wait for the
  // restart, read the version. When the page does not answer or does not take
  // the file, the step goes on by USB stick (netFallsBackToStick).
  async netGo() {
    const plan = this.sess.plan;
    const step = currentStep(plan, this.st);
    if (!step || this.st.netBusy || !this.net) return;
    const model = (plan && plan.model) || this.id.model;
    if (this.deps.confirm) {
      const mins = netStepMinutes(step);
      const body = `<p>${esc(t(step.networkVerified ? 'fwLadder.netConfirmBodyTested' : 'fwLadder.netConfirmBody', { version: step.version }))}</p>`
        + `<p>${esc(t('fwLadder.netStepTime', { min: mins.min, max: mins.max, size: formatBytes(step.innerSize || NET_STEP_DEFAULT_BYTES) }))}</p>`
        + (isBatteryModel(model) ? `<p><b>${esc(t('fwGuide.autoConfirmBattery'))}</b></p>` : '');
      let ok = false;
      try {
        ok = await this.deps.confirm(t('fwGuide.autoConfirmTitle'), body,
          { calm: true, confirmLabel: t('fwLadder.netGo'), confirmClass: 'btn btn-primary' });
      } catch { ok = false; }
      if (!ok) return;
    }
    Object.assign(this.st, {
      netBusy: true, progress: { phase: 'start' }, ...NET_CLEAR, justDone: '', netStartedAt: Date.now(), uploadStartedAt: 0,
    });
    this.render();
    const off = this.L.onProgress ? this.L.onProgress((p) => {
      if (!p || p.stepId !== step.id || !this.st.netBusy || p.phase === 'done') return;
      if (p.phase === 'upload' && !this.st.uploadStartedAt) this.st.uploadStartedAt = Date.now();
      this.st.progress = p;
      this.paintNetStatus();
    }) : null;
    // The time since the start goes on while nothing reports: the download
    // from the archive, and the minute or so the speaker spends restarting.
    const tick = setInterval(() => this.paintNetStatus(), 1000);
    let res = null;
    let err = null;
    try {
      res = await this.L.flashStep(this.id.host, step.id);
    } catch (e) {
      err = e || 'error';
    } finally {
      if (typeof off === 'function') off();
      clearInterval(tick);
    }
    this.st.netBusy = false;
    if (err) {
      const busy = busyRefusalText(err, model || this.id.host);
      if (!busy && netFallsBackToStick(err)) {
        this.set({ screen: 'B', ...NET_CLEAR, netToStick: fwErrorText(err), result: null, recheck: null, drives: null, check: null });
        return;
      }
      const code = fwErrorCode(err);
      this.set({
        ...NET_CLEAR,
        netError: busy || t('fwLadder.netFailed', { error: fwErrorText(err) }),
        netWait: code === 'noRestart' || code === 'notBack',
      });
      return;
    }
    await this.netRecheck((res && res.after) || '');
  }

  // paintNetStatus updates the running step's two lines in place: what it
  // does (with the bytes sent and the minutes left during the upload) and the
  // time since the start. In place, so the confirm button or a link under the
  // pointer is not redrawn every second.
  paintNetStatus() {
    if (!this.st.netBusy || this.el.isConnected === false) return;
    const line = this.el.querySelector('.fw-ladder-status');
    if (line) line.textContent = ladderProgressText(this.st.progress, uploadOpts(this.st));
    const el = this.el.querySelector('.fw-ladder-elapsed');
    if (el) el.textContent = elapsedText(this.st);
  }

  // netRecheck reads the version after a network step, the same way as the
  // stick's "Done, check again" (RecheckFirmware), with the version the update
  // itself read back as the fallback.
  async netRecheck(after) {
    Object.assign(this.st, { netBusy: true, progress: { phase: 'checking' } });
    this.render();
    let version = '';
    try {
      const r = await this.L.recheck(this.id.host || '');
      if (r && r.found && r.version) version = r.version;
    } catch { /* falls back to what the update read */ }
    this.st.netBusy = false;
    if (!version) version = after || '';
    if (!version) {
      this.set({ ...NET_CLEAR, netError: t('fwLadder.netFailed', { error: t('fwGuide.err.notBack') }), netWait: true });
      return;
    }
    this.st.seen = version;
    await this.applyVersion(version, 'net');
  }
}
