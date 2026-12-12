// How long the ladder takes over the network, and the first field run of it.
//
// Field bundle 2026-12-12: an ST10 went 9.0.41 -> 14.0.33 -> 15.0.20 ->
// 27.0.6 by STR's guided update over the network, all three steps through
// the speaker's :17008/update.html, about 24 minutes in all (the upload at
// about 300 kB/s, each restart about 40 s). The steps are now marked tested,
// and the screens say how long it takes before the start and while it runs.
import { describe, it, expect, beforeAll } from 'vitest';
import { setLocale } from './i18n/index.js';
import {
  ladderHtml, ladderNetMinutes, netStepMinutes, netTested, uploadMinutesLeft, formatElapsed, elapsedText,
  ladderProgressText, NET_UPLOAD_SLOW_BPS,
} from './fwladder.js';
import en from './i18n/bundles/en.json';
import de from './i18n/bundles/de.json';

setLocale('en');
beforeAll(() => { setLocale('en'); });

const esc = (s) => String(s).replace(/&/g, '&amp;').replace(/"/g, '&quot;').replace(/'/g, '&#39;');
const fill = (s, v) => s.replace(/\{\{(\w+)\}\}/g, (_, k) => String(v[k]));

// The ST10 plan as the backend sends it now: the real file sizes, all three
// steps tested over the network.
const st10 = (v, size, src = 'archive') => ({
  id: `st10-sm2-${v}`, version: v, family: 'st10-sm2', source: src, innerSize: size,
  liveVerified: true, networkVerified: true, networkOk: src === 'bose', fallback: false,
});
const PLAN = {
  status: 'ladder', family: 'st10-sm2', model: 'SoundTouch 10', moduleType: 'sm2', current: '9.0.41',
  deviceId: 'device-id-here', versionFrom: 'lan', fallbacks: {},
  steps: [st10('14.00.33', 79_892_339), st10('15.00.20', 91_956_244), st10('27.0.6', 95_906_856, 'bose')],
};
const ID = { model: 'SoundTouch 10', moduleType: 'sm2', current: '9.0.41', host: '192.0.2.11' };

describe('the estimate', () => {
  it('gives one step 5 to 10 minutes or so, from its size at 250 to 300 kB/s plus the restart', () => {
    expect(netStepMinutes(PLAN.steps[0])).toEqual({ min: 6, max: 10 });
    expect(netStepMinutes(PLAN.steps[1])).toEqual({ min: 7, max: 11 });
    expect(netStepMinutes(PLAN.steps[2])).toEqual({ min: 7, max: 11 });
  });

  it('gives the ST10\'s three steps 20 to 30 minutes, which holds the field run of about 24', () => {
    const r = ladderNetMinutes(PLAN.steps);
    expect(r).toEqual({ min: 20, max: 30 });
    expect(r.min).toBeLessThanOrEqual(24);
    expect(r.max).toBeGreaterThanOrEqual(24);
    // Rounded out to five minutes: no precision it does not have.
    expect(r.min % 5).toBe(0);
    expect(r.max % 5).toBe(0);
  });

  it('counts a step of unknown size as a large one, and an empty plan as nothing', () => {
    expect(netStepMinutes({}).max).toBeGreaterThanOrEqual(10);
    expect(ladderNetMinutes([])).toEqual({ min: 0, max: 0 });
    expect(ladderNetMinutes([{ innerSize: 1000 }]).min).toBe(5);
  });

  it('works out the minutes left from the pace so far, and assumes the slow end until it means something', () => {
    // 40 MB of 80 sent in 2:13 at 300 kB/s: about 2.2 minutes, so 3.
    expect(uploadMinutesLeft(40_000_000, 80_000_000, 133_333)).toBe(3);
    // In the first seconds: the slow end, 250 kB/s.
    expect(uploadMinutesLeft(200_000, 80_000_000, 2000)).toBe(Math.ceil(79_800_000 / NET_UPLOAD_SLOW_BPS / 60));
    expect(uploadMinutesLeft(80_000_000, 80_000_000, 300_000)).toBe(1);
    expect(uploadMinutesLeft(1, 0, 1000)).toBeNull();
  });

  it('writes the time since the start as a clock', () => {
    expect(formatElapsed(42_000)).toBe('0:42');
    expect(formatElapsed(425_000)).toBe('7:05');
    expect(formatElapsed(3_730_000)).toBe('1:02:10');
    expect(elapsedText({ netStartedAt: 1000 }, 1000 + 485_000)).toBe(fill(en['fwLadder.elapsed'], { time: '8:05' }));
    expect(elapsedText({}, 5000)).toBe('');
  });
});

describe('the ladder screens', () => {
  it('screen A: the ST10 steps tested, the network tested, the estimate and keep it powered', () => {
    const html = ladderHtml(ID, PLAN, {}, () => '');
    expect(html.match(/fw-ladder-tested">/g)).toHaveLength(3); // the three steps
    expect(html).not.toContain('fw-ladder-untested');
    expect(html).toContain('data-ladder-note="net-tested"');
    expect(html).toContain(esc(en['fwLadder.netTested']));
    expect(html).toContain(esc(fill(en['fwLadder.netTime'], { min: 20, max: 30 })));
    expect(html).toContain('data-ladder-note="keep-powered"');
    // The stick's range is for the stick route only.
    expect(html).not.toContain(esc(fill(en['fwLadder.time'], { min: 30, max: 60 })));
    expect(netTested(PLAN.steps)).toBe(true);
  });

  it('screen A without an address: no network estimate, the stick\'s range as before', () => {
    const html = ladderHtml({ ...ID, host: '' }, PLAN, {}, () => '');
    expect(html).not.toContain('data-ladder-note="net-time"');
    expect(html).toContain(esc(fill(en['fwLadder.time'], { min: 30, max: 60 })));
  });

  it('screen A for a ladder nobody has run yet keeps both untested marks', () => {
    const plan = { ...PLAN, steps: PLAN.steps.map(s => ({ ...s, liveVerified: false, networkVerified: false })) };
    const html = ladderHtml(ID, plan, {}, () => '');
    expect(html).toContain('data-ladder-note="net-untested"');
    expect(html.match(/fw-ladder-untested">/g)).toHaveLength(3);
    expect(netTested(plan.steps)).toBe(false);
  });

  it('screen N: the step\'s own estimate with its size, the network tested, keep it powered', () => {
    const st = { started: true, stepId: 'st10-sm2-14.00.33', screen: 'N' };
    const html = ladderHtml(ID, PLAN, st, () => '');
    expect(html).toContain(esc(fill(en['fwLadder.netStepTime'], { min: 6, max: 10, size: '80 MB' })));
    expect(html).toContain('data-ladder-note="net-tested"');
    expect(html).toContain('data-ladder-note="keep-powered"');
    expect(html).not.toContain('data-ladder-note="elapsed"');
  });

  it('screen N while it runs: bytes sent, minutes left and the time since the start', () => {
    const now = Date.now();
    const st = {
      started: true, stepId: 'st10-sm2-15.00.20', screen: 'N', netBusy: true, netStartedAt: now - 300_000,
      uploadStartedAt: now - 120_000, progress: { phase: 'upload', pct: 39, done: 36_000_000, total: 91_956_244 },
    };
    const html = ladderHtml(ID, PLAN, st, () => '');
    expect(html).toContain('data-ladder-note="elapsed"');
    expect(html).toContain(esc(fill(en['fwLadder.elapsed'], { time: '5:00' })));
    expect(html).toContain(esc(fill(en['fwLadder.pUploadLeft'], { pct: '39 %', done: '36 MB', total: '92 MB', min: 4 })));
  });

  it('the upload line without byte counts stays the short one', () => {
    expect(ladderProgressText({ phase: 'upload', pct: 10 })).toBe(fill(en['fwGuide.autoUpload'], { pct: '10 %' }));
    expect(ladderProgressText({ phase: 'upload', pct: 10, done: 5, total: 50 }, undefined)).toBe(fill(en['fwGuide.autoUpload'], { pct: '10 %' }));
  });
});

describe('the bundles', () => {
  const keys = ['fwLadder.netTested', 'fwLadder.netTime', 'fwLadder.keepPowered', 'fwLadder.netStepTime',
    'fwLadder.netConfirmBodyTested', 'fwLadder.pUploadLeft', 'fwLadder.elapsed'];
  it('has every new line in English and German, with the same placeholders', () => {
    for (const k of keys) {
      expect(en[k], k).toBeTruthy();
      expect(de[k], k).toBeTruthy();
      const ph = (s) => (s.match(/\{\{\w+\}\}/g) || []).sort().join(',');
      expect(ph(de[k]), k).toBe(ph(en[k]));
    }
    expect(en['fwLadder.netWarn']).toBeUndefined();
  });
});
