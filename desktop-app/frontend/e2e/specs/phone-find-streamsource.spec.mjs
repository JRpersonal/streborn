// phone-find-streamsource: the phone page's stream source (docs/STREAM-SOURCE.md).
// A SiriusXM server in the home network, like the fold in the desktop app's
// radio search. On the phone page the server address is set in a collapsed
// fold on the More tab (Save and check, Remove), under the desktop app's key
// (str.streamSourceBaseURL). The Find tab shows the SiriusXM fold only once an
// address is saved; it lists the server's stations and starts one on the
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

async function booted(page) {
  await expect(page.locator('#presets .preset.has-art')).toHaveCount(6);
}

async function openFind(page) {
  await booted(page);
  await page.locator('#tabBrowse').click();
  await expect(page.locator('#panelBrowse')).toBeVisible();
}

async function openMore(page) {
  await booted(page);
  await page.locator('#tabMore').click();
  await expect(page.locator('#panelMore')).toBeVisible();
}

async function openSetup(page) {
  await page.locator('#streamSourceSetupSummary').click();
  await expect(page.locator('#streamSourceSetupDetails')).toHaveAttribute('open', /.*/);
}

test.describe('phone, no stream server saved', () => {
  test('Find has no SiriusXM fold; More has the address field in a collapsed fold', async ({ phone }) => {
    const { page, handler } = phone;
    await openFind(page);
    await expect(page.locator('#streamSourceCard')).toBeHidden();
    const sourceCalls = () => handler.calls.filter((c) => c.url.includes('/api/streamsource/')).length;

    await page.locator('#tabMore').click();
    await expect(page.locator('#panelMore')).toBeVisible();
    const T = await page.evaluate(() => ({
      title: window.T.sxmTitle, label: window.T.sxmLabel, save: window.T.sxmSave, remove: window.T.sxmRemove,
    }));
    const fold = page.locator('#streamSourceSetupDetails');
    await expect(fold).toBeVisible();
    await expect(fold).not.toHaveAttribute('open', /.*/);
    await expect(page.locator('#streamSourceSetupSummary')).toHaveText(T.title);
    // The field stays closed inside the fold until the fold opens; nothing is
    // read from a server before that.
    await expect(page.locator('#streamSourceURL')).toBeHidden();
    expect(sourceCalls()).toBe(0);

    await openSetup(page);
    await expect(page.locator('#lblStreamSourceURL')).toHaveText(T.label);
    await expect(page.locator('#streamSourceURL')).toBeVisible();
    await expect(page.locator('#streamSourceURL')).toHaveValue('');
    await expect(page.locator('#streamSourceSave')).toHaveText(T.save);
    await expect(page.locator('#streamSourceForget')).toBeHidden();
    expect(sourceCalls()).toBe(0);
  });

  test('refuses a wrong address before it asks the speaker', async ({ phone }) => {
    const { page, handler } = phone;
    await openMore(page);
    await openSetup(page);
    const T = await page.evaluate(() => ({ bad: window.T.sxmBad }));
    await page.locator('#streamSourceURL').fill('example.com');
    await page.locator('#streamSourceSave').click();
    await expect(page.locator('#streamSourceMsg')).toHaveText(T.bad);
    await expect(page.locator('#streamSourceMsg')).toHaveClass(/\bbad\b/);
    expect(await page.evaluate((k) => localStorage.getItem(k), KEY)).toBeNull();
    expect(handler.calls.filter((c) => c.url.includes('/api/streamsource/')).length).toBe(0);
    await expect(page.locator('#streamSourceCard')).toHaveAttribute('hidden', '');
  });
});

test.describe('phone, a stream server that does not answer', () => {
  test.use({ phoneOverrides: { '/api/streamsource/stations': { status: 502, body: { error: 'stream-source-failed' } } } });

  test('is not saved, like the desktop app Save and check, and Find stays without the fold', async ({ phone }) => {
    const { page } = phone;
    await openMore(page);
    await openSetup(page);
    const T = await page.evaluate(() => ({ failed: window.T.sxmFailed }));
    await page.locator('#streamSourceURL').fill(BASE);
    await page.locator('#streamSourceSave').click();
    const msg = page.locator('#streamSourceMsg');
    await expect(msg).toHaveText(T.failed.replace('{url}', BASE));
    await expect(msg).toHaveClass(/\bbad\b/);
    expect(await page.evaluate((k) => localStorage.getItem(k), KEY)).toBeNull();
    await expect(page.locator('#streamSourceForget')).toBeHidden();
    await expect(page.locator('#streamSourceCard')).toHaveAttribute('hidden', '');
  });
});

