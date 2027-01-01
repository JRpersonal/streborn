// The firmware update guide's rendering decisions, checked without a DOM.
//
// Background: an ST20 on firmware 5.2.0 was told to use "Bose's USB update tool"
// and a settings section its stock speaker cannot open (2026-10-10). The guide
// replaces that with Bose's own procedure and Bose's own download link.
import { describe, it, expect, beforeAll } from 'vitest';
import { readFileSync } from 'node:fs';
import { setLocale } from './i18n/index.js';
import {
  fwGuidePlan,
  fwFlashStatus,
  firmwareGuideHtml,
  firmwareGuideMount,
  firmwareGuideNeeded,
  setupModeKey,
  UPDATE_PAGE,
  UPDATE_PAGE_ALT,
  UPDATE_PAGE_USB,
  BOSE_SUPPORT_URL,
  directJumpOK,
  lanUpdatePage,
  fwErrorText,
  FW_ERR_CODES,
  FW_ERR_TOKEN,
} from './fwguide.js';
import { FIRMWARE_LADDER_URL, FIRMWARE_STALL_URL } from './fwladder.js';
import en from './i18n/bundles/en.json';
import de from './i18n/bundles/de.json';

const BASE = 'https://downloads.bose.com/ced/soundtouch/downloads_stockholm/';
const scm = { name: 'Update_ti_27.0.6.46330.5043500.scm.stu', url: BASE + 'Update_ti_27.0.6.46330.5043500.scm.stu', generation: 'scm' };
const sm2 = { name: 'Update_ti_27.0.6.46330.5043500.sm2.stu', url: BASE + 'Update_ti_27.0.6.46330.5043500.sm2.stu', generation: 'sm2' };
// 15.x: the one jump to Bose's last file is the documented route from here
// (docs/FIRMWARE-UPDATE.md, section 2), so the full guide shows.
const st20 = { model: 'SoundTouch 20', moduleType: '', variant: '', current: '15.0.4.11111.222' };

// Before any describe body runs: the last block renders at collection time.
setLocale('en');
beforeAll(() => { setLocale('en'); });

