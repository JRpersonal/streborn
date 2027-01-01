import { describe, expect, it } from 'vitest';
import { readFileSync } from 'node:fs';
import { BASE_URL_KEY, STREAM_SOURCE_SERVICE, streamSourceAddressOK, streamSourceTitle } from './streamsource.js';
import { siriusxmStateKey } from './musicservices.js';

const src = readFileSync(new URL('./streamsource.js', import.meta.url), 'utf8');
const fnSrc = (name) => {
  const from = src.indexOf(`function ${name}(`);
  expect(from, name).toBeGreaterThan(-1);
  const next = src.indexOf('\nfunction ', from + 1);
  const nextExport = src.indexOf('\nexport function ', from + 1);
  const ends = [next, nextExport].filter((i) => i > -1);
  return src.slice(from, ends.length ? Math.min(...ends) : undefined);
};
const bundleDir = new URL('../i18n/bundles/', import.meta.url);
const LANGS = ['ar', 'de', 'en', 'es', 'fr', 'it', 'ja', 'lt', 'lv', 'nl', 'pl', 'cs', 'tr', 'uk', 'zh-Hant', 'zh-Hans', 'pt-BR', 'sv', 'da', 'nb', 'fi'];
const bundles = Object.fromEntries(LANGS.map((l) => [l, JSON.parse(readFileSync(new URL(`${l}.json`, bundleDir), 'utf8'))]));

