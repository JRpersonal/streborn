// desktop-preset-address: a radio key names the address it plays when the
// pointer rests on its name (discussion #2103), in both layouts. The tile
// itself shows nothing new. The address rode on the bitrate line until the
// keys stopped printing their bitrate (discussion #1587).

import { test, expect } from '../fixtures.mjs';
import { PRESETS } from '../../testkit/demo-data.mjs';

for (const ui2 of [false, true]) {
  test.describe(ui2 ? 'UI 2.0 layout' : 'classic layout', () => {
    test.use({ ui2 });

    test('the name of a radio key carries its bitrate and the station address in its title', async ({ app }) => {
      const { page } = app;
      const radio = PRESETS.find((p) => p.type !== 'spotify' && /^https?:\/\//.test(p.stream_url || ''));
      const tile = page.locator('#presets .preset', { hasText: radio.name }).first();
      await expect(tile.locator('.name')).toHaveAttribute('title', `${radio.name}\n${radio.bitrate} kbit/s\n${radio.stream_url}`);
    });
  });
}