test.describe('phone, a stream server that answers', () => {
  test.use({ phoneOverrides: { '/api/streamsource/stations': { body: { stations: STATIONS } } } });

  test('is saved on More, shows the fold on Find, lists its stations and starts one on the speaker', async ({ phone }) => {
    const { page } = phone;
    await openMore(page);
    await openSetup(page);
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

    const T = await page.evaluate(() => ({ title: window.T.sxmTitle }));
    await page.locator('#streamSourceURL').fill(BASE);
    await page.locator('#streamSourceSave').click();

    // Saved and checked without leaving More.
    expect(await page.evaluate((k) => localStorage.getItem(k), KEY)).toBe(BASE);
    await expect(page.locator('#streamSourceForget')).toBeVisible();
    await expect(page.locator('#streamSourceMsg')).toHaveText('');

    // The Find tab now has the SiriusXM fold, collapsed and without the
    // address field. Opening it lists the stations read on save.
    await page.locator('#tabBrowse').click();
    await expect(page.locator('#panelBrowse')).toBeVisible();
    await expect(page.locator('#streamSourceCard')).toBeVisible();
    const fold = page.locator('#streamSourceDetails');
    await expect(fold).not.toHaveAttribute('open', /.*/);
    await expect(page.locator('#streamSourceSummary')).toHaveText(T.title);
    await expect(page.locator('#streamSourceDetails input')).toHaveCount(0);
    await page.locator('#streamSourceSummary').click();
    await expect(fold).toHaveAttribute('open', /.*/);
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

    // Remove in More forgets the server and its list, and hides the fold on
    // Find at once.
    await page.locator('#tabMore').click();
    await expect(page.locator('#panelMore')).toBeVisible();
    await expect(page.locator('#streamSourceSetupDetails')).toHaveAttribute('open', /.*/);
    await page.locator('#streamSourceForget').click();
    expect(await page.evaluate((k) => localStorage.getItem(k), KEY)).toBeNull();
    await expect(page.locator('#streamSourceURL')).toHaveValue('');
    await expect(page.locator('#streamSourceForget')).toBeHidden();
    await expect(page.locator('#streamSourceCard')).toHaveAttribute('hidden', '');
    await page.locator('#tabBrowse').click();
    await expect(page.locator('#streamSourceCard')).toBeHidden();
    await expect(page.locator('#streamSourceList .station')).toHaveCount(0);
  });
});

test.describe('phone, a saved address and a fold after a failed read', () => {
  test.use({
    phoneOverrides: { '/api/streamsource/stations': { status: 502, body: { error: 'stream-source-failed' } } },
  });

  test('shows the fold on Find without reading, fills the More field and offers Retry when opened', async ({ phone }) => {
    const { page, handler } = phone;
    // The address was saved by an earlier visit on this phone.
    await page.addInitScript((u) => { try { localStorage.setItem('str.streamSourceBaseURL', u); } catch (e) { /* none */ } }, BASE);
    await page.reload();
    await openFind(page);
    const sourceCalls = () => handler.calls.filter((c) => c.url.includes('/api/streamsource/')).length;
    await expect(page.locator('#streamSourceCard')).toBeVisible();
    const fold = page.locator('#streamSourceDetails');
    await expect(fold).not.toHaveAttribute('open', /.*/);
    expect(sourceCalls()).toBe(0);

    // More has the saved address in its collapsed setup fold.
    await page.locator('#tabMore').click();
    await expect(page.locator('#streamSourceSetupDetails')).not.toHaveAttribute('open', /.*/);
    await openSetup(page);
    await expect(page.locator('#streamSourceURL')).toHaveValue(BASE);
    await expect(page.locator('#streamSourceForget')).toBeVisible();

    // Opening the Find fold reads the list; a failed read is said and can be
    // retried.
    await page.locator('#tabBrowse').click();
    await page.locator('#streamSourceSummary').click();
    const T = await page.evaluate(() => ({ failed: window.T.sxmFailed, retry: window.T.sxmRetry }));
    await expect(page.locator('#streamSourceList .msg.bad')).toHaveText(T.failed.replace('{url}', BASE));
    await expect(page.locator('#streamSourceList button')).toHaveText(T.retry);
  });
});
