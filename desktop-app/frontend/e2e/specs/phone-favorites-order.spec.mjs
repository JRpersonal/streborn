// phone-favorites-order: the phone remote's favourites move in an Edit mode
// (discussion #2476: outside it a tap plays), by a drag handle, by the arrow
// keys on it, and by up and down arrow buttons on the row a tap selected;
// their names stay on one line where a pointer can hover
// and wrap on a touch screen (discussion #2478), and its
// Pandora list shows each station's cover (#1409) and a star that keeps the
// station in Favourites (#1663), where it plays through the Pandora call.
//
//   E2E_PORT=4194 npx playwright test specs/phone-favorites-order.spec.mjs
//   E2E_SHOTS=../../../docs/screenshots ... writes the screenshots

import { test, expect } from '../fixtures.mjs';
import { PHONE } from '../../testkit/demo-data.mjs';

const FAVS = [
  ...PHONE.FAVORITES,
  { stationuuid: 'pandora:111', name: 'Jazz Radio', source: 'pandora', location: '111', itemType: 'stationurl' },
];
const PANDORA = {
  status: 'READY',
  stations: [
    { name: 'Jazz Radio', location: '111', type: 'stationurl', art: `${PHONE.ART_HOST}/jazz.svg` },
    { name: 'Rock Radio', location: '222', type: 'stationurl' },
  ],
};
// A list longer than the screen, with names too long for one line.
const LONG = [
  'Rush favorites', 'Shuffle', 'Gypsy Soul: New Flamenco', 'We Are Messengers Radio', 'Scott Stapp Collection',
  'Lang Lang Radio', 'Josiah Queen Radio', 'Gypsy Passion: New Flamenco', 'Synchronicity', 'Itzhak Perlman Radio',
  'Favourite Chopin', 'Shepherd Moons', '- TOP 100 - DJ Charts - / - REMIX DEEJAY RADIO - CLUB RADIO - HOUSE - EDM',
  'Bayern 3', 'Deutschlandfunk Kultur', 'Radio Paradise Main Mix', 'SomaFM Groove Salad', 'FIP', 'BBC Radio 6 Music', 'KCRW Eclectic 24',
].map((name, i) => ({ stationuuid: `l${i}`, name, url: `http://example.com/l${i}`, bitrate: 128 }));

const shot = (loc, name) => (process.env.E2E_SHOTS ? loc.screenshot({ path: `${process.env.E2E_SHOTS}/${name}` }) : null);
const rows = (page) => page.locator('#favResults .fav-row');
const grip = (page, n) => rows(page).nth(n).locator('.fav-grip');
const names = (page) => page.locator('#favResults .fav-row .fav-name');
const orderPosts = (phone) => phone.handler.calls.filter((c) => c.method === 'POST' && c.url.endsWith('/api/favorites/order'));

async function openBrowse(page, count, { edit = true } = {}) {
  await expect(page.locator('#presets .preset')).toHaveCount(6);
  await page.locator('#tabBrowse').click();
  await expect(page.locator('#panelBrowse')).toBeVisible();
  await expect(rows(page)).toHaveCount(count);
  if (!edit) return;
  await page.locator('#favEdit').click();
  await expect(page.locator('#favEdit')).toHaveText('Done');
}

// The middle of an element on screen.
async function centre(loc) {
  const b = await loc.boundingBox();
  return { x: b.x + b.width / 2, y: b.y + b.height / 2 };
}

