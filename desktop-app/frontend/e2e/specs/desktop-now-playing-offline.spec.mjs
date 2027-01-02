// A speaker unplugged in the middle of a song (#1587): once it is listed as
// offline, the line kept the song, "playing" and a clock that ran on past the
// end of the track (11:12 of 8:19). It shows none of them then, and comes back
// by itself when the speaker answers, whether the speaker list or the status
// poll notices first. Until it is listed as offline the song stays, but the
// clock stands still once two status polls in a row went unanswered.
//
//   E2E_PORT=4193 npx playwright test specs/desktop-now-playing-offline.spec.mjs --project=desktop

import { test, expect } from '../fixtures.mjs';
import { settle, runFor } from '../helpers/clock.mjs';
import { NOW, play } from '../helpers/nowplaying.mjs';
import { en } from '../helpers/i18n.mjs';
import { ROSTER, statusXml } from '../../testkit/demo-data.mjs';

const SHOTS = process.env.E2E_SHOTS || '';
const LR = ROSTER.livingRoom;
const BR = ROSTER.bedroom;
const group = { master: LR.deviceID, senderIP: LR.host, members: [LR, BR].map((b) => ({ deviceID: b.deviceID, ip: b.host })) };
const GROUPED = { playing: { livingRoom: 'PLAY_STATE', bedroom: 'PLAY_STATE' }, zones: { livingRoom: group, bedroom: group } };
const pair = { stereo: { id: 'pair-demo', masterDeviceID: LR.deviceID, name: 'Lounge', members: [LR, BR].map((b, i) => ({ deviceID: b.deviceID, ip: b.host, role: i ? 'RIGHT' : 'LEFT' })) } };
const PAIRED = { playing: GROUPED.playing, zones: { livingRoom: pair, bedroom: pair } };
// The app looks at its known speakers once a minute, and at an idle one's
// status every 15 s.
const LOOK = 62_000;
const POLL = 16_000;
const GONE = { error: 'no route to host' };
const READS = ['Status', 'TrackPosition', 'GetQueue', 'StreamTitleInfo', 'StreamBitrate', 'SpotifyNowPlaying'];
const STATION = 'Best Of Rock.FM';

// listed is what every look at the speakers answers from now on.
async function listed(mock, off) {
  const value = [LR, BR, ROSTER.kitchen].map((b) => ({ ...b, offline: off.includes(b), offlineSinceSec: off.includes(b) ? 130 : 0 }));
  for (const name of ['RefreshKnownBoxes', 'DiscoverBoxes']) await mock.set(name, { value });
}
const silent = async (mock) => { for (const name of READS) await mock.set(name, GONE); };
// noList: no new list comes, as during an update.
const noList = async (mock) => { for (const name of ['RefreshKnownBoxes', 'DiscoverBoxes']) await mock.set(name, { never: true }); };
// look has the app look at its speakers now.
const look = async (page) => { await page.locator('#refreshBtn').evaluate((b) => b.click()); await runFor(page, 100); };
const shot = (page, name) => (SHOTS ? page.screenshot({ path: `${SHOTS}/offline-${name}.png` }) : null);
const seconds = async (page) => (await page.locator('#trackElapsed').textContent()).split(':').reduce((a, n) => a * 60 + Number(n), 0);
const lit = (page) => page.locator('#presets .preset.playing');
const line = (page) => page.locator('#statusMain');

// showsGone: nothing of what the speaker played is left on screen.
async function showsGone(page) {
  await expect(line(page)).toHaveText(en('status.unreachable'));
  await expect(page.locator('#trackProgress')).toBeHidden();
  await expect(page.locator('#nowCover')).toBeHidden();
  await expect(lit(page)).toHaveCount(0);
}
async function showsRadio(page) {
  await expect(line(page)).toContainText(STATION);
  await expect(lit(page)).toHaveCount(1);
}
// gone: radio plays from key 2, then the speaker is unplugged and listed so.
async function gone(page, mock) {
  await settle(page, 9_000);
  await play(page, 'radio playing');
  await runFor(page, 33_000);
  await showsRadio(page);
  await expect(page.locator('#trackProgress')).toBeVisible();
  await silent(mock);
  await listed(mock, [LR]);
  await look(page);
  await showsGone(page);
}

