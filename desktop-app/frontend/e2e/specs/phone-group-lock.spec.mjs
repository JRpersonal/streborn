// The lock on a playing group: a tap closes it and the group is a fixed one, a
// tap opens it again (POST /api/box/zone/permanent, internal/webui/zones_permanent.go).
//
//   E2E_PORT=4471 npx playwright test specs/phone-group-lock.spec.mjs --project=phone
//   E2E_SHOTS=<dir> adds pictures of the whole page.

import { test, expect } from '../fixtures.mjs';
import { PHONE } from '../../testkit/demo-data.mjs';

const SHOTS = process.env.E2E_SHOTS;
const NAMES = { de: ['Wohnzimmer', 'Küche', 'Schlafzimmer', 'Arbeitszimmer'] };

// speaker answers like the main speaker of a group of three. state.lock is the
// record: { permanent, permanentWithGuests }.
async function speaker(page, state = {}, lang = 'en') {
  const names = NAMES[lang] || ['Living Room', 'Kitchen', 'Bathroom'];
  const members = names.slice(0, state.size || 3).map((name, i) => ({
    name, ip: i ? PHONE.PEERS[i - 1].ip : '127.0.0.1', deviceID: i ? PHONE.PEERS[i - 1].deviceID : 'DEV-0', isSelf: i === (state.follower ? 1 : 0), isMaster: i === 0, volume: 24 + i * 4, muted: false,
  }));
  const s = { toggle: true, lock: {}, answer: null, posts: [], hold: null, ...state };
  await page.route('**/api/box/zone/volume', (route) => s.silent ? route.abort() : route.fulfill({ json: {
    grouped: true, stereo: !!s.stereo, average: 28, loudest: 32, members: s.stereo ? members.slice(0, 2) : members,
    ...(s.toggle ? { permanentToggle: true } : {}), ...s.lock,
  } }));
  await page.route('**/api/box/zone/permanent', async (route) => {
    const body = route.request().postDataJSON();
    s.posts.push(body);
    if (s.hold) await s.hold;
    if (s.answer) return route.fulfill(s.answer);
    s.lock = body.permanent ? { permanent: true } : {};
    if (s.lost) return route.abort();
    return route.fulfill({ json: { ok: true, permanent: body.permanent, members: members.slice(1).map(({ name, ip, deviceID }) => ({ name, ip, deviceID })) } });
  });
  await page.evaluate(() => window.loadZone());
  await page.locator('#tabSpeakers').click();
  return s;
}
const lock = (page) => page.locator('#lblGroup .glockbtn');
// reach is how high the area is that a finger hits.
const reach = (locator) => locator.evaluate((el) => {
  el.scrollIntoView({ block: 'center' });
  const r = el.getBoundingClientRect();
  let n = 0;
  for (let y = Math.floor(r.top) - 30; y < r.bottom + 30; y++) if (el.contains(document.elementFromPoint(r.left + r.width / 2, y))) n += 1;
  return n;
});
const word = (page, key) => page.evaluate((k) => window.T[k], key);

test('a tap closes the lock, the next one opens it, and nothing moves', async ({ phone }) => {
  const { page } = phone;
  const s = await speaker(page);
  await expect(lock(page)).toHaveText('Group');
  await expect(lock(page)).toHaveAttribute('aria-pressed', 'false');
  await expect(lock(page)).toHaveAccessibleName('Group: make it a fixed group that forms by itself');
  await expect(lock(page)).toHaveAttribute('title', 'Group: make it a fixed group that forms by itself');
  const place = () => page.evaluate(() => ['#lblGroup .glockbtn', '#members'].map((q) => {
    const r = document.querySelector(q).getBoundingClientRect();
    return [Math.round(r.top + window.scrollY), Math.round(r.height)];
  }));
  const before = await place();
  expect(await reach(lock(page))).toBeGreaterThanOrEqual(44);

  await lock(page).tap();
  await expect(lock(page)).toHaveText('Fixed group');
  await expect(lock(page)).toHaveAttribute('aria-pressed', 'true');
  await expect(lock(page)).toHaveAccessibleName('Fixed group: let it play on, but no longer form by itself');
  await expect(page.locator('#lockNote')).toContainText('From now on Kitchen and Bathroom play along whenever Living Room plays.');
  expect(await place()).toEqual(before);

  await lock(page).tap();
  await expect(lock(page)).toHaveText('Group');
  await expect(page.locator('#lockNote')).toContainText(await word(page, 'lockOff'));
  expect(await place()).toEqual(before);
  expect(s.posts).toEqual([{ permanent: true }, { permanent: false }]);
});

