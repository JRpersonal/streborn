// The stick's Prepare button and the line right under it (#setupGoNote).
//
// Support mail 2026-12-10: an ST10 owner on old Bose firmware opened "Prepare a
// USB stick instead" and clicked Prepare. The firmware gate wrote "firmware too
// old" and the firmware guide into #setupResult, which sits ABOVE the stick
// section, and scrolled up to it. He reported "I click it, nothing happens, only
// the view shifts up" and never saw the guide. Every early refusal of doSetup
// now also says, right under the button, that nothing was written and where
// the reason is.
import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest';
import { readFileSync } from 'node:fs';

vi.mock('../../api.js', () => ({
  StickInstallFirmwareGate: vi.fn(),
  ListDrives: vi.fn(),
  WriteStickFiles: vi.fn(),
  FormatStick: vi.fn(),
  StickVersion: vi.fn(),
  CheckStick: vi.fn(),
  StickConfigs: vi.fn(),
  EjectDrive: vi.fn(),
  WriteWLANConfig: vi.fn(),
  WriteRegionConfig: vi.fn(),
  WriteNameConfig: vi.fn(),
  WriteLangConfig: vi.fn(),
  ListWiFiProfiles: vi.fn(),
  TryWiFiPassword: vi.fn(),
  CurrentWiFi: vi.fn(),
}));
// The guide's buttons are wired against the real document; not part of this.
vi.mock('./installhelp.js', () => ({ wireOutdatedFirmwareLinks: vi.fn(), foldStickSection: vi.fn() }));

const api = await import('../../api.js');
const installhelp = await import('./installhelp.js');
const { doSetup, refreshDrives, showGoNote, clearGoNote } = await import('./stick.js');
const { state } = await import('../../state.js');
const { setLocale } = await import('../../i18n/index.js');
const en = JSON.parse(readFileSync(new URL('../../i18n/bundles/en.json', import.meta.url), 'utf8'));

// A minimal element: enough for what doSetup, refreshDrives and the note touch.
function el(id) {
  const classes = new Set(id === 'setupGoNote' ? ['setup-go-note', 'setup-err', 'hidden'] : []);
  const jump = { onclick: null };
  return {
    id,
    innerHTML: '',
    textContent: '',
    value: '',
    checked: false,
    disabled: false,
    dataset: {},
    classList: {
      add: (c) => classes.add(c),
      remove: (c) => classes.delete(c),
      contains: (c) => classes.has(c),
    },
    querySelector: (sel) => (sel === '.setup-go-note-jump' && el.self(id).innerHTML.includes('setup-go-note-jump') ? jump : null),
    scrollIntoView: vi.fn(),
    jump,
  };
}
let els;
el.self = (id) => els[id];

const stockST10 = { kind: 'stock', box: { host: '192.0.2.1', model: 'SoundTouch 10', friendlyName: 'Kitchen' } };
const blocked = { blocked: true, firmware: '4.8.1', model: 'SoundTouch 10', moduleType: 'scm', variant: '', source: 'install' };
const fat32 = { path: 'E:\\', label: 'STICK', totalBytes: 8e9, freeBytes: 7e9, filesystem: 'FAT32', removable: true, hasStick: false };
const note = () => els.setupGoNote;
const noteHidden = () => note().classList.contains('hidden');

beforeAll(() => { setLocale('en'); });

beforeEach(() => {
  els = {};
  for (const id of ['setupGoNote', 'setupResult', 'setupGo', 'setupFormat', 'drivesList', 'updateInfo', 'formatWarn', 'setupSkipSection']) {
    els[id] = el(id);
  }
  globalThis.document = {
    getElementById: (id) => els[id] || null,
    querySelectorAll: () => [],
  };
  for (const fn of Object.values(api)) fn.mockReset();
  installhelp.wireOutdatedFirmwareLinks.mockReset();
  installhelp.foldStickSection.mockReset();
  api.CheckStick.mockResolvedValue({ ok: true, reason: '' });
  api.StickInstallFirmwareGate.mockResolvedValue({ blocked: false });
  state.drives = [fat32];
  state.selectedDrive = 0;
  state.setupTarget = stockST10;
});

