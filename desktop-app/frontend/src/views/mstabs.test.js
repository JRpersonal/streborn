// The Music services tabs (views/mstabs.js, the rules in musicservices.js):
// one tab per service, a short status on each made from what its section
// already read, and the tab the view opens on. The keyboard, the deep links
// and the layouts in a running app are pinned by
// e2e/specs/desktop-music-services-tabs.spec.mjs.
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { readFileSync, readdirSync } from 'node:fs';
import { setLocale, t } from '../i18n/index.js';
import { srcOf } from '../test/source.js';
import { state } from '../state.js';
import { deezerView } from '../deezer.js';
import {
  MUSIC_SERVICES, defaultService, deezerTabStatus, isMusicService, openMusicService, siriusxmTabStatus,
  spotifyOwnRefused, spotifyTabStatus, usTabStatus,
} from './musicservices.js';
import { panelId, resetServiceTabs, servicePanelOpen, serviceTabsMarkup, tabId } from './mstabs.js';

vi.mock('../api.js', () => ({
  DeezerStatus: vi.fn(), DeezerRecheck: vi.fn(), UnlinkMusicService: vi.fn(),
  DeezerHousehold: vi.fn(), DeezerCopyLogin: vi.fn(), DeezerUseOlderLogin: vi.fn(), DeezerRestoreBackup: vi.fn(),
  BrowserOpenURL: vi.fn(), ClipboardSetText: vi.fn(),
}));
vi.mock('./settings/shared.js', () => ({ confirmFor: vi.fn() }));

setLocale('en');

const BOX = { host: '192.0.2.21', port: 8888, kind: 'STR', name: 'str-192.0.2.21', friendlyName: 'Kitchen' };
const STOCK = { host: '192.0.2.30', port: 8090, kind: 'stock', name: 'Bose' };
const US = (pandora) => ({
  region: { country: 'US' },
  standIn: { us: true, services: [{ type: 'PANDORA', mode: 'us', username: 'user@example.com', registered: true }, { type: 'IHEART', mode: 'us' }] },
  boxSources: pandora ? { PANDORA: pandora } : {},
});
const DE = { region: { country: 'DE' }, standIn: { us: false, optIn: false } };
const words = (st) => (st.key ? t(st.key) : '');

describe('the tab the view opens on', () => {
  const all = (lv) => ({ spotify: 'idle', deezer: 'idle', us: 'idle', siriusxm: 'idle', ...lv });

  it('is the first service the speaker uses, in the tabs\' order', () => {
    expect(defaultService(all({ spotify: 'use', deezer: 'use' }))).toBe('spotify');
    expect(defaultService(all({ deezer: 'use', siriusxm: 'use' }))).toBe('deezer');
    expect(defaultService(all({ us: 'use' }))).toBe('us');
    expect(defaultService(all({ siriusxm: 'use' }))).toBe('siriusxm');
  });

  it('else the first that needs a look, else Spotify', () => {
    expect(defaultService(all({ us: 'attention', deezer: 'attention' }))).toBe('deezer');
    expect(defaultService(all({ us: 'attention' }))).toBe('us');
    expect(defaultService(all({}))).toBe('spotify');
    // In use beats needs a look, wherever it sits.
    expect(defaultService(all({ deezer: 'attention', siriusxm: 'use' }))).toBe('siriusxm');
  });

  it('waits while a service ahead of the first one in use is still being read', () => {
    expect(defaultService({})).toBeNull();
    expect(defaultService({ deezer: 'use' })).toBeNull();
    expect(defaultService({ spotify: 'idle', deezer: 'use' })).toBe('deezer');
    expect(defaultService({ spotify: 'use' })).toBe('spotify');
    // Needs a look waits for every read.
    expect(defaultService({ spotify: 'idle', deezer: 'attention', us: 'idle' })).toBeNull();
    expect(defaultService(null)).toBeNull();
  });

  it('a link that leads to one service opens its tab and keeps it for the session', () => {
    state.musicServicesTab = '';
    openMusicService('siriusxm');
    expect(state.musicServicesTab).toBe('siriusxm');
    openMusicService('nonsense');
    expect(state.musicServicesTab).toBe('siriusxm');
    expect(isMusicService('us')).toBe(true);
    expect(isMusicService('')).toBe(false);
    state.musicServicesTab = '';
  });
});

