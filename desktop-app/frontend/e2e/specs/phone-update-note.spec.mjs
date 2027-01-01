// phone-update-note (discussion #2796): Listen says in one line that a newer
// STR is out and leads to the update card on More. The release is asked for
// once a day at most, closing the line holds for that version, and a check
// that fails says nothing.
//
//   SHOOT_DIR=<dir> also saves the whole Listen tab in both layouts, light and
//   dark, at 360, 768 and 1280 px.

import { test, expect } from '../fixtures.mjs';
import { PHONE } from '../../testkit/demo-data.mjs';

const SU = '/api/agent/self-update';
const NOW = '2027-01-01T10:00:00Z';
const HOUR = 3600 * 1000;
const RUNS = 'v1.26.4';

// The speaker: GET answers what it knows, POST check asks for the release.
// speaker.release is what is out, speaker.known what its last check found.
async function open(page, speaker, { lang, version } = {}) {
  const asked = { get: 0, check: 0, actions: [] };
  await page.clock.install({ time: new Date(NOW) });
  await page.route(`**${SU}`, async (route) => {
    const req = route.request();
    const action = req.method() === 'GET' ? '' : JSON.parse(req.postData()).action;
    if (action) asked.actions.push(action); else asked.get += 1;
    if (action === 'check') {
      asked.check += 1;
      if (speaker.fails) speaker.error = 'could not check for updates: no such host';
      else { speaker.known = speaker.release; speaker.checkedAt = await page.evaluate(() => new Date().toISOString()); }
    }
    await route.fulfill({ json: {
      state: speaker.state || (speaker.error ? 'failed' : 'idle'), error: speaker.error, current: RUNS, engine: 'present',
      latest: speaker.known, available: !!speaker.known && speaker.known !== RUNS, checkedAt: speaker.checkedAt,
    } });
  });
  await page.route('**/api/agent/version', (route) => route.fulfill({ json: { ...PHONE.VERSION, version: RUNS, ...version } }));
  if (lang) await page.addInitScript((l) => localStorage.setItem('str.remote.lang', l), lang);
  await reload(page);
  return asked;
}
async function reload(page) {
  const answered = page.waitForResponse('**/api/agent/version');
  await page.reload();
  await answered;
  await expect(page.locator('#ver')).toContainText(RUNS);
}
// The wait after opening, and then some.
const later = (page) => page.clock.runFor(15000);
const line = (page) => page.locator('#updNote');

for (const [layout, stored] of [['new', '1'], ['classic', '0']]) {
  test(`${layout} layout: shown a while after opening, a tap leads to the card and installs nothing`, async ({ phone }) => {
    const { page } = phone;
    await page.evaluate((v) => localStorage.setItem('str.ui2Preview', v), stored);
    const asked = await open(page, { release: 'v1.27.0' });
    expect(asked.check).toBe(0);
    await expect(line(page)).toBeHidden();
    await later(page);
    await expect(line(page)).toBeVisible();
    expect(asked.check).toBe(1);

    const go = page.getByRole('button', { name: 'Software update v1.27.0 is available.' });
    for (const b of [go, page.locator('#updNoteClose')]) {
      const box = await b.boundingBox();
      expect(Math.min(box.width, box.height)).toBeGreaterThanOrEqual(44);
    }
    await go.click();
    await expect(page.locator('#suCard')).toBeInViewport();
    await expect(page.locator('#suCard')).toBeFocused();
    await expect(page.locator('#lblSuBtn')).toHaveText('Update to v1.27.0');
    expect(asked.actions.filter((a) => a.startsWith('install'))).toEqual([]);
    await page.locator('#tabPlay').click();
    await expect(line(page)).toBeVisible();
  });
}

test('there from the start the next time, and no second check within the day', async ({ phone }) => {
  const { page } = phone;
  const asked = await open(page, { release: 'v1.27.0' });
  await later(page);
  await expect(line(page)).toBeVisible();
  await reload(page);
  await expect(line(page)).toBeVisible();
  await page.clock.runFor(60000);
  const before = asked.get;
  await page.clock.fastForward(20 * HOUR);
  await reload(page);
  await later(page);
  expect(asked.check).toBe(1);
  expect(asked.get).toBe(before);
  await page.clock.fastForward(5 * HOUR);
  await reload(page);
  await later(page);
  await expect.poll(() => asked.check).toBe(2);
});

