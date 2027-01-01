// The saved songs on the phone remote (#2686): the card under Recently played
// with the how-to and the drawing of the remote, the 👍 next to a Recently
// played song and next to the song in the player, and removing with Undo.
//
//   E2E_PORT=4197 npx playwright test specs/phone-saved-songs.spec.mjs
//   E2E_SHOTS=<dir> adds pictures of the empty card and the card with songs.

import { test, expect } from '../fixtures.mjs';

const SHOTS = process.env.E2E_SHOTS;
const card = (page) => page.locator('#savedSongsCard');
const now = Date.now();
// wholePage takes the full page at a phone's width and in a wide window.
const wholePage = async (page, name) => {
  const was = page.viewportSize();
  for (const [label, width] of [['narrow', 390], ['wide', 1280]]) {
    await page.setViewportSize({ width, height: 844 });
    await page.screenshot({ path: `${SHOTS}/phone-recent-switch-${name}-${label}.png`, fullPage: true });
  }
  await page.setViewportSize(was);
};
const SONGS = [
  { id: 'a1', artist: 'Ada Demo Trio', title: 'Late Train', station: 'Jazz24', source: 'radio', ts: now - 60_000 },
  { id: 'a2', artist: 'Dire Straits', title: 'Sultans of Swing', station: 'Best Of Rock.FM', source: 'radio', ts: now - 3_600_000 },
];

test('an empty list explains how the remote fills it, with the drawing', async ({ phone }) => {
  const { page } = phone;
  await expect(card(page).locator('.ss-howto--empty')).toBeVisible();
  await expect(card(page)).toContainText("press 👍 on the speaker's remote");
  const art = card(page).locator('svg.ss-remote-art');
  await expect(art).toHaveAttribute('role', 'img');
  await expect(art).toHaveAttribute('aria-label', 'Remote control with the thumbs up key highlighted');
  if (SHOTS) await card(page).screenshot({ path: `${SHOTS}/phone-saved-songs-empty.png` });
});

test('the texts show the drawings of the buttons they name, not emoji', async ({ phone }) => {
  const { page } = phone;
  const paths = (loc) => loc.locator('svg').evaluateAll((all) => all.map((x) => x.innerHTML));
  await expect(page.locator('#recentList .station').filter({ hasText: 'Jazz24' })).toBeVisible();
  const [thumb, search] = await Promise.all(['button.ss-thumb', 'a.rec-spsearch'].map((c) => paths(page.locator('#recentList .station').filter({ hasText: 'Jazz24' }).locator(c))));
  const label = page.locator('#lblSsNowShow');
  const drawn = await paths(label);
  expect(drawn).toHaveLength(3);
  expect(drawn[0]).toBe(thumb[0]);
  expect(drawn[2]).toBe(search[0]);
  // Every drawing is silent, and what shows beside it is no emoji.
  await expect(label.locator('svg:not([aria-hidden="true"])')).toHaveCount(0);
  await expect(label).not.toContainText(/[\u{1F44D}\u{1F50D}\u2665]/u);
  const howto = card(page).locator('.ss-howto-body p');
  expect(await paths(howto)).toEqual([thumb[0], thumb[0], thumb[0]]);
  // As tall as the text around it, on its line.
  const h = await label.locator('svg').first().evaluate((x) => x.getBoundingClientRect().height / parseFloat(getComputedStyle(x.parentElement).fontSize));
  expect(h).toBeGreaterThan(1);
  expect(h).toBeLessThan(1.6);
});

test('the thumbs down is the thumbs up turned over', async ({ phone }) => {
  const { page } = phone;
  const turned = await page.evaluate(() => {
    const p = document.getElementById('savedSongsBody').appendChild(document.createElement('p'));
    p.innerHTML = window.ssArtText('\u{1F44D} \u{1F44E}');
    return [...p.querySelectorAll('svg')].map((x) => new DOMMatrix(getComputedStyle(x).transform).d);
  });
  expect(turned).toEqual([1, -1]);
});