describe('the status on each tab', () => {
  it('Spotify: the speaker\'s login, a refused account in the warning tone', () => {
    expect(spotifyTabStatus({ state: 'in' }, BOX)).toEqual({ key: 'ui2.spotify.acct.pillIn', level: 'use', tone: 'ok' });
    expect(words(spotifyTabStatus({ state: 'in' }, BOX))).toBe('Logged in');
    expect(spotifyTabStatus({ state: 'saved' }, BOX).level).toBe('use');
    expect(words(spotifyTabStatus({ state: 'none' }, BOX))).toBe('Not logged in');
    expect(spotifyTabStatus({ state: 'none' }, BOX).level).toBe('idle');
    expect(words(spotifyTabStatus({ state: 'offline' }, BOX))).toBe('Offline');
    expect(words(spotifyTabStatus(null, BOX))).toBe('No answer');
    expect(spotifyTabStatus({ state: 'in' }, BOX, true)).toEqual({ key: 'musicServices.tab.refused', level: 'use', tone: 'warn' });
    expect(words(spotifyTabStatus({ state: 'in' }, BOX, true))).toBe('Account refused');
  });

  it('Spotify: "Account refused" only for the logged-in account, not for another blocked one (#2318)', () => {
    const other = { name: '', kind: 'refused', free: false, current: false };
    const login = { name: 'Ben', kind: 'login', free: false, current: false };
    // The logged-in account plays; an older one of the household is refused.
    expect(spotifyOwnRefused({ state: 'in', refused: false, blocked: [other, login] })).toBe(false);
    expect(spotifyTabStatus({ state: 'in' }, BOX, spotifyOwnRefused({ state: 'in', refused: false, blocked: [other] })))
      .toEqual({ key: 'ui2.spotify.acct.pillIn', level: 'use', tone: 'ok' });
    // The logged-in account itself: refused now, or listed as blocked.
    expect(spotifyOwnRefused({ state: 'in', refused: true, blocked: [] })).toBe(true);
    expect(spotifyOwnRefused({ state: 'in', refused: false, blocked: [other, { ...other, current: true }] })).toBe(true);
    expect(spotifyOwnRefused(null)).toBe(false);
    expect(spotifyOwnRefused({ state: 'in' })).toBe(false);
    // Both places that set the tab's status ask this, never the list's length.
    for (const fn of ['spotifyStateFromRows', 'refreshSpotifyState']) {
      const src = srcOf(fn);
      expect(src, fn).toContain('spotifyOwnRefusal(row');
      expect(src, fn).not.toMatch(/blocked\.length\s*>|blocked && row\.blocked\.length/);
    }
  });

  it('Deezer: the words of the card\'s pill', () => {
    const st = (raw) => deezerTabStatus(deezerView(raw), BOX);
    expect(st({ state: 'connected', account: 'user@example.com' })).toEqual({ key: 'deezer.pill.connected', level: 'use', tone: 'ok' });
    expect(words(st({ state: 'not-connected' }))).toBe('Not connected');
    expect(st({ state: 'not-connected' }).level).toBe('idle');
    expect(st({ state: 'failed' })).toMatchObject({ level: 'attention', tone: 'warn' });
    expect(words(deezerTabStatus(null, BOX))).toBe('No answer');
  });

  it('Pandora & iHeartRadio: US only, connected, being set up, sign in again', () => {
    expect(words(usTabStatus(DE, BOX))).toBe('US only');
    expect(usTabStatus(DE, BOX).level).toBe('idle');
    expect(usTabStatus(US({ hasAccount: 'true', status: 'READY' }), BOX)).toEqual({ key: 'musicServices.tab.connected', level: 'use', tone: 'ok' });
    expect(words(usTabStatus(US(null), BOX))).toBe('Being set up');
    expect(usTabStatus(US(null), BOX).level).toBe('use');
    const unlinked = { region: { country: 'US' }, standIn: { us: true, services: [] } };
    expect(words(usTabStatus(unlinked, BOX))).toBe('Not connected');
    const stale = {
      region: { country: 'US' },
      standIn: { us: true, services: [{ type: 'PANDORA', mode: 'us', carriedOver: 'old@example.com' }] },
      boxSources: { PANDORA: { hasAccount: 'true', status: 'ERROR' } },
    };
    expect(usTabStatus(stale, BOX)).toEqual({ key: 'musicServices.tab.signInAgain', level: 'attention', tone: 'warn' });
    expect(words(usTabStatus(null, BOX))).toBe('No answer');
  });

  it('SiriusXM: an own server, else not available', () => {
    expect(words(siriusxmTabStatus('http://192.0.2.10:8765'))).toBe('Own server');
    expect(siriusxmTabStatus('http://192.0.2.10:8765').level).toBe('use');
    expect(words(siriusxmTabStatus(''))).toBe('Not available');
  });

  it('no speaker, or one without ST Reborn: nothing on the per-speaker tabs', () => {
    for (const box of [null, { host: '' }, STOCK]) {
      expect(spotifyTabStatus({ state: 'in' }, box)).toEqual({ key: '', level: 'idle', tone: 'muted' });
      expect(deezerTabStatus(null, box).key).toBe('');
      expect(usTabStatus(DE, box).key).toBe('');
    }
  });

  it('every new word in all 16 languages, translated, without an em dash', () => {
    const dir = new URL('../i18n/bundles/', import.meta.url);
    const bundles = Object.fromEntries(readdirSync(dir).filter((f) => f.endsWith('.json'))
      .map((f) => [f.replace('.json', ''), JSON.parse(readFileSync(new URL(f, dir), 'utf8'))]));
    const keys = Object.keys(bundles.en).filter((k) => k.startsWith('musicServices.tab.'));
    expect(keys.sort()).toEqual(['connected', 'needsPremium', 'noAnswer', 'notConnected', 'ownServer', 'refused', 'settingUp', 'signInAgain', 'usOnly']
      .map((k) => `musicServices.tab.${k}`));
    expect(Object.keys(bundles)).toHaveLength(20);
    for (const [lang, b] of Object.entries(bundles)) {
      for (const k of keys) {
        expect(b[k], `${lang} ${k}`).toBeTruthy();
        expect(b[k], `${lang} ${k}`).not.toContain('—');
        if (lang !== 'en' && k !== 'musicServices.tab.ownServer') expect(b[k], `${lang} ${k}`).not.toBe(bundles.en[k]);
      }
    }
    expect(bundles.de['musicServices.tab.usOnly']).toBe('Nur in den USA');
    expect(bundles.de['musicServices.tab.signInAgain']).toBe('Neu anmelden');
  });
});

