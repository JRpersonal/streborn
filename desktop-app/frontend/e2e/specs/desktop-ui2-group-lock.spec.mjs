// UI 2.0 sidebar: the lock of the group that plays turns a group for now into
// a fixed one and back (shell2/grouplock.js). Only the saved record changes, so
// no press here may form, take apart or wake anything.
//
//   E2E_PORT=4471 npx playwright test specs/desktop-ui2-group-lock.spec.mjs --project=desktop
//   E2E_SHOTS=<dir> adds pictures of the whole window.

import { test, expect } from '../fixtures.mjs';
import { settle, runFor } from '../helpers/clock.mjs';
import { noHorizontalOverflow } from '../helpers/layout.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';
import { en } from '../helpers/i18n.mjs';

const SHOTS = process.env.E2E_SHOTS;
const LR = ROSTER.livingRoom;
const BR = ROSTER.bedroom;
const DR = ROSTER.dining;

const zoneOf = (extra, ...boxes) => ({
  master: boxes[0].deviceID, senderIP: boxes[0].host, permanentToggle: true, ...extra,
  members: boxes.map((b) => ({ deviceID: b.deviceID, ip: b.host })),
});
const scenarioOf = (extra, more = {}) => {
  const z = zoneOf(extra, LR, BR, DR);
  return {
    boxes: ['livingRoom', 'kitchen', 'bedroom', 'dining', 'hall', 'terraceLeft', 'office'],
    playing: { livingRoom: 'PLAY_STATE', bedroom: 'PLAY_STATE', dining: 'PLAY_STATE' },
    zones: { livingRoom: z, bedroom: z, dining: z },
    ...more,
  };
};

const pinned = (page) => page.locator('#ui2SpkLists .ui2-spk-pinned');
const lock = (page) => pinned(page).locator('.ui2-spk-lock');
const note = (page) => pinned(page).locator('.ui2-spk-locknote');
const undo = (page) => note(page).locator('.ui2-spk-lockundo');
const sent = async (mock) => (await mock.calls('SetGroupPermanent')).map((c) => c.args);
// reach is how high the area is that a press on the lock counts in, and how
// much of it lies on a speaker's row.
const reach = (page) => lock(page).evaluate((el) => {
  const r = el.getBoundingClientRect();
  let height = 0;
  let onRow = 0;
  const rows = [...el.closest('ul').querySelectorAll('.ui2-spk-row')].map((x) => x.getBoundingClientRect().bottom);
  for (let y = Math.floor(r.top) - 20; y < r.bottom + 30; y++) {
    if (!el.contains(document.elementFromPoint(r.left + r.width / 2, y))) continue;
    height += 1;
    if (y < Math.max(...rows)) onRow += 1;
  }
  return { height, onRow };
});
async function untouched(mock) {
  for (const b of ['FormZone', 'DissolveZone', 'ForgetPermanentGroup', 'WakeBox', 'SetBoxVolume', 'Pause', 'Stop', 'Resume', 'PlayURL']) expect(await mock.count(b), b).toBe(0);
}
const isOpen = async (page) => {
  await expect(lock(page)).toHaveAttribute('aria-pressed', 'false');
  await expect(lock(page)).toHaveText(en('ui2.side.lock.group'));
  await expect(lock(page)).toHaveAccessibleName(en('ui2.side.lock.makeFixed'));
  await expect(pinned(page)).not.toHaveClass(/\bis-fixed\b/);
};
const isShut = async (page) => {
  await expect(lock(page)).toHaveAttribute('aria-pressed', 'true');
  await expect(lock(page)).toHaveText(en('ui2.speakers.groups.pillFixed'));
  await expect(lock(page)).toHaveAccessibleName(en('ui2.side.lock.release'));
  await expect(pinned(page)).toHaveClass(/\bis-fixed\b/);
};