test('the switch follows a change of the language, with its drawings', async ({ phone }) => {
  const { page } = phone;
  const label = page.locator('#lblSsNowShow');
  await expect(label).toContainText('Recently played');
  await page.locator('#langPick').evaluate((n) => { n.value = 'de'; n.onchange(); });
  await expect(label).toContainText('Zuletzt gespielt');
  await expect(label.locator('svg')).toHaveCount(3);
});

test('a translation can bring no markup into the text', async ({ phone }) => {
  const { page } = phone;
  const html = await page.evaluate(() => window.ssArtText('<img src=x onerror=alert(1)> \u{1F44D}', { '\u{1F44D}': '<b>x</b>' }));
  expect(html).not.toMatch(/<img|<b>/);
  expect(html).toContain('<svg');
});

test('a list with songs: the how-to one tap away, remove with Undo', async ({ phone }) => {
  const { page, handler } = phone;
  handler.options.savedSongs = SONGS.slice();
  await page.evaluate(() => window.loadSavedSongs());
  const rows = card(page).locator('.ss-row');
  await expect(rows).toHaveCount(2);
  await expect(card(page).locator('details.ss-howto summary')).toHaveText('How to fill this list');
  await expect(rows.first().locator('a.btn')).toHaveAttribute('href', 'https://open.spotify.com/search/Ada%20Demo%20Trio%20Late%20Train');
  await card(page).locator('details.ss-howto summary').click();
  if (SHOTS) await card(page).screenshot({ path: `${SHOTS}/phone-saved-songs-card.png` });
  await rows.nth(1).locator('button[data-act="remove"]').click();
  await expect(card(page).locator('.ss-row')).toHaveCount(1);
  await expect(card(page).locator('#ssStatus')).toContainText('Removed: Dire Straits - Sultans of Swing');
  expect(handler.calls.some((c) => c.method === 'DELETE' && c.url.includes('/api/saved-songs?id=a2'))).toBe(true);
  await card(page).locator('#ssUndo').click();
  await expect(card(page).locator('.ss-row')).toHaveCount(2);
});

test('the 👍 next to a Recently played song saves it and, pressed again, takes it back', async ({ phone }) => {
  const { page, handler } = phone;
  const thumb = page.locator('#recentList .station').filter({ hasText: 'Jazz24' }).locator('button.ss-thumb');
  await expect(thumb).toHaveAttribute('aria-pressed', 'false');
  await expect(thumb).toHaveAttribute('aria-label', 'Save song');
  await thumb.click();
  await expect(thumb).toHaveAttribute('aria-pressed', 'true');
  expect(handler.options.savedSongs[0]).toMatchObject({ artist: 'Ada Demo Trio', title: 'Late Train', station: 'Jazz24', source: 'radio' });
  await expect(card(page).locator('.ss-row')).toHaveCount(1);
  await thumb.click();
  await expect(thumb).toHaveAttribute('aria-pressed', 'false');
  await expect(card(page).locator('.ss-row')).toHaveCount(0);
});

test.describe('the player', () => {
  test.use({ phonePlaying: { name: 'Best Of Rock.FM', loc: 'http://192.0.2.50:8888/stream/2', key: 2 } });

  test('shows the 👍 for a radio song and saves what plays', async ({ phone }) => {
    const { page, handler } = phone;
    const btn = page.locator('#ssNowBtn');
    await expect(page.locator('#ssNow')).toBeVisible();
    await expect(btn).toHaveAttribute('aria-pressed', 'false');
    // Like the remote's thumbs key, the player's 👍 also asks for the Spotify
    // like; the speaker refuses it when STR's Spotify is not what plays.
    const like = page.waitForRequest((r) => r.method() === 'POST' && r.url().includes('/api/spotify/liked'));
    await btn.click();
    expect(JSON.parse((await like).postData() || '{}')).toEqual({ liked: true });
    await expect(btn).toHaveAttribute('aria-pressed', 'true');
    expect(handler.calls.some((c) => c.method === 'POST' && c.url.includes('/api/saved-songs?current=1'))).toBe(true);
    await expect(page.locator('#ssNowNote')).toContainText('Saved: The Demo Band - Morning Light');
    if (SHOTS) await page.locator('#lblNow').locator('xpath=..').screenshot({ path: `${SHOTS}/phone-saved-songs-player.png` });
  });
});

