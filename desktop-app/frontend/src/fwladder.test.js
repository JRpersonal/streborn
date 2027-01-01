// The firmware ladder's screens, checked without a DOM.
//
// Background: a SoundTouch 20 Series I on 5.x went 5.x -> 06.02.01 -> 07.00.37
// by USB stick, while 06.02.01 -> 27.0.6 in one jump stalled on an empty bar.
// The ladder walks such a speaker through the in-between updates.
import { describe, it, expect, beforeAll, afterEach } from 'vitest';
import { setLocale } from './i18n/index.js';
import {
  activeSteps,
  currentStep,
  floorVersion,
  fallbacksFor,
  firmwareLadderMount,
  formatBytes,
  hasNoDisplay,
  isMicroUsbOnly,
  modelKey,
  noStickStart,
  notStartedResetKey,
  ladderApplies,
  ladderClickCount,
  ladderErrorText,
  ladderHtml,
  ladderKey,
  ladderKeys,
  ladderMinutes,
  ladderProgressText,
  ladderView,
  loadLadderState,
  loadLadderStateAny,
  noLadderYet,
  noPathKey,
  notStartedStartKey,
  persistable,
  portSetupB,
  powerOffKey,
  resumeOnNet,
  resumeState,
  saveLadderState,
  stepsNeeded,
  stickVerdict,
  usbUpdateKey,
  wireFirmwareLadders,
  usbUpdateUnconfirmed,
  versionReached,
  ARCHIVE_COLLECTION_URL,
  FIRMWARE_OTHER_MODELS_URL,
  FIRMWARE_ROUTE_B_URL,
  MANUAL_VERSIONS,
} from './fwladder.js';
import { firmwareGuideMount, plainGuideMount } from './fwguide.js';
import en from './i18n/bundles/en.json';

setLocale('en');
beforeAll(() => { setLocale('en'); });

