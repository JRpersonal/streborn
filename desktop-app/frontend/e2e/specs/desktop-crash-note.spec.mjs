// desktop-crash-note: the note after a crash (crashnote.js, crashdetect.go) in
// both layouts: save opens the prepared mail, close ends it.
//
//   E2E_PORT=4192 npx playwright test specs/desktop-crash-note.spec.mjs --project=desktop
//   E2E_SHOTS=<dir> also saves the note in both layouts.

import { test, expect } from '../fixtures.mjs';
import { bundle, en } from '../helpers/i18n.mjs';

const SHOTS = process.env.E2E_SHOTS || '';
const NOTE = '#crashBanner:not(.hidden)';
const CRASH = { crashed: true, id: 'abc', when: '2026-01-02T03:04:05Z', system: 'macOS 27.3 (arm64)' };

for (const ui2 of [false, true]) {
  test.describe(ui2 ? 'new layout' : 'classic layout', () => {
    test.use({ ui2, scenario: { bindings: { LastCrash: { value: CRASH } } } });

    test('saves the log, opens the mail and is over', async ({ app, mock }) => {
      const { page } = app;
      const note = page.locator(NOTE);
      await expect(note).toBeVisible();
      await expect(note).toContainText(en('crashNote.title'));
      await expect(note).toContainText(en('crashNote.text'));
      expect(await note.evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1);
      expect(await mock.calls('SaveDiagnosticBundle')).toHaveLength(0);

      await mock.set('SaveDiagnosticBundle', { value: { savePath: '/tmp/str-diagnostic.zip', bytes: 20480 } });
      await note.getByRole('button', { name: en('footer.saveLogs') }).click();
      await expect.poll(async () => (await mock.calls('runtime.BrowserOpenURL')).map((c) => c.args[0]).join())
        .toContain('mailto:str@sichtbar-app.de?subject=ST%20Reborn%20crash%20report');
      await expect(page.locator(NOTE)).toHaveCount(0);
      expect((await mock.calls('MarkCrashSeen')).map((c) => c.args[0])).toEqual(['abc']);
    });

    test('closes without saving', async ({ app, mock }) => {
      const { page } = app;
      await page.locator(NOTE).getByRole('button', { name: en('banner.dismiss') }).click();
      await expect(page.locator(NOTE)).toHaveCount(0);
      expect((await mock.calls('MarkCrashSeen')).map((c) => c.args[0])).toEqual(['abc']);
      expect(await mock.calls('SaveDiagnosticBundle')).toHaveLength(0);
    });

    test.describe('in German', () => {
      test.use({ appLocale: 'de' });

      test('reads as written', async ({ app }) => {
        const { page } = app;
        await expect(page.locator(NOTE)).toContainText(bundle('de')['crashNote.title']);
        if (SHOTS) await page.screenshot({ path: `${SHOTS}/crash-note${ui2 ? '-ui2' : '-classic'}.png` });
      });
    });
  });
}

test('no crash, no note', async ({ app, mock }) => {
  await expect.poll(async () => (await mock.calls('LastCrash')).length).toBeGreaterThan(0);
  await expect(app.page.locator(NOTE)).toHaveCount(0);
});
