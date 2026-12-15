// desktop-stickers: the sticker sheet for the speakers (src/stickers/).
//
// The dialog reads every STR speaker, paints the sheet as it will print and
// hands the pages to SaveStickerPDF. Covered: the button by the keys in both
// layouts, the link under the phone QR code in Settings, who is on the sheet
// and who is named as left off, the white/dark switch and that it is
// remembered, the remote sticker that every speaker always gets, Large text
// and that it is remembered, the compact speaker list with many speakers,
// what Save sends, the out-of-date marker after a key changes, and the
// one-time hint after the first saved preset.

import { test, expect } from '../fixtures.mjs';
import { en } from '../helpers/i18n.mjs';
import { keyActionsBtn, openKeyActions } from '../helpers/keyactions.mjs';

const btn = (page) => page.locator('#stickerPrintBtn');
const modal = (page) => page.locator('#stickerModal');
const pages = (page) => page.locator('#stickerPreview canvas.sticker-page');
const saveBtn = (page) => page.locator('#stickerSave');

// The button is an entry of the "More key actions" menu by the keys
// (discussion #2272).
async function openFromKeys(page) {
  await openKeyActions(page);
  await btn(page).click();
  await expect(modal(page)).toBeVisible();
  await expect(saveBtn(page)).toBeEnabled();
}

// Puts the first station of the top list on key 3, the way a user does.
async function saveAPreset(page, mock) {
  await mock.resetCalls();
  const row = page.locator('#searchResults .result-row').first();
  // The list stays open after a save; ask for it only when it is not there.
  if (!(await row.count())) await page.locator('#topBtn').click();
  await expect(row).toBeVisible();
  await row.locator('.pick').click();
  await page.locator('#pickGrid .pick-slot').nth(2).click();
  await mock.expectCalled('SetPreset', { times: 1 });
  await expect(page.locator('#pickModal')).toBeHidden();
}

// inkAt reads one pixel of the first page, at a position given in mm.
const inkAt = (page, xMm, yMm) => page.evaluate(([x, y]) => {
  const c = document.querySelector('#stickerPreview canvas.sticker-page');
  const k = c.width / 210;
  return [...c.getContext('2d').getImageData(Math.round(x * k), Math.round(y * k), 1, 1).data].slice(0, 3);
}, [xMm, yMm]);

// lowestBlock finds, in one column of the first page (x in mm), the lowest
// run of painted pixels that is taller than 10 mm, so the control line and
// its caption do not count: { top, bottom } in mm.
const lowestBlock = (page, xMm) => page.evaluate((x) => {
  const c = document.querySelector('#stickerPreview canvas.sticker-page');
  const k = c.width / 210;
  const col = c.getContext('2d').getImageData(Math.round(x * k), 0, 1, c.height).data;
  const runs = [];
  let start = -1;
  for (let y = 0; y <= c.height; y++) {
    const painted = y < c.height && Math.min(col[y * 4], col[y * 4 + 1], col[y * 4 + 2]) < 245;
    if (painted && start < 0) start = y;
    if (!painted && start >= 0) { runs.push({ top: start / k, bottom: y / k }); start = -1; }
  }
  return runs.filter((r) => r.bottom - r.top > 10).pop() || { top: 0, bottom: 0 };
}, xMm);

for (const ui2 of [false, true]) {
  test.describe(ui2 ? 'UI 2.0 preview' : 'classic layout', () => {
    test.use({ ui2 });

    test('the button by the keys opens the sheet for every speaker that answers', async ({ app, mock }) => {
      const { page } = app;
      await expect(btn(page)).toBeHidden();
      await openKeyActions(page);
      await expect(btn(page)).toBeVisible();
      await expect(btn(page)).toHaveAttribute('role', 'menuitem');
      await expect(btn(page)).toHaveAccessibleName(en('stickers.btn'));
      await openFromKeys(page);

      await expect(modal(page).getByRole('dialog')).toHaveAccessibleName(en('stickers.title'));
      // Bedroom and Living Room run STR and answer. The office speaker is
      // offline and named; the Bose original is not a candidate at all.
      await expect(page.locator('.sticker-speaker strong')).toHaveText(['Bedroom', 'Living Room']);
      await expect(page.locator('.sticker-skipped')).toHaveText([en('stickers.skipped', { name: 'Office' })]);
      await expect(modal(page)).not.toContainText('Kitchen');
      await mock.expectCalled('GetPresets', { pred: (c) => c.args[0] === '192.0.2.52' });
      expect(await mock.count('GetPresets', (c) => c.args[0] === '192.0.2.53')).toBe(0);

      // An ST10 and an ST20 sticker fit one page, painted at A4 shape.
      await expect(pages(page)).toHaveCount(1);
      await expect(pages(page).first()).toHaveAccessibleName(en('stickers.pageN', { n: 1, total: 1 }));
      const shape = await pages(page).first().evaluate((c) => c.width / c.height);
      expect(shape).toBeCloseTo(210 / 297, 2);
    });
  });
}

