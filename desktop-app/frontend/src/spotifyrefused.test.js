// The short notice that Spotify refuses the speaker's account on (STR) (#1671).
import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  SPOTIFY_SUPPORT_MESSAGE, SPOTIFY_SUPPORT_MESSAGE_MAX, SPOTIFY_SUPPORT_URL, entryNameFromReply,
  refusalFor, refusalFromReply, refusalHelp, refusalHTML, refusalNoticeFor, refusalPanelHTML, refusalSupportFor, refusalText,
  strSpotifyLocation,
} from './spotifyrefused.js';
import { COPIED_MS, refusalSupportAction } from './spotifyrefusedsupport.js';
import { accountRow } from './views/spotifyui2model.js';
import { srcOf } from './test/source.js';
import { tIn } from './i18n/index.js';

const here = dirname(fileURLToPath(import.meta.url));
const LANGS = ['ar', 'de', 'en', 'es', 'fr', 'it', 'ja', 'lt', 'lv', 'nl', 'pl', 'cs', 'tr', 'uk', 'zh-Hant', 'zh-Hans', 'pt-BR', 'sv', 'da', 'nb', 'fi'];
const bundle = (l) => JSON.parse(readFileSync(join(here, 'i18n', 'bundles', `${l}.json`), 'utf8'));

const t = (key, p) => (p ? `${key}|${JSON.stringify(p)}` : key);
const BOX = { host: '192.0.2.10', port: 8888 };
const STR_LOC = 'http://192.0.2.10:8888/spotify/stream.ogg';

describe('refusalFromReply', () => {
  it('says nothing for a speaker Spotify does not refuse', () => {
    expect(refusalFromReply(null)).toBe(null);
    expect(refusalFromReply({ accountRefused: false, audioKeyRefused: false })).toBe(null);
  });

  it('takes the sticky flag and the account name', () => {
    expect(refusalFromReply({ accountRefused: true, accountRefusedName: ' Alex ' })).toEqual({ name: 'Alex', free: false, premium: false, sticky: true, speaker: '' });
    expect(refusalFromReply({ accountRefused: true })).toEqual({ name: '', free: false, premium: false, sticky: true, speaker: '' });
    expect(refusalFromReply({ accountRefused: true, product: 'PREMIUM' })).toEqual({ name: '', free: false, premium: true, sticky: true, speaker: '' });
  });

  it('keeps the name the speaker has in the Spotify app, without (STR) (#2464)', () => {
    expect(refusalFromReply({ accountRefused: true, stereo: { role: 'none', advertise: 'Bose (Grace right) (STR)' } }).speaker).toBe('Bose (Grace right)');
    // A pair's leader advertises the pair.
    expect(entryNameFromReply({ stereo: { role: 'master', pairName: 'Grace pair', advertise: 'Grace pair (STR)' } })).toBe('Grace pair');
    // A follower advertises nothing; an older agent says nothing.
    expect(entryNameFromReply({ stereo: { role: 'follower', advertise: '' } })).toBe('');
    expect(entryNameFromReply({})).toBe('');
    expect(entryNameFromReply(null)).toBe('');
  });

  it('falls back to the short-lived flag of an older agent, without a name', () => {
    expect(refusalFromReply({ audioKeyRefused: true })).toEqual({ name: '', free: false, premium: false, sticky: false, speaker: '' });
  });

  it('tells a free account from a Premium or unknown one', () => {
    expect(refusalFromReply({ accountRefused: true, product: 'free' }).free).toBe(true);
    expect(refusalFromReply({ accountRefused: true, product: 'open' }).free).toBe(true);
    expect(refusalFromReply({ accountRefused: true, premiumRequired: true }).free).toBe(true);
    expect(refusalFromReply({ accountRefused: true, product: 'premium' }).free).toBe(false);
    // The explicit plan wins over a stale flag.
    expect(refusalFromReply({ accountRefused: true, product: 'premium', premiumRequired: true }).free).toBe(false);
    // Unknown is not free: it gets the Premium-refusal words and the test.
    expect(refusalFromReply({ accountRefused: true, premiumRequired: false }).free).toBe(false);
  });
});

