// UI 2.0 sidebar, a group that plays together is one thing (discussion #2296):
//  - no member row repeats "Playing": "Playing together (3)" over the group
//    already says it (the rows' accessible names still do);
//  - a playing speaker outside the group shows the classic layout's small
//    green speaker with sound waves after its name, not the word "Playing";
//  - the whole card of a group you control wears the green tint of "Playing"
//    while it plays, and the speaker whose keys you see wears it stronger,
//    with aria-current and without a bar (it read as a scroll bar);
//  - the same green on the row of a single speaker you control that plays
//    (after the group was taken apart, 2026-12-09), and no green on a paused
//    group you control.
//
//   E2E_PORT=4184 npx playwright test specs/desktop-ui2-group-as-one.spec.mjs --project=desktop

import { test, expect } from '../fixtures.mjs';
import { settle } from '../helpers/clock.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';
import { en } from '../helpers/i18n.mjs';

const LR = ROSTER.livingRoom;
const DR = ROSTER.dining;
const HA = ROSTER.hall;
const BR = ROSTER.bedroom;

// Living Room leads, Dining room and Hall follow; the same zone document on
// all three, the way a group's members report it.
const GROUP = {
  master: LR.deviceID,
  senderIP: LR.host,
  members: [LR, DR, HA].map((b) => ({ deviceID: b.deviceID, ip: b.host })),
};
const SCENARIO = {
  boxes: ['livingRoom', 'dining', 'hall', 'bedroom', 'terraceLeft'],
  // You control a follower, as in the report: the second row of the group.
  current: 'dining',
  playing: { livingRoom: 'PLAY_STATE', dining: 'PLAY_STATE', hall: 'PLAY_STATE', bedroom: 'PLAY_STATE' },
  zones: { livingRoom: GROUP, dining: GROUP, hall: GROUP },
  // Hall is behind the app, so its row keeps an "Update" chip in the group.
  boxPatches: { hall: { version: 'v1.0.10', build: '2026-09-30' } },
};

const PLAYING = en('ui2.pill.playing');
const pinned = (page) => page.locator('#ui2SpkLists .ui2-spk-pinned');
const pick = (page, b) => page.locator(`#ui2SpkLists .ui2-spk-pick[data-host="${b.host}"]`);

// The first every-speaker poll brings the zones and every play state.
async function groupShown(page) {
  await settle(page, 10_000);
  await expect(pinned(page)).toHaveClass(/\bis-group\b/);
  await expect(pinned(page).locator('.ui2-spk-row')).toHaveCount(3);
}

async function shot(page, name) {
  if (!process.env.E2E_SHOTS) return;
  await page.mouse.move(0, 0);
  await page.locator('#ui2SpkLists').screenshot({ path: `${process.env.E2E_SHOTS}/${name}.png` });
}

// The colours a row or card is compared with, read in the page's own theme.
async function colours(page) {
  return page.locator('#ui2SpkLists').evaluate((root) => {
    const probe = document.createElement('div');
    root.appendChild(probe);
    const bg = () => getComputedStyle(probe).backgroundColor;
    probe.style.background = 'color-mix(in srgb, var(--u-ok) 14%, var(--u-surface))';
    const tint = bg();
    probe.style.background = 'var(--u-selected)';
    const selected = bg();
    probe.remove();
    return { tint, selected };
  });
}
const bgOf = (loc) => loc.evaluate((el) => getComputedStyle(el).backgroundColor);