test.describe('a group for now', () => {
  test.use({ ui2: true, fakeClock: true, scenario: scenarioOf({}) });

  test('1. a press makes it fixed, the note says so, Undo takes it back', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 10_000);
    await isOpen(page);
    const before = await lock(page).boundingBox();
    // At least 24 px take the press, none of them on the row above.
    expect(await reach(page)).toMatchObject({ onRow: 0 });
    expect((await reach(page)).height).toBeGreaterThanOrEqual(24);
    await mock.resetCalls();

    await lock(page).click();
    await isShut(page);
    expect(await sent(mock)).toEqual([[LR.host, LR.port, true, false]]);
    await expect(note(page)).toContainText(en('ui2.side.lock.nowFixed', { members: `${BR.friendlyName} and ${DR.friendlyName}`, main: LR.friendlyName }));
    await runFor(page, 100);
    await expect(page.locator('#ui2SpkLive')).toContainText(LR.friendlyName);
    // The lock stays where it was.
    const after = await lock(page).boundingBox();
    expect(Math.abs(after.y - before.y)).toBeLessThan(1);
    expect(Math.abs(after.height - before.height)).toBeLessThan(1);

    await runFor(page, 600);
    await undo(page).focus();
    await page.keyboard.press('Enter');
    await isOpen(page);
    await expect(lock(page)).toBeFocused();
    await expect(note(page)).toHaveCount(0);
    expect((await sent(mock))[1]).toEqual([LR.host, LR.port, false, true]);
    await runFor(page, 12_000);
    await isOpen(page);
    await untouched(mock);
  });

  test('2. a double click is one press, and the note goes by itself', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 10_000);
    await lock(page).dblclick();
    await isShut(page);
    expect(await sent(mock)).toHaveLength(1);
    await page.mouse.move(0, 0);
    await runFor(page, 13_000);
    await expect(note(page)).toHaveCount(0);
    await isShut(page);
  });

  test('3. Speakers > Groups shows the new state at once', async ({ app }) => {
    const { page } = app;
    await settle(page, 10_000);
    await page.locator('#ui2Tabs .ui2-nav-item[data-view="speakers"]').click();
    await page.locator('#ui2SpkSubnav .spa-sub[data-route="groups"]').click();
    const card = (sec) => page.locator(`#view-multiroom .ui2-grp-sec[data-sec="${sec}"] .ui2-grp-card[data-kind="zone"]`);
    await expect(card('now')).toHaveCount(1);
    await lock(page).click();
    await expect(card('fixed')).toContainText(en('ui2.speakers.groups.pillFixed'));
    await expect(card('now')).toHaveCount(0);
    await lock(page).focus();
    await runFor(page, 1_000);
    await page.keyboard.press('Space');
    await expect(card('now')).toHaveCount(1);
    await expect(card('fixed')).toHaveCount(0);
  });
});

// The note leaves with Undo and the rows below move up under the pointer.
for (const at of [0.1, 0.5, 0.9]) {
  test.describe(`Undo at ${at}`, () => {
    test.use({ ui2: true, fakeClock: true, scenario: scenarioOf({}) });
    test('9. a double click on Undo presses nothing else', async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 10_000);
      await lock(page).click();
      await runFor(page, 1_000);
      const r = await undo(page).boundingBox();
      await mock.resetCalls();
      await undo(page).dblclick({ position: { x: r.width * at, y: r.height / 2 } });
      await expect(note(page)).toHaveCount(0);
      await isOpen(page);
      await runFor(page, 3_000);
      expect(await sent(mock)).toEqual([[LR.host, LR.port, false, true]]);
      await expect(pinned(page).locator('.ui2-spk-row')).toHaveCount(3);
      // The speaker you control is still the same one.
      await expect(page.locator('#ui2SpkLists .ui2-spk-pick[aria-current="true"]')).toHaveAttribute('data-host', LR.host);
      await untouched(mock);
      // The list takes presses again.
      await lock(page).click();
      await isShut(page);
    });
  });
}

