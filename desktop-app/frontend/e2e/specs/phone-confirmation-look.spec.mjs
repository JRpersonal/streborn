// A confirmation (saved, added, done) on the phone page is green and keeps the
// size of the text around it, as in the desktop app; it was in the ordinary
// text colour here (discussion #1587). Work in progress stays neutral, a
// failure keeps its own colour. The app's half is
// desktop-ui2-confirmation-look.spec.mjs.
//
//   E2E_PORT=4481 npx playwright test specs/phone-confirmation-look.spec.mjs
//   SHOOT_DIR=<dir> also saves pictures of the whole page.

import { test, expect } from '../fixtures.mjs';
import { measureContrast } from '../helpers/contrast.mjs';

const GREEN = { dark: 'rgb(92, 201, 138)', light: 'rgb(26, 107, 60)' };
const SHOTS = process.env.SHOOT_DIR || '';
const SERVERS = { servers: [{ id: 'demo-nas', friendlyName: 'Living Room NAS', enabled: false }] };
const look = (loc) => loc.evaluate((el) => { const s = getComputedStyle(el); return { color: s.color, size: s.fontSize }; });

// The speaker's answer to a write on path. While reply.hold is pending the page
// shows its line for work in progress.
async function answer(page, path, method, reply) {
  await page.route(`**${path}*`, async (route) => {
    if (route.request().method() !== method) return route.fallback();
    if (reply.hold) await reply.hold;
    return route.fulfill({ status: reply.ok ? 200 : 500, contentType: 'application/json', body: '{"ok":true}' });
  });
}

for (const theme of ['dark', 'light']) {
  for (const phoneLang of SHOTS ? ['en', 'de'] : ['en']) {
    test.describe(`${theme} ${phoneLang}`, () => {
      test.use({ phoneLang, phoneOverrides: { '/api/box/mediaservers': { body: SERVERS } } });

      test('adding a music server: neutral, then green, a failure not', async ({ phone: { page } }) => {
        await page.evaluate((v) => window.a11ySetTheme(v), theme);
        let go;
        const reply = { ok: true, hold: new Promise((r) => { go = r; }) };
        await answer(page, '/api/box/mediaservers', 'POST', reply);
        await page.locator('#tabSpeakers').click();
        const msg = page.locator('#musicLibMsg');
        const help = page.locator('#lblMusicLibSum');
        const add = page.locator('#musicLibList .btn').first();
        await expect(msg).toHaveAttribute('role', 'status');

        await add.click();
        await expect(msg).not.toBeEmpty();
        expect(await look(msg)).toEqual(await look(help));
        go();
        await expect(msg).toHaveClass('msg ok');
        expect(await look(msg)).toEqual({ color: GREEN[theme], size: (await look(help)).size });
        const row = (await measureContrast(page)).find((r) => r.what === '#musicLibMsg' && r.kind === 'text');
        expect(row.ratio).toBeGreaterThanOrEqual(4.5);
        if (SHOTS) {
          await msg.scrollIntoViewIfNeeded();
          await page.screenshot({ path: `${SHOTS}/phone-library-${theme}-${phoneLang}.png`, fullPage: true });
        }

        reply.ok = false;
        await add.click();
        await expect(msg).toHaveClass('msg bad');
        expect((await look(msg)).color).not.toBe(GREEN[theme]);
      });
    });
  }
}

// The rows of "Update all speakers": green belongs to a speaker that is done.
// What waits or is at work is emphasised in the text colour, and a speaker on
// the new version whose Spotify engine failed is a warning, not a success.
const token = (page, name) => page.evaluate((n) => {
  const d = document.createElement('i');
  d.style.color = `var(--${n})`;
  document.body.append(d);
  const c = getComputedStyle(d).color;
  d.remove();
  return c;
}, name);
const SU = '/api/agent/self-update';
const at = (i, name, extra) => ({ name, ip: `192.0.2.${60 + i}`, port: 8888, version: '1.0.21', target: '1.1.1', needs: true, ...extra });
const fleet = (mode, speakers) => ({ [SU]: { body: { state: 'idle', current: '1.0.21', latest: '1.1.1', available: true, engine: 'ok',
  fleet: { mode, target: '1.1.1', at: '2026-10-26T12:00:00Z', speakers } } } });

test.describe('Update all speakers while it runs', () => {
  test.use({ phoneOverrides: fleet('running', [
    at(0, 'Loading', { state: 'updating', phase: 'downloading', pct: 40 }),
    at(1, 'Restarting', { state: 'updating', phase: 'rebooting' }),
    at(2, 'Engine', { state: 'updating', phase: 'engine' }),
    at(3, 'Checking', { state: 'updating', phase: 'checking' }),
    at(4, 'Done', { state: 'done', version: '1.1.1' }),
    at(5, 'Half', { state: 'done', version: '1.1.1', reason: 'engine download failed' }),
  ]) });
  test('only the finished speaker is green', async ({ phone: { page } }) => {
    await page.locator('#tabMore').click();
    const row = (name) => page.locator('#suFleetList li', { hasText: name }).locator('.s');
    await expect(page.locator('#suFleetList li')).toHaveCount(6);
    const [fg, green, amber] = [await token(page, 'fg'), await token(page, 'kbgreen'), await token(page, 'kbamber')];
    for (const i of [0, 1, 2, 3]) await expect(page.locator('#suFleetList .s').nth(i)).toHaveCSS('color', fg);
    await expect(page.locator('#suFleetList .s').nth(4)).toHaveCSS('color', green);
    await expect(row('Half')).toHaveCSS('color', amber);
  });
});

