// desktop-favorites-reorder: moving a favourite in the UI 2.0 Favorites list
// (discussion #2278). A click on the row's body selects it, without playing
// anything, and the arrow keys then move it one place at a time (Home and End
// to the ends), keep it selected and save the order. Arrow keys in a text
// field or on a button do what they did. A drag by the handle slides the
// rows aside so a gap opens where the row will land, and drops it there; with
// less motion asked for the gap opens at once.
//
//   E2E_PORT=4201 npx playwright test specs/desktop-favorites-reorder.spec.mjs
//   E2E_WEBKIT=1 ... also runs it in WebKit (the macOS app's engine)
//   E2E_SHOTS=../../../docs/screenshots ... writes the screenshots

import { test, expect } from '../fixtures.mjs';

const NAMES = ['Rush Radio', 'Jazz Lounge', 'Classic FM', 'News 24', 'Chill Beats'];
const FAVORITES = NAMES.map((name, i) => ({
  stationuuid: `u-${i + 1}`, name, url: `http://example.com/${i + 1}`, bitrate: 128, starredAt: i + 1,
}));
const SEED = { seed: { extraStorage: { 'str.favStations': JSON.stringify(FAVORITES) } } };

const storedIds = (page) => page.evaluate(() => JSON.parse(localStorage.getItem('str.favStations') || '[]').map((s) => s.stationuuid));
const shot = (loc, name) => (process.env.E2E_SHOTS ? loc.screenshot({ path: `${process.env.E2E_SHOTS}/${name}` }) : null);
const row = (page, n) => page.locator('#searchResults .ui2-st').nth(n);
const grip = (page, n) => row(page, n).locator('.ui2-st-grip');
const names = (page) => page.locator('#searchResults .ui2-st .ui2-st-name');
const order = (ids) => ids.map((i) => NAMES[i]);
// The vertical shift of a row, from its computed transform (0 for none).
const shiftOf = (loc) => loc.evaluate((el) => {
  const m = getComputedStyle(el).transform;
  if (!m || m === 'none') return 0;
  return Math.round(new DOMMatrixReadOnly(m).m42);
});

async function openFavorites(page) {
  await page.locator('#favModeBtn').click();
  await expect(names(page)).toHaveText(NAMES);
  // The whole list in sight, so the mouse reaches every row.
  await row(page, NAMES.length - 1).scrollIntoViewIfNeeded();
}

// Clicks a row's name: part of its body, no control.
const clickBody = (page, n) => row(page, n).locator('.ui2-st-name').click();

// A handle that draws no focus ring: no outline and no ring shadow.
async function expectUnlit(loc) {
  const look = await loc.evaluate((el) => {
    const cs = getComputedStyle(el);
    return { outline: cs.outlineStyle, shadow: cs.boxShadow };
  });
  expect(look).toEqual({ outline: 'none', shadow: 'none' });
}

async function expectSelected(page, n) {
  await expect(row(page, n)).toHaveClass(/is-selected/);
  await expect(row(page, n)).toHaveAttribute('aria-current', 'true');
  await expect(page.locator('#searchResults .ui2-st.is-selected')).toHaveCount(1);
  await expect(grip(page, n)).toBeFocused();
}