test('one other speaker is spoken of as one', async ({ phone }) => {
  await speaker(phone.page, { size: 2 });
  await lock(phone.page).tap();
  await expect(phone.page.locator('#lockNote')).toContainText('From now on Kitchen plays along whenever Living Room plays.');
});

test('Undo asks for what was saved before, and is gone afterwards', async ({ phone }) => {
  const { page } = phone;
  const s = await speaker(page, { lock: { permanentWithGuests: true } });
  await expect(lock(page)).toHaveText('Fixed group'); // guests on top: still the fixed group
  await lock(page).tap();
  await page.locator('#lockNote').getByRole('button', { name: 'Undo' }).tap();
  await expect(lock(page)).toHaveText('Fixed group');
  await expect(lock(page)).toBeFocused();
  await expect(page.locator('#lockNote')).toBeHidden();
  expect(s.posts).toEqual([{ permanent: false }, { permanent: true, undo: true }]);
});

// A finger taps twice on one spot.
async function doubleTap(page, locator) {
  const b = await locator.boundingBox();
  for (let i = 0; i < 2; i++) await page.touchscreen.tap(b.x + b.width / 2, b.y + b.height / 2);
}

test('a double tap on Undo does not reach the button under the note', async ({ phone }) => {
  const { page } = phone;
  const sent = [];
  await page.route('**/api/box/zone', (route) => { sent.push(route.request().method()); return route.fulfill({ json: { ok: true } }); });
  const s = await speaker(page);
  await lock(page).tap();
  const undo = page.locator('#lockNote button');
  await expect(undo).toBeVisible();
  await page.evaluate(() => {
    document.body.style.paddingBottom = '900px';
    const y = (q) => { const r = document.querySelector(q).getBoundingClientRect(); return r.top + r.height / 2; };
    window.scrollBy(0, y('#btnUngroup') - y('#lockNote button'));
  });
  await doubleTap(page, undo);
  await expect(lock(page)).toHaveText('Group');
  expect(s.posts).toHaveLength(2);
  expect(sent).toEqual([]);
});

test('a double tap on the lock turns it once', async ({ phone }) => {
  const { page } = phone;
  const s = await speaker(page);
  const b = await lock(page).boundingBox();
  const tap = () => page.touchscreen.tap(b.x + 20, b.y + b.height / 2);
  await tap();
  await expect(page.locator('#lockNote')).toBeVisible();
  await tap();
  await expect(lock(page)).toHaveAttribute('aria-pressed', 'true');
  expect(s.posts).toHaveLength(1);
});

test('a lost answer: the page looks what the speaker saved', async ({ phone }) => {
  const { page } = phone;
  const s = await speaker(page, { lost: true });
  await lock(page).tap();
  await expect(page.locator('#lockNote')).toContainText('From now on Kitchen and Bathroom play along whenever Living Room plays.');
  await expect(lock(page)).toHaveAttribute('aria-pressed', 'true');
  await page.locator('#lockNote button').tap();
  await expect(lock(page)).toHaveAttribute('aria-pressed', 'false');
  await expect(page.locator('#lockNote')).toBeHidden();
  s.silent = true;
  await lock(page).tap();
  await expect(page.locator('#lockNote')).toHaveText('The speaker did not answer.');
});

test('no tap on the lock while a speaker leaves the group', async ({ phone }) => {
  const { page } = phone;
  const s = await speaker(page, { lock: { permanent: true } });
  let go;
  const left = new Promise((r) => { go = r; });
  await page.route('**/api/box/zone', async (route) => { await left; s.lock = {}; return route.fulfill({ json: { ok: true } }); });
  await page.locator('#members .leavebtn').first().tap();
  await expect(lock(page)).toBeDisabled();
  await page.evaluate(() => window.loadZone()); // a poll does not free it
  await expect(lock(page)).toBeDisabled();
  await page.evaluate(() => window.lockSet(false));
  expect(s.posts).toEqual([]);
  go();
  await expect(lock(page)).toBeEnabled();
  await expect(lock(page)).toHaveText('Group');
});

