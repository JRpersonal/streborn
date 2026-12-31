// #1948: on Debian the Music view's On/Off button was a tofu box. Its symbol,
// U+23FB, is in Segoe UI Symbol and the macOS fonts but in neither of the two
// fonts a Debian desktop draws symbols from (DejaVu Sans, Noto Color Emoji);
// the same holds for the medium play triangle U+23F5 and the circled i U+24D8.
// They are inline SVG now (glyphs.js), and none of the three may come back as
// a character, in the desktop app or on the phone remote.
import { describe, it, expect } from 'vitest';
import { readdirSync, readFileSync, statSync } from 'node:fs';
import { dirname, join, relative } from 'node:path';
import { fileURLToPath } from 'node:url';
import { fileSource, srcOf } from './test/source.js';
import {
  INFO_ICON, MUTED_ICON, NEXT_ICON, PAUSE_ICON, PLAY_ICON, POWER_ICON, POWER_ICON_PATHS, PREV_ICON, REPEAT_ICON,
  SHUFFLE_ICON, STOP_ICON, THUMB_DOWN_ICON, THUMB_ICON, VOLUME_ICON, sized,
} from './glyphs.js';
import { THUMB_GLYPH, thumbText } from './savedsongs/thumb.js';

const SRC = dirname(fileURLToPath(import.meta.url));
const PHONE = join(SRC, '..', '..', '..', 'internal', 'webui', 'assets', 'index.html');

// The code points without a glyph on a stock Debian desktop.
const NO_FONT = [0x23F5, 0x23FB, 0x24D8];

function sourceFiles(dir, out = []) {
  for (const name of readdirSync(dir)) {
    const p = join(dir, name);
    if (statSync(p).isDirectory()) {
      if (name !== 'node_modules') sourceFiles(p, out);
    } else if (/\.(js|css|html|json)$/.test(name) && !/\.test\.js$/.test(name)) {
      out.push(p);
    }
  }
  return out;
}

function fontlessUses(text) {
  const hits = [];
  for (const cp of NO_FONT) {
    const forms = [
      String.fromCodePoint(cp),
      `&#${cp};`,
      `&#x${cp.toString(16)};`,
      `&#x${cp.toString(16).toUpperCase()};`,
      `\\u${cp.toString(16)}`,
      `\\u${cp.toString(16).toUpperCase()}`,
    ];
    for (const f of forms) if (text.includes(f)) hits.push(cp.toString(16) + ' as ' + JSON.stringify(f));
  }
  return hits;
}

