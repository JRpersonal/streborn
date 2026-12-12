// The network-install card's firmware gate, checked without a DOM.
//
// Field bundle 2026-12-12: the card had read 9.0.41 (outdated) from an ST10
// and still started the install on every press, which stopped seven seconds
// later at firmware-too-old. The owner went through that nine times in a week.
import { describe, it, expect, beforeAll } from 'vitest';
import { readFileSync } from 'node:fs';
import { setLocale } from './i18n/index.js';
import {
  HERO_GATE_FRESH_MS, heroGateFresh, heroInstallRoute, heroFwGateHtml, heroFwStillText, heroSpeakerName,
} from './installfwgate.js';
import en from './i18n/bundles/en.json';

setLocale('en');
beforeAll(() => { setLocale('en'); });

const esc = (s) => String(s).replace(/&/g, '&amp;').replace(/"/g, '&quot;').replace(/'/g, '&#39;');
const fill = (s, v) => s.replace(/\{\{(\w+)\}\}/g, (_, k) => String(v[k]));
const blocked = { blocked: true, firmware: '9.0.41', model: 'SoundTouch 10', moduleType: 'sm2', variant: '', source: 'speaker' };
const box = { host: '192.0.2.21', model: 'SoundTouch 10', friendlyName: 'Kitchen' };

describe('what a press of the card does', () => {
  it('sends a speaker whose firmware is too old to the firmware update, never into the install', () => {
    expect(heroInstallRoute(blocked, false)).toBe('guide');
    expect(heroInstallRoute(blocked, true)).toBe('guide');
  });

  it('installs when the firmware allows it, and after the update brings the form back first', () => {
    expect(heroInstallRoute(null, false)).toBe('install');
    expect(heroInstallRoute({ blocked: false }, false)).toBe('install');
    expect(heroInstallRoute(null, true)).toBe('reveal');
  });

  it('reuses the answer from drawing the card for a press right after, for that speaker only', () => {
    const now = 1_000_000;
    const cache = { host: box.host, at: now - 5000, gate: blocked };
    expect(heroGateFresh(cache, box.host, now)).toBe(true);
    expect(heroGateFresh(cache, '192.0.2.22', now)).toBe(false);
    expect(heroGateFresh(cache, box.host, now - 5000 + HERO_GATE_FRESH_MS)).toBe(false);
    expect(heroGateFresh(null, box.host, now)).toBe(false);
  });
});

describe('what the card shows', () => {
  it('says why with the version, then the firmware update guide (the ladder) for the speaker', () => {
    const html = heroFwGateHtml(blocked, box);
    expect(html).toContain('data-hero-gate="firmware-too-old"');
    expect(html).toContain(esc(fill(en['setup.heroFwTooOld'], { name: 'Kitchen', firmware: '9.0.41' })));
    expect(html).toContain('data-hero-guide="1"');
    // Below 15 the guide is the step-by-step ladder.
    expect(html).toContain('class="fw-guide fw-ladder"');
    expect(html).toContain('192.0.2.21');
    expect(html.indexOf('data-hero-gate')).toBeLessThan(html.indexOf('data-hero-guide'));
  });

  it('shows nothing for a speaker the install may take', () => {
    expect(heroFwGateHtml(null, box)).toBe('');
    expect(heroFwGateHtml({ blocked: false }, box)).toBe('');
  });

  it('names the speaker by its name, else by the model', () => {
    expect(heroSpeakerName(box, blocked)).toBe('Kitchen');
    expect(heroSpeakerName({ host: 'h' }, blocked)).toBe('SoundTouch 10');
    expect(heroSpeakerName({}, null)).toBe('SoundTouch');
  });

  it('says the speaker still reports the old firmware after a check again', () => {
    expect(heroFwStillText(blocked)).toBe(fill(en['setup.heroFwStill'], { firmware: '9.0.41' }));
  });
});

describe('the card asks before it installs', () => {
  const hero = readFileSync(new URL('./views/setup/hero.js', import.meta.url), 'utf8');
  it('the button goes through the gate, and the card asks when it is drawn', () => {
    expect(hero).toContain("btn.onclick = () => onHeroInstall(b)");
    expect(hero).not.toContain("btn.onclick = () => startNetworkInstall(b)");
    expect(hero).toContain('checkHeroGate(b);');
    expect(hero).toContain('InstallFirmwareGate');
  });
});