test('the housing colour switch repaints the sticker and is remembered', async ({ app }) => {
  const { page } = app;
  await openFromKeys(page);
  // The first speaker is the bedroom's SoundTouch 10: white until chosen.
  const first = page.locator('.sticker-speaker').first();
  await expect(first.getByRole('radio', { name: en('stickers.white') })).toBeChecked();
  // A point on its sticker's background, left of the first key.
  const white = await inkAt(page, 19, 40);
  expect(white).toEqual([0xE5, 0xDC, 0xC8]);

  await first.getByRole('radio', { name: en('stickers.dark') }).check();
  await expect.poll(() => inkAt(page, 19, 40)).toEqual([0x14, 0x15, 0x18]);

  await page.locator('#stickerClose').click();
  await expect(modal(page)).toBeHidden();
  await openFromKeys(page);
  await expect(page.locator('.sticker-speaker').first().getByRole('radio', { name: en('stickers.dark') })).toBeChecked();
  await expect(page.locator('.sticker-speaker').nth(1).getByRole('radio', { name: en('stickers.white') })).toBeChecked();
});

test("the remote stickers have no checkbox of their own and sit edge to edge", async ({ app }) => {
  const { page } = app;
  await openFromKeys(page);
  await expect(page.locator('.sticker-speaker')).toHaveCount(2);
  // One tick per speaker card (leave the speaker out), nothing that would
  // leave out only its remote sticker.
  for (const card of await page.locator('.sticker-speaker').all()) {
    await expect(card.locator('input[type="checkbox"]')).toHaveCount(1);
  }
  // The two remote stickers form one block at the bottom of the sheet: walk
  // across the page and collect the columns whose lowest block is a 75 mm
  // sticker with its bleed. They must form one unbroken run two stickers
  // wide plus the outer bleed, with no gap between the stickers.
  const xs = [];
  for (let x = 10; x <= 200; x += 1) {
    const b = await lowestBlock(page, x);
    if (Math.abs(b.bottom - b.top - (75 + 2 * 1.5)) < 1) xs.push(x);
  }
  expect(xs.length).toBeGreaterThan(0);
  for (let i = 1; i < xs.length; i++) expect(xs[i] - xs[i - 1]).toBe(1);
  expect(xs[xs.length - 1] - xs[0]).toBeGreaterThanOrEqual(2 * 40 - 2);
  expect(xs[xs.length - 1] - xs[0]).toBeLessThanOrEqual(2 * 40 + 2 * 1.5 + 1);
});

test('Large text is on at first, lays the sheet out again when unticked and is remembered', async ({ app }) => {
  const { page } = app;
  await openFromKeys(page);
  const large = () => modal(page).getByRole('checkbox', { name: en('stickers.large') });
  await expect(large()).toBeChecked();
  await expect(modal(page).locator('label.sticker-large')).toHaveAttribute('title', en('stickers.largeTitle'));
  const sheet = () => pages(page).first().evaluate((c) => c.toDataURL());
  const big = await sheet();

  await large().uncheck();
  await expect.poll(sheet).not.toBe(big);
  expect(await page.evaluate(() => localStorage.getItem('str.stickerLarge'))).toBe('0');
  const normal = await sheet();

  // Unticked stays unticked when the dialog opens again.
  await page.locator('#stickerClose').click();
  await openFromKeys(page);
  await expect(large()).not.toBeChecked();
  await expect.poll(sheet).toBe(normal);

  // Ticked again, the sheet is the large one again.
  await large().check();
  await expect.poll(sheet).toBe(big);
  expect(await page.evaluate(() => localStorage.getItem('str.stickerLarge'))).toBe('1');
});