test.describe('UI 2.0 Favorites, keyboard', () => {
  test.use({ ui2: true, scenario: SEED });

  test('a click on the row body selects it, and the arrows move it, keep it selected and save the order', async ({ app, mock }) => {
    const { page } = app;
    await openFavorites(page);
    await mock.resetCalls();

    await clickBody(page, 1);
    await expectSelected(page, 1);
    // Selecting plays nothing and changes nothing.
    await expect(row(page, 1).locator('.ui2-st-status')).toHaveText('');
    expect(await mock.count('PlayURL')).toBe(0);
    await expect(names(page)).toHaveText(NAMES);

    await page.keyboard.press('ArrowDown');
    await expect(names(page)).toHaveText(order([0, 2, 1, 3, 4]));
    await expectSelected(page, 2);
    await expect(page.locator('#ui2FavLive')).toHaveText('Jazz Lounge is now at position 3 of 5');
    expect(await storedIds(page)).toEqual(['u-1', 'u-3', 'u-2', 'u-4', 'u-5']);

    await page.keyboard.press('ArrowUp');
    await page.keyboard.press('ArrowUp');
    await expect(names(page)).toHaveText(order([1, 0, 2, 3, 4]));
    await expectSelected(page, 0);
    // Up on the first does nothing: no move, no push, and the handle is not
    // lit up (discussion #2278); the row's selection tint is the only mark.
    const pushes = await mock.count('PushFavoritesAt');
    await page.keyboard.press('ArrowUp');
    await expect(names(page)).toHaveText(order([1, 0, 2, 3, 4]));
    await expectSelected(page, 0);
    await expectUnlit(grip(page, 0));
    await expect(page.locator('#ui2FavLive')).toHaveText('Jazz Lounge is now at position 1 of 5');
    expect(await mock.count('PushFavoritesAt')).toBe(pushes);

    // End and Home take it to the ends; Down on the last does nothing.
    await page.keyboard.press('End');
    await expect(names(page)).toHaveText(order([0, 2, 3, 4, 1]));
    await expectSelected(page, 4);
    await page.keyboard.press('ArrowDown');
    await expect(names(page)).toHaveText(order([0, 2, 3, 4, 1]));
    await expectSelected(page, 4);
    await expectUnlit(grip(page, 4));
    await page.keyboard.press('Home');
    await expect(names(page)).toHaveText(order([1, 0, 2, 3, 4]));
    await expectSelected(page, 0);

    // Saved through the same path as before, and nothing played.
    expect(await storedIds(page)).toEqual(['u-2', 'u-1', 'u-3', 'u-4', 'u-5']);
    await mock.expectCalled('PushFavoritesAt');
    const push = await mock.last('PushFavoritesAt');
    expect(JSON.parse(push.args[2]).map((s) => s.stationuuid)).toEqual(['u-2', 'u-1', 'u-3', 'u-4', 'u-5']);
    expect(await mock.count('PlayURL')).toBe(0);

    await shot(page.locator('#searchResults'), 'ui2-favorites-selected.png');

    // The keyboard leaving the list ends the selection.
    await page.keyboard.press('Shift+Tab');
    await expect(page.locator('#searchResults .ui2-st.is-selected')).toHaveCount(0);
    // Escape on the handle ends it too.
    await grip(page, 2).focus();
    await expectSelected(page, 2);
    await page.keyboard.press('Escape');
    await expect(page.locator('#searchResults .ui2-st.is-selected')).toHaveCount(0);

    // Another row's body moves the selection; a press outside the list ends it.
    await clickBody(page, 3);
    await expectSelected(page, 3);
    await page.locator('.ui2-radio-title').click();
    await expect(page.locator('#searchResults .ui2-st.is-selected')).toHaveCount(0);
    await expect(page.locator('#searchResults .ui2-st[aria-current]')).toHaveCount(0);
  });

  test('the play button still plays, and a click on a button selects nothing', async ({ app, mock }) => {
    const { page } = app;
    await openFavorites(page);
    await mock.resetCalls();
    await row(page, 2).locator('[data-act="details"]').click();
    await expect(row(page, 2).locator('.ui2-st-details')).toBeVisible();
    await expect(page.locator('#searchResults .ui2-st.is-selected')).toHaveCount(0);
    // A click in the open details panel selects nothing either.
    await row(page, 2).locator('.ui2-st-details dl').click();
    await expect(page.locator('#searchResults .ui2-st.is-selected')).toHaveCount(0);
    await row(page, 0).locator('[data-act="play"]').click();
    await mock.expectCalled('PlayURL', { times: 1 });
    await expect(names(page)).toHaveText(NAMES);
  });

  test('arrow keys in the search field or on a row button do not move a favourite', async ({ app, mock }) => {
    const { page } = app;
    await openFavorites(page);
    await clickBody(page, 1);
    await expectSelected(page, 1);
    await mock.resetCalls();

    // The search field: the caret moves, the list does not.
    const field = page.locator('#searchQ');
    await field.click();
    await field.fill('abc');
    await page.keyboard.press('ArrowUp');
    await page.keyboard.press('ArrowDown');
    await expect(field).toHaveValue('abc');
    await expect(names(page)).toHaveText(NAMES);

    // The selected row's own buttons keep their arrow keys too.
    for (const act of ['fav', 'details', 'key']) {
      const btn = row(page, 1).locator(`[data-act="${act}"]`);
      await btn.focus();
      await page.keyboard.press('ArrowDown');
      await page.keyboard.press('ArrowUp');
      await expect(btn).toBeFocused();
      await expect(names(page)).toHaveText(NAMES);
    }
    expect(await storedIds(page)).toEqual(['u-1', 'u-2', 'u-3', 'u-4', 'u-5']);
    expect(await mock.count('PushFavoritesAt')).toBe(0);
    expect(await mock.count('PlayURL')).toBe(0);
  });
});

