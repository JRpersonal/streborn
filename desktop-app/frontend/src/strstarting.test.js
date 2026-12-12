// A speaker that runs STR and is only starting up again says "STR starting",
// not "STR not running" (discussion #2096: a speaker power-cycled with an
// install stick in it showed the amber "STR not running" for the minute before
// its agent was up, while the setup panel said it was still starting).
import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import {
  STR_STARTING_WINDOW_MS, newStrStartingTracker, phaseOf, strStartingIn, trackStrStarting,
} from './strstarting.js';
import { speakerPillKind, statusPillHTML, PILL_LABEL_KEYS } from './shell2/pill.js';
import { setLocale } from './i18n/index.js';
import en from './i18n/bundles/en.json';
import de from './i18n/bundles/de.json';

setLocale('en');

const H = '192.0.2.10';
const str = (o = {}) => ({ host: H, kind: 'str', version: '1.16.0', ...o });
const gone = (o = {}) => ({ host: H, kind: 'stock', strNotRunning: true, ...o });
const MIN = 60 * 1000;

function run(steps) {
  const tr = newStrStartingTracker();
  const out = [];
  for (const [at, rec] of steps) {
    trackStrStarting(tr, [rec], at);
    out.push(strStartingIn(tr, rec, at));
  }
  return out;
}

describe('phaseOf', () => {
  it('reads down, silent, answering, or nothing for a plain Bose original', () => {
    expect(phaseOf(str({ offline: true }))).toBe('down');
    expect(phaseOf(gone({ unreachable: true }))).toBe('down');
    expect(phaseOf(str({ strSilent: true }))).toBe('silent');
    expect(phaseOf(gone())).toBe('silent');
    expect(phaseOf(str())).toBe('answering');
    expect(phaseOf({ host: H, kind: 'stock' })).toBe('');
    expect(phaseOf(null)).toBe('');
    // Any record that is not stock is STR, however its kind is spelled.
    expect(phaseOf({ ...str({ strSilent: true }), kind: 'STR' })).toBe('silent');
  });
});

describe('the start-up window', () => {
  it('a speaker that comes back with its agent silent is starting, and only inside the window', () => {
    expect(run([
      [0, str()],
      [1 * MIN, str({ unreachable: true })],
      [2 * MIN, gone({ offline: true })],
      // Power back: the Bose side answers, the agent not yet.
      [3 * MIN, gone()],
      [3 * MIN + STR_STARTING_WINDOW_MS - 1, gone()],
      // Past the window "STR not running" stands again.
      [3 * MIN + STR_STARTING_WINDOW_MS, gone()],
    ])).toEqual([false, false, false, true, true, false]);
  });

  it('counts from the moment the agent fell silent, not from the degrade', () => {
    expect(run([
      [0, str()],
      [1 * MIN, str({ strSilent: true })],
      [3 * MIN, gone()],
      [1 * MIN + STR_STARTING_WINDOW_MS, gone()],
    ])).toEqual([false, true, true, false]);
  });

  it('a speaker already degraded when the app first sees it is not called starting', () => {
    expect(run([[0, gone()], [1 * MIN, gone()]])).toEqual([false, false]);
    // One still counted as STR is, as the speaker list has always said.
    expect(run([[0, str({ strSilent: true })]])).toEqual([true]);
  });

  it('ends the moment the agent answers, and starts afresh on the next restart', () => {
    expect(run([
      [0, gone({ offline: true })],
      [1 * MIN, gone()],
      [2 * MIN, str()],
      [3 * MIN, str({ strSilent: true })],
    ])).toEqual([false, true, false, true]);
  });

  it('forgets a speaker that became a plain Bose original', () => {
    const tr = newStrStartingTracker();
    trackStrStarting(tr, [gone({ offline: true })], 0);
    trackStrStarting(tr, [{ host: H, kind: 'stock' }], MIN);
    expect(tr.boxes[H]).toBeUndefined();
    trackStrStarting(tr, [gone()], 2 * MIN);
    expect(strStartingIn(tr, gone(), 2 * MIN)).toBe(false);
  });
});

describe('the pill', () => {
  const tile = (o = {}) => ({ offline: false, stock: false, strNotRunning: false, playing: false, ...o });

  it('says "STR starting" in a calm grey, before "STR not running" and before playing', () => {
    expect(speakerPillKind(tile({ stock: true, strNotRunning: true, strStarting: true }))).toBe('startingUp');
    expect(speakerPillKind(tile({ strStarting: true, playing: true }))).toBe('startingUp');
    // An update finishing and an unreachable speaker still come first.
    expect(speakerPillKind(tile({ stock: true, strStarting: true, updateFinishing: true }))).toBe('updateFinishing');
    expect(speakerPillKind(tile({ offline: true, strStarting: true }))).toBe('notReachable');
    expect(speakerPillKind(tile({ stock: true, strNotRunning: true }))).toBe('strNotRunning');
    expect(PILL_LABEL_KEYS.startingUp).toBe('speaker.strStartingBadge');
    const html = statusPillHTML('startingUp');
    expect(html).toContain('u-pill--muted');
    expect(html).toContain('STR starting');
    expect(en['speaker.strStartingBadge']).toBe('STR starting');
    expect(de['speaker.strStartingBadge']).toBe('STR startet');
  });
});

describe('the wiring', () => {
  const src = (p) => readFileSync(new URL(p, import.meta.url), 'utf8').replace(/\r\n/g, '\n');

  it('feeds every discovery pass in and gives every speaker list the flag', () => {
    expect(src('./main.js')).toMatch(/state\.boxes = applyPendingNames\(list \|\| \[\]\);[\s\S]{0,300}noteStrStarting\(state\.boxes\);/);
    expect(src('./speakertile.js')).toContain('strStarting: !offline && !updateFinishing && !isUpdateRunning(box.host) && isStrStarting(box),');
  });

  it('gives the classic speaker picker the grey "STR starting" badge and the wait note as its tooltip', () => {
    const picker = src('./views/boxpicker.js');
    expect(picker).toContain("const starting = tile.strStarting && !tile.updateFinishing;");
    expect(picker).toContain("const gone = tile.strNotRunning && !starting;");
    expect(picker).toMatch(/starting \? 'speaker\.strStartingBadge'/);
    expect(picker).toMatch(/starting \? 'ui2\.speakers\.list\.startingUpNote'/);
    expect(src('./style.css')).toMatch(/\.box-stock-badge\.box-stock-badge-starting \{\s*color: var\(--c-muted\);/);
  });
});
