// phone-more-folds (discussion #2796): the folds of the phone page carry one
// drawn arrow and take the tap on their whole head; the Deezer card is folded
// until a Deezer account is linked or needs attention; a missing Spotify engine
// and the button that brings it back stand above the speaker list of the
// update card, on screen after the jump from Listen.
//
//   E2E_PORT=4231 npx playwright test specs/phone-more-folds.spec.mjs

import { test, expect } from '../fixtures.mjs';
import { PHONE } from '../../testkit/demo-data.mjs';

const SU = '/api/agent/self-update';
const DZ = '/api/deezer/account';
const HOME = '/api/deezer/household';
const deezer = (o) => ({ body: { state: 'not-connected', source: { status: '' }, login: {}, ...o } });
const SPEAKERS = ['Kitchen', 'Living room', 'Bedroom', 'Bathroom', 'Office', 'Hall'].map((name, i) => ({
  name, ip: `192.0.2.${50 + i}`, port: 8888, self: i === 0, version: 'v1.28.0', state: 'skipped', reason: 'current',
}));
const engineGone = (o = {}) => ({ body: {
  state: 'idle', current: 'v1.28.0', latest: 'v1.28.0', available: false, engine: 'missing',
  fleet: { mode: 'plan', target: 'v1.28.0', speakers: SPEAKERS }, ...o,
} });
const SPOTIFY_KEY = { body: [{ slot: 1, name: 'My mix', type: 'spotify', uri: 'spotify:playlist:0123456789abcdefghijkl' }] };

// Opening More reads the update card three times: the state, a check, the list
// of speakers. A test that changes the speaker's answer waits for the last one,
// or that read takes the new answer and switches the button off before the tap.
// The button is enabled in the markup, so it says nothing about the reads.
const cardRead = async (page, open) => {
  const planned = page.waitForResponse((r) => r.url().endsWith(SU) && r.request().method() === 'POST' && r.request().postDataJSON().action === 'plan');
  await open();
  await (await planned).finished();
  await expect(page.locator('#suMsg')).toHaveText('');
};

const isOpen = (fold) => fold.evaluate((d) => d.open);
const openMore = async (page) => {
  await page.locator('#tabMore').click();
  await expect(page.locator('#panelMore')).toBeVisible();
};

for (const dir of ['ltr', 'rtl']) test.describe(`fold heads, ${dir}`, () => {
  test.use({ phoneLang: dir === 'rtl' ? 'ar' : 'en', phoneGrouped: true, phoneOverrides: { [DZ]: deezer() } });

  test('the whole row takes the tap and the arrow stands at its end', async ({ phone }) => {
    const { page } = phone;
    await expect(page.locator('html')).toHaveAttribute('dir', dir);
    // Every fold of the page, drawn or not: one arrow each.
    expect(await page.evaluate(() => [...document.querySelectorAll('summary')].filter((s) => s.querySelectorAll('svg.chev-ic').length !== 1).length)).toBe(0);
    await expect(page.locator('#grpEach')).toBeVisible();
    const heads = async (ids) => {
      for (const id of ids) {
        const fold = page.locator(id);
        const head = fold.locator(':scope > summary');
        await head.scrollIntoViewIfNeeded();
        const m = await head.evaluate((s) => {
          const r = s.getBoundingClientRect();
          const a = s.querySelector('.chev-ic').getBoundingClientRect();
          const t = s.querySelector('span').getBoundingClientRect();
          return { h: r.height, arrow: a.width, atEnd: document.documentElement.dir === 'rtl' ? a.right <= t.left : a.left >= t.right };
        });
        expect(m.h, id).toBeGreaterThanOrEqual(44);
        expect(m.arrow, id).toBeGreaterThanOrEqual(20);
        expect(m.atEnd, id).toBe(true);
        const was = await isOpen(fold);
        const turned = () => fold.locator('.chev-ic').first().evaluate((s) => getComputedStyle(s).transform);
        if (!was) expect(await turned(), id).toBe('none');
        // A tap in the corner of the row, away from its words.
        await head.click({ position: { x: 4, y: 4 } });
        expect(await isOpen(fold), id).toBe(!was);
        await expect.poll(turned, id).toContain('matrix(-1');
        await head.focus();
        await page.keyboard.press('Enter');
        expect(await isOpen(fold), id).toBe(was);
        expect(await head.evaluate((s) => getComputedStyle(s).outlineStyle), id).toBe('solid');
      }
    };
    await heads(['#grpEach']);
    await openMore(page);
    await heads(['#dzDetails', '#streamSourceSetupDetails']);
  });
});