// A list longer than the window, scrolled down to its middle: the moves by
// the keys must leave the page where it was (discussion #2278: in the macOS
// app every arrow threw the pane back to its top), and scroll only as far as
// the moved row needs to stay in sight.
const LONG = Array.from({ length: 16 }, (_, i) => `Station ${String(i + 1).padStart(2, '0')}`);
const LONG_SEED = {
  seed: {
    extraStorage: {
      'str.favStations': JSON.stringify(LONG.map((name, i) => ({
        stationuuid: `l-${i + 1}`, name, url: `http://example.com/l${i + 1}`, bitrate: 128, starredAt: i + 1,
      }))),
    },
  },
};
const mainTop = (page) => page.locator('#ui2Main').evaluate((el) => el.scrollTop);
// The visible band of the main pane, and where row n stands in it.
const inView = (page, n) => row(page, n).evaluate((li) => {
  const v = document.getElementById('ui2Main').getBoundingClientRect();
  const r = li.getBoundingClientRect();
  return r.top >= v.top - 1 && r.bottom <= Math.min(v.bottom, window.innerHeight) + 1;
});

test.describe('UI 2.0 Favorites, a long list', () => {
  test.use({ ui2: true, scenario: LONG_SEED });

  test('the arrows move the row without moving the page, and scroll only to keep it in sight', async ({ app }) => {
    const { page } = app;
    await page.locator('#favModeBtn').click();
    await expect(names(page)).toHaveText(LONG);
    await row(page, 12).scrollIntoViewIfNeeded();
    const start = await mainTop(page);
    expect(start).toBeGreaterThan(0);

    // A row in the middle of the view: up and down leave the page alone.
    await clickBody(page, 9);
    await expectSelected(page, 9);
    const y = (await row(page, 9).boundingBox()).y;
    await page.keyboard.press('ArrowDown');
    await expectSelected(page, 10);
    expect(await mainTop(page)).toBe(start);
    await page.keyboard.press('ArrowUp');
    await expectSelected(page, 9);
    expect(await mainTop(page)).toBe(start);
    await expect.poll(async () => Math.round((await row(page, 9).boundingBox()).y)).toBe(Math.round(y));

    // End takes it far out of sight: the list follows only as far as needed,
    // so the row stands whole at the bottom edge, and Home brings it back up.
    await page.keyboard.press('End');
    await expectSelected(page, LONG.length - 1);
    await expect.poll(() => inView(page, LONG.length - 1)).toBe(true);
    await page.keyboard.press('Home');
    await expectSelected(page, 0);
    await expect.poll(() => inView(page, 0)).toBe(true);
    const top = await mainTop(page);
    // Down once from the top: still in sight, so nothing scrolls.
    await page.keyboard.press('ArrowDown');
    await expectSelected(page, 1);
    expect(await mainTop(page)).toBe(top);
  });
});

// dragTo carries row from by its handle until the pointer is a few pixels
// into row over (above its middle when going up, below it when going down),
// and leaves the button pressed.
async function dragTo(page, from, over) {
  const g = await grip(page, from).boundingBox();
  const target = await row(page, over).boundingBox();
  const y = over < from ? target.y + 6 : target.y + target.height - 6;
  await page.mouse.move(g.x + g.width / 2, g.y + g.height / 2);
  await page.mouse.down();
  await page.mouse.move(g.x + g.width / 2, y, { steps: 10 });
}

