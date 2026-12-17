// The playing key keeps its height and its picture's place (discussion
// #2513). In the smallest window a Spotify key that played grew a
// "320 kbit/s" line as soon as the stream's rate was measured: the key, and
// with it both rows of keys, got taller in the middle of the stream, and the
// playing key's picture sat lower than its neighbours', since the picture was
// centred against the name, the bitrate and "now playing".
//
// Now a key shows the rate saved on it, never the live measurement (that one
// is the player bar's), and every key's picture stands at the same place in
// its row however many lines of words stand beside it.
//
//   E2E_PORT=4231 npx playwright test specs/desktop-ui2-key-height.spec.mjs --project=desktop
//   E2E_SHOTS=<dir> also saves the keys before and after the rate arrives.

import { test, expect } from '../fixtures.mjs';
import { settle, runFor } from '../helpers/clock.mjs';
import { KILL_ANIM } from '../helpers/a11y.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';

const LR = ROSTER.livingRoom;
const SHORT = { width: 1000, height: 536 };
const SHOTS = process.env.E2E_SHOTS || '';

const sp = (slot, name) => ({ slot, name, type: 'spotify', stream_url: '', uri: `spotify:playlist:demo${slot}`, account: '' });
// The reporter's keys: Spotify playlists, a library album from a media
// server, and a radio station with a stored rate. Key 3's name takes two
// lines in the smallest window.
const KEYS = [
  sp(1, 'Eclectic mix2'),
  { slot: 2, name: 'Manhattan Project', type: 'queue', stream_url: '', source: 'MinimServer[Eileen]' },
  sp(3, 'Top Christian & Gospel Favourites'),
  sp(4, 'Ideas Only Spread Because People Like Them'),
  { slot: 5, name: 'Jazz24', stream_url: 'http://demobox.local:8888/stream/5', type: 'radio', bitrate: 320 },
  sp(6, 'Liked Songs (Grace playlist copy)'),
];

// geometry is every key of the first row of six: where it is, how tall, and
// where its picture stands in it.
async function geometry(page) {
  return page.evaluate(() => [...document.querySelectorAll('#presets .preset')].slice(0, 6).map((el) => {
    const r = el.getBoundingClientRect();
    const logo = el.querySelector('.preset-logo');
    const l = logo ? logo.getBoundingClientRect() : null;
    return {
      slot: el.dataset.slot,
      top: Math.round(r.top),
      height: Math.round(r.height),
      logoTop: l ? Math.round(l.top - r.top) : null,
    };
  }));
}

// playSlot3 makes the speaker play key 3 the way STR's Spotify reports it: a
// per-slot stream from the agent. playState is what the speaker says it does
// with it (starting, playing, paused, stopped).
async function playSlot3(page, playState = 'PLAY_STATE') {
  await page.evaluate(([h, ps]) => {
    window.__strMock.state.playing[h] = ps;
    window.__strMock.state.item[h] = { source: 'UPNP', location: `http://${h}:8888/spotify/stream-3.ogg`, name: 'Top Christian & Gospel Favourites', art: '' };
  }, [LR.host, playState]);
}