test.describe('favourites, short list', () => {
  test.use({
    phoneOverrides: {
      '/api/favorites': { status: 200, body: FAVS },
      '/api/favorites/order': { status: 200, body: { ok: true, count: 3, at: 1 } },
      '/api/pandora/stations': { status: 200, body: PANDORA },
      '/api/pandora/play': { status: 200, body: { ok: true } },
    },
  });

  // Discussion #2476, v1.18.0: a tap on a favourite plays it, so the list
  // shows no handle and moves nothing until Edit is on.
  test('outside Edit mode a tap plays and nothing can move', async ({ phone }) => {
    const { page } = phone;
    await openBrowse(page, FAVS.length, { edit: false });
    await expect(page.locator('#favEdit')).toHaveText('Edit');
    await expect(page.locator('#favResults .fav-grip, #favResults .fav-arrow')).toHaveCount(0);
    await expect(page.locator('#favGripHint')).toHaveClass('vh');
    await shot(page.locator('#panelBrowse'), 'phone-favorites-normal.png');
    await rows(page).nth(0).locator('.fav-play').focus();
    await page.keyboard.press('ArrowDown');
    await expect(names(page)).toHaveText(['KEXP', 'Classic FM', 'Jazz Radio']);
    const played = page.waitForRequest((r) => r.url().endsWith('/api/play') && r.method() === 'POST');
    await rows(page).nth(0).locator('.fav-play').click();
    expect(JSON.parse((await played).postData()).url).toBe('http://example.com/kexp');
    expect(orderPosts(phone).length).toBe(0);
  });

  test('in Edit mode a tap selects without playing, the arrows move it, Done leaves', async ({ phone }) => {
    const { page } = phone;
    await openBrowse(page, FAVS.length);
    await expect(page.locator('#favGripHint')).toHaveClass('msg');
    await expect(page.locator('#favGripHint')).toBeVisible();
    await rows(page).nth(0).locator('.fav-play').click();
    await expect(rows(page).nth(0).locator('.fav-play')).toHaveAttribute('aria-pressed', 'true');
    // The selected row carries the arrows in place of its star; the others keep theirs.
    await expect(rows(page).nth(0).locator('.fav-star')).toHaveCount(0);
    await expect(rows(page).nth(0).locator('.fav-up')).toHaveAttribute('aria-label', 'Move KEXP up');
    await expect(rows(page).nth(0).locator('.fav-up')).toHaveAttribute('aria-disabled', 'true');
    await expect(rows(page).nth(1).locator('.fav-star')).toHaveCount(1);
    await shot(page.locator('#panelBrowse'), 'phone-favorites-edit.png');
    const sent = page.waitForRequest((r) => r.url().endsWith('/api/favorites/order') && r.method() === 'POST');
    await rows(page).nth(0).locator('.fav-down').click();
    expect(JSON.parse((await sent).postData())).toEqual({ ids: ['s8', 's7', 'pandora:111'] });
    await expect(names(page)).toHaveText(['Classic FM', 'KEXP', 'Jazz Radio']);
    // The moved row stays selected and its down arrow keeps the focus.
    await expect(rows(page).nth(1).locator('.fav-down')).toBeFocused();
    await expect(page.locator('#favLive')).toHaveText('KEXP is now at position 2 of 3');
    // Up on the top row says where it is and saves nothing.
    await rows(page).nth(1).locator('.fav-up').click();
    await expect(names(page)).toHaveText(['KEXP', 'Classic FM', 'Jazz Radio']);
    await expect.poll(() => orderPosts(phone).length).toBe(2);
    // aria-disabled keeps it focusable and tappable, Playwright calls it not enabled.
    await rows(page).nth(0).locator('.fav-up').click({ force: true });
    await expect(page.locator('#favLive')).toHaveText('KEXP is now at position 1 of 3');
    expect(orderPosts(phone).length).toBe(2);
    // A second tap lets the row go again.
    await rows(page).nth(0).locator('.fav-play').click();
    await expect(page.locator('#favResults .fav-arrow')).toHaveCount(0);
    expect(phone.handler.calls.filter((c) => c.url.endsWith('/api/play')).length).toBe(0);
    await page.locator('#favEdit').click();
    await expect(page.locator('#favEdit')).toHaveText('Edit');
    await expect(page.locator('#favResults .fav-grip')).toHaveCount(0);
  });

  test('in Edit mode every favourite has a handle', async ({ phone }) => {
    const { page } = phone;
    await openBrowse(page, FAVS.length);
    await expect(page.locator('#favResults .fav-move')).toHaveCount(0);
    await expect(page.locator('#favResults .fav-grip')).toHaveCount(FAVS.length);
    await expect(grip(page, 1)).toHaveAttribute('aria-label', 'Move Classic FM');
    await expect(grip(page, 1)).toHaveAttribute('aria-describedby', 'favGripHint');
    await expect(page.locator('#favGripHint')).toHaveText('Drag handle to reorder, or click entry and use ↑ / ↓ arrows');
    // Discussion #2476: the tooltip says both ways, the handle is the desktop
    // app's six dots on a 44 by 44 target, and the section reads as a heading.
    await expect(grip(page, 1)).toHaveAttribute('title', 'Drag handle to reorder, or click entry and use ↑ / ↓ arrows');
    await expect(grip(page, 1).locator('svg circle')).toHaveCount(6);
    const gb = await grip(page, 1).boundingBox();
    expect(gb.width).toBeGreaterThanOrEqual(44);
    expect(gb.height).toBeGreaterThanOrEqual(44);
    const head = await page.locator('#lblFavSec').evaluate((el) => {
      const c = getComputedStyle(el);
      return { text: el.textContent, transform: c.textTransform, size: parseFloat(c.fontSize), weight: Number(c.fontWeight), spacing: c.letterSpacing };
    });
    expect(head).toEqual({ text: 'Your favourites', transform: 'none', size: 16, weight: 600, spacing: 'normal' });
    // Only the handle takes the touch from scrolling.
    expect(await grip(page, 1).evaluate((el) => getComputedStyle(el).touchAction)).toBe('none');
    expect(await rows(page).nth(1).locator('.fav-play').evaluate((el) => getComputedStyle(el).touchAction)).not.toBe('none');
  });

  test('the arrow keys on a handle move the favourite, save the order and say where it went', async ({ phone }) => {
    const { page } = phone;
    await openBrowse(page, FAVS.length);
    await grip(page, 1).focus();
    const sent = page.waitForRequest((r) => r.url().endsWith('/api/favorites/order') && r.method() === 'POST');
    await page.keyboard.press('ArrowUp');
    expect(JSON.parse((await sent).postData())).toEqual({ ids: ['s8', 's7', 'pandora:111'] });
    await expect(names(page)).toHaveText(['Classic FM', 'KEXP', 'Jazz Radio']);
    // The keyboard stays on the moved favourite's handle.
    await expect(grip(page, 0)).toBeFocused();
    await expect(page.locator('#favLive')).toHaveText('Classic FM is now at position 1 of 3');

    // Up on the first does nothing: no move, no save.
    const before = orderPosts(phone).length;
    await page.keyboard.press('ArrowUp');
    await expect(page.locator('#favLive')).toHaveText('Classic FM is now at position 1 of 3');
    await expect(names(page)).toHaveText(['Classic FM', 'KEXP', 'Jazz Radio']);
    expect(orderPosts(phone).length).toBe(before);

    // Down on the last does nothing either.
    await grip(page, 2).focus();
    await page.keyboard.press('ArrowDown');
    await expect(page.locator('#favLive')).toHaveText('Jazz Radio is now at position 3 of 3');
    expect(orderPosts(phone).length).toBe(before);

    // End takes a row to the bottom.
    await grip(page, 0).focus();
    const sent2 = page.waitForRequest((r) => r.url().endsWith('/api/favorites/order') && r.method() === 'POST');
    await page.keyboard.press('End');
    expect(JSON.parse((await sent2).postData())).toEqual({ ids: ['s7', 'pandora:111', 's8'] });
    await expect(grip(page, 2)).toBeFocused();
  });

  test('a mouse drag on the handle moves the favourite and saves the order', async ({ phone }) => {
    const { page } = phone;
    await openBrowse(page, FAVS.length);
    const from = await centre(grip(page, 0));
    const last = await rows(page).nth(2).boundingBox();
    const sent = page.waitForRequest((r) => r.url().endsWith('/api/favorites/order') && r.method() === 'POST');
    await page.mouse.move(from.x, from.y);
    await page.mouse.down();
    await page.mouse.move(from.x, from.y + 10, { steps: 2 });
    await page.mouse.move(from.x, last.y + last.height * 0.8, { steps: 8 });
    await expect(rows(page).nth(0)).toHaveClass(/is-dragging/);
    await expect(page.locator('#favResults')).toHaveAttribute('data-drop-at', '2');
    // No frame around the landing place and no focus ring on the carried
    // row's handle (discussion #2476: the orange outline).
    await expect(page.locator('#favResults .fav-slot')).toHaveCount(0);
    expect(await grip(page, 0).evaluate((el) => el === document.activeElement && getComputedStyle(el).outlineStyle)).toBe('none');
    await page.mouse.up();
    expect(JSON.parse((await sent).postData())).toEqual({ ids: ['s8', 'pandora:111', 's7'] });
    await expect(names(page)).toHaveText(['Classic FM', 'Jazz Radio', 'KEXP']);
    await expect(page.locator('#favLive')).toHaveText('KEXP is now at position 3 of 3');
    // The moved row's handle has the keyboard, still without a ring; the
    // first key brings the ring back.
    await expect(grip(page, 2)).toBeFocused();
    expect(await grip(page, 2).evaluate((el) => getComputedStyle(el).outlineStyle)).toBe('none');
    await page.keyboard.press('ArrowUp');
    await expect(grip(page, 1)).toBeFocused();
    expect(await grip(page, 1).evaluate((el) => getComputedStyle(el).outlineStyle)).toBe('solid');
  });

  test('a focused entry in Edit mode moves with the up and down arrow keys', async ({ phone }) => {
    const { page } = phone;
    await openBrowse(page, FAVS.length);
    await rows(page).nth(0).locator('.fav-play').focus();
    const sent = page.waitForRequest((r) => r.url().endsWith('/api/favorites/order') && r.method() === 'POST');
    await page.keyboard.press('ArrowDown');
    expect(JSON.parse((await sent).postData())).toEqual({ ids: ['s8', 's7', 'pandora:111'] });
    await expect(names(page)).toHaveText(['Classic FM', 'KEXP', 'Jazz Radio']);
    // The keyboard stays on the moved entry, so the next arrow goes on.
    await expect(rows(page).nth(1).locator('.fav-play')).toBeFocused();
    await expect(page.locator('#favLive')).toHaveText('KEXP is now at position 2 of 3');
    // Home and End stay the page's on an entry: nothing moves.
    const before = orderPosts(phone).length;
    await page.keyboard.press('End');
    await expect(names(page)).toHaveText(['Classic FM', 'KEXP', 'Jazz Radio']);
    expect(orderPosts(phone).length).toBe(before);
  });

  test('a drag that comes back to its place, or Escape, saves nothing', async ({ phone }) => {
    const { page } = phone;
    await openBrowse(page, FAVS.length);
    const from = await centre(grip(page, 1));
    await page.mouse.move(from.x, from.y);
    await page.mouse.down();
    await page.mouse.move(from.x, from.y + 60, { steps: 4 });
    await page.mouse.move(from.x, from.y, { steps: 4 });
    await page.mouse.up();
    await page.mouse.move(from.x, from.y);
    await page.mouse.down();
    await page.mouse.move(from.x, from.y - 60, { steps: 4 });
    await page.keyboard.press('Escape');
    await page.mouse.up();
    await expect(names(page)).toHaveText(['KEXP', 'Classic FM', 'Jazz Radio']);
    await expect(rows(page).nth(1)).not.toHaveClass(/is-dragging/);
    expect(orderPosts(phone).length).toBe(0);
  });

  // Discussion #2476: leaving the list does not end the drag. Below the last
  // entry and out to the side the row stays at the last place; a capture the
  // browser lets go of changes nothing; letting go outside drops it there.
  test('a pointer that leaves the list keeps carrying the row, held at the last place', async ({ phone }) => {
    const { page } = phone;
    await openBrowse(page, FAVS.length);
    const from = await centre(grip(page, 0));
    const last = await rows(page).nth(2).boundingBox();
    const y0 = await page.evaluate(() => window.scrollY);
    const sent = page.waitForRequest((r) => r.url().endsWith('/api/favorites/order') && r.method() === 'POST');
    await page.mouse.move(from.x, from.y);
    await page.mouse.down();
    await page.mouse.move(from.x, from.y + 10, { steps: 2 });
    await page.mouse.move(380, last.y + last.height + 220, { steps: 10 });
    await expect(rows(page).nth(0)).toHaveClass(/is-dragging/);
    await expect(page.locator('#favResults')).toHaveAttribute('data-drop-at', '2');
    const carried = await rows(page).nth(0).boundingBox();
    expect(carried.y + carried.height).toBeLessThanOrEqual(last.y + last.height + 1);
    // The whole list is in view: nothing to scroll to.
    expect(await page.evaluate(() => window.scrollY)).toBe(y0);
    // The browser lets the capture go: the row is still carried.
    await grip(page, 0).evaluate((g) => g.releasePointerCapture(1));
    await page.mouse.move(370, last.y + last.height + 200, { steps: 2 });
    await expect(rows(page).nth(0)).toHaveClass(/is-dragging/);
    await page.mouse.up();
    expect(JSON.parse((await sent).postData())).toEqual({ ids: ['s8', 'pandora:111', 's7'] });
    await expect(names(page)).toHaveText(['Classic FM', 'Jazz Radio', 'KEXP']);
  });

  test('a mouse let go outside the window drops the row at the next move', async ({ phone }) => {
    const { page } = phone;
    await openBrowse(page, FAVS.length);
    const from = await centre(grip(page, 2));
    const first = await rows(page).nth(0).boundingBox();
    const sent = page.waitForRequest((r) => r.url().endsWith('/api/favorites/order') && r.method() === 'POST');
    await page.mouse.move(from.x, from.y);
    await page.mouse.down();
    await page.mouse.move(from.x, from.y - 10, { steps: 2 });
    await page.mouse.move(from.x, first.y - 40, { steps: 8 });
    await expect(page.locator('#favResults')).toHaveAttribute('data-drop-at', '0');
    // No pointerup ever came; the next move has no button pressed.
    await page.evaluate(() => window.dispatchEvent(new PointerEvent('pointermove', { pointerId: 1, pointerType: 'mouse', buttons: 0, clientX: 5, clientY: 5 })));
    expect(JSON.parse((await sent).postData())).toEqual({ ids: ['pandora:111', 's7', 's8'] });
    await expect(rows(page).nth(0)).not.toHaveClass(/is-dragging/);
    await page.mouse.up();
  });

  test('the Pandora list shows covers and stars, and a Pandora favourite plays through Pandora', async ({ phone }) => {
    const { page } = phone;
    await openBrowse(page, FAVS.length, { edit: false });
    const pandora = page.locator('#pandoraResults .station');
    await expect(pandora).toHaveCount(2);
    // The cover the speaker listed, drawn like a key's cover; none listed, the
    // letter tile the keys use (#1799), so the row never stands without a picture.
    await expect(pandora.nth(0).locator('img.art')).toHaveAttribute('src', `${PHONE.ART_HOST}/jazz.svg`);
    await expect(pandora.nth(1).locator('img.art')).toHaveCount(1);
    await expect(pandora.nth(1).locator('img.art')).toHaveAttribute('src', /^data:image\//);
    // Jazz Radio is a favourite already, Rock Radio is not.
    await expect(pandora.nth(0).locator('.fav-star')).toHaveAttribute('title', 'Remove from favourites');
    await expect(pandora.nth(1).locator('.fav-star')).toHaveAttribute('title', 'Add to favourites');

    const starred = page.waitForRequest((r) => r.url().endsWith('/api/favorites') && r.method() === 'POST');
    await pandora.nth(1).locator('.fav-star').click();
    expect(JSON.parse((await starred).postData())).toEqual({
      source: 'pandora', name: 'Rock Radio', location: '222', itemType: 'stationurl', favicon: '',
    });

    const played = page.waitForRequest((r) => r.url().endsWith('/api/pandora/play') && r.method() === 'POST');
    await page.locator('#favResults .fav-row').nth(2).locator('.fav-play').click();
    expect(JSON.parse((await played).postData())).toEqual({ location: '111', name: 'Jazz Radio', type: 'stationurl' });
  });
});

// A touch as the phone sends it, through the browser's input pipeline, so the
// pointer events, touch-action and scrolling are the real ones.
// nextFrames resolves after two frames: what a pointer event set off has run.
const nextFrames = (page) => page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));

