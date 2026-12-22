// desktop-speaker-update-whats-new: the speaker update card links to the
// release page of the version the update brings, so the owner can read what
// changes before the speakers restart (discussion #2730). The version is the
// app's own, because that is the software the update puts on the speakers.
//
//   E2E_PORT=4391 npx playwright test specs/desktop-speaker-update-whats-new.spec.mjs

import { test, expect } from '../fixtures.mjs';
import { en } from '../helpers/i18n.mjs';
import { APPINFO } from '../../testkit/demo-data.mjs';

const RELEASE = `https://github.com/JRpersonal/streborn/releases/tag/${APPINFO.version}`;
const NO_STICK = { '/api/stick/status': { status: 200, body: { mounted: false } } };

for (const ui2 of [false, true]) {
  test.describe(ui2 ? 'UI 2.0' : 'classic', () => {
    test.use({
      ui2,
      scenario: {
        boxes: ['livingRoom', 'bedroom'],
        boxPatches: { bedroom: { version: 'v1.0.10', build: '2026-09-30' } },
        routes: NO_STICK,
      },
    });

    test('the card names the new version and opens its release page', async ({ app, mock }) => {
      const { page } = app;
      const link = page.locator('#speakerUpdateCard #sucNotes');
      await expect(link).toHaveText(en('speakerUpdate.whatsNew', { version: APPINFO.version }));
      await link.click();
      await expect.poll(async () => (await mock.calls('runtime.BrowserOpenURL')).map((c) => c.args[0])).toContain(RELEASE);
      // Reading the notes is not an answer to the card: it stays up.
      await expect(page.locator('#speakerUpdateCard')).toBeVisible();
      if (process.env.SHOOT_DIR) await page.locator('#speakerUpdateCard').screenshot({ path: `${process.env.SHOOT_DIR}/whats-new-${ui2 ? 'ui2' : 'classic'}.png` });
    });
  });
}