test.describe('the playing key in the smallest window, UI 2.0', () => {
  test.use({
    ui2: true,
    fakeClock: true,
    viewport: SHORT,
    scenario: { presets: { livingRoom: KEYS }, bindings: { SpotifyBitrate: { value: 0 } } },
  });

  test('keeps its height and its picture in place when the stream rate arrives', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 9_000);
    await page.addStyleTag({ content: KILL_ANIM });
    await playSlot3(page);
    // The app reads the speaker every 5 s while it plays on Radio, so the key
    // lights at the next read, up to one full interval later: where that read
    // falls depends on how long the boot took. Step the page clock until it
    // has (a fixed 4 s missed it whenever the last read fell just before the
    // change, which a slower boot in CI made the rule).
    const key3 = page.locator('#presets .preset[data-slot="3"]');
    await expect.poll(async () => {
      await runFor(page, 1_000);
      return key3.evaluate((el) => el.classList.contains('playing'));
    }, { timeout: 20_000, intervals: [0] }).toBe(true);
    const before = await geometry(page);
    if (SHOTS) await page.screenshot({ path: `${SHOTS}/key-height-before-rate.png` });

    // The agent has measured the stream now.
    await mock.set('SpotifyBitrate', { value: 320 });
    await runFor(page, 40_000);
    await expect(page.locator('#ui2Player .now-bitrate')).toHaveText('320 kbit/s');
    if (SHOTS) await page.screenshot({ path: `${SHOTS}/key-height-after-rate.png` });

    // The rate is the player bar's, not the key's: the key looks as before
    // and names no rate, not even on hover.
    await expect(key3.locator('.name')).not.toHaveAttribute('title', /kbit\/s/);
    expect(await geometry(page)).toEqual(before);
    // A rate saved on a key is named on its hover title, not printed on it
    // (discussion #1587).
    const key5 = page.locator('#presets .preset[data-slot="5"]');
    await expect(key5.locator('.name')).toHaveAttribute('title', /\n320 kbit\/s(\n|$)/);
    expect(await key5.locator('.preset-text').evaluate((el) => {
      const c = el.cloneNode(true);
      c.querySelectorAll('.preset-details').forEach((n) => n.remove());
      return c.textContent;
    })).not.toContain('kbit/s');

    // Every picture of a row stands at the same place, the playing key's too.
    for (const row of [before.slice(0, 3), before.slice(3, 6)]) {
      expect(new Set(row.map((k) => k.logoTop)).size, JSON.stringify(row)).toBe(1);
    }
  });

  // Discussion #2513, the screen recording: a click on a Spotify key with a
  // two-line name grew the key by a "stream starting ..." line, a moment
  // between two states took the line away again, and "now playing" brought it
  // back. The key, and both rows with it, jumped each time. Every station key
  // now holds the room of that line, so the key keeps its height from rest
  // through starting, playing and paused to stopped.
  test('keeps its height while its stream starts, plays, pauses and stops', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await page.addStyleTag({ content: KILL_ANIM });
    const key3 = page.locator('#presets .preset[data-slot="3"]');
    const rest = await geometry(page);
    if (SHOTS) await page.screenshot({ path: `${SHOTS}/key-height-rest.png` });

    const steps = [
      ['BUFFERING_STATE', 'stream starting ...'],
      ['PLAY_STATE', 'now playing'],
      ['PAUSE_STATE', 'paused'],
    ];
    for (const [ps, words] of steps) {
      await playSlot3(page, ps);
      // The app reads the speaker every few seconds: step the clock until the
      // key says what the speaker does.
      await expect.poll(async () => {
        await runFor(page, 1_000);
        const line = key3.locator('.preset-state:not(.state-idle)');
        return (await line.count()) ? line.textContent() : '';
      }, { timeout: 20_000, intervals: [0] }).toBe(words);
      if (SHOTS) await page.screenshot({ path: `${SHOTS}/key-height-${ps.toLowerCase()}.png` });
      expect(await geometry(page), ps).toEqual(rest);
    }

    // Stopped: the line is empty again and the key as tall as at rest.
    await playSlot3(page, 'STOP_STATE');
    await expect.poll(async () => {
      await runFor(page, 1_000);
      return key3.locator('.preset-state:not(.state-idle)').count();
    }, { timeout: 20_000, intervals: [0] }).toBe(0);
    expect(await geometry(page)).toEqual(rest);
    // The empty line is there for its room only: unseen and not read out.
    await expect(key3.locator('.preset-state.state-idle')).toBeHidden();
    await expect(key3.locator('.preset-state.state-idle')).toHaveAttribute('aria-hidden', 'true');
  });
});
