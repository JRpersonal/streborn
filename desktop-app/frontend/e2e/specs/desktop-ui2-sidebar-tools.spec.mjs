// UI 2.0 sidebar, Jens 2026-12-06:
//  - "Search speakers again" sits in the sidebar, at the end of the logo's
//    row over the speaker list, not next to the Radio title, with a calmer
//    animation: the arrow turns while the search runs and finishes its turn
//    when it ends, the live region says "Searching for speakers..." and then
//    what was found; with reduced motion the arrow stands still;
//  - the speakers you control stand apart from the others: a panel of their
//    own, and a heading "Other speakers" with a divider over the rest;
//  - "Update all speakers" with "n need an update" in the Speakers head,
//    while speakers are behind, as the blue button of "Update now"; it runs
//    the same update-all path as the list's foot. It is NOT in the sidebar
//    (discussion #1587): the update card, the Update badge on every row and
//    the count on the Speakers tab already say it there.
//
//   E2E_PORT=4196 npx playwright test specs/desktop-ui2-sidebar-tools.spec.mjs --project=desktop
//   E2E_SHOTS=<dir> also saves the sidebar, dark and light.

import { test, expect } from '../fixtures.mjs';
import { en } from '../helpers/i18n.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';

const SHOTS = process.env.E2E_SHOTS || '';
const HALL = ROSTER.oldAgent;
const BEDROOM = ROSTER.bedroom;
const OLD = { version: 'v1.0.10', build: '2026-09-30' };
const NO_STICK = { '/api/stick/status': { status: 200, body: { mounted: false } } };
const nav = (page, view) => page.locator(`#ui2Tabs .ui2-nav-item[data-view="${view}"]`);

test.describe('Search speakers again', () => {
  test.use({ ui2: true, scenario: { bindings: { DiscoverBoxes: { delayMs: 1500 } } } });

  test('lives in the sidebar, at the end of the logo row over the speakers, not in Radio', async ({ app }) => {
    const { page } = app;
    const btn = page.locator('#ui2Sidebar .ui2-side-top #ui2SpkRescan');
    await expect(btn).toBeVisible();
    await expect(btn).toHaveAccessibleName(en('topbar.refreshTitle'));
    await expect(btn).toHaveAttribute('title', en('topbar.refreshTitle'));
    // Right of the logo, above the speaker list, at least a 24 px target.
    const b = await btn.boundingBox();
    const brand = await page.locator('#ui2Sidebar .ui2-brand').boundingBox();
    const lists = await page.locator('#ui2SpkLists').boundingBox();
    expect(b.x).toBeGreaterThanOrEqual(brand.x + 40);
    expect(b.y + b.height).toBeLessThanOrEqual(lists.y + 1);
    expect(b.width).toBeGreaterThanOrEqual(24);
    expect(b.height).toBeGreaterThanOrEqual(24);
    // Radio has no speaker search of its own any more.
    await nav(page, 'box').click();
    await expect(page.locator('#view-box')).toBeVisible();
    await expect(page.locator('#refreshBtn')).toBeHidden();
    await expect(page.locator('#view-box').getByRole('button', { name: en('topbar.refreshTitle') })).toHaveCount(0);
  });

  test('turns while it searches, says so, then says what it found, without a jump', async ({ app, mock }) => {
    const { page } = app;
    // The suite runs with reduced motion (playwright.config.mjs); this one
    // looks at the turn.
    await page.emulateMedia({ reducedMotion: 'no-preference' });
    const btn = page.locator('#ui2SpkRescan');
    const before = await mock.count('DiscoverBoxes');
    const box0 = await btn.boundingBox();
    const lists0 = await page.locator('#ui2SpkLists').boundingBox();
    await btn.click();
    await expect(btn).toHaveAttribute('aria-busy', 'true');
    await expect(btn).toHaveAttribute('aria-disabled', 'true');
    await expect(page.locator('#ui2SpkLists')).toHaveAttribute('aria-busy', 'true');
    const look = await btn.evaluate((el) => {
      const cs = getComputedStyle(el.querySelector('.ui2-spk-rescan-icon'));
      return { name: cs.animationName, timing: cs.animationTimingFunction, bg: getComputedStyle(el).backgroundColor };
    });
    expect(look.name).toBe('spin');
    expect(look.timing).toContain('cubic-bezier');
    // The tinted disc says "busy" besides the turn.
    expect(look.bg).not.toBe('rgba(0, 0, 0, 0)');
    if (SHOTS) await page.locator('#ui2Sidebar .ui2-side-top').screenshot({ path: `${SHOTS}/ui2-sidebar-rescan-busy.png` });
    // Nothing moves while it searches.
    const box1 = await btn.boundingBox();
    expect(box1).toEqual(box0);
    expect(await page.locator('#ui2SpkLists').boundingBox()).toEqual(lists0);
    // The live region says it, and then the result.
    await expect(page.locator('#ui2StateLive')).toHaveText(en('speaker.searching'));
    await expect(btn).not.toHaveAttribute('aria-busy', 'true', { timeout: 6000 });
    await expect(page.locator('#ui2StateLive')).toHaveText(/^Speakers found: \d+\.$/);
    expect(await mock.count('DiscoverBoxes')).toBeGreaterThan(before);
    // The arrow finishes its turn and stops.
    await expect(btn).not.toHaveClass(/is-busy/, { timeout: 3000 });
    expect(await btn.boundingBox()).toEqual(box0);
  });

  test('stands still with reduced motion and still shows that it searches', async ({ app }) => {
    const { page } = app;
    await page.emulateMedia({ reducedMotion: 'reduce' });
    const btn = page.locator('#ui2SpkRescan');
    await btn.click();
    await expect(btn).toHaveAttribute('aria-busy', 'true');
    const look = await btn.evaluate((el) => {
      const cs = getComputedStyle(el.querySelector('.ui2-spk-rescan-icon'));
      return { name: cs.animationName, opacity: cs.opacity, bg: getComputedStyle(el).backgroundColor };
    });
    expect(look.name).toBe('none');
    expect(Number(look.opacity)).toBeLessThan(1);
    expect(look.bg).not.toBe('rgba(0, 0, 0, 0)');
    await expect(page.locator('#ui2StateLive')).toHaveText(en('speaker.searching'));
    await expect(btn).not.toHaveAttribute('aria-busy', 'true', { timeout: 6000 });
    // No turn to finish: the busy look goes with the search.
    await expect(btn).not.toHaveClass(/is-busy/);
  });
});