const esc = (s) => String(s).replace(/&/g, '&amp;').replace(/"/g, '&quot;').replace(/'/g, '&#39;');

const archive = (v, live = false) => ({ id: `st-scm-${v}`, version: v, source: 'archive', url: `https://archive.org/download/bose-soundtouch-software-and-firmware/x/${v}.zip`, innerSize: 93_000_000, liveVerified: live });
const bose = { id: 'st-scm-27.0.6', version: '27.0.6', source: 'bose', url: 'https://downloads.bose.com/x.stu', innerSize: 105_879_988, liveVerified: false, networkOk: true };
const s0602 = archive('06.02.01', true);
const s0700 = archive('07.00.37', true);
const s1400 = archive('14.00.33');
const s1500 = archive('15.00.20');
const fb09 = { ...archive('09.00.41'), fallback: true };
const fb12 = { ...archive('12.00.09'), fallback: true };

const plan5x = {
  status: 'ladder', model: 'SoundTouch 20', moduleType: 'scm', current: '5.2.0', deviceId: 'device-id-here',
  versionFrom: 'lan', steps: [s0602, s0700, s1400, s1500, bose], fallbacks: {},
};
const plan7x = {
  status: 'ladder', model: 'SoundTouch 20', moduleType: 'scm', current: '7.0.37', deviceId: 'device-id-here',
  steps: [s1400, s1500, bose], fallbacks: { 'st-scm-14.00.33': [fb09, fb12, s1400] },
};
const plan1433 = { status: 'ladder', model: 'SoundTouch 30', moduleType: 'scm', current: '14.0.33', steps: [s1500, bose], fallbacks: {} };
const ident = { model: 'SoundTouch 20', moduleType: '', variant: '', current: '5.2.0.11111.222', host: '192.0.2.10' };

function memStore() {
  const m = new Map();
  return { getItem: k => (m.has(k) ? m.get(k) : null), setItem: (k, v) => m.set(k, String(v)), m };
}

describe('when the ladder replaces the single-step guide', () => {
  it('takes over for a phase-1 model below 15.x', () => {
    expect(ladderApplies(ident)).toBe(true);
    expect(ladderApplies({ ...ident, model: 'SoundTouch Portable', current: '14.0.15' })).toBe(true);
    expect(ladderApplies({ ...ident, current: '15.0.20' })).toBe(false);
    expect(ladderApplies({ ...ident, current: '27.0.3' })).toBe(false);
    expect(ladderApplies({ ...ident, current: '' })).toBe(false);
  });
  it('hands sm2 and other models below 15 to the ladder too, never to the one-jump guide', () => {
    expect(ladderApplies({ ...ident, model: 'SoundTouch SA-4', moduleType: 'sm2', current: '14.0.15' })).toBe(false);
    expect(ladderApplies({ ...ident, model: 'Wave SoundTouch', current: '2.1.51' })).toBe(false);
    expect(noLadderYet({ ...ident, model: 'Wave SoundTouch', current: '2.1.51' })).toBe(true);
    expect(noLadderYet({ ...ident, model: 'SoundTouch 10', current: '27.0.3' })).toBe(false);
    expect(stepsNeeded({ model: 'Wave SoundTouch', current: '2.1.51' })).toBe(true);
    expect(stepsNeeded({ model: 'Wave SoundTouch', current: '15.0.20' })).toBe(false);
    expect(stepsNeeded({ model: 'Wave SoundTouch', current: '' })).toBe(false);
    const html = firmwareGuideMount({ model: 'Wave SoundTouch', current: '2.1.51' });
    expect(html).toContain('data-fwladder=');
    expect(html).not.toContain('data-fwguide=');
  });
  it('mounts the ladder for a 5.x ST20 and the plain guide for 27.0.3', () => {
    expect(firmwareGuideMount(ident)).toContain('data-fwladder=');
    expect(firmwareGuideMount({ ...ident, current: '27.0.3' })).toContain('data-fwguide=');
    expect(firmwareGuideMount({ ...ident, current: '27.0.3' })).not.toContain(esc(en['fwGuide.tooOld']));
    expect(firmwareLadderMount(ident, plainGuideMount)).toContain(esc(en['fwLadder.loading']));
  });
});

describe('screen transitions', () => {
  it('walks A, B, C and on to D for the final Bose file', () => {
    expect(ladderView(null, {})).toBe('loading');
    expect(ladderView(plan5x, {})).toBe('A');
    expect(ladderView(plan5x, { started: true })).toBe('B');
    expect(ladderView(plan5x, { started: true, screen: 'C' })).toBe('C');
    expect(ladderView(plan5x, { started: true, stepId: bose.id })).toBe('D');
    expect(ladderView({ status: 'final', steps: [bose] }, {})).toBe('D');
    expect(ladderView({ status: 'final', steps: [bose] }, { finalByStick: true })).toBe('B');
    expect(ladderView({ status: 'final', steps: [bose] }, { finalByStick: true, screen: 'C' })).toBe('C');
  });
  it('asks for the version, the Bluetooth button, or says unsupported', () => {
    expect(ladderView({ status: 'needs-version', steps: [] }, {})).toBe('manual');
    expect(ladderView(plan5x, { manual: true })).toBe('manual');
    expect(ladderView({ status: 'needs-bluetooth', steps: [] }, {})).toBe('bluetooth');
    expect(ladderView({ status: 'unsupported', steps: [], reason: 'model' }, {})).toBe('unsupported');
    expect(ladderView({ status: 'route', steps: [] }, {})).toBe('route');
    expect(ladderView({ status: 'route', steps: [] }, { started: true })).toBe('route');
    expect(ladderView({ status: 'uptodate', steps: [] }, {})).toBe('done');
    expect(ladderView({ status: 'error', steps: [] }, {})).toBe('error');
  });
  it('renders the Bluetooth question with both answers', () => {
    const html = ladderHtml(ident, { status: 'needs-bluetooth', steps: [] }, {});
    expect(html).toContain(esc(en['fwLadder.btQuestion']));
    expect(html).toContain('data-ladder="bt-yes"');
    expect(html).toContain('data-ladder="bt-no"');
  });
  it('the manual picker offers every version range and the 5 + Volume minus hint', () => {
    const html = ladderHtml(ident, { status: 'needs-version', steps: [] }, {});
    expect(html).toContain(esc(en['fwLadder.manualHow']));
    for (const v of MANUAL_VERSIONS) expect(html).toContain(`value="${v.id}"`);
    expect(html).toContain('data-ladder="manual-go"');
  });
});

describe('screen A', () => {
  it('lists every step with its source and tested badge, and blocks Start until the box is ticked', () => {
    const html = ladderHtml(ident, plan5x, {});
    expect(html).toContain(esc(en['fwLadder.title'].replace('{{n}}', '5')));
    for (const s of plan5x.steps.slice(0, 4)) expect(html).toContain(s.version);
    expect(html).toContain(esc(en['fwLadder.stepBose'].replace('{{version}}', '27.0.6')));
    expect(html).toContain(esc(en['fwLadder.badgeArchive']));
    expect(html).toContain(esc(en['fwLadder.untested']));
    expect(html).toContain(esc(en['fwLadder.w1'].replace('{{n}}', '5')));
    expect(html).toMatch(/data-ladder="start" disabled/);
    expect(ladderHtml(ident, plan5x, { ack: true })).not.toMatch(/data-ladder="start" disabled/);
  });
  it('estimates 10 to 20 minutes per step', () => {
    expect(ladderMinutes(plan5x)).toEqual({ min: 50, max: 100 });
  });
});

describe('click count, as in the design', () => {
  it('16 for 5.x, 10 for 7.x to 14.0.15, 7 for 14.0.33', () => {
    expect(ladderClickCount(plan5x)).toBe(16);
    expect(ladderClickCount(plan7x)).toBe(10);
    expect(ladderClickCount(plan1433)).toBe(7);
  });
});

describe('screen B: the stick', () => {
  const ok = { ok: true, isFat32: true, freeBytes: 2e9, totalBytes: 8e9 };
  it('accepts a roomy FAT32 stick and warns, without blocking, over 32 GB', () => {
    expect(stickVerdict(ok, 93e6)).toEqual({ ok: true, problem: '', warnLarge: false, warnOther: false });
    expect(stickVerdict({ ...ok, tooLarge: true }, 93e6)).toEqual({ ok: true, problem: '', warnLarge: true, warnOther: false });
  });
  it('hints, without blocking, at other files on the stick', () => {
    expect(stickVerdict({ ...ok, otherFiles: true }, 93e6)).toEqual({ ok: true, problem: '', warnLarge: false, warnOther: true });
    const base = { started: true, drives: [{ path: 'E:\\', label: 'STICK', totalBytes: 8e9, filesystem: 'FAT32' }], drive: 'E:\\' };
    const busy = ladderHtml(ident, plan5x, { ...base, check: { ...ok, otherFiles: true } });
    expect(busy).toContain(esc(en['fwLadder.otherFiles']));
    expect(busy).not.toMatch(/data-ladder="prepare" disabled/);
    const empty = ladderHtml(ident, plan5x, { ...base, check: ok });
    expect(empty).not.toContain(esc(en['fwLadder.otherFiles']));
  });
  it('asks for a stick that holds nothing else, never that other files stay', () => {
    const html = ladderHtml(ident, plan5x, { started: true });
    expect(html).toContain(esc(en['fwLadder.prepIntro']));
    expect(en['fwLadder.prepIntro']).not.toMatch(/stay/i);
    expect(en['fwLadder.prepIntroBose']).not.toMatch(/stay/i);
  });
  it('blocks a 64 KB cluster, a full stick, and passes on CheckStick reasons', () => {
    expect(stickVerdict({ ...ok, clusterTooBig: true }, 93e6).problem).toBe('cluster-too-big');
    expect(stickVerdict({ ...ok, freeBytes: 95e6 }, 93e6).problem).toBe('no-space');
    // An Update.stu already on the stick is replaced, so its space counts, as
    // in the backend's FirmwareStickProblem.
    expect(stickVerdict({ ...ok, freeBytes: 95e6, existingFirmwareBytes: 93e6 }, 93e6).ok).toBe(true);
    // STR's own install files come off the stick before the write, too.
    expect(stickVerdict({ ...ok, freeBytes: 75e6, strPayloadBytes: 35e6 }, 93e6).ok).toBe(true);
    expect(stickVerdict({ ok: false, reason: 'not-fat32' }, 93e6).problem).toBe('not-fat32');
    expect(stickVerdict(null, 1).problem).toBe('not-writable');
  });
  it('offers Format only where formatting helps, and Prepare only for a good stick', () => {
    const base = { started: true, drives: [{ path: 'E:\\', label: 'STICK', totalBytes: 8e9, filesystem: 'exFAT' }], drive: 'E:\\' };
    const notFat = ladderHtml(ident, plan5x, { ...base, check: { ok: false, reason: 'not-fat32' } });
    expect(notFat).toContain('data-ladder="format"');
    expect(notFat).toMatch(/data-ladder="prepare" disabled/);
    const good = ladderHtml(ident, plan5x, { ...base, check: ok });
    expect(good).not.toContain('data-ladder="format"');
    expect(good).not.toMatch(/data-ladder="prepare" disabled/);
    expect(good).toContain(esc(en['fwLadder.stickOk']));
    expect(good).toContain('data-ladder="have-file"');
    expect(good).toContain('data-ladder="open-source"');
  });
  it('the Bose step on a stick has no archive link', () => {
    const html = ladderHtml(ident, { status: 'final', steps: [bose] }, { finalByStick: true });
    expect(html).not.toContain('data-ladder="open-source"');
    expect(html).toContain(esc(en['fwLadder.prepIntroBose']));
  });
  it('says what went wrong', () => {
    expect(ladderErrorText({ code: 'fingerprint' })).toBe(en['fwLadder.w7']);
    expect(ladderErrorText({ code: 'stick', detail: 'no-space' })).toBe(en['fwLadder.stick.no-space']);
    expect(ladderErrorText({ code: 'stick', detail: 'weird' })).toBe(en['fwLadder.stick.not-writable']);
    expect(ladderErrorText({ code: 'cancelled' })).toBe(en['fwLadder.errCancelled']);
    expect(ladderErrorText({ code: 'x', detail: 'boom' })).toContain('boom');
  });
  it('shows progress per phase', () => {
    expect(ladderProgressText({ phase: 'download', pct: 42 })).toBe('Downloading: 42 %');
    expect(ladderProgressText({ phase: 'download', pct: -1 })).toBe('Downloading:');
    expect(ladderProgressText({ phase: 'write', pct: 7 })).toBe('Copying to the stick: 7 %');
    expect(ladderProgressText({ phase: 'eject' })).toBe(en['fwLadder.pEject']);
    expect(ladderProgressText({})).toBe(en['fwLadder.pStart']);
  });
  it('formats sizes', () => {
    expect(formatBytes(7.5e9)).toBe('7.5 GB');
    expect(formatBytes(512e6)).toBe('512 MB');
  });
});

describe('screen C: on the speaker', () => {
  it('uses 4 + Volume minus for the SoundTouch family and keeps W2, W4, W5 visible', () => {
    expect(usbUpdateKey('SoundTouch 20')).toBe('fwLadder.c3FourVol');
    expect(usbUpdateKey('Wave SoundTouch')).toBe('fwLadder.c3Generic');
    const html = ladderHtml(ident, plan5x, { started: true, screen: 'C' });
    expect(html).toContain(esc(en['fwLadder.c3FourVol']));
    expect(html).toContain(esc(en['fwLadder.w2']));
    expect(html).toContain(esc(en['fwLadder.w4']));
    expect(html).toContain(esc(en['fwLadder.w5']));
    expect(html).not.toContain(esc(en['fwLadder.w2Battery']));
    expect(html).toContain('data-ladder="recheck"');
  });
  it('adds the battery warning on the Portable', () => {
    const html = ladderHtml(ident, { ...plan1433, model: 'SoundTouch Portable' }, { started: true, screen: 'C' });
    expect(html).toContain(esc(en['fwLadder.w2Battery']));
  });
  it('never tells a Portable to unplug: power button, adapter stays in, combination marked unconfirmed', () => {
    expect(powerOffKey('SoundTouch Portable')).toBe('fwLadder.c1Battery');
    expect(usbUpdateKey('SoundTouch Portable')).toBe('fwLadder.c3Battery');
    expect(usbUpdateUnconfirmed('SoundTouch Portable')).toBe(true);
    const html = ladderHtml(ident, { ...plan1433, model: 'SoundTouch Portable' }, { started: true, screen: 'C' });
    expect(html).toContain(esc(en['fwLadder.c1Battery']));
    expect(html).toContain(esc(en['fwLadder.c3Battery']));
    expect(html).toContain(esc(en['fwLadder.c3Unconfirmed']));
    expect(html).not.toContain(esc(en['fwLadder.c1']));
    expect(html).not.toContain(esc(en['fwLadder.c3FourVol']));
    const st20 = ladderHtml(ident, plan5x, { started: true, screen: 'C' });
    expect(st20).toContain(esc(en['fwLadder.c1']));
    expect(st20).not.toContain(esc(en['fwLadder.c3Unconfirmed']));
    expect(powerOffKey('SoundTouch 30')).toBe('fwLadder.c1');
  });
  it('after an unchanged version asks whether the update started before it offers anything', () => {
    const st = { started: true, screen: 'C', recheck: { state: 'same', version: '7.0.37' } };
    const html = ladderHtml(ident, plan7x, st);
    expect(html).toContain(esc(en['fwLadder.stalled'].replace('{{version}}', '7.0.37')));
    expect(html).toContain(esc(en['fwLadder.startedQ']));
    expect(html).toContain('data-ladder="started-yes"');
    expect(html).toContain('data-ladder="started-no"');
    expect(html).not.toContain('data-ladder="smaller"');
    expect(html).not.toContain('data-ladder="retry"');
    expect(html).not.toContain(esc(en['fwLadder.w6']));
  });
  it('the update ran: shows W6 and offers the smaller steps once', () => {
    const st = { started: true, screen: 'C', recheck: { state: 'same', version: '7.0.37', started: true } };
    const html = ladderHtml(ident, plan7x, st);
    expect(html).not.toContain('data-ladder="started-yes"');
    expect(html).toContain(esc(en['fwLadder.w6']));
    expect(html).toContain('data-ladder="retry"');
    expect(html).toContain('data-ladder="smaller"');
    expect(ladderHtml(ident, plan5x, st)).not.toContain('data-ladder="smaller"');
    expect(ladderHtml(ident, plan7x, { ...st, fallbackFor: 'st-scm-14.00.33', stepId: fb09.id })).not.toContain('data-ladder="smaller"');
  });
  it('the update ran on 9.0.41 below 14.00.33: the smaller step left is offered', () => {
    // The field case: an ST20 scm on 9.0.41. Only 12.00.09 is left below
    // 14.00.33, and only after the user says the update really ran.
    const on9 = { ...plan7x, current: '9.0.41' };
    const st = { started: true, screen: 'C', recheck: { state: 'same', version: '9.0.41', started: true } };
    const html = ladderHtml(ident, on9, st);
    expect(html).toContain('data-ladder="smaller"');
    expect(html).toContain('data-ladder="retry"');
  });
  it('the update never started: the start checklist and Retry, never smaller steps', () => {
    const on9 = { ...plan7x, current: '9.0.41' };
    const st = { started: true, screen: 'C', recheck: { state: 'same', version: '9.0.41', started: false } };
    const html = ladderHtml(ident, on9, st);
    expect(html).toContain('data-ladder-note="not-started"');
    expect(html).toContain(esc(en['fwLadder.notStarted']));
    expect(html).toContain(esc(en['fwLadder.nsKeys']));
    expect(html).toContain(esc(en['fwLadder.nsPort']));
    expect(html).toContain(esc(en['fwLadder.nsStick']));
    expect(html).toContain(esc(en['fwLadder.nsReset']));
    expect(html).toContain('data-ladder="retry"');
    expect(html).not.toContain('data-ladder="smaller"');
    expect(html).not.toContain(esc(en['fwLadder.w6']));
    expect(html).not.toContain('data-ladder="started-yes"');
  });
  it('the start checklist uses the power button on the Portable', () => {
    expect(notStartedStartKey('SoundTouch Portable')).toBe('fwLadder.nsKeysBattery');
    expect(notStartedStartKey('SoundTouch 20')).toBe('fwLadder.nsKeys');
    const st = { started: true, screen: 'C', recheck: { state: 'same', version: '14.0.33', started: false } };
    const html = ladderHtml(ident, { ...plan1433, model: 'SoundTouch Portable' }, st);
    expect(html).toContain(esc(en['fwLadder.nsKeysBattery']));
    expect(html).not.toContain(esc(en['fwLadder.nsKeys']));
  });
  it('the port hint names the USB-A socket (SETUP B) for an ST20/30 of the older hardware only', () => {
    expect(portSetupB('SoundTouch 20', 'scm')).toBe(true);
    expect(portSetupB('SoundTouch 30', 'SCM')).toBe(true);
    expect(portSetupB('SoundTouch 20', 'sm2')).toBe(false);
    expect(portSetupB('SoundTouch 20', '')).toBe(false);
    expect(portSetupB('SoundTouch Portable', 'scm')).toBe(false);
    const scm = ladderHtml(ident, plan7x, { started: true, screen: 'C' });
    expect(scm).toContain(esc(en['fwLadder.w4']));
    expect(scm).toContain(esc(en['fwLadder.w4Scm']));
    // Bose's instructions use SETUP B, the USB-A socket; no OTG detour.
    expect(en['fwLadder.w4Scm']).toMatch(/SETUP B/);
    expect(en['fwLadder.w4Scm']).toMatch(/USB-A/);
    expect(en['fwLadder.w4Scm']).not.toMatch(/OTG/);
    const sm2 = ladderHtml(ident, { ...plan7x, moduleType: 'sm2' }, { started: true, screen: 'C' });
    expect(sm2).toContain(esc(en['fwLadder.w4']));
    expect(sm2).not.toContain(esc(en['fwLadder.w4Scm']));
    const portable = ladderHtml(ident, { ...plan1433, model: 'SoundTouch Portable' }, { started: true, screen: 'C' });
    expect(portable).not.toContain(esc(en['fwLadder.w4Scm']));
  });
  it('the answer is never saved: after a restart the question comes back', () => {
    const back = persistable({ started: true, screen: 'C', recheck: { state: 'same', version: '7.0.37', started: false } });
    expect(back).not.toHaveProperty('recheck');
  });
  it('asks for the version when the speaker cannot be reached', () => {
    const html = ladderHtml(ident, plan5x, { started: true, screen: 'C', recheck: { state: 'unknown' } });
    expect(html).toContain(esc(en['fwLadder.notFoundAfter']));
    expect(html).toContain('data-ladder="recheck-version"');
  });
  it('a step counts as done only when the version reached its target', () => {
    expect(versionReached('6.2.1.4567', '06.02.01')).toBe(true);
    expect(versionReached('7.0.37', '07.00.37')).toBe(true);
    expect(versionReached('6.2.1', '07.00.37')).toBe(false);
    expect(versionReached('27.0.6', '15.00.20')).toBe(true);
    expect(versionReached('', '06.02.01')).toBe(false);
  });
});

describe('the fallback sub-ladder', () => {
  it('runs the smaller steps, then the rest of the plan', () => {
    const st = { fallbackFor: 'st-scm-14.00.33' };
    expect(activeSteps(plan7x, st).map(s => s.version)).toEqual(['09.00.41', '12.00.09', '14.00.33', '15.00.20', '27.0.6']);
    expect(activeSteps(plan7x, {}).map(s => s.version)).toEqual(['14.00.33', '15.00.20', '27.0.6']);
    expect(currentStep(plan7x, st).version).toBe('09.00.41');
  });
  it('never offers a smaller step at or below the version the speaker is on', () => {
    // A plan built for "7 to 13" while the speaker is really on 12.x.
    const on12 = { ...plan7x, current: '12.0.9' };
    expect(fallbacksFor(on12, s1400.id)).toEqual([]);
    expect(activeSteps(on12, { fallbackFor: s1400.id }).map(s => s.version)).toEqual(['14.00.33', '15.00.20', '27.0.6']);
    const on10 = { ...plan7x, current: '10.0.0' };
    expect(fallbacksFor(on10, s1400.id).map(s => s.version)).toEqual(['12.00.09', '14.00.33']);
    const st = { started: true, screen: 'C', recheck: { state: 'same', version: '12.0.9', started: true } };
    expect(ladderHtml(ident, on12, st)).toContain('data-ladder="retry"');
    expect(ladderHtml(ident, on12, st)).not.toContain('data-ladder="smaller"');
  });
});

// docs/FIRMWARE-UPDATE.md, section 7, "Other models: no checked ladder yet":
// the route as the backend plans it (bosefw/ladder_routes.go), listed, never
// prepared, never the one jump.
describe('the documented route of a model outside the checked ladder', () => {
  const route = (v, src = 'archive') => ({ id: `wave-scm-${v}`, version: v, family: 'wave-scm', source: src, url: '', innerSize: 0, liveVerified: false });
  const wave = {
    status: 'route', family: 'wave-scm', model: 'Wave SoundTouch', moduleType: 'scm', current: '2.1.51', versionFrom: 'lan',
    folder: 'Airplay-1_Wave_SoundTouch', avoid: ['16.00.09', '18.x'], fallbacks: {},
    steps: [route('06.02.01'), route('07.00.37'), route('14.00.33'), route('15.00.20'), route('27.0.6', 'bose')],
  };

  it('lists every step, marked untested, with the folder, the files to avoid and the guide', () => {
    const html = ladderHtml(ident, wave, {}, plainGuideMount);
    expect(html).toContain(esc(en['fwLadder.routeTitle'].replace('{{n}}', '5')));
    for (const v of ['06.02.01', '07.00.37', '14.00.33', '15.00.20', '27.0.6']) expect(html).toContain(v);
    expect(html.match(/fw-ladder-untested/g)).toHaveLength(5);
    expect(html).toContain(esc(en['fwLadder.routeWhy']));
    expect(html).toContain('Airplay-1_Wave_SoundTouch');
    expect(html).toContain('16.00.09, 18.x');
    expect(html).toContain(`data-url="${FIRMWARE_OTHER_MODELS_URL}"`);
    expect(html).toContain(`data-url="${ARCHIVE_COLLECTION_URL}"`);
  });

  it('never offers a stick, a download, the one jump or the plain guide', () => {
    const html = ladderHtml(ident, wave, { started: true, stepId: 'wave-scm-06.02.01' }, plainGuideMount);
    for (const bad of ['data-ladder="prepare"', 'data-ladder="start"', 'data-ladder="drive"', 'data-fwguide=', 'data-fwflash', 'downloads.bose.com']) {
      expect(html, bad).not.toContain(bad);
    }
  });

  it('leaves out the folder and avoid lines where the guide names none', () => {
    const html = ladderHtml(ident, { ...wave, folder: '', avoid: [] }, {}, plainGuideMount);
    expect(html).not.toContain('data-ladder-note="folder"');
    expect(html).not.toContain('data-ladder-note="avoid"');
  });
});

describe('no known path', () => {
  it('says so per reason, warns against the one jump and links the guide, without the plain guide', () => {
    expect(noPathKey('model')).toBe('fwLadder.noPathModel');
    expect(noPathKey('no-source')).toBe('fwLadder.noPathSource');
    expect(noPathKey('generation')).toBe('fwLadder.noPathGeneration');
    expect(noPathKey('sm2')).toBe('fwLadder.noPathModel');
    for (const reason of ['model', 'no-source', 'generation']) {
      const html = ladderHtml(ident, { status: 'unsupported', reason, current: '10.0.11', steps: [] }, {}, plainGuideMount);
      expect(html).toContain(esc(en[noPathKey(reason)]));
      expect(html).toContain(esc(en['fwLadder.noDirect']));
      expect(html).toContain(`data-url="${FIRMWARE_OTHER_MODELS_URL}"`);
      expect(html).not.toContain('data-fwguide=');
      expect(html).not.toContain('downloads.bose.com');
    }
  });
});

describe('screen D', () => {
  it('hands the last step to the normal guide with the one-click update, plus the stick route', () => {
    const html = ladderHtml(ident, { status: 'final', model: 'SoundTouch 20', moduleType: 'scm', current: '15.0.20', steps: [bose] }, { started: true }, plainGuideMount);
    expect(html).toContain('data-fwguide=');
    expect(html).toContain('&quot;moduleType&quot;:&quot;scm&quot;');
    expect(html).toContain('data-ladder="final-stick"');
  });
});

describe('resume per speaker', () => {
  it('keys on the speaker ID first', () => {
    expect(ladderKey(plan5x, ident)).toBe('device-id-here');
    expect(ladderKey({}, ident)).toBe('192.0.2.10');
    expect(ladderKey(null, { model: 'SoundTouch 20' })).toBe('SoundTouch 20');
  });
  it('saves under the ID and the address, so a restart without the ID still resumes', () => {
    expect(ladderKeys(plan5x, ident)).toEqual(['device-id-here', '192.0.2.10']);
    expect(ladderKeys({}, ident)).toEqual(['192.0.2.10']);
    const store = memStore();
    for (const k of ladderKeys(plan5x, ident)) saveLadderState(k, { started: true, stepId: s0700.id, screen: 'C' }, store);
    // Next start: the speaker cannot be read, so the plan has no ID.
    const back = loadLadderStateAny(ladderKeys({ status: 'needs-version' }, ident), store);
    expect(back && back.stepId).toBe(s0700.id);
    expect(loadLadderStateAny(ladderKeys(plan5x, ident), store).stepId).toBe(s0700.id);
  });
  it('saves only what matters and survives a restart', () => {
    const store = memStore();
    saveLadderState('dev1', { started: true, ack: true, stepId: s0700.id, screen: 'C', busy: true, drives: [1] }, store);
    const back = loadLadderState('dev1', store);
    expect(back).toEqual({ started: true, ack: true, stepId: s0700.id, screen: 'C', fallbackFor: '', finalByStick: false, seen: '', stickDrive: '', viaStick: '' });
    expect(persistable({ screen: 'X' }).screen).toBe('B');
    const st = resumeState(plan5x, back);
    expect(ladderView(plan5x, st)).toBe('C');
    expect(currentStep(plan5x, st).id).toBe(s0700.id);
  });
  it('a saved step the speaker has passed falls back to the first one left', () => {
    const st = resumeState(plan1433, { started: true, stepId: s0700.id, screen: 'C' });
    expect(st.stepId).toBe('');
    expect(currentStep(plan1433, st).id).toBe(s1500.id);
    expect(ladderView(plan1433, st)).toBe('B');
  });
  it('storage that throws never breaks the guide', () => {
    const bad = { getItem: () => { throw new Error('blocked'); }, setItem: () => { throw new Error('blocked'); } };
    expect(loadLadderState('x', bad)).toBe(null);
    expect(() => saveLadderState('x', {}, bad)).not.toThrow();
  });
});

describe('every bundle has every ladder string', () => {
  it('EN and DE are complete, and the start question is in every bundle', async () => {
    const de = (await import('./i18n/bundles/de.json')).default;
    const keys = Object.keys(en).filter(k => k.startsWith('fwLadder.'));
    expect(keys.length).toBeGreaterThan(80);
    for (const k of keys) expect(de[k], k).toBeTruthy();
    const added = ['w4Scm', 'startedQ', 'startedWhy', 'startedYes', 'startedNo', 'notStarted', 'nsKeys', 'nsKeysBattery', 'nsPort', 'nsStick', 'nsReset', 'stickReady', 'stickReadyNoDrive'];
    for (const loc of ['de', 'fr', 'es', 'nl', 'pl', 'cs', 'tr', 'uk', 'lt', 'lv', 'ar', 'ja', 'zh-Hant', 'zh-Hans', 'pt-BR', 'sv', 'da', 'nb', 'fi']) {
      const b = (await import(`./i18n/bundles/${loc}.json`)).default;
      for (const k of added) {
        expect(b[`fwLadder.${k}`], `${loc} ${k}`).toBeTruthy();
        expect(b[`fwLadder.${k}`], `${loc} ${k}`).not.toBe(en[`fwLadder.${k}`]);
      }
    }
  });
});

// Field case 2026-11-04: a SoundTouch 20 read as 9.0.41 dropped off the
// network after a stick attempt. The recheck asked for the version, the picker
// stood on "2.x", one click planned 06.02.01, and the app wrote that downgrade
// to the stick.
describe('a picked version never goes below the one the speaker reported', () => {
  it('floors a lower pick at the reported version', () => {
    expect(floorVersion('2.0.0', '9.0.41')).toBe('9.0.41');
    expect(floorVersion('7.0.37', '9.0.41')).toBe('9.0.41');
  });
  it('keeps a pick at or above it, and any pick when nothing was reported', () => {
    expect(floorVersion('14.0.33', '9.0.41')).toBe('14.0.33');
    expect(floorVersion('9.0.41', '9.0.41')).toBe('9.0.41');
    expect(floorVersion('5.0.0', '')).toBe('5.0.0');
    expect(floorVersion('', '9.0.41')).toBe('');
  });
  it('the picker has no version preselected', () => {
    const html = ladderHtml(ident, { status: 'needs-version', steps: [] }, {});
    const first = html.match(/<select data-ladder-field="version"[^>]*>\s*<option value="([^"]*)"[^>]*>/);
    expect(first, 'version picker missing').toBeTruthy();
    expect(first[1]).toBe('');
    expect(html).toContain(en['fwLadder.manualPick']);
  });
  it('the reported version survives a restart', () => {
    expect(persistable({ seen: '9.0.41' }).seen).toBe('9.0.41');
  });
});