test.describe('Update all speakers before it starts', () => {
  test.use({ phoneOverrides: fleet('plan', [at(0, 'Living Room', { self: true, state: 'waiting' }), at(1, 'Kitchen', { state: 'waiting' })]) });
  test('an update that waits is not green', async ({ phone: { page } }) => {
    await page.locator('#tabMore').click();
    await expect(page.locator('#suFleetList li')).toHaveCount(2);
    await expect(page.locator('#suFleetList .s').first()).toHaveCSS('color', await token(page, 'fg'));
  });
});

test.describe('while a song plays', () => {
  test.use({ phonePlaying: { name: 'Best Of Rock.FM', loc: 'http://192.0.2.50:8888/stream/2', key: 2 } });
  test('a saved song the speaker did not take off is a failure, not "Removed"', async ({ phone: { page } }) => {
    const btn = page.locator('#ssNowBtn');
    await btn.click();
    const note = page.locator('#ssNowNote');
    await expect(note).toHaveClass(/\bok\b/);
    await expect(btn).toHaveAttribute('aria-pressed', 'true');
    await page.route('**/api/saved-songs*', (r) => (r.request().method() === 'DELETE' ? r.fulfill({ status: 500, body: '' }) : r.fallback()));
    await btn.click();
    await expect(note).toContainText('500');
    await expect(note).not.toHaveClass(/\bok\b/);
    await expect(btn).toHaveAttribute('aria-pressed', 'true');
  });
});

// An old "Saved." must not stand there while the next write is on its way.
const SETTINGS = [
  ['identMsg', '/api/box/identify', { shown: true }, () => document.getElementById('btnIdent').click()],
  ['dispMsg', '/api/box/display-clock', { ok: true }, () => { window.saveDisplay('clock', true); }],
  ['svMsg', '/api/box/start-volume', { ok: true }, () => { window.saveStartVol(window.svLast === 20 ? 21 : 20); }],
  ['mvMsg', '/api/box/max-volume', { ok: true }, () => { window.saveMaxVol(window.mvLast === 50 ? 51 : 50); }],
  ['fkMsg', '/api/box/folder-keys-from-top', { ok: true }, () => { window.saveFolderKeysFromTop(true); }],
];
for (const [id, path, body, act] of SETTINGS) {
  test(`${id}: the old confirmation goes when the next write starts`, async ({ phone: { page } }) => {
    const wait = [];
    let hold = false;
    await page.route(`**${path}`, async (r) => {
      if (r.request().method() !== 'POST') return r.fallback();
      if (hold) await new Promise((go) => { wait.push(go); });
      return r.fulfill({ json: body });
    });
    const msg = page.locator(`#${id}`);
    await expect(msg).toHaveAttribute('role', 'status');
    await page.evaluate(act);
    await expect(msg).toHaveClass('msg ok');
    hold = true;
    await page.evaluate((i) => { const b = document.getElementById(i); if (b) b.disabled = false; }, 'btnIdent');
    await page.evaluate(act);
    await expect.poll(() => wait.length).toBe(1);
    await expect(msg).toHaveText('');
    wait[0]();
    await expect(msg).toHaveClass('msg ok');
  });
}

test.describe('the note under the keys on Play', () => {
  const KEYS = [{ slot: 1, name: 'Rock', type: 'radio', stream_url: 'http://example.com/rock' }, { slot: 2, name: 'Jazz', type: 'radio', stream_url: 'http://example.com/jazz' }];
  test.use({ phoneOverrides: { '/api/presets': { body: KEYS } } });
  for (const [to, what] of [[2, 'a swap'], [5, 'a move']]) {
    for (const ok of [true, false]) {
      test(`${what} that ${ok ? 'worked is green' : 'failed is not neutral'}`, async ({ phone: { page } }) => {
        await page.route('**/api/box/preset-*', (r) => r.fulfill(ok ? { json: { ...KEYS[0], slot: to } } : { status: 500, body: '' }));
        await page.locator('#presets .preset[data-slot="1"] .ren').click();
        await page.locator('#presets .renmove').click();
        await page.locator(`#presets .mvgrid button[data-to="${to}"]`).click();
        const note = page.locator('#holdNote');
        await expect(note).toBeVisible();
        await expect(note).toHaveCSS('color', await token(page, ok ? 'kbgreen' : 'accent'));
      });
    }
  }
  // Holding a key whose content would go asks first (showMoveOffer); the
  // answer is told in the same note.
  test('a move answered in the card under the keys is green there too', async ({ phone: { page } }) => {
    await page.route('**/api/box/preset-*', (r) => r.fulfill({ json: { ...KEYS[0], slot: 2 } }));
    await page.evaluate(() => window.showMoveOffer({ slot: 1, name: 'Rock' }, 2));
    await page.locator('#moveCard button').first().click();
    const note = page.locator('#holdNote');
    await expect(note).toBeVisible();
    await expect(note).toHaveCSS('color', await token(page, 'kbgreen'));
  });
});