test.describe('what you control stands apart', () => {
  for (const theme of ['dark', 'light', 'contrast']) {
    test.describe(theme, () => {
      test.use({ ui2: true, theme });

      test('a panel of its own, and the others under a heading on a divider', async ({ app }) => {
        const { page } = app;
        const pinned = page.locator('#ui2SpkLists .ui2-spk-pinned');
        await expect(pinned).toBeVisible();
        const head = page.locator('#ui2SpkOthersHead');
        await expect(head).toBeVisible();
        await expect(head).toHaveText(en('ui2.side.others'));
        await expect(page.getByRole('list', { name: en('ui2.side.others') })).toBeVisible();
        const look = await page.evaluate(() => {
          const cs = (sel) => getComputedStyle(document.querySelector(sel));
          const p = cs('#ui2SpkLists .ui2-spk-pinned');
          const h = getComputedStyle(document.querySelector('#ui2SpkOthersHead'), '::after');
          return {
            pinnedBg: p.backgroundColor,
            sideBg: cs('#ui2Sidebar').backgroundColor,
            pinnedBorder: p.borderTopWidth,
            pinnedRadius: p.borderTopLeftRadius,
            headBorder: h.borderTopWidth,
            headStyle: h.borderTopStyle,
          };
        });
        expect(look.pinnedBg).not.toBe(look.sideBg);
        expect(look.pinnedBorder).toBe('1px');
        expect(parseFloat(look.pinnedRadius)).toBeGreaterThan(0);
        expect(look.headBorder).toBe('1px');
        expect(look.headStyle).toBe('solid');
        // The heading sits below the panel, with room between them.
        const p = await pinned.boundingBox();
        const h = await head.boundingBox();
        expect(h.y).toBeGreaterThanOrEqual(p.y + p.height + 4);
        if (SHOTS && theme !== 'contrast') await page.locator('#ui2Sidebar').screenshot({ path: `${SHOTS}/ui2-sidebar-apart-${theme}.png` });
      });
    });
  }
});

