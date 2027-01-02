// The restore dialog of the backup card (backupmodel.js): which backed-up
// speaker goes where by default, what a transfer to another speaker changes,
// what is sent to RestoreBackup, and how the result is drawn. Plus the i18n
// parity of every string the card uses.
import { describe, it, expect, beforeEach } from 'vitest';
import { readFileSync, readdirSync } from 'node:fs';
import {
  SETTING_KEYS, REASON_CODES, defaultRows, rowFor, duplicateHosts, restorePayload, canRestore,
  planHTML, restoreResultHTML, isTransfer, modelDiffers, settingsCount, exportDoneHTML, exportDoneTone,
} from './backupmodel.js';
import { setLocale } from '../../i18n/index.js';

const KITCHEN = 'AABBCCDDEE01';
const BEDROOM = 'AABBCCDDEE02';
const NEWBOX = 'AABBCCDDEE09';

function preview() {
  return {
    createdAt: '2026-12-01T10:00:00Z',
    favCount: 3,
    favorites: '[{"name":"A"},{"name":"B"},{"name":"C"}]',
    speakers: [
      {
        index: 0, name: 'Kitchen', model: 'SoundTouch 30', deviceId: KITCHEN, presets: 7,
        settings: ['name', 'region', 'bass', 'startVolume', 'alarms', 'airplayOpt'],
        match: { host: '192.0.2.10', port: 8888, name: 'Kitchen', model: 'SoundTouch 30', deviceId: KITCHEN },
      },
      {
        // The old bedroom speaker is gone: no match.
        index: 1, name: 'Bedroom', model: 'SoundTouch 10', deviceId: BEDROOM, presets: 6,
        settings: ['name', 'startVolume', 'displayClock'],
      },
      {
        // An old backup without settings.
        index: 2, name: 'Bath', model: 'SoundTouch 10', deviceId: 'AABBCCDDEE03', presets: 2, settings: [],
      },
    ],
    boxes: [
      { host: '192.0.2.10', port: 8888, name: 'Kitchen', model: 'SoundTouch 30', deviceId: KITCHEN },
      { host: '192.0.2.30', port: 8888, name: 'SoundTouch', model: 'SoundTouch 20', deviceId: NEWBOX },
      { host: '192.0.2.31', port: 17008, name: 'Portable', model: 'SoundTouch Portable', deviceId: 'AABBCCDDEE0A', offline: true },
    ],
  };
}

beforeEach(() => setLocale('en'));

describe('default plan', () => {
  it('sends each backed-up speaker back onto the speaker its device ID matches, name included', () => {
    const rows = defaultRows(preview());
    expect(rows[0]).toEqual({ index: 0, host: '192.0.2.10', deviceId: KITCHEN, presets: true, settings: true, name: true });
  });

  it('leaves a speaker that is gone unassigned until the user picks one', () => {
    const rows = defaultRows(preview());
    expect(rows[1].host).toBe('');
    expect(rows[2].host).toBe('');
  });

  it('counts the settings without the name, which has its own checkbox', () => {
    expect(settingsCount(preview().speakers[0])).toBe(5);
  });
});

describe('transfer to another speaker', () => {
  it('keeps presets and settings on, and the name off', () => {
    const p = preview();
    const row = rowFor(p.speakers[1], '192.0.2.30', p);
    expect(row).toEqual({ index: 1, host: '192.0.2.30', deviceId: NEWBOX, presets: true, settings: true, name: false });
    expect(isTransfer(p.speakers[1], p.boxes[1])).toBe(true);
    expect(isTransfer(p.speakers[0], p.boxes[0])).toBe(false);
  });

  it('warns about another model and says whose settings go where', () => {
    const p = preview();
    const rows = defaultRows(p);
    rows[1] = rowFor(p.speakers[1], '192.0.2.30', p);
    expect(modelDiffers(p.speakers[1], p.boxes[1])).toBe(true);
    const html = planHTML(p, rows);
    expect(html).toContain('data-bk-model-warn="1"');
    expect(html).toContain('Other model (SoundTouch 10 → SoundTouch 20)');
    expect(html).toContain('The settings of Bedroom go onto SoundTouch.');
    expect(html).not.toContain('data-bk-model-warn="0"');
  });

  it('switching back to the own speaker turns the name back on', () => {
    const p = preview();
    expect(rowFor(p.speakers[0], '192.0.2.30', p).name).toBe(false);
    expect(rowFor(p.speakers[0], '192.0.2.10', p).name).toBe(true);
  });
});