test.describe('UI 2.0 sidebar: a group that plays together', () => {
  test.use({ ui2: true, fakeClock: true, scenario: SCENARIO });

  test('1. says "Playing" once, over the group, and in every row name', async ({ app }) => {
    const { page } = app;
    await groupShown(page);
    await expect(pinned(page).locator('.ui2-spk-subhead')).toHaveText(`${en('ui2.side.together')} (3)`);
    // No row of the group shows "Playing", neither the word nor the mark.
    await expect(pinned(page).locator('[data-kind="playing"], .u-pill--ok')).toHaveCount(0);
    await expect(pinned(page).locator('.ui2-spk-list')).not.toContainText(PLAYING);
    // Every row still says it to a screen reader.
    await expect(pick(page, LR)).toHaveAccessibleName(`${LR.friendlyName}, ${PLAYING}, ${en('ui2.side.mainSpeaker')}`);
    await expect(pick(page, DR)).toHaveAccessibleName(`${DR.friendlyName}, ${PLAYING}`);
    await expect(pick(page, HA)).toHaveAccessibleName(new RegExp(`^${HA.friendlyName}, ${PLAYING}, `));
    // The other chips stay.
    await expect(pick(page, HA).locator('[data-chip="update"]')).toBeVisible();
  });

  test('2. is one card in the green tint, not the blue of a key, your row a stronger green', async ({ app }) => {
    const { page } = app;
    await groupShown(page);
    await expect(pinned(page)).toHaveClass(/\bhas-current\b/);
    await expect(page.locator('#ui2SpkLists [aria-current="true"]')).toHaveCount(1);
    await expect(pick(page, DR)).toHaveAttribute('aria-current', 'true');
    const look = await pinned(page).evaluate((root) => {
      const bg = (el) => getComputedStyle(el).backgroundColor;
      const bar = (el) => getComputedStyle(el, '::before').content;
      const card = root.querySelector('.ui2-spk-list');
      const rows = [...root.querySelectorAll('.ui2-spk-row')].map((li) => {
        const p = li.querySelector('.ui2-spk-pick');
        return { current: li.classList.contains('is-current'), bg: bg(p), bar: bar(p) };
      });
      const probe = document.createElement('div');
      probe.style.background = 'color-mix(in srgb, var(--u-ok) 14%, var(--u-surface))';
      root.appendChild(probe);
      const tint = bg(probe);
      probe.style.background = 'var(--u-selected)';
      const selected = bg(probe);
      probe.style.background = 'color-mix(in srgb, var(--u-ok) 26%, var(--u-surface))';
      const yours = bg(probe);
      probe.remove();
      return { card: bg(card), tint, selected, yours, rows };
    });
    const msg = JSON.stringify(look);
    expect(look.card, `the group's card is not tinted: ${msg}`).toBe(look.tint);
    // Not the blue a playing preset key wears (#1587).
    expect(look.card, `the group's card looks like a playing key: ${msg}`).not.toBe(look.selected);
    for (const r of look.rows) {
      // The other rows are transparent on the tinted card, yours is a
      // stronger green; no row has a bar beside the group's frame.
      expect(r.bg, `a row has the wrong ground: ${msg}`).toBe(r.current ? look.yours : 'rgba(0, 0, 0, 0)');
      expect(r.bar, `a row has a bar: ${msg}`).toBe('none');
    }
    // The others below are not tinted.
    const other = await pick(page, BR).evaluate((el) => getComputedStyle(el).backgroundColor);
    expect(other).not.toBe(look.tint);
    await shot(page, 'ui2-sidebar-group-as-one-dark');
  });

  test('3. a speaker playing on its own shows the green speaker mark, not the word', async ({ app }) => {
    const { page } = app;
    await groupShown(page);
    const mark = pick(page, BR).locator('.ui2-spk-name .ui2-spk-playing');
    await expect(mark).toBeVisible();
    await expect(mark).toHaveAttribute('role', 'img');
    await expect(mark).toHaveAccessibleName(PLAYING);
    await expect(mark).toHaveAttribute('title', PLAYING);
    await expect(pick(page, BR)).toHaveAccessibleName(`${BR.friendlyName}, ${PLAYING}`);
    // No word on screen, no pill.
    await expect(pick(page, BR)).not.toContainText(PLAYING);
    await expect(page.locator('#ui2SpkLists .u-pill[data-kind="playing"]')).toHaveCount(0);
    // The mark is green and stands right after the name, on its line.
    const geo = await pick(page, BR).evaluate((el) => {
      const m = el.querySelector('.ui2-spk-playing');
      const n = el.querySelector('.ui2-spk-text');
      const probe = document.createElement('span');
      probe.style.color = 'var(--u-ok)';
      el.appendChild(probe);
      const ok = getComputedStyle(probe).color;
      probe.remove();
      const a = m.getBoundingClientRect();
      const b = n.getBoundingClientRect();
      return { color: getComputedStyle(m).color, ok, gap: Math.round(a.left - b.right), top: a.top, bottom: a.bottom, nTop: b.top, nBottom: b.bottom };
    });
    const msg = JSON.stringify(geo);
    expect(geo.color, msg).toBe(geo.ok);
    expect(geo.gap, `the mark is not right after the name: ${msg}`).toBeGreaterThanOrEqual(0);
    expect(geo.gap, `the mark is not right after the name: ${msg}`).toBeLessThanOrEqual(10);
    expect(geo.top, `the mark is not on the name's line: ${msg}`).toBeGreaterThanOrEqual(geo.nTop - 2);
    expect(geo.bottom, `the mark is not on the name's line: ${msg}`).toBeLessThanOrEqual(geo.nBottom + 2);
    // An idle speaker shows nothing of the kind.
    await expect(pick(page, ROSTER.terraceLeft).locator('.ui2-spk-playing')).toHaveCount(0);
  });

  for (const theme of ['light', 'contrast']) {
    test.describe(`${theme} theme`, () => {
      test.use({ theme });

      test(`4. ${theme}: your row stays apart from the tinted group`, async ({ app }) => {
        const { page } = app;
        await groupShown(page);
        const look = await pinned(page).evaluate((root) => {
          const cur = root.querySelector('.ui2-spk-row.is-current .ui2-spk-pick');
          const other = root.querySelector('.ui2-spk-row:not(.is-current) .ui2-spk-pick');
          const s = (el) => ({ bar: getComputedStyle(el, '::before').content, outline: getComputedStyle(el).outlineStyle });
          return { cur: s(cur), other: s(other), contrast: document.documentElement.classList.contains('a11y-contrast') };
        });
        const msg = JSON.stringify(look);
        if (theme === 'contrast') expect(look.cur.bar, msg).not.toBe('none');
        else expect(look.cur.bar, msg).toBe('none');
        expect(look.other.bar, msg).toBe('none');
        if (theme === 'contrast') {
          expect(look.contrast, msg).toBe(true);
          // In the contrast theme your row is outlined as well.
          expect(look.cur.outline, msg).toBe('solid');
          expect(look.other.outline, msg).toBe('none');
        }
        await shot(page, `ui2-sidebar-group-as-one-${theme}`);
      });
    });
  }
});

