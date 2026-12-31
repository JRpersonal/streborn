// endlessmotion.test.js: only a sign that work is going on may move forever.
//
// An endless animation makes the webview draw a frame 60 times a second for as
// long as it is on screen, on the compositor or not. Decoration (the "new" dot,
// the update sheen, the playing bars) runs a few passes and rests. A spinner
// ends with the work it stands for.

import { describe, expect, it } from 'vitest';
import { readFileSync, readdirSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

const SRC = fileURLToPath(new URL('.', import.meta.url));
const files = readdirSync(SRC, { recursive: true }).map(String)
  .filter((f) => /\.(css|js)$/.test(f) && !/\.test\.js$/.test(f));
const read = (f) => readFileSync(join(SRC, f), 'utf8');

// Every one is on screen only while something is being worked on.
const BUSY = /spin|busy|working|state-buf|ua-mini/;

describe('endless motion', () => {
  it('is left to spinners and busy markers', () => {
    const rules = files.filter((f) => f.endsWith('.css')).flatMap((f) => {
      const css = read(f).replace(/\/\*[\s\S]*?\*\//g, '');
      return [...css.matchAll(/([^{}]*)\{([^{}]*\banimation[^{}]*\binfinite\b[^{}]*)\}/g)].map((m) => m[1].trim());
    });
    expect(rules.length).toBeGreaterThan(5);
    expect(rules.filter((sel) => !BUSY.test(sel))).toEqual([]);
  });

  it('is never an SVG animation, which no stylesheet can stop', () => {
    expect(files.filter((f) => f.endsWith('.js') && /repeatCount="indefinite"/.test(read(f)))).toEqual([]);
  });
});
