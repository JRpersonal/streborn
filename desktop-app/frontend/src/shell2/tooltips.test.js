// The hover tips of UI 2.0 (sidebar, Speakers list, player line, key tabs):
// what each title says, built from the pure markup functions, and that every
// new string is in every bundle.
import { describe, it, expect } from 'vitest';
import { readFileSync, readdirSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { chipHTML, pillTitle, statusPillHTML, updateTitle } from './pill.js';
import { roomItems } from './rooms.js';
import { rowNameTitle, sidebarHTML, sidebarModel } from './speakers.js';
import { listPillHTML, listPillTitle, speakerListHTML, speakerListModel } from './speakers/list.js';
import { stereoPairsOf } from '../groups.js';
import { nowKeyTitle, rowCountTitle } from '../presetrows.js';
import { showVolumeValue, volumeValTitle } from '../views/music/volumestep.js';
import en from '../i18n/bundles/en.json';
import { setLocale, t } from '../i18n/index.js';

setLocale('en');

const box = (n, id, name, extra = {}) => ({
  host: `192.0.2.${n}`, port: 8888, deviceID: id, kind: 'STR', friendlyName: name, model: 'SoundTouch 10', version: 'v1.0.19', ...extra,
});
const LR = box(50, 'AAA', 'Living room');
const OLD = box(54, 'CCC', 'Hallway', { version: 'v1.0.10' });
const OFF = box(53, 'EEE', 'Office', { offline: true, offlineSinceSec: 600 });
const LONG = box(55, 'LLL', 'Bedroom upstairs next to the big wardrobe');
const TL = box(71, 'F01', 'Terrace left');
const TR = box(72, 'F02', 'Terrace right', { version: '1.0.12' });
const DIN = box(73, 'F03', 'Dining room');
const HALL = box(74, 'F04', 'Hall');
const KIT = { host: '192.0.2.51', port: 8090, deviceID: 'KKK', friendlyName: 'Kitchen', model: 'SoundTouch 10', kind: 'stock' };
const BOXES = [LR, OLD, OFF, LONG, TL, TR, DIN, HALL, KIT];
const ZONES = {
  F01: { stereo: { masterDeviceID: 'F01', name: 'Terrace', members: [{ deviceID: 'F01', ip: TL.host, role: 'LEFT' }, { deviceID: 'F02', ip: TR.host, role: 'RIGHT' }] } },
  F03: { members: [], permanent: true, remembered: [{ deviceID: 'F04', ip: HALL.host, name: 'Hall' }] },
};
const OFFLINE_TITLE = 'Offline, last seen 10 minutes ago. Click to search again.';
const ctx = (extra = {}) => ({
  currentBox: LR,
  nowPlayState: 'PLAY_STATE',
  nowSource: 'INTERNET_RADIO',
  boxPlaying: { AAA: true },
  needsUpdate: (b) => b.version !== 'v1.0.19',
  zoneLive: ZONES,
  stereoPairs: stereoPairsOf(ZONES),
  pairName: (p) => p.name || '',
  offlineTitle: () => OFFLINE_TITLE,
  appVersion: '1.0.19',
  ...extra,
});
const attr = (html, sel, name) => {
  const m = html.match(new RegExp(`${sel}[^>]*?${name}="([^"]*)"`));
  return m ? m[1].replace(/&quot;/g, '"').replace(/&#39;/g, "'").replace(/&amp;/g, '&') : null;
};
const pickOf = (html, b) => {
  const at = html.indexOf(`class="ui2-spk-pick" data-host="${b.host}"`);
  return at < 0 ? '' : html.slice(at, html.indexOf('</button>', at));
};

describe('the "Update" chip and pill name both versions', () => {
  it('says which version runs and which one this app brings', () => {
    expect(updateTitle({ name: 'Hallway', from: 'v1.0.10', to: '1.0.19' })).toBe('Hallway runs v1.0.10, this app brings v1.0.19.');
    // No words while a version is unknown, never "runs ?".
    expect(updateTitle({ name: 'Hallway', from: '', to: '1.0.19' })).toBe('');
    expect(updateTitle(3)).toBe('');
    expect(chipHTML('update', { name: 'Hallway', from: 'v1.0.10', to: 'v1.0.19' }))
      .toContain('data-chip="update" title="Hallway runs v1.0.10, this app brings v1.0.19.">Update</span>');
    // Without versions (or as a bare map() callback) the chip has no title.
    expect(chipHTML('update')).not.toContain('title=');
    expect(chipHTML('update', 0)).not.toContain('title=');
    expect(chipHTML('noInternet', { name: 'x', from: '1', to: '2' })).not.toContain('title=');
  });

  it('takes the versions from the row: a pair names the half that is behind', () => {
    const rows = roomItems(BOXES, ctx());
    expect(rows.find((r) => r.host === OLD.host).update).toEqual({ from: 'v1.0.10', to: '1.0.19' });
    expect(rows.find((r) => r.hosts.includes(TR.host)).update).toEqual({ from: '1.0.12', to: '1.0.19' });
    expect(rows.find((r) => r.host === LR.host).update).toBe(null);
  });
});

describe('UI 2.0 sidebar', () => {
  const html = sidebarHTML(sidebarModel(BOXES, ctx()));

  it('gives every name its full text as tooltip, the pair with "(stereo)"', () => {
    expect(attr(pickOf(html, LONG), 'class="ui2-spk-text name-fit name-fit--2"', 'title')).toBe(LONG.friendlyName);
    expect(attr(pickOf(html, TL), 'class="ui2-spk-text name-fit name-fit--2"', 'title')).toBe('Terrace (stereo)');
  });

  it('keeps the row\'s own tooltip on the name, on a line of its own', () => {
    expect(rowNameTitle({ name: 'Office', title: OFFLINE_TITLE })).toBe(`Office\n${OFFLINE_TITLE}`);
    expect(rowNameTitle({ name: 'Office', title: '' })).toBe('Office');
    expect(rowNameTitle(null)).toBe('');
    const off = pickOf(html, OFF);
    expect(attr(off, 'class="ui2-spk-pick"', 'title')).toBe(OFFLINE_TITLE);
    expect(off).toContain(`class="ui2-spk-text name-fit name-fit--2" title="Office\n${OFFLINE_TITLE}"`);
  });

  it('names the two versions on the "Update" chip', () => {
    expect(attr(pickOf(html, OLD), 'data-chip="update"', 'title')).toBe('Hallway runs v1.0.10, this app brings v1.0.19.');
    expect(attr(pickOf(html, TL), 'data-chip="update"', 'title')).toBe('Terrace (stereo) runs v1.0.12, this app brings v1.0.19.');
  });

  it('explains "Ready for STR" on a Bose original, and keeps the accessible names', () => {
    const kit = pickOf(html, KIT);
    expect(attr(kit, 'data-kind="boseOriginal"', 'title')).toBe(en['speaker.stockTooltip']);
    expect(pillTitle('boseOriginal')).toBe(en['speaker.stockTooltip']);
    expect(pillTitle('playing')).toBe('');
    expect(statusPillHTML('standby')).not.toContain('title=');
    expect(kit).toMatch(/aria-label="Kitchen, Ready for STR/);
  });
});

describe('Speakers > All speakers', () => {
  const model = speakerListModel(BOXES, ctx());
  const row = (b) => model.rows.find((r) => r.hosts.includes(b.host));
  const html = speakerListHTML(model);
  const card = (b) => {
    const at = html.indexOf(`<li class="spl-item`, html.indexOf(`data-host="${b.host}"`) - 80);
    return html.slice(at, html.indexOf('</li>', at));
  };

  it('says what each pill means', () => {
    expect(row(OLD).pill).toBe('updateReady');
    expect(row(OLD).pillTitle).toBe('Hallway runs v1.0.10, this app brings v1.0.19.');
    expect(row(DIN).pillTitle).toBe(en['ui2.speakers.list.pill.fixedGroupMainTitle']);
    expect(row(HALL).pillTitle).toBe('Fixed group: plays along whenever Dining room plays.');
    expect(row(OFF).pillTitle).toBe(OFFLINE_TITLE);
    expect(row(KIT).pillTitle).toBe(en['speaker.stockTooltip']);
    expect(row(LR).pillTitle).toBe('');
  });

  it('draws the words as the pill\'s title', () => {
    expect(attr(card(OLD), 'data-kind="updateReady"', 'title')).toBe('Hallway runs v1.0.10, this app brings v1.0.19.');
    expect(attr(card(HALL), 'data-kind="fixedGroup"', 'title')).toBe('Fixed group: plays along whenever Dining room plays.');
    expect(attr(card(OFF), 'data-kind="notReachable"', 'title')).toBe(OFFLINE_TITLE);
    expect(listPillHTML('fixedGroup')).not.toContain('title=');
  });

  it('names the versions on the "Update" chip beside another pill', () => {
    const due = speakerListHTML(speakerListModel(BOXES, ctx({ needsUpdate: () => true })));
    const at = due.indexOf(`data-host="${LR.host}" data-route="speaker"`);
    const lr = due.slice(at, due.indexOf('</button>', at));
    expect(attr(lr, 'data-chip="update"', 'title')).toBe('Living room runs v1.0.19, this app brings v1.0.19.');
  });

  it('reads the busy and stopped states from the words the app already has', () => {
    expect(listPillTitle('strNotRunning')).toBe(en['speaker.strNotRunningTooltip']);
    expect(listPillTitle('updateRunning', { rowTitle: 'x' })).toBe('x');
    expect(listPillTitle('fixedGroup', {})).toBe('');
    expect(listPillTitle('stereoPair')).toBe('');
  });
});

describe('player line and keys', () => {
  it('spells out the key that plays, and a second-row key as pressed twice', () => {
    expect(nowKeyTitle(2, t)).toBe('Playing from key 2 on the speaker');
    expect(nowKeyTitle(8, t)).toBe('22: Playing from key 2 on the speaker, pressed twice');
    expect(nowKeyTitle(0, t)).toBe('');
    expect(nowKeyTitle(13, t)).toBe('');
  });

  it('counts the keys on the "Twice" tab in words', () => {
    expect(rowCountTitle(1, t)).toBe('1 key plays something when pressed twice');
    expect(rowCountTitle(2, t)).toBe('2 keys play something when pressed twice');
    expect(rowCountTitle(0, t)).toBe('');
  });

  it('says the volume out of 100 and keeps it in step with the number', () => {
    expect(volumeValTitle(32, t)).toBe('Volume 32 of 100');
    expect(volumeValTitle('--', t)).toBe('');
    const attrs = {};
    const el = {
      textContent: '',
      setAttribute: (k, v) => { attrs[k] = v; },
      removeAttribute: (k) => { delete attrs[k]; },
    };
    showVolumeValue(el, '45', t);
    expect(el.textContent).toBe('45');
    expect(attrs.title).toBe('Volume 45 of 100');
    showVolumeValue(el, '--', t);
    expect(attrs.title).toBeUndefined();
    showVolumeValue(null, 3, t);
  });
});

describe('the new words', () => {
  const dir = fileURLToPath(new URL('../i18n/bundles/', import.meta.url));
  const langs = readdirSync(dir).filter((f) => f.endsWith('.json'));
  const KEYS = [
    'ui2.pill.updateTitle', 'ui2.speakers.list.pill.fixedGroupMainTitle', 'ui2.speakers.list.pill.fixedGroupMemberTitle',
    'controls.volumeValTitle', 'status.bitrateTitle', 'preset.nowKeyTitle', 'preset.row2.nowKeyTitle',
    'preset.row2.countTitle.one', 'preset.row2.countTitle.many',
  ];
  const ph = (s) => (String(s).match(/\{\{\s*\w+\s*\}\}/g) || []).sort().join('|');

  it('are in all 16 bundles with the same placeholders and no dashes', () => {
    expect(langs).toHaveLength(21);
    for (const f of langs) {
      const b = JSON.parse(readFileSync(dir + f, 'utf8'));
      for (const k of KEYS) {
        expect(b[k], `${f} ${k}`).toBeTruthy();
        expect(b[k], `${f} ${k}`).not.toMatch(/[–—]| - /);
        // Languages that cannot bend a plural from one form put the number last.
        if (k !== 'preset.row2.countTitle.many') expect(ph(b[k]), `${f} ${k}`).toBe(ph(en[k]));
        else expect(b[k], `${f} ${k}`).toContain('{{n}}');
      }
    }
  });
});
