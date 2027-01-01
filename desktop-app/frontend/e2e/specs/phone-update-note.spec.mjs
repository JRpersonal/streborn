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
// speaker.release is what is out, speaker.known what its last check found. A
// quiet check (the one for the line) that fails answers 502 and leaves the
// status alone, as the speaker does.
async function open(page, speaker, { lang, version } = {}) {
  const asked = { get: 0, check: 0, quiet: 0, actions: [] };
  await page.clock.install({ time: new Date(NOW) });
  await page.route(`**${SU}`, async (route) => {
    const req = route.request();
    const body = req.method() === 'GET' ? {} : JSON.parse(req.postData()), action = body.action || '';
    let code = 200;
    if (action) asked.actions.push(action); else asked.get += 1;
    if (action === 'check') {
      asked.check += 1;
      if (body.quiet) asked.quiet += 1;
      if (speaker.hold) await speaker.hold;
      if (speaker.busy) code = 409;
      else if (speaker.fails && body.quiet) code = 502;
      else if (speaker.fails) speaker.error = 'could not check for updates: no such host';
      else {
        speaker.known = speaker.release; speaker.error = undefined;
        speaker.checkedAt = speaker.clock || await page.evaluate(() => new Date().toISOString());
      }
    }
    const current = speaker.runs || RUNS;
    await route.fulfill({ status: code, json: {
      state: speaker.state || (speaker.error ? 'failed' : 'idle'), error: speaker.error, current, engine: 'present',
      latest: speaker.known, available: !!speaker.known && speaker.known !== current, checkedAt: speaker.checkedAt,
    } });
  });
  await page.route('**/api/agent/version', (route) => route.fulfill({ json: { ...PHONE.VERSION, version: RUNS, ...version, ...speaker.version } }));
  if (lang) await page.addInitScript((l) => localStorage.setItem('str.remote.lang', l), lang);
  await reload(page);
  return asked;
}
async function reload(page, shown = RUNS) {
  const answered = page.waitForResponse('**/api/agent/version');
  await page.reload();
  await answered;
  await expect(page.locator('#ver')).toContainText(shown);
}
// The wait after opening, and then some: 20 seconds of the page's time in steps,
// each followed by two requests of its own: by then the page has the answers to
// what the step made it ask.
async function later(page) {
  for (let i = 0; i < 5; i += 1) {
    await page.clock.runFor(4000);
    await page.evaluate(async () => { for (let n = 0; n < 2; n += 1) await (await fetch('/api/agent/version')).text(); });
  }
}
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

    const go = page.getByRole('button', { name: 'Software update · v1.27.0 is available.' });
    await page.clock.runFor(500); // settled, it takes taps again
    await page.evaluate(() => window.scrollTo(0, 0));
    // The whole line leads there, not only the arrow.
    const at = await page.locator('#updNoteHead').boundingBox();
    expect(await page.evaluate(([x, y]) => document.elementFromPoint(x, y).id, [at.x + 5, at.y + 5])).toBe('updNoteGo');
    expect((await go.boundingBox()).height).toBeGreaterThanOrEqual(44);
    const cross = await page.locator('#updNoteClose').boundingBox();
    expect(Math.min(cross.width, cross.height)).toBeGreaterThanOrEqual(44);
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

test('a check that failed unseen never shows on More, which checks afresh', async ({ phone }) => {
  const { page } = phone;
  const speaker = { release: RUNS };
  const asked = await open(page, speaker);
  await page.locator('#tabMore').click(); // asks, so the page has checked once
  await expect.poll(() => asked.check).toBe(1);
  await page.locator('#tabPlay').click();
  speaker.fails = true;
  await page.clock.fastForward(25 * HOUR);
  await later(page);
  await expect.poll(() => asked.quiet).toBe(1);
  speaker.fails = false; speaker.release = 'v1.27.0';
  await page.locator('#tabMore').click();
  await expect(page.locator('#lblSuBtn')).toHaveText('Update to v1.27.0');
  await expect(page.locator('#suMsg')).not.toHaveClass(/bad/);
  expect(asked.check).toBe(3);
});