// Discussion #2796: the button is its glyph only, beside the title, and a
// switch in the Saved songs card takes it out of Now playing.
test.describe('the 👍 in Now playing', () => {
  test.use({ phonePlaying: { name: 'Best Of Rock.FM', loc: 'http://192.0.2.50:8888/stream/2', key: 2 } });

  test('is a 44 px glyph by the title, named for a screen reader', async ({ phone }) => {
    const { page } = phone;
    const btn = page.locator('#ssNowBtn');
    await expect(btn).toBeVisible();
    await expect(btn).toHaveAccessibleName('Save song');
    await expect(btn.locator('svg')).toBeVisible();
    await expect(btn).toHaveAttribute('aria-label', 'Save song');
    await expect(btn).toHaveAttribute('title', 'Save song');
    const box = await btn.boundingBox();
    expect(box.width).toBeGreaterThanOrEqual(44);
    expect(box.height).toBeGreaterThanOrEqual(44);
    // In the line under the title, or beside it in a wide window.
    await expect(page.locator('#nowArt')).toBeVisible();
    const under = await btn.boundingBox(), line = await page.locator('#status .st').first().boundingBox();
    expect(under.x).toBeGreaterThanOrEqual(line.x + line.width);
    expect(under.y).toBeLessThan(line.y + line.height);
    await page.setViewportSize({ width: 1000, height: 844 });
    const wide = await btn.boundingBox(), text = await page.locator('#status').boundingBox();
    expect(wide.x).toBeGreaterThanOrEqual(text.x + text.width);
    expect(wide.y).toBeLessThan(text.y + text.height);
  });

  test('the switch hides it on this phone, in Recently played too, the saved songs stay', async ({ phone }) => {
    const { page, handler } = phone;
    handler.options.savedSongs = SONGS.slice();
    await page.evaluate(() => window.loadSavedSongs());
    const sw = card(page).getByLabel('Show Save song/Add to Liked Songs and Search on Spotify under Now playing and Recently played');
    await expect(sw).toBeChecked();
    await expect(page.locator('#ssNowBtn')).toBeVisible();
    const row = page.locator('#recentList .station').filter({ hasText: 'Jazz24' });
    const thumb = row.locator('button.ss-thumb'), search = row.locator('a.rec-spsearch');
    await expect(thumb).toBeVisible();
    await expect(search).toBeVisible();
    if (SHOTS) await wholePage(page, 'on');
    await sw.uncheck();
    await expect(page.locator('#ssNowBtn')).toBeHidden();
    await expect(card(page).locator('.ss-row')).toHaveCount(2);
    // The rows lose the 👍 and the Spotify search, and keep the x. The list of
    // saved songs keeps its own search.
    await expect(page.locator('#recentList .ss-thumb:visible, #recentList .rec-spsearch:visible')).toHaveCount(0);
    await expect(row.locator('.rec-del')).toBeVisible();
    await expect(card(page).locator('.ss-row a.btn').first()).toBeVisible();
    if (SHOTS) await wholePage(page, 'off');
    await page.reload();
    await expect(page.locator('#status')).toContainText('Morning Light');
    await expect(card(page).locator('.ss-row')).toHaveCount(2);
    await expect(page.locator('#ssNowBtn')).toBeHidden();
    await expect(sw).not.toBeChecked();
    // A row drawn anew after the reload stays without them, too.
    await expect(row.locator('.rec-del')).toBeVisible();
    await expect(thumb).toBeHidden();
    await expect(search).toBeHidden();
    await sw.check();
    await expect(page.locator('#ssNowBtn')).toBeVisible();
    await expect(thumb).toBeVisible();
    await expect(search).toBeVisible();
  });
});