test.describe('UI 2.0 Favorites, drag by the handle', () => {
  test.use({ ui2: true, reducedMotion: 'no-preference', scenario: SEED });

  test('the rows make room where the dragged one will land, and it lands there', async ({ app, mock }) => {
    const { page } = app;
    await openFavorites(page);
    await mock.resetCalls();
    const h = Math.round((await row(page, 3).boundingBox()).height);

    // Row 3 carried up over row 1: rows 1 and 2 slide down by its height.
    await dragTo(page, 3, 1);
    const list = page.locator('#searchResults .ui2-st-list');
    await expect(list).toHaveAttribute('data-drop-at', '1');
    await expect(row(page, 3)).toHaveClass(/is-dragging/);
    // The neighbours glide (a transition, not a jump) to their places.
    expect(await row(page, 1).evaluate((el) => parseFloat(getComputedStyle(el).transitionDuration))).toBeGreaterThan(0.1);
    await expect.poll(() => shiftOf(row(page, 1))).toBe(h);
    await expect.poll(() => shiftOf(row(page, 2))).toBe(h);
    expect(await shiftOf(row(page, 0))).toBe(0);
    expect(await shiftOf(row(page, 4))).toBe(0);
    // Nothing is stored before the drop.
    expect(await storedIds(page)).toEqual(['u-1', 'u-2', 'u-3', 'u-4', 'u-5']);
    // The gap is empty: no frame drawn around it (discussion #2278, the
    // dashed outline read as a rendering fault).
    expect(await list.evaluate((el) => getComputedStyle(el, '::before').content)).toMatch(/^(none|normal)$/);
    await shot(page.locator('#searchResults'), 'ui2-favorites-drag-gap.png');

    // Back down to its own place first: the gap follows the pointer.
    const own = await row(page, 4).boundingBox();
    await page.mouse.move(own.x + 40, own.y - 4, { steps: 6 });
    await expect(list).toHaveAttribute('data-drop-at', '3');
    await expect.poll(() => shiftOf(row(page, 1))).toBe(0);
    // And up again, over row 1.
    const one = await row(page, 1).boundingBox();
    await page.mouse.move(one.x + 40, one.y + 6, { steps: 6 });
    await expect(list).toHaveAttribute('data-drop-at', '1');

    await page.mouse.up();
    await expect(names(page)).toHaveText(order([0, 3, 1, 2, 4]));
    expect(await storedIds(page)).toEqual(['u-1', 'u-4', 'u-2', 'u-3', 'u-5']);
    await mock.expectCalled('PushFavoritesAt');
    await expectSelected(page, 1);
    await expect(page.locator('#ui2FavLive')).toHaveText('News 24 is now at position 2 of 5');
    await expect(list).not.toHaveAttribute('data-drop-at');
    // Every row settles in its place.
    for (let n = 0; n < NAMES.length; n++) await expect.poll(() => shiftOf(row(page, n))).toBe(0);
  });

  test('a drag down lands below the row it was carried past; Escape drops it where it was', async ({ app }) => {
    const { page } = app;
    await openFavorites(page);
    const h = Math.round((await row(page, 0).boundingBox()).height);
    await dragTo(page, 0, 2);
    await expect(page.locator('#searchResults .ui2-st-list')).toHaveAttribute('data-drop-at', '2');
    await expect.poll(() => shiftOf(row(page, 1))).toBe(-h);
    await expect.poll(() => shiftOf(row(page, 2))).toBe(-h);
    expect(await shiftOf(row(page, 3))).toBe(0);
    await page.keyboard.press('Escape');
    await page.mouse.up();
    await expect(names(page)).toHaveText(NAMES);
    expect(await storedIds(page)).toEqual(['u-1', 'u-2', 'u-3', 'u-4', 'u-5']);
    await expect(page.locator('#searchResults .ui2-st-list')).not.toHaveAttribute('data-drop-at');
    // The rows glide back into place.
    for (let n = 0; n < NAMES.length; n++) await expect.poll(() => shiftOf(row(page, n))).toBe(0);

    await dragTo(page, 0, 2);
    await page.mouse.up();
    await expect(names(page)).toHaveText(order([1, 2, 0, 3, 4]));
    await expectSelected(page, 2);
  });
});

