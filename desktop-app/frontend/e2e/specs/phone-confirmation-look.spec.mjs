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