describe('refusalHelp', () => {
  it('a Premium or unknown account gets Spotify\'s rule and what still plays', () => {
    expect(refusalHelp({ name: '', free: false }, t)).toEqual({ why: 'spotify.refusedWhy', tryText: 'spotify.refusedTry' });
    expect(refusalHelp(null, t)).toEqual({ why: '', tryText: '' });
  });

  it('a free account gets Premium as the cure, separately', () => {
    expect(refusalText({ name: '', free: true }, t)).toBe('spotify.accountRefusedFree');
    expect(refusalText({ name: 'Alex', free: true }, t)).toBe('spotify.accountRefusedFreeNamed|{"account":"Alex"}');
    expect(refusalHelp({ name: '', free: true }, t)).toEqual({ why: 'spotify.refusedFreeWhy', tryText: 'spotify.refusedFreeTry' });
  });

  it('folds the why and what to do under the notice, escaped', () => {
    const html = refusalHTML({ name: '<b>Alex</b>', free: false }, t);
    expect(html).toContain('<span class="spotify-refused-lead">spotify.accountRefusedNamed|{&quot;account&quot;:&quot;&lt;b&gt;Alex&lt;/b&gt;&quot;}</span>');
    expect(html).toContain('<details class="spotify-refused-more"><summary>spotify.refusedMore</summary>');
    expect(html).toContain('<p class="spotify-refused-why">spotify.refusedWhy</p>');
    expect(html).toContain('<p class="spotify-refused-try">spotify.refusedTry</p>');
    expect(refusalHTML({ name: 'Alex', free: true }, t, { lead: 'own lead' })).toContain('<span class="spotify-refused-lead">own lead</span>');
    expect(refusalHTML(null, t)).toBe('');
  });
});

describe('the words, in every language', () => {
  const keys = [
    'spotify.accountRefused', 'spotify.accountRefusedNamed', 'spotify.accountRefusedFree', 'spotify.accountRefusedFreeNamed',
    'spotify.accountRefusedAt', 'spotify.accountRefusedNamedAt',
    'spotify.refusedMore', 'spotify.refusedWhy', 'spotify.refusedTry', 'spotify.refusedFreeWhy', 'spotify.refusedFreeTry',
  ];
  it('has every key in all 14 bundles', () => {
    for (const l of LANGS) {
      const b = bundle(l);
      for (const k of keys) expect(b[k], `${l} ${k}`).toBeTruthy();
      expect(b['spotify.accountRefusedFreeNamed'], l).toContain('{{account}}');
      expect(b['spotify.accountRefusedNamed'], l).toContain('{{account}}');
      // The forms with the speaker name both of its entries (#2464).
      expect(b['spotify.accountRefusedNamedAt'], l).toContain('{{account}}');
      for (const k of ['spotify.accountRefusedAt', 'spotify.accountRefusedNamedAt']) {
        expect(b[k], `${l} ${k}`).toContain('{{speaker}} (STR)');
        expect(b[k].split('{{speaker}}').length - 1, `${l} ${k}`).toBe(2);
      }
      // What to do and the cure point at the (STR) entry.
      expect(b['spotify.refusedTry'], l).toContain('(STR)');
      expect(b['spotify.refusedFreeTry'], l).toContain('(STR)');
      // Presets keep the account they were saved under and switch back to it,
      // so playing from another Premium account only helps once the Spotify
      // presets are saved again: that step follows the (STR) entry.
      expect(b['spotify.refusedFreeTry'], l).toMatch(/\(STR\).*Spotify/);
      expect(b['spotify.refusedWhy'], l).toContain('Premium');
      expect(b['spotify.refusedFreeWhy'], l).toContain('Premium');
      for (const k of keys) expect(b[k], `${l} ${k}`).not.toMatch(/[–—]| - /);
    }
  });

  it('says it in English the way the evidence supports', () => {
    const en = bundle('en');
    // Spotify's rule, with no claim about the account's age (old accounts
    // were refused too) and no period (Spotify named two, #2267): an account
    // plays only where it played recently, and new ones are not enabled.
    expect(en['spotify.refusedWhy']).toBe("Even with Premium, Spotify only lets an account play on players like (STR) if it played on such players recently. It no longer enables accounts that are new to them. This is Spotify's rule, not a fault of your speaker.");
    expect(en['spotify.refusedWhy']).not.toMatch(/20\d\d|newer|older|year|month/);
    // What still plays, and what does not: the keys.
    expect(en['spotify.refusedTry']).toBe('In the Spotify app, the speaker\'s own entry is the one with just its name, without (STR). Spotify keys on the speaker use the (STR) way, so they stay silent with this account.');
    expect(en['spotify.refusedFreeTry']).toContain('then save your Spotify presets again.');
    // The plainer words of #2464: the Spotify app's list, and the entry
    // without (STR), by its name when the app knows it.
    expect(en['spotify.accountRefused']).toBe("Spotify won't stream this account on (STR). If the Spotify app also lists this speaker without (STR), that entry still plays it.");
    expect(en['spotify.accountRefusedAt']).toBe("Spotify won't stream this account on “{{speaker}} (STR)”. If the Spotify app also lists “{{speaker}}” without (STR), that one still plays it.");
    // A free account is never promised the speaker's own entry.
    for (const k of ['spotify.accountRefusedFree', 'spotify.accountRefusedFreeNamed', 'spotify.refusedFreeWhy', 'spotify.refusedFreeTry']) {
      expect(en[k], k).not.toContain('without (STR)');
    }
  });
});