test('a speaker that starts updating right then (409) does not use up the day', async ({ phone }) => {
  const { page } = phone;
  const speaker = { release: 'v1.27.0', busy: true };
  const asked = await open(page, speaker);
  await later(page);
  await expect.poll(() => asked.check).toBe(1);
  await page.clock.runFor(60000);
  expect(asked.check).toBe(1);
  speaker.busy = false;
  await page.clock.fastForward(5 * 60000);
  await later(page);
  await expect(line(page)).toBeVisible();
  expect(asked.check).toBe(2);
});

test('More opened during the check takes its answer', async ({ phone }) => {
  const { page } = phone;
  let answer;
  const speaker = { release: 'v1.27.0', hold: new Promise((r) => { answer = r; }) };
  const asked = await open(page, speaker);
  await later(page);
  await expect.poll(() => asked.check).toBe(1);
  await page.locator('#tabMore').click();
  await expect(page.locator('#suMsg')).toHaveText(await page.evaluate(() => window.T.suChecking));
  answer();
  await expect(page.locator('#lblSuBtn')).toHaveText('Update to v1.27.0');
  expect(asked.check).toBe(1);
});

test('a speaker with a wrong clock is asked once a day all the same', async ({ phone }) => {
  const { page } = phone;
  const asked = await open(page, { release: 'v1.27.0', clock: '2015-01-01T00:00:00Z' });
  await page.locator('#tabMore').click();
  await expect.poll(() => asked.check).toBe(1);
  await page.locator('#tabPlay').click();
  await expect(line(page)).toBeVisible();
  await later(page);
  await reload(page);
  await later(page);
  await expect(line(page)).toBeVisible();
  expect(asked.check).toBe(1);
});

test('a phone that keeps nothing is not asked for', async ({ phone }) => {
  const { page } = phone;
  await page.addInitScript(() => {
    const set = Storage.prototype.setItem;
    Storage.prototype.setItem = function (k, v) { if (k === 'str.su.note') throw new DOMException('full', 'QuotaExceededError'); return set.call(this, k, v); };
  });
  const asked = await open(page, { release: 'v1.27.0' });
  await later(page);
  await page.clock.fastForward(6 * 60000);
  await later(page);
  expect(asked.check).toBe(0);
  await expect(line(page)).toBeHidden();
});

test('asked once the internet is back, and again the next day on a page left open', async ({ phone }) => {
  const { page } = phone;
  const speaker = { release: RUNS, version: { internet: 'unreachable' } };
  const asked = await open(page, speaker);
  await later(page);
  expect(asked.check).toBe(0);
  speaker.version = { internet: 'ok' };
  await later(page);
  await expect.poll(() => asked.check).toBe(1);
  speaker.release = 'v1.27.0';
  await page.clock.runFor(60000);
  expect(asked.check).toBe(1);
  await page.clock.fastForward(25 * HOUR);
  await later(page);
  await expect(line(page)).toBeVisible();
  expect(asked.check).toBe(2);
});

test('gone at once after the update, before the version answer knows it', async ({ phone }) => {
  const { page } = phone;
  const speaker = { release: 'v1.27.0' };
  await open(page, speaker);
  await later(page);
  await expect(line(page)).toBeVisible();
  speaker.runs = 'v1.27.0'; // the version answer still says the old one
  await page.locator('#tabMore').click();
  await expect(page.locator('#suStatus')).toContainText('STR v1.27.0');
  await page.locator('#tabPlay').click();
  await expect(line(page)).toBeHidden();
});

test('the line is written once, and closing it by keyboard goes on at the card below', async ({ phone }) => {
  const { page } = phone;
  await open(page, { release: 'v1.27.0' });
  await later(page);
  await expect(line(page)).toBeVisible();
  await page.evaluate(() => {
    window.writes = 0;
    new MutationObserver((m) => { window.writes += m.length; }).observe(document.getElementById('updNote'), { childList: true, characterData: true, subtree: true });
  });
  await page.clock.runFor(30000);
  expect(await page.evaluate(() => window.writes)).toBe(0);
  await expect(page.locator('#updNoteTxt')).toHaveAttribute('role', 'status');
  await page.locator('#updNoteClose').focus();
  await page.keyboard.press('Enter');
  await expect(line(page)).toBeHidden();
  await expect(page.locator('#statusCard')).toBeFocused();
});