describe('what goes to RestoreBackup', () => {
  it('only rows that write something, with their choices', () => {
    const p = preview();
    const rows = defaultRows(p);
    rows[1] = rowFor(p.speakers[1], '192.0.2.30', p);
    rows[1].settings = false;
    expect(JSON.parse(restorePayload(rows))).toEqual([
      { index: 0, host: '192.0.2.10', deviceId: KITCHEN, presets: true, settings: true, name: true },
      { index: 1, host: '192.0.2.30', deviceId: NEWBOX, presets: true, settings: false, name: false },
    ]);
  });

  it('refuses two backed-up speakers onto one speaker', () => {
    const p = preview();
    const rows = defaultRows(p);
    rows[1] = rowFor(p.speakers[1], '192.0.2.10', p);
    expect([...duplicateHosts(rows)]).toEqual(['192.0.2.10']);
    expect(canRestore(rows, true, 3)).toBe(false);
    expect(planHTML(p, rows)).toContain('Two speakers from the backup point at the same speaker');
    expect(planHTML(p, rows)).toMatch(/id="backupRestoreGo" disabled/);
  });

  it('can restore only the favorites', () => {
    const rows = defaultRows(preview()).map((r) => ({ ...r, host: '' }));
    expect(canRestore(rows, true, 3)).toBe(true);
    expect(canRestore(rows, false, 3)).toBe(false);
  });
});

describe('the dialog', () => {
  it('lists every current speaker as a target, offline ones marked, and "Do not restore"', () => {
    const html = planHTML(preview(), defaultRows(preview()));
    expect(html).toContain('Do not restore');
    expect(html).toContain('Portable (SoundTouch Portable) (offline)');
    expect(html).toMatch(/<option value="192\.0\.2\.10" selected>/);
  });

  it('says an old backup has no settings and disables that checkbox', () => {
    const html = planHTML(preview(), defaultRows(preview()));
    expect(html).toContain('This backup has no settings');
    expect(html).toMatch(/data-bk-settings="2"[^>]*disabled/);
  });

  it('offers the favorites as an addition', () => {
    expect(planHTML(preview(), defaultRows(preview()))).toContain('Add the 3 favorites (your current favorites stay)');
  });

  it('escapes names from the backup file', () => {
    const p = preview();
    p.speakers[0].name = '<img src=x onerror=alert(1)>';
    expect(planHTML(p, defaultRows(p))).not.toContain('<img src=x');
  });
});

describe('the result', () => {
  it('lists applied, unchanged, skipped with the reason, and failed, per speaker', () => {
    const html = restoreResultHTML([
      {
        source: 'Bedroom', target: 'SoundTouch', transfer: true, presetsWritten: 6, presetsSkipped: 0,
        settings: [
          { key: 'startVolume', status: 'applied' },
          { key: 'region', status: 'unchanged' },
          { key: 'batteryWarnTone', status: 'skipped', reason: 'unsupported' },
          { key: 'bass', status: 'skipped', reason: 'outOfRange', detail: '-3 (-9..-4)' },
          { key: 'groupKeys', status: 'skipped', reason: 'missingSpeakers', detail: 'Bath' },
          { key: 'alarms', status: 'failed', detail: 'status 400: key 3 is empty' },
        ],
      },
      { source: 'Kitchen', target: 'Kitchen', transfer: false, error: 'offline', settings: [] },
    ], 2);
    expect(html).toContain('Bedroom → SoundTouch');
    expect(html).toContain('6 preset keys written.');
    expect(html).toContain('Restored: Start volume.');
    expect(html).toContain('Already as in the backup: Region.');
    expect(html).toContain('Low-battery tone (this speaker does not have it)');
    expect(html).toContain('Bass (outside this speaker&#39;s range: -3 (-9..-4))');
    expect(html).toContain('Group keys (speakers not found: Bath)');
    expect(html).toContain('Failed: Alarms (status 400: key 3 is empty).');
    expect(html).toContain('Offline, nothing restored.');
    expect(html).toContain('2 favorites added.');
  });

  it('names the restart the AirPlay switch causes', () => {
    const html = restoreResultHTML([{ source: 'K', target: 'Kitchen', settings: [{ key: 'airplayOpt', status: 'applied', detail: 'unplug' }] }]);
    expect(html).toContain('Unplug Kitchen for a moment');
  });

  it('says so when nothing was chosen', () => {
    expect(restoreResultHTML([], 0)).toContain('Nothing was chosen to restore.');
  });

  it('names the key a station already sits on, slot 11 as key 5 pressed twice', () => {
    const html = restoreResultHTML([{ source: 'A', target: 'B', settings: [],
      presetsError: 'status 409: {"code":"already-on-slot","slot":11,"name":"Jazz24"}' }]);
    expect(html).toContain('5 (twice)');
    expect(html).toContain('Jazz24');
    expect(html).not.toMatch(/already-on-slot|\b11\b/);
  });

  it('the second-row keys a one-row speaker cannot take are named', () => {
    expect(restoreResultHTML([{ source: 'A', target: 'B', presetsWritten: 6, presetsSkipped: 3, settings: [] }]))
      .toContain('3 keys of the second row left out');
  });
});

