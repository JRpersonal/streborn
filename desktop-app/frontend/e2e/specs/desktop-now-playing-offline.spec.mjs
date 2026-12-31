// A speaker unplugged in the middle of a song (#1587): once it is listed as
// offline, the line kept the song, "playing" and a clock that ran on past the
// end of the track (11:12 of 8:19). It shows none of them then, and comes back
// by itself when the speaker answers. Until it is listed as offline the song
// stays, but the clock stops at the track's length.
//
//   E2E_PORT=4193 npx playwright test specs/desktop-now-playing-offline.spec.mjs --project=desktop

import { test, expect } from '../fixtures.mjs';
import { settle, runFor } from '../helpers/clock.mjs';
import { play } from '../helpers/nowplaying.mjs';
import { en } from '../helpers/i18n.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';

const SHOTS = process.env.E2E_SHOTS || '';
const LR = ROSTER.livingRoom;
const BR = ROSTER.bedroom;
const group = { master: LR.deviceID, senderIP: LR.host, members: [LR, BR].map((b) => ({ deviceID: b.deviceID, ip: b.host })) };
const GROUPED = { playing: { livingRoom: 'PLAY_STATE', bedroom: 'PLAY_STATE' }, zones: { livingRoom: group, bedroom: group } };
// The app looks at its known speakers once a minute.
const LOOK = 62_000;

// unplug leaves these speakers without an answer; an empty list plugs them in.
async function unplug(mock, off, listed = off) {
  const list = [LR, BR, ROSTER.kitchen].map((b) => ({ ...b, offline: listed.includes(b), offlineSinceSec: listed.includes(b) ? 130 : 0 }));
  for (const name of ['RefreshKnownBoxes', 'DiscoverBoxes']) await mock.set(name, { value: list });
  if (off.includes(LR)) for (const name of ['Status', 'TrackPosition', 'GetQueue']) await mock.set(name, { error: 'no route to host' });
}
const shot = (page, name) => (SHOTS ? page.screenshot({ path: `${SHOTS}/offline-${name}.png` }) : null);
const seconds = async (page) => (await page.locator('#trackElapsed').textContent()).split(':').reduce((a, n) => a * 60 + Number(n), 0);

for (const ui2 of [true, false]) {
  const name = ui2 ? 'ui2' : 'classic';
  test.describe(`a speaker unplugged mid-song, ${name}`, () => {
    test.use({ ui2, fakeClock: true });

    test('shows no song and no clock once it is offline, and comes back by itself', async ({ app, mock }) => {
      test.setTimeout(60_000);
      const { page } = app;
      const main = page.locator('#statusMain');
      await settle(page, 9_000);
      await play(page, 'spotify playing');
      await runFor(page, 33_000);
      await expect(main).toContainText('Gaslighting');
      await expect(page.locator('#trackProgress')).toBeVisible();

      // No answer, not listed yet: the song stays, the clock ends with it.
      await unplug(mock, [LR], []);
      await runFor(page, 400_000);
      await expect(main).toContainText('Gaslighting');
      expect(await seconds(page)).toBe(410);

      await unplug(mock, [LR]);
      await runFor(page, LOOK);
      await expect(main).toHaveText(en('status.unreachable'));
      await expect(page.locator('#trackProgress')).toBeHidden();
      await expect(page.locator('#nowCover')).toBeHidden();
      await expect(page.locator('#presets .preset.active')).toHaveCount(0);
      await shot(page, name);

      await unplug(mock, []);
      await play(page, 'spotify playing');
      await runFor(page, LOOK);
      await expect(main).toContainText('Gaslighting');
      await expect(page.locator('#trackProgress')).toBeVisible();
      expect(await seconds(page)).toBeLessThan(410);
    });
  });
}

test.describe('radio has no end', () => {
  test.use({ ui2: true, fakeClock: true });
  test('its clock keeps counting', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await play(page, 'radio playing');
    await runFor(page, 33_000);
    const before = await seconds(page);
    await runFor(page, 5_000);
    expect(await seconds(page)).toBeGreaterThan(before);
  });
});

test.describe('in a group', () => {
  test.use({ ui2: true, fakeClock: true, scenario: GROUPED });

  test('a member that is offline changes nothing, the main speaker takes the song along', async ({ app, mock }) => {
    test.setTimeout(60_000);
    const { page } = app;
    const main = page.locator('#statusMain');
    await settle(page, 20_000);
    await play(page, 'spotify playing');
    await runFor(page, 33_000);
    await unplug(mock, [BR]);
    await runFor(page, LOOK);
    await expect(main).toContainText('Gaslighting');
    await expect(page.locator('#trackProgress')).toBeVisible();
    await shot(page, 'group-member');

    await unplug(mock, [LR]);
    await runFor(page, LOOK);
    await expect(main).toHaveText(en('status.unreachable'));
    await expect(page.locator('#trackProgress')).toBeHidden();
    await shot(page, 'group-main');
  });
});