test.describe('update all, a speaker on an older version', () => {
  const PEER = 'http://192.0.2.77:8888';
  test('that is only checking is waited for', async ({ phone }) => {
    const { page } = phone;
    const speakers = [{ name: 'Kitchen', ip: '192.0.2.77', port: 8888, version: RUNS, needs: true, state: 'waiting' }, { name: 'Living Room', self: true, version: 'v1.27.0', needs: false, state: 'skipped', reason: 'current' }];
    await page.clock.install({ time: new Date(NOW) });
    await page.route(`**${SU}`, async (route) => {
      if (route.request().url().startsWith(PEER)) return route.fallback();
      return route.fulfill({ json: { state: 'idle', current: 'v1.27.0', latest: 'v1.27.0', available: false, engine: 'present', fleet: { mode: 'plan', target: 'v1.27.0', speakers } } });
    });
    const peer = { refuse: 2, checks: 0, installed: false };
    await page.route(`${PEER}${SU}`, async (route) => {
      const req = route.request(), headers = { 'Access-Control-Allow-Origin': PHONE.ORIGIN, 'Access-Control-Allow-Headers': 'Content-Type' };
      if (req.method() === 'OPTIONS') return route.fulfill({ status: 204, headers });
      const st = { state: 'idle', current: peer.installed ? 'v1.27.0' : RUNS, latest: 'v1.27.0', available: !peer.installed, engine: 'present' };
      if (req.method() === 'GET') return route.fulfill({ headers, json: st });
      const { action } = JSON.parse(req.postData());
      if (action === 'check') peer.checks += 1;
      if (peer.refuse > 0) { peer.refuse -= 1; return route.fulfill({ status: 409, headers, json: { ...st, state: 'checking' } }); }
      if (action === 'install') peer.installed = true;
      return route.fulfill({ status: action === 'install' ? 202 : 200, headers, json: st });
    });
    await reload(page, 'v');
    page.on('dialog', (d) => d.accept());
    await page.locator('#tabMore').click();
    await page.locator('#btnSuAll').click();
    await expect.poll(async () => { await page.clock.runFor(3000); return peer.installed; }, { timeout: 15000 }).toBe(true);
    expect(peer.checks).toBe(3);
    await expect.poll(async () => { await page.clock.runFor(3000); return page.locator('#suFleetList li').first().textContent(); }).toContain('v1.27.0');
    await expect(page.locator('#suFleetList .bad')).toHaveCount(0);
  });
});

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

test('Czech: the line names STR once', async ({ phone }) => {
  const { page } = phone;
  await page.setViewportSize({ width: 390, height: 844 });
  await open(page, { release: 'v1.27.0' }, { lang: 'cs' });
  await later(page);
  await expect(page.locator('#updNoteTxt')).toHaveText('Aktualizace softwaru · K dispozici je STR v1.27.0.');
  await expect(page.locator('#updNoteClose')).not.toHaveAttribute('aria-label', 'Close');
  if (process.env.SHOOT_DIR) await page.screenshot({ path: `${process.env.SHOOT_DIR}/update-note-czech-390.png`, animations: 'disabled' });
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
      expect((await line(page).boundingBox()).height).toBeLessThan(50); // one line
      // The window as tall as the page, so the bars stand at its two ends.
      await page.setViewportSize({ width, height: await page.evaluate(() => document.documentElement.scrollHeight) });
      await page.evaluate(() => window.scrollTo(0, 0));
      await page.screenshot({ path: `${process.env.SHOOT_DIR}/update-note-${layout}-${theme}-${width}.png`, animations: 'disabled' });
    });
  }
});
