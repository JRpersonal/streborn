// The "Update" chip on a sidebar row updates that speaker (discussion #1587).
// It looked exactly like "Update all 3 now" on the update card, and pressing it
// only chose the speaker. Now the chip is backed by a real button: the pick's
// sibling (a button cannot sit inside the pick button), laid over the chip,
// named, in the row's keyboard order, and quiet while an update runs.
import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { rowUpdates, sidebarHTML, sidebarModel, updateLabel } from './speakers.js';
import { stereoPairsOf } from '../groups.js';
import en from '../i18n/bundles/en.json';
import de from '../i18n/bundles/de.json';
import { setLocale } from '../i18n/index.js';

setLocale('en');

const mountSrc = readFileSync(new URL('./mount.js', import.meta.url), 'utf8').replace(/\r\n/g, '\n');
const css = readFileSync(new URL('./shell2.css', import.meta.url), 'utf8').replace(/\r\n/g, '\n');

const box = (n, id, name, extra = {}) => ({ host: `192.0.2.${n}`, port: 8888, deviceID: id, kind: 'STR', friendlyName: name, version: '1.17.3', ...extra });
const LR = box(20, 'LLL', 'Living room', { version: '1.18.0' });
const OLD = box(21, 'OOO', 'Kitchen');
const GONE = box(22, 'GGG', 'Garage', { offline: true });
const P1 = box(23, 'P1P', 'Terrace left', { version: '1.18.0' });
const P2 = box(24, 'P2P', 'Terrace right');
const NET = [LR, OLD, GONE, P1, P2];
const ZONES = {
  LLL: {},
  OOO: {},
  P1P: { stereo: { masterDeviceID: 'P1P', name: 'Terrace', members: [{ deviceID: 'P1P', role: 'LEFT' }, { deviceID: 'P2P', role: 'RIGHT' }] } },
  P2P: {},
};

function model(over = {}) {
  return sidebarModel(NET, {
    currentBox: LR,
    zoneLive: ZONES,
    stereoPairs: stereoPairsOf(ZONES),
    boxPlaying: { LLL: false, OOO: false, P1P: false, P2P: false },
    needsUpdate: (b) => b.version !== '1.18.0',
    appVersion: '1.18.0',
    pairName: (p) => p.name || '',
    label: (b) => b.friendlyName,
    ...over,
  });
}
const rows = (m) => [...m.pinned, ...m.others];
const rowOf = (m, b) => rows(m).find((r) => r.hosts.includes(b.host));
const liOf = (html, host) => {
  const at = html.indexOf(`<button type="button" class="ui2-spk-pick" data-host="${host}"`);
  const start = html.lastIndexOf('<li', at);
  return html.slice(start, html.indexOf('</li>', at) + 5);
};