// The note scrolls into view there, and its Undo comes under the pointer.
test.describe('a low window with a larger group', () => {
  const five = [LR, BR, DR, ROSTER.hall, ROSTER.office];
  const z = zoneOf({}, ...five);
  const keys = ['livingRoom', 'bedroom', 'dining', 'hall', 'office'];
  const all = (v) => Object.fromEntries(keys.map((k) => [k, v]));
  test.use({ ui2: true, fakeClock: true, scenario: { ...scenarioOf({}), playing: all('PLAY_STATE'), zones: all(z) } });
  test('10. the note comes into view once, with its Undo', async ({ app }) => {
    const { page } = app;
    await page.setViewportSize({ width: 1000, height: 536 });
    await settle(page, 10_000);
    await lock(page).click();
    await expect(undo(page)).toBeAttached();
    const seen = () => undo(page).evaluate((el) => {
      const r = el.getBoundingClientRect();
      return [r.top + 1, r.bottom - 1].every((y) => el.contains(document.elementFromPoint(r.left + r.width / 2, y)));
    });
    expect(await seen()).toBe(true);
    if (SHOTS) await page.screenshot({ path: `${SHOTS}/low-window-note.png` });
    // Scrolled away by the user, it stays away.
    await note(page).evaluate((el) => { for (let p = el.parentElement; p; p = p.parentElement) p.scrollTop = 0; });
    expect(await seen()).toBe(false);
    await runFor(page, 6_000);
    await expect(undo(page)).toBeAttached();
    expect(await seen()).toBe(false);
  });
  for (const height of [536, 600]) {
    test(`13. a double click on the lock is one press at ${height}`, async ({ app, mock }) => {
      const { page } = app;
      await page.setViewportSize({ width: 1000, height });
      await settle(page, 10_000);
      await expect(pinned(page).locator('.ui2-spk-row')).toHaveCount(5);
      await lock(page).dblclick();
      await expect(note(page)).toBeVisible();
      await runFor(page, 1_000);
      expect(await sent(mock)).toEqual([[LR.host, LR.port, true, false]]);
      await isShut(page);
      await expect(note(page)).toBeVisible();
      await expect(undo(page)).toBeInViewport({ ratio: 1 });
      await untouched(mock);
    });
  }
});

test.describe('the answer got lost', () => {
  test.use({ ui2: true, fakeClock: true, scenario: scenarioOf({}, { bindings: { SetGroupPermanent: { error: 'timed out', delayMs: 2_000 } } }) });
  test('11. a speaker that did save it gets the success note', async ({ app }) => {
    const { page } = app;
    await settle(page, 10_000);
    await lock(page).click();
    await page.evaluate((h) => { window.__strMock.state.zones[h].permanent = true; }, LR.host);
    await runFor(page, 3_000);
    await isShut(page);
    await expect(note(page)).toContainText(en('ui2.side.lock.nowFixed', { members: `${BR.friendlyName} and ${DR.friendlyName}`, main: LR.friendlyName }));
    await expect(note(page)).not.toHaveAttribute('role', 'alert');
    await expect(undo(page)).toBeVisible();
  });
});

test.describe('a name being typed on the Groups page', () => {
  const base = scenarioOf({}, { bindings: { SetGroupPermanent: { value: { ok: true, permanent: true }, delayMs: 2_000 } } });
  test.use({ ui2: true, fakeClock: true, scenario: { ...base, boxes: [...base.boxes, 'terraceRight'] } });
  test('12. is left alone when the speaker answers', async ({ app }) => {
    const { page } = app;
    await settle(page, 10_000);
    await page.locator('#ui2Tabs .ui2-nav-item[data-view="speakers"]').click();
    await page.locator('#ui2SpkSubnav .spa-sub[data-route="groups"]').click();
    const name = page.locator('#stereoName');
    await expect(name).toBeAttached();
    await lock(page).click();
    await name.evaluate((el) => { for (let d = el.closest('details'); d; d = d.parentElement.closest('details')) d.open = true; });
    await name.fill('Patio');
    await name.evaluate((el) => { el.setSelectionRange(3, 3); window.__field = el; });
    await runFor(page, 3_000);
    await expect(lock(page)).not.toHaveAttribute('aria-busy', 'true');
    expect(await page.evaluate(() => {
      const el = document.activeElement;
      return [el === window.__field, el.id, el.selectionStart, el.value];
    })).toEqual([true, 'stereoName', 3, 'Patio']);
  });
});