test.describe('UI 2.0 Favorites, less motion', () => {
  test.use({ ui2: true, reducedMotion: 'reduce', scenario: SEED });

  test('the gap opens at once, without a transition, and the drop still lands', async ({ app }) => {
    const { page } = app;
    await openFavorites(page);
    const h = Math.round((await row(page, 4).boundingBox()).height);
    await dragTo(page, 4, 2);
    await expect(page.locator('#searchResults .ui2-st-list')).toHaveAttribute('data-drop-at', '2');
    // No transition (the app's reduced-motion floor is a near-zero duration).
    expect(await row(page, 2).evaluate((el) => parseFloat(getComputedStyle(el).transitionDuration))).toBeLessThan(0.01);
    // Read once, right away: no animation to wait for.
    expect(await shiftOf(row(page, 2))).toBe(h);
    expect(await shiftOf(row(page, 3))).toBe(h);
    expect(await shiftOf(row(page, 1))).toBe(0);
    await page.mouse.up();
    await expect(names(page)).toHaveText(order([0, 1, 4, 2, 3]));
    await expectSelected(page, 2);

    // The keys move it at once as well.
    await page.keyboard.press('ArrowUp');
    await expect(names(page)).toHaveText(order([0, 4, 1, 2, 3]));
    await expectSelected(page, 1);
    for (let n = 0; n < NAMES.length; n++) expect(await shiftOf(row(page, n))).toBe(0);
  });
});

// Discussion #2476: a row carried past the list's top or bottom stays inside
// the list (never over the search row above it), the drag goes on while the
// pointer is outside the list, and letting go there drops it at the first or
// the last place.
const listBox = (page) => page.locator('#searchResults .ui2-st-list').boundingBox();
async function expectInsideList(page, n) {
  const l = await listBox(page);
  const r = await row(page, n).boundingBox();
  expect(r.y).toBeGreaterThanOrEqual(l.y - 1);
  expect(r.y + r.height).toBeLessThanOrEqual(l.y + l.height + 1);
}

test.describe('UI 2.0 Favorites, a drag past the list', () => {
  test.use({ ui2: true, scenario: SEED });

  test('a pointer below the list holds the row at the last place, and the drop lands there', async ({ app }) => {
    const { page } = app;
    await openFavorites(page);
    const g = await grip(page, 1).boundingBox();
    const vp = page.viewportSize();
    await page.mouse.move(g.x + g.width / 2, g.y + g.height / 2);
    await page.mouse.down();
    // Far below the last row, to the window's bottom edge.
    await page.mouse.move(g.x + g.width / 2, vp.height - 2, { steps: 12 });
    await expect(page.locator('#searchResults .ui2-st-list')).toHaveAttribute('data-drop-at', '4');
    await expect(row(page, 1)).toHaveClass(/is-dragging/);
    await expectInsideList(page, 1);
    await page.mouse.up();
    await expect(names(page)).toHaveText(order([0, 2, 3, 4, 1]));
    expect(await storedIds(page)).toEqual(['u-1', 'u-3', 'u-4', 'u-5', 'u-2']);
  });

  test('a pointer above the list holds the row under the search row, and the drop lands first', async ({ app }) => {
    const { page } = app;
    await openFavorites(page);
    const g = await grip(page, 3).boundingBox();
    await page.mouse.move(g.x + g.width / 2, g.y + g.height / 2);
    await page.mouse.down();
    // Up over the search row and the title, to the window's top edge.
    await page.mouse.move(g.x + g.width / 2, 2, { steps: 12 });
    await expect(page.locator('#searchResults .ui2-st-list')).toHaveAttribute('data-drop-at', '0');
    await expectInsideList(page, 3);
    const q = await page.locator('#searchQ').boundingBox();
    expect((await row(page, 3).boundingBox()).y).toBeGreaterThanOrEqual(q.y + q.height);
    await page.mouse.up();
    await expect(names(page)).toHaveText(order([3, 0, 1, 2, 4]));
    expect(await storedIds(page)).toEqual(['u-4', 'u-1', 'u-2', 'u-3', 'u-5']);
  });

  test('a lost pointer capture does not drop the drag, and a release outside the list still lands', async ({ app }) => {
    const { page } = app;
    await openFavorites(page);
    await dragTo(page, 2, 3);
    await expect(page.locator('#searchResults .ui2-st-list')).toHaveAttribute('data-drop-at', '3');
    // The engine lets the capture go while the button is still down (WebKit
    // does that): the row is still carried, now heard through the window.
    await grip(page, 2).evaluate((el) => {
      for (const id of [1, 2, 3]) { try { el.releasePointerCapture(id); } catch { /* not this one */ } }
      el.dispatchEvent(new PointerEvent('lostpointercapture', { pointerId: 1, bubbles: true }));
    });
    await expect(row(page, 2)).toHaveClass(/is-dragging/);
    const g = await grip(page, 2).boundingBox();
    await page.mouse.move(g.x + g.width / 2, 2, { steps: 12 });
    await expect(page.locator('#searchResults .ui2-st-list')).toHaveAttribute('data-drop-at', '0');
    await page.mouse.up();
    await expect(names(page)).toHaveText(order([2, 0, 1, 3, 4]));
  });

  test('a mouse let go outside the window drops the row at the last place', async ({ app }) => {
    const { page } = app;
    await openFavorites(page);
    await dragTo(page, 0, 2);
    const vp = page.viewportSize();
    const g = await grip(page, 0).boundingBox();
    // Without the handle's capture (an engine that let it go), a release
    // outside the window reaches no element and sends no pointerup: the
    // first move back in, without the button, ends the drag where the row
    // is, the last place.
    await grip(page, 0).evaluate((el) => {
      for (const id of [1, 2, 3]) { try { el.releasePointerCapture(id); } catch { /* not this one */ } }
    });
    await page.mouse.move(g.x + g.width / 2, vp.height + 120, { steps: 8 });
    await page.mouse.up();
    await page.mouse.move(g.x + g.width / 2, vp.height - 40, { steps: 2 });
    await expect(names(page)).toHaveText(order([1, 2, 3, 4, 0]));
    await expect(row(page, 4)).not.toHaveClass(/is-dragging/);
  });
});