// Discussion #2296, 2026-12-09: green means "the speaker you control plays",
// alone or in a group. Taking the group apart left the speaker you control
// playing on its own, and its row turned the selected blue.
test.describe('UI 2.0 sidebar: green follows playback, not the group', () => {
  test.describe('a single speaker you control that plays', () => {
    test.use({
      ui2: true,
      fakeClock: true,
      scenario: {
        boxes: ['livingRoom', 'dining', 'hall', 'bedroom', 'terraceLeft'],
        current: 'livingRoom',
        playing: { livingRoom: 'PLAY_STATE' },
      },
    });

    test('5. wears the green of a playing group, with the speaker mark and its bar', async ({ app }) => {
      const { page } = app;
      await settle(page, 10_000);
      await expect(pinned(page)).not.toHaveClass(/\bis-group\b/);
      const row = page.locator(`#ui2SpkLists .ui2-spk-row:has(.ui2-spk-pick[data-host="${LR.host}"])`);
      await expect(row).toHaveClass(/\bis-current\b/);
      await expect(row).toHaveClass(/\bis-playing\b/);
      await expect(pick(page, LR).locator('.ui2-spk-playing')).toBeVisible();
      await shot(page, 'ui2-sidebar-solo-playing-dark');
      const c = await colours(page);
      expect(await bgOf(pick(page, LR)), JSON.stringify(c)).toBe(c.tint);
      const bar = await pick(page, LR).evaluate((el) => getComputedStyle(el, '::before').content);
      expect(bar).not.toBe('none');
      // Another speaker is not tinted.
      expect(await bgOf(pick(page, DR))).not.toBe(c.tint);
    });
  });

  test.describe('a single speaker you control that does not play', () => {
    test.use({
      ui2: true,
      fakeClock: true,
      scenario: { boxes: ['livingRoom', 'dining', 'hall', 'bedroom', 'terraceLeft'], current: 'livingRoom', playing: { livingRoom: 'STOP_STATE' } },
    });

    test('6. keeps the selected blue', async ({ app }) => {
      const { page } = app;
      await settle(page, 10_000);
      await expect(pick(page, LR)).toHaveAttribute('aria-current', 'true');
      const c = await colours(page);
      expect(await bgOf(pick(page, LR)), JSON.stringify(c)).toBe(c.selected);
    });
  });

  test.describe('a paused group you control', () => {
    test.use({
      ui2: true,
      fakeClock: true,
      scenario: {
        ...SCENARIO,
        playing: { livingRoom: 'PAUSE_STATE', dining: 'PAUSE_STATE', hall: 'PAUSE_STATE' },
      },
    });

    test('7. shows the plain card with your row selected, not the green', async ({ app }) => {
      const { page } = app;
      await groupShown(page);
      await expect(pinned(page)).toHaveClass(/\bhas-current\b/);
      await expect(pinned(page)).not.toHaveClass(/\bis-playing\b/);
      await shot(page, 'ui2-sidebar-group-paused-dark');
      const c = await colours(page);
      const card = await bgOf(pinned(page).locator('.ui2-spk-list'));
      expect(card, JSON.stringify(c)).not.toBe(c.tint);
      expect(await bgOf(pick(page, DR)), JSON.stringify(c)).toBe(c.selected);
    });
  });
});