test.describe('a slow speaker', () => {
  test.use({ ui2: true, fakeClock: true, scenario: scenarioOf({}, { bindings: { SetGroupPermanent: { value: { ok: true, permanent: true }, delayMs: 8_000 } } }) });

  test('4. polls with the old state do not open the lock while the speaker answers', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 10_000);
    const polls = await mock.count('GetZoneState');
    await page.evaluate(() => {
      window.__opened = 0;
      new MutationObserver(() => {
        const b = document.querySelector('.ui2-spk-lock');
        if (!b || b.getAttribute('aria-pressed') !== 'true') window.__opened += 1;
      }).observe(document.getElementById('ui2SpkLists'), { subtree: true, childList: true, attributes: true });
    });
    await lock(page).click();
    await isShut(page);
    await expect(lock(page)).toHaveAttribute('aria-busy', 'true');
    await lock(page).click({ force: true });
    // A zone round of its own in the middle of it, as the Groups page runs.
    await page.locator('#ui2Tabs .ui2-nav-item[data-view="speakers"]').click();
    await page.locator('#ui2SpkSubnav .spa-sub[data-route="groups"]').click();
    await runFor(page, 6_000);
    expect(await mock.count('GetZoneState')).toBeGreaterThan(polls);
    await isShut(page);
    await expect(note(page)).toHaveCount(0);
    const closed = await page.evaluate(() => window.__opened);
    expect(closed).toBe(0);
    expect(await sent(mock)).toHaveLength(1);
    await page.evaluate((h) => { window.__strMock.state.zones[h].permanent = true; }, LR.host);
    await runFor(page, 3_000);
    await expect(note(page)).toBeVisible();
    await expect(lock(page)).not.toHaveAttribute('aria-busy', 'true');
    expect(await page.evaluate(() => window.__opened)).toBe(0);
  });
});

for (const [name, binding, key] of [
  ['the group is gone', { value: { ok: false, code: 'no-group' } }, 'ui2.side.lock.failNoGroup'],
  ['it cannot be saved', { value: { ok: false, code: 'save-failed', error: 'x' } }, 'ui2.side.lock.failSave'],
  ['the software is too old after all', { value: { ok: false, code: 'too-old' } }, 'ui2.side.lock.failOld'],
  ['there is no answer', { error: 'timed out' }, 'ui2.side.lock.failNoAnswer'],
]) {
  test.describe(`a failure: ${name}`, () => {
    test.use({ ui2: true, fakeClock: true, scenario: scenarioOf({}, { bindings: { SetGroupPermanent: binding } }) });
    test('5. the lock goes back and the note says why', async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 10_000);
      await lock(page).click();
      await isOpen(page);
      await expect(note(page)).toHaveText(en(key, { name: LR.friendlyName }));
      await expect(note(page)).toHaveAttribute('role', 'alert');
      await expect(undo(page)).toHaveCount(0);
      await expect(page.locator('#errorModal')).toBeHidden();
      await untouched(mock);
    });
  });
}

test.describe('a fixed group with guests', () => {
  test.use({ ui2: true, fakeClock: true, scenario: scenarioOf({ permanentWithGuests: true }) });
  test('6. the lock is closed, and a press lets it go', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 10_000);
    await isShut(page);
    await lock(page).click();
    await isOpen(page);
    expect(await sent(mock)).toEqual([[LR.host, LR.port, false, false]]);
    await expect(note(page)).toContainText(en('ui2.side.lock.nowLoose'));
    await runFor(page, 600);
    await undo(page).click();
    expect((await sent(mock))[1]).toEqual([LR.host, LR.port, true, true]);
    await isShut(page);
  });
});

