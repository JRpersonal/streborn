// The phone remote's volume sliders against answers that come back late and in
// the wrong order (#2929): one write at a time per speaker, and the speaker
// ends on the level the slider was released at. A speaker's own slider under
// "Volume per speaker" writes to that speaker alone.
//
//   E2E_PORT=4392 npx playwright test specs/phone-volume-slider-slow.spec.mjs

import { test, expect } from '../fixtures.mjs';

// heldWrites keeps every volume write open until answerNewest lets the newest
// one through; land(body) is the speaker taking its level.
async function heldWrites(page, path, land, read) {
  const w = { bodies: [], open: [], maxOpen: 0 };
  await page.route(`**${path}`, async (route) => {
    if (route.request().method() === 'GET') { await route.fulfill({ json: read() }); return; }
    const body = JSON.parse(route.request().postData());
    w.bodies.push(body);
    w.open.push({ route, body });
    w.maxOpen = Math.max(w.maxOpen, w.open.length);
  });
  w.answerNewest = async () => {
    const next = w.open.pop();
    if (!next) return;
    land(next.body);
    await next.route.fulfill({ json: { ok: true, value: next.body.value, changed: 1, failed: [] } });
  };
  return w;
}

// dragAbout drags the slider over most of its travel while no write is
// answered, lets go, then answers the writes, the newest first, and resolves
// to the level the slider was released at.
async function dragAbout(page, slider, w) {
  await expect(slider).toBeVisible();
  await slider.scrollIntoViewIfNeeded();
  const b = await slider.boundingBox();
  const x = (pct) => b.x + 12 + (b.width - 24) * pct / 100;
  const y = b.y + b.height / 2;
  await page.clock.install();
  await page.mouse.move(x(Number(await slider.inputValue())), y);
  await page.mouse.down();
  // The page sends at most one level per 300 ms.
  for (const pct of [30, 60, 90, 20]) {
    await page.mouse.move(x(pct), y);
    await page.clock.runFor(400);
  }
  const released = Number(await slider.inputValue());
  await page.mouse.up();
  await page.clock.runFor(400);
  await expect.poll(async () => {
    await w.answerNewest();
    return w.open.length === 0 && w.bodies.at(-1).value === released;
  }).toBe(true);
  return released;
}

test('this speaker\'s slider: the last level wins', async ({ phone }) => {
  const { page } = phone;
  let speaker = -1;
  const w = await heldWrites(page, '/api/box/volume', (b) => { speaker = b.value; }, () => ({ value: speaker }));
  const released = await dragAbout(page, page.locator('#vol'), w);
  expect(speaker).toBe(released);
  expect(w.maxOpen).toBe(1);
});

test('a write that is never answered does not hold the slider for good', async ({ phone }) => {
  const { page } = phone;
  const w = await heldWrites(page, '/api/box/volume', () => {}, () => ({}));
  await page.clock.install();
  await page.evaluate(() => window.stepVol(1));
  await expect.poll(() => w.bodies.length).toBe(1);
  await page.clock.runFor(400);
  await page.evaluate(() => window.stepVol(1));
  await page.clock.runFor(10_000);
  await expect.poll(() => w.bodies.length).toBe(2);
  expect(w.bodies[1].value).toBe(w.bodies[0].value + 1);
});

test.describe('in a group', () => {
  test.use({ phoneGrouped: true });

  test('a speaker\'s own slider moves that speaker alone and its last level wins', async ({ phone }) => {
    const { page } = phone;
    const doc = await page.evaluate(() => window.api('/api/box/zone/volume'));
    const levels = Object.fromEntries(doc.members.map((m) => [m.ip, m.volume]));
    const before = { ...levels };
    const target = doc.members[1].ip;
    const w = await heldWrites(page, '/api/box/zone/volume', (b) => { levels[b.ip] = b.value; },
      () => ({ ...doc, members: doc.members.map((m) => ({ ...m, volume: levels[m.ip] })) }));
    await page.locator('#grpEachHead').click();
    const slider = page.locator('#grpEachList .member').nth(1).locator('input[type=range]');
    const released = await dragAbout(page, slider, w);
    expect(w.bodies.every((b) => b.ip === target && b.delta === undefined), JSON.stringify(w.bodies)).toBe(true);
    expect(levels).toEqual({ ...before, [target]: released });
    expect(w.maxOpen).toBe(1);
    expect(Number(await slider.inputValue())).toBe(released);
  });
});
