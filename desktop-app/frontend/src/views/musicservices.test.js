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
  MUSIC_SERVICES, SIRIUSXM_VOTE_URL, deezerStateLine, noSpeakerLine, spotifyPlayOpen, spotifyStateLine, usSectionOpen, usStateLine,
} from './musicservices.js';
import { deezerView } from '../deezer.js';
import { qualityUnits } from '../spotifyquality.js';
import { accountRow } from './spotifyui2model.js';

vi.mock('../api.js', () => ({
  DeezerStatus: vi.fn(), DeezerRecheck: vi.fn(), UnlinkMusicService: vi.fn(),
  DeezerHousehold: vi.fn(), DeezerCopyLogin: vi.fn(), DeezerUseOlderLogin: vi.fn(), DeezerRestoreBackup: vi.fn(),
  BrowserOpenURL: vi.fn(), ClipboardSetText: vi.fn(),
  USServicesStatus: vi.fn(), SetUSServicesOptIn: vi.fn(), LinkMusicService: vi.fn(),
}));
vi.mock('./settings/shared.js', () => ({ confirmFor: vi.fn() }));

const { deezerCardMarkup, homeNames, speakerName } = await import('./deezercard.js');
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
// A fold's summary as the template spells it, by its i18n key.
const summaryOf = (key) => ['<summary>$', `{escapeHtml(t('${key}'))}</summary>`].join('');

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

  it('in all 16 languages, translated, never the old name', () => {
    expect(Object.keys(bundles)).toHaveLength(21);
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
    const spotify = view.slice(view.indexOf('id="msSpotify"'), view.indexOf("servicePanelOpen('deezer')"));
    for (const id of ['spotifyUi2Markup()', 'id="spotifyPresetsTwice"', 'id="spotifyKeyNotes"', 'id="spotifyQualityList"',
      'id="spotifySyncBtn"', "t('spotify.thumbsTitle')", 'id="spotifyRemoteSkip"', 'id="spotifyIssueLink"']) {
      expect(spotify, id).toContain(id);
    }
    // ...and nothing of another service.
    expect(spotify).not.toMatch(/deezer|usServices|siriusxm/i);
    const from = view.indexOf('id="msSiriusxm"');
    const sirius = view.slice(from, view.indexOf('</section>', from));
    expect(sirius).toContain('id="siriusxmVoteLink"');
    expect(sirius).not.toMatch(/spotify\.|deezer|usServices/);
  });

  it('folds the Spotify how-to texts, and only those', () => {
    const view = srcOf('renderSpotifyAlpha');
    const spotify = view.slice(view.indexOf('id="msSpotify"'), view.indexOf(DEEZER_CALL));
    // fold is the markup of one <details> by its id, summary included.
    const fold = (id) => {
      const from = spotify.indexOf(`<details class="sp-details" id="${id}">`);
      expect(from, id).toBeGreaterThan(-1);
      return spotify.slice(from, spotify.indexOf('</details>', from));
    };
    const play = fold('spotifyPlayFold');
    expect(play).toContain(summaryOf('spotify.playTitle'));
    for (const k of ["t('spotify.nativeStep1')", "t('spotify.nativeStep3')", "t('spotify.dualConnectNote')"]) {
      expect(play, k).toContain(k);
    }
    const presets = fold('spotifyPresetsFold');
    // In UI 2.0 the card at the top says how, and the fold is about Spotify keys.
    expect(presets).toContain("t(shell2Mounted() ? 'ui2.spotify.keyNotes' : 'spotify.presetsTitle'))}</summary>");
    for (const k of ["t('spotify.presetsIntro')", "t('spotify.presetsNeedTitle')", "t('spotify.presetsStep3')", 'id="spotifyPresetsTwice"',
      "t('spotify.presetsKeeps')", "t('spotify.accountSwitchNote')", "t('spotify.keyDisplayNote')"]) {
      expect(presets, k).toContain(k);
    }
    // These two are the only folds: "What works" and "Good to know" are gone,
    // their notes sit where they apply (Jens, 2026-12-06).
    expect(spotify.match(/<details/g)).toHaveLength(2);
    expect(spotify).not.toMatch(/spotify\.(works|limit|notesTitle|versionNote|updateLink|nativeNote)/);
    expect(spotify).not.toContain('spotifyUpdateLink');
    // The remote's skip keys sit with the thumbs keys.
    const tools = spotify.slice(spotify.indexOf("t('spotify.thumbsTitle')"));
    expect(tools).toContain("t('spotify.remoteSkip')");
    // What people act on is not folded: the cards, quality, the login copy,
    // the thumbs keys.
    for (const k of ['spotifyUi2Markup()', 'id="spotifyQualityList"', 'id="spotifySyncBtn"', "t('spotify.thumbsTitle')"]) {
      expect(play + presets, k).not.toContain(k);
      expect(spotify, k).toContain(k);
    }
    // Starts folded in the markup; the speaker's login decides afterwards.
    expect(spotify).not.toMatch(/<details[^>]*\sopen/);
  });

  it('opens Play from Spotify only for a speaker without a Spotify login', () => {
    expect(spotifyPlayOpen({ state: 'none' })).toBe(true);
    for (const st of ['in', 'saved', 'offline', 'unknown']) expect(spotifyPlayOpen({ state: st }), st).toBe(false);
    expect(spotifyPlayOpen(null)).toBe(false);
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
    expect(spotifyStateLine({ state: 'saved', account: '' }, BOX, t)).toBe('Kitchen: Has an account');
    // A state, not the confirmation of a login just saved (#1587).
    expect(spotifyStateLine({ state: 'saved', account: 'user@example.com' }, BOX, t)).toBe('Kitchen: user@example.com');
    expect(spotifyStateLine({ state: 'none' }, BOX, t)).toBe('Kitchen: Not logged in');
    expect(spotifyStateLine({ state: 'offline' }, BOX, t)).toBe('Kitchen: Offline');
    expect(spotifyStateLine(null, BOX, t)).toBe('Kitchen did not answer.');
  });

  // Discussion #1077: the Spotify page said Premium or Free for a login, the
  // Music services heading did not, so a Free account looked like any other.
  it('name the plan of a login, Premium or Free, the way the accounts list does', () => {
    expect(spotifyStateLine({ state: 'in', account: '', plan: 'premium' }, BOX, t)).toBe('Kitchen: Logged in · Premium');
    expect(spotifyStateLine({ state: 'in', account: 'user@example.com', plan: 'free' }, BOX, t)).toBe('Kitchen: Logged in as user@example.com · Free');
    expect(spotifyStateLine({ state: 'saved', account: '', plan: 'premium' }, BOX, t)).toBe('Kitchen: Has an account · Premium');
    expect(spotifyStateLine({ state: 'saved', account: 'user@example.com', plan: 'free' }, BOX, t)).toBe('Kitchen: user@example.com · Free');
    // Unknown plan: nothing added.
    expect(spotifyStateLine({ state: 'in', account: '', plan: '' }, BOX, t)).toBe('Kitchen: Logged in');
    // No login, no plan, whatever the row carries.
    expect(spotifyStateLine({ state: 'none', plan: 'premium' }, BOX, t)).toBe('Kitchen: Not logged in');
    expect(spotifyStateLine({ state: 'offline', plan: 'free' }, BOX, t)).toBe('Kitchen: Offline');
  });

  it('take the plan from the speaker\'s answer', () => {
    const row = accountRow(BOX, { account: 'a1b2c3d4e5f6a7b8c9d0e1f2a3', canRecall: true, product: 'premium', accountNames: {} }, {});
    expect(row.plan).toBe('premium');
    expect(spotifyStateLine(row, BOX, t)).toMatch(/ · Premium$/);
  });

  it('say the plan in German too', () => {
    setLocale('de');
    try {
      expect(spotifyStateLine({ state: 'in', account: '', plan: 'premium' }, BOX, t)).toBe('Kitchen: Angemeldet · Premium');
      expect(spotifyStateLine({ state: 'in', account: '', plan: 'free' }, BOX, t)).toBe('Kitchen: Angemeldet · Free');
    } finally {
      setLocale('en');
    }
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

// Jens, 2026-12-06: the Spotify line read "str-192.168.178.35: Signed in as ..."
// where the sidebar said "Schlafzimmer". The agent name is "str-<ip>" on most
// speakers; the friendly name is what the person gave the speaker.
describe('the heading lines name the speaker as the rest of the app does', () => {
  const tr = (k, p) => `${k}:${JSON.stringify(p || {})}`;
  const box = { host: '192.0.2.35', port: 8888, kind: 'STR', name: 'str-192.0.2.35', friendlyName: 'Schlafzimmer' };
  it('friendly name, never the str-<ip> agent name', () => {
    const line = spotifyStateLine({ state: 'in', account: 'someone' }, box, tr);
    expect(line).toContain('Schlafzimmer');
    expect(line).not.toContain('str-192.0.2.35');
  });
  it('falls back to the agent name and then the address', () => {
    expect(spotifyStateLine({ state: 'none' }, { ...box, friendlyName: '' }, tr)).toContain('str-192.0.2.35');
    expect(spotifyStateLine({ state: 'none' }, { host: '192.0.2.9', kind: 'STR' }, tr)).toContain('192.0.2.9');
  });
});

// Jens, 2026-12-06: the Deezer card said "Lautsprecher: str-192.168.178.21".
// The agent name is "str-<ip>" on most speakers; every name on the page is
// the one the rest of the app shows (boxes.js labelOf).
describe('the page names a speaker by its own name, never str-<ip>', () => {
  const box = { host: '192.0.2.21', port: 8888, kind: 'STR', name: 'str-192.0.2.21', friendlyName: 'Kitchen' };

  it('the Deezer card', () => {
    expect(speakerName(box)).toBe('Kitchen');
    expect(t('deezer.speaker', { name: speakerName(box) })).not.toContain('str-');
    expect(speakerName({ host: '192.0.2.9' })).toBe('192.0.2.9');
  });

  it('the Deezer list of the home\'s speakers, where the app knows the speaker', () => {
    const hh = { rows: [{ id: '', name: 'str-192.0.2.21', self: true }, { id: '192.0.2.22', name: 'str-192.0.2.22' }, { id: '192.0.2.99', name: 'Garage' }], canCopy: 0 };
    const boxes = [box, { host: '192.0.2.22', port: 8888, name: 'str-192.0.2.22', friendlyName: 'Bedroom' }];
    expect(homeNames(hh, box, boxes).rows.map((r) => r.name)).toEqual(['Kitchen', 'Bedroom', 'Garage']);
    expect(homeNames(null, box, boxes)).toBeNull();
  });

  it('the Spotify accounts list and the quality rows', () => {
    expect(accountRow(box, null, {}, '').name).toBe('Kitchen');
    expect(qualityUnits([box], () => null)[0].name).toBe('Kitchen');
  });
});
