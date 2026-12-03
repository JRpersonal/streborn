// The Music services view (the tab once called "Spotify & Deezer"): one
// section per service, each opening with the service's name and one line on
// where it stands, and only that service's controls inside it. The DOM
// placement in a running app is pinned by e2e/specs/desktop-music-services.spec.mjs;
// this file pins the heading lines, the markup of each section and the tab's
// name in every language.
import { describe, it, expect, vi } from 'vitest';
import { readFileSync, readdirSync } from 'node:fs';
import { setLocale, t } from '../i18n/index.js';
import { srcOf } from '../test/source.js';
import {
  MUSIC_SERVICES, SIRIUSXM_VOTE_URL, deezerStateLine, noSpeakerLine, spotifyStateLine, usSectionOpen, usStateLine,
} from './musicservices.js';
import { deezerView } from '../deezer.js';

vi.mock('../api.js', () => ({
  DeezerStatus: vi.fn(), DeezerRecheck: vi.fn(), UnlinkMusicService: vi.fn(),
  DeezerHousehold: vi.fn(), DeezerCopyLogin: vi.fn(), DeezerUseOlderLogin: vi.fn(), DeezerRestoreBackup: vi.fn(),
  BrowserOpenURL: vi.fn(), ClipboardSetText: vi.fn(),
  USServicesStatus: vi.fn(), SetUSServicesOptIn: vi.fn(), LinkMusicService: vi.fn(),
}));
vi.mock('./settings/shared.js', () => ({ confirmFor: vi.fn() }));

const { deezerCardMarkup } = await import('./deezercard.js');
const { usServicesCardMarkup } = await import('./usservicescard.js');

setLocale('en');

const BOX = { host: '192.0.2.10', port: 8888, name: 'Kitchen' };
const US = {
  region: { country: 'US' },
  standIn: { us: true, services: [{ type: 'PANDORA', mode: 'us', username: 'user@example.com', registered: true }, { type: 'IHEART', mode: 'us' }] },
  boxSources: { PANDORA: { hasAccount: 'true', status: 'READY' } },
};
const DE = { region: { country: 'DE' }, standIn: { us: false, optIn: false } };

// after is the markup from an element's opening tag (found by its id) to
// the end of the template: what the section holds.
const after = (html, id) => html.slice(html.indexOf(`id="${id}"`));
// The template's calls into the Deezer and Pandora & iHeartRadio markup, as
// they stand in the source (spelt in parts, so no plain string looks like a
// template).
const DEEZER_CALL = ['$', '{deezerCardMarkup()}'].join('');
const US_CALL = ['$', '{usServicesCardMarkup()}'].join('');

describe('the tab is called Music services', () => {
  const dir = new URL('../i18n/bundles/', import.meta.url);
  const bundles = Object.fromEntries(readdirSync(dir).filter((f) => f.endsWith('.json'))
    .map((f) => [f.replace('.json', ''), JSON.parse(readFileSync(new URL(f, dir), 'utf8'))]));

  it('in English and German', () => {
    expect(bundles.en['nav.spotify']).toBe('Music services');
    expect(bundles.de['nav.spotify']).toBe('Musikdienste');
    expect(bundles.en['ui2.feedback.openSpotify']).toBe('Open Music services');
    expect(bundles.de['ui2.feedback.openSpotify']).toBe('Musikdienste öffnen');
    expect(bundles.en['musicServices.title']).toBe(bundles.en['nav.spotify']);
  });

  it('in all 14 languages, translated, never the old name', () => {
    expect(Object.keys(bundles)).toHaveLength(14);
    for (const [lang, b] of Object.entries(bundles)) {
      for (const k of ['nav.spotify', 'ui2.feedback.openSpotify', 'musicServices.title']) {
        expect(b[k], `${lang} ${k}`).toBeTruthy();
        expect(b[k], `${lang} ${k}`).not.toContain('Deezer');
      }
      expect(b['musicServices.title'], lang).toBe(b['nav.spotify']);
      if (lang !== 'en') expect(b['nav.spotify'], lang).not.toBe(bundles.en['nav.spotify']);
    }
  });

  it('has every new string in every language, without an em dash', () => {
    const keys = Object.keys(bundles.en).filter((k) => k.startsWith('musicServices.'));
    expect(keys.length).toBeGreaterThan(10);
    for (const [lang, b] of Object.entries(bundles)) {
      for (const k of [...keys, 'pandora.notLinked']) {
        expect(b[k], `${lang} ${k}`).toBeTruthy();
        expect(b[k], `${lang} ${k}`).not.toContain('—');
        // Placeholders survive the translation.
        for (const p of bundles.en[k].match(/\{\{\w+\}\}/g) || []) expect(b[k], `${lang} ${k}`).toContain(p);
      }
    }
    expect(bundles.de['musicServices.usMoved']).toContain('du');
    expect(bundles.de['musicServices.siriusxm.state']).toBe('Nicht verfügbar');
  });
});