// The guide escapes its text, so an apostrophe or a quote is an entity.
const esc = (s) => String(s).replace(/&/g, '&amp;').replace(/"/g, '&quot;').replace(/'/g, '&#39;');

describe('when the guide shows at all', () => {
  it('shows for a firmware older than 27.0.6 and never for a current or unreadable one', () => {
    expect(firmwareGuideNeeded('5.2.0')).toBe(true);
    expect(firmwareGuideNeeded('27.0.3')).toBe(true);
    expect(firmwareGuideNeeded('27.0.6')).toBe(false);
    expect(firmwareGuideNeeded('')).toBe(false);
    expect(firmwareGuideNeeded(undefined)).toBe(false);
  });
});

describe('the download step', () => {
  it('says it is looking while the backend has not answered', () => {
    expect(fwGuidePlan(st20, null).download).toBe('loading');
    expect(firmwareGuideHtml(st20, null)).toContain(esc(en['fwGuide.loading']));
  });

  it('offers exactly one Bose button for a speaker whose file is known', () => {
    const html = firmwareGuideHtml({ ...st20, moduleType: 'sm2' }, { files: [sm2], required: '27.0.6' });
    expect(html).toContain(`data-fwopen="${sm2.url}"`);
    expect(html).toContain(esc(en['fwGuide.downloadBtn']));
    expect(html).not.toContain(esc(en['fwGuide.twoFiles']));
    expect(html.match(/fw-guide-download/g)).toHaveLength(1);
  });

  it('offers both files, older hardware first, with the sentence on which is which', () => {
    const plan = fwGuidePlan(st20, { files: [scm, sm2] });
    expect(plan.download).toBe('two');
    const html = firmwareGuideHtml(st20, { files: [scm, sm2] });
    expect(html.indexOf(scm.url)).toBeLessThan(html.indexOf(sm2.url));
    expect(html).toContain(esc(en['fwGuide.downloadOlder']));
    expect(html).toContain(esc(en['fwGuide.downloadNewer']));
    expect(html).toContain(esc(en['fwGuide.twoFiles']));
  });

  it('points a model without a file to Bose\'s article when there is one', () => {
    const html = firmwareGuideHtml({ model: 'SoundTouch 10', current: '18.0.0' }, { files: [] });
    expect(html).toContain(esc(en['fwGuide.noFile']));
    expect(html).toContain('soundtouch-10-updating');
    expect(html).not.toContain(BOSE_SUPPORT_URL + '"');
  });

  it('points a model with neither file nor article to Bose support, not to a guessed file', () => {
    const html = firmwareGuideHtml({ model: 'CineMate 520', current: '18.0.0' }, { files: [] });
    expect(html).toContain(esc(en['fwGuide.noFileNoArticle']));
    expect(html).toContain(`data-fwopen="${BOSE_SUPPORT_URL}"`);
    expect(html).not.toContain('downloads.bose.com');
  });

  it('only ever links Bose\'s own download host for a firmware file', () => {
    const html = firmwareGuideHtml(st20, { files: [scm, sm2] });
    const opens = [...html.matchAll(/data-fwopen="([^"]+)"/g)].map(m => m[1]);
    for (const u of opens.filter(u => u.endsWith('.stu'))) {
      expect(u.startsWith(BASE)).toBe(true);
    }
  });
});

describe('the setup-mode step', () => {
  it('uses the buttons Bose names for each model, and the generic text otherwise', () => {
    for (const m of ['SoundTouch 10', 'SoundTouch 20', 'SoundTouch 30', 'SoundTouch Portable']) {
      expect(setupModeKey(m)).toBe('fwGuide.setupTwoVol');
    }
    expect(setupModeKey('SoundTouch SA-5')).toBe('fwGuide.setupSa5');
    expect(setupModeKey('SoundTouch 300')).toBe('fwGuide.setupSt300');
    expect(setupModeKey('Wave SoundTouch')).toBe('fwGuide.setupWave');
    expect(setupModeKey('Wave SoundTouch music system IV')).toBe('fwGuide.setupWave');
    expect(setupModeKey('SoundTouch Wireless Link Adapter')).toBe('fwGuide.setupLink');
    for (const m of ['SoundTouch SA-4', 'Lifestyle', 'Cinemate', 'CineMate 520', '']) {
      expect(setupModeKey(m), m).toBe('fwGuide.setupGeneric');
    }
  });

  it('renders the model\'s instruction into the steps', () => {
    expect(firmwareGuideHtml(st20, null)).toContain(esc(en['fwGuide.setupTwoVol']));
    expect(firmwareGuideHtml({ model: 'Lifestyle', current: '18.0.0' }, null)).toContain(esc(en['fwGuide.setupGeneric']));
  });
});

describe('the rest of the guide', () => {
  const html = firmwareGuideHtml(st20, { files: [scm, sm2], required: '27.0.6' });

  it('names both versions', () => {
    expect(html).toContain('15.0.4');
    expect(html).toContain('27.0.6');
    expect(html).not.toContain('15.0.4.11111');
  });

  it('names the documented fix for an empty progress bar, with the guide section', () => {
    expect(html).toContain(esc(en['fwGuide.emptyBar']));
    expect(html).toContain(`data-fwopen="${FIRMWARE_STALL_URL}"`);
    expect(html.indexOf('fw-guide-emptybar')).toBeGreaterThan(html.indexOf('fw-guide-steps'));
    expect(html).not.toContain(esc(en['fwGuide.emptyBarBattery']));
  });

  it('tells a Portable to use its power button for an empty bar, never to pull the plug', () => {
    // Its battery cannot be removed, so unplugging it does not restart it.
    const portable = firmwareGuideHtml({ ...st20, model: 'SoundTouch Portable' }, { files: [scm], required: '27.0.6' });
    expect(fwGuidePlan({ ...st20, model: 'SoundTouch Portable' }, null).emptyBarKey).toBe('fwGuide.emptyBarBattery');
    expect(portable).toContain(esc(en['fwGuide.emptyBarBattery']));
    expect(portable).not.toContain(esc(en['fwGuide.emptyBar']));
    expect(portable).toContain(`data-fwopen="${FIRMWARE_STALL_URL}"`);
    expect(en['fwGuide.emptyBarBattery']).not.toMatch(/unplug/i);
  });

  it('gives the update page with copy and open buttons, plus the other address and the USB route', () => {
    expect(html).toContain(`<code>${UPDATE_PAGE}</code>`);
    expect(html).toContain(`data-fwcopy="${UPDATE_PAGE}"`);
    expect(html).toContain(UPDATE_PAGE_ALT);
    expect(html).toContain(UPDATE_PAGE_USB);
  });

  it('says not to rename the file and not to unplug, and what to do afterwards', () => {
    expect(html).toContain('Do not rename the file');
    expect(html).toContain('Do not unplug');
    expect(html).toContain(esc(en['fwGuide.after']));
    const inSettings = firmwareGuideHtml({ ...st20, context: 'settings' }, null);
    expect(inSettings).toContain(esc(en['fwGuide.afterInstalled']));
    expect(inSettings).not.toContain(esc(en['fwGuide.after']));
  });

  it('never mentions the routes that do not exist', () => {
    for (const bad of ['btu.bose.com', 'USB update tool', 'another stick']) {
      expect(html).not.toContain(bad);
    }
  });

  it('escapes what the speaker reports', () => {
    const mount = firmwareGuideMount({ model: '<img src=x>', current: '5.2.0' });
    expect(mount).not.toContain('<img src=x>');
  });
});

describe('the strings', () => {
  it('have no em dash in any language', () => {
    for (const lang of ['ar', 'de', 'en', 'es', 'fr', 'ja', 'lt', 'lv', 'nl', 'pl', 'cs', 'tr', 'uk', 'zh-Hant', 'zh-Hans', 'pt-BR', 'sv', 'da', 'nb', 'fi']) {
      const b = JSON.parse(readFileSync(new URL(`./i18n/bundles/${lang}.json`, import.meta.url), 'utf8'));
      for (const [k, v] of Object.entries(b)) {
        if (k.startsWith('fwGuide.')) expect(v, `${lang} ${k}`).not.toMatch(/\u2014/);
      }
      expect(Object.keys(b).filter(k => k.startsWith('fwGuide.')).length, lang)
        .toBe(Object.keys(en).filter(k => k.startsWith('fwGuide.')).length);
    }
  });
});

describe('one-click firmware update', () => {
  beforeAll(() => setLocale('en'));
  const one = { required: '27.0.6', files: [{ name: 'Update_x.scm.stu', url: 'https://downloads.bose.com/x' }] };
  const two = { required: '27.0.6', files: [{ url: 'https://downloads.bose.com/a' }, { url: 'https://downloads.bose.com/b' }] };

  it('is offered only with a host and exactly one known file', () => {
    expect(fwGuidePlan({ host: '192.0.2.10', current: '27.0.3' }, one).auto).toBe(true);
    expect(fwGuidePlan({ current: '27.0.3' }, one).auto).toBe(false);
    expect(fwGuidePlan({ host: '192.0.2.10', current: '27.0.3' }, two).auto).toBe(false);
    expect(fwGuidePlan({ host: '192.0.2.10', current: '27.0.3' }, null).auto).toBe(false);
  });

  it('renders the button above the manual steps', () => {
    const html = firmwareGuideHtml({ host: '192.0.2.10', current: '27.0.3', model: 'SoundTouch Portable' }, one);
    expect(html).toContain('data-fwflash');
    expect(html.indexOf('data-fwflash')).toBeLessThan(html.indexOf('fw-guide-steps'));
    expect(firmwareGuideHtml({ current: '27.0.3' }, one)).not.toContain('data-fwflash');
  });

  it('keeps the host in the mount so the click knows the speaker', () => {
    expect(firmwareGuideMount({ host: '192.0.2.10', current: '27.0.3' })).toContain('192.0.2.10');
  });

  it('describes every phase', () => {
    expect(fwFlashStatus({ phase: 'download', pct: 42 })).toBe('Downloading from Bose: 42 %');
    expect(fwFlashStatus({ phase: 'upload', pct: -1 })).toBe('Sending the update to the speaker:');
    expect(fwFlashStatus({ phase: 'done', version: '27.0.6' })).toContain('27.0.6');
    expect(fwFlashStatus({ phase: 'error', error: 'boom' })).toContain(en['fwGuide.err.unknown']);
    for (const ph of ['start', 'verify', 'install']) expect(fwFlashStatus({ phase: ph })).not.toMatch(/fwGuide\./);
  });
});

// #2439: a SoundTouch 10 on 22.0.3 serves its update page on port 80, not on
// :17008, and the German screen showed the backend's English error inside the
// German sentence.
describe('the update page on the home network and the failure reason', () => {
  const one = { required: '27.0.6', files: [{ name: 'Update_x.sm2.stu', url: 'https://downloads.bose.com/x' }] };
  const st10 = { host: '192.0.2.10', current: '22.0.3.1234.567', model: 'SoundTouch 10' };

  it('names the speaker\'s own address on port 80', () => {
    expect(lanUpdatePage('192.0.2.10')).toBe('http://192.0.2.10/update.html');
    expect(lanUpdatePage(' 192.0.2.10 ')).toBe('http://192.0.2.10/update.html');
    expect(lanUpdatePage('2001:db8::1')).toBe('http://[2001:db8::1]/update.html');
    for (const bad of ['', null, undefined, '<x>', 'a b', 'x/y']) expect(lanUpdatePage(bad), String(bad)).toBe('');
  });

  it('offers it first by hand, before the setup-mode steps, and keeps the setup network as the fallback', () => {
    const html = firmwareGuideHtml(st10, one);
    const lan = 'http://192.0.2.10/update.html';
    expect(html).toContain(`<code>${lan}</code>`);
    expect(html).toContain(`data-fwcopy="${lan}"`);
    expect(html).toContain(`data-fwopen="${lan}"`);
    expect(html.indexOf(lan)).toBeLessThan(html.indexOf('fw-guide-steps'));
    expect(html.indexOf(lan)).toBeLessThan(html.indexOf(esc(en['fwGuide.setupTwoVol'])));
    expect(html).toContain(UPDATE_PAGE);
    expect(html).toContain(UPDATE_PAGE_ALT);
    expect(html).toContain(esc(en['fwGuide.lanHint']));
  });

  it('shows no home-network address without a host', () => {
    expect(firmwareGuideHtml({ ...st10, host: '' }, one)).not.toContain('fw-guide-lan');
  });

  it('translates every coded backend error and never shows the English detail', () => {
    for (const code of FW_ERR_CODES) {
      expect(en[`fwGuide.err.${code}`], code).toBeTruthy();
      expect(fwErrorText(`FW_ERR:${code}: english detail`)).toBe(en[`fwGuide.err.${code}`]);
    }
    setLocale('de');
    try {
      const out = fwFlashStatus({ phase: 'error', error: "FW_ERR:noPage: the speaker's update page does not answer (tried http://192.0.2.10:17008/update.html)" });
      expect(out).toContain(de['fwGuide.err.noPage']);
      expect(out).not.toContain('does not answer');
      expect(fwErrorText(new Error('something only Go says'))).toBe(de['fwGuide.err.unknown']);
    } finally {
      setLocale('en');
    }
  });

  it('keeps the codes in step with the backend', () => {
    const go = readFileSync(new URL('../../app_fwflash.go', import.meta.url), 'utf8');
    const goCodes = [...go.matchAll(/^\s*fwErr\w+\s*=\s*"(\w+)"/gm)].map(m => m[1]).sort();
    expect(goCodes).toEqual([...FW_ERR_CODES].sort());
    expect(go).toContain(`const fwErrToken = "${FW_ERR_TOKEN}"`);
  });
});

// docs/FIRMWARE-UPDATE.md, section 2: "14.x or older: the ladder, one USB stick
// step at a time. Do not jump straight to 27.0.6." The guide never proposes
// that jump, not even as the fallback when the ladder's plan did not load.
describe('below 15, no single jump', () => {
  const one = { required: '27.0.6', files: [{ name: 'Update_x.scm.stu', url: 'https://downloads.bose.com/x' }] };
  const old = { model: 'Wave SoundTouch', current: '14.0.15.1234', host: '192.0.2.10' };

  it('reads the version the way bosefw.DirectJumpOK does', () => {
    for (const v of ['2.1.51', '5.2.0', '14.0.33']) expect(directJumpOK(v), v).toBe(false);
    for (const v of ['15.0.20', '27.0.3', '', undefined]) expect(directJumpOK(v), String(v)).toBe(true);
  });

  it('offers no download, no Update now and no update page, only why and the guide', () => {
    const plan = fwGuidePlan(old, one);
    expect(plan.direct).toBe(false);
    expect(plan.auto).toBe(false);
    const html = firmwareGuideHtml(old, one);
    expect(html).toContain(esc(en['fwGuide.tooOld']));
    expect(html).toContain(`data-fwopen="${FIRMWARE_LADDER_URL}"`);
    for (const bad of ['data-fwflash', 'fw-guide-download', 'fw-guide-steps', '17008', 'downloads.bose.com']) {
      expect(html, bad).not.toContain(bad);
    }
  });

  it('hands every model below 15 to the ladder, which plans the route', () => {
    for (const ident of [
      { model: 'Wave SoundTouch', current: '2.1.51' },
      { model: 'SoundTouch 10', moduleType: 'sm2', current: '10.0.11' },
      { model: 'SoundTouch 20', moduleType: 'sm2', current: '14.0.15' },
      { model: 'SoundTouch 300', moduleType: 'sm2', current: '14.0.15' },
      { model: 'Wave SoundTouch', moduleType: 'sm2', current: '10.0.11' },
      { model: 'Lifestyle', current: '10.0.11' },
    ]) {
      expect(firmwareGuideMount(ident), ident.model).toContain('data-fwladder=');
    }
    expect(firmwareGuideMount({ model: 'Wave SoundTouch', current: '15.0.20' })).toContain('data-fwguide=');
  });
});