describe('refusalText', () => {
  it('names the account when the speaker knows it', () => {
    expect(refusalText({ name: 'Alex' }, t)).toBe('spotify.accountRefusedNamed|{"account":"Alex"}');
    expect(refusalText({ name: '' }, t)).toBe('spotify.accountRefused');
    expect(refusalText(null, t)).toBe('');
  });

  it('names the speaker\'s entries when it knows the name (#2464)', () => {
    expect(refusalText({ name: '', speaker: 'Kitchen' }, t)).toBe('spotify.accountRefusedAt|{"speaker":"Kitchen"}');
    expect(refusalText({ name: 'Alex', speaker: 'Kitchen' }, t)).toBe('spotify.accountRefusedNamedAt|{"account":"Alex","speaker":"Kitchen"}');
    // A free account keeps its own words.
    expect(refusalText({ name: '', free: true, speaker: 'Kitchen' }, t)).toBe('spotify.accountRefusedFree');
  });

  it('reads well in English and German', () => {
    const en = (k, p) => tIn('en', k, p);
    expect(refusalText({ name: '', speaker: 'Bose (Grace right)' }, en)).toBe("Spotify won't stream this account on “Bose (Grace right) (STR)”. If the Spotify app also lists “Bose (Grace right)” without (STR), that one still plays it.");
    const de = (k, p) => tIn('de', k, p);
    expect(refusalText({ name: 'Anna', speaker: 'Küche' }, de)).toBe('Spotify sperrt das Konto Anna für „Küche (STR)“. Zeigt die Spotify-App auch „Küche“ ohne (STR), spielt dieser Eintrag es weiterhin.');
  });
});

describe('refusalNoticeFor', () => {
  const base = { currentBox: BOX, nowLocation: STR_LOC, nowBoxSpotify: null, spotifyRefusal: { ...BOX, name: '' } };

  it('shows while the selected speaker plays from STR Spotify', () => {
    expect(refusalNoticeFor(base, t)).toBe('spotify.accountRefused');
  });

  it('stays away from radio and the speaker\'s own Spotify entry', () => {
    expect(refusalNoticeFor({ ...base, nowLocation: 'http://192.0.2.10:8888/stream/2' }, t)).toBe('');
    expect(refusalNoticeFor({ ...base, nowBoxSpotify: { track: 'x' } }, t)).toBe('');
    expect(strSpotifyLocation('/playback/container/abc', null)).toBe(true);
  });

  it('never carries one speaker\'s answer over to another', () => {
    expect(refusalNoticeFor({ ...base, currentBox: { host: '192.0.2.11', port: 8888 } }, t)).toBe('');
    expect(refusalNoticeFor({ ...base, spotifyRefusal: null }, t)).toBe('');
    expect(refusalFor({ ...base, currentBox: { host: '192.0.2.11', port: 8888 } })).toBe(null);
  });

  it('draws the notice with its why, and only rebuilds when the words change', () => {
    const src = srcOf('renderNowPlayingBar');
    expect(src).toContain('const refusal = refusalFor(state);');
    expect(src).toContain('refusalHTML(refusal, t)');
    expect(src).toContain('refusedRow.dataset.sig !== refusedHTML');
  });
});

