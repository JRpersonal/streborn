// Library keys always start at track 1 (#2488): one On/Off switch in Speaker
// settings, off by default, hidden on an agent that does not know it. Driven
// without a DOM, like togglesection.test.js: the switch's markup comes from
// the render, its behaviour from the shared toggle with the real state reader.
import { describe, it, expect, vi } from 'vitest';
import { wireToggleSection } from '../../togglesection.js';
import { folderKeysFromTopState } from '../../boxstate.js';
import { setLocale } from '../../i18n/index.js';
import { fileSource } from '../../test/source.js';
import en from '../../i18n/bundles/en.json';
import de from '../../i18n/bundles/de.json';

const src = fileSource('views/settings/sound.js');
const api = fileSource('api.js');

function fakeEl() {
  const cls = new Set();
  return {
    textContent: '',
    onclick: null,
    classList: {
      toggle: (c, on) => { if (on === undefined) on = !cls.has(c); if (on) cls.add(c); else cls.delete(c); return on; },
      add: (c) => cls.add(c),
      remove: (c) => cls.delete(c),
      contains: (c) => cls.has(c),
    },
  };
}

// harness wires the switch the way sound.js does, against a fake speaker.
function harness(get) {
  const els = { folderKeysFromTopSection: fakeEl(), folderKeysFromTopOn: fakeEl(), folderKeysFromTopOff: fakeEl() };
  els.folderKeysFromTopSection.classList.add('hidden');
  const deps = { $: (id) => els[id] || null, t: (k) => `T(${k})`, showToast: vi.fn(), showError: vi.fn() };
  const set = vi.fn(async () => ({ ok: true }));
  const ctl = wireToggleSection({
    sectionId: 'folderKeysFromTopSection', onId: 'folderKeysFromTopOn', offId: 'folderKeysFromTopOff',
    get, stateFn: folderKeysFromTopState, set, toastKey: 'settingsView.folderKeysFromTopSavedToast',
  }, deps);
  return { els, deps, set, ctl };
}

const lit = (els) => ({ on: els.folderKeysFromTopOn.classList.contains('active'), off: els.folderKeysFromTopOff.classList.contains('active') });

describe('library keys from track 1: the switch', () => {
  it('is drawn hidden in the classic markup, with its own section key, heading and hint', () => {
    const at = src.indexOf('id="folderKeysFromTopSection"');
    expect(at).toBeGreaterThan(0);
    const block = src.slice(src.lastIndexOf('<div', at), src.indexOf('</div>\n', src.indexOf('folderKeysFromTopHelp', at)));
    expect(block).toContain('data-ui2-sec="folderKeysFromTop"');
    expect(block).toContain('class="settings-section hidden"');
    expect(block).toContain('id="folderKeysFromTopOn"');
    expect(block).toContain('id="folderKeysFromTopOff"');
    expect(block).toContain("t('settingsView.folderKeysFromTopHeading')");
    // Next to the other playback switch, resume on power-on.
    expect(at).toBeGreaterThan(src.indexOf('id="resumeOnPowerSection"'));
    expect(at).toBeLessThan(src.indexOf('id="displayTrackSection"'));
  });

  it('reads and writes through its own bindings, which an older app build may lack', () => {
    const wire = src.slice(src.indexOf("sectionId: 'folderKeysFromTopSection'"), src.indexOf("toastKey: 'settingsView.folderKeysFromTopSavedToast'"));
    expect(wire).toContain('GetFolderKeysFromTop(box.host, box.port)');
    expect(wire).toContain('SetFolderKeysFromTop(box.host, box.port, enabled)');
    expect(wire).toContain('stateFn: folderKeysFromTopState');
    expect(api).toContain("callOptionalBinding('GetFolderKeysFromTop', [host, port])");
    expect(api).toContain("callOptionalBinding('SetFolderKeysFromTop', [host, port, !!enabled])");
  });

  it('shows Off on a speaker that never changed it, and On writes it', async () => {
    const { els, deps, set, ctl } = harness(async () => ({ supported: true, enabled: false }));
    await ctl.ready;
    expect(els.folderKeysFromTopSection.classList.contains('hidden')).toBe(false);
    expect(lit(els)).toEqual({ on: false, off: true });
    await els.folderKeysFromTopOn.onclick();
    expect(set).toHaveBeenCalledWith(true);
    expect(lit(els)).toEqual({ on: true, off: false });
    expect(deps.showToast).toHaveBeenCalledWith('T(settingsView.folderKeysFromTopSavedToast)');
  });

  it('stays out of sight on an agent that does not know the setting', async () => {
    const { els, ctl } = harness(async () => { throw new Error('status 404'); });
    await ctl.ready;
    expect(els.folderKeysFromTopSection.classList.contains('hidden')).toBe(true);
  });

  it('says what it does in English and in German with du and real umlauts', () => {
    setLocale('en');
    expect(en['settingsView.folderKeysFromTopHeading']).toBe('Library keys always start at track 1');
    expect(en['settingsView.folderKeysFromTopHelp']).toBe('Otherwise a folder or playlist key continues at the track where it stopped.');
    expect(de['settingsView.folderKeysFromTopHelp']).toContain('aufgehört');
    expect(de['settingsView.folderKeysFromTopHeading']).not.toMatch(/ae|oe|ue/);
    expect(en['backup.setting.folderKeysFromTop']).toBeTruthy();
  });
});
