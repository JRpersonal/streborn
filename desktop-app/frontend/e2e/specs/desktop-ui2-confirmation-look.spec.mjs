// A confirmation (saved, added, done) looks the same everywhere: the shell's
// green, readable on its ground, and the size of the help text around it. A
// core tester saw the Library's "added to your speakers" line much larger than
// the text beside it (discussion #1587). The phone page's half is
// phone-confirmation-look.spec.mjs.
//
//   E2E_PORT=4481 npx playwright test specs/desktop-ui2-confirmation-look.spec.mjs
//   SHOOT_DIR=<dir> also saves pictures of the whole window.

import { test, expect } from '../fixtures.mjs';
import { measureContrast } from '../helpers/contrast.mjs';
import { openUi2View } from '../helpers/ui2nav.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';
import { speakersScenario } from '../../testkit/scenario.mjs';

const GREEN = { dark: 'rgb(92, 201, 138)', light: 'rgb(26, 107, 60)' };
const SHOTS = process.env.SHOOT_DIR || '';
const look = (loc) => loc.evaluate((el) => { const s = getComputedStyle(el); return { color: s.color, size: s.fontSize }; });

async function shoot(page, name) {
  if (!SHOTS) return;
  for (const [width, height] of [[1000, 536], [1240, 740]]) {
    await page.setViewportSize({ width, height });
    await page.locator('.setup-ok').first().scrollIntoViewIfNeeded();
    await page.screenshot({ path: `${SHOTS}/desktop-${name}-${width}.png` });
  }
}

async function looksConfirmed(page, line, help, theme) {
  await expect(line).toBeVisible();
  const got = await look(line);
  expect(got.color).toBe(GREEN[theme]);
  expect(got.size).toBe((await look(help)).size);
  const text = (await line.textContent()).trim().slice(0, 40);
  const row = (await measureContrast(page)).find((r) => r.kind === 'text' && r.text === text);
  expect(row.ratio).toBeGreaterThanOrEqual(4.5);
}

for (const theme of ['dark', 'light']) {
  for (const appLocale of SHOTS ? ['en', 'de'] : ['en']) {
    test.describe(`${theme} ${appLocale}`, () => {
      test.use({ ui2: true, theme, appLocale, scenario: { ...speakersScenario(), bindings: {
        EnableBoxMediaServer: { value: null },
        ListBoxMediaServers: { value: [{ id: 'demo-nas', friendlyName: 'Living Room NAS', enabled: false }] },
      } } });

      test('Library: the server went onto the speakers', async ({ app: { page }, mock }) => {
        await openUi2View(page, 'library');
        const host = page.locator('#libOnSpeakersMsg');
        await expect(host).toHaveAttribute('role', 'status');
        await page.locator('#libOnSpeakersBtn').click();
        await looksConfirmed(page, host.locator('.setup-ok'), page.locator('#view-library .lib2-hint').first(), theme);
        await shoot(page, `library-${theme}-${appLocale}`);

        // Not reached: the same size, and red.
        await mock.set('EnableBoxMediaServer', { error: 'timeout' });
        await page.locator('#libOnSpeakersBtn').click();
        const bad = await look(host.locator('.setup-warn'));
        expect(bad.size).toBe((await look(page.locator('#view-library .lib2-hint').first())).size);
        expect(bad.color).not.toBe(GREEN[theme]);
      });

      test('Speaker page: a server was added', async ({ app: { page } }) => {
        await openUi2View(page, 'settings');
        await page.locator('#ui2SpkAll').click();
        await page.locator(`#view-speakers .spl-open[data-host="${ROSTER.livingRoom.host}"]`).click();
        await page.locator('#ui2SpkTab-network').click();
        const host = page.locator('#musicLibMsg');
        await expect(host).toHaveAttribute('role', 'status');
        await page.locator('#musicLibList [data-mlidx="0"]').click();
        await looksConfirmed(page, host.locator('.setup-ok'), page.locator('#musicLibSection > small'), theme);
        await shoot(page, `speaker-${theme}-${appLocale}`);
      });
    });
  }
}