test.describe('older speaker software', () => {
  for (const permanent of [true, false]) {
    test.describe(permanent ? 'fixed' : 'for now', () => {
      test.use({ ui2: true, scenario: scenarioOf({ permanentToggle: undefined, permanent }) });
      test('7. no button, the plain mark as before', async ({ app }) => {
        const { page } = app;
        await expect(pinned(page).locator('.ui2-spk-row')).toHaveCount(3, { timeout: 15_000 });
        await expect(lock(page)).toHaveCount(0);
        await expect(pinned(page).locator('.ui2-spk-fixed')).toHaveCount(permanent ? 1 : 0);
        if (permanent) expect(await pinned(page).locator('.ui2-spk-fixed').evaluate((el) => getComputedStyle(el).borderTopWidth)).toBe('0px');
      });
    });
  }
});

// Nothing is cut off and nothing overlaps, in every theme and text size.
const LOOKS = [
  ['de', 'dark', 1], ['de', 'light', 1], ['ar', 'dark', 1], ['de', 'contrast', 1], ['fi', 'dark', 3], ['de', 'light', 2],
];
for (const [appLocale, theme, scale] of LOOKS) {
  test.describe(`look ${appLocale} ${theme} ${scale}`, () => {
    test.use({ ui2: true, fakeClock: true, theme, appLocale, scale: String(scale), scenario: scenarioOf({}) });
    test('8. open, closed with its note', async ({ app }) => {
      const { page } = app;
      await settle(page, 10_000);
      for (const width of [1000, 1240, 1600]) {
        await page.setViewportSize({ width, height: 800 });
        for (const shut of [false, true]) {
          await expect(lock(page)).toHaveAttribute('aria-pressed', String(shut));
          if (shut) await expect(undo(page)).toBeVisible();
          await noHorizontalOverflow(page);
          // Words without a box, in the muted colour, on the frame's line.
          await page.mouse.move(700, 400);
          const look = await lock(page).evaluate((el) => {
            const c = getComputedStyle(el);
            const ul = el.closest('ul').getBoundingClientRect();
            const r = el.getBoundingClientRect();
            const probe = document.createElement('i');
            probe.style.color = 'var(--u-muted)';
            el.appendChild(probe);
            const muted = getComputedStyle(probe).color;
            probe.remove();
            return { border: c.borderTopWidth, ground: c.backgroundColor, muted: c.color === muted, onLine: r.top < ul.bottom && r.bottom > ul.bottom - 2 };
          });
          expect(look).toEqual({ border: '0px', ground: 'rgba(0, 0, 0, 0)', muted: true, onLine: true });
          const inside = await pinned(page).evaluate((el) => {
            const p = el.getBoundingClientRect();
            return [...el.querySelectorAll('.ui2-spk-lock, .ui2-spk-locknote p, .ui2-spk-lockundo')]
              .every((x) => { const r = x.getBoundingClientRect(); return r.left >= p.left - 1 && r.right <= p.right + 1 && (x.matches('button') || x.scrollWidth <= x.clientWidth + 1); });
          });
          expect(inside).toBe(true);
          if (SHOTS) {
            await page.mouse.move(700, 400);
            await page.screenshot({ path: `${SHOTS}/${appLocale}-${theme}-${scale}-${width}-${shut ? 'closed-note' : 'open'}.png` });
          }
          if (!shut) { await lock(page).click(); await expect(undo(page)).toBeVisible(); }
        }
        await runFor(page, 600);
        await undo(page).click();
        await runFor(page, 1_000);
      }
      if (SHOTS) {
        await lock(page).click();
        await page.mouse.move(700, 400);
        await runFor(page, 15_000);
        await page.screenshot({ path: `${SHOTS}/${appLocale}-${theme}-${scale}-1600-closed.png` });
      }
    });
  });
}
