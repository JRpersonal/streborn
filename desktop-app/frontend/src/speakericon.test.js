// The speaker's shape left of its name (speakericon.js): which drawing a model
// gets, a stereo pair's two, and that the drawings stay decorative and follow
// the row's colour.
import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import {
  SPEAKER_ICON_KINDS,
  SPEAKER_ICONS_MIN_PX,
  speakerIconHTML,
  speakerIconKind,
  speakerIconSVG,
  speakerIconsOf,
  speakerIconsWidth,
} from './speakericon.js';
import { stickerKind } from './stickers/layout.js';
import { sidebarHTML, sidebarModel } from './shell2/speakers.js';
import { stereoPairsOf } from './groups.js';
import { setLocale } from './i18n/index.js';

setLocale('en');

const kindsIn = (html) => [...html.matchAll(/data-spk-icon="([a-z0-9]+)"/g)].map((m) => m[1]);

describe('which drawing a model gets', () => {
  it.each([
    ['SoundTouch 10', 'st10'],
    ['SoundTouch 20', 'st20'],
    ['SoundTouch 20 Series III', 'st20'],
    ['SoundTouch 30', 'st30'],
    ['SoundTouch 30 Series II', 'st30'],
    ['SoundTouch Portable', 'portable'],
  ])('%s is %s', (model, kind) => {
    expect(speakerIconKind(model)).toBe(kind);
  });

  it.each([
    'Wave SoundTouch',
    'SoundTouch 300',
    'SoundTouch SA-5',
    'Bose Solo 5',
    'SoundTouch',
    '',
    undefined,
    null,
  ])('everything else (%s) is the plain speaker', (model) => {
    expect(speakerIconKind(model)).toBe('plain');
  });

  it('is the sticker sheet\'s answer, not a second parser', () => {
    for (const m of ['SoundTouch 10', 'SoundTouch 300', 'SoundTouch Portable', 'Wave SoundTouch IV']) {
      expect(speakerIconKind(m)).toBe(stickerKind(m));
    }
  });
});

describe('the drawings', () => {
  it('has one for each kind, 18 px tall, outline in the row\'s colour', () => {
    expect(SPEAKER_ICON_KINDS).toEqual(['st10', 'st20', 'st30', 'portable', 'plain']);
    for (const k of SPEAKER_ICON_KINDS) {
      const svg = speakerIconSVG(k);
      expect(svg).toContain(`data-spk-icon="${k}"`);
      expect(svg).toContain('height="18"');
      expect(svg).toContain('stroke="currentColor"');
      expect(svg).toContain('fill="none"');
      expect(svg).toContain('aria-hidden="true"');
      expect(svg).toContain('focusable="false"');
    }
  });

  it('draws the SoundTouch 30 clearly taller than the 20 on the same width scale', () => {
    const bodyHeight = (k) => Number(/<rect[^>]* height="([\d.]+)"/.exec(speakerIconSVG(k))[1]);
    expect(bodyHeight('st30')).toBeGreaterThanOrEqual(bodyHeight('st20') * 1.5);
  });

  it('falls back to the plain speaker for a kind it does not know', () => {
    expect(kindsIn(speakerIconSVG('nope'))).toEqual(['plain']);
  });
});