// The SoundTouch 10 (sm2 only) has its own checked ladder since 2026-11: the
// field case is an ST10 on 9.0.41. Its steps are untested on a speaker, it has
// only a micro-USB port and no display.
describe('the SoundTouch 10 ladder', () => {
  const st10 = (v, src = 'archive') => ({
    id: `st10-sm2-${v}`, version: v, source: src, innerSize: 92_000_000, liveVerified: false, networkOk: src === 'bose',
    url: src === 'bose' ? 'https://downloads.bose.com/x.rhino.sm2.stu' : `https://archive.org/download/bose-soundtouch-software-and-firmware/x/${v}.zip`,
  });
  const plan941 = {
    status: 'ladder', model: 'SoundTouch 10', moduleType: 'sm2', current: '9.0.41', deviceId: 'device-id-here', versionFrom: 'lan',
    steps: [st10('14.00.33'), st10('15.00.20'), st10('27.0.6', 'bose')],
    fallbacks: { 'st10-sm2-15.00.20': [{ ...st10('16.00.09'), fallback: true }] },
  };
  const id10 = { model: 'SoundTouch 10', moduleType: 'sm2', variant: '', current: '9.0.41', host: '192.0.2.11' };

  it('takes over below 15, with or without moduleType, never for a speaker that says scm', () => {
    expect(ladderApplies(id10)).toBe(true);
    expect(ladderApplies({ ...id10, moduleType: '' })).toBe(true);
    expect(ladderApplies({ ...id10, moduleType: 'scm' })).toBe(false);
    expect(ladderApplies({ ...id10, current: '15.0.20' })).toBe(false);
    expect(noLadderYet(id10)).toBe(false);
    expect(firmwareGuideMount(id10)).toContain('data-fwladder=');
  });
  it('screen A lists the three steps untested, and names the OTG adapter before the start', () => {
    const html = ladderHtml(id10, plan941, {});
    expect(ladderView(plan941, {})).toBe('A');
    // Three step badges, plus the network route's own "not tested" mark.
    expect(html.match(/fw-ladder-untested">/g)).toHaveLength(3);
    expect(html).toContain('data-ladder-note="net-untested"');
    expect(html).not.toContain('fw-ladder-tested');
    expect(html).toContain(esc(en['fwLadder.untested']));
    expect(html).toContain('data-ladder-note="micro-usb"');
    expect(html).toContain(esc(en['fwLadder.w4St10']));
    expect(en['fwLadder.w4St10']).toMatch(/OTG/);
    expect(en['fwLadder.w4St10']).toMatch(/micro-USB/);
    expect(ladderHtml(ident, plan5x, {})).not.toContain('data-ladder-note="micro-usb"');
  });
  it('screen B prepares the stick for the first archive step', () => {
    const st = { started: true, screen: 'B', stepId: 'st10-sm2-14.00.33' };
    expect(ladderView(plan941, st)).toBe('B');
    const html = ladderHtml(id10, plan941, st);
    expect(html).toContain('data-ladder="prepare"');
    expect(html).toContain(esc(en['fwLadder.prepIntro']));
    expect(html).toContain('data-ladder="open-source"');
  });
  it('screen C names the micro-USB port and the OTG adapter in place of the generic port line', () => {
    expect(isMicroUsbOnly('SoundTouch 10')).toBe(true);
    expect(isMicroUsbOnly('SoundTouch 20')).toBe(false);
    const html = ladderHtml(id10, plan941, { started: true, screen: 'C', stepId: 'st10-sm2-14.00.33' });
    expect(html).toContain(esc(en['fwLadder.w4St10']));
    expect(html).not.toContain(esc(en['fwLadder.w4']));
    expect(html).not.toContain(esc(en['fwLadder.w4Scm']));
    expect(html).toContain(esc(en['fwLadder.c1']));
    // The 10 takes power first, then 4 + Volume minus: holding the keys while
    // plugging in froze the first real one with every light on (2026-11-23).
    expect(usbUpdateKey('SoundTouch 10')).toBe('fwLadder.c3Ten');
    expect(html).toContain(esc(en['fwLadder.c3Ten']));
    expect(html).not.toContain(esc(en['fwLadder.c3FourVol']));
    expect(usbUpdateUnconfirmed('SoundTouch 10')).toBe(false);
    expect(html).not.toContain(esc(en['fwLadder.c3Unconfirmed']));
    expect(en['fwLadder.c3Ten']).toMatch(/^Plug the power back in first/);
    expect(en['fwLadder.nsKeysLights']).toMatch(/Plug the power back in, then press/);
  });
  // Support mail 2026-12-10: this owner stood on step 1's screen C with the
  // stick written, and nothing on the card said so. With the STR install
  // stick's section open below, he went to prepare a stick all over again.
  it('screen C opens by saying the stick is ready, with its drive and the update on it', () => {
    const st = { started: true, screen: 'C', stepId: 'st10-sm2-14.00.33', stickDrive: 'G:\\' };
    const html = ladderHtml(id10, plan941, st);
    const line = en['fwLadder.stickReady'].replace('{{drive}}', 'G:\\').replace('{{version}}', '14.00.33');
    expect(line).toBe("The stick is ready. G:\\ now holds Bose's update 14.00.33.");
    expect(html).toContain('data-ladder-note="stick-ready"');
    expect(html).toContain(esc(line));
    // At the top of the part after Prepare: before "install it on the speaker".
    expect(html.indexOf('data-ladder-note="stick-ready"')).toBeLessThan(html.indexOf(esc(en['fwLadder.installTitle'])));
    // Still there while the owner is asked whether the update ran.
    const asked = ladderHtml(id10, plan941, { ...st, recheck: { state: 'same', version: '9.0.41' } });
    expect(asked).toContain(esc(line));
  });
  it('the ready line says it in German too', async () => {
    const de = (await import('./i18n/bundles/de.json')).default;
    expect(de['fwLadder.stickReady'].replace('{{drive}}', 'G:\\').replace('{{version}}', '14.00.33'))
      .toBe('Der Stick ist fertig. Auf G:\\ liegt jetzt Boses Update 14.00.33.');
  });
  it('a screen C restored without its drive still says the stick is ready', () => {
    const html = ladderHtml(id10, plan941, { started: true, screen: 'C', stepId: 'st10-sm2-14.00.33' });
    expect(html).toContain(esc(en['fwLadder.stickReadyNoDrive'].replace('{{version}}', '14.00.33')));
    expect(html).not.toContain('{{drive}}');
  });
  it('the drive survives a restart with screen C', () => {
    expect(persistable({ screen: 'C', stickDrive: 'G:\\' }).stickDrive).toBe('G:\\');
    const store = memStore();
    saveLadderState('dev10', { started: true, stepId: 'st10-sm2-14.00.33', screen: 'C', stickDrive: 'G:\\' }, store);
    expect(loadLadderState('dev10', store).stickDrive).toBe('G:\\');
  });
  it('a stick to eject by hand gets the eject line under the ready line, without saying ready twice', () => {
    const html = ladderHtml(id10, plan941, { started: true, screen: 'C', stepId: 'st10-sm2-14.00.33', stickDrive: 'G:\\', ejectedByHand: true });
    expect(html).toContain(esc(en['fwLadder.ejectByHand']));
    expect(en['fwLadder.ejectByHand']).not.toMatch(/ready/);
    expect(html.match(/The stick is ready/g)).toHaveLength(1);
    expect(html.indexOf(esc(en['fwLadder.ejectByHand']))).toBeGreaterThan(html.indexOf('data-ladder-note="stick-ready"'));
  });
  it('never asks about a hand or a display on a speaker without one', () => {
    expect(hasNoDisplay('SoundTouch 10')).toBe(true);
    expect(hasNoDisplay('SoundTouch Wireless Link adapter')).toBe(true);
    expect(hasNoDisplay('SoundTouch 20')).toBe(false);
    expect(notStartedStartKey('SoundTouch 10')).toBe('fwLadder.nsKeysLights');
    const base = { started: true, screen: 'C', stepId: 'st10-sm2-14.00.33' };
    const asked = ladderHtml(id10, plan941, { ...base, recheck: { state: 'same', version: '9.0.41' } });
    expect(asked).toContain(esc(en['fwLadder.startedQLights']));
    expect(asked).not.toContain(esc(en['fwLadder.startedQ']));
    const notStarted = ladderHtml(id10, plan941, { ...base, recheck: { state: 'same', version: '9.0.41', started: false } });
    expect(notStarted).toContain(esc(en['fwLadder.nsKeysLights']));
    expect(notStarted).toContain(esc(en['fwLadder.nsResetLights']));
    expect(notStarted).not.toContain(esc(en['fwLadder.nsKeys']));
    expect(notStarted).not.toContain(esc(en['fwLadder.nsReset']));
    for (const k of ['fwLadder.startedQLights', 'fwLadder.nsKeysLights', 'fwLadder.nsResetLights']) {
      expect(en[k], k).not.toMatch(/hand|display/i);
    }
  });
  it('if 15.00.20 stalls, offers 16.00.09 in its place, then goes on with Bose\'s file', () => {
    const on1433 = { ...plan941, current: '14.0.33', steps: plan941.steps.slice(1) };
    const ran = { started: true, screen: 'C', stepId: 'st10-sm2-15.00.20', recheck: { state: 'same', version: '14.0.33', started: true } };
    expect(ladderHtml(id10, on1433, ran)).toContain('data-ladder="smaller"');
    expect(activeSteps(on1433, { fallbackFor: 'st10-sm2-15.00.20' }).map(s => s.version)).toEqual(['16.00.09', '27.0.6']);
  });
  it('the manual picker offers the SoundTouch 10', () => {
    const html = ladderHtml(id10, { status: 'needs-version', model: 'SoundTouch 10', steps: [] }, {});
    expect(html).toContain('<option value="SoundTouch 10" selected>');
  });

  // Support mail 2026-12-11: the same owner, now on v1.16.0, was resumed on
  // step 1's screen C ("the stick is ready", saved by v1.15.0) for a stick
  // wiped since. The network update for that step, new in v1.16.0, sat two
  // screens away behind "Prepare the stick again", and he never saw it.
  describe('the network route from the stick screens', () => {
    const step1 = 'st10-sm2-14.00.33';
    it('screen C offers the network for the step, under the ready line', () => {
      const html = ladderHtml(id10, plan941, { started: true, screen: 'C', stepId: step1 });
      expect(html).toContain('data-ladder-note="net-from-c"');
      expect(html).toContain('data-ladder="net-retry"');
      expect(html).toContain(esc(en['fwLadder.netBack']));
      expect(html.indexOf('data-ladder-note="net-from-c"')).toBeGreaterThan(html.indexOf('data-ladder-note="stick-ready"'));
      expect(html.indexOf('data-ladder-note="net-from-c"')).toBeLessThan(html.indexOf(esc(en['fwLadder.installTitle'])));
      // The stick way stays as it was.
      expect(html).toContain('data-ladder="recheck"');
      expect(html).toContain('data-ladder="back-stick"');
    });
    it('screen C offers no network without a way to the speaker, for Bose\'s file by stick, or mid-check', () => {
      expect(ladderHtml({ ...id10, net: false }, plan941, { started: true, screen: 'C', stepId: step1 })).not.toContain('data-ladder="net-retry"');
      expect(ladderHtml({ ...id10, host: '' }, plan941, { started: true, screen: 'C', stepId: step1 })).not.toContain('data-ladder="net-retry"');
      const fin = { started: true, screen: 'C', stepId: 'st10-sm2-27.0.6', finalByStick: true };
      expect(ladderView(plan941, fin)).toBe('C');
      expect(ladderHtml(id10, plan941, fin)).not.toContain('data-ladder="net-retry"');
      expect(ladderHtml(id10, plan941, { started: true, screen: 'C', stepId: step1, rechecking: true })).not.toContain('data-ladder="net-retry"');
    });
    it('a stick screen saved before the network route resumes on the network screen', () => {
      const legacy = { started: true, screen: 'C', stepId: step1 };
      expect(resumeOnNet(plan941, legacy, true).screen).toBe('N');
      expect(resumeOnNet(plan941, { ...legacy, screen: 'B' }, true).screen).toBe('N');
      expect(ladderView(plan941, resumeOnNet(plan941, legacy, true), true)).toBe('N');
      // The rest of the state is kept, the input is not changed.
      expect(resumeOnNet(plan941, legacy, true).stepId).toBe(step1);
      expect(legacy.screen).toBe('C');
    });
    it('a stick chosen in this build for this step stays on the stick', () => {
      const chosen = { started: true, screen: 'C', stepId: step1, viaStick: step1 };
      expect(resumeOnNet(plan941, chosen, true).screen).toBe('C');
      expect(resumeOnNet(plan941, { ...chosen, screen: 'B' }, true).screen).toBe('B');
      // Chosen for another step: this one has not had the network offered.
      expect(resumeOnNet(plan941, { ...chosen, viaStick: 'st10-sm2-15.00.20' }, true).screen).toBe('N');
      expect(persistable(chosen).viaStick).toBe(step1);
    });
    it('without the network, for Bose\'s file by stick, or before the start, nothing moves', () => {
      const legacy = { started: true, screen: 'C', stepId: step1 };
      expect(resumeOnNet(plan941, legacy, false).screen).toBe('C');
      const fin = { started: true, screen: 'C', stepId: 'st10-sm2-27.0.6', finalByStick: true };
      expect(resumeOnNet(plan941, fin, true).screen).toBe('C');
      expect(resumeOnNet(plan941, { screen: 'B' }, true).screen).toBe('B');
      expect(resumeOnNet({ ...plan941, status: 'final' }, legacy, true).screen).toBe('C');
      expect(resumeOnNet(plan941, null, true)).toEqual({});
    });
  });

  // The controller end to end, on a stand-in element: what is saved, where a
  // saved state resumes, and the clicks between the network and the stick.
  describe('the controller resumes and records the route', () => {
    const step1 = 'st10-sm2-14.00.33';
    let store;
    let n = 0;
    const tick = () => new Promise(r => setTimeout(r, 0));
    const mount = async (saved, withNet = true) => {
      n += 1;
      const id = { ...id10, host: `192.0.2.${100 + n}` };
      store = memStore();
      globalThis.localStorage = store;
      if (saved) store.setItem('str.fwladder.device-id-here', JSON.stringify(saved));
      const el = {
        dataset: { fwladder: JSON.stringify({ ...id, context: '' }) },
        innerHTML: '',
        isConnected: true,
        on: {},
        addEventListener(type, fn) { this.on[type] = fn; },
        querySelector: () => null,
        contains: () => true,
      };
      const ladder = {
        getLadder: async () => ({ ...plan941 }),
        getLadderManual: async () => null,
        listDrives: async () => [],
        recheck: async () => null,
      };
      if (withNet) ladder.flashStep = async () => ({});
      wireFirmwareLadders({ querySelectorAll: () => [el] }, { ladder, openURL: () => {} }, {});
      for (let i = 0; i < 5; i++) await tick();
      const click = async (a) => {
        el.on.click({ target: { closest: () => ({ dataset: { ladder: a } }) }, preventDefault() {} });
        for (let i = 0; i < 3; i++) await tick();
      };
      const saved2 = () => JSON.parse(store.getItem('str.fwladder.device-id-here') || 'null');
      return { el, click, saved: saved2 };
    };
    afterEach(() => { delete globalThis.localStorage; });

    it('the field case: a screen C from before the network route opens on the network screen', async () => {
      const { el } = await mount({ started: true, ack: true, stepId: step1, screen: 'C' });
      expect(el.innerHTML).toContain(esc(en['fwLadder.netTitle']));
      expect(el.innerHTML).toContain('data-ladder="net-go"');
      expect(el.innerHTML).not.toContain('data-ladder-note="stick-ready"');
    });
    it('the same saved state without the network stays on screen C', async () => {
      const { el } = await mount({ started: true, ack: true, stepId: step1, screen: 'C' }, false);
      expect(el.innerHTML).toContain('data-ladder-note="stick-ready"');
      expect(el.innerHTML).not.toContain('data-ladder="net-retry"');
    });
    it('a stick written in this build resumes on screen C, and its network link opens the network screen', async () => {
      const { el, click, saved } = await mount({ started: true, ack: true, stepId: step1, screen: 'C', viaStick: step1 });
      expect(el.innerHTML).toContain('data-ladder-note="stick-ready"');
      expect(el.innerHTML).toContain('data-ladder="net-retry"');
      await click('net-retry');
      expect(el.innerHTML).toContain(esc(en['fwLadder.netTitle']));
      expect(saved()).toMatchObject({ screen: 'N', viaStick: '' });
      await click('use-stick');
      expect(el.innerHTML).toContain(esc(en['fwLadder.prepTitle']));
      expect(saved()).toMatchObject({ screen: 'B', viaStick: step1 });
    });
  });
});

// The rest of the Bluetooth chassis (newer hardware) has checked ladders since
// 2026-11-22: the SoundTouch 20/30 with Bluetooth and the Wireless Link adapter
// (one shared image), the SA-5, the SoundTouch 300, and the Wave IV from
// 14.0.33. None is tested on a speaker yet. The SA-5, 300, Wireless Link and
// Wave never read a USB stick at boot (docs/MODELS.md), so the stick start is
// not confirmed on them and the screens name the update page as well.
describe('the rest of the Bluetooth chassis', () => {
  const sm2 = (fam, v, src = 'archive') => ({
    id: `${fam}-${v}`, version: v, source: src, innerSize: 95_000_000, liveVerified: false, networkOk: src === 'bose',
    url: src === 'bose' ? 'https://downloads.bose.com/x.sm2.stu' : `https://archive.org/download/bose-soundtouch-software-and-firmware/x/${v}.zip`,
  });
  const planFor = (fam, model, fallbacks = {}) => ({
    status: 'ladder', family: fam, model, moduleType: 'sm2', current: '12.0.1', deviceId: 'device-id-here', versionFrom: 'lan',
    steps: [sm2(fam, '14.00.33'), sm2(fam, '15.00.20'), sm2(fam, '27.0.6', 'bose')], fallbacks,
  });
  const idOf = (model, moduleType = 'sm2', current = '12.0.1') => ({ model, moduleType, variant: '', current, host: '192.0.2.12' });

  it('takes over below 15 for every model of it, and only where the speaker can be that model', () => {
    expect(ladderApplies(idOf('SoundTouch 20'))).toBe(true);
    expect(ladderApplies(idOf('SoundTouch 30', 'sm2', '9.0.41'))).toBe(true);
    expect(ladderApplies(idOf('SoundTouch SA-5', ''))).toBe(true);
    expect(ladderApplies(idOf('SoundTouch 300'))).toBe(true);
    expect(ladderApplies(idOf('SoundTouch Wireless Link Adapter', ''))).toBe(true);
    expect(ladderApplies(idOf('Wave SoundTouch music system IV', 'sm2', '14.0.33'))).toBe(true);
    // Bose built none of these on the older hardware.
    expect(ladderApplies(idOf('SoundTouch SA-5', 'scm'))).toBe(false);
    expect(ladderApplies(idOf('SoundTouch Portable', 'sm2'))).toBe(false);
    // The Wave IV has no checked source below 14.0.33; a Wave that does not
    // say which hardware it is gets no ladder.
    expect(ladderApplies(idOf('Wave SoundTouch', 'sm2', '14.0.15'))).toBe(false);
    expect(ladderApplies(idOf('Wave SoundTouch', '', '14.0.33'))).toBe(false);
    expect(ladderApplies(idOf('SoundTouch 300', 'sm2', '15.0.20'))).toBe(false);
    expect(modelKey('SoundTouch Wireless Link adapter')).toBe('wireless link');
    expect(modelKey('Wave SoundTouch music system IV')).toBe('wave soundtouch');
  });

  it('a SoundTouch 20 with Bluetooth gets the stick ladder with the known buttons and no extra note', () => {
    const plan = planFor('bt-sm2', 'SoundTouch 20', { 'bt-sm2-15.00.20': [{ ...sm2('bt-sm2', '16.00.09'), fallback: true }] });
    const a = ladderHtml(idOf('SoundTouch 20'), plan, {});
    expect(a.match(/fw-ladder-untested">/g)).toHaveLength(3);
    expect(a).not.toContain('data-ladder-note="no-stick"');
    const c = ladderHtml(idOf('SoundTouch 20'), plan, { started: true, screen: 'C', stepId: 'bt-sm2-14.00.33' });
    expect(c).toContain(esc(en['fwLadder.c3FourVol']));
    expect(c).toContain(esc(en['fwLadder.w4']));
    expect(c).not.toContain(esc(en['fwLadder.w4Scm']));
    expect(c).not.toContain('data-ladder-note="no-stick"');
    expect(noStickStart('SoundTouch 20')).toBe(false);
    expect(notStartedStartKey('SoundTouch 20')).toBe('fwLadder.nsKeys');
  });

  for (const model of ['SoundTouch SA-5', 'SoundTouch 300', 'SoundTouch Wireless Link adapter', 'Wave SoundTouch music system IV']) {
    it(`${model}: names the update page next to the stick, and invents no buttons`, () => {
      expect(noStickStart(model)).toBe(true);
      const plan = planFor('x-sm2', model);
      const a = ladderHtml(idOf(model), plan, {});
      expect(a).toContain('data-ladder-note="no-stick"');
      expect(a).toContain(esc(en['fwLadder.noStick']));
      expect(a).toContain(`data-url="${FIRMWARE_ROUTE_B_URL}"`);
      const c = ladderHtml(idOf(model), plan, { started: true, screen: 'C', stepId: 'x-sm2-14.00.33' });
      expect(c).toContain('data-ladder-note="no-stick"');
      expect(c).toContain(esc(en['fwLadder.c3Generic']));
      expect(c).not.toContain(esc(en['fwLadder.c3FourVol']));
      const ns = ladderHtml(idOf(model), plan, { started: true, screen: 'C', stepId: 'x-sm2-14.00.33', recheck: { state: 'same', version: '12.0.1', started: false } });
      expect(ns).toContain(esc(en['fwLadder.nsKeysGeneric']));
      expect(ns).toContain(esc(en['darkCheck.resetGeneric']));
      expect(ns).not.toContain(esc(en['fwLadder.nsKeys']));
      expect(ns).not.toContain(esc(en['fwLadder.nsReset']));
      expect(notStartedResetKey(model)).toBe('darkCheck.resetGeneric');
    });
  }

  it('asks about the lights on the SoundTouch 300, which has no display', () => {
    expect(hasNoDisplay('SoundTouch 300')).toBe(true);
    expect(hasNoDisplay('SoundTouch SA-5')).toBe(true);
    expect(hasNoDisplay('Wave SoundTouch music system IV')).toBe(false);
    const asked = ladderHtml(idOf('SoundTouch 300'), planFor('st300-sm2', 'SoundTouch 300'),
      { started: true, screen: 'C', stepId: 'st300-sm2-15.00.20', recheck: { state: 'same', version: '14.0.33' } });
    expect(asked).toContain(esc(en['fwLadder.startedQLights']));
  });

  it('the SoundTouch 300 has no smaller step after a stall: the archive holds no 16.00.09 for it', () => {
    const plan = { ...planFor('st300-sm2', 'SoundTouch 300'), current: '14.0.33', steps: planFor('st300-sm2', 'SoundTouch 300').steps.slice(1) };
    const ran = { started: true, screen: 'C', stepId: 'st300-sm2-15.00.20', recheck: { state: 'same', version: '14.0.33', started: true } };
    const html = ladderHtml(idOf('SoundTouch 300', 'sm2', '14.0.33'), plan, ran);
    expect(html).toContain('data-ladder="retry"');
    expect(html).not.toContain('data-ladder="smaller"');
  });

  it('the new lines name no buttons and stay honest', () => {
    expect(en['fwLadder.noStick']).toMatch(/not confirmed/);
    expect(en['fwLadder.noStick']).toMatch(/Update\.stu/);
    for (const k of ['fwLadder.noStick', 'fwLadder.nsKeysGeneric']) {
      expect(en[k], k).not.toMatch(/Volume minus|hold [0-9]/i);
    }
  });

  it('the manual picker offers the SA-5, the 300 and the Wireless Link adapter', () => {
    const html = ladderHtml(idOf('SoundTouch 300'), { status: 'needs-version', model: 'SoundTouch 300', steps: [] }, {});
    expect(html).toContain('<option value="SoundTouch 300" selected>');
    expect(html).toContain('<option value="SoundTouch SA-5">');
    expect(html).toContain('<option value="SoundTouch Wireless Link adapter">');
  });
});
