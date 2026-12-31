// The mobile app beta invitation (mobileapp.js): the switch, the tab, the
// one-time card. Nothing may show until the switch says so, and every link
// must be the store link it claims to be.
import { describe, expect, it, beforeEach, vi } from 'vitest';
import {
  normalizeMobileBeta, isOpen, mobileAppTabLabel, mobileAppViewHTML, mobileAppCardHTML, stepText,
  mobileAppNews, cardWanted, cardClosed, closeCard, CARD_CLOSED_KEYS, DEFAULT_FEEDBACK, TESTFLIGHT_APP,
} from './mobileapp.js';
import { t } from './i18n/index.js';
import en from './i18n/bundles/en.json';
import de from './i18n/bundles/de.json';
import * as fs from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';

const TF = 'https://testflight.apple.com/join/AbCdEf12';
const GRP = 'https://groups.google.com/g/st-reborn-beta';
const OPT = 'https://play.google.com/apps/testing/de.streborn.app';
const FB = 'https://github.com/JRpersonal/streborn/discussions/9999';
const IOS = 'https://apps.apple.com/app/id123456789';
const PLAY = 'https://play.google.com/store/apps/details?id=de.streborn.app';

const JOIN = (...keys) => keys.map((k) => t(`mobileApp.${k}`)).join(' ');

const beta = { state: 'beta', ios: TF, androidGroup: GRP, androidOptIn: OPT, feedback: FB };

describe('normalizeMobileBeta', () => {
  it('is off for nothing, an error or an unknown state', () => {
    for (const raw of [null, undefined, 'beta', 5, {}, { state: 'off', ios: TF }, { state: 'open', ios: TF }]) {
      expect(normalizeMobileBeta(raw).state).toBe('off');
    }
  });

  it('keeps a beta with its links', () => {
    const c = normalizeMobileBeta(beta);
    expect(c).toEqual({ state: 'beta', ios: TF, androidGroup: GRP, androidOptIn: OPT, feedback: FB, iosStore: '', androidStore: '' });
    expect(isOpen(c)).toBe(true);
  });

  it('keeps a link only on its own host, over https', () => {
    const bad = [
      'http://testflight.apple.com/join/x',
      'https://testflight.apple.com.evil.example/join/x',
      'https://evil.example/join/x',
      'https://user@testflight.apple.com/join/x',
      'https://testflight.apple.com:8443/join/x',
      'javascript:alert(1)',
      OPT,
    ];
    for (const ios of bad) {
      const c = normalizeMobileBeta({ state: 'beta', ios });
      expect(c.state, ios).toBe('beta');
      expect(c.ios, ios).toBe('');
    }
  });

  it('opens a beta whose links follow later', () => {
    const c = normalizeMobileBeta({ state: 'beta', ios: '', androidGroup: GRP, androidOptIn: '' });
    expect(c).toMatchObject({ state: 'beta', ios: '', androidGroup: GRP, androidOptIn: '' });
  });

  it('sends feedback without a thread of the STR repository to its Discussions', () => {
    for (const feedback of ['', 'https://github.com/someone/else/discussions/1', 'https://github.com/JRpersonal/streborn-evil/issues/1']) {
      expect(normalizeMobileBeta({ ...beta, feedback }).feedback).toBe(DEFAULT_FEEDBACK);
    }
  });

  it('during the beta moves only the platform with a store link to its store', () => {
    expect(normalizeMobileBeta({ ...beta, iosStore: IOS })).toEqual({ state: 'beta', ios: '', androidGroup: GRP, androidOptIn: OPT, feedback: FB, iosStore: IOS, androidStore: '' });
    expect(normalizeMobileBeta({ ...beta, androidStore: PLAY })).toEqual({ state: 'beta', ios: TF, androidGroup: '', androidOptIn: '', feedback: FB, iosStore: '', androidStore: PLAY });
    expect(normalizeMobileBeta({ ...beta, iosStore: IOS, androidStore: PLAY })).toMatchObject({ state: 'store', ios: '', androidGroup: '' });
    expect(normalizeMobileBeta({ ...beta, iosStore: 'https://evil.example/app/id1' })).toMatchObject({ state: 'beta', ios: TF, iosStore: '' });
  });

  it('in the store, shows the store links and no beta link', () => {
    const c = normalizeMobileBeta({ state: 'store', ios: TF, iosStore: IOS, androidStore: PLAY });
    expect(c).toMatchObject({ state: 'store', ios: '', iosStore: IOS, androidStore: PLAY });
  });
});

