// The hint for a CineMate in a multiroom group (#2755) on the phone page: in
// the speaker list once a CineMate is asked to join, in the group card while
// one is in the group, and never without one. The rules are unit tested in
// src/consolehint.test.js.
//
//   E2E_PORT=4191 npx playwright test specs/phone-cinemate-group-hint.spec.mjs --project=phone

import { test, expect } from '../fixtures.mjs';
import { PHONE } from '../../testkit/demo-data.mjs';

const withCineMate = { '/api/peers': { body: PHONE.PEERS.map((p) => (p.name === 'Kitchen' ? { ...p, name: 'TV', model: 'Cinemate' } : p)) } };
const hintText = (page) => page.evaluate(() => window.T.cmGrpHint);

async function shot(page, name) {
  if (process.env.E2E_SHOTS) await page.screenshot({ path: `${process.env.E2E_SHOTS}/${name}.png`, fullPage: true });
}

async function boot(page, ui2) {
  await page.addInitScript((on) => { if (on) localStorage.setItem('str.ui2Preview', '1'); }, ui2);
  await page.reload();
  await expect(page.locator('#dev')).toHaveClass(/haspeers/);
}

for (const ui2 of [false, true]) {
  const layout = ui2 ? 'UI 2.0' : 'classic';

  test.describe(`${layout}: a free speaker`, () => {
    test.use({ phoneOverrides: withCineMate });
    test('says it once the CineMate is asked to join', async ({ phone }) => {
      const { page } = phone;
      await boot(page, ui2);
      if (ui2) await page.evaluate(() => document.getElementById('dev').click());
      else await page.locator('#tabSpeakers').click();
      const join = (name) => page.locator('#peers .peerrow').filter({ hasText: name }).locator('.joinbtn');
      const note = page.locator('#peersConsoleNote');
      await join('Bedroom').click();
      await expect(note).toBeHidden();
      await join('TV').click();
      await expect(note).toHaveText(await hintText(page));
      await expect(note).toBeVisible();
      await shot(page, `phone-${ui2 ? 'ui2' : 'classic'}-list`);
    });
  });

  test.describe(`${layout}: a group`, () => {
    test.use({ phoneGrouped: true, phoneOverrides: withCineMate });
    test('says it in the group card while the CineMate is in it', async ({ phone }) => {
      const { page } = phone;
      await boot(page, ui2);
      await page.locator('#tabSpeakers').click();
      const note = page.locator('#groupCard #groupConsoleNote');
      await expect(note).toHaveText(await hintText(page));
      await expect(note).toBeVisible();
      await shot(page, `phone-${ui2 ? 'ui2' : 'classic'}-group`);
    });
  });
}

test.describe('a CineMate that stays in, and one in a saved group', () => {
  const m = (p) => ({ deviceID: p.deviceID, ip: p.ip, name: p.name });
  const [TV, BEDROOM, OFFICE] = PHONE.PEERS;
  test.use({ phoneOverrides: {
    ...withCineMate,
    '/api/box/zone': { body: { ok: true } },
  } });

  test('taking another speaker out keeps the hint, taking the CineMate out ends it', async ({ phone }) => {
    const { page } = phone;
    await boot(page, false);
    await page.locator('#tabSpeakers').click();
    const leave = (p) => page.evaluate((x) => {
      window.eval('zone').members = [{ isSelf: true }, ...x.all];
      return window.leavePeer(x.p, null);
    }, { p: m(p), all: [m(TV), m(BEDROOM)] });
    const note = page.locator('#peersConsoleNote');
    await leave(BEDROOM);
    await expect(note).toBeVisible();
    await leave(TV);
    await expect(note).toBeHidden();
  });

  test('starting a saved group shows it, stopping ends it', async ({ phone }) => {
    const { page, handler } = phone;
    await boot(page, false);
    handler.options.savedGroups = { live: [], templates: [
      { name: 'Film', master: m(BEDROOM), members: [m(TV)] },
      { name: 'Work', master: m(BEDROOM), members: [m(OFFICE)] },
    ] };
    await page.evaluate(() => window.loadSavedGroups());
    await page.locator('#tabSpeakers').click();
    const card = page.locator('#savedGroupsCard');
    const note = page.locator('#peersConsoleNote');
    await card.getByRole('button', { name: 'Start: Work' }).click();
    await expect(card.getByRole('button', { name: 'Stop: Work' })).toBeEnabled();
    await expect(note).toBeHidden();
    await card.getByRole('button', { name: 'Start: Film' }).click();
    await expect(note).toBeVisible();
    // The hang ended the group already: Stop has nothing to take apart.
    handler.options.savedGroups.collapsed = true;
    await card.getByRole('button', { name: 'Stop: Film' }).click();
    await expect(card.getByRole('button', { name: 'Start: Film' })).toBeEnabled();
    await expect(note).toBeVisible();
    handler.options.savedGroups.collapsed = false;
    await card.getByRole('button', { name: 'Start: Film' }).click();
    await card.getByRole('button', { name: 'Stop: Film' }).click();
    await expect(note).toBeHidden();
  });
});

test.describe('a group form that did not go through', () => {
  test.use({ phoneOverrides: withCineMate });
  for (const [what, answer, shown] of [
    ['shows the hint when the CineMate dropped out before the check', { body: { ok: false, mode: 'native', missing: ['X'] } }, true],
    ['shows the hint when the speaker did not answer', { status: 502, body: 'setZone: timeout' }, true],
    ['shows none when half of a stereo pair cannot lead', { status: 409, body: { ok: false, code: 'pair-cannot-lead' } }, false],
    ['shows none when the speaker was switched off', { body: { ok: false, mode: 'native', switchedOff: true } }, false],
  ]) {
    test(what, async ({ phone }) => {
      const { page, handler } = phone;
      await boot(page, false);
      await page.locator('#tabSpeakers').click();
      handler.options.overrides = { ...withCineMate, '/api/box/zone': answer };
      await page.locator('#peers .peerrow').filter({ hasText: 'TV' }).locator('.joinbtn').click();
      await expect(page.locator('#groupNote')).toHaveText(await page.evaluate((off) => (off ? window.T.offFail : window.T.joinFail), !!answer.body.switchedOff));
      await expect(page.locator('#peersConsoleNote')).toBeVisible({ visible: shown });
    });
  }
});

test.describe('a group without a CineMate', () => {
  test.use({ phoneGrouped: true });
  test('says nothing', async ({ phone }) => {
    const { page } = phone;
    await boot(page, false);
    await page.locator('#tabSpeakers').click();
    await expect(page.locator('#groupCard')).toBeVisible();
    await expect(page.locator('#groupConsoleNote')).toBeHidden();
    await expect(page.locator('#peersConsoleNote')).toBeHidden();
  });
});
