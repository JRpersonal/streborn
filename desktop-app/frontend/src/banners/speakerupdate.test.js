// The speaker update card read "Your speaker runs its own software" with three
// speakers listed under it (discussion #1587), and the classic title said
// "Your speakers" with only one. Singular for one speaker, plural for several,
// in every language that carries the card.
import { describe, it, expect, afterEach } from 'vitest';
import { readFileSync, readdirSync } from 'node:fs';
import { getLocale, setLocale } from '../i18n/index.js';
import { speakerUpdateCopy } from './speakerupdate.js';

const bundleDir = new URL('../i18n/bundles/', import.meta.url);
const bundles = Object.fromEntries(
  readdirSync(bundleDir)
    .filter((f) => f.endsWith('.json'))
    .map((f) => [f.replace(/\.json$/, ''), JSON.parse(readFileSync(new URL(f, bundleDir), 'utf8'))]),
);

const initial = getLocale();
afterEach(() => setLocale(initial));

describe('speakerUpdateCopy', () => {
  it('speaks of one speaker when one is behind (classic layout)', () => {
    setLocale('en');
    const c = speakerUpdateCopy(1, { version: 'v1.17.3' });
    expect(c.title).toBe('Your speaker still needs an update');
    expect(c.text).toContain('v1.17.3');
    expect(c.text).toContain('Your speaker runs its own software');
    expect(c.text).toContain('restarts the speaker at least once');
  });

  it('names the one speaker in the UI 2.0 title', () => {
    setLocale('en');
    const c = speakerUpdateCopy(1, { ui2: true, name: 'Kitchen', version: 'v1.17.3' });
    expect(c.title).toBe('Kitchen needs an update');
    expect(c.text).toContain('Your speaker runs its own software');
  });

  it('speaks of several speakers when several are behind, in both layouts', () => {
    setLocale('en');
    for (const ui2 of [false, true]) {
      const c = speakerUpdateCopy(3, { ui2, name: 'Kitchen', version: 'v1.17.3' });
      expect(c.title).toBe('Your speakers still need an update');
      expect(c.text).toContain('v1.17.3');
      expect(c.text).toContain('Your speakers run their own software');
      expect(c.text).toContain('restarts each speaker at least once');
      expect(c.text).not.toContain('Your speaker runs');
    }
  });

  it('does the same in German', () => {
    setLocale('de');
    expect(speakerUpdateCopy(1).title).toBe('Dein Lautsprecher braucht noch ein Update');
    expect(speakerUpdateCopy(1).text).toContain('Dein Lautsprecher hat eine eigene Software');
    expect(speakerUpdateCopy(2).title).toBe('Deine Lautsprecher brauchen noch ein Update');
    const many = speakerUpdateCopy(2, { version: 'v1.17.3' }).text;
    expect(many).toContain('Deine Lautsprecher haben eine eigene Software');
    expect(many).toContain('vier bis sechs Minuten');
    expect(many).toContain('v1.17.3');
  });
});

describe('speaker update strings in every bundle', () => {
  it('every bundle with the card text also has its plural text and singular title', () => {
    for (const [lang, b] of Object.entries(bundles)) {
      if (!b['speakerUpdate.text']) continue;
      expect(b['speakerUpdate.textMany'], `${lang} speakerUpdate.textMany`).toBeTruthy();
      expect(b['speakerUpdate.titleOne'], `${lang} speakerUpdate.titleOne`).toBeTruthy();
      expect(b['speakerUpdate.textMany'], `${lang} keeps the version`).toContain('{{version}}');
      expect(b['speakerUpdate.textMany'], `${lang} plural differs from singular`).not.toBe(b['speakerUpdate.text']);
    }
  });

  it('the English and German plural text keeps the four to six minutes', () => {
    expect(bundles.en['speakerUpdate.textMany']).toContain('four to six minutes');
    expect(bundles.de['speakerUpdate.textMany']).toContain('vier bis sechs Minuten');
  });
});