describe('the tab', () => {
  it('is named for the state', () => {
    expect(mobileAppTabLabel(normalizeMobileBeta(beta))).toBe(t('mobileApp.tab'));
    expect(mobileAppTabLabel(normalizeMobileBeta({ state: 'store', iosStore: IOS }))).toBe(t('mobileApp.tabStore'));
  });

  it('shows both ways in, each with a button and a QR code', () => {
    const html = mobileAppViewHTML(normalizeMobileBeta(beta));
    expect(html).toContain(t('mobileApp.intro'));
    expect(html).toContain(t('mobileApp.needs'));
    expect(html).toContain(t('mobileApp.androidStay'));
    for (const url of [TF, GRP, OPT]) expect(html).toContain(`data-mapp-url="${url}"`);
    expect(html).toContain(`data-mapp-url="${TESTFLIGHT_APP}"`);
    expect(html.match(/<svg /g)).toHaveLength(4);
    expect(html).toContain(`data-mapp-url="${FB}"`);
  });

  it('says which iOS and Android the app needs, in the beta and in the stores', () => {
    for (const [cfg, ios] of [[beta, 'iOS 16+'], [{ state: 'store', iosStore: IOS, androidStore: IOS }, 'iOS 15+']]) {
      const html = mobileAppViewHTML(normalizeMobileBeta(cfg));
      expect(html).toContain(ios);
      expect(html).toContain('Android 7+');
    }
  });

  it('names each step once, with its number in a badge', () => {
    const html = mobileAppViewHTML(normalizeMobileBeta(beta));
    for (const k of ['testflightBtn', 'iphoneBtn', 'androidGroupBtn', 'androidOptInBtn']) {
      const label = t(`mobileApp.${k}`);
      expect(html).not.toContain(label);
      expect(html.split(`>${stepText(label)}</button>`)).toHaveLength(2);
    }
    expect(html.match(/class="mapp-num"/g)).toHaveLength(4);
    expect(mobileAppViewHTML(normalizeMobileBeta({ state: 'store', iosStore: IOS, androidStore: PLAY }))).not.toContain('mapp-num');
  });

  it('in the store says nothing about a beta', () => {
    const html = mobileAppViewHTML(normalizeMobileBeta({ state: 'store', iosStore: IOS, androidStore: PLAY }));
    expect(html).toContain(t('mobileApp.storeIntro'));
    expect(html).not.toMatch(/beta|TestFlight|test/i);
    expect(html.match(/<svg /g)).toHaveLength(2);
  });

  it('with only the iPhone app in the store shows the App Store and the Android beta', () => {
    const c = normalizeMobileBeta({ ...beta, iosStore: IOS });
    expect(mobileAppTabLabel(c)).toBe(t('mobileApp.tabStore'));
    const html = mobileAppViewHTML(c);
    expect(html).toContain(JOIN('iosStoreNow', 'alsoAndroidBeta', 'whatItDoes'));
    expect(html).toContain(t('mobileApp.storeIphoneSteps'));
    expect(html).toContain('iOS 15+');
    expect(html).not.toMatch(/TestFlight|iOS 16/);
    expect(html).toContain(t('mobileApp.androidStay'));
    for (const url of [IOS, GRP, OPT]) expect(html).toContain(`data-mapp-url="${url}"`);
    expect(html.match(/<svg /g)).toHaveLength(3);
    const card = mobileAppCardHTML(c);
    expect(card).toContain(JOIN('iosStoreNow', 'alsoAndroidBeta'));
    expect(card).toContain(t('mobileApp.cardOpenStore'));
  });

  it('with only the Android app in the store shows Google Play and the iPhone beta', () => {
    const c = normalizeMobileBeta({ ...beta, androidStore: PLAY });
    const html = mobileAppViewHTML(c);
    expect(html).toContain(JOIN('androidStoreNow', 'alsoIosBeta', 'whatItDoes'));
    expect(html).toContain('iOS 16+');
    expect(html).not.toContain(t('mobileApp.androidStay'));
    for (const url of [TESTFLIGHT_APP, TF, PLAY]) expect(html).toContain(`data-mapp-url="${url}"`);
    expect(html.match(/<svg /g)).toHaveLength(3);
    expect(mobileAppCardHTML(c)).toContain(JOIN('androidStoreNow', 'alsoIosBeta'));
  });

  it('keeps a step whose link is not there yet, without a button or code', () => {
    const html = mobileAppViewHTML(normalizeMobileBeta({ state: 'beta', ios: TF }));
    expect(html).toContain(`data-mapp-url="${TF}"`);
    expect(html.match(/<svg /g)).toHaveLength(2);
    expect(html).toContain(t('mobileApp.androidSteps'));
    expect(html).toContain(t('mobileApp.linkSoon'));
    expect(html).toContain(`data-mapp-url="${DEFAULT_FEEDBACK}"`);
  });

  it('while Apple reviews the beta offers TestFlight and says why the link is missing', () => {
    const html = mobileAppViewHTML(normalizeMobileBeta({ state: 'beta', androidGroup: GRP, androidOptIn: OPT }));
    expect(html).toContain(`data-mapp-url="${TESTFLIGHT_APP}"`);
    expect(html).toContain(t('mobileApp.iphoneSoon'));
    expect(html).not.toContain(t('mobileApp.linkSoon'));
    expect(html.match(/<svg /g)).toHaveLength(3);
  });

  it('is empty while the switch is off', () => {
    expect(mobileAppViewHTML(normalizeMobileBeta(null))).toBe('');
    expect(mobileAppCardHTML(normalizeMobileBeta(null))).toBe('');
  });
});

