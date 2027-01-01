// The group volume slider names itself (groupvolrow.js). In UI 2.0 it stands
// in the player in place of the speaker's own volume while a group plays, and
// its caption was hidden there: an owner of a SoundTouch 20 + Lifestyle group
// took it for the speaker's own volume and reported that UI 2.0 had no group
// volume, only the per-speaker sliders under Levels (mail, 2026-12-07).
import { describe, it, expect, beforeAll } from 'vitest';
import { readFileSync, readdirSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';
import { setLocale, t, tIn } from './i18n/index.js';
import { GROUP_VOLUME_ID, groupVolumeRowHTML, groupVolumeTitle, volStepHTML } from './groupvolrow.js';

const here = dirname(fileURLToPath(import.meta.url));
const read = (rel) => readFileSync(join(here, rel), 'utf8');
const bundleDir = join(here, 'i18n', 'bundles');
const bundles = readdirSync(bundleDir).filter((f) => f.endsWith('.json'));

beforeAll(() => { setLocale('en'); });

describe('the group volume row', () => {
  it('labels the slider with a real label, not just an aria-label', () => {
    const html = groupVolumeRowHTML(t, true);
    expect(html).toContain(`id="${GROUP_VOLUME_ID}"`);
    expect(html).toContain(`<label class="group-vol-label muted small" for="${GROUP_VOLUME_ID}">Group volume</label>`);
    // The accessible name is the visible word (label in name).
    expect(html).toContain('aria-label="Group volume"');
  });

  it('has a place for the level beside the name, out of the accessible name', () => {
    const html = groupVolumeRowHTML(t, true);
    expect(html).toContain('<span class="group-vol-val muted small" id="groupVolumeVal" aria-hidden="true"></span>');
  });

  it('says on hover that it moves every speaker and keeps their levels', () => {
    expect(groupVolumeTitle(t, false)).toBe(t('group.volumeTitle'));
    expect(groupVolumeRowHTML(t, false)).toContain(`title="${t('group.volumeTitle')}"`);
  });

  // The shell writes its wheel hint only on sliders without a title of their
  // own (mount.js wireSliders), so the group slider carries it itself in UI 2.0.
  it('keeps the UI 2.0 wheel hint next to it, and leaves it out in the classic layout', () => {
    expect(groupVolumeTitle(t, true)).toBe(`${t('group.volumeTitle')}\n${t('ui2.slider.wheelHint')}`);
    expect(groupVolumeTitle(t, false)).not.toContain(t('ui2.slider.wheelHint'));
  });

  it('escapes the translated words', () => {
    const evil = (k) => (k === 'group.volumeLabel' ? 'A "b" <c>' : k);
    const html = groupVolumeRowHTML(evil, false);
    expect(html).toContain('aria-label="A &quot;b&quot; &lt;c&gt;"');
    expect(html).toContain('>A &quot;b&quot; &lt;c&gt;</label>');
  });

  it('puts minus before and plus after the slider, named by what they move', () => {
    const html = groupVolumeRowHTML(t, true);
    const at = ['id="groupVolDown"', `id="${GROUP_VOLUME_ID}"`, 'id="groupVolUp"'].map((x) => html.indexOf(x));
    expect(at.every((i) => i > 0)).toBe(true);
    expect([...at].sort((a, b) => a - b)).toEqual(at);
    expect(html).toContain('aria-label="Quieter: Group volume"');
    expect(html).toContain('aria-label="Louder: Group volume"');
    expect(volStepHTML(t, 1, 'A "b" <c>', '')).toContain('aria-label="Louder: A &quot;b&quot; &lt;c&gt;"');
  });

  it('follows the language', () => {
    expect(groupVolumeRowHTML((k) => tIn('fr', k), true)).toContain('>Volume du groupe</label>');
  });
});

describe('the group volume tooltip strings', () => {
  it('is in every bundle, without an em dash', () => {
    expect(bundles.length).toBeGreaterThanOrEqual(14);
    for (const f of bundles) {
      const b = JSON.parse(read(join('i18n', 'bundles', f)));
      expect(b['group.volumeTitle'], `group.volumeTitle missing in ${f}`).toBeTruthy();
      expect(b['group.volumeTitle']).not.toContain('—');
      expect(b['group.volumeLabel'], `group.volumeLabel missing in ${f}`).toBeTruthy();
    }
  });
});

describe('the player shows the name', () => {
  const css = read('shell2/shell2.css');
  const group = read('views/music/group.js');

  it('builds the row from groupvolrow.js, both layouts', () => {
    expect(group).toContain('groupVolumeRowHTML(t, !!slot)');
    expect(group).not.toContain('<input type="range" id="groupVolume"');
  });

  // The rule that hid the caption in the player is what made the slider look
  // like the speaker's own volume.
  it('no longer hides the caption in the player', () => {
    expect(css).not.toMatch(/\.ui2-player-groupvol \.group-vol-row > \.muted\s*\{\s*display:\s*none/);
    expect(css).not.toMatch(/\.ui2-player-groupvol[^{]*\.group-vol-label[^{]*\{[^}]*display:\s*none/);
    // Over the slider's own row, so the player keeps its height, and in its
    // grid, so the row is never narrower than the name.
    expect(css).toMatch(/\.ui2-player-groupvol \.group-vol-label \{[^}]*grid-area: 1 \/ 1 /);
    expect(css).toMatch(/\.ui2-player-groupvol \.group-vol-row \{[^}]*min-width: min-content;/);
  });
});