describe('UI 2.0 accounts row', () => {
  it('marks the speaker whose logged-in account Spotify refuses', () => {
    const r = accountRow({ host: BOX.host, port: BOX.port, name: 'Kitchen' }, { account: 'id1', accountRefused: true, canRecall: true }, {});
    expect(r.refused).toBe(true);
    expect(r.refusal).toEqual({ name: '', free: false, premium: false, sticky: true, speaker: '' });
    const free = accountRow({ host: BOX.host, port: BOX.port, name: 'Kitchen' }, { account: 'id1', accountRefused: true, canRecall: true, product: 'free' }, {});
    expect(free.refusal.free).toBe(true);
    // The selected speaker's notice stands unfolded in the Spotify section, so
    // its account keeps the reason only (what it says: spotifyaccountsmodel.test.js).
    const row = srcOf('acctHTML');
    expect(row).toContain('const saidAbove = !!state.currentBox && a.hosts.includes(state.currentBox.host);');
    expect(row).toContain('helped.length && !saidAbove');
    expect(row).toContain('blockedHelpHTML(helped, t)');
    expect(srcOf('paintAccounts')).toContain('installRefusalSupport()');
    const ok = accountRow({ host: BOX.host, port: BOX.port, name: 'Kitchen' }, { account: 'id1', canRecall: true }, {});
    expect(ok.refused).toBe(false);
  });
});

describe('status poll', () => {
  const src = readFileSync(new URL('./views/music/status.js', import.meta.url), 'utf8');
  it('feeds the notice instead of a one-shot toast', () => {
    expect(src).toContain('refusalFromReply(np)');
    expect(src).not.toContain("t('spotify.audioKeyRefused')");
  });
});

