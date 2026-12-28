// phone-find-streamsource: the Find tab's stream source fold (docs/STREAM-SOURCE.md).
// A SiriusXM server in the home network, like the fold in the desktop app's
// radio search. On the phone page the fold carries the server address itself
// (Save and check, Remove), keeps it under the desktop app's key
// (str.streamSourceBaseURL), lists the server's stations and starts one on the
// speaker through /api/play. The speaker reads the list and resolves a json
// station's playback address (/api/streamsource/stations and .../playback), so
// the same page works on a SoundTouch agent and on a Pi speaker.
//
//   E2E_PORT=4198 npx playwright test specs/phone-find-streamsource.spec.mjs

import { test, expect } from '../fixtures.mjs';

const BASE = 'http://192.0.2.10:8765';
const KEY = 'str.streamSourceBaseURL';
const STATIONS = [
  { id: 'octane', name: 'Octane', stream_type: 'audio' },
  { id: 'show', name: 'Live Show', stream_type: 'json' },
];

async function openFind(page) {
  await expect(page.locator('#presets .preset.has-art')).toHaveCount(6);
  await page.locator('#tabBrowse').click();
  await expect(page.locator('#panelBrowse')).toBeVisible();
}

test.describe('phone, the stream source fold', () => {
  test('is a collapsed fold with the server address inside it', async ({ phone }) => {
    const { page, handler } = phone;
    await openFind(page);
    const T = await page.evaluate(() => ({
      title: window.T.sxmTitle, label: window.T.sxmLabel, save: window.T.sxmSave, remove: window.T.sxmRemove,
    }));
    const fold = page.locator('#streamSourceDetails');
    await expect(fold).toBeVisible();
    await expect(fold).not.toHaveAttribute('open', /.*/);
    await expect(page.locator('#streamSourceSummary')).toHaveText(T.title);
    // The address field stays closed inside the fold until the fold opens;
    // nothing is read from a server before that.
    await expect(page.locator('#streamSourceURL')).toBeHidden();
    const sourceCalls = () => handler.calls.filter((c) => c.url.includes('/api/streamsource/')).length;
    expect(sourceCalls()).toBe(0);

    await page.locator('#streamSourceSummary').click();
    await expect(fold).toHaveAttribute('open', /.*/);
    await expect(page.locator('#lblStreamSourceURL')).toHaveText(T.label);
    await expect(page.locator('#streamSourceURL')).toBeVisible();
    await expect(page.locator('#streamSourceURL')).toHaveValue('');
    await expect(page.locator('#streamSourceSave')).toHaveText(T.save);
    await expect(page.locator('#streamSourceForget')).toBeHidden();
    expect(sourceCalls()).toBe(0);
  });

  test('refuses a wrong address before it asks the speaker', async ({ phone }) => {
    const { page, handler } = phone;
    await openFind(page);
    await page.locator('#streamSourceSummary').click();
    const T = await page.evaluate(() => ({ bad: window.T.sxmBad }));
    await page.locator('#streamSourceURL').fill('example.com');
    await page.locator('#streamSourceSave').click();
    await expect(page.locator('#streamSourceMsg')).toHaveText(T.bad);
    await expect(page.locator('#streamSourceMsg')).toHaveClass(/\bbad\b/);
    expect(await page.evaluate((k) => localStorage.getItem(k), KEY)).toBeNull();
    expect(handler.calls.filter((c) => c.url.includes('/api/streamsource/')).length).toBe(0);
  });
});

test.describe('phone, a stream server that does not answer', () => {
  test.use({ phoneOverrides: { '/api/streamsource/stations': { status: 502, body: { error: 'stream-source-failed' } } } });

  test('is not saved, like the desktop app Save and check', async ({ phone }) => {
    const { page } = phone;
    await openFind(page);
    await page.locator('#streamSourceSummary').click();
    const T = await page.evaluate(() => ({ failed: window.T.sxmFailed }));
    await page.locator('#streamSourceURL').fill(BASE);
    await page.locator('#streamSourceSave').click();
    const msg = page.locator('#streamSourceMsg');
    await expect(msg).toHaveText(T.failed.replace('{url}', BASE));
    await expect(msg).toHaveClass(/\bbad\b/);
    expect(await page.evaluate((k) => localStorage.getItem(k), KEY)).toBeNull();
    await expect(page.locator('#streamSourceForget')).toBeHidden();
    await expect(page.locator('#streamSourceList .station')).toHaveCount(0);
  });
});