async function touchDrag(page, from, to, { steps = 12 } = {}) {
  const cdp = await page.context().newCDPSession(page);
  const pt = (p) => [{ x: Math.round(p.x), y: Math.round(p.y), id: 1, radiusX: 2, radiusY: 2, force: 1 }];
  await cdp.send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: pt(from) });
  for (let i = 1; i <= steps; i++) {
    const p = { x: from.x + ((to.x - from.x) * i) / steps, y: from.y + ((to.y - from.y) * i) / steps };
    await cdp.send('Input.dispatchTouchEvent', { type: 'touchMove', touchPoints: pt(p) });
    await nextFrames(page);
  }
  return {
    end: async () => {
      await cdp.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] });
      await cdp.detach();
    },
  };
}

test.describe('favourites, a list longer than the screen', () => {
  test.use({
    phoneOverrides: {
      '/api/favorites': { status: 200, body: LONG },
      '/api/favorites/order': { status: 200, body: { ok: true, count: LONG.length, at: 1 } },
    },
  });

  // Discussion #2478: a phone cannot hover, so the title tooltip of a cut
  // name could never be shown there. On a touch screen (hover:none, this
  // project) a long name wraps and is read in full in its row.
  test('on a touch screen a long name wraps and is shown in full', async ({ phone }) => {
    const { page } = phone;
    await openBrowse(page, LONG.length);
    expect(await page.evaluate(() => matchMedia('(hover: none)').matches)).toBe(true);
    const look = await page.evaluate(() => [...document.querySelectorAll('#favResults .fav-row')].map((r) => {
      const n = r.querySelector('.fav-name');
      const g = r.querySelector('.fav-grip').getBoundingClientRect();
      const s = r.querySelector('.fav-star').getBoundingClientRect();
      const b = r.getBoundingClientRect();
      return {
        h: Math.round(b.height),
        cut: n.scrollWidth > n.clientWidth + 1,
        // The handle and the star stay centred beside a wrapped name.
        gripMid: Math.abs((g.top + g.bottom) / 2 - (b.top + b.bottom) / 2) <= 1,
        starMid: Math.abs((s.top + s.bottom) / 2 - (b.top + b.bottom) / 2) <= 1,
        inside: n.getBoundingClientRect().right <= r.querySelector('.fav-play').getBoundingClientRect().right + 0.5,
      };
    }));
    expect(look[12].cut).toBe(false);
    expect(look[12].h).toBeGreaterThan(look[0].h);
    expect(look[12].gripMid && look[12].starMid).toBe(true);
    for (const l of look) expect(l.inside).toBe(true);
    // Short names keep the one-line row height.
    expect(look[0].h).toBe(look[1].h);
    await expect(rows(page).nth(12).locator('.fav-play')).toHaveAccessibleName(LONG[12].name);
    await rows(page).nth(12).evaluate((el) => el.scrollIntoView({ block: 'center' }));
    await shot(page, 'phone-favorites-wrap-touch.png');
    await rows(page).nth(0).scrollIntoViewIfNeeded();
    await shot(page, 'phone-favorites-handles.png');
  });

  test('a finger on the handle drags the row; a finger on the rest of the row scrolls the list', async ({ phone }) => {
    const { page } = phone;
    await openBrowse(page, LONG.length);
    await page.evaluate(() => {
      const r = document.querySelector('#favResults .fav-row');
      window.scrollTo(0, r.getBoundingClientRect().top + window.scrollY - 140);
    });
    // A swipe up over a name scrolls the page and moves nothing.
    const y0 = await page.evaluate(() => window.scrollY);
    const name = await centre(rows(page).nth(3).locator('.fav-play'));
    const swipe = await touchDrag(page, name, { x: name.x, y: name.y - 220 });
    await swipe.end();
    await expect.poll(() => page.evaluate(() => window.scrollY)).toBeGreaterThan(y0 + 50);
    await expect(rows(page).nth(3)).not.toHaveClass(/is-dragging/);
    await nextFrames(page);
    expect(orderPosts(phone).length).toBe(0);
    await expect(names(page).nth(0)).toHaveText(LONG[0].name);

    // The same swipe on a handle carries the row; the page stays.
    await page.evaluate(() => window.scrollTo(0, document.querySelector('#favResults').getBoundingClientRect().top + window.scrollY - 140));
    const y1 = await page.evaluate(() => window.scrollY);
    const from = await centre(grip(page, 0));
    const third = await rows(page).nth(2).boundingBox();
    const sent = page.waitForRequest((r) => r.url().endsWith('/api/favorites/order') && r.method() === 'POST');
    const drag = await touchDrag(page, from, { x: from.x, y: third.y + third.height * 0.75 });
    await expect(rows(page).nth(0)).toHaveClass(/is-dragging/);
    await expect(page.locator('#favResults')).toHaveAttribute('data-drop-at', '2');
    await shot(page, 'phone-favorites-dragging.png');
    await drag.end();
    const ids = JSON.parse((await sent).postData()).ids;
    expect(ids.slice(0, 4)).toEqual(['l1', 'l2', 'l0', 'l3']);
    expect(await page.evaluate(() => window.scrollY)).toBe(y1);
  });

  // Discussion #2476, v1.20.0 on an iPhone: a row could be carried far past
  // the first and the last entry, over the header. It now stops at the list's
  // ends and at the header, and the page scrolls along only until the list's
  // first row is in view.
  test('a finger that drifts above the list holds the row at the first place, under the header', async ({ phone }) => {
    const { page } = phone;
    await openBrowse(page, LONG.length);
    // The list starts a little under the header, its first row in view.
    await page.evaluate(() => window.scrollTo(0, document.querySelector('#favResults').getBoundingClientRect().top + window.scrollY - 200));
    const header = await page.evaluate(() => document.querySelector('header').getBoundingClientRect().bottom);
    const first = await rows(page).nth(0).boundingBox();
    const y0 = await page.evaluate(() => window.scrollY);
    const from = await centre(grip(page, 3));
    const sent = page.waitForRequest((r) => r.url().endsWith('/api/favorites/order') && r.method() === 'POST');
    // Up past the list, over the header, and out to the side.
    const drag = await touchDrag(page, from, { x: 4, y: 6 }, { steps: 14 });
    await expect(rows(page).nth(3)).toHaveClass(/is-dragging/);
    await expect(page.locator('#favResults')).toHaveAttribute('data-drop-at', '0');
    const carried = await rows(page).nth(3).boundingBox();
    expect(carried.y).toBeGreaterThanOrEqual(Math.max(first.y, header) - 1);
    // The first row was in view: the page did not scroll the list away.
    expect(await page.evaluate(() => window.scrollY)).toBe(y0);
    await drag.end();
    expect(JSON.parse((await sent).postData()).ids.slice(0, 5)).toEqual(['l3', 'l0', 'l1', 'l2', 'l4']);
  });

  // Safari on an iPad scrolled the page under a finger on the handle, which
  // cancelled the drag (discussion #2476): a touch on a handle is the list's.
  test('a touch on a handle never scrolls the page, a touch on a name still does', async ({ phone }) => {
    const { page } = phone;
    await openBrowse(page, LONG.length);
    await page.evaluate(() => {
      window.scrollTo(0, document.querySelector('#favResults').getBoundingClientRect().top + window.scrollY - 140);
      window.__touch = [];
      ['touchstart', 'touchmove'].forEach((t) => document.addEventListener(t, (e) => window.__touch.push(`${t}:${e.defaultPrevented}`)));
    });
    const from = await centre(grip(page, 1));
    const drag = await touchDrag(page, from, { x: from.x, y: from.y + 120 }, { steps: 4 });
    await drag.end();
    const onGrip = await page.evaluate(() => window.__touch.splice(0));
    expect(onGrip.length).toBeGreaterThan(1);
    expect(onGrip.every((s) => s.endsWith(':true'))).toBe(true);
    const name = await centre(rows(page).nth(6).locator('.fav-play'));
    const swipe = await touchDrag(page, name, { x: name.x, y: name.y - 120 }, { steps: 4 });
    await swipe.end();
    const onName = await page.evaluate(() => window.__touch.splice(0));
    expect(onName.some((s) => s.endsWith(':true'))).toBe(false);
  });

  // The largest text size zooms the page: the carried row must still stay
  // under the finger, and the rows it passes close up by its height.
  test('at the largest text size the carried row stays under the pointer', async ({ phone }) => {
    const { page } = phone;
    await expect(page.locator('#presets .preset')).toHaveCount(6);
    // 3 is Extra large (a11ySetScale); the stored value is the step, not the factor.
    await page.evaluate(() => window.a11ySetScale(3));
    await openBrowse(page, LONG.length);
    // The page really is zoomed: a row is taller on screen than in layout.
    expect(await rows(page).nth(1).evaluate((el) => el.getBoundingClientRect().height / el.offsetHeight)).toBeCloseTo(1.3, 2);
    await page.evaluate(() => window.scrollTo(0, document.querySelector('#favResults').getBoundingClientRect().top + window.scrollY - 140));
    const from = await centre(grip(page, 1));
    const own = await rows(page).nth(1).boundingBox();
    const target = await rows(page).nth(3).boundingBox();
    const y = target.y + target.height * 0.75;
    await page.mouse.move(from.x, from.y);
    await page.mouse.down();
    await page.mouse.move(from.x, from.y + 10, { steps: 2 });
    await page.mouse.move(from.x, y, { steps: 8 });
    await expect(page.locator('#favResults')).toHaveAttribute('data-drop-at', '3');
    const carried = await centre(rows(page).nth(1));
    expect(Math.abs(carried.y - y)).toBeLessThan(6);
    // The rows it passed moved up by its height, which opens the gap where it
    // will land: the first of them now stands where the carried row stood.
    // (At this size some names wrap, so the rows differ in height.)
    await expect.poll(async () => Math.abs((await rows(page).nth(2).boundingBox()).y - own.y)).toBeLessThan(3);
    await page.mouse.up();
    await expect(names(page).nth(3)).toHaveText(LONG[1].name);
  });

  // Discussion #2476 (18 Dec): the carried row never leaves the favourites
  // list, wherever the finger goes and at every text size: not over the
  // header, the Edit button or the tab bar. It moves only up and down, the
  // page scrolls along until that end of the list is in view, and letting go
  // out there drops the row at that end.
  for (const [size, scale] of [['the normal', 1], ['the largest', 3]]) {
    for (const where of ['above', 'below']) {
      test(`at ${size} text size a finger far ${where} the list keeps the row inside it`, async ({ phone }) => {
        const { page } = phone;
        await expect(page.locator('#presets .preset')).toHaveCount(6);
        if (scale !== 1) await page.evaluate((s) => window.a11ySetScale(s), scale);
        await openBrowse(page, LONG.length);
        await rows(page).nth(5).evaluate((el) => el.scrollIntoView({ block: 'center' }));
        const x = (await rows(page).nth(5).boundingBox()).x;
        const from = await centre(grip(page, 5));
        const vp = page.viewportSize();
        const end = where === 'above' ? 0 : LONG.length - 1;
        const sent = page.waitForRequest((r) => r.url().endsWith('/api/favorites/order') && r.method() === 'POST');
        const drag = await touchDrag(page, from, { x: vp.width - 4, y: where === 'above' ? 2 : vp.height - 2 }, { steps: 14 });
        await expect(rows(page).nth(5)).toHaveClass(/is-dragging/);
        await expect(page.locator('#favResults')).toHaveAttribute('data-drop-at', String(end), { timeout: 10_000 });
        // The page scrolls along until that end of the list is in view.
        await expect.poll(async () => {
          const a = await page.evaluate(() => window.scrollY);
          await nextFrames(page);
          return a === await page.evaluate(() => window.scrollY);
        }, { timeout: 10_000 }).toBe(true);
        const m = await page.evaluate(() => {
          const r = document.querySelector('#favResults .fav-row.is-dragging').getBoundingClientRect();
          const l = document.getElementById('favResults').getBoundingClientRect();
          return {
            top: r.top, bottom: r.bottom, left: r.left, listTop: l.top, listBottom: l.bottom,
            header: document.querySelector('header').getBoundingClientRect().bottom,
            tabbar: document.querySelector('.tabbar').getBoundingClientRect().top,
          };
        });
        expect(m.top).toBeGreaterThanOrEqual(m.listTop - 1);
        expect(m.bottom).toBeLessThanOrEqual(m.listBottom + 1);
        expect(m.top).toBeGreaterThanOrEqual(m.header - 1);
        expect(m.bottom).toBeLessThanOrEqual(m.tabbar + 1);
        expect(Math.abs(m.left - x)).toBeLessThanOrEqual(1);
        await drag.end();
        expect(JSON.parse((await sent).postData()).ids.indexOf('l5')).toBe(end);
      });
    }
  }

  test('a row carried to the bottom edge scrolls the page along and lands further down', async ({ phone }) => {
    const { page } = phone;
    await openBrowse(page, LONG.length);
    await page.evaluate(() => window.scrollTo(0, document.querySelector('#favResults').getBoundingClientRect().top + window.scrollY - 140));
    const y0 = await page.evaluate(() => window.scrollY);
    const from = await centre(grip(page, 0));
    const edge = await page.evaluate(() => document.querySelector('.tabbar').getBoundingClientRect().top - 12);
    const sent = page.waitForRequest((r) => r.url().endsWith('/api/favorites/order') && r.method() === 'POST');
    await page.mouse.move(from.x, from.y);
    await page.mouse.down();
    await page.mouse.move(from.x, from.y + 10, { steps: 2 });
    await page.mouse.move(from.x, edge, { steps: 10 });
    await expect.poll(() => page.evaluate(() => window.scrollY), { timeout: 5000 }).toBeGreaterThan(y0 + 200);
    await page.mouse.up();
    const ids = JSON.parse((await sent).postData()).ids;
    expect(ids.indexOf('l0')).toBeGreaterThan(10);
  });
});

