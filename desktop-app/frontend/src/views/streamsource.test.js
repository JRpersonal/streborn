import { describe, expect, it } from 'vitest';
import { readFileSync } from 'node:fs';
import { streamSourceAddressOK } from './streamsource.js';

describe('stream source address', () => {
  it('takes what the Go side takes', () => {
    expect(streamSourceAddressOK('http://192.0.2.10:8765')).toBe(true);
    expect(streamSourceAddressOK(' https://example.com/api/ ')).toBe(true);
  });
  it('refuses a station name typed into the server field, in the app language', () => {
    for (const bad of ['Christmas', '192.0.2.10:8765', 'ftp://192.0.2.10', 'http://u:p@192.0.2.10', 'http://192.0.2.10/?q=1', 'http://192.0.2.10/#x', '']) {
      expect(streamSourceAddressOK(bad)).toBe(false);
    }
    const src = readFileSync(new URL('./streamsource.js', import.meta.url), 'utf8');
    expect(src).toContain("sourceState.error = t('streamSource.badURL');");
    expect(src).toContain("sourceState.error = t('streamSource.failed', { url: sourceState.baseURL });");
    expect(src).not.toContain('sourceState.error = String(e)');
  });
  it('an emptied field clears the message instead of asking the server again', () => {
    const src = readFileSync(new URL('./streamsource.js', import.meta.url), 'utf8');
    expect(src).toMatch(/if \(!sourceState\.baseURL\) \{\s*saveBaseURL\(''\);\s*renderStreamSource\(\);\s*return;/);
  });
});