describe('Spotify support, for every refusal that is not a free account\'s', () => {
  const from = (np) => refusalFromReply(np);

  it('asks for the sticky record and the older agent\'s ten-minute flag alike, whatever the plan says', () => {
    expect(refusalSupportFor(from({ accountRefused: true, product: 'premium' }))).toBe(true);
    expect(refusalSupportFor(from({ accountRefused: true, product: 'Premium', accountRefusedName: 'Alex' }))).toBe(true);
    expect(refusalSupportFor(from({ accountRefused: true }))).toBe(true);
    expect(refusalSupportFor(from({ accountRefused: true, product: 'family' }))).toBe(true);
    // The reporter's ST20 (2026-12-06) carried only this flag.
    expect(refusalSupportFor(from({ audioKeyRefused: true }))).toBe(true);
    expect(refusalSupportFor(from({ audioKeyRefused: true, product: 'premium' }))).toBe(true);
  });

  it('never for a free account: Premium is the cure there, not Spotify support', () => {
    expect(refusalSupportFor(from({ accountRefused: true, product: 'free' }))).toBe(false);
    expect(refusalSupportFor(from({ accountRefused: true, product: 'open' }))).toBe(false);
    expect(refusalSupportFor(from({ accountRefused: true, premiumRequired: true }))).toBe(false);
    expect(refusalSupportFor(from({ audioKeyRefused: true, premiumRequired: true }))).toBe(false);
    expect(refusalSupportFor(null)).toBe(false);
  });

  it('carries over into the per-speaker refusal the now-playing area reads', () => {
    const ref = { host: BOX.host, port: BOX.port, ...from({ accountRefused: true, product: 'premium' }) };
    const st = { currentBox: BOX, nowLocation: STR_LOC, nowBoxSpotify: null, spotifyRefusal: ref };
    expect(refusalSupportFor(refusalFor(st))).toBe(true);
  });

  it('puts the request and its two buttons inside the folded help, after the why and what to do', () => {
    const html = refusalHTML(from({ accountRefused: true }), t);
    expect(html).toContain('<p class="spotify-refused-support">spotify.refusedSupport</p>');
    expect(html).toContain('<button type="button" class="btn btn-mini" data-str-refusal="open">spotify.refusedSupportOpen</button>');
    expect(html).toContain('<button type="button" class="btn btn-mini" data-str-refusal="copy">spotify.refusedSupportCopy</button>');
    expect(html.indexOf('spotify-refused-why')).toBeLessThan(html.indexOf('spotify-refused-try'));
    expect(html.indexOf('spotify-refused-try')).toBeLessThan(html.indexOf('spotify-refused-support'));
    expect(html.endsWith('</p></details>')).toBe(true);
    // Deterministic, so the poll's rebuild-on-change never snaps it shut.
    expect(refusalHTML(from({ accountRefused: true }), t)).toBe(html);
    for (const np of [{ accountRefused: true, product: 'free' }, { accountRefused: true, premiumRequired: true }]) {
      const free = refusalHTML(from(np), t);
      expect(free, JSON.stringify(np)).not.toContain('spotify.refusedSupport');
      expect(free, JSON.stringify(np)).not.toContain('data-str-refusal');
    }
  });

  it('a row whose speaker\'s notice stands elsewhere keeps the first line only', () => {
    const html = refusalHTML(from({ accountRefused: true }), t, { lead: 'own lead', fold: false });
    expect(html).toBe('<span class="spotify-refused-lead">own lead</span>');
  });

  it('unfolded for the Music services Spotify section: lead, why, what to do, the request', () => {
    const html = refusalPanelHTML(from({ audioKeyRefused: true }), t);
    expect(html).not.toContain('<details');
    expect(html.startsWith('<p class="spotify-refused-lead"><strong>spotify.accountRefused</strong></p>')).toBe(true);
    expect(html).toContain('<p class="spotify-refused-why">spotify.refusedWhy</p>');
    expect(html).toContain('<p class="spotify-refused-try">spotify.refusedTry</p>');
    expect(html).toContain('data-str-refusal="open"');
    expect(html).toContain('data-str-refusal="copy"');
    const free = refusalPanelHTML(from({ accountRefused: true, product: 'free' }), t);
    expect(free).toContain('spotify.refusedFreeWhy');
    expect(free).not.toContain('data-str-refusal');
    expect(refusalPanelHTML(null, t)).toBe('');
  });

  it('links Spotify\'s contact page', () => {
    expect(SPOTIFY_SUPPORT_URL).toBe('https://support.spotify.com/contact-spotify-support/');
  });

  it('the message for Spotify is short, polite, English and names no period', () => {
    const msg = SPOTIFY_SUPPORT_MESSAGE;
    expect(msg).toContain('librespot');
    expect(msg).toContain('Spotify Connect');
    expect(msg).toContain('Please enable it.');
    expect(msg).not.toMatch(/year|month|[–—]/i);
  });

  it('fits Spotify\'s support chat whole, capitalised, with the error code (#2464)', () => {
    const msg = SPOTIFY_SUPPORT_MESSAGE;
    // The chat cut the old letter at 150 characters: "...shut down t".
    expect(SPOTIFY_SUPPORT_MESSAGE_MAX).toBe(150);
    expect(msg.length).toBeLessThanOrEqual(SPOTIFY_SUPPORT_MESSAGE_MAX);
    expect(msg).not.toContain('\n');
    expect(msg).toMatch(/^[A-Z]/);
    expect(msg).toMatch(/[.!]$/);
    // The code the engine logs for each refused track.
    expect(msg).toContain('error code 1');
    // The phone remote copies the very same words.
    const page = readFileSync(new URL('../../../internal/webui/assets/index.html', import.meta.url), 'utf8');
    expect(page).toContain(`var SP_SUPPORT_MESSAGE = ${JSON.stringify(msg)};`);
  });
});

