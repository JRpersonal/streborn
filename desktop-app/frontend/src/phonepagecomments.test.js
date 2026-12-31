import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { gunzipSync } from 'node:zlib';
import { minifySync, parseSync } from 'vite';

// The speaker serves the phone page without the comment lines of its scripts
// (internal/jscomments, run by gen_phonepage.go). Those are found there by a
// small scanner; here the parser vite builds with says what is a comment and
// what is code, on the real page.

const assets = join(dirname(fileURLToPath(import.meta.url)), '..', '..', '..', 'internal', 'webui', 'assets');
const source = readFileSync(join(assets, 'index.html'), 'utf8').replace(/\r\n/g, '\n');
const served = gunzipSync(readFileSync(join(assets, 'index.html.gz'))).toString('utf8');

// Odd parts are the script bodies.
const parts = (page) => page.split(/(?<=<script\b[^>]*>)|(?=<\/script)/i);
const sourceParts = parts(source);
const servedParts = parts(served);
const scripts = sourceParts.map((_, i) => i).filter((i) => i % 2 === 1);

const read = (code) => {
  const r = parseSync('page.js', code, { sourceType: 'script' });
  expect(r.errors).toEqual([]);
  return r;
};

describe('the phone page the speaker serves', () => {
  it('has the same scripts, and the same page around them', () => {
    expect(scripts.length).toBeGreaterThan(2);
    expect(servedParts.length).toBe(sourceParts.length);
    sourceParts.forEach((p, i) => {
      if (i % 2 === 0) expect(servedParts[i] === p, `page part ${i}`).toBe(true);
    });
  });

  it.each(scripts)('script part %i lost its comment lines and nothing else', (i) => {
    const code = sourceParts[i];
    let want = '';
    let pos = 0;
    for (const c of read(code).comments) {
      const from = code.lastIndexOf('\n', c.start - 1) + 1;
      if (c.type !== 'Line' || code.slice(from, c.start).trim() !== '') continue;
      want += code.slice(pos, from);
      pos = c.end;
    }
    want += code.slice(pos);
    expect(pos).toBeGreaterThan(0);
    // Compared as a boolean: a diff of a page this size takes minutes to print.
    expect(servedParts[i] === want).toBe(true);
  });

  it.each(scripts)('script part %i is the same program', (i) => {
    const min = (code) => {
      const r = minifySync('page.js', code, { module: false, mangle: false });
      expect(r.errors).toEqual([]);
      return r.code;
    };
    const was = min(sourceParts[i]);
    expect(was.length).toBeGreaterThan(100);
    expect(min(servedParts[i]) === was).toBe(true);
  });
});
