// phone-key-actions-button (discussion #1587): the phone remote's keys carry
// the desktop app's three dots instead of a pencil called "Rename", because
// the editor behind it renames AND clears. On a speaker without any Spotify
// login every Spotify key is marked too (discussion #2722).
//
//   E2E_PORT=4194 npx playwright test specs/phone-key-actions-button.spec.mjs

import { test, expect } from '../fixtures.mjs';

const PRESETS = [
  { slot: 1, name: 'BBC Radio 1', type: 'radio', stream_url: 'http://example.com/bbc1' },
  { slot: 2, name: 'Road Trip', type: 'spotify', uri: 'spotify:playlist:37i9dQZF1DXaaaa', account: 'anna00account00id000001' },
];
const tile = (page, slot) => page.locator(`#presets .preset[data-slot="${slot}"]`);

test.use({ phoneOverrides: { '/api/presets': { body: PRESETS }, '/spotify/info': { body: { account: '', canRecall: false } } } });

test('the button is called Actions, shows three dots and opens rename and clear', async ({ phone }) => {
  const { page } = phone;
  const more = tile(page, 1).locator('.ren');
  await expect(more).toHaveAttribute('title', 'Actions');
  await expect(more).toHaveAccessibleName(/^Actions: .*BBC Radio 1$/);
  await expect(more.locator('svg circle')).toHaveCount(3);
  if (process.env.SHOOT_DIR) await page.locator('#presets').screenshot({ path: `${process.env.SHOOT_DIR}/phone-key-actions.png`, animations: 'disabled' });
  const before = (await tile(page, 2).boundingBox()).height;
  await more.click();
  await expect(page.locator('#presets .renaming .renin')).toHaveValue('BBC Radio 1');
  await expect(page.locator('#presets .renaming .renclr')).toBeVisible();
  // The key beside the editor keeps its own height instead of being stretched
  // to the editor's (#1587).
  const editor = (await page.locator('#presets .renaming').boundingBox()).height;
  const beside = (await tile(page, 2).boundingBox()).height;
  expect(beside).toBeLessThanOrEqual(before + 1);
  expect(beside).toBeLessThan(editor);
  if (process.env.SHOOT_DIR) await page.locator('#presets').screenshot({ path: `${process.env.SHOOT_DIR}/phone-key-editor.png`, animations: 'disabled' });
});

test('a Spotify key on a speaker without a login is marked, with what to do', async ({ phone }) => {
  const mark = tile(phone.page, 2).locator('.num .kb');
  await expect(mark).toHaveAttribute('data-kind', 'nobody');
  await expect(mark).toHaveAttribute('title', /\(STR\)/);
  await expect(tile(phone.page, 2).locator('.num .vh')).toHaveText(', Not logged in,');
  await expect(tile(phone.page, 1).locator('.num .kb')).toHaveCount(0);
});

test('the on-screen keyboard does not cover Save, Cancel and Clear key', async ({ phone }) => {
  const { page } = phone;
  // The test browser has no on-screen keyboard, so its visual viewport is
  // replaced by one the test can shrink the way a keyboard does.
  await page.evaluate(() => {
    const vv = new EventTarget();
    Object.assign(vv, { height: window.innerHeight, offsetTop: 0 });
    Object.defineProperty(window, 'visualViewport', { value: vv, configurable: true });
  });
  await tile(page, 1).locator('.ren').click();
  const editor = page.locator('#presets .renaming');
  await expect(editor.locator('.renin')).toBeFocused();
  // The editor sits at the lower edge, as after the browser brought only the
  // text field into view.
  const open = await page.evaluate(() => {
    const field = document.querySelector('#presets .renaming .renin').getBoundingClientRect();
    window.visualViewport.height = Math.min(window.innerHeight - 200, field.bottom + 10);
    const y = window.scrollY;
    window.visualViewport.dispatchEvent(new Event('resize'));
    return { height: window.visualViewport.height, y };
  });
  const clear = await editor.locator('.renclr').boundingBox();
  const head = await page.locator('header').boundingBox();
  const box = await editor.boundingBox();
  expect(await page.evaluate(() => window.scrollY)).toBeGreaterThan(open.y);
  expect(clear.y + clear.height).toBeLessThanOrEqual(open.height);
  expect(box.y).toBeGreaterThanOrEqual(head.y + head.height);
});

test('every button of the key editor stays inside its key on a narrow phone, in German', async ({ phone }) => {
  const { page } = phone;
  await page.setViewportSize({ width: 360, height: 740 });
  await tile(page, 1).locator('.ren').click();
  const editor = page.locator('#presets .renaming');
  // The German labels, whatever language the test page runs in.
  await editor.evaluate((el) => {
    const b = el.querySelectorAll('.renrow button');
    b[0].textContent = 'Speichern';
    b[1].textContent = 'Abbrechen';
  });
  const box = await editor.boundingBox();
  for (const b of await editor.locator('button').all()) {
    const r = await b.boundingBox();
    expect(r.x + r.width).toBeLessThanOrEqual(box.x + box.width);
  }
});

// The keys and their editor in Chrome on a computer and on phones (#1587).
const CHROME = 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36';
for (const [width, height, mobile] of [[1280, 800, false], [390, 844, true], [320, 640, true]]) {
  test.describe(`${width}px wide`, () => {
    test.use({
      viewport: { width, height }, isMobile: mobile, hasTouch: mobile, phoneRow2: true, phoneLang: 'de', phoneOverrides: {},
      ...(mobile ? {} : { userAgent: CHROME }),
    });

    test('keys 1x and 2x: no number runs into the three dots, the editor and the clear question fit their key', async ({ phone }) => {
      const { page } = phone;
      for (const [row, first] of [[1, 1], [2, 7]]) {
        await page.locator(`#presetRowSw button[data-row="${row}"]`).click();
        await expect(tile(page, first)).toBeVisible();
        const overlaps = await page.locator('#presets .preset:has(.ren)').evaluateAll((keys) => keys.map((k) => {
          const dots = k.querySelector('.ren svg').getBoundingClientRect();
          // The words on screen, not the ones for screen readers.
          const words = [...k.querySelectorAll('.num, .num .khint, .num .svc')].flatMap((el) => [...el.childNodes])
            .filter((n) => n.nodeType === Node.TEXT_NODE);
          const hit = words.flatMap((n) => {
            const range = document.createRange();
            range.selectNodeContents(n);
            return [...range.getClientRects()];
          }).some((r) => r.right > dots.left && r.left < dots.right && r.bottom > dots.top && r.top < dots.bottom);
          return hit ? k.dataset.slot : '';
        }).filter(Boolean));
        expect(overlaps, 'keys whose number runs into the dots').toEqual([]);

        const editor = page.locator('#presets .renaming');
        const fits = () => editor.evaluate((el) => {
          const box = el.getBoundingClientRect();
          return [...el.children, ...el.querySelectorAll('button')].every((c) => {
            const r = c.getBoundingClientRect();
            return r.left >= box.left && r.right <= box.right && r.bottom <= box.bottom && c.scrollWidth <= c.clientWidth + 1;
          });
        });
        await tile(page, first).locator('.ren').click();
        await expect(editor.locator('.num')).toContainText('Umbenennen');
        expect(await fits(), 'the editor').toBe(true);
        await editor.locator('.renclr').click();
        // The question is about clearing, so its heading no longer says Rename.
        await expect(editor.locator('.num')).not.toContainText('Umbenennen');
        expect(await fits(), 'the clear question').toBe(true);
        await editor.locator('.renrow .btn').nth(1).click();
        await expect(editor).toHaveCount(0);
      }
    });
  });
}
