// The round Play/Pause button of the UI 2.0 player: the icon and the words
// nowplaying.js writes, and how the sheet shows them. What it really draws is
// measured in the browser (e2e/specs/desktop-action-icons.spec.mjs).
import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { fileSource, srcOf } from '../test/source.js';

// Line endings follow the checkout; the rules below are matched on LF.
const css = readFileSync(new URL('./shell2.css', import.meta.url), 'utf8').replace(/\r\n/g, '\n');

describe('UI 2.0 transport buttons', () => {
  it('reads the symbols nowplaying.js and the markup write', () => {
    const bar = srcOf('renderNowPlayingBar');
    expect(bar).toContain("PLAY_ICON + ' ' + escapeHtml(t('controls.play'))");
    expect(bar).toContain("PAUSE_ICON + ' ' + escapeHtml(t('controls.pause'))");
    expect(fileSource('views/music/markup.js')).toContain('id="stopBtn">$' + '{STOP_ICON} ');
  });

  it('names the buttons where the preview mounts, and only there', () => {
    expect(srcOf('mountShell2')).toContain('nameTransport();');
    const name = srcOf('nameTransport');
    expect(name).toContain('new MutationObserver(sync)');
    // The words stay in the button (its accessible name); only a tooltip is
    // added.
    expect(name).not.toMatch(/textContent\s*=|innerHTML\s*=|aria-label/);
  });

  it('draws one round primary button and keeps the others quiet', () => {
    const rule = (sel) => {
      const i = css.indexOf(sel + ' {');
      expect(i, sel).toBeGreaterThan(0);
      return css.slice(i, css.indexOf('}', i));
    };
    const primary = rule('html.ui2 .ui2-player .controls #pauseBtn');
    expect(primary).toContain('background: var(--u-text)');
    expect(primary).toContain('color: var(--u-bg)');
    const quiet = rule('html.ui2 .ui2-player .controls > .btn,\nhtml.ui2 .ui2-player .volume-control .vol-step');
    expect(quiet).toContain('background: transparent');
    expect(quiet).toContain('border-radius: 50%');
    // The words are still there for a screen reader: hidden by size, not by
    // display or visibility.
    expect(rule('html.ui2 .ui2-player .controls :is(#pauseBtn, #stopBtn)')).toContain('font-size: 0');
    // The button's own icon shows (glyphs.js), no second drawing in the sheet.
    expect(css).toContain('.controls #pauseBtn > svg { width: 26px; height: 26px; }');
    expect(css).not.toMatch(/#(pauseBtn|stopBtn|powerBtn)[^{]*::before/);
    // Power is no transport control: it sits apart, at the right end of the
    // bar (2026-12-06), smaller than Stop and quiet until the speaker is on.
    expect(css).not.toContain('.controls #powerBtn');
    const power = rule('html.ui2 .ui2-player-power #powerBtn');
    expect(power).toContain('width: var(--u-target)');
    expect(power).toContain('color: var(--u-muted)');
    expect(power).toContain('font-size: 0');
    expect(power).toContain('background: transparent');
    // On is a solid disc in the filled-button pair, not a tint (#2209).
    const on = rule('html.ui2 .ui2-player-power #powerBtn.on');
    expect(on).toContain('background: var(--u-action)');
    expect(on).toContain('color: var(--u-on-action)');
    expect(on).toContain('box-shadow');
    // A press in flight keeps the lit glyph on the fill.
    expect(rule('html.ui2 .ui2-player-power #powerBtn.on:disabled')).toContain('color: var(--u-on-action)');
  });
});