describe('a speaker and a stereo pair', () => {
  it('shows one drawing for one speaker', () => {
    expect(speakerIconsOf('SoundTouch 20')).toEqual(['st20']);
    const html = speakerIconHTML('SoundTouch 20');
    expect(kindsIn(html)).toEqual(['st20']);
    expect(html).toMatch(/^<span class="spk-icons" aria-hidden="true"( title="[^"]*")?>/);
  });

  it('shows two drawings side by side for a pair', () => {
    expect(speakerIconsOf(['SoundTouch 10', 'SoundTouch 10'])).toEqual(['st10', 'st10']);
    const html = speakerIconHTML(['SoundTouch 10', 'SoundTouch 10']);
    expect(kindsIn(html)).toEqual(['st10', 'st10']);
    expect(html).toContain('spk-icons--pair');
  });

  it('still shows the plain speaker when no model is known', () => {
    expect(kindsIn(speakerIconHTML(undefined))).toEqual(['plain']);
    expect(kindsIn(speakerIconHTML([]))).toEqual(['plain']);
  });
});

describe('the UI 2.0 sidebar', () => {
  const box = (n, id, name, model) => ({ host: `192.0.2.${n}`, port: 8888, deviceID: id, kind: 'STR', friendlyName: name, model });
  const K = box(30, 'KKK', 'Kitchen', 'SoundTouch 10');
  const L = box(31, 'LLL', 'Living room', 'SoundTouch 30');
  const G = box(32, 'GGG', 'Garden', 'Wave SoundTouch');
  const B1 = box(33, 'B1B', 'Bedroom left', 'SoundTouch 10');
  const B2 = box(34, 'B2B', 'Bedroom right', 'SoundTouch 10');
  const ZL = {
    B1B: { stereo: { masterDeviceID: 'B1B', name: 'Bedroom', members: [{ deviceID: 'B1B', role: 'LEFT' }, { deviceID: 'B2B', role: 'RIGHT' }] } },
    B2B: {},
  };
  const html = sidebarHTML(sidebarModel([K, L, G, B1, B2], {
    currentBox: L, zoneLive: ZL, stereoPairs: stereoPairsOf(ZL), boxPlaying: {}, pairName: (p) => p.name || '',
  }));
  const rowOf = (host) => {
    const at = html.indexOf(`data-host="${host}"`);
    return html.slice(at, html.indexOf('</li>', at));
  };

  it('draws each speaker\'s shape inside its name, the pair with both halves', () => {
    expect(kindsIn(rowOf(K.host))).toEqual(['st10']);
    expect(kindsIn(rowOf(L.host))).toEqual(['st30']);
    expect(kindsIn(rowOf(G.host))).toEqual(['plain']);
    expect(kindsIn(rowOf(B1.host))).toEqual(['st10', 'st10']);
    expect(rowOf(K.host)).toMatch(/<span class="ui2-spk-name" data-name="Kitchen"><span class="spk-icons" aria-hidden="true" title="SoundTouch 10">.*<\/span><span class="ui2-spk-text name-fit name-fit--2" title="Kitchen">Kitchen<\/span><\/span>/);
  });

  it('keeps the name as the accessible label', () => {
    expect(rowOf(K.host)).toMatch(/aria-label="Kitchen/);
  });

  // Discussion #2280: the pair's two drawn halves already say "stereo pair",
  // so the name beside them does not say it again; its label and data-name
  // (what names the row in words) still do.
  it('shows a pair without "(stereo)" beside its two halves, and keeps it in the label', () => {
    const row = rowOf(B1.host);
    expect(row).toContain('<span class="ui2-spk-text name-fit name-fit--2" title="Bedroom (stereo)">Bedroom</span>');
    expect(row).toContain('data-name="Bedroom (stereo)"');
    expect(row).toMatch(/aria-label="Bedroom \(stereo\)/);
  });
});

describe('the stylesheet', () => {
  const css = readFileSync(new URL('./style.css', import.meta.url), 'utf8');
  it('gives the drawing a fixed slot, so the names start in one column', () => {
    const rule = /\.spk-icons \{[^}]*\}/.exec(css)[0];
    expect(rule).toMatch(/min-width: 28px/);
    expect(rule).toMatch(/flex: none/);
  });
});

describe('the width of the drawing slot', () => {
  // The UI 2.0 sidebar lays a row's Play/Pause over exactly this slot.
  it('is the slot minimum for one drawing and for a narrow pair', () => {
    expect(SPEAKER_ICONS_MIN_PX).toBe(28);
    for (const k of ['SoundTouch 10', 'SoundTouch 20', 'SoundTouch 30', 'SoundTouch Portable', '']) {
      expect(speakerIconsWidth(k), k).toBe(28);
    }
    // Two ST10 halves: 2 x 12.75 px and the 2 px gap still fit the slot.
    expect(speakerIconsWidth(['SoundTouch 10', 'SoundTouch 10'])).toBe(28);
  });
  it('covers both halves of a wider pair and the gap between them', () => {
    expect(speakerIconsWidth(['SoundTouch 30', 'SoundTouch 30'])).toBe(53);
    expect(speakerIconsWidth(['SoundTouch 20', 'SoundTouch 20'])).toBe(47);
    expect(speakerIconsWidth(['SoundTouch Portable', 'SoundTouch Portable'])).toBe(41);
  });
  it('matches the SVGs it draws', () => {
    const html = speakerIconHTML(['SoundTouch 30', 'SoundTouch 20']);
    const widths = [...html.matchAll(/<svg [^>]*? width="([\d.]+)"/g)].map((m) => parseFloat(m[1]));
    expect(widths).toHaveLength(2);
    expect(speakerIconsWidth(['SoundTouch 30', 'SoundTouch 20'])).toBe(Math.ceil(widths[0] + widths[1] + 2));
  });
});

// Pointing at a speaker's drawing names its model (Jens, 2026-12-06).
import { speakerModelTitle as modelTitle, speakerIconHTML as iconHTML } from './speakericon.js';
describe('speakerModelTitle', () => {
  it('names one model, a matched pair once with its count, a mixed pair with both', () => {
    expect(modelTitle('SoundTouch 10')).toBe('SoundTouch 10');
    expect(modelTitle(['SoundTouch 10', 'SoundTouch 10'])).toBe('2 × SoundTouch 10');
    expect(modelTitle(['SoundTouch 10', 'SoundTouch 20'])).toBe('SoundTouch 10 + SoundTouch 20');
    expect(modelTitle('')).toBe('');
    expect(modelTitle([undefined])).toBe('');
  });
  it('puts the model on the drawing as a tooltip and keeps it hidden from screen readers', () => {
    const h = iconHTML('SoundTouch "30"');
    expect(h).toContain('title="SoundTouch &quot;30&quot;"');
    expect(h).toContain('aria-hidden="true"');
    expect(iconHTML('')).not.toContain('title=');
  });
});
