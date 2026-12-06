// UI 2.0 sidebar, two group edits that did not show what they did (Jens,
// 2026-12-06):
//  - "+" on a speaker gave no sign that the speaker was joining, so a second
//    click looked like the thing to do. Inside the 600 ms coalesce window that
//    second click cancelled the first (group.js toggles), after it the edit
//    raced the first one. Now the "+" turns into a spinner, the row says
//    "Joining the group..." until the speakers report it, and further clicks
//    send nothing.
//  - a fixed group made from a group that already played kept its frame but
//    never got the "Fixed group" line: the repaint signature did not carry the
//    flag, so the poll that brought `permanent` changed nothing on screen.
//
//   E2E_PORT=4188 npx playwright test specs/desktop-ui2-group-edit-feedback.spec.mjs --project=desktop

import { test, expect } from '../fixtures.mjs';
import { settle, runFor } from '../helpers/clock.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';
import { en } from '../helpers/i18n.mjs';

const LR = ROSTER.livingRoom;
const BR = ROSTER.bedroom;
const DR = ROSTER.dining;

const zoneOf = (...boxes) => ({
  master: boxes[0].deviceID,
  senderIP: boxes[0].host,
  members: boxes.map((b) => ({ deviceID: b.deviceID, ip: b.host })),
});

const row = (page, host) => page.locator('#ui2SpkLists .ui2-spk-row')
  .filter({ has: page.locator(`.ui2-spk-pick[data-host="${host}"]`) });
const act = (page, host) => row(page, host).locator('.ui2-spk-act');
const pinned = (page) => page.locator('#ui2SpkLists .ui2-spk-pinned');
// setZone is the speaker's side: what GetZoneState answers from now on.
const setZone = (page, host, doc) => page.evaluate(([h, d]) => { window.__strMock.state.zones[h] = d; }, [host, doc]);

async function shot(page, name) {
  if (!process.env.E2E_SHOTS) return;
  await page.mouse.move(0, 0);
  await page.locator('#ui2SpkLists').screenshot({ path: `${process.env.E2E_SHOTS}/${name}.png` });
}

test.describe('UI 2.0 sidebar: "+" while the speaker joins', () => {
  test.use({
    ui2: true,
    fakeClock: true,
    // Forming a zone takes the speakers several seconds.
    scenario: { bindings: { FormZone: { value: { ok: true }, delayMs: 6_000 } } },
  });

  test('1. the "+" turns into a spinner, the row says it joins, and a second click sends nothing', async ({ app, mock }) => {
    const { page } = app;
    // "+" needs the first every-speaker poll (play state and zones).
    await settle(page, 10_000);
    const plus = act(page, BR.host);
    await expect(plus).toHaveAttribute('data-act', 'add');
    await expect(plus).toHaveText('+');
    await expect(row(page, BR.host).locator('.ui2-spk-busy')).toHaveCount(0);
    await mock.resetCalls();

    await plus.click();
    // At once, before the speakers answered anything.
    await expect(plus).toHaveClass(/\bpending\b/);
    await expect(plus).toHaveAttribute('aria-disabled', 'true');
    await expect(plus).toHaveAttribute('aria-busy', 'true');
    await expect(plus).toHaveAccessibleName(en('ui2.side.adding', { name: BR.friendlyName }));
    await expect(plus.locator('.ui2-spk-spin')).toBeVisible();
    await expect(plus).not.toContainText('+');
    const busy = row(page, BR.host).locator('.ui2-spk-busy');
    await expect(busy).toHaveText(en('ui2.side.joining'));
    await expect(busy).toBeVisible();
    await shot(page, 'ui2-sidebar-joining');
    // A second click inside the coalesce window used to cancel the first, and
    // Enter on the focused button is the same click.
    await plus.click({ force: true });
    await plus.focus();
    await page.keyboard.press('Enter');
    await runFor(page, 1_000);
    await mock.expectCalled('FormZone', { times: 1 });
    const call = await mock.last('FormZone');
    expect(call.args[0]).toBe(LR.host);
    expect(JSON.stringify(call.args[2].slaves)).toContain(BR.host);
    // Still running: still the spinner, and one more click sends nothing.
    await expect(plus).toHaveClass(/\bpending\b/);
    await plus.click({ force: true });
    await runFor(page, 2_000);
    expect(await mock.count('FormZone')).toBe(1);

    // The speakers accepted it: Bedroom stands in the group at once
    // (optimistic), still marked until the zone poll shows it, and its "-"
    // does nothing yet either.
    await runFor(page, 4_000);
    const minus = act(page, BR.host);
    await expect(pinned(page).locator(`.ui2-spk-pick[data-host="${BR.host}"]`)).toBeVisible();
    await expect(minus).toHaveAttribute('data-act', 'remove');
    await expect(minus).toHaveAttribute('aria-disabled', 'true');
    await expect(row(page, BR.host).locator('.ui2-spk-busy')).toHaveText(en('ui2.side.joining'));
    await minus.click({ force: true });
    await runFor(page, 1_000);
    expect(await mock.count('FormZone')).toBe(1);
    expect(await mock.count('DissolveZone')).toBe(0);

    // The speakers report the group: the mark goes, "-" is a "-" again.
    const group = zoneOf(LR, BR);
    await setZone(page, LR.host, group);
    await setZone(page, BR.host, group);
    await expect(async () => {
      await runFor(page, 2_000);
      await expect(minus).not.toHaveClass(/\bpending\b/, { timeout: 100 });
    }).toPass({ timeout: 20_000 });
    await expect(minus).toHaveText('−');
    await expect(minus).not.toHaveAttribute('aria-disabled', 'true');
    await expect(row(page, BR.host).locator('.ui2-spk-busy')).toHaveCount(0);
    expect(await mock.count('FormZone')).toBe(1);
  });

  test.describe('reduced motion', () => {
    test.use({ reducedMotion: 'reduce' });

    test('2. the spinner stands still, and still reads as busy', async ({ app }) => {
      const { page } = app;
      await settle(page, 10_000);
      const plus = act(page, BR.host);
      await plus.click();
      const spin = plus.locator('.ui2-spk-spin');
      await expect(spin).toBeVisible();
      expect(await spin.evaluate((el) => getComputedStyle(el).animationName)).toBe('none');
      await expect(row(page, BR.host).locator('.ui2-spk-busy')).toHaveText(en('ui2.side.joining'));
    });
  });
});