describe('the tab row', () => {
  beforeEach(() => resetServiceTabs());

  it('one tab per service, in the sections\' order, the ARIA tabs pattern', () => {
    const html = serviceTabsMarkup();
    expect(html).toMatch(/^<div class="ms-tabs tabrow" role="tablist" id="msTabs" aria-labelledby="msTitle">/);
    const tabs = [...html.matchAll(/<button type="button" role="tab" class="ms-tab tabrow-tab" id="([^"]+)" data-service="([^"]+)" aria-controls="([^"]+)" aria-selected="(true|false)" tabindex="(0|-1)" aria-labelledby="msTabName-\2 msTabState-\2">/g)];
    expect(tabs.map((m) => m[2])).toEqual(MUSIC_SERVICES.map((s) => s.key));
    expect(tabs.map((m) => m[1])).toEqual(MUSIC_SERVICES.map((s) => tabId(s.key)));
    expect(tabs.map((m) => m[3])).toEqual(MUSIC_SERVICES.map((s) => panelId(s.key)));
    // One selected tab, Spotify to start with, and only it in the Tab order.
    expect(tabs.filter((m) => m[4] === 'true').map((m) => m[2])).toEqual(['spotify']);
    expect(tabs.filter((m) => m[5] === '0').map((m) => m[2])).toEqual(['spotify']);
    // The names, Deezer with its Beta pill.
    expect(html).toContain('>Spotify</span>');
    expect(html).toContain('Pandora &amp; iHeartRadio');
    expect(html).toMatch(/Deezer <span class="beta-pill"[^>]*>Beta<\/span>/);
  });

  it('a panel per service, labelled by its tab, only the shown one visible', () => {
    expect(servicePanelOpen('spotify')).toBe('<div class="ms-panel" role="tabpanel" id="msPanel-spotify" data-service="spotify" aria-labelledby="msTab-spotify" tabindex="0">');
    expect(servicePanelOpen('deezer')).toMatch(/ hidden>$/);
  });

  it('the view wraps every section in its panel, in the tabs\' order', () => {
    const view = srcOf('renderSpotifyAlpha');
    expect(view).toContain('<h2 id="msTitle">');
    const at = (s) => view.indexOf(s);
    expect(at('serviceTabsMarkup()')).toBeLessThan(at("servicePanelOpen('spotify')"));
    expect(at("servicePanelOpen('spotify')")).toBeLessThan(at('id="msSpotify"'));
    expect(at('id="msSpotify"')).toBeLessThan(at("servicePanelOpen('deezer')"));
    expect(at("servicePanelOpen('deezer')")).toBeLessThan(at('deezerCardMarkup()'));
    expect(at('deezerCardMarkup()')).toBeLessThan(at("servicePanelOpen('us')"));
    expect(at("servicePanelOpen('us')")).toBeLessThan(at('usServicesCardMarkup()'));
    expect(at('usServicesCardMarkup()')).toBeLessThan(at("servicePanelOpen('siriusxm')"));
    expect(at("servicePanelOpen('siriusxm')")).toBeLessThan(at('id="msSiriusxm"'));
  });

  it('the links that lead to one service open its tab', () => {
    expect(srcOf('openServerSetup')).toMatch(/openMusicService\('siriusxm'\);\s*deps\.switchView\('spotify'\)/);
    expect(srcOf('openUSServicesSection')).toContain("selectService('us', { chosen: true })");
  });
});