for (const ui2 of [true, false]) {
  const name = ui2 ? 'ui2' : 'classic';
  test.describe(`a speaker unplugged while it plays, ${name}`, () => {
    test.use({ ui2, fakeClock: true });
    test.setTimeout(60_000);

    test('the clock stops with the answers, and offline there is no song', async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 9_000);
      await play(page, 'spotify playing');
      await runFor(page, 33_000);
      await expect(page.locator('#trackProgress')).toBeVisible();

      // No answer, not listed yet: the song stays, the clock stands still
      // after the second unanswered poll, long before the song's end.
      const before = await seconds(page);
      await silent(mock);
      await listed(mock, []);
      await runFor(page, 20_000);
      const held = await seconds(page);
      expect(held).toBeGreaterThan(before);
      expect(held).toBeLessThan(before + 16);
      await runFor(page, 400_000);
      await expect(line(page)).toContainText('Gaslighting');
      expect(await seconds(page)).toBe(held);

      // It answers again: the clock follows what it says.
      await play(page, 'spotify playing');
      await runFor(page, POLL);
      const back = await seconds(page);
      await runFor(page, 3_000);
      expect(await seconds(page)).toBe(back + 3);
      await silent(mock);

      await listed(mock, [LR]);
      await runFor(page, LOOK);
      await showsGone(page);
      await shot(page, name);
    });

    // The clock stands still, then something drops what plays: when the
    // speaker answers again the time is what it says, at no moment the time
    // of day or the song's end.
    const held = async (page, mock) => {
      await settle(page, 9_000);
      await play(page, 'spotify playing');
      await runFor(page, 33_000);
      await silent(mock);
      await listed(mock, []);
      await runFor(page, 40_000);
      return seconds(page);
    };
    const backFine = async (page, was) => {
      const shown = [];
      for (let i = 0; i < 60; i++) {
        await runFor(page, 400);
        if (await page.locator('#trackProgress').isVisible()) shown.push(await seconds(page));
      }
      expect(shown.length).toBeGreaterThan(0);
      expect(Math.max(...shown)).toBeLessThan(was + 60);
    };

    test('back at a new address with the clock held', async ({ app, mock }) => {
      const { page } = app;
      const was = await held(page, mock);
      await play(page, 'spotify playing');
      await mock.set('TrackPosition', GONE);
      const moved = [{ ...LR, host: '192.0.2.77' }, BR, ROSTER.kitchen];
      for (const n of ['RefreshKnownBoxes', 'DiscoverBoxes']) await mock.set(n, { value: moved });
      await look(page);
      await runFor(page, 6_000);
      // No reading yet: no time at all rather than a wrong one.
      await expect(page.locator('#trackProgress')).toBeHidden();
      await play(page, 'spotify playing');
      await backFine(page, was);
    });

    test('a key pressed in vain with the clock held', async ({ app, mock }) => {
      const { page } = app;
      const was = await held(page, mock);
      await mock.set('PlaySlot', GONE);
      await page.locator('#presets .preset[data-slot="2"]').click();
      await runFor(page, 6_000);
      await play(page, 'spotify playing');
      await backFine(page, was);
    });

    test('another speaker with the same song does not carry on from the held clock', async ({ app, mock }) => {
      const { page } = app;
      await held(page, mock);
      await play(page, 'spotify playing');
      // The question to the first one is still on its way.
      await mock.set('TrackPosition', { byHost: {
        [LR.host]: { value: { ...NOW['spotify playing'].TrackPosition, positionSec: 200 }, delayMs: 4_000 },
        [BR.host]: { value: { ...NOW['spotify playing'].TrackPosition, positionSec: 3 } },
      } });
      await runFor(page, 5_200);
      await page.evaluate((h) => {
        const e = document.querySelector(`#ui2Speakers [data-host="${h}"], #boxSelect [data-host="${h}"]`);
        (e.matches('button, .box-btn') ? e : e.querySelector('button')).click();
      }, BR.host);
      await backFine(page, 0);
    });

    test('the list says it is back: the display returns at once', async ({ app, mock }) => {
      const { page } = app;
      await gone(page, mock);
      await play(page, 'radio playing');
      await listed(mock, []);
      await look(page);
      await showsRadio(page);
      await runFor(page, 2_000);
      await expect(page.locator('#trackProgress')).toBeVisible();
    });

    test('it answers before the list says so: the answer counts', async ({ app, mock }) => {
      const { page } = app;
      await gone(page, mock);
      await play(page, 'radio playing');
      await noList(mock);
      await page.evaluate(() => {
        window.__grid = 0;
        new MutationObserver((m) => { window.__grid += m.length; }).observe(document.querySelector('#presets'), { childList: true });
      });
      await runFor(page, POLL);
      await showsRadio(page);
      await expect(page.locator('#trackProgress')).toBeVisible();
      if (ui2) await expect(page.locator('#ui2Player')).not.toHaveClass(/is-offline/);

      // And it stays: the keys are not built anew with every poll.
      const built = await page.evaluate(() => window.__grid);
      await runFor(page, 11_000);
      await showsRadio(page);
      expect(await page.evaluate(() => window.__grid)).toBe(built);
    });

    test('an answer from before the listing is dropped, whichever way it ends', async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 9_000);
      await play(page, 'radio playing');
      await runFor(page, 33_000);
      // The next status answer takes 9 s; the speaker is listed as offline meanwhile.
      await mock.set('Status', { value: NOW['radio playing'].Status, delayMs: 9_000 });
      const asked = await mock.count('Status');
      await runFor(page, 6_000);
      expect(await mock.count('Status')).toBeGreaterThan(asked);
      await mock.set('Status', GONE);
      await listed(mock, [LR]);
      await look(page);
      await showsGone(page);
      expect(await page.evaluate(() => window.__strMock.openCalls.Status || 0), 'the answer is still on its way').toBeGreaterThan(0);
      await noList(mock);
      await runFor(page, 9_000);
      expect(await page.evaluate(() => window.__strMock.openCalls.Status || 0)).toBe(0);
      await showsGone(page);
    });

    test('a key pressed on it shows at once, and stays when the speaker plays', async ({ app, mock }) => {
      const { page } = app;
      await gone(page, mock);
      await mock.set('PlaySlot', { value: null, delayMs: 3_000 });
      await page.locator('#presets .preset[data-slot="2"]').click();
      await runFor(page, 200);
      await showsRadio(page);
      await play(page, 'radio playing');
      // The press returns at 3 s and asks the speaker: its answer counts at once.
      if (!ui2) await expect(page.locator('#boxSelect .offline')).toHaveCount(1);
      await runFor(page, 3_000);
      if (ui2) await expect(page.locator('#ui2Player')).not.toHaveClass(/is-offline/);
      else await expect(page.locator('#boxSelect .offline')).toHaveCount(0);
      await runFor(page, 2_000);
      await showsRadio(page);
      await expect(page.locator('#trackProgress')).toBeVisible();
    });

    test('a key pressed on it in vain leaves no name behind', async ({ app, mock }) => {
      const { page } = app;
      await gone(page, mock);
      await mock.set('PlaySlot', { ...GONE, delayMs: 3_000 });
      await page.locator('#presets .preset[data-slot="2"]').click();
      await runFor(page, 200);
      await showsRadio(page);
      await runFor(page, 4_000);
      await showsGone(page);
    });

    test('a key it took before it fell silent again goes out', async ({ app, mock }) => {
      const { page } = app;
      await gone(page, mock);
      await mock.set('PlaySlot', { value: null });
      await page.locator('#presets .preset[data-slot="2"]').click();
      await runFor(page, 200);
      await showsRadio(page);
      await runFor(page, 40_000);
      await showsGone(page);
    });

    test('an input without a name goes too', async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 9_000);
      await play(page, 'bluetooth');
      await runFor(page, 33_000);
      await expect(line(page)).toContainText('Bluetooth');
      await silent(mock);
      await listed(mock, [LR]);
      await look(page);
      await showsGone(page);
    });

    test('its own Spotify goes too, and the button does not offer to pause it', async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 9_000);
      await play(page, 'own spotify playing');
      await runFor(page, 33_000);
      await expect(line(page)).toContainText('Gaslighting');
      await expect(page.locator('#pauseBtn')).toContainText(en('controls.pause'));
      await shot(page, `own-spotify-before-${name}`);
      await silent(mock);
      await listed(mock, [LR]);
      await look(page);
      await showsGone(page);
      await expect(page.locator('#pauseBtn')).toContainText(en('controls.play'));
      await shot(page, `own-spotify-${name}`);
      await runFor(page, 40_000);
      await showsGone(page);
    });

    test('an older list after its answer does not blank it until the next poll', async ({ app, mock }) => {
      const { page } = app;
      await gone(page, mock);
      await play(page, 'radio playing');
      await runFor(page, POLL);
      await showsRadio(page);
      // The list still calls it offline: it is asked at once and stays.
      await look(page);
      await runFor(page, 500);
      await showsRadio(page);
      await runFor(page, 1_000);
      await expect(page.locator('#trackProgress')).toBeVisible();
    });

    test('back by the key it played before: the time starts from what it says', async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 9_000);
      await play(page, 'radio playing');
      await runFor(page, 33_000);
      expect(await seconds(page)).toBeGreaterThan(4_000);
      // Unplugged with a question about the position still on its way.
      await silent(mock);
      await mock.set('TrackPosition', { ...GONE, delayMs: 20_000 });
      await runFor(page, 6_000);
      expect(await page.evaluate(() => window.__strMock.openCalls.TrackPosition || 0)).toBeGreaterThan(0);
      await listed(mock, [LR]);
      await look(page);
      await showsGone(page);

      await mock.set('PlaySlot', { value: null });
      await page.locator('#presets .preset[data-slot="2"]').click();
      await runFor(page, 200);
      await play(page, 'radio playing');
      await mock.set('TrackPosition', { value: { ...NOW['radio playing'].TrackPosition, positionSec: 2 } });
      // The old time is on screen at no moment.
      const shown = [];
      for (let i = 0; i < 75; i++) {
        await runFor(page, 400);
        if (await page.locator('#trackProgress').isVisible()) shown.push(await seconds(page));
      }
      await showsRadio(page);
      expect(shown.length).toBeGreaterThan(0);
      expect(Math.max(...shown)).toBeLessThan(60);
    });

    test('another speaker chosen while the answer is out does not get its song', async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 9_000);
      await play(page, 'radio playing');
      await runFor(page, 33_000);
      await mock.set('Status', { byHost: {
        [LR.host]: { value: NOW['radio playing'].Status, delayMs: 6_000 },
        [BR.host]: { value: statusXml({ deviceID: BR.deviceID, source: 'STANDBY', playState: '', itemName: '', location: '' }) },
      } });
      const open = () => page.evaluate(() => window.__strMock.openCalls.Status || 0);
      // Asked every 5 s while it plays: one question is out now.
      await runFor(page, 5_500);
      await page.evaluate((h) => {
        const e = document.querySelector(`#ui2Speakers [data-host="${h}"], #boxSelect [data-host="${h}"]`);
        (e.matches('button, .box-btn') ? e : e.querySelector('button')).click();
      }, BR.host);
      await runFor(page, 500);
      await expect(line(page)).not.toContainText(STATION);
      expect(await open(), 'the answer is still on its way').toBeGreaterThan(0);
      for (let i = 0; i < 14; i++) {
        await runFor(page, 500);
        await expect(line(page)).not.toContainText(STATION);
      }
    });
  });
}