// Discussion #2478: where a pointer can hover (a laptop's trackpad or mouse,
// hover:hover) every row stays as tall as the others, a long name ends in an
// ellipsis and its title shows it whole on hover.
test.describe('favourites, a pointer that can hover', () => {
  test.use({
    isMobile: false,
    hasTouch: false,
    phoneOverrides: {
      '/api/favorites': { status: 200, body: LONG },
    },
  });

  test('every row is as tall as the others, long names end in an ellipsis', async ({ phone }) => {
    const { page } = phone;
    await openBrowse(page, LONG.length);
    expect(await page.evaluate(() => matchMedia('(hover: hover)').matches)).toBe(true);
    const look = await page.evaluate(() => [...document.querySelectorAll('#favResults .fav-row')].map((r) => {
      const n = r.querySelector('.fav-name');
      return { h: Math.round(r.getBoundingClientRect().height), cut: n.scrollWidth > n.clientWidth + 1, title: r.querySelector('.fav-play').title };
    }));
    expect(new Set(look.map((l) => l.h)).size, JSON.stringify(look.map((l) => l.h))).toBe(1);
    expect(look[12].cut).toBe(true);
    expect(look[12].title).toBe(LONG[12].name);
    // The whole name is still the button's text, for a screen reader.
    await expect(rows(page).nth(12).locator('.fav-play')).toHaveAccessibleName(LONG[12].name);
  });
});

