// The phone remote says it too when Spotify refuses the speaker's account on
// (STR) (#1671): a short notice under the now-playing line, from the
// /spotify/info answer the page reads anyway, in both layouts. Folded under
// it: why, what still plays, and (for every refusal that is not a free
// account's) the request to write to Spotify support, with its contact page
// and a message to copy (Jens, 2026-12-06).
//
//   E2E_PORT=4184 npx playwright test specs/phone-spotify-refused.spec.mjs
//   SHOOT_DIR=<dir> ... saves a picture of the now-playing card.

import { test, expect } from '../fixtures.mjs';

const STR_SPOTIFY = { name: 'Discover Weekly', loc: 'http://192.0.2.50:8888/spotify/stream.ogg', key: '' };
const INFO = {
  track: 'Morning Light', artist: 'The Demo Band', account: 'a1b2c3d4e5f6a7b8c9d0e1f2a3',
  accountNames: { a1b2c3d4e5f6a7b8c9d0e1f2a3: 'Anna' }, audioKeyRefused: false,
  accountRefused: true, accountRefusedName: 'Anna',
};
// The speaker's entries by name (#2464): the page's own name for the
// speaker until /spotify/info says what the engine advertises.
const NAMED = "Spotify won't stream the account Anna on “Living Room (STR)”. If the Spotify app also lists “Living Room” without (STR), that one still plays it.";

const notice = (page) => page.locator('#statusCard #spRefused');
const lead = (page) => page.locator('#statusCard #spRefused .sp-refused-lead');
const WHY = "Even with Premium, Spotify only lets an account play on players like (STR) if it played on such players recently. It no longer enables accounts that are new to them. This is Spotify's rule, not a fault of your speaker.";
const TRY = "In the Spotify app, the speaker's own entry is the one with just its name, without (STR). Spotify keys on the speaker use the (STR) way, so they stay silent with this account.";

test.describe('phone: Spotify refused notice', () => {
  test.use({ phonePlaying: STR_SPOTIFY, phoneOverrides: { '/spotify/info': { body: INFO } } });

  test('shows under the now-playing line while STR Spotify plays the refused account', async ({ phone }) => {
    const { page } = phone;
    await expect(notice(page)).toBeVisible();
    await expect(lead(page)).toHaveText(NAMED);
    // The why and what still plays, one tap away.
    await notice(page).locator('summary').click();
    await expect(notice(page).locator('details p').nth(0)).toHaveText(WHY);
    await expect(notice(page).locator('details p').nth(1)).toHaveText(TRY);
    // The plan is unknown, and it is still Spotify's block: the support part.
    await expect(notice(page).locator('.sp-refused-support')).toHaveCount(1);
    if (process.env.SHOOT_DIR) {
      await page.locator('#statusCard').screenshot({ path: `${process.env.SHOOT_DIR}/spotify-refused-phone.png`, animations: 'disabled' });
    }
  });

  test('the UI 2.0 preview shows it in the same place', async ({ phone }) => {
    const { page } = phone;
    await page.addInitScript(() => { try { localStorage.setItem('str.ui2Preview', '1'); } catch (e) { /* none */ } });
    await page.reload();
    await expect(page.locator('html')).toHaveClass(/(^|\s)ui2(\s|$)/);
    await expect(notice(page)).toBeVisible();
    await expect(lead(page)).toHaveText(NAMED);
    if (process.env.SHOOT_DIR) {
      await page.locator('#statusCard').screenshot({ path: `${process.env.SHOOT_DIR}/spotify-refused-phone-ui2.png`, animations: 'disabled' });
    }
  });
});

test.describe('phone: stopped on the stream', () => {
  // The engine gave up on refused keys and the speaker sits stopped on STR's
  // Spotify stream: the song read does not run then, the notice still does.
  const STOPPED = '<?xml version="1.0" encoding="UTF-8"?><nowPlaying deviceID="A1B2C3D4E5F6" source="UPNP">'
    + `<ContentItem source="UPNP" location="${STR_SPOTIFY.loc}" isPresetable="true"><itemName>Discover Weekly</itemName></ContentItem>`
    + '<playStatus>STOP_STATE</playStatus></nowPlaying>';
  test.use({ phoneOverrides: { '/api/status': { body: STOPPED, contentType: 'application/xml' }, '/spotify/info': { body: INFO } } });

  test('still says it, from one read per change', async ({ phone }) => {
    const { page, handler } = phone;
    await expect(lead(page)).toHaveText(NAMED);
    // The status poll runs every five seconds; the stopped speaker is asked
    // about Spotify once, not on every poll.
    const polls = () => handler.calls.filter((c) => new URL(c.url).pathname === '/api/status').length;
    const before = polls();
    await expect.poll(polls, { timeout: 20_000 }).toBeGreaterThanOrEqual(before + 2);
    const reads = handler.calls.filter((c) => new URL(c.url).pathname === '/spotify/info').length;
    expect(reads).toBe(1);
  });
});

