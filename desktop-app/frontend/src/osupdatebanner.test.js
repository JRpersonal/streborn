import { describe, it, expect } from 'vitest';
import en from './i18n/bundles/en.json';
import de from './i18n/bundles/de.json';
import { OS_UPDATE_WAIT_MS, osUpdateBannerView, osUpdatePlatformKey, osUpdateShouldResolve } from './osupdatebanner.js';

const t = (k) => k;
const mac = { pending: true, platform: 'darwin', previous: 'macOS 27.2', current: 'macOS 27.3' };
const late = { firstSweepDone: true, sinceStartMs: OS_UPDATE_WAIT_MS };

describe('osUpdateBannerView', () => {
  it('shows the Mac advice once the wait is over and nothing answered', () => {
    expect(osUpdateBannerView(mac, t, late)).toEqual({ title: 'osUpdate.title.mac', text: 'osUpdate.text.mac' });
  });

  it('picks the advice for Windows and Linux', () => {
    expect(osUpdateBannerView({ ...mac, platform: 'windows' }, t, late).text).toBe('osUpdate.text.windows');
    expect(osUpdateBannerView({ ...mac, platform: 'linux' }, t, late).text).toBe('osUpdate.text.linux');
    expect(osUpdatePlatformKey('freebsd')).toBe('linux');
  });

  it('stays down without a pending hint (first install, no update, never a speaker)', () => {
    expect(osUpdateBannerView(null, t, late)).toBeNull();
    expect(osUpdateBannerView({ ...mac, pending: false }, t, late)).toBeNull();
  });

  it('waits for the first sweep and for the start-up window', () => {
    expect(osUpdateBannerView(mac, t, { firstSweepDone: false, sinceStartMs: OS_UPDATE_WAIT_MS })).toBeNull();
    expect(osUpdateBannerView(mac, t, { firstSweepDone: true, sinceStartMs: OS_UPDATE_WAIT_MS - 1 })).toBeNull();
  });

  it('goes away when a speaker answers or the user closes it', () => {
    expect(osUpdateBannerView(mac, t, { ...late, speakersFound: true })).toBeNull();
    expect(osUpdateBannerView(mac, t, { ...late, dismissed: true })).toBeNull();
  });
});

describe('osUpdateShouldResolve', () => {
  it('resolves a pending hint only when a speaker answered', () => {
    expect(osUpdateShouldResolve(mac, true)).toBe(true);
    expect(osUpdateShouldResolve(mac, false)).toBe(false);
    expect(osUpdateShouldResolve({ ...mac, pending: false }, true)).toBe(false);
    expect(osUpdateShouldResolve(null, true)).toBe(false);
  });
});

describe('osUpdate strings', () => {
  const keys = ['title.mac', 'text.mac', 'title.windows', 'text.windows', 'title.linux', 'text.linux', 'dismissTitle'].map((k) => `osUpdate.${k}`);
  it('exist in English and German', () => {
    for (const k of keys) {
      expect(en[k], k).toBeTruthy();
      expect(de[k], k).toBeTruthy();
    }
  });
  it('name the Local Network path on the Mac', () => {
    expect(en['osUpdate.text.mac']).toContain('Privacy & Security > Local Network');
    expect(de['osUpdate.text.mac']).toContain('Datenschutz & Sicherheit > Lokales Netzwerk');
  });
  it('use no dash as punctuation', () => {
    for (const k of keys) {
      for (const s of [en[k], de[k]]) expect(s).not.toMatch(/ [-–—] |[–—]/);
    }
  });
});