test('the saved groups show the automatic start the lock changed', async ({ phone }) => {
  const { page, handler } = phone;
  const group = (permanent) => ({ templates: [{ name: 'Evening', master: { name: 'Living Room' }, members: [{ name: 'Kitchen' }], permanent }], live: [] });
  handler.options.savedGroups = group(true);
  await speaker(page, { lock: { permanent: true } });
  await page.evaluate(() => window.loadSavedGroups());
  const auto = page.locator('#savedGroupsCard [data-sg-auto]');
  await expect(auto).toBeChecked();
  handler.options.savedGroups = group(false); // what the speaker does with it
  await lock(page).tap();
  await expect(auto).not.toBeChecked();

  // Switched on again elsewhere: deleting takes it back first all the same.
  handler.options.savedGroups = group(true);
  const off = page.waitForRequest((r) => r.url().endsWith('/api/groupkeys/autostart'));
  await page.locator('#savedGroupsCard [data-sg-del]').tap();
  await page.locator('#savedGroupsCard [data-sg-delyes]').tap();
  expect((await off).postDataJSON()).toEqual({ name: 'Evening', on: false });
  await expect(page.locator('#savedGroupsCard')).toBeHidden();
});

test('the lock is free again as soon as a saved group has started or is deleted', async ({ phone }) => {
  const { page, handler } = phone;
  handler.options.savedGroups = { templates: [{ name: 'Evening', master: { name: 'Living Room' }, members: [{ name: 'Kitchen' }] }], live: [] };
  const s = await speaker(page);
  await page.evaluate(() => window.loadSavedGroups());
  let go;
  const wait = () => new Promise((r) => { go = r; });
  let held = wait();
  await page.route('**/api/groupkeys/run', async (route) => { await held; return route.fallback(); });
  await page.route('**/api/groupkeys', async (route) => { await held; return route.fallback(); });
  // No read of the group frees it: that one comes up to 15 s later.
  await page.evaluate(() => { window.loadZone = async () => {}; });
  await page.locator('#savedGroupsCard [data-sg-run]').tap();
  await expect(lock(page)).toBeDisabled();
  go();
  await expect(lock(page)).toBeEnabled();
  held = wait();
  await page.locator('#savedGroupsCard [data-sg-del]').tap();
  await page.locator('#savedGroupsCard [data-sg-delyes]').tap();
  await expect(lock(page)).toBeDisabled();
  go();
  await expect(lock(page)).toBeEnabled();
  expect(s.posts).toEqual([]);
});

test('with guests the line does not promise that everybody plays along', async ({ phone }) => {
  const { page } = phone;
  await speaker(page, { lock: { permanentWithGuests: true } });
  await expect(page.locator('#groupKeep span:not(.off)')).toHaveText('It forms by itself as soon as Living Room plays. Speakers added for now are not part of it.');
  if (SHOTS) await page.screenshot({ path: `${SHOTS}/guests.png` });
});

test('a screen reader hears the note from a place that is always there', async ({ phone }) => {
  const { page } = phone;
  await speaker(page);
  const said = page.locator('#groupCard').locator('#lockSaid[role="status"]');
  await expect(said).toHaveText('');
  await expect(page.locator('#lockNote')).not.toHaveAttribute('role');
  await expect(page.locator('#lockNote')).not.toHaveAttribute('aria-live');
  await said.evaluate((e) => { e.dataset.same = '1'; });
  await lock(page).tap();
  await expect(said).toHaveText('From now on Kitchen and Bathroom play along whenever Living Room plays.');
  await expect(said).toHaveAttribute('data-same', '1');
});

for (const [what, answer] of [
  ['a speaker that refuses', { json: { ok: false, code: 'save-failed', error: 'x' } }],
  ['a speaker that answers with its page', { body: '<html></html>', contentType: 'text/html' }],
  ['a speaker that fails', { status: 500, body: 'x' }],
]) {
  test(`${what} leaves the lock as it was and says so`, async ({ phone }) => {
    const { page } = phone;
    await speaker(page, { answer });
    await lock(page).tap();
    await expect(page.locator('#lockNote')).toHaveText(await word(page, 'sgFail'));
    await expect(lock(page)).toHaveAttribute('aria-pressed', 'false');
  });
}