// Discussion #2478, an 11-inch iPad: hover:hover follows the pointer in use,
// so an iPad matched it while a trackpad or a Mac's cursor (Universal
// Control) was on it and cut the list it wrapped a moment later. A device
// with a touch screen (any-pointer:coarse) wraps whatever else is attached.
test.describe('favourites, a touch screen with a pointer that can hover', () => {
  test.use({
    isMobile: false,
    hasTouch: false,
    phoneOverrides: {
      '/api/favorites': { status: 200, body: LONG },
    },
  });

  test('a long name wraps all the same', async ({ phone }) => {
    const { page } = phone;
    await openBrowse(page, LONG.length);
    expect(await page.evaluate(() => matchMedia('(hover: hover)').matches)).toBe(true);
    // Chromium cannot emulate a touch screen beside a fine pointer that
    // hovers, so the page's own touch-screen rule is switched on as such a
    // device would match it: same rule, same place in the cascade.
    const found = await page.evaluate(() => {
      for (const sheet of document.styleSheets) {
        for (const rule of sheet.cssRules) {
          if (rule instanceof CSSMediaRule && /any-pointer:\s*coarse/.test(rule.media.mediaText) && rule.cssText.includes('.fav-name')) {
            rule.media.mediaText = 'all';
            return true;
          }
        }
      }
      return false;
    });
    expect(found).toBe(true);
    const look = await page.evaluate(() => [...document.querySelectorAll('#favResults .fav-row')].map((r) => {
      const n = r.querySelector('.fav-name');
      return { h: Math.round(r.getBoundingClientRect().height), cut: n.scrollWidth > n.clientWidth + 1 };
    }));
    expect(look[12].cut).toBe(false);
    expect(look[12].h).toBeGreaterThan(look[0].h);
    expect(look[0].h).toBe(look[1].h);
  });
});