describe('symbols a Debian desktop has no font for (#1948)', () => {
  it('are written nowhere in the desktop frontend', () => {
    const bad = [];
    for (const p of sourceFiles(SRC)) {
      const hits = fontlessUses(readFileSync(p, 'utf8'));
      if (hits.length) bad.push(relative(SRC, p) + ': ' + hits.join(', '));
    }
    expect(bad).toEqual([]);
  });

  it('are written nowhere on the phone remote', () => {
    expect(fontlessUses(readFileSync(PHONE, 'utf8'))).toEqual([]);
  });

  it('are SVG icons in the text colour, hidden from a screen reader', () => {
    for (const icon of [PLAY_ICON, POWER_ICON, INFO_ICON]) {
      expect(icon.startsWith('<svg class="glyph"')).toBe(true);
      expect(icon).toContain('currentColor');
      expect(icon).toContain('aria-hidden="true"');
      expect(fontlessUses(icon)).toEqual([]);
    }
    expect(PLAY_ICON).toContain('data-glyph="play"');
    expect(POWER_ICON).toContain(POWER_ICON_PATHS);
  });

  it('keep the power button named by its label, not by its icon', () => {
    const markup = fileSource('views/music/markup.js');
    const btn = markup.slice(markup.indexOf('id="powerBtn"'), markup.indexOf('</button>', markup.indexOf('id="powerBtn"')));
    // The template placeholders are matched as text; "$" + "{" keeps eslint
    // from reading them as a template literal written with plain quotes.
    const tpl = (expr) => '$' + '{' + expr + '}';
    expect(btn).toContain(`aria-label="${tpl("escapeAttr(t('controls.powerTitle'))")}"`);
    expect(btn).toContain(`title="${tpl("escapeAttr(t('controls.powerTitle'))")}"`);
    expect(btn).toContain(tpl('POWER_ICON'));
  });

  it('draws the remote\'s power key as a path, not as a label', () => {
    const remote = srcOf('remoteSvg');
    expect(remote).toContain("key('power', 16, 22, 80, 46, POWER_KEY)");
    expect(remote).toContain('$' + '{POWER_ICON_PATHS}');
  });

  it('shows the same icons in the UI 2.0 preview, not a second drawing', () => {
    const css = readFileSync(join(SRC, 'shell2', 'shell2.css'), 'utf8');
    expect(css).not.toMatch(/(pauseBtn|stopBtn|powerBtn)\)? > svg \{ display: none/);
    expect(css).not.toMatch(/vol-mute[^{]*::before/);
  });
});

// Discussion #2796: a symbol that stands for an action looks the same
// everywhere, so it is drawn in one place and is never an emoji.
describe('one action, one drawing', () => {
  // Thumbs, magnifiers, hearts, wastebasket, star emoji, shuffle, repeat,
  // speakers, the media keys, heavy plus and minus, the other crosses and
  // refresh arrows. Not here: the repeat emoji as the mark of a permanent
  // group (in the two files below), which is no repeat button.
  const EMOJI = [0x1F44D, 0x1F44E, 0x1F50D, 0x1F50E, 0x2764, 0x1F90D, 0x1F5D1, 0x2B50, 0x1F500, 0x1F501, 0x1F502,
    0x1F507, 0x1F508, 0x1F509, 0x1F50A, 0x23E9, 0x23EA, 0x23ED, 0x23EE, 0x23EF, 0x23F8, 0x23F9, 0x25B6, 0x2795, 0x2796, 0x2715, 0x2716, 0x21BA, 0x21BB];
  const PERMANENT_GROUP = ['views/boxpicker.js', 'views/multiroom.js'];
  // The confetti over the world map (main.js) is decoration.
  const CONFETTI = /const bits = \[/;
  // thumbText draws the thumbs these two texts carry.
  const DRAWN = /^\s*"savedSongs\.howto(Old)?":/;

  // The character itself, or its decimal or hex entity.
  const ANY = new RegExp(EMOJI.map((cp) => `${String.fromCodePoint(cp)}|&#${cp};|&#x0*${cp.toString(16)};`).join('|'), 'giu');
  const uses = (text) => [...new Set((text.match(ANY) || []).map((m) => (
    m.startsWith('&#') ? Number(m.slice(2, -1).replace(/^x/i, '0x')) : m.codePointAt(0))))];
  const code = (text) => text.replace(/\/\*[\s\S]*?\*\//g, '').split('\n')
    .filter((l) => !DRAWN.test(l) && !CONFETTI.test(l)).map((l) => l.replace(/(^|\s)\/\/.*$/, '')).join('\n');

  it('no emoji stands for an action in the app or its texts', () => {
    const bad = [];
    for (const p of sourceFiles(SRC)) {
      const rel = relative(SRC, p).replace(/\\/g, '/');
      const text = readFileSync(p, 'utf8');
      if (!uses(text).length) continue;
      const hits = uses(code(text)).filter((cp) => !(cp === 0x1F501 && PERMANENT_GROUP.includes(rel)));
      if (hits.length) bad.push(`${rel}: ${hits.map((cp) => cp.toString(16)).join(', ')}`);
    }
    expect(bad).toEqual([]);
  });

  it('each drawing is written once, and is the phone page\'s', () => {
    const all = sourceFiles(SRC).map((p) => readFileSync(p, 'utf8')).join('\n');
    const phone = readFileSync(PHONE, 'utf8');
    for (const icon of [PLAY_ICON, PAUSE_ICON, STOP_ICON, PREV_ICON, NEXT_ICON, SHUFFLE_ICON, REPEAT_ICON, VOLUME_ICON, MUTED_ICON, THUMB_ICON]) {
      for (const [shape] of icon.matchAll(/(?<=<path )d="[^"]+"|(?<=<(?:rect|line|polyline) )[^>]*[^>/]/g)) {
        expect(phone, shape).toContain(shape);
      }
    }
    for (const d of ['M8 5.5v13l10.5-6.5z', 'M7 10.5l4.1-7.3', 'M4 9h4l5-4v14l-5-4H4z', 'M3.5 11.5V10a4 4 0 0 1 4-4h13', 'M19.5 12a7.5 7.5 0 1 1-2.2-5.3']) {
      expect(all.split(d).length - 1, d).toBe(1);
    }
  });

  it('the remote in Settings, dark in every theme, keeps its icons light', () => {
    expect(readFileSync(join(SRC, 'style.css'), 'utf8')).toMatch(/\.rc-art \{ color: #e8e8e8;/);
  });

  it('a text names the thumbs with the button\'s drawing and stays safe', () => {
    const html = thumbText('<b>x</b> \u{1F44D} \u{1F44E}');
    expect(html).not.toContain('<b>');
    expect(html).toContain(THUMB_ICON);
    expect(html).toContain(THUMB_DOWN_ICON);
    expect(html.match(/class="visually-hidden"/g)).toHaveLength(2);
    expect(THUMB_GLYPH).toBe(sized(THUMB_ICON, 18));
  });
});
