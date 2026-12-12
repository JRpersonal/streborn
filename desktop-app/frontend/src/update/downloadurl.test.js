// The app-update notice opens only STR's own download pages.
import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';
import { safeAppDownloadUrl } from './downloadurl.js';

const here = dirname(fileURLToPath(import.meta.url));

describe('safeAppDownloadUrl', () => {
  it('accepts the website and the project releases', () => {
    for (const u of [
      'https://st-reborn.de/#download',
      'https://www.st-reborn.de/de/download/',
      'https://github.com/JRpersonal/streborn/releases',
      'https://github.com/JRpersonal/streborn/releases/latest',
      'https://github.com/JRpersonal/streborn/releases/download/v1.16.1/STR-Windows.exe',
    ]) {
      expect(safeAppDownloadUrl(u)).toBe(new URL(u).href);
    }
  });

  it('refuses everything else', () => {
    for (const u of [
      '', null, undefined, 42, 'not a url',
      'http://st-reborn.de/#download',
      'https://st-reborn.de.example.org/',
      'https://example.org/?https://st-reborn.de/',
      'https://st-reborn.de@example.org/',
      'https://user:pw@st-reborn.de/',
      'https://st-reborn.de:8443/',
      'https://github.com/someone/streborn/releases',
      'https://github.com/JRpersonal/streborn-fork/releases',
      'https://github.com/JRpersonal/streborn/releasesX',
      'https://github.com/JRpersonal/streborn/issues',
      'javascript:alert(1)',
      'file:///C:/x.exe',
    ]) {
      expect(safeAppDownloadUrl(u)).toBe('');
    }
  });

  it('is what the app-update notice uses', () => {
    const src = readFileSync(join(here, '..', 'appupdate.js'), 'utf8');
    expect(src).toContain('safeAppDownloadUrl(m.downloadUrl)');
  });
});