// Discussion #1587: the question for taking a star off read right-aligned and
// glued the entry's name in front of it, so a name with a colon of its own
// ("Hello, My Name Is: Greatest Hits") ran into the question. The name now
// stands on its own semibold line, the text starts at the start side (the
// right in a right-to-left page), and only the buttons sit at the end.
test.describe('favourites, the question for taking a star off', () => {
  const NAME = 'Hello, My Name Is: Greatest Hits';
  test.use({
    phoneOverrides: {
      '/api/favorites': { status: 200, body: [{ stationuuid: 'h1', name: NAME, url: 'http://example.com/h1' }, ...PHONE.FAVORITES] },
    },
  });

  // Where the text of el starts and ends, against the edges of its box.
  const textEdges = (loc) => loc.evaluate((el) => {
    const r = document.createRange();
    r.selectNodeContents(el);
    const t = r.getBoundingClientRect();
    const b = el.getBoundingClientRect();
    const c = getComputedStyle(el);
    return { left: t.left - b.left, right: b.right - t.right, align: c.textAlign, weight: Number(c.fontWeight) };
  });

  test('shows the name on its own semibold line above the question, from the start side', async ({ phone }) => {
    const { page } = phone;
    await openBrowse(page, 3, { edit: false });
    await rows(page).nth(0).locator('.fav-star').click();
    const ask = page.locator('#favResults > .fav-confirm');
    await expect(ask).toBeVisible();
    await expect(ask.locator('.rec-title')).toHaveText(NAME);
    await expect(ask.locator('.rec-q')).toHaveText('Remove this favourite from every speaker? It stays in Recently played.');
    // The name comes first and sits above the question, not in front of it.
    const order = await ask.evaluate((el) => Array.from(el.children).map((c) => c.className || c.textContent));
    expect(order.slice(0, 2)).toEqual(['rec-title', 'rec-q']);
    const tb = await ask.locator('.rec-title').boundingBox();
    const qb = await ask.locator('.rec-q').boundingBox();
    expect(qb.y).toBeGreaterThanOrEqual(tb.y + tb.height - 1);
    const title = await textEdges(ask.locator('.rec-title'));
    const q = await textEdges(ask.locator('.rec-q'));
    expect(title.align).toBe('start');
    expect(title.weight).toBe(600);
    expect(q.align).toBe('start');
    expect(q.weight).toBeLessThan(600);
    expect(title.left).toBeLessThan(1);
    expect(q.left).toBeLessThan(1);
    // The buttons stay at the end, Keep before Remove.
    await expect(ask.locator('button')).toHaveText(['Keep', 'Remove']);
    await shot(ask, 'phone-favourite-remove-notice.png');
    // In a right-to-left page the text starts at the right edge.
    await page.evaluate(() => { document.documentElement.dir = 'rtl'; });
    const rtl = await textEdges(ask.locator('.rec-title'));
    expect(rtl.right).toBeLessThan(1);
    expect(rtl.left).toBeGreaterThan(1);
    await page.evaluate(() => { document.documentElement.dir = ''; });
    // Keep puts the row back.
    await ask.locator('button', { hasText: 'Keep' }).click();
    await expect(rows(page)).toHaveCount(3);
    await expect(names(page).nth(0)).toHaveText(NAME);
  });

  test('a refusal note above the question starts at the start side too', async ({ phone }) => {
    const { page } = phone;
    await page.route('**/api/favorites?id=*', (r) => r.fulfill({ status: 500, body: '{}' }));
    await openBrowse(page, 3, { edit: false });
    await rows(page).nth(0).locator('.fav-star').click();
    const ask = page.locator('#favResults > .fav-confirm');
    await ask.locator('button', { hasText: 'Remove' }).click();
    await expect(ask.locator('.rec-err')).toBeVisible();
    expect((await textEdges(ask.locator('.rec-err'))).align).toBe('start');
    await expect(ask.locator('.rec-title')).toHaveText(NAME);
  });
});
