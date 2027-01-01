// The search across every media server in the UI 2.0 preview, its failure and
// its empty answer (#1286 phase 5, docs/UI-2.0.md): a search that did not run
// is told apart from servers that stayed silent, with Try again for the same
// words and field; no hits says what to try next and leads back to the field.
// The last block checks that the current layout did not change.
//
//   E2E_PORT=4182 npx playwright test specs/desktop-ui2-library-search.spec.mjs

import { test, expect } from '../fixtures.mjs';
import { en } from '../helpers/i18n.mjs';
import { MEDIA_SERVERS } from '../../testkit/demo-data.mjs';

const NAS = MEDIA_SERVERS[0].friendlyName;
const lib = (page) => page.locator('#ui2MainInner > #view-library');
const heading = (page) => lib(page).locator('#lib2LevelTitle');

async function openLibrary(page) {
  await page.locator('#ui2Tabs .ui2-nav-item[data-view="library"]').click();
  await expect(heading(page)).toHaveText(NAS);
}

async function search(page, q, field) {
  await lib(page).locator('#libWholeField').selectOption(field);
  const input = lib(page).locator('#libWholeQ');
  await input.fill(q);
  await input.press('Enter');
}

test.describe('UI 2.0 Library search', () => {
  test.use({ ui2: true });

  test.describe('a search that does not run', () => {
    test.use({ scenario: { bindings: { SearchLibrary: { error: 'library search: context deadline exceeded' } } } });

    test('1. says so, apart from silent servers, and Try again repeats the same words and field', async ({ app, mock }) => {
      const { page } = app;
      await openLibrary(page);
      await search(page, 'blue', 'album');
      const err = lib(page).locator('.lib2-state');
      await expect(err).toHaveClass(/lib2-state--error/);
      await expect(err).toHaveAttribute('role', 'alert');
      await expect(err.locator('.lib2-state-title')).toHaveText(en('ui2.feedback.searchFailedTitle'));
      await expect(err.locator('.lib2-state-body')).toHaveText(en('ui2.feedback.searchFailedBody'));
      await expect(err.locator('.lib2-state-detail')).toContainText('deadline exceeded');
      // Not the note for servers that did not answer.
      await expect(lib(page)).not.toContainText(en('library.wholeSearchOffline', { name: NAS }));

      await mock.set('SearchLibrary', {});
      await mock.resetCalls();
      await lib(page).locator('#lib2SearchRetry').click();
      await mock.expectCalled('SearchLibrary', { pred: (c) => c.args[0] === 'blue' && c.args[1] === 'album', times: 1 });
      await expect(lib(page).locator('.lib2-track')).toHaveCount(2);
      await expect(lib(page).locator('.lib2-state')).toHaveCount(0);
    });
  });

  test.describe('no hits', () => {
    test.use({ scenario: { bindings: { SearchLibrary: { value: { items: [], unanswered: [], partial: false } } } } });

    test('2. suggests another field and leads back to the search field', async ({ app }) => {
      const { page } = app;
      await openLibrary(page);
      await search(page, 'zzz', 'artist');
      const empty = lib(page).locator('.lib2-state');
      await expect(empty).toHaveAttribute('role', 'status');
      await expect(empty.locator('.lib2-state-title')).toHaveText(en('library.wholeSearchNoHits', { names: NAS }));
      await expect(empty.locator('.lib2-state-body')).toHaveText(en('ui2.feedback.tryAnotherField', { field: en('library.fieldAll') }));
      const again = lib(page).locator('#lib2SearchFocus');
      await expect(again).toHaveText(en('ui2.library.searchAgain'));
      await again.click();
      await expect(lib(page).locator('#libWholeQ')).toBeFocused();
      await expect(lib(page).locator('#libWholeQ')).toHaveValue('zzz');
    });

    test('3. searched in every field already: no field hint', async ({ app }) => {
      const { page } = app;
      await openLibrary(page);
      await search(page, 'zzz', 'any');
      const empty = lib(page).locator('.lib2-state');
      await expect(empty.locator('.lib2-state-title')).toHaveText(en('library.wholeSearchNoHits', { names: NAS }));
      await expect(empty.locator('.lib2-state-body')).toHaveCount(0);
      await expect(lib(page).locator('#lib2SearchFocus')).toBeVisible();
    });
  });
});