test.describe('UI 2.0 sidebar: a group made fixed', () => {
  const GROUP = zoneOf(LR, DR);

  test.describe('from a group that already plays', () => {
    test.use({
      ui2: true,
      scenario: {
        boxes: ['livingRoom', 'bedroom', 'dining'],
        playing: { livingRoom: 'PLAY_STATE', dining: 'PLAY_STATE' },
        zones: { livingRoom: GROUP, dining: GROUP },
      },
    });

    test('3. the frame says "Fixed group" as soon as the main speaker reports it', async ({ app, mock }) => {
      const { page } = app;
      await expect(pinned(page)).toHaveClass(/\bis-group\b/, { timeout: 15_000 });
      await expect(pinned(page).locator('.ui2-spk-row')).toHaveCount(2);
      await expect(pinned(page).locator('.ui2-spk-fixed')).toHaveCount(0);

      // Speakers > Groups: the same two speakers, kept permanently.
      await page.locator('#ui2Tabs .ui2-nav-item[data-view="speakers"]').click();
      await page.locator('#ui2SpkSubnav .spa-sub[data-route="groups"]').click();
      await expect(page.locator('#view-multiroom > .ui2-grp')).toBeVisible();
      await expect(page.locator('#zonePermanent')).toBeChecked();
      await expect(page.locator(`#ui2GrpFixedEditor .zone-card.master[data-id="${LR.deviceID}"]`)).toBeVisible();
      const include = page.getByRole('button', { name: `Include ${DR.friendlyName}` });
      if ((await include.getAttribute('aria-pressed')) !== 'true') await include.click();
      await expect(include).toHaveAttribute('aria-pressed', 'true');
      await page.locator('#zoneCreate').click();
      await mock.expectCalled('FormZone', { pred: (c) => c.args[0] === LR.host && c.args[2].permanent === true, times: 1 });

      // The main speaker now reports the same members, as a fixed group.
      await setZone(page, LR.host, { ...GROUP, permanent: true });
      const fixed = pinned(page).locator('.ui2-spk-fixed');
      await expect(fixed).toHaveText(en('ui2.speakers.groups.pillFixed'), { timeout: 15_000 });
      await expect(pinned(page)).toHaveClass(/\bis-fixed\b/);
      await shot(page, 'ui2-sidebar-fixed-group-created');
    });
  });

  test.describe('after a restart', () => {
    test.use({
      ui2: true,
      scenario: {
        boxes: ['livingRoom', 'bedroom', 'dining'],
        playing: { livingRoom: 'PLAY_STATE', dining: 'PLAY_STATE' },
        zones: { livingRoom: { ...GROUP, permanent: true }, dining: GROUP },
      },
    });

    test('4. a fixed group says so from the first paint with its zone', async ({ app }) => {
      const { page } = app;
      await expect(pinned(page).locator('.ui2-spk-fixed')).toHaveText(en('ui2.speakers.groups.pillFixed'), { timeout: 15_000 });
      await expect(pinned(page).locator('.ui2-spk-row')).toHaveCount(2);
    });
  });
});