test.describe('Update all speakers, while speakers are behind', () => {
  for (const theme of ['dark', 'light']) {
    test.describe(theme, () => {
      test.use({
        ui2: true,
        theme,
        scenario: {
          boxes: ['livingRoom', 'bedroom', 'office', 'oldAgent'],
          boxPatches: { bedroom: OLD },
          routes: NO_STICK,
          bindings: { RunFleetUpdate: { never: true } },
        },
      });

      // Discussion #1587: the sidebar's own big blue "Update all speakers"
      // repeated the card, the badges and the Speakers area, and dominated
      // the screen. After "Later" on the card the way to update every
      // speaker is the Speakers tab (it carries the count) and its head.
      test('is not in the sidebar; after Later the Speakers tab still leads to it', async ({ app, mock }) => {
        const { page } = app;
        const card = page.locator('#ui2Banners #speakerUpdateCard');
        await expect(card).toBeVisible();
        await expect(page.locator('#ui2Sidebar [data-chip="update"]')).toHaveCount(2);
        await expect(page.locator('#ui2Sidebar .ui2-upd-all')).toHaveCount(0);
        await expect(page.locator('#ui2SideUpdAllBtn')).toHaveCount(0);
        await card.locator('#sucLater').click();
        await expect(card).toBeHidden();
        // Still said in the sidebar, by every row's own Update badge.
        await expect(page.locator('#ui2Sidebar [data-chip="update"]').first()).toBeVisible();
        if (SHOTS) await page.screenshot({ path: `${SHOTS}/ui2-sidebar-no-update-all-${theme}.png` });
        const badge = page.locator('#ui2SpeakersBadge');
        await expect(badge).toBeVisible();
        await expect(badge).toHaveText('2');
        await nav(page, 'speakers').click();
        const btn = page.locator('#ui2SpkArea #ui2SpkUpdAllBtn');
        await expect(btn).toBeVisible();
        await btn.click();
        const body = page.locator('#warnBody');
        await expect(body).toContainText(en('updateAll.confirmLead'));
        await expect(body).toContainText(HALL.friendlyName);
        await expect(body).toContainText(BEDROOM.friendlyName);
        await page.locator('#warnCancel').click();
        expect(await mock.count('RunFleetUpdate')).toBe(0);
      });

      test('shows in the Speakers head next to All speakers and starts the same path', async ({ app, mock }) => {
        const { page } = app;
        await nav(page, 'speakers').click();
        const btn = page.locator('#ui2SpkArea #ui2SpkUpdAllBtn');
        // The banner above says it first; the button takes over after Later.
        await expect(page.locator('#speakerUpdateCard')).toBeVisible();
        await expect(btn).toBeHidden();
        await page.locator('#sucLater').click();
        await expect(btn).toBeVisible();
        await expect(btn).toHaveAccessibleName(en('ui2.updateAll.label.many', { n: 2 }));
        // The one filled button of the head, flat in the action colour.
        expect(await btn.evaluate((el) => getComputedStyle(el).backgroundImage)).toBe('none');
        // On the title's line, before "All speakers".
        const b = await btn.boundingBox();
        const all = await page.locator('#ui2SpkAll').boundingBox();
        expect(b.x + b.width).toBeLessThanOrEqual(all.x + 1);
        expect(Math.abs((b.y + b.height / 2) - (all.y + all.height / 2))).toBeLessThanOrEqual(4);
        if (SHOTS) await page.locator('#ui2SpkArea .spa-head').screenshot({ path: `${SHOTS}/ui2-speakers-head-update-all-${theme}.png` });
        await btn.click();
        await expect(page.locator('#warnBody')).toContainText(en('updateAll.confirmLead'));
        await page.locator('#warnCancel').click();
        expect(await mock.count('RunFleetUpdate')).toBe(0);
        // The list's foot says it with the same words, as the same blue button.
        await page.locator('#ui2SpkAll').click();
        const foot = page.locator('#view-speakers .spl-act[data-act="updateAll"]');
        await expect(foot).toHaveText(en('updateAll.title'));
        await expect(foot).toHaveAccessibleName(en('ui2.updateAll.label.many', { n: 2 }));
        await expect(page.locator('#view-speakers .spl-foot-text', { hasText: en('ui2.updateAll.due.many', { n: 2 }) })).toBeVisible();
      });
    });
  }
});

test.describe('Update all speakers, with every speaker current', () => {
  test.use({ ui2: true });

  test('is not offered in the Speakers head', async ({ app }) => {
    const { page } = app;
    await expect(page.locator('#ui2SpkRescan')).toBeVisible();
    await nav(page, 'speakers').click();
    await expect(page.locator('#ui2SpkAll')).toBeVisible();
    await expect(page.locator('#ui2SpkUpdAllBtn')).toBeHidden();
  });
});
