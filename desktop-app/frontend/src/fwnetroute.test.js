// The three ways to update the firmware, in the maintainer's order
// (2026-12-10): Bose's SoundTouch app first, then over the network through the
// speaker's own update page, and only then a USB stick, folded. For a speaker
// below 15 every ladder step is offered over the network first, and goes by
// stick only when the update page does not answer or refuses the file.
// Checked without a DOM; the clicking is in the Playwright specs.
import { describe, it, expect, beforeAll } from 'vitest';
import { setLocale } from './i18n/index.js';
import { firmwareGuideHtml, plainGuideMount } from './fwguide.js';
import { boseAppHtml, fwErrorCode } from './fwcommon.js';
import {
  ladderHtml, ladderView, ladderProgressText, netFallsBackToStick, persistable, NET_TO_STICK,
} from './fwladder.js';
import en from './i18n/bundles/en.json';

setLocale('en');
beforeAll(() => { setLocale('en'); });

const esc = (s) => String(s).replace(/&/g, '&amp;').replace(/"/g, '&quot;').replace(/'/g, '&#39;');
const one = { required: '27.0.6', files: [{ name: 'Update_x.scm.stu', url: 'https://downloads.bose.com/x' }] };
const st20 = { model: 'SoundTouch 20', current: '22.0.3.1234', host: '192.0.2.10' };

describe('the guide from 15 on: the three ways in order', () => {
  const html = firmwareGuideHtml(st20, one);
  const at = (s) => html.indexOf(s);

  it('puts Bose\'s app first, then the network, then the stick', () => {
    expect(at('data-fwroute="app"')).toBeGreaterThan(-1);
    expect(at('data-fwroute="app"')).toBeLessThan(at('data-fwroute="network"'));
    expect(at('data-fwroute="network"')).toBeLessThan(at('data-fwroute="stick"'));
    // The one-click update and the page by hand are both in the network way.
    expect(at('data-fwflash')).toBeGreaterThan(at('data-fwroute="network"'));
    expect(at('http://192.0.2.10/update.html')).toBeGreaterThan(at('data-fwroute="network"'));
    expect(at('data-fwflash')).toBeLessThan(at('data-fwroute="stick"'));
  });

  it('names the place in Bose\'s app only as far as the guide sources it', () => {
    expect(html).toContain(esc(en['fwGuide.r1Title']));
    expect(html).toContain(esc(en['fwGuide.r1Body']));
    expect(en['fwGuide.r1Body']).toMatch(/open the speaker's settings and look for a software update/);
  });

  it('folds the stick and keeps it last, with the model\'s own button steps', () => {
    expect(html).toMatch(/<details class="fw-guide-route fw-guide-stick" data-fwroute="stick">/);
    expect(html).not.toMatch(/fw-guide-stick"[^>]*\sopen/);
    expect(html).toContain(esc(en['fwGuide.r3Sum']));
    expect(html).toContain(esc(en['fwGuide.stickFile']));
    expect(html).toContain(esc(en['fwLadder.c3FourVol']));
    expect(html).not.toContain('data-ladder="final-stick"');
  });

  it('inside the ladder, the stick is the ladder\'s own stick preparation, and the app is not repeated mid-way', () => {
    const inLadder = firmwareGuideHtml({ ...st20, inLadder: true, noApp: true }, one);
    expect(inLadder).toContain('data-ladder="final-stick"');
    expect(inLadder).not.toContain('fw-guide-stick-steps');
    expect(inLadder).not.toContain('data-fwroute="app"');
    expect(inLadder).toContain(esc(en['fwGuide.r2TitleFirst']));
    // The mount keeps both marks for the redraw after Bose's link is known.
    expect(plainGuideMount({ ...st20, inLadder: true, noApp: true })).toContain('data-ladder="final-stick"');
  });

  it('below 15 (the ladder\'s plan did not load) still names Bose\'s app first', () => {
    const old = firmwareGuideHtml({ model: 'SoundTouch 10', current: '9.0.41', host: '192.0.2.10' }, one);
    expect(old.indexOf('data-fwroute="app"')).toBeLessThan(old.indexOf('data-fwnote="too-old"'));
  });
});

describe('the ladder: each step over the network first', () => {
  const step = (v, src = 'archive') => ({ id: `st10-sm2-${v}`, version: v, source: src, innerSize: 90_000_000, liveVerified: false });
  const plan = {
    status: 'ladder', model: 'SoundTouch 10', moduleType: 'sm2', current: '9.0.41', deviceId: 'device-id-here',
    versionFrom: 'lan', steps: [step('14.00.33'), step('15.00.20'), step('27.0.6', 'bose')], fallbacks: {},
  };
  const id = { model: 'SoundTouch 10', moduleType: 'sm2', current: '9.0.41', host: '192.0.2.11' };

  it('screen A: Bose\'s app first, then the steps, with the network marked as untested', () => {
    const a = ladderHtml(id, plan, {});
    expect(a.indexOf('data-fwroute="app"')).toBeLessThan(a.indexOf('fw-ladder-steps'));
    expect(a).toContain(esc(en['fwLadder.netNote']));
    expect(a).toContain('data-ladder-note="net-untested"');
    expect(a).toContain(esc(en['fwLadder.netUntested']));
    // Without an address there is nothing to send to: no network promise.
    expect(ladderHtml({ ...id, host: '' }, plan, {})).not.toContain('data-ladder-note="net"');
  });

  it('a started step shows the network screen; without the network, the stick screen', () => {
    const st = { started: true, stepId: 'st10-sm2-14.00.33', screen: 'N' };
    expect(ladderView(plan, st)).toBe('N');
    expect(ladderView(plan, st, false)).toBe('B');
    expect(ladderView(plan, { ...st, screen: 'C' })).toBe('C');
    expect(persistable(st).screen).toBe('N');
  });

  it('screen N: one button, the untested mark, the stick folded below', () => {
    const n = ladderHtml(id, plan, { started: true, stepId: 'st10-sm2-14.00.33', screen: 'N' });
    expect(n).toContain('data-ladder="net-go"');
    expect(n).toContain(esc(en['fwLadder.netIntro']));
    expect(n).toContain('data-ladder-note="net-untested"');
    expect(n).toMatch(/<details class="fw-ladder-stickfold">/);
    expect(n.indexOf('data-ladder="net-go"')).toBeLessThan(n.indexOf('data-ladder="use-stick"'));
    expect(n).not.toContain('data-ladder="prepare"');
  });

  it('a speaker back on its old version: check again, and the stick unfolded', () => {
    const n = ladderHtml(id, plan, { started: true, stepId: 'st10-sm2-14.00.33', screen: 'N', netSame: '9.0.41' });
    expect(n).toContain(esc(en['fwLadder.netSame'].replace('{{version}}', '9.0.41')));
    expect(n).toContain('data-ladder="net-recheck"');
    expect(n).toMatch(/<details class="fw-ladder-stickfold" open>/);
  });

  it('a step the update page did not take goes on by stick, says why, and can go back', () => {
    const b = ladderHtml(id, plan, { started: true, stepId: 'st10-sm2-14.00.33', screen: 'B', netToStick: 'the speaker refused the file' });
    expect(b).toContain('data-ladder-note="net-to-stick"');
    expect(b).toContain(esc(en['fwLadder.prepTitle']));
    expect(b).toContain('data-ladder="net-retry"');
    expect(ladderHtml({ ...id, host: '' }, plan, { started: true, stepId: 'st10-sm2-14.00.33', screen: 'B' })).not.toContain('data-ladder="net-retry"');
  });

  it('falls back to the stick only when the update page did not take the file', () => {
    for (const code of NET_TO_STICK) expect(netFallsBackToStick(`FW_ERR:${code}: detail`), code).toBe(true);
    for (const code of ['download', 'badFile', 'noRestart', 'notBack', 'notNext', 'alreadyLatest']) {
      expect(netFallsBackToStick(`FW_ERR:${code}: detail`), code).toBe(false);
    }
    expect(netFallsBackToStick(new Error('missing-binding: FlashFirmwareStep is not available in this build'))).toBe(true);
    expect(netFallsBackToStick('STR_BUSY: an install is running')).toBe(false);
    expect(fwErrorCode('FW_ERR:notNext: step x')).toBe('notNext');
    expect(fwErrorCode('plain')).toBe('');
  });

  it('words the network phases like the one-click update', () => {
    expect(ladderProgressText({ phase: 'upload', pct: 40 })).toBe(en['fwGuide.autoUpload'].replace('{{pct}}', '40 %'));
    expect(ladderProgressText({ phase: 'install' })).toBe(en['fwGuide.autoInstall']);
    expect(ladderProgressText({ phase: 'checking' })).toBe(en['fwLadder.checking']);
  });

  it('the last step hands the guide its ladder marks', () => {
    let got = null;
    const gm = (gid) => { got = gid; return '<div class="fw-guide"></div>'; };
    const fin = { ...plan, current: '15.0.20', steps: [step('27.0.6', 'bose')], status: 'final' };
    ladderHtml(id, fin, {}, gm);
    expect(got.inLadder).toBe(true);
    expect(got.noApp).toBe(false);
    ladderHtml(id, fin, { started: true }, gm);
    expect(got.noApp).toBe(true);
  });

  it('the app block carries its own class, for the wizard to hide its copy', () => {
    expect(boseAppHtml()).toContain('fw-guide-app');
  });
});