test.describe('phone, a stream server that answers', () => {
  test.use({ phoneOverrides: { '/api/streamsource/stations': { body: { stations: STATIONS } } } });

  test('is saved, lists its stations and starts one on the speaker', async ({ phone }) => {
    const { page } = phone;
    await openFind(page);
    const playbackCalls = [];
    const plays = [];
    await page.route('**/api/streamsource/playback*', async (route) => {
      const u = new URL(route.request().url());
      playbackCalls.push(u);
      const body = u.searchParams.get('id') === 'show'
        ? { streamURL: 'https://radio.example/live', title: 'Live Show' }
        : { streamURL: `${BASE}/api/stations/octane/stream`, title: 'Octane' };
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(body) });
    });
    await page.route('**/api/play', async (route) => {
      plays.push(route.request().postDataJSON());
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ status: 'playing' }) });
    });

    await page.locator('#streamSourceSummary').click();
    await page.locator('#streamSourceURL').fill(BASE);
    await page.locator('#streamSourceSave').click();

    // Saved and listed without reopening the fold or reloading the page.
    expect(await page.evaluate((k) => localStorage.getItem(k), KEY)).toBe(BASE);
    await expect(page.locator('#streamSourceForget')).toBeVisible();
    await expect(page.locator('#streamSourceMsg')).toHaveText('');
    const rows = page.locator('#streamSourceList .station');
    await expect(rows).toHaveCount(2);
    await expect(rows.nth(0).locator('.sname')).toHaveText('Octane');
    await expect(rows.nth(1).locator('.sname')).toHaveText('Live Show');
    await expect(rows.nth(0).locator('button')).toHaveAttribute('aria-label', 'Play: Octane');

    // A direct-audio station: the speaker resolves its stream endpoint without
    // a type guess, and the page hands that URL to the ordinary /api/play.
    await rows.nth(0).locator('button').click();
    await expect(page.locator('#panelPlay')).toBeVisible();
    expect(playbackCalls.length).toBe(1);
    expect(playbackCalls[0].searchParams.get('url')).toBe(BASE);
    expect(playbackCalls[0].searchParams.get('id')).toBe('octane');
    expect(playbackCalls[0].searchParams.get('type')).toBe('audio');
    expect(plays).toEqual([{ url: `${BASE}/api/stations/octane/stream`, title: 'Octane' }]);

    // A json station: the metadata answer names the audio URL and title.
    await page.locator('#tabBrowse').click();
    await expect(rows).toHaveCount(2);
    await rows.nth(1).locator('button').click();
    await expect(page.locator('#panelPlay')).toBeVisible();
    expect(playbackCalls.length).toBe(2);
    expect(playbackCalls[1].searchParams.get('id')).toBe('show');
    expect(playbackCalls[1].searchParams.get('type')).toBe('json');
    expect(plays[1]).toEqual({ url: 'https://radio.example/live', title: 'Live Show' });

    // Remove forgets the server and its list.
    await page.locator('#tabBrowse').click();
    await page.locator('#streamSourceForget').click();
    expect(await page.evaluate((k) => localStorage.getItem(k), KEY)).toBeNull();
    await expect(page.locator('#streamSourceURL')).toHaveValue('');
    await expect(page.locator('#streamSourceForget')).toBeHidden();
    await expect(page.locator('#streamSourceList .station')).toHaveCount(0);
  });
});

test.describe('phone, an opened fold after a failed read', () => {
  test.use({
    phoneOverrides: { '/api/streamsource/stations': { status: 502, body: { error: 'stream-source-failed' } } },
  });

  test('fills the field with the saved address and offers Retry', async ({ phone }) => {
    const { page } = phone;
    // The address was saved by an earlier visit on this phone.
    await page.addInitScript((u) => { try { localStorage.setItem('str.streamSourceBaseURL', u); } catch (e) { /* none */ } }, BASE);
    await page.reload();
    await openFind(page);
    await page.locator('#streamSourceSummary').click();
    await expect(page.locator('#streamSourceURL')).toHaveValue(BASE);
    await expect(page.locator('#streamSourceForget')).toBeVisible();
    const T = await page.evaluate(() => ({ failed: window.T.sxmFailed, retry: window.T.sxmRetry }));
    await expect(page.locator('#streamSourceList .msg.bad')).toHaveText(T.failed.replace('{url}', BASE));
    await expect(page.locator('#streamSourceList button')).toHaveText(T.retry);
  });
});