describe('Prepare refused by the firmware gate', () => {
  it('says right under the button that nothing was written and the guide is above', async () => {
    api.StickInstallFirmwareGate.mockResolvedValue(blocked);
    await doSetup();
    // The guide is still where it was.
    expect(els.setupResult.innerHTML).toContain('data-stick-gate="firmware-too-old"');
    // And the button now has its own line.
    expect(noteHidden()).toBe(false);
    expect(note().dataset.goNote).toBe('firmware');
    expect(note().innerHTML).toContain(en['setup.goNoteFirmware']);
    expect(note().innerHTML).toContain(en['setup.goNoteToGuide']);
    expect(api.WriteStickFiles).not.toHaveBeenCalled();
  });

  it('no longer jumps away from the button; the link scrolls up on request', async () => {
    api.StickInstallFirmwareGate.mockResolvedValue(blocked);
    await doSetup();
    expect(els.setupResult.scrollIntoView).not.toHaveBeenCalled();
    const prevent = vi.fn();
    note().jump.onclick({ preventDefault: prevent });
    expect(prevent).toHaveBeenCalled();
    expect(els.setupResult.scrollIntoView).toHaveBeenCalledTimes(1);
  });

  // The same owner, an hour later: with the ladder's step card on screen and
  // the STR stick section still open under it, he took that section's Prepare
  // for the firmware step. The section stays open for this note, and folds
  // once he turns to the guide: by its link here, or by using the guide
  // (installhelp.js foldStickOnGuideUse).
  it('keeps the STR stick section open for the note, and folds it on the way to the guide', async () => {
    api.StickInstallFirmwareGate.mockResolvedValue(blocked);
    await doSetup();
    expect(installhelp.wireOutdatedFirmwareLinks).toHaveBeenCalledWith({ keepStickOpen: true });
    expect(installhelp.foldStickSection).not.toHaveBeenCalled();
    note().jump.onclick({ preventDefault: () => {} });
    expect(installhelp.foldStickSection).toHaveBeenCalledTimes(1);
  });

  it('a refusal for the stick itself leaves the section open', async () => {
    state.drives = [{ ...fat32, filesystem: 'exFAT' }];
    await doSetup();
    note().jump.onclick({ preventDefault: () => {} });
    expect(installhelp.foldStickSection).not.toHaveBeenCalled();
  });

  it('is cleared by a new attempt that gets through the gate', async () => {
    api.StickInstallFirmwareGate.mockResolvedValue(blocked);
    await doSetup();
    expect(noteHidden()).toBe(false);
    // Firmware updated; the next attempt is refused for a different reason, so
    // the note must be the new one, not the stale firmware line.
    api.StickInstallFirmwareGate.mockResolvedValue({ blocked: false });
    state.drives = [{ ...fat32, filesystem: 'NTFS' }];
    await doSetup();
    expect(note().dataset.goNote).toBe('refused');
    expect(note().innerHTML).not.toContain(en['setup.goNoteFirmware']);
  });

  it('is cleared when the drives are searched again (another stick)', async () => {
    api.StickInstallFirmwareGate.mockResolvedValue(blocked);
    await doSetup();
    expect(noteHidden()).toBe(false);
    api.ListDrives.mockResolvedValue([]);
    await refreshDrives(true);
    expect(noteHidden()).toBe(true);
    expect(note().innerHTML).toBe('');
    expect(note().dataset.goNote).toBeUndefined();
  });
});

describe('the other early refusals', () => {
  it('a stick that is not FAT32 without the format tick', async () => {
    state.drives = [{ ...fat32, filesystem: 'exFAT' }];
    await doSetup();
    expect(els.setupResult.innerHTML).toContain('setup-err');
    expect(note().dataset.goNote).toBe('refused');
    expect(note().innerHTML).toContain(en['setup.goNoteRefused']);
    expect(note().innerHTML).toContain(en['setup.goNoteToReason']);
  });

  it('a stick that is too small', async () => {
    api.CheckStick.mockResolvedValue({ ok: false, reason: 'too-small', totalBytes: 0.1e9 });
    await doSetup();
    expect(note().dataset.goNote).toBe('refused');
  });

  for (const reason of ['not-writable', 'read-only', 'macos-privacy']) {
    it(`a stick that cannot be written (${reason})`, async () => {
      api.CheckStick.mockResolvedValue({ ok: false, reason });
      await doSetup();
      expect(note().dataset.goNote).toBe('refused');
    });
  }

  it('showGoNote and clearGoNote do nothing before the shell is mounted', () => {
    delete els.setupGoNote;
    expect(() => showGoNote('firmware')).not.toThrow();
    expect(() => clearGoNote()).not.toThrow();
  });
});

describe('markup and strings', () => {
  it('the note sits directly under the Prepare button, #setupResult stays where it was', () => {
    const src = readFileSync(new URL('../setup.js', import.meta.url), 'utf8').replace(/\r\n/g, '\n');
    const go = src.indexOf('id="setupGo"');
    const noteAt = src.indexOf('id="setupGoNote"');
    expect(go).toBeGreaterThan(0);
    expect(noteAt).toBeGreaterThan(go);
    expect(src.slice(go, noteAt)).not.toContain('<div class="setup-section');
    expect(src.indexOf('id="setupResult"')).toBeLessThan(src.indexOf('id="setupStickDetails"'));
  });

  it('a different stick picked in the list clears the note', () => {
    const src = readFileSync(new URL('./stick.js', import.meta.url), 'utf8').replace(/\r\n/g, '\n');
    const at = src.indexOf('state.selectedDrive = parseInt(el.dataset.i, 10);');
    expect(at).toBeGreaterThan(0);
    expect(src.slice(at, at + 120)).toContain('clearGoNote();');
  });

  it('is in every language bundle', () => {
    for (const lang of ['ar', 'de', 'en', 'es', 'fr', 'it', 'ja', 'lt', 'lv', 'nl', 'pl', 'cs', 'tr', 'uk', 'zh-Hant', 'zh-Hans', 'pt-BR', 'sv', 'da', 'nb', 'fi']) {
      const b = JSON.parse(readFileSync(new URL(`../../i18n/bundles/${lang}.json`, import.meta.url), 'utf8'));
      for (const k of ['setup.goNoteFirmware', 'setup.goNoteRefused', 'setup.goNoteToGuide', 'setup.goNoteToReason']) {
        expect(b[k], `${lang} ${k}`).toBeTruthy();
      }
    }
  });
});
