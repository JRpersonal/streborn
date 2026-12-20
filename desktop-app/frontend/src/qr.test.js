// The QR encoder (qr.js) checked module for module against an independent
// encoder: qr.fixtures.json was generated with the Python library qrcode
// (QRCode(error_correction=M, mask_pattern=m) fed QRData(text, MODE_8BIT_BYTE),
// smallest version), one text per row, covering versions 1 to 10 (7 and up
// carry version bits, 10 and up a 16-bit length), all eight masks and a UTF-8
// text.
import { describe, expect, it } from 'vitest';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';
import { qrMatrix, qrSvg } from './qr.js';

const here = dirname(fileURLToPath(import.meta.url));
const fixtures = JSON.parse(readFileSync(join(here, 'qr.fixtures.json'), 'utf8'));

const rows = (m) => m.map((r) => r.map((c) => (c ? '1' : '0')).join(''));

describe('qrMatrix', () => {
  for (const f of fixtures) {
    it(`matches an independent encoder: v${f.version} mask ${f.mask} "${f.text.slice(0, 40)}"`, () => {
      expect(rows(qrMatrix(f.text, f.mask))).toEqual(f.rows);
    });
  }

  it('picks a mask by itself and still produces a code of the right size', () => {
    const f = fixtures[0];
    const m = qrMatrix(f.text);
    expect(m.length).toBe(f.version * 4 + 17);
    // The finder pattern in the top left corner does not depend on the mask.
    expect(rows(m).slice(0, 7).map((r) => r.slice(0, 7))).toEqual(f.rows.slice(0, 7).map((r) => r.slice(0, 7)));
  });

  it('refuses a text that does not fit', () => {
    expect(() => qrMatrix('x'.repeat(500))).toThrow();
  });
});

describe('qrSvg', () => {
  it('draws dark modules on white with a quiet zone and a label', () => {
    const svg = qrSvg('https://testflight.apple.com/join/AbCdEf12', 'iPhone <beta>');
    expect(svg).toContain('viewBox="0 0 37 37"');
    expect(svg).toContain('fill="#fff"');
    expect(svg).toContain('aria-label="iPhone &lt;beta&gt;"');
    expect(svg).toMatch(/M4 4h1v1h-1z/);
  });
});