describe('the one-time card', () => {
  const mem = new Map();
  beforeEach(() => {
    mem.clear();
    vi.stubGlobal('localStorage', {
      getItem: (k) => (mem.has(k) ? mem.get(k) : null),
      setItem: (k, v) => mem.set(k, String(v)),
      removeItem: (k) => mem.delete(k),
    });
  });

  it('shows only on the Radio screen, with the switch open, until closed', () => {
    const c = normalizeMobileBeta(beta);
    expect(cardWanted(c, 'box', cardClosed('beta'))).toBe(true);
    expect(cardWanted(c, 'library', cardClosed('beta'))).toBe(false);
    expect(cardWanted(normalizeMobileBeta(null), 'box', false)).toBe(false);
    closeCard('beta');
    expect(mem.get(CARD_CLOSED_KEYS.beta)).toBe('1');
    expect(cardWanted(c, 'box', cardClosed('beta'))).toBe(false);
  });

  it('comes once more when the app reaches the stores', () => {
    closeCard('beta');
    expect(cardClosed('store')).toBe(false);
  });

  it('comes once for each platform that reaches its store', () => {
    closeCard('beta');
    const mixed = mobileAppNews(normalizeMobileBeta({ ...beta, iosStore: IOS }));
    expect(mixed).toBe('iosStore');
    expect(cardClosed(mixed)).toBe(false);
    closeCard(mixed);
    expect(cardClosed(mixed)).toBe(true);
    expect(mobileAppNews(normalizeMobileBeta({ ...beta, androidStore: PLAY }))).toBe('androidStore');
    expect(cardClosed(mobileAppNews(normalizeMobileBeta({ ...beta, iosStore: IOS, androidStore: PLAY })))).toBe(false);
  });

  it('counts as closed when nothing can be stored', () => {
    vi.stubGlobal('localStorage', { getItem: () => { throw new Error('denied'); }, setItem: () => { throw new Error('denied'); } });
    expect(cardClosed('beta')).toBe(true);
  });
});

describe('the strings', () => {
  it('say the approved text in English and German, without "we" and in du', () => {
    expect(en['mobileApp.intro']).toBe('The ST Reborn app for iPhone and Android is in beta. It finds your speakers on its own and opens their remote, with presets, groups and Spotify, like the page in your browser, but as a real app. It may still have bugs. Your feedback decides when it goes into the stores.');
    expect(`${en['mobileApp.iphone']}: ${en['mobileApp.iphoneSteps']}`).toBe('iPhone: Install TestFlight, then open the link.');
    expect(`${en['mobileApp.android']}: ${en['mobileApp.androidSteps']}`).toBe('Android: Join the tester group, then accept the invitation in Google Play.');
    expect(en['mobileApp.needs']).toBe('Your speakers need STR 1.17 or newer.');
    expect(de['mobileApp.intro']).toMatch(/\bdeine\b/);
    expect(de['mobileApp.androidStay']).toMatch(/^Bleib /);
    for (const [k, v] of Object.entries(de)) {
      if (!k.startsWith('mobileApp.')) continue;
      // "Sie" here is the app (she), so the formal address is checked by its
      // other forms; no dashes as punctuation, no exclamation marks.
      expect(v, k).not.toMatch(/\b(Ihnen|Ihr|Ihre|Ihren|Ihrer)\b| - |–|—|!/);
    }
  });

  it('exist in every bundle', () => {
    const dir = join(dirname(fileURLToPath(import.meta.url)), 'i18n', 'bundles');
    const keys = Object.keys(en).filter((k) => k.startsWith('mobileApp.'));
    expect(keys.length).toBeGreaterThan(20);
    for (const f of fs.readdirSync(dir).filter((n) => n.endsWith('.json'))) {
      const b = JSON.parse(fs.readFileSync(join(dir, f), 'utf8'));
      for (const k of keys) expect(typeof b[k] === 'string' && b[k].length > 0, `${f} ${k}`).toBe(true);
    }
  });
});