describe('the Update button on a sidebar row', () => {
  it('backs the chip of a speaker due an update, as a sibling of the pick button', () => {
    const m = model();
    const row = rowOf(m, OLD);
    expect(rowUpdates(row)).toBe(true);
    const li = liOf(sidebarHTML(m), OLD.host);
    const pickEnd = li.indexOf('</button>');
    // The chip stays on the state line inside the pick, as before.
    expect(li.slice(0, pickEnd)).toContain('data-chip="update"');
    // The button follows the pick: never nested in it.
    const btn = li.slice(pickEnd).match(/<button type="button" class="ui2-spk-upd"[^>]*><\/button>/);
    expect(btn).not.toBeNull();
    expect(btn[0]).toContain(`data-update-host="${OLD.host}"`);
    expect(btn[0]).toContain('data-update-port="8888"');
    expect(btn[0]).toContain(`aria-label="${en['ui2.side.updateLabel'].replace('{{name}}', 'Kitchen')}"`);
    // Its tooltip is the chip's: which version runs, which one the app brings.
    expect(btn[0]).toContain('title="Kitchen runs v1.17.3, this app brings v1.18.0."');
    expect(btn[0]).not.toContain('aria-disabled');
    expect(li).toMatch(/class="ui2-spk-row[^"]*\bhas-upd\b/);
  });

  it('is not offered where nothing can be updated', () => {
    const m = model();
    expect(rowUpdates(rowOf(m, LR))).toBe(false);
    expect(liOf(sidebarHTML(m), LR.host)).not.toContain('ui2-spk-upd');
    // An unreachable speaker cannot take an update.
    expect(rowUpdates(rowOf(m, GONE))).toBe(false);
    expect(liOf(sidebarHTML(m), GONE.host)).not.toContain('ui2-spk-upd');
  });

  it('updates the half of a stereo pair that is behind', () => {
    const m = model();
    const pair = rowOf(m, P1);
    expect(pair.kind).toBe('pair');
    expect(pair.host).toBe(P1.host);
    expect(pair.updateHost).toBe(P2.host);
    expect(liOf(sidebarHTML(m), P1.host)).toContain(`data-update-host="${P2.host}"`);
  });

  it('takes no press while an update runs, and says so', () => {
    const m = model({ updateBusy: true });
    const li = liOf(sidebarHTML(m), OLD.host);
    expect(li).toMatch(/class="ui2-spk-upd"[^>]*aria-disabled="true"/);
    expect(li).toContain(`title="${en['ui2.speakers.list.updateRunning']}"`);
  });

  it('names the speaker and keeps the word on the chip in its name, in English and German', () => {
    expect(updateLabel({ name: 'Kitchen' })).toBe('Update STR on Kitchen');
    for (const b of [en, de]) {
      expect(b['ui2.side.updateLabel']).toContain(b['speaker.updateChip']);
      expect(b['ui2.side.updateLabel']).toContain('{{name}}');
    }
  });
});

describe('the Update button in the frame (mount.js)', () => {
  it('is one of the row buttons the arrow keys move along', () => {
    expect(mountSrc).toContain("const ROW_BUTTONS = '.ui2-spk-pick, .ui2-spk-tp, .ui2-spk-upd, .ui2-spk-why, .ui2-spk-act';");
  });

  it('is handled before the pick, so a press on it never chooses the speaker', () => {
    const upd = mountSrc.indexOf("const upd = e.target.closest('.ui2-spk-upd');");
    const pick = mountSrc.indexOf("const pick = e.target.closest('.ui2-spk-pick');\n    if (!pick) return;");
    expect(upd).toBeGreaterThan(0);
    expect(pick).toBeGreaterThan(upd);
    expect(mountSrc.slice(upd, upd + 200)).toContain('startRowUpdate(upd);\n      return;');
  });

  it('runs the single-speaker update once, on the speaker page, and not while one runs', () => {
    const fn = mountSrc.slice(mountSrc.indexOf('function startRowUpdate('), mountSrc.indexOf('// wireSpeakerList handles'));
    expect(fn).toContain("if (rowUpdateRunning || typeof deps.doBoxUpdate !== 'function') return;");
    expect(fn).toContain('if (state.otaInProgress) {');
    // The speaker page of the speaker being updated, never a pick.
    expect(fn).toContain('state.settingsBox = box;');
    expect(fn).toContain("deps.switchView('settings')");
    expect(fn).not.toContain('pickBox');
    expect(fn).not.toContain('speakerPicked');
    expect(fn).not.toContain('openSpeakers(');
    expect(fn).toContain('.then(() => deps.doBoxUpdate(box))');
    expect(fn).toContain('rowUpdateRunning = false;');
    expect(mountSrc).toContain('updateBusy: rowUpdateRunning || !!state.otaInProgress,');
  });

  it('is laid over the chip after every paint and resize', () => {
    expect(mountSrc).toContain('alignRowTransport(lists);\n  alignRowChips(lists);');
  });

  it('draws nothing of its own and reaches a 24px target', () => {
    const rule = /html\.ui2 \.ui2-spk-upd \{([^}]*)\}/.exec(css)[1];
    expect(rule).toContain('position: absolute;');
    expect(rule).toContain('background: transparent;');
    expect(css).toContain("html.ui2 .ui2-spk-upd::after { content: ''; position: absolute; inset: -2px; }");
  });
});