test.describe('no hits, and only part of the library searched', () => {
  test.use({ ui2: true, scenario: { bindings: { SearchLibrary: { value: { items: [], unanswered: [], incomplete: [NAS], partial: true } } } } });

  test('8. says that nothing was found, in the phone page\'s words (#2967)', async ({ app }) => {
    const { page } = app;
    await openLibrary(page);
    await search(page, 'xz', 'any');
    await expect(lib(page).locator('.lib2-note[role="status"]')).toHaveText(en('library.wholeSearchNonePartial'));
    await expect(lib(page).locator('.lib2-search-coverage')).toHaveText(en('library.wholeSearchAsked', { names: NAS }));
    await expect(lib(page)).not.toContainText(en('library.wholeSearchIncomplete', { name: NAS }));
  });
});

// Discussion #2967: with one server open, its search also listed hits from
// another one.
const OTHER = { udn: 'uuid:demo-soundbar', friendlyName: 'Soundbar', manufacturer: 'Demo', modelName: 'Soundbar', iconURL: '', address: '192.0.2.61' };
const TWO = { bindings: { ListMediaServers: { value: [MEDIA_SERVERS[0], OTHER] } } };
const hit = (server) => ({ id: `h-${server}`, title: 'Blue Hour', artist: 'Ada Demo Trio', album: 'Evening Sessions', durationSec: 200, mimeType: 'audio/flac', albumArtURL: '', streamURL: `http://192.0.2.60/${encodeURIComponent(server)}.flac`, server });
const both = { value: { items: [hit(NAS), hit(OTHER.friendlyName)], unanswered: [], partial: false } };

test.describe('two servers', () => {
  test.use({ ui2: true, scenario: TWO });

  test('5. the open server limits the search, and the others are one button away', async ({ app, mock }) => {
    const { page } = app;
    await page.locator('#ui2Tabs .ui2-nav-item[data-view="library"]').click();
    const scope = lib(page).locator('.lib2-search-scope');
    await expect(scope).toHaveText(en('library.searchesAll'));
    await lib(page).locator('.lib2-server', { hasText: NAS }).click();
    await expect(heading(page)).toHaveText(NAS);
    await expect(scope).toHaveText(en('library.searchesOnly', { name: NAS }));
    await expect(lib(page).locator('#libWholeQ')).toHaveAccessibleName(`${en('library.searchIn')}: ${NAS}`);
    await lib(page).locator('.lib2-folder', { hasText: 'Music' }).click();
    await expect(heading(page)).toHaveText('Music');

    await search(page, 'blue', 'any');
    await mock.expectCalled('SearchLibrary', { pred: (c) => c.args[2] === MEDIA_SERVERS[0].udn, times: 1 });
    await expect(lib(page).locator('.lib2-search-coverage')).toHaveText(en('library.wholeSearchAsked', { names: NAS }));
    await expect(lib(page).locator('.lib2-track').first()).toBeVisible();
    await expect(lib(page).locator('.lib2-level')).not.toContainText(OTHER.friendlyName);

    await mock.set('SearchLibrary', both);
    await mock.resetCalls();
    await lib(page).locator('#libWholeAll').click();
    await mock.expectCalled('SearchLibrary', { pred: (c) => c.args[0] === 'blue' && c.args[2] === '', times: 1 });
    await expect(lib(page).locator('.lib2-track')).toHaveCount(2);
    await expect(scope).toHaveText(en('library.searchesAll'));
    await expect(lib(page).locator('#libWholeAll')).toHaveCount(0);
    // Another field keeps asking all of them.
    await mock.resetCalls();
    await lib(page).locator('#libWholeField').selectOption('artist');
    await mock.expectCalled('SearchLibrary', { pred: (c) => c.args[1] === 'artist' && c.args[2] === '', times: 1 });
    // Back leads to the folder the search started from, without a new browse.
    await mock.resetCalls();
    await lib(page).locator('.lib2-back').click();
    await expect(heading(page)).toHaveText('Music');
    await expect(scope).toHaveText(en('library.searchesOnly', { name: NAS }));
    expect(await mock.count('BrowseLibrary')).toBe(0);
  });

  test('6. from the list of servers the search asks all of them', async ({ app, mock }) => {
    const { page } = app;
    await mock.set('SearchLibrary', both);
    await page.locator('#ui2Tabs .ui2-nav-item[data-view="library"]').click();
    await expect(lib(page).locator('.lib2-server')).toHaveCount(2);
    await search(page, 'blue', 'any');
    await mock.expectCalled('SearchLibrary', { pred: (c) => c.args[2] === '', times: 1 });
    await expect(lib(page).locator('.lib2-track')).toHaveCount(2);
  });
});