test.describe('Deezer card', () => {
  const self = (o) => ({ body: { speakers: [{ self: true, name: 'Kitchen', state: 'not-set-up', ...o }] } });
  for (const [name, account, home, open] of [
    ['no Deezer: folded', deezer(), self({}), false],
    ['state not readable: folded', deezer({ state: 'unknown' }), self({}), false],
    ['linked: open', deezer({ state: 'connected', account: 'us***@example.com' }), self({ state: 'works', kept: true }), true],
    ['account does not work: open', deezer({ state: 'unavailable', rejected: true }), self({ state: 'refused', kept: true }), true],
    ['Deezer hangs: open', deezer({ stuck: true }), self({}), true],
    ['the speaker lost a login STR keeps: open', deezer(), self({ kept: true }), true],
  ]) test.describe(name, () => {
    test.use({ phoneOverrides: { [DZ]: account, [HOME]: home } });
    test(name, async ({ phone }) => {
      const { page } = phone;
      const asked = page.waitForResponse((r) => r.url().includes(HOME));
      await openMore(page);
      await asked;
      const state = page.locator('#dzState');
      await expect(state).not.toHaveText('');
      if (open) await expect(state).toBeVisible();
      else await expect(state).toBeHidden();
    });
  });

  test.describe('folded by the owner', () => {
    test.use({ phoneOverrides: { [DZ]: deezer({ state: 'connected', account: 'us***@example.com' }), [HOME]: self({ state: 'works', kept: true }) } });
    test('stays folded until the account needs them, and never folds by itself', async ({ phone }) => {
      const { page, handler } = phone;
      await openMore(page);
      const state = page.locator('#dzState');
      await expect(state).toBeVisible();
      await page.locator('#dzDetails > summary').click();
      await expect(state).toBeHidden();
      await page.evaluate(() => window.loadDeezerCard());
      await expect(state).toBeHidden();
      const answer = (a) => { handler.options.overrides = { ...handler.options.overrides, [DZ]: a, [HOME]: self({}) }; };
      answer(deezer({ state: 'unavailable' }));
      await page.evaluate(() => window.loadDeezerCard());
      await expect(state).toBeVisible();
      answer(deezer());
      await page.evaluate(() => window.loadDeezerCard());
      await expect(state).toHaveText(await page.evaluate(() => window.T.dzStNotConnected));
      await expect(state).toBeVisible();
    });
  });
});

test.describe('Deezer card, the household list fails once', () => {
  const LOST = { body: { speakers: [{ self: true, name: 'Kitchen', state: 'not-set-up', kept: true }] } };
  test.use({ phoneOverrides: { [DZ]: deezer(), [HOME]: LOST } });
  test('a folded card stays folded, and a new problem still opens it', async ({ phone }) => {
    const { page, handler } = phone;
    await openMore(page);
    const state = page.locator('#dzState');
    await expect(state).toBeVisible();
    await page.locator('#dzDetails > summary').click();
    await expect(state).toBeHidden();
    // Each read of the card is awaited with the household answer behind it.
    const read = async (over) => {
      handler.options.overrides = { ...handler.options.overrides, ...over };
      const home = page.waitForResponse((r) => r.url().includes(HOME));
      await page.evaluate(() => window.loadDeezerCard());
      await (await home).finished();
      await page.evaluate(() => window.dzLoadHome());
    };
    await read({ [HOME]: { status: 502, body: { error: 'down' } } });
    await expect(state).toBeHidden();
    await read({ [HOME]: LOST });
    await expect(state).toBeHidden();
    await read({ [HOME]: { body: { speakers: [{ self: true, name: 'Kitchen', state: 'not-set-up' }] } } });
    await expect(state).toBeHidden();
    await read({ [HOME]: LOST });
    await expect(state).toBeVisible();
  });
});