describe('after a backup was saved', () => {
  const done = { favorites: 3, speakers: 2, presets: 14, settings: 2, skipped: [] };

  it('says to keep the file private when a speaker\'s webhooks are in it', () => {
    const html = exportDoneHTML({ ...done, webhooks: 1 });
    expect(html).toContain('Backed up: 3 favorites, 14 presets from 2 speakers');
    expect(html).toContain('data-bk-private');
    expect(html).toContain('This file also holds your webhook addresses. Keep it private and do not share it.');
    expect(exportDoneTone({ ...done, webhooks: 1 })).toBe('warn');
  });

  it('says nothing about privacy without webhooks, and the success fades', () => {
    expect(exportDoneHTML({ ...done, webhooks: 0 })).not.toContain('data-bk-private');
    expect(exportDoneHTML(done)).not.toContain('webhook');
    expect(exportDoneTone(done)).toBe('ok');
  });

  it('keeps the speakers left out on screen', () => {
    const r = { ...done, skipped: ['Office'] };
    expect(exportDoneHTML(r)).toContain('Not included: Office.');
    expect(exportDoneTone(r)).toBe('warn');
  });

  it('a speaker that is on but does not answer properly is not called offline', () => {
    const html = restoreResultHTML([{ source: 'Kitchen', target: 'Kitchen', error: 'no answer', settings: [] }]);
    expect(html).toContain('This speaker does not answer properly, nothing restored. Unplug it for a moment, then restore again.');
    expect(html).not.toContain('Offline');
  });

  it('a Portable is restarted with AUX, not by unplugging it', () => {
    const html = restoreResultHTML([{ source: 'Kitchen', target: 'Patio', targetModel: 'SoundTouch Portable', error: 'no answer', settings: [] }]);
    expect(html).toContain('Put the Portable on its charger and hold AUX for about ten seconds until it restarts, then restore again.');
    expect(html).not.toContain('Unplug');
  });

  it('says so when no speaker was known, and that stays on screen', () => {
    const r = { favorites: 3, speakers: 0, presets: 0, settings: 0, skipped: [] };
    expect(exportDoneHTML(r)).toContain('No speaker with ST Reborn was found, so this backup holds only your favorites.');
    expect(exportDoneTone(r)).toBe('warn');
    expect(exportDoneHTML({ ...r, skipped: ['Office'] })).not.toContain('No speaker with ST Reborn');
    expect(exportDoneHTML(done)).not.toContain('No speaker with ST Reborn');
  });

  it('the note speaks German with du and real umlauts', () => {
    setLocale('de');
    expect(exportDoneHTML({ ...done, webhooks: 2 })).toContain('Die Datei enthält auch deine Webhook-Adressen. Behalte sie für dich und gib sie nicht weiter.');
  });
});

describe('i18n', () => {
  const dir = new URL('../../i18n/bundles/', import.meta.url);
  const bundles = Object.fromEntries(readdirSync(dir).filter((f) => f.endsWith('.json'))
    .map((f) => [f.replace('.json', ''), JSON.parse(readFileSync(new URL(f, dir), 'utf8'))]));
  const used = readFileSync(new URL('./backupmodel.js', import.meta.url), 'utf8')
    + readFileSync(new URL('./backup.js', import.meta.url), 'utf8');
  const keys = [...new Set([...used.matchAll(/t\('((?:backup|settingsView\.backup)[A-Za-z.]*)'/g)].map((m) => m[1]))]
    .concat(SETTING_KEYS.map((k) => `backup.setting.${k}`), REASON_CODES.map((k) => `backup.reason.${k}`));

  it('every string the card uses is in all 16 locales', () => {
    expect(Object.keys(bundles).length).toBe(21);
    for (const [loc, b] of Object.entries(bundles)) {
      for (const k of keys) expect(b[k], `${loc}: ${k}`).toBeTruthy();
    }
  });

  it('keeps the placeholders of the English strings', () => {
    for (const k of keys) {
      const ph = (bundles.en[k].match(/\{\{\w+\}\}/g) || []).sort();
      for (const [loc, b] of Object.entries(bundles)) {
        expect((b[k].match(/\{\{\w+\}\}/g) || []).sort(), `${loc}: ${k}`).toEqual(ph);
      }
    }
  });

  it('is not left in English in another language', () => {
    const sameOk = new Set(['backup.resultTransfer', 'backup.setting.webhooks', 'backup.setting.name', 'backup.setting.region',
      'backup.setting.bass', 'backup.offline', 'backup.setting.usServices', 'backup.setting.alarms']);
    for (const [loc, b] of Object.entries(bundles)) {
      if (loc === 'en') continue;
      for (const k of keys) {
        if (sameOk.has(k) || !k.startsWith('backup.')) continue;
        expect(b[k], `${loc}: ${k}`).not.toBe(bundles.en[k]);
      }
    }
  });

  it('the card says it now saves the settings and can move them, in German with real umlauts', () => {
    expect(bundles.de['settingsView.backupHelp']).toContain('Einstellungen aller Lautsprecher');
    expect(bundles.de['settingsView.backupHelp']).toContain('überträgst');
    expect(bundles.en['settingsView.backupHelp']).toContain('settings of every speaker');
  });

  it('carries no dashes used as punctuation', () => {
    for (const [loc, b] of Object.entries(bundles)) {
      for (const k of keys) expect(b[k], `${loc}: ${k}`).not.toMatch(/ [–—] /);
    }
  });
});