test.describe('two servers, current layout', () => {
  test.use({ scenario: TWO });

  test('7. the server in the picker limits the search, and picking another puts its hits away', async ({ app, mock }) => {
    const { page } = app;
    const view = page.locator('#view-library');
    await page.locator('.tab-btn[data-view="library"]').first().click();
    await expect(view.locator('.library-search-scope')).toHaveText(en('library.searchesAll'));
    await view.locator('#libServerSelect').selectOption(MEDIA_SERVERS[0].udn);
    await expect(view.locator('.library-search-scope')).toHaveText(en('library.searchesOnly', { name: NAS }));
    await view.locator('#libWholeQ').fill('blue');
    await view.locator('#libWholeQ').press('Enter');
    await mock.expectCalled('SearchLibrary', { pred: (c) => c.args[2] === MEDIA_SERVERS[0].udn, times: 1 });
    await expect(view.locator('.lib-ws-play')).toHaveCount(2);
    await mock.set('SearchLibrary', both);
    await view.locator('#libWholeAll').click();
    await expect(view.locator('.library-search-scope')).toHaveText(en('library.searchesAll'));
    await mock.expectCalled('SearchLibrary', { pred: (c) => c.args[2] === '', times: 1 });
    await view.locator('#libServerSelect').selectOption(OTHER.udn);
    await expect(view.locator('.lib-ws-play')).toHaveCount(0);
    await expect(view.locator('.library-search-scope')).toHaveText(en('library.searchesOnly', { name: OTHER.friendlyName }));
  });

  test('9. a refresh without the searched server puts its results away', async ({ app, mock }) => {
    const { page } = app;
    const view = page.locator('#view-library');
    await page.locator('.tab-btn[data-view="library"]').first().click();
    await view.locator('#libServerSelect').selectOption(MEDIA_SERVERS[0].udn);
    await mock.set('SearchLibrary', { value: { items: [], unanswered: [], partial: false } });
    await view.locator('#libWholeQ').fill('xz');
    await view.locator('#libWholeQ').press('Enter');
    await expect(view.locator('.library-empty-folder')).toHaveText(en('library.wholeSearchNoHits', { names: NAS }));
    await mock.set('ListMediaServers', { value: [OTHER, { ...OTHER, udn: 'uuid:demo-third', friendlyName: 'Third' }] });
    await view.locator('#libRefreshBtn').click();
    await expect(view.locator('.library-pick-server')).toBeVisible();
    await expect(view.locator('#libWholeClose')).toHaveCount(0);
    await expect(view).not.toContainText(en('library.wholeSearchNoHits', { names: '' }));
  });
});

test.describe('current layout', () => {
  test.use({ scenario: { bindings: { SearchLibrary: { error: 'library search: context deadline exceeded' } } } });

  test('4. a failed search keeps its note for the servers', async ({ app }) => {
    const { page } = app;
    await page.locator('.tab-btn[data-view="library"]').first().click();
    const q = page.locator('#view-library #libWholeQ');
    await expect(q).toBeVisible();
    await q.fill('blue');
    await q.press('Enter');
    // The note names the server with its model: "Media server unavailable: <name> (<model>). ...".
    await expect(page.locator('#view-library')).toContainText(NAS);
    for (const part of en('library.wholeSearchOffline', { name: '\u0000' }).split('\u0000')) {
      await expect(page.locator('#view-library')).toContainText(part.trim());
    }
    await expect(page.locator('#view-library .lib2-state')).toHaveCount(0);
    await expect(page.locator('#lib2SearchRetry')).toHaveCount(0);
  });
});
