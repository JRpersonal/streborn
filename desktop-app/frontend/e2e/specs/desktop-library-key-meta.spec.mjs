// desktop-library-key-meta: a single music library track on a key names its
// artist and album on the now-playing line, as the phone page does (#1839).
//
//   E2E_PORT=4186 npx playwright test specs/desktop-library-key-meta.spec.mjs

import { test, expect } from '../fixtures.mjs';
import { PRESETS } from '../../testkit/demo-data.mjs';

const TRACK = 'http://192.0.2.28:50002/m/NDLNA/15.mp3';
const KEY = {
  slot: 5, name: 'One Alpha', stream_url: TRACK, type: 'radio', source: 'Backupserver',
  duration_sec: 12, artist: 'Test Artist', album: 'Test Album',
};

// The agent's /api/status and /api/queue while the key plays, as a Portable on
// v1.6.1 answered them (2026-11-13, addresses replaced).
const STATUS = '<?xml version="1.0" encoding="UTF-8" ?><nowPlaying deviceID="A1B2C3D4E5F6" source="UPNP" sourceAccount="UPnPUserName">'
  + `<ContentItem source="UPNP" location="${TRACK}" sourceAccount="UPnPUserName" isPresetable="false"><itemName>One Alpha</itemName></ContentItem>`
  + '<track>One Alpha</track><artist></artist><album></album><stationName>One Alpha</stationName><art artImageStatus="SHOW_DEFAULT_IMAGE" />'
  + '<time total="12">3</time><playStatus>PLAY_STATE</playStatus><skipPreviousEnabled /><streamType>TRACK_ONDEMAND</streamType></nowPlaying>';
const QUEUE = {
  active: false, pos: -1, shuffle: false, repeat: 'off', items: [], preset_rev: 1,
  file: { url: TRACK, title: 'One Alpha', artist: 'Test Artist', album: 'Test Album' },
};

test.use({
  scenario: {
    presets: { 'demobox.local': [...PRESETS.slice(0, 4), KEY] },
    bindings: { Status: { value: STATUS }, GetQueue: { value: QUEUE } },
  },
});

test('a key started on the speaker shows artist and album on the line', async ({ app }) => {
  await expect(app.page.locator('#statusBar')).toContainText('Test Artist', { timeout: 15_000 });
});

test.describe('started from the app', () => {
  test.use({
    scenario: {
      presets: { 'demobox.local': [...PRESETS.slice(0, 4), KEY] },
      bindings: { GetQueue: { value: {} } },
    },
  });

  test('a click on the key shows artist and album on the line', async ({ app, mock }) => {
    const { page } = app;
    await page.locator('#presets .preset').nth(4).locator('.name').click();
    await mock.set('Status', { value: STATUS });
    await mock.set('GetQueue', { value: QUEUE });
    await expect(page.locator('#statusBar')).toContainText('One Alpha', { timeout: 15_000 });
    await expect(page.locator('#statusBar')).toContainText('Test Artist', { timeout: 20_000 });
  });
});