test.describe('with Large text switched off in an earlier session', () => {
  test.use({ preInit: "try { localStorage.setItem('str.stickerLarge', '0'); } catch (e) {}" });

  test('a stored off stays off', async ({ app }) => {
    const { page } = app;
    await openFromKeys(page);
    await expect(modal(page).getByRole('checkbox', { name: en('stickers.large') })).not.toBeChecked();
  });
});

test.describe('with six speakers', () => {
  test.use({ scenario: { boxes: ['livingRoom', 'bedroom', 'oldAgent', 'terraceLeft', 'terraceRight', 'dining'] } });

  test('the speaker list stays about two cards tall and the preview keeps most of the dialog', async ({ app }) => {
    const { page } = app;
    await openFromKeys(page);
    const cards = page.locator('.sticker-speaker');
    await expect(cards).toHaveCount(6);
    // Every card keeps its own white/dark choice.
    await expect(page.locator('.sticker-speaker [role="radiogroup"]')).toHaveCount(6);
    const list = await page.locator('#stickerSpeakers').boundingBox();
    const card = await cards.first().boundingBox();
    // About two rows of cards; the list scrolls past that.
    expect(list.height).toBeLessThanOrEqual(2.6 * card.height + 6);
    const preview = await page.locator('#stickerPreview').boundingBox();
    expect(preview.height).toBeGreaterThan(2 * list.height);
    await expect(pages(page).first()).toBeInViewport();
    if (process.env.SHOOT_DIR) await modal(page).locator('.sticker-modal').screenshot({ path: `${process.env.SHOOT_DIR}/dialog-six-speakers.png`, animations: 'disabled' });
  });
});

test('Save sends one A4 page image per page and says where the file went', async ({ app, mock }) => {
  const { page } = app;
  await openFromKeys(page);
  await mock.resetCalls();
  await saveBtn(page).click();
  await mock.expectCalled('SaveStickerPDF', { times: 1 });
  const call = await mock.last('SaveStickerPDF');
  expect(call.args[0]).toHaveLength(1);
  expect(call.args[0][0].startsWith('data:image/png;base64,')).toBe(true);
  // A4 at 300 dpi, read from the PNG header.
  const size = await page.evaluate(async (uri) => {
    const img = new Image();
    img.src = uri;
    await img.decode();
    return [img.naturalWidth, img.naturalHeight];
  }, call.args[0][0]);
  expect(size).toEqual([2480, 3508]);
  await expect(page.locator('#stickerStatus')).toHaveText(en('stickers.saved', { path: '/home/demo/Downloads/st-reborn-stickers.pdf' }));
});

test('a cancelled save dialog leaves nothing behind', async ({ app, mock }) => {
  const { page } = app;
  await mock.set('SaveStickerPDF', { value: '' });
  await openFromKeys(page);
  await saveBtn(page).click();
  await mock.expectCalled('SaveStickerPDF', { times: 1 });
  await expect(saveBtn(page)).toBeEnabled();
  await expect(page.locator('#stickerStatus')).toHaveText('');
  expect(await page.evaluate(() => localStorage.getItem('str.stickerPrinted'))).toBeNull();
});

test('a save that fails says so and can be tried again', async ({ app, mock }) => {
  const { page } = app;
  await mock.set('SaveStickerPDF', { error: 'disk full' });
  await openFromKeys(page);
  await saveBtn(page).click();
  await expect(page.locator('#stickerStatus')).toContainText('disk full');
  await expect(saveBtn(page)).toBeEnabled();
});