describe('stream source address', () => {
  it('takes what the Go side takes', () => {
    expect(streamSourceAddressOK('http://192.0.2.10:8765')).toBe(true);
    expect(streamSourceAddressOK(' https://example.com/api/ ')).toBe(true);
  });
  it('refuses a station name typed into the server field, in the app language', () => {
    for (const bad of ['Christmas', '192.0.2.10:8765', 'ftp://192.0.2.10', 'http://u:p@192.0.2.10', 'http://192.0.2.10/?q=1', 'http://192.0.2.10/#x', '']) {
      expect(streamSourceAddressOK(bad)).toBe(false);
    }
    expect(src).toContain("setSetupMessage(t('streamSource.badURL'), 'error');");
    expect(src).toContain("setSetupMessage(t('streamSource.failed', { url }), 'error');");
    expect(src).toContain("sourceState.error = t('streamSource.failed', { url });");
    expect(src).not.toMatch(/(error|Message)\(?\s*=?\s*String\(e\)/);
  });
  it('keeps the address under the key it always had, so nobody sets it up again', () => {
    expect(BASE_URL_KEY).toBe('str.streamSourceBaseURL');
  });
});

describe('set up in Music services, SiriusXM section', () => {
  it('saves only an address whose server answers with its stations', () => {
    const save = fnSrc('saveServer');
    const asked = save.indexOf('await StreamSourceStations(url)');
    expect(asked).toBeGreaterThan(-1);
    expect(save.indexOf('saveBaseURL(url)')).toBeGreaterThan(asked);
    // A wrong address never reaches the server, and is never saved.
    expect(save.indexOf("t('streamSource.badURL')")).toBeLessThan(asked);
    expect(save.slice(save.indexOf('catch'), save.indexOf('finally'))).not.toContain('saveBaseURL');
  });
  it('an emptied field forgets the server instead of asking it', () => {
    const save = fnSrc('saveServer');
    expect(save).toMatch(/if \(!url\) \{ removeServer\(\); return; \}/);
    expect(fnSrc('removeServer')).toContain("saveBaseURL('')");
  });
  it('every change updates the heading line and the radio fold at once', () => {
    const after = fnSrc('afterAddressChange');
    expect(after).toContain('siriusxmStateKey(url)');
    expect(after).toContain('syncStreamSourcePanel()');
    expect(fnSrc('saveServer')).toContain('afterAddressChange()');
    expect(fnSrc('removeServer')).toContain('afterAddressChange()');
  });
  it('the heading names the own server once one is set up', () => {
    expect(siriusxmStateKey('')).toBe('musicServices.siriusxm.state');
    expect(siriusxmStateKey('http://192.0.2.10:8765')).toBe('musicServices.siriusxm.stateServer');
  });
  it('the field sits in the SiriusXM section, in both layouts', () => {
    const view = readFileSync(new URL('./spotify.js', import.meta.url), 'utf8');
    const from = view.indexOf('id="msSiriusxm"');
    const section = view.slice(from, view.indexOf('</section>', from));
    expect(section).toContain('streamServerSetupMarkup()');
    expect(section).toContain('id="msSiriusxmState"');
    expect(view).toContain('wireStreamServerSetup();');
    // Not behind a UI 2.0 switch.
    expect(section).not.toContain('shell2Mounted');
  });
});

describe('radio search fold', () => {
  it('is named after the service it browses, SiriusXM', () => {
    expect(STREAM_SOURCE_SERVICE).toBe('SiriusXM');
    const tr = (k, p) => `${k}:${JSON.stringify(p)}`;
    expect(streamSourceTitle(tr)).toBe('streamSource.browseTitle:{"service":"SiriusXM"}');
    expect(bundles.en['streamSource.browseTitle'].replace('{{service}}', 'SiriusXM')).toBe('SiriusXM (server in your network)');
  });
  it('is drawn hidden while no address is saved', () => {
    const markup = fnSrc('streamSourcePanelMarkup');
    expect(markup).toContain("const on = !!savedBaseURL();");
    expect(markup).toContain("on ? '' : ' hidden'");
    expect(markup).toContain('id="streamSourceDetails"');
    const music = readFileSync(new URL('./music/markup.js', import.meta.url), 'utf8');
    expect(music).toContain('streamSourcePanelMarkup()');
    expect(music).not.toContain("t('streamSource.title')");
  });
  it('shows or hides itself after a change, and drops a list read from another address', () => {
    const sync = fnSrc('syncStreamSourcePanel');
    expect(sync).toContain("details.classList.toggle('hidden', !url);");
    expect(sync).toContain('sourceState.loadedFor !== url');
  });
  it('browses only: no address field in the radio search', () => {
    const render = fnSrc('renderStreamSource');
    expect(render).not.toMatch(/<input/);
    expect(render).toContain('stream-source-play');
    expect(render).toContain('id="streamSourceChange"');
  });
});

describe('strings', () => {
  const NEW = ['streamSource.browseTitle', 'streamSource.changeIn', 'streamSource.empty', 'streamSource.badURL',
    'musicServices.siriusxm.stateServer', 'musicServices.siriusxm.serverTitle', 'musicServices.siriusxm.serverIntro',
    'musicServices.siriusxm.save', 'musicServices.siriusxm.remove', 'musicServices.siriusxm.checking',
    'musicServices.siriusxm.saved', 'musicServices.siriusxm.removed'];
  it('are in all 14 languages, translated, placeholders kept, without a dash', () => {
    for (const [lang, b] of Object.entries(bundles)) {
      for (const k of NEW) {
        expect(b[k], `${lang} ${k}`).toBeTruthy();
        expect(b[k], `${lang} ${k}`).not.toMatch(/[–—]/);
        for (const p of bundles.en[k].match(/\{\{\w+\}\}/g) || []) expect(b[k], `${lang} ${k}`).toContain(p);
        if (lang !== 'en' && !['musicServices.siriusxm.remove'].includes(k)) expect(b[k], `${lang} ${k}`).not.toBe(bundles.en[k]);
      }
      for (const gone of ['streamSource.title', 'streamSource.lead', 'streamSource.connect']) expect(b[gone], `${lang} ${gone}`).toBeUndefined();
    }
  });
  it('German says du, with real umlauts', () => {
    const de = bundles.de;
    expect(de['musicServices.siriusxm.serverIntro']).toMatch(/\bdu\b/i);
    expect(de['musicServices.siriusxm.serverIntro']).not.toMatch(/\bSie\b|\bIhr/);
    expect(de['musicServices.siriusxm.save']).toBe('Speichern und prüfen');
    expect(de['streamSource.changeIn']).toContain('ändern');
    for (const k of NEW) expect(de[k], k).not.toMatch(/ae|oe|ue/i);
  });
});