test('closed for this version, back for the next one', async ({ phone }) => {
  const { page } = phone;
  const speaker = { release: 'v1.27.0' };
  await open(page, speaker);
  await later(page);
  await page.getByRole('button', { name: 'Close', exact: true }).and(page.locator('#updNoteClose')).click();
  await expect(line(page)).toBeHidden();
  await page.clock.fastForward(25 * HOUR);
  await reload(page);
  await later(page);
  await expect(line(page)).toBeHidden();

  speaker.release = 'v1.27.1';
  await page.clock.fastForward(25 * HOUR);
  await reload(page);
  await later(page);
  await expect(line(page)).toContainText('v1.27.1 is available.');
});

test('a check that fails says nothing and is not repeated today', async ({ phone }) => {
  const { page } = phone;
  const asked = await open(page, { fails: true });
  await later(page);
  await expect.poll(() => asked.check).toBe(1);
  await expect(line(page)).toBeHidden();
  await reload(page);
  await later(page);
  await expect(line(page)).toBeHidden();
  expect(asked.check).toBe(1);
});

test('a check the speaker made today is used, GitHub is not asked again', async ({ phone }) => {
  const { page } = phone;
  const asked = await open(page, { known: 'v1.27.0', checkedAt: '2027-01-01T07:00:00Z' });
  await later(page);
  await expect(line(page)).toBeVisible();
  expect(asked.check).toBe(0);
});

test('the speaker is up to date: no line', async ({ phone }) => {
  const { page } = phone;
  const asked = await open(page, { release: RUNS });
  await later(page);
  await expect.poll(() => asked.check).toBe(1);
  await expect(line(page)).toBeHidden();
});

for (const [name, version, state] of [
  ['the speaker has no internet', { internet: 'unreachable' }],
  ['a Raspberry Pi speaker', { piSpeaker: 'true' }],
  ['the desktop app is updating it', { agentWriteBusy: 'true' }],
  ['it is updating itself', {}, 'downloading'],
]) {
  test(`${name}: no check and no line`, async ({ phone }) => {
    const { page } = phone;
    // A newer version is known from an earlier day. Only while the speaker
    // updates itself is that learned from its first answer, not from this.
    if (!state) await page.evaluate(() => localStorage.setItem('str.su.note', JSON.stringify({ at: 1, latest: 'v1.27.0', closed: '' })));
    const asked = await open(page, { release: 'v1.27.0', state }, { version });
    await later(page);
    await expect(line(page)).toBeHidden();
    expect(asked.check).toBe(0);
  });
}

test('not moved in under a finger that is down', async ({ phone }) => {
  const { page } = phone;
  await open(page, { release: 'v1.27.0' });
  await page.evaluate(() => document.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true })));
  await later(page);
  await expect(line(page)).toBeHidden();
  await page.evaluate(() => document.dispatchEvent(new PointerEvent('pointerup', { bubbles: true })));
  await page.clock.runFor(6000);
  await expect(line(page)).toBeVisible();
});

test('Arabic: the line runs from right to left', async ({ phone }) => {
  const { page } = phone;
  await open(page, { release: 'v1.27.0' }, { lang: 'ar' });
  await later(page);
  await expect(line(page)).toBeVisible();
  const text = await page.locator('#updNoteTxt').boundingBox(), close = await page.locator('#updNoteClose').boundingBox();
  expect(close.x).toBeLessThan(text.x);
});

test.describe('pictures', () => {
  test.skip(!process.env.SHOOT_DIR, 'pictures only');
  for (const [layout, stored] of [['new', '1'], ['classic', '0']]) for (const theme of ['dark', 'light']) for (const width of [360, 768, 1280]) {
    test(`${layout} ${theme} ${width}`, async ({ phone }) => {
      const { page } = phone;
      await page.evaluate(([l, t]) => { localStorage.setItem('str.ui2Preview', l); localStorage.setItem('a11yTheme', t); }, [stored, theme]);
      await page.setViewportSize({ width, height: width === 360 ? 740 : 900 });
      await open(page, { release: 'v1.27.0' });
      await later(page);
      await expect(line(page)).toBeVisible();
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
      // The window as tall as the page, so the bars stand at its two ends.
      await page.setViewportSize({ width, height: await page.evaluate(() => document.documentElement.scrollHeight) });
      await page.evaluate(() => window.scrollTo(0, 0));
      await page.screenshot({ path: `${process.env.SHOOT_DIR}/update-note-${layout}-${theme}-${width}.png`, animations: 'disabled' });
    });
  }
});