test.describe('UI 2.0 Favorites, a drag past a long list', () => {
  test.use({ ui2: true, scenario: LONG_SEED });

  test('the pane scrolls along to the list\'s end, and the row lands last', async ({ app }) => {
    const { page } = app;
    await page.locator('#favModeBtn').click();
    await expect(names(page)).toHaveText(LONG);
    const g = await grip(page, 2).boundingBox();
    const vp = page.viewportSize();
    await page.mouse.move(g.x + g.width / 2, g.y + g.height / 2);
    await page.mouse.down();
    await page.mouse.move(g.x + g.width / 2, vp.height + 60, { steps: 12 });
    // The pane scrolls on its own until the list's last row is in sight
    // (WebKit headless takes longer than the default 5 s for it).
    await expect.poll(() => inView(page, LONG.length - 1), { timeout: 15_000 }).toBe(true);
    await expect(page.locator('#searchResults .ui2-st-list')).toHaveAttribute('data-drop-at', String(LONG.length - 1));
    // The carried row stays in the pane, not below it.
    const pane = await page.locator('#ui2Main').boundingBox();
    const r = await row(page, 2).boundingBox();
    expect(r.y + r.height).toBeLessThanOrEqual(Math.min(pane.y + pane.height, vp.height) + 1);
    await page.mouse.up();
    const want = LONG.filter((_, i) => i !== 2).concat(LONG[2]);
    await expect(names(page)).toHaveText(want);
  });
});