test('one change at a time, and a read under way does not draw the old lock', async ({ phone }) => {
  const { page } = phone;
  let go;
  const s = await speaker(page, { hold: new Promise((r) => { go = r; }) });
  await lock(page).tap();
  await expect(lock(page)).toHaveAttribute('aria-pressed', 'true');
  await page.evaluate(() => window.loadZone());
  await expect(lock(page)).toHaveAttribute('aria-pressed', 'true');
  await lock(page).tap();
  go();
  await expect(page.locator('#lockNote')).toBeVisible();
  await expect(lock(page)).toHaveAttribute('aria-pressed', 'true');
  expect(s.posts).toHaveLength(1);
});

test('a poll keeps the button, another language renames it', async ({ phone }) => {
  const { page } = phone;
  await speaker(page, { lock: { permanent: true } });
  await lock(page).evaluate((b) => { b.dataset.same = '1'; });
  await page.evaluate(() => window.loadZone());
  await expect(lock(page)).toHaveAttribute('data-same', '1');
  await page.evaluate(() => { window.T = { ...window.T, permGrp: 'Feste Gruppe' }; window.applyStaticI18n(); });
  await expect(lock(page)).toHaveText('Feste Gruppe');
});

for (const [what, state, text] of [
  ['a follower', { follower: true, toggle: false }, 'Group'],
  ['an answer without the toggle', { toggle: false, lock: { permanent: true } }, 'Fixed group'],
  ['a stereo pair', { stereo: true, toggle: false }, 'Pair'],
]) {
  test(`${what} has no button`, async ({ phone }) => {
    const { page } = phone;
    await speaker(page, state);
    await expect(page.locator('#lblGroup')).toHaveText(text);
    await expect(lock(page)).toHaveCount(0);
    await expect(page.locator('#groupKeep')).toBeHidden();
  });
}

for (const lang of ['ar', 'de', 'fi']) {
  for (const scale of [1, 3]) {
    test.describe(`${lang}, text size ${scale}`, () => {
      test.use({ phoneLang: lang });
      test('fits a narrow phone, the note stays above the tabs', async ({ phone }) => {
        const { page } = phone;
        await page.setViewportSize({ width: 320, height: 640 });
        await speaker(page, {}, lang);
        await page.evaluate((n) => window.a11ySetScale(n), scale);
        await lock(page).tap();
        await expect(page.locator('#lockNote button')).toBeVisible();
        const box = (q) => page.locator(q).boundingBox();
        const [note, bar, undo] = [await box('#lockNote'), await box('.tabbar'), await box('#lockNote button')];
        expect(note.y + note.height).toBeLessThanOrEqual(bar.y);
        expect(await reach(page.locator('#lockNote button'))).toBeGreaterThanOrEqual(44);
        expect(undo.x).toBeGreaterThanOrEqual(note.x);
        expect(undo.x + undo.width).toBeLessThanOrEqual(note.x + note.width);
        expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320);
        if (SHOTS) await page.screenshot({ path: `${SHOTS}/narrow-${lang}-size${scale}.png` });
      });
    });
  }
}

if (SHOTS) {
  for (const scheme of ['light', 'dark']) {
    for (const width of [360, 412]) {
      test.describe(`pictures ${scheme} ${width}`, () => {
        test.use({ phoneLang: 'de', colorScheme: scheme, phoneOverrides: {
          '/api/peers': { body: PHONE.PEERS.map((p, i) => ({ ...p, name: NAMES.de[i + 1] })) },
          '/api/box/settings': { body: { ...PHONE.SETTINGS, name: NAMES.de[0] } },
        } });
        test('open, closed, note', async ({ phone }) => {
          const { page } = phone;
          await page.setViewportSize({ width, height: 860 });
          await speaker(page, {}, 'de');
          await page.evaluate(() => window.loadPeers());
          // Without the blue the browser lays over a tapped button for a moment.
          await page.addStyleTag({ content: '* { -webkit-tap-highlight-color: transparent !important; }' });
          const shot = (name, fullPage) => page.screenshot({ path: `${SHOTS}/${scheme}-${width}-${name}.png`, fullPage });
          await shot('1-open', true);
          await lock(page).tap();
          await expect(page.locator('#lockNote')).toBeVisible();
          await shot('2-note-closed', false);
          await page.evaluate(() => window.lockSay(''));
          await shot('3-closed', true);
          await lock(page).tap();
          await expect(page.locator('#lockNote')).toBeVisible();
          await shot('4-note-open', false);
        });
      });
    }
  }
}