describe('Spotify support buttons', () => {
  const fakeButton = (action) => {
    const attrs = { 'data-str-refusal': action };
    return { textContent: 'spotify.refusedSupportCopy', getAttribute: (k) => attrs[k] };
  };
  const deps = (copyResult = true) => {
    const d = { opened: [], copied: [], timers: [], t: (k) => k };
    d.open = (url) => d.opened.push(url);
    d.copy = (text) => { d.copied.push(text); return Promise.resolve(copyResult); };
    d.later = (fn, ms) => d.timers.push({ fn, ms });
    return d;
  };
  const flush = () => new Promise((r) => setTimeout(r, 0));

  it('opens the support page', () => {
    const d = deps();
    expect(refusalSupportAction(fakeButton('open'), d)).toBe('open');
    expect(d.opened).toEqual([SPOTIFY_SUPPORT_URL]);
  });

  it('copies the English message and says so on the button for a moment', async () => {
    const d = deps();
    const btn = fakeButton('copy');
    expect(refusalSupportAction(btn, d)).toBe('copy');
    await flush();
    expect(d.copied).toEqual([SPOTIFY_SUPPORT_MESSAGE]);
    expect(btn.textContent).toBe('spotify.refusedSupportCopied');
    expect(d.timers).toHaveLength(1);
    expect(d.timers[0].ms).toBe(COPIED_MS);
    d.timers[0].fn();
    expect(btn.textContent).toBe('spotify.refusedSupportCopy');
  });

  it('says nothing when the clipboard refused the text', async () => {
    const d = deps(false);
    const btn = fakeButton('copy');
    refusalSupportAction(btn, d);
    await flush();
    expect(btn.textContent).toBe('spotify.refusedSupportCopy');
    expect(d.timers).toHaveLength(0);
  });

  it('ignores anything else', () => {
    expect(refusalSupportAction(fakeButton('other'), deps())).toBe('');
    expect(refusalSupportAction(null, deps())).toBe('');
  });

  it('is wired once by delegation wherever the notice is drawn', () => {
    expect(srcOf('renderNowPlayingBar')).toContain('installRefusalSupport()');
    expect(srcOf('paintAccounts')).toContain('installRefusalSupport()');
    expect(srcOf('showRefusal')).toContain('installRefusalSupport()');
    expect(srcOf('installRefusalSupport')).toContain("closest('[data-str-refusal]')");
  });
});

describe('the Spotify support words, in every language', () => {
  const keys = ['spotify.refusedSupport', 'spotify.refusedSupportOpen', 'spotify.refusedSupportCopy', 'spotify.refusedSupportCopied'];

  it('has every key in all 14 bundles, without a dash and without a period', () => {
    for (const l of LANGS) {
      const b = bundle(l);
      for (const k of keys) {
        expect(typeof b[k], `${l} ${k}`).toBe('string');
        expect(b[k].trim(), `${l} ${k}`).not.toBe('');
        expect(b[k], `${l} ${k}`).not.toMatch(/[–—]| - /);
      }
      // No fixed period: Spotify's own answers said one year and three
      // months (discussion #2267), so any number can be wrong or go stale.
      // (refusedWhy is checked in English and German below: its "play"
      // trips the Turkish "ay" in this net.)
      for (const k of ['spotify.refusedSupport']) {
        expect(b[k], `${l} ${k}`).not.toMatch(/year|month|Jahr|Monat|jaar|maand|année|mois|año|meses?\b|\banno\b|\bmesi\b|rok|miesi|yıl|ay\b|العام|سنة|شهر|年|月|metai|metus|mėnes|gad[aiu]|mēneš|рік|року|місяц/i);
      }
      // The message for Spotify is English and not a bundle string.
      expect(b['spotify.refusedSupportMessage'], l).toBeUndefined();
    }
  });

  it('says it in English and German as agreed', () => {
    expect(bundle('en')['spotify.refusedSupport']).toBe('Only Spotify can lift this. Tell Spotify support, and the more people report it, the likelier they act.');
    expect(bundle('de')['spotify.refusedSupport']).toBe('Aufheben kann das nur Spotify. Sag es dem Spotify-Support, je mehr Leute es melden, desto eher handelt Spotify.');
    expect(bundle('de')['spotify.refusedWhy']).toContain('in letzter Zeit');
    expect(bundle('de')['spotify.refusedWhy']).not.toMatch(/Jahr|Monat/);
    expect(bundle('de')['spotify.refusedTry']).toContain('ohne (STR)');
  });
});