test('the button is marked once a key differs from the saved sheet', async ({ app, mock }) => {
  const { page } = app;
  // The closed menu wears the dot on its button; the entry has its own.
  const dot = page.locator('#keyActionsStaleDot');
  await expect(dot).toBeHidden();
  await openFromKeys(page);
  await saveBtn(page).click();
  await expect(page.locator('#stickerStatus')).toContainText('st-reborn-stickers.pdf');
  await page.locator('#stickerClose').click();
  await expect(dot).toBeHidden();

  // Another station goes on key 3; the read of the keys after it notices.
  await saveAPreset(page, mock);
  await expect(dot).toBeVisible();
  await openKeyActions(page);
  await expect(page.locator('#stickerStaleDot')).toBeVisible();
  await expect(btn(page)).toHaveAccessibleName(new RegExp(en('stickers.stale')));

  // Saving the sheet again clears it.
  await openFromKeys(page);
  await saveBtn(page).click();
  await expect(page.locator('#stickerStatus')).toContainText('st-reborn-stickers.pdf');
  await page.locator('#stickerClose').click();
  await expect(dot).toBeHidden();
});

// #2560: keys pressed twice print on the same sticker, under each key's name.
// While a speaker on the sheet has one, the dialog says so; the Living Room
// keeps keys 1 and 3 pressed twice, the Bedroom none.
test('the dialog says where the keys pressed twice are, only while a speaker on the sheet has one', async ({ app }) => {
  const { page } = app;
  const note = page.locator('#stickerTwiceNote');
  await openFromKeys(page);
  await expect(note).toBeVisible();
  await expect(note).toHaveText(en('stickers.twiceNote'));
  if (process.env.SHOOT_DIR) await modal(page).locator('.sticker-modal').screenshot({ path: `${process.env.SHOOT_DIR}/dialog-twice-note.png`, animations: 'disabled' });
  const living = page.locator('.sticker-speaker').filter({ hasText: 'Living Room' });
  await living.getByRole('checkbox').uncheck();
  await expect(note).toBeHidden();
  await living.getByRole('checkbox').check();
  await expect(note).toBeVisible();
});

test('Escape closes the dialog and gives the focus back to the menu it was chosen from', async ({ app }) => {
  const { page } = app;
  await openFromKeys(page);
  await page.keyboard.press('Escape');
  await expect(modal(page)).toBeHidden();
  await expect(page.locator('#keyActionsMenu')).toBeHidden();
  await expect(keyActionsBtn(page)).toBeFocused();
});

test('the link under the phone QR code in Settings opens the same sheet', async ({ app }) => {
  const { page } = app;
  await page.locator('.tab-btn[data-view="settings"]').click();
  const link = page.locator('#phoneStickersLink');
  await expect(link).toHaveText(en('stickers.settingsLink'));
  await link.click();
  await expect(modal(page)).toBeVisible();
  await expect(pages(page)).toHaveCount(1);
});

test.describe('the one-time hint', () => {
  const hint = (page) => page.locator('#stickerHint');

  test('is not there before a preset was saved', async ({ app }) => {
    await expect(hint(app.page)).toBeHidden();
  });

  test('shows after the first saved preset and stays away once closed', async ({ app, mock }) => {
    const { page } = app;
    await saveAPreset(page, mock);
    await expect(hint(page)).toBeVisible();
    await expect(hint(page)).toContainText(en('stickers.hint'));
    await hint(page).getByRole('button', { name: en('common.close') }).click();
    await expect(hint(page)).toBeHidden();
    expect(await page.evaluate(() => localStorage.getItem('str.stickerHint'))).toBe('done');
    // The next save does not bring it back.
    await saveAPreset(page, mock);
    await expect(page.locator('#toast')).toBeVisible();
    await expect(hint(page)).toBeHidden();
  });

  test('opening the stickers from it counts as seen', async ({ app, mock }) => {
    const { page } = app;
    await saveAPreset(page, mock);
    await hint(page).getByRole('button', { name: en('stickers.btn') }).click();
    await expect(modal(page)).toBeVisible();
    await expect(hint(page)).toBeHidden();
    expect(await page.evaluate(() => localStorage.getItem('str.stickerHint'))).toBe('done');
  });

  test('is never offered to someone who already opened the stickers', async ({ app, mock }) => {
    const { page } = app;
    await openFromKeys(page);
    await page.locator('#stickerClose').click();
    await saveAPreset(page, mock);
    await expect(page.locator('#toast')).toBeVisible();
    await expect(hint(page)).toBeHidden();
  });
});