describe('every service has a section of its own, in the agreed order', () => {
  it('Spotify, Deezer, Pandora & iHeartRadio, SiriusXM', () => {
    expect(MUSIC_SERVICES.map((s) => s.key)).toEqual(['spotify', 'deezer', 'us', 'siriusxm']);
    const view = srcOf('renderSpotifyAlpha');
    const at = (mark) => view.indexOf(mark);
    expect(at('id="msSpotify"')).toBeGreaterThan(-1);
    expect(at('id="msSpotify"')).toBeLessThan(at(DEEZER_CALL));
    expect(at(DEEZER_CALL)).toBeLessThan(at(US_CALL));
    expect(at(US_CALL)).toBeLessThan(at('id="msSiriusxm"'));
  });

  it('keeps every Spotify control inside the Spotify section', () => {
    const view = srcOf('renderSpotifyAlpha');
    const spotify = view.slice(view.indexOf('id="msSpotify"'), view.indexOf(DEEZER_CALL));
    for (const id of ['spotifyUi2Markup()', 'id="spotifyUpdateLink"', 'id="spotifyPresetsTwice"', 'id="spotifyQualityList"',
      'id="spotifySyncBtn"', "t('spotify.thumbsTitle')", "t('spotify.worksTitle')", "t('spotify.notesTitle')", 'id="spotifyIssueLink"']) {
      expect(spotify, id).toContain(id);
    }
    // ...and nothing of another service.
    expect(spotify).not.toMatch(/deezer|usServices|siriusxm/i);
    const from = view.indexOf('id="msSiriusxm"');
    const sirius = view.slice(from, view.indexOf('</section>', from));
    expect(sirius).toContain('id="siriusxmVoteLink"');
    expect(sirius).not.toMatch(/spotify\.|deezer|usServices/);
  });

  it('puts the whole Deezer card, vote box included, under the Deezer heading', () => {
    const html = deezerCardMarkup();
    expect(html.startsWith('<section class="ms-service" id="msDeezer"')).toBe(true);
    const inner = after(html, 'msDeezer');
    expect(inner.indexOf('id="deezerCardTitle"')).toBeLessThan(inner.indexOf('id="deezerState"'));
    expect(inner.indexOf('id="deezerState"')).toBeLessThan(inner.indexOf('id="deezerCard"'));
    expect(inner).toContain('id="deezerCardBody"');
    expect(html.trim().endsWith('</section>')).toBe(true);
    expect(html).not.toMatch(/spotify|usServices/i);
  });

  it('gives Pandora & iHeartRadio one section with its form inside', () => {
    const html = usServicesCardMarkup();
    expect(html.startsWith('<details class="ms-service ms-fold" id="usServicesSection"')).toBe(true);
    const summary = html.slice(html.indexOf('<summary'), html.indexOf('</summary>'));
    expect(summary).toContain('Pandora &amp; iHeartRadio');
    expect(summary).toContain('id="usServicesState"');
    const body = html.slice(html.indexOf('</summary>'));
    for (const id of ['usServicesBody', 'usServicesMsg']) expect(body).toContain(`id="${id}"`);
    expect(html.trim().endsWith('</details>')).toBe(true);
  });

  it('leaves Speaker settings one line that leads there, and no form', () => {
    const info = srcOf('renderInfoSections');
    expect(info).toContain('id="usServicesMovedLink"');
    expect(info).not.toContain('usServicesBody');
    const wire = srcOf('wireInfoSections');
    expect(wire).toContain("deps.switchView('spotify')");
    expect(wire).toContain('openUSServicesSection()');
  });

  it('sends the SiriusXM vote to discussion #997', () => {
    expect(SIRIUSXM_VOTE_URL).toBe('https://github.com/JRpersonal/streborn/discussions/997');
  });
});

describe('the heading lines', () => {
  it('ask for a speaker, or say it has no ST Reborn', () => {
    expect(noSpeakerLine(null)).toEqual(['musicServices.pickSpeaker', {}]);
    expect(noSpeakerLine({ host: BOX.host, kind: 'stock', name: 'Kitchen' })).toEqual(['musicServices.needsStr', { name: 'Kitchen' }]);
    expect(noSpeakerLine(BOX)).toBeNull();
    expect(spotifyStateLine(null, null, t)).toBe(t('musicServices.pickSpeaker'));
  });

  it('name the Spotify login of the selected speaker', () => {
    expect(spotifyStateLine({ state: 'in', account: 'user@example.com' }, BOX, t)).toBe('Kitchen: Logged in as user@example.com');
    expect(spotifyStateLine({ state: 'saved', account: '' }, BOX, t)).toBe('Kitchen: Login saved');
    expect(spotifyStateLine({ state: 'none' }, BOX, t)).toBe('Kitchen: Not logged in');
    expect(spotifyStateLine({ state: 'offline' }, BOX, t)).toBe('Kitchen: Offline');
    expect(spotifyStateLine(null, BOX, t)).toBe('Kitchen did not answer.');
  });

  it('say where Deezer stands', () => {
    expect(deezerStateLine(deezerView({ state: 'connected', account: 'user@example.com' }), BOX, t)).toBe('Kitchen: Connected as user@example.com');
    expect(deezerStateLine(deezerView({ state: 'not-connected' }), BOX, t)).toBe('Kitchen: Not connected');
    expect(deezerStateLine(null, BOX, t)).toBe('Kitchen did not answer.');
  });

  it('say where Pandora and iHeartRadio stand, and fold outside the US', () => {
    expect(usStateLine(US, BOX, t)).toBe('Kitchen: Pandora connected as user@example.com, iHeartRadio not connected');
    expect(usStateLine(DE, BOX, t)).toBe('Kitchen: off outside the US');
    expect(usStateLine(null, BOX, t)).toBe('Kitchen did not answer.');
    expect(usSectionOpen(US)).toBe(true);
    expect(usSectionOpen(DE)).toBe(false);
    expect(usSectionOpen({ ...DE, standIn: { us: false, optIn: true } })).toBe(true);
  });
});