test.describe('the Spotify engine is missing', () => {
  // On screen between the page's header and the tab bar.
  const seen = (page, id) => page.locator(id).evaluate((el) => {
    const r = el.getBoundingClientRect();
    return r.height > 0 && r.top >= document.querySelector('header').getBoundingClientRect().bottom &&
      r.bottom <= document.querySelector('.tabbar').getBoundingClientRect().top;
  });

  for (const layout of ['classic', 'unset']) test.describe(`${layout} layout`, () => {
    test.use({ phoneLayout: layout, phoneOverrides: {
      [SU]: engineGone(), '/api/presets': SPOTIFY_KEY,
      '/api/agent/version': { body: { ...PHONE.VERSION, goLibrespot: 'missing' } },
    } });
    test('the jump from Listen shows the notice and the button under it, six speakers below', async ({ phone }) => {
      const { page } = phone;
      await page.locator('#noEngineGo').click();
      const note = page.locator('#suEngineNote');
      await expect(note).toHaveText(await page.evaluate(() => window.T.suEngineMissing));
      await expect(page.locator('#suFleetList li')).toHaveCount(6);
      await expect.poll(() => seen(page, '#suEngineNote')).toBe(true);
      await expect.poll(() => seen(page, '#btnSuEngine')).toBe(true);
      await expect(page.locator('#suMsg')).toHaveText('');
      const [n, b, l] = await Promise.all(['#suEngineNote', '#btnSuEngine', '#suFleet'].map((s) => page.locator(s).boundingBox()));
      expect(b.y - (n.y + n.height)).toBeLessThan(20);
      expect(l.y).toBeGreaterThan(b.y + b.height);
    });
  });

  test.describe('the button, six speakers', () => {
    test.use({ viewport: { width: 360, height: 844 }, phoneLayout: 'unset', phoneOverrides: {
      [SU]: engineGone(), '/api/presets': SPOTIFY_KEY,
      '/api/agent/version': { body: { ...PHONE.VERSION, goLibrespot: 'missing' } },
    } });
    test('progress and failure stand in its place, and a failure brings it back', async ({ phone }) => {
      const { page, handler } = phone;
      const answer = (o) => { handler.options.overrides = { ...handler.options.overrides, [SU]: engineGone(o) }; };
      const shot = (n) => (process.env.SHOOT_DIR ? page.screenshot({ path: `${process.env.SHOOT_DIR}/engine-${n}-360.png` }) : null);
      const note = page.locator('#suEngineNote');
      const button = page.locator('#btnSuEngine');
      await cardRead(page, () => page.locator('#noEngineGo').click());
      await expect(page.locator('#suFleetList li')).toHaveCount(6);
      await expect(button).toBeVisible();
      answer({ state: 'engine' });
      await button.click();
      await expect(note).toHaveText(await page.evaluate(() => window.T.suEngine));
      await expect(note).toHaveClass('msg busy');
      await expect(button).toBeHidden();
      await expect(page.locator('#suMsg')).toHaveText('');
      expect(await seen(page, '#suEngineNote')).toBe(true);
      await shot('progress');
      answer({ state: 'failed', error: 'no space' });
      await expect(note).toHaveText(await page.evaluate(() => `${window.T.suFail.replace('{e}', 'no space')} ${window.T.suEngineMissing}`));
      await expect(note).toHaveClass('msg bad');
      await expect(button).toBeVisible();
      await expect(button).toBeEnabled();
      await expect(page.locator('#suMsg')).toHaveText('');
      expect(await seen(page, '#suEngineNote')).toBe(true);
      expect(await seen(page, '#btnSuEngine')).toBe(true);
      await shot('failure');
      answer({ state: 'idle', engine: 'present' });
      await button.click();
      await expect(note).toBeHidden();
      await expect(button).toBeHidden();
    });
  });

  test.describe('the engine as the last step of an update', () => {
    test.use({ phoneOverrides: { [SU]: engineGone({ latest: 'v1.28.1', available: true, fleet: undefined }) } });
    test('is told with the other lines of that update', async ({ phone }) => {
      const { page, handler } = phone;
      await cardRead(page, () => openMore(page));
      await expect(page.locator('#btnSu')).toHaveText((await page.evaluate(() => window.T.suInstall)).replace('{v}', 'v1.28.1'));
      await expect(page.locator('#btnSu')).toBeEnabled();
      page.on('dialog', (d) => d.accept());
      handler.options.overrides = { ...handler.options.overrides, [SU]: engineGone({ state: 'engine', current: 'v1.28.1', latest: 'v1.28.1', fleet: undefined }) };
      await page.locator('#btnSu').click();
      await expect(page.locator('#suMsg')).toHaveText(await page.evaluate(() => window.T.suEngine));
      await expect(page.locator('#suEngineNote')).toBeHidden();
    });
  });

  test.describe('with an update waiting', () => {
    test.use({ phoneOverrides: { [SU]: engineGone({ latest: 'v1.28.1', available: true, state: 'failed', error: 'no space', fleet: undefined }) } });
    test('the notice names the update, and a failed try keeps its own line', async ({ phone }) => {
      const { page } = phone;
      await openMore(page);
      await expect(page.locator('#suEngineNote')).toHaveText((await page.evaluate(() => window.T.suEngineByUpd)).replace('{v}', 'v1.28.1'));
      await expect(page.locator('#btnSuEngine')).toBeHidden();
      await expect(page.locator('#btnSu')).toBeVisible();
      await expect(page.locator('#suMsg')).toHaveText((await page.evaluate(() => window.T.suFail)).replace('{e}', 'no space'));
    });
  });

  test.describe('while it is being fetched', () => {
    test.use({ phoneOverrides: { [SU]: engineGone({ state: 'engine' }) } });
    test('the progress line stands at the top, alone', async ({ phone }) => {
      const { page } = phone;
      await openMore(page);
      await expect(page.locator('#suEngineNote')).toHaveText(await page.evaluate(() => window.T.suEngine));
      await expect(page.locator('#suMsg')).toHaveText('');
    });
  });
});
