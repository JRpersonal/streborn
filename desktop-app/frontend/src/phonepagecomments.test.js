import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { gunzipSync } from 'node:zlib';
import { minifySync, parseSync } from 'vite';

// The speaker serves the phone page without the comment lines of its scripts and
// its style sheet (internal/jscomments, run by gen_phonepage.go). Those are found there by a
// small scanner; here the parser vite builds with says what is a comment and
// what is code, on the real page.

const assets = join(dirname(fileURLToPath(import.meta.url)), '..', '..', '..', 'internal', 'webui', 'assets');
const source = readFileSync(join(assets, 'index.html'), 'utf8').replace(/\r\n/g, '\n');
const served = gunzipSync(readFileSync(join(assets, 'index.html.gz'))).toString('utf8');

// Odd parts are the script bodies.
const parts = (page) => page.split(/(?<=<script\b[^>]*>)|(?=<\/script)/i);
const sourceParts = parts(source);
const servedParts = parts(served);
const style = /(?<=<style>)[\s\S]*?(?=<\/style>)/g;
const noStyle = (part) => part.replace(style, '');
const scripts = sourceParts.map((_, i) => i).filter((i) => i % 2 === 1);

const read = (code) => {
  const r = parseSync('page.js', code, { sourceType: 'script' });
  expect(r.errors).toEqual([]);
  return r;
};

// withoutCommentLines empties the lines that hold one of these comments and
// nothing else, and keeps their line breaks.
const withoutCommentLines = (code, comments) => {
  let out = '';
  let pos = 0;
  for (const c of comments) {
    const from = code.lastIndexOf('\n', c.start - 1) + 1;
    const next = code.indexOf('\n', c.end);
    const to = next < 0 ? code.length : next;
    if (code.slice(from, c.start).trim() !== '' || code.slice(c.end, to).trim() !== '') continue;
    out += code.slice(pos, from) + code.slice(from, to).replace(/[^\n]+/g, '');
    pos = to;
  }
  return out + code.slice(pos);
};

describe('the phone page the speaker serves', () => {
  it('has the same scripts, and the same page around them', () => {
    expect(scripts.length).toBeGreaterThan(2);
    expect(servedParts.length).toBe(sourceParts.length);
    sourceParts.forEach((p, i) => {
      if (i % 2 === 0) expect(noStyle(servedParts[i]) === noStyle(p), `page part ${i}`).toBe(true);
    });
  });

  it('has the same style sheet without its comment lines', () => {
    const [was, is] = [source, served].map((page) => page.match(style));
    expect(was.length).toBe(1);
    expect(is.length).toBe(1);
    const comment = /\/\*[\s\S]*?\*\//g;
    const comments = [...was[0].matchAll(comment)].map((m) => ({ start: m.index, end: m.index + m[0].length }));
    expect(is[0] === withoutCommentLines(was[0], comments)).toBe(true);
    expect(is[0].length).toBeLessThan(was[0].length);
    const rules = (css) => css.replace(comment, '').replace(/\s+/g, ' ');
    expect(rules(is[0]) === rules(was[0])).toBe(true);
  });

  it.each(scripts)('script part %i lost its comment lines and nothing else', (i) => {
    const code = sourceParts[i];
    const want = withoutCommentLines(code, read(code).comments);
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
