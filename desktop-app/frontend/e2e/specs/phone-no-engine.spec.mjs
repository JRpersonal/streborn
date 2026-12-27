// phone-no-engine (#2837): with the Spotify engine gone and a Spotify key on
// the speaker, the page says so when it opens and leads to the fix. Without a
// Spotify key, or with the engine there, it says nothing.

import { test, expect } from '../fixtures.mjs';
import { PHONE } from '../../testkit/demo-data.mjs';

const version = (goLibrespot) => ({ body: { ...PHONE.VERSION, goLibrespot } });
const key = (o) => ({ body: [{ slot: 6, name: 'My mix', ...o }] });
const SPOTIFY = key({ type: 'spotify', uri: 'spotify:playlist:0123456789abcdefghijkl' });
const RADIO = key({ type: 'radio', url: 'http://example.com/a' });

for (const [name, engine, presets, said] of [
  ['engine gone, Spotify key', 'missing', SPOTIFY, true],
  ['engine gone, radio only', 'missing', RADIO, false],
  ['engine there', 'present', SPOTIFY, false],
]) {
  test.describe(name, () => {
    test.use({ phoneOverrides: {
      '/api/agent/version': version(engine),
      '/api/presets': presets,
      '/api/agent/self-update': { body: { state: 'idle', current: 'v1.22.1', latest: 'v1.25.0', available: true, engine: engine === 'missing' ? 'missing' : 'ok' } },
    } });
    test(said ? 'says so and leads to the update' : 'says nothing', async ({ phone }) => {
      const { page } = phone;
      await expect(page.locator('#presets')).toContainText('My mix');
      const card = page.locator('#noEngineCard');
      if (!said) { await expect(card).toBeHidden(); return; }
      await expect(card).toContainText('Spotify engine is missing');
      if (process.env.SHOOT_DIR) await page.screenshot({ path: `${process.env.SHOOT_DIR}/phone-no-engine.png` });
      await card.getByRole('button', { name: 'Software update' }).click();
      await expect(page.locator('#suCard')).toBeInViewport();
      await expect(page.locator('#suCard')).toContainText('The update to v1.25.0 brings it back.');
    });
  });
}