test.describe('phone: German', () => {
  test.use({ phoneLang: 'de', phonePlaying: STR_SPOTIFY, phoneOverrides: { '/spotify/info': { body: { ...INFO, accountRefusedName: '' } } } });

  test('without a name it speaks about this account', async ({ phone }) => {
    await expect(lead(phone.page)).toHaveText('Spotify sperrt dieses Konto für „Living Room (STR)“. Zeigt die Spotify-App auch „Living Room“ ohne (STR), spielt dieser Eintrag es weiterhin.');
  });
});

test.describe('phone: the name the engine advertises', () => {
  // A stereo pair's leader advertises the pair (#976); the notice names what
  // the Spotify app lists (#2464).
  const PAIR = { ...INFO, stereo: { role: 'master', pairName: 'Grace pair', advertise: 'Grace pair (STR)' } };
  test.use({ phonePlaying: STR_SPOTIFY, phoneOverrides: { '/spotify/info': { body: PAIR } } });

  test('wins over the page\'s own name', async ({ phone }) => {
    await expect(lead(phone.page)).toHaveText("Spotify won't stream the account Anna on “Grace pair (STR)”. If the Spotify app also lists “Grace pair” without (STR), that one still plays it.");
  });
});

test.describe('phone: a free account', () => {
  test.use({ phonePlaying: STR_SPOTIFY, phoneOverrides: { '/spotify/info': { body: { ...INFO, product: 'free', premiumRequired: true } } } });

  test('gets the Premium words, and no promise about the own entry', async ({ phone }) => {
    const { page } = phone;
    await expect(lead(page)).toHaveText("Spotify won't stream the account Anna on (STR) because it is a free account.");
    await notice(page).locator('summary').click();
    await expect(notice(page).locator('details p').nth(0)).toHaveText('Spotify on (STR) only plays with Spotify Premium.');
    await expect(notice(page)).not.toContainText('without (STR)');
    await expect(notice(page).locator('.sp-refused-support')).toHaveCount(0);
  });
});

const SUPPORT_LINE = 'Only Spotify can lift this. Tell Spotify support, and the more people report it, the likelier they act.';

test.describe('phone: a refused Premium account', () => {
  test.use({ phonePlaying: STR_SPOTIFY, phoneOverrides: { '/spotify/info': { body: { ...INFO, product: 'premium' } } } });

  test('asks people to write to Spotify support, with its page and a message to copy', async ({ phone }) => {
    const { page } = phone;
    await expect(lead(page)).toHaveText(NAMED);
    await notice(page).locator('summary').click();
    // The why and what still plays stay first.
    await expect(notice(page).locator('details p').nth(0)).toHaveText(WHY);
    const rule = notice(page).locator('.sp-refused-support');
    await expect(rule.locator('p')).toHaveText(SUPPORT_LINE);
    const open = notice(page).locator('#spRefusedSupportOpen');
    await expect(open).toHaveText('Contact Spotify support');
    await expect(open).toHaveAttribute('href', 'https://support.spotify.com/contact-spotify-support/');
    await expect(open).toHaveAttribute('target', '_blank');
    await expect(notice(page).locator('#spRefusedSupportCopy')).toHaveText('Copy a message for Spotify');
    // The status poll leaves the opened help in place.
    const polls = () => phone.handler.calls.filter((c) => new URL(c.url).pathname === '/api/status').length;
    const before = polls();
    await expect.poll(polls, { timeout: 20_000 }).toBeGreaterThanOrEqual(before + 1);
    await expect(rule).toBeVisible();
    if (process.env.SHOOT_DIR) {
      await page.locator('#statusCard').screenshot({ path: `${process.env.SHOOT_DIR}/spotify-refused-support-phone.png`, animations: 'disabled' });
    }
  });
});

test.describe('phone: Premium, but only an older agent\'s short-lived flag', () => {
  const OLD = { ...INFO, product: 'premium', audioKeyRefused: true, accountRefusedName: '' };
  delete OLD.accountRefused;
  test.use({ phonePlaying: STR_SPOTIFY, phoneOverrides: { '/spotify/info': { body: OLD } } });

  test('gets the support part too', async ({ phone }) => {
    const { page } = phone;
    await expect(notice(page)).toBeVisible();
    await notice(page).locator('summary').click();
    await expect(notice(page).locator('.sp-refused-support')).toHaveCount(1);
  });
});

test.describe('phone: nothing to say', () => {
  test.use({ phonePlaying: STR_SPOTIFY, phoneOverrides: { '/spotify/info': { body: { ...INFO, accountRefused: false, accountRefusedName: '' } } } });

  test('an account that plays gets no notice', async ({ phone }) => {
    const { page } = phone;
    await expect(page.locator('#presets .preset.has-art')).toHaveCount(6);
    await expect(page.locator('#statusCard')).toContainText('Morning Light');
    await expect(notice(page)).toBeHidden();
  });
});

test.describe('phone: radio', () => {
  test.use({ phoneOverrides: { '/spotify/info': { body: INFO } } });

  test('radio is not Spotify: no notice', async ({ phone }) => {
    const { page } = phone;
    await expect(page.locator('#presets .preset.has-art')).toHaveCount(6);
    await expect(page.locator('#statusCard')).toContainText('Best Of Rock.FM');
    await expect(notice(page)).toBeHidden();
  });
});