// Discussion #2476 (18 Dec): the carried row never leaves the favourites
// list, at any text size, wherever the pointer goes; it moves only up and
// down; letting go out there drops it at that end. The Large and Extra large
// text sizes zoom the body, and a shift worked out on screen but set as is
// carried the row 15 or 30 percent further, out of the list and the pane.
const SCALES = [['Normal', ''], ['Large', 'a11y-scale-l'], ['Extra large', 'a11y-scale-xl']];
const setScale = (page, cls) => page.evaluate((c) => {
  const el = document.documentElement;
  el.classList.remove('a11y-scale-l', 'a11y-scale-xl');
  if (c) el.classList.add(c);
}, cls);
const dropAt = (page) => page.locator('#searchResults .ui2-st-list');
// Waits for the pane's scroll along to end: two reads a few frames apart.
async function settled(page) {
  await expect.poll(async () => {
    const a = await mainTop(page);
    await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));
    return a === await mainTop(page);
  }, { timeout: 10_000 }).toBe(true);
}
// The carried row n stands inside the list and inside the part of the pane
// on screen, at its own left edge (x).
async function expectHeld(page, n, x) {
  const m = await page.evaluate((k) => {
    const r = document.querySelectorAll('#searchResults .ui2-st')[k].getBoundingClientRect();
    const l = document.querySelector('#searchResults .ui2-st-list').getBoundingClientRect();
    const p = document.getElementById('ui2Main').getBoundingClientRect();
    return {
      top: r.top, bottom: r.bottom, left: r.left,
      listTop: l.top, listBottom: l.bottom, paneTop: Math.max(p.top, 0), paneBottom: Math.min(p.bottom, window.innerHeight),
    };
  }, n);
  expect(m.top).toBeGreaterThanOrEqual(m.listTop - 1);
  expect(m.bottom).toBeLessThanOrEqual(m.listBottom + 1);
  expect(m.top).toBeGreaterThanOrEqual(m.paneTop - 1);
  expect(m.bottom).toBeLessThanOrEqual(m.paneBottom + 1);
  expect(Math.abs(m.left - x)).toBeLessThanOrEqual(1);
}

for (const [list, seed, all] of [['a short list', SEED, NAMES], ['a long list', LONG_SEED, LONG]]) {
  test.describe(`UI 2.0 Favorites, ${list} holds the carried row at every text size`, () => {
    test.use({ ui2: true, scenario: seed });

    for (const [label, cls] of SCALES) {
      test(`${label}: a pointer far below, then far above the list keeps the row inside it`, async ({ app }) => {
        const { page } = app;
        await setScale(page, cls);
        await page.locator('#favModeBtn').click();
        await expect(names(page)).toHaveText(all);
        await row(page, 2).scrollIntoViewIfNeeded();
        const g = await grip(page, 2).boundingBox();
        const x = (await row(page, 2).boundingBox()).x;
        const vp = page.viewportSize();
        await page.mouse.move(g.x + g.width / 2, g.y + g.height / 2);
        await page.mouse.down();
        // Far below the window and off to the side.
        await page.mouse.move(g.x + 300, vp.height + 200, { steps: 15 });
        await expect(dropAt(page)).toHaveAttribute('data-drop-at', String(all.length - 1), { timeout: 10_000 });
        await settled(page);
        await expectHeld(page, 2, x);
        // Far above the window: over the search row, the title and the bar.
        await page.mouse.move(g.x + 300, -200, { steps: 15 });
        await expect(dropAt(page)).toHaveAttribute('data-drop-at', '0', { timeout: 10_000 });
        await settled(page);
        await expectHeld(page, 2, x);
        await page.mouse.up();
        await expect(names(page)).toHaveText([all[2], ...all.filter((_, i) => i !== 2)]);
      });
    }
  });
}

test.describe('UI 2.0 Favorites, the handle\'s target', () => {
  test.use({ ui2: true, scenario: SEED });

  // Discussion #2476: a finger needs 44 by 44 px; the dots stay as small.
  test('a press anywhere in 44 by 44 px around the dots takes the handle, and drags from there', async ({ app }) => {
    const { page } = app;
    await openFavorites(page);
    const b = await grip(page, 1).boundingBox();
    expect(Math.round(b.width)).toBe(24);
    const c = { x: b.x + b.width / 2, y: b.y + b.height / 2 };
    for (const [dx, dy] of [[-21, -21], [21, -21], [-21, 21], [21, 21]]) {
      const hit = await page.evaluate(([px, py]) => {
        const el = document.elementFromPoint(px, py);
        const g = el && el.closest('.ui2-st-grip');
        return g ? g.dataset.i : null;
      }, [c.x + dx, c.y + dy]);
      expect(hit, `${dx},${dy}`).toBe('1');
    }
    // A press at the frame's corner carries the row.
    const target = await row(page, 3).boundingBox();
    await page.mouse.move(c.x - 20, c.y + 20);
    await page.mouse.down();
    await page.mouse.move(c.x - 20, target.y + target.height - 6, { steps: 10 });
    await expect(row(page, 1)).toHaveClass(/is-dragging/);
    await page.mouse.up();
    await expect(names(page)).toHaveText(order([0, 2, 3, 1, 4]));
  });
});