test.describe('the only speaker, classic', () => {
  test.use({ ui2: false, fakeClock: true, scenario: { boxes: ['livingRoom'] } });
  test('its tile does not say that it plays', async ({ app, mock }) => {
    const { page } = app;
    const only = async (offline) => {
      for (const n of ['RefreshKnownBoxes', 'DiscoverBoxes']) await mock.set(n, { value: [{ ...LR, offline, offlineSinceSec: offline ? 130 : 0 }] });
    };
    await only(false);
    await settle(page, 9_000);
    await play(page, 'radio playing');
    await runFor(page, 33_000);
    await expect(page.locator('#boxSelect .playing-now')).toHaveCount(1);
    await silent(mock);
    await only(true);
    await look(page);
    await expect(page.locator('#boxSelect .offline')).toHaveCount(1);
    await expect(page.locator('#boxSelect .playing-now')).toHaveCount(0);
  });
});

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

// In a group and as a stereo pair: the speaker you control leads, the other one
// plays along.
for (const ui2 of [true, false]) {
  for (const [what, scenario] of [['group', GROUPED], ['pair', PAIRED]]) {
    const name = `${what}-${ui2 ? 'ui2' : 'classic'}`;
    test.describe(`the speaker you control leads a ${name}`, () => {
      test.use({ ui2, fakeClock: true, scenario });

      test('the other one offline changes nothing, the main one takes the song along and brings it back', async ({ app, mock }) => {
        test.setTimeout(90_000);
        const { page } = app;
        await settle(page, 20_000);
        await play(page, 'radio playing');
        await runFor(page, 33_000);
        await listed(mock, [BR]);
        await runFor(page, LOOK);
        await showsRadio(page);
        await expect(page.locator('#trackProgress')).toBeVisible();
        await shot(page, `${name}-other`);

        await silent(mock);
        await listed(mock, [LR]);
        await runFor(page, LOOK);
        await showsGone(page);
        await shot(page, `${name}-main`);

        await play(page, 'radio playing');
        await listed(mock, []);
        await look(page);
        await showsRadio(page);
        await runFor(page, 2_000);
        await expect(page.locator('#trackProgress')).toBeVisible();
        await shot(page, `${name}-back`);
      });
    });
  }
}
