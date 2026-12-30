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
    const members = land(next.body);
    await next.route.fulfill({ json: { ok: true, value: next.body.value, changed: 1, failed: [], members } }).catch(() => {});
  };
  return w;
}

// dragAbout drags the slider over most of its travel while no write is
// answered, lets go, then answers the writes, the newest first, and resolves
// to the level the slider was released at.
async function dragAbout(page, slider, w) {
  const released = await dragHeld(page, slider);
  await answerAll(w);
  expect(w.bodies.at(-1).value).toBe(released);
  return released;
}

const answerAll = (w) => expect.poll(async () => {
  const idle = w.open.length === 0;
  await w.answerNewest();
  // Twice in a row nothing open: the next write follows an answer at once.
  w.idle = idle ? (w.idle || 0) + 1 : 0;
  return w.idle;
}).toBeGreaterThan(2);

async function dragHeld(page, slider) {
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
  // The agent may need 11 s: no second write beside the first until then. The
  // read after it shows that a write would have arrived by now.
  await page.clock.runFor(11_500);
  await page.evaluate(() => window.api('/api/box/volume'));
  expect(w.bodies.length).toBe(1);
  await page.clock.runFor(4_000);
  await expect.poll(() => w.bodies.length).toBe(2);
  expect(w.bodies[1].value).toBe(w.bodies[0].value + 1);
});

test('while a write is out no older level comes back, and minus steps from the level released', async ({ phone }) => {
  const { page } = phone;
  let speaker = 60;
  const w = await heldWrites(page, '/api/box/volume', (b) => { speaker = b.value; }, () => ({ value: speaker }));
  const released = await dragHeld(page, page.locator('#vol'));
  await page.clock.runFor(6_000);
  // Both ways the page reads the level, answered by a speaker still at 60.
  await page.route('**/api/box/settings', (route) => route.fulfill({ json: { volume: { actual: 60, muted: false } } }));
  await page.evaluate(async () => { window.statusLevel('60'); await window.loadSettings(); });
  await expect(page.locator('#vol')).toHaveValue(String(released));
  await page.evaluate(() => window.stepVol(-1));
  await answerAll(w);
  expect(speaker).toBe(released - 1);
});

test.describe('in a group', () => {
  test.use({ phoneGrouped: true });

  // group serves the group's levels and takes single levels and steps the way
  // the agent does; every write waits for answerNewest.
  async function group(page) {
    const doc = await page.evaluate(() => window.api('/api/box/zone/volume'));
    const levels = Object.fromEntries(doc.members.map((m) => [m.ip, m.volume]));
    const self = doc.members.find((m) => m.isSelf).ip;
    const read = () => ({ ...doc, members: doc.members.map((m) => ({ ...m, volume: levels[m.ip] })) });
    const land = (b) => {
      if (typeof b.delta === 'number') { for (const ip of Object.keys(levels)) levels[ip] += b.delta; return read().members; }
      levels[b.ip || self] = b.value;
      return undefined;
    };
    const w = await heldWrites(page, '/api/box/zone/volume', land, read);
    // This speaker's own slider writes elsewhere, into the same speaker.
    await page.route('**/api/box/volume', async (route) => {
      const body = JSON.parse(route.request().postData());
      w.bodies.push(body);
      w.open.push({ route, body });
    });
    await page.locator('#grpEachHead').click();
    await page.clock.install();
    return { w, levels, self, other: doc.members.find((m) => !m.isSelf).ip };
  }

  test('this speaker\'s two sliders share one order: the one moved last wins', async ({ phone }) => {
    const { page } = phone;
    const { w, levels, self } = await group(page);
    await page.locator('#scopeOne').click();
    await page.evaluate(() => { window.onVol('50'); });
    await page.clock.runFor(400);
    await page.evaluate((ip) => { window.onVol('80'); window.memberVol(ip, 20); }, self);
    await expect(page.locator('#vol')).toHaveValue('20');
    await page.clock.runFor(400);
    await answerAll(w);
    expect(levels[self]).toBe(20);
  });

  test('a group step goes out after the level set before it and before the one set after it', async ({ phone }) => {
    const { page } = phone;
    const { w, levels, self, other } = await group(page);
    const start = levels[self];
    await page.evaluate((ip) => { window.memberVol(ip, 40); window.memberVol(ip, 10); window.stepVol(-1); }, other);
    await page.clock.runFor(400);
    await answerAll(w);
    expect(levels).toEqual({ [self]: start - 1, [other]: 9 });

    await page.evaluate((ip) => { window.stepVol(-1); window.memberVol(ip, 5); }, other);
    // A zone answer from before the writes changes no row.
    await page.evaluate(() => window.loadZone());
    await expect(page.locator('#grpEachList .member').nth(1).locator('input[type=range]')).toHaveValue('5');
    await page.clock.runFor(400);
    await answerAll(w);
    expect(levels).toEqual({ [self]: start - 2, [other]: 5 });
  });

  test('switching the slider to this speaker while a step is out starts from this speaker\'s level', async ({ phone }) => {
    const { page } = phone;
    const { w, levels, self, other } = await group(page);
    await page.evaluate((ip) => window.memberVol(ip, 5), self);
    await page.locator('#scopeOne').click();
    await expect(page.locator('#vol')).toHaveValue('5');
    await page.evaluate(() => window.stepVol(-1));
    await page.clock.runFor(400);
    await answerAll(w);
    expect(levels[self]).toBe(4);
    expect(levels[other]).toBe(24);
  });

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
