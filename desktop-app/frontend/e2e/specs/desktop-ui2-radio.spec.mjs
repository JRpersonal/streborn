// The UI 2.0 preview's Radio (#1286 phase 2, docs/UI-2.0.md): the keys of the
// speaker chosen in the sidebar, the search row with Favorites after Top list
// as in the current layout (#2255), station rows whose actions name the
// station and the speaker, the technical data in the
// station details, feedback only after the speaker confirmed, and errors in
// the row they belong to. The last block checks that the current layout did
// not change.
//
//   E2E_PORT=4182 npx playwright test specs/desktop-ui2-radio.spec.mjs

import AxeBuilder from '@axe-core/playwright';
import { test, expect } from '../fixtures.mjs';
import { onHost } from '../helpers/mockclient.mjs';
import { settle, runFor } from '../helpers/clock.mjs';
import { KILL_ANIM, WCAG_TAGS } from '../helpers/a11y.mjs';
import { en } from '../helpers/i18n.mjs';
import { openTopList } from '../helpers/ui2radio.mjs';
import { openKeyActions, openUi2KeysTab } from '../helpers/keyactions.mjs';
import { ROSTER, STATIONS } from '../../testkit/demo-data.mjs';

const LR = ROSTER.livingRoom;
const BR = ROSTER.bedroom;
const ROCK = STATIONS[0];
const JAZZ = STATIONS[3];

const rows = (page) => page.locator('#searchResults .ui2-st');
const row = (page, name) => rows(page).filter({ has: page.locator('.ui2-st-name', { hasText: name }) });
const favBtn = (page) => page.locator('#favModeBtn');

// waitForRowStatus advances the page clock a second at a time until the row says
// something final: playStation watches the stream for six seconds, and the
// agent's answers arrive between the steps.
async function waitForRowStatus(page, r, re) {
  await expect.poll(async () => {
    await runFor(page, 1000);
    return (await r.locator('.ui2-st-status').textContent()) || '';
  }, { timeout: 20_000 }).toMatch(re);
}

test.describe('UI 2.0 Radio', () => {
  test.use({ ui2: true });

  test.describe('keys', () => {
    test('1. heads the six keys "Keys" and names the speaker on every key', async ({ app }) => {
      const { page } = app;
      // The sidebar marks the speaker; the heading does not repeat it (#2272).
      await expect(page.locator('#ui2KeysTitle')).toHaveText('Keys');
      // Living Room keeps the second row of keys (#1110): Once | Twice sit in
      // the heading's line, and the grid is their tab panel.
      const rowTabs = page.locator('.ui2-keys-head #presetRowTabs');
      await expect(rowTabs).toBeVisible();
      await expect(rowTabs).toHaveAttribute('aria-label', `Keys on ${LR.friendlyName}`);
      await expect(page.locator('#presets')).toHaveAttribute('role', 'tabpanel');
      await expect(page.locator('#presets')).toHaveAttribute('aria-labelledby', 'presetRowTab1');
      const keys = page.locator('#presets .preset');
      await expect(keys).toHaveCount(6);
      await expect(keys.nth(2)).toHaveAttribute('role', 'group');
      await expect(keys.nth(2).locator('.preset-body')).toHaveAttribute('role', 'button');
      await expect(keys.nth(2).locator('.preset-body')).toHaveAttribute('aria-label', new RegExp(`^Key 3 on ${LR.friendlyName}: NPR News`));
      // The key's actions sit in one menu (#1587).
      await expect(keys.nth(2).locator(':is(.ren, .del, .share)')).toHaveCount(0);
      await expect(keys.nth(2).locator('.key-more')).toHaveAttribute('aria-label', `Actions for Key 3 on ${LR.friendlyName}`);
      // The sidebar chooses the speaker; the speaker cards are not shown twice.
      await expect(page.locator('#boxSelect')).toBeHidden();
      await expect(page.locator('#view-box h1.ui2-radio-title')).toHaveText('Radio');
    });

    test('2. follows the speaker chosen in the sidebar', async ({ app }) => {
      const { page } = app;
      await openTopList(page);
      await page.locator(`#ui2SpkLists .ui2-spk-pick[data-host="${BR.host}"]`).click();
      await expect(page.locator('#ui2KeysTitle')).toHaveText('Keys');
      // One row of keys: no tabs, and the heading names the grid.
      await expect(page.locator('#presetRowTabs')).toBeHidden();
      await expect(page.locator('#presets')).toHaveAttribute('role', 'group');
      await expect(page.locator('#presets')).toHaveAttribute('aria-labelledby', 'ui2KeysTitle');
      await expect(page.locator('#presets .preset-body').first()).toHaveAttribute('aria-label', new RegExp(`^Key 1 on ${BR.friendlyName}`));
      // The station rows name the new speaker in their actions too.
      await expect(row(page, ROCK.name).locator('[data-act="play"]')).toHaveAttribute('aria-label', `Play ${ROCK.name} on ${BR.friendlyName}`);
    });

    test('3. a key plays from the keyboard, on the speaker it names', async ({ app, mock }) => {
      const { page } = app;
      await mock.resetCalls();
      const key4 = page.locator('#presets .preset[data-slot="4"] .preset-body');
      await expect(key4).toHaveAttribute('role', 'button');
      await key4.focus();
      await expect(key4).toBeFocused();
      await key4.evaluate((el) => { el.dataset.probe = 'pressed'; });
      await page.keyboard.press('Enter');
      await mock.expectCalled('PlaySlot', { pred: (c) => onHost(LR.host)(c) && c.args[2] === 4, times: 1 });
      // The play rebuilds the grid (a new tile, not the one pressed); the
      // keyboard stays on key 4.
      await expect.poll(() => page.evaluate(() => {
        const a = document.activeElement;
        return a && a.matches('.preset-body') ? `${a.closest('.preset').dataset.slot}:${a.dataset.probe || 'rebuilt'}` : (a && a.tagName);
      })).toBe('4:rebuilt');
    });
  });

  test.describe('Discover', () => {
    test('4. starts with an empty list like the current layout; the top list names every action with station and speaker', async ({ app, mock }) => {
      const { page } = app;
      await expect(page.locator('#ui2RadioPanel')).toHaveAttribute('data-ui2-tab', 'discover');
      // Nothing is fetched on its own: a list at every start read as the last
      // search coming back after the app was closed (discussion #1587).
      await expect(page.locator('#topBtn')).toBeVisible();
      await expect(rows(page)).toHaveCount(0);
      expect(await mock.count('RadioSearchDetailed')).toBe(0);
      await openTopList(page);
      await expect(rows(page)).toHaveCount(STATIONS.length);
      const r = row(page, ROCK.name);
      await expect(r.locator('[data-act="play"]')).toHaveAttribute('aria-label', `Play ${ROCK.name} on ${LR.friendlyName}`);
      await expect(r.locator('[data-act="fav"]')).toHaveAttribute('aria-label', `Add ${ROCK.name} to favorites`);
      await expect(r.locator('[data-act="key"]')).toHaveAttribute('aria-label', `Save to key: ${ROCK.name} on ${LR.friendlyName}`);
      await expect(r.locator('[data-act="key"]')).toHaveAttribute('title', `Save to key: ${ROCK.name} on ${LR.friendlyName}`);
      await expect(r.locator('[data-act="key"]')).toHaveText('');
      if (process.env.SHOOT_DIR) await page.locator('#ui2RadioPanel').screenshot({ path: `${process.env.SHOOT_DIR}/ui2-radio-plus.png`, animations: 'disabled' });
      // The search field sits on its own row right over the filters, not up
      // by the title (#1587), and no tab row is left of it (#2255).
      await expect(page.locator('#searchQ')).toBeVisible();
      await expect(page.locator('.ui2-radio-bar #searchQ')).toHaveCount(1);
      await expect(page.locator('.topbar-head #searchQ')).toHaveCount(0);
      await expect(page.locator('.ui2-radio-bar [role="tablist"], .ui2-radio-tab')).toHaveCount(0);
    });

    test('4b. emptying the search field takes its results away at once, without Search', async ({ app, mock }) => {
      const { page } = app;
      const q = page.locator('#searchQ');
      await q.fill('rock');
      await q.press('Enter');
      await expect(rows(page)).toHaveCount(STATIONS.length);
      await mock.resetCalls();
      await q.fill('');
      await expect(rows(page)).toHaveCount(0);
      await expect(page.locator('#searchCount')).toBeHidden();
      expect(await mock.count('RadioSearchDetailed')).toBe(0);
    });

    test('5. keeps the technical data in the station details', async ({ app }) => {
      const { page } = app;
      await openTopList(page);
      const r = row(page, ROCK.name);
      const main = r.locator('.ui2-st-main');
      await expect(main).toBeVisible();
      for (const tech of [`${ROCK.bitrate} kbit/s`, ROCK.codec, ROCK.url]) await expect(main).not.toContainText(tech);
      const more = r.locator('[data-act="details"]');
      const panel = r.locator('.ui2-st-details');
      await expect(more).toHaveAttribute('aria-expanded', 'false');
      await expect(panel).toBeHidden();
      await more.click();
      await expect(more).toHaveAttribute('aria-expanded', 'true');
      await expect(panel).toBeVisible();
      await expect(panel).toContainText(`${ROCK.bitrate} kbit/s`);
      await expect(panel).toContainText(ROCK.codec);
      await expect(panel).toContainText(ROCK.url);
      await expect(panel).toContainText('Station was online at the last check');
      // A repaint (a filter change) keeps it open.
      await page.locator('#searchFilterBtn').click();
      await page.locator('#searchOnlyBose').uncheck();
      await expect(row(page, ROCK.name).locator('.ui2-st-details')).toBeVisible();
      await more.click();
      await expect(row(page, ROCK.name).locator('.ui2-st-details')).toBeHidden();
    });

    test('6. a station the directory could not reach says so in its row', async ({ app, mock }) => {
      const { page } = app;
      await mock.set('RadioSearchDetailed', { value: { relaxed: false, stations: [
        { name: 'Dead Air FM', url: 'http://example.com/dead', url_resolved: 'http://example.com/dead', stationuuid: 'dead', codec: 'MP3', bitrate: 128, lastcheckok: 0 },
      ] } });
      await openTopList(page);
      const r = row(page, 'Dead Air FM');
      await expect(r).toHaveClass(/is-broken/);
      await expect(r.locator('.ui2-st-broken')).toHaveText('Not reachable at the last directory check');
    });
  });

  test.describe('playing', () => {
    test.use({ fakeClock: true });

    test('7. "playing" only once the speaker reports it', async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 9_000);
      await openTopList(page);
      await mock.resetCalls();
      const r = row(page, JAZZ.name);
      // The live region stays the same element: a replaced one arrives
      // holding its words and is not read out.
      await r.locator('.ui2-st-status').evaluate((el) => { el.dataset.probe = 'live'; });
      await r.locator('[data-act="play"]').click();
      await expect(r.locator('.ui2-st-status')).toHaveText(`Starting on ${LR.friendlyName}...`);
      await mock.expectCalled('PlayURL', { pred: (c) => onHost(LR.host)(c) && c.args[2] === JAZZ.url, times: 1 });
      await waitForRowStatus(page, r, /^Playing on /);
      await expect(r.locator('.ui2-st-status')).toHaveText(`Playing on ${LR.friendlyName}`);
      await expect(r.locator('.ui2-st-status')).toHaveClass(/is-ok/);
      await expect(r.locator('.ui2-st-status')).toHaveAttribute('data-probe', 'live');
      await expect(r.locator('.ui2-st-status')).toHaveAttribute('role', 'status');
    });
  });

  test.describe('a station that does not play', () => {
    test.use({
      fakeClock: true,
      scenario: { routes: { '/api/stream-status': { body: { error: 'HTTP 403', url: ROCK.url, reason: 'blocked', status: 403 } } } },
    });

    test('8. reports in its own row, not in a toast', async ({ app }) => {
      const { page } = app;
      await settle(page, 9_000);
      await openTopList(page);
      const r = row(page, ROCK.name);
      await r.locator('[data-act="play"]').click();
      await waitForRowStatus(page, r, /^Did not play/);
      await expect(r.locator('.ui2-st-status')).toHaveClass(/is-error/);
      await expect(r.locator('.ui2-st-status')).toContainText(`Did not play on ${LR.friendlyName}. This stream is blocked`);
      await expect(page.locator('#toast')).not.toHaveClass(/show/);
      // The other rows are untouched.
      await expect(row(page, JAZZ.name).locator('.ui2-st-status')).toHaveText('');
    });
  });

  test.describe('Save to key', () => {
    test('9. the picker names the speaker and every key; done only after the speaker read back', async ({ app, mock }) => {
      const { page } = app;
      await openTopList(page);
      await mock.resetCalls();
      const r = row(page, JAZZ.name);
      await r.locator('[data-act="key"]').click();
      const modal = page.locator('#pickModal');
      await expect(modal).toBeVisible();
      await expect(page.locator('#pickTitle')).toHaveText(`Save ${JAZZ.name} to a key of ${LR.friendlyName}`);
      await expect(page.locator('#pickSub')).toHaveText(`Choose one of the six keys on ${LR.friendlyName}.`);
      const slot3 = page.locator('#pickGrid .pick-slot').nth(2);
      await expect(slot3).toHaveAttribute('aria-label', `Key 3 on ${LR.friendlyName}, now NPR News`);
      await slot3.click();
      await expect(modal).toBeHidden();
      await mock.expectCalled('SetPreset', { pred: (c) => onHost(LR.host)(c) && c.args[2] === 3 && c.args[3] === JAZZ.name, times: 1 });
      await expect(r.locator('.ui2-st-status')).toHaveText(`On key 3 of ${LR.friendlyName}. The speaker confirmed it.`);
      await expect(page.locator('#presets .preset[data-slot="3"] .name')).toHaveText(JAZZ.name);
    });

    test('18. the picker is a dialog for the keyboard and gives the focus back', async ({ app, mock }) => {
      const { page } = app;
      await openTopList(page);
      await mock.resetCalls();
      const r = row(page, JAZZ.name);
      const open = r.locator('[data-act="key"]');
      await open.focus();
      await page.keyboard.press('Enter');
      const dialog = page.locator('#pickModal .modal-content');
      await expect(dialog).toHaveAttribute('role', 'dialog');
      await expect(dialog).toHaveAttribute('aria-modal', 'true');
      await expect(page.getByRole('dialog', { name: `Save ${JAZZ.name} to a key of ${LR.friendlyName}` })).toBeVisible();
      const slots = page.locator('#pickGrid .pick-slot');
      await expect(slots.first()).toBeFocused();
      // Tab stays inside: six keys, Cancel and the chosen Once | Twice tab of
      // this two-row speaker (#1110), then back to key 1.
      for (let i = 0; i < 8; i++) await page.keyboard.press('Tab');
      await expect(slots.first()).toBeFocused();
      await page.keyboard.press('Shift+Tab');
      await expect(page.locator('#pickRowTab1')).toBeFocused();
      await page.keyboard.press('Shift+Tab');
      await expect(page.locator('#pickCancel')).toBeFocused();
      await page.keyboard.press('Escape');
      await expect(page.locator('#pickModal')).toBeHidden();
      await expect(open).toBeFocused();

      // A key chosen by keyboard keeps the focus while it saves, and the
      // keyboard is back on the row's button afterwards.
      await page.keyboard.press('Enter');
      await expect(slots.first()).toBeFocused();
      await page.keyboard.press('Tab');
      await page.keyboard.press('Tab');
      await expect(slots.nth(2)).toBeFocused();
      await page.keyboard.press('Enter');
      await expect(page.locator('#pickModal')).toBeHidden();
      await mock.expectCalled('SetPreset', { pred: (c) => onHost(LR.host)(c) && c.args[2] === 3, times: 1 });
      await expect(r.locator('.ui2-st-status')).toHaveText(`On key 3 of ${LR.friendlyName}. The speaker confirmed it.`);
      await expect(row(page, JAZZ.name).locator('[data-act="key"]')).toBeFocused();
    });

    test.describe('when the speaker does not keep it', () => {
      // SetPreset answers ok but stores nothing: the read back shows the old key.
      test.use({ scenario: { bindings: { SetPreset: { value: null } } } });

      test('10. says the speaker did not confirm, in the row', async ({ app }) => {
        const { page } = app;
        await openTopList(page);
        const r = row(page, JAZZ.name);
        await r.locator('[data-act="key"]').click();
        await page.locator('#pickGrid .pick-slot').nth(2).click();
        await expect(r.locator('.ui2-st-status')).toHaveText(`${LR.friendlyName} did not confirm key 3. Check the key and try again.`);
        await expect(r.locator('.ui2-st-status')).toHaveClass(/is-warn/);
      });
    });

    test.describe('when the speaker refuses', () => {
      test.use({ scenario: { bindings: { SetPreset: { error: 'speaker busy' } } } });

      test('11. shows the refusal in the row, not in a window-wide dialog', async ({ app }) => {
        const { page } = app;
        await openTopList(page);
        const r = row(page, JAZZ.name);
        await r.locator('[data-act="key"]').click();
        await page.locator('#pickGrid .pick-slot').nth(4).click();
        await expect(r.locator('.ui2-st-status')).toContainText(`Key 5 of ${LR.friendlyName} was not changed: `);
        await expect(r.locator('.ui2-st-status')).toHaveClass(/is-error/);
        await expect(page.locator('#errorModal')).toBeHidden();
      });
    });
  });

  test.describe('Favorites', () => {
    test('12. a list of the starred stations next to Top list; the star and the key stay two actions', async ({ app }) => {
      const { page } = app;
      // There before the first star: its empty list says how to keep one.
      await expect(favBtn(page)).toBeVisible();
      await expect(favBtn(page)).toHaveAttribute('aria-pressed', 'false');
      await openTopList(page);
      const star = row(page, ROCK.name).locator('[data-act="fav"]');
      await star.click();
      await expect(star).toHaveAttribute('aria-pressed', 'true');
      await expect(star).toHaveAttribute('aria-label', `Remove ${ROCK.name} from favorites`);

      await favBtn(page).click();
      await expect(favBtn(page)).toHaveAttribute('aria-pressed', 'true');
      await expect(page.locator('#topBtn')).toHaveAttribute('aria-pressed', 'false');
      await expect(page.locator('#ui2RadioPanel')).toHaveAttribute('data-ui2-tab', 'favorites');
      await expect(rows(page)).toHaveCount(1);
      await expect(row(page, ROCK.name).locator('[data-act="key"]')).toBeVisible();
      // Favorites keeps the search row, so Top list and the field stay one
      // click away; the directory filters do not apply and are hidden.
      await expect(page.locator('#searchQ')).toBeVisible();
      await expect(page.locator('#topBtn')).toBeVisible();
      await expect(page.locator('#searchCountry')).toBeHidden();

      // Unstarring on Favorites takes the row away and keeps the keyboard on Favorites.
      await row(page, ROCK.name).locator('[data-act="fav"]').click();
      await expect(rows(page)).toHaveCount(0);
      await expect(page.locator('#searchResults')).toContainText('No favorites yet');
      await expect(favBtn(page)).toBeFocused();

      await page.locator('#topBtn').click();
      await expect(rows(page)).toHaveCount(STATIONS.length);
      await expect(favBtn(page)).toHaveAttribute('aria-pressed', 'false');
      await expect(page.locator('#ui2RadioPanel')).toHaveAttribute('data-ui2-tab', 'discover');
    });

    test('19. the Discover filters, hidden on Favorites, do not hide a favorite', async ({ app }) => {
      const { page } = app;
      const bbc = STATIONS.find((s) => s.bitrate < 192);
      await openTopList(page);
      await row(page, bbc.name).locator('[data-act="fav"]').click();
      await page.locator('#searchFilterBtn').click();
      await page.locator('#searchBitrate').selectOption('192');
      await expect(row(page, bbc.name)).toHaveCount(0);
      await favBtn(page).click();
      await expect(page.locator('#searchBitrate')).toBeHidden();
      await expect(rows(page)).toHaveCount(1);
      await expect(row(page, bbc.name)).toBeVisible();
      await expect(page.locator('#searchResults')).not.toContainText('No favorites yet');
      // Back on the top list the filter still applies.
      await page.locator('#topBtn').click();
      await expect(row(page, bbc.name)).toHaveCount(0);
    });

    test('13. the search row reads as in the current layout: field, filters, Search, Top list, Favorites; the keyboard goes the same way', async ({ app }) => {
      const { page } = app;
      // The filter button sits right of the field (#1587).
      const ids = ['searchQ', 'searchFilterBtn', 'searchBtn', 'topBtn', 'favModeBtn'];
      // Left to right on screen, in this order.
      const xs = [];
      for (const id of ids) xs.push((await page.locator(`#${id}`).boundingBox()).x);
      expect([...xs].sort((a, b) => a - b)).toEqual(xs);
      // Favorites sits right of the field, no longer before it (#2255).
      expect(xs[4]).toBeGreaterThan(xs[0]);
      // Tab walks them in the same order.
      await page.locator('#searchQ').focus();
      for (const id of ids.slice(1)) {
        await page.keyboard.press('Tab');
        await expect(page.locator(`#${id}`)).toBeFocused();
      }
      // The focused Favorites button shows its ring, and Enter opens the list.
      const ring = await favBtn(page).evaluate((el) => getComputedStyle(el).outlineStyle);
      expect(ring).not.toBe('none');
      await page.keyboard.press('Enter');
      await expect(favBtn(page)).toHaveAttribute('aria-pressed', 'true');
      await expect(page.locator('#ui2RadioPanel')).toHaveAttribute('data-ui2-tab', 'favorites');
    });

    test('22. a list opened over a search empties the search field (#2255)', async ({ app }) => {
      const { page } = app;
      const q = page.locator('#searchQ');
      await q.fill('rock');
      await q.press('Enter');
      await expect(rows(page)).toHaveCount(STATIONS.length);
      await page.locator('#topBtn').click();
      await expect(page.locator('#topBtn')).toHaveAttribute('aria-pressed', 'true');
      await expect(q).toHaveValue('');
      await expect(q).not.toHaveClass(/has-query/);

      await q.fill('rock');
      await q.press('Enter');
      await expect(page.locator('#topBtn')).toHaveAttribute('aria-pressed', 'false');
      await favBtn(page).click();
      await expect(favBtn(page)).toHaveAttribute('aria-pressed', 'true');
      await expect(q).toHaveValue('');
      // Back to searching: the field stays empty until something is typed.
      await page.locator('#topBtn').click();
      await expect(q).toHaveValue('');
    });
  });

  test.describe('nothing disappears', () => {
    test('14. filters, the speaker search, the player and transfer stay reachable', async ({ app }) => {
      const { page } = app;
      // The filters and genres sit in their panel, one click away. The SiriusXM
      // fold shows only once its server is set up in Music services
      // (desktop-siriusxm-server.spec.mjs).
      await page.locator('#searchFilterBtn').click();
      await expect(page.locator('#streamSourceDetails')).toBeHidden();
      for (const sel of ['#searchCountry', '#searchOnlyBose', '#genreChips', '#addStationBox', '#ui2Player #pauseBtn']) {
        await expect(page.locator(sel), sel).toBeVisible();
      }
      // Searching for speakers is the sidebar's, under the speaker list
      // (desktop-ui2-sidebar-tools.spec.mjs); the old arrow by the title is
      // gone from the preview.
      await expect(page.locator('#refreshBtn')).toBeHidden();
      await expect(page.locator('#ui2Sidebar #ui2SpkRescan')).toBeVisible();
      await expect(page.locator('#ui2SpkRescan')).toHaveAttribute('aria-label', /.+/);
      // Radio's keys' head line ends with the "More key actions" menu, which
      // holds Transfer and Print stickers; Speakers > Keys and alarms has
      // both as buttons (discussions #2272, #2350).
      await expect(page.locator('#view-box .ui2-keys-head #keyActionsBtn')).toBeVisible();
      await openKeyActions(page);
      await expect(page.locator('#view-box .ui2-keys-head #ui2KeysTransferItem')).toBeVisible();
      await expect(page.locator('#view-box .ui2-keys-head #stickerPrintBtn')).toBeVisible();
      await page.keyboard.press('Escape');
      await openUi2KeysTab(page);
      for (const sel of ['#presetTransferBtn', '#kaeStickerBtn']) await expect(page.locator(sel), sel).toBeVisible();
    });
  });

  for (const theme of ['dark', 'light', 'contrast']) {
    test.describe(`axe, ${theme}`, () => {
      test.use({ theme });

      test(`15. the keys, the search row and the rows (details open) have no WCAG findings (${theme})`, async ({ app }) => {
        const { page } = app;
        await openTopList(page);
        await expect(rows(page)).toHaveCount(STATIONS.length);
        await row(page, ROCK.name).locator('[data-act="details"]').click();
        await row(page, JAZZ.name).locator('[data-act="fav"]').click();
        await page.addStyleTag({ content: KILL_ANIM });
        const results = await new AxeBuilder({ page }).withTags(WCAG_TAGS)
          .include('.ui2-keys-head').include('#presets').include('.ui2-radio-bar').include('.ui2-st-list')
          .analyze();
        const found = results.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`);
        expect(found).toEqual([]);
      });
    });
  }

  test.describe('enlarged text in the smallest window', () => {
    test.use({ scale: '3', viewport: { width: 1000, height: 600 } });

    test('16. rows and keys fit without a horizontal scroll, targets stay 40px', async ({ app }) => {
      const { page } = app;
      await openTopList(page);
      await expect(rows(page)).toHaveCount(STATIONS.length);
      const main = page.locator('#ui2Main');
      const overflow = await main.evaluate((m) => m.scrollWidth - m.clientWidth);
      expect(overflow).toBeLessThanOrEqual(1);
      const r = row(page, ROCK.name);
      await r.scrollIntoViewIfNeeded();
      for (const act of ['play', 'fav', 'key', 'details']) {
        const box = await r.locator(`[data-act="${act}"]`).boundingBox();
        expect(box.height, act).toBeGreaterThanOrEqual(40);
        expect(box.width, act).toBeGreaterThanOrEqual(40);
      }
      const rowBox = await r.boundingBox();
      const mainBox = await main.boundingBox();
      expect(rowBox.x + rowBox.width).toBeLessThanOrEqual(mainBox.x + mainBox.width + 1);
    });
  });

  test.describe('compact head', () => {
    test('20. the filters sit in a closed panel under the search row, opened from the button by the field', async ({ app }) => {
      const { page } = app;
      const btn = page.locator('#searchFilterBtn');
      const panel = page.locator('#searchFilterPanel');
      await expect(btn).toHaveAttribute('aria-expanded', 'false');
      await expect(panel).toBeHidden();
      await expect(page.locator('#searchCountry')).toBeHidden();
      await expect(page.locator('#genreChips')).toBeHidden();
      // The panel is the bar's, right under the row (desktop-radio-filter-panel.spec.mjs
      // checks the count, Reset and the keyboard).
      await expect(page.locator('.ui2-radio-bar > #searchFilterPanel')).toHaveCount(1);
      await btn.click();
      await expect(panel).toBeVisible();
      const rowBox = await page.locator('.ui2-radio-bar .search-input-row').boundingBox();
      const panelBox = await panel.boundingBox();
      expect(panelBox.y).toBeGreaterThanOrEqual(rowBox.y + rowBox.height);
      // Each select sits under its own words, without the classic colon.
      const name = page.locator('.ui2-filter-field', { has: page.locator('#searchCountry') }).locator('.ui2-filter-name');
      await expect(name).toHaveText(en('search.countryLabel'));
      const nameBox = await name.boundingBox();
      const selBox = await page.locator('#searchCountry').boundingBox();
      expect(Math.abs(nameBox.x - selBox.x)).toBeLessThanOrEqual(1);
      expect(nameBox.y).toBeLessThan(selBox.y);
    });

    test('21. the hold hint is not on the page, and the first station row shows without scrolling', async ({ app }) => {
      const { page } = app;
      await openTopList(page);
      await expect(rows(page)).toHaveCount(STATIONS.length);
      // Onboarding moved to Help and info (discussion #2272): no line over the
      // keys and none on a tile. A screen reader still gets it as the keys'
      // description (desktop-key-actions-menu.spec.mjs).
      await expect(page.locator('#ui2KeysHint')).toContainText(en('ui2.radio.keysEditHint'));
      await expect(page.locator('#ui2KeysHint')).toHaveClass(/visually-hidden/);
      expect((await page.locator('#ui2KeysHint').boundingBox()).width).toBeLessThanOrEqual(1);
      await expect(page.locator('#presets .preset-hint:visible')).toHaveCount(0);
      const main = await page.locator('#ui2Main').boundingBox();
      const first = await rows(page).first().locator('.ui2-st-main').boundingBox();
      expect(first.y + first.height).toBeLessThanOrEqual(main.y + main.height);
    });
  });
});

test.describe('current layout', () => {
  test('17. Radio looks and works as before with the preview off', async ({ app }) => {
    const { page } = app;
    await expect(page.locator('html')).not.toHaveClass(/ui2/);
    await expect(page.locator('#boxSelect')).toBeVisible();
    await expect(page.locator('.ui2-keys-head, .ui2-radio-bar, .ui2-radio-title')).toHaveCount(0);
    // The filters sit behind the button by the field here too (#1587).
    await expect(page.locator('#searchCountry')).toBeHidden();
    await page.locator('#searchFilterBtn').click();
    await expect(page.locator('#searchCountry')).toBeVisible();
    await expect(page.locator('#presets .preset').first()).not.toHaveAttribute('role', /.*/);
    await expect(page.locator('#presets .preset-body').first()).not.toHaveAttribute('tabindex', /.*/);
    await page.locator('#topBtn').click();
    await expect(page.locator('#searchResults .result-row')).toHaveCount(STATIONS.length);
    await expect(page.locator('#searchResults .ui2-st')).toHaveCount(0);
    await expect(page.locator('#searchResults .result-row').first()).toContainText(`${ROCK.bitrate} kbit/s`);
  });

  test('17a. Top list opened over a search empties the search field (#2255)', async ({ app }) => {
    const { page } = app;
    const q = page.locator('#searchQ');
    await q.fill('rock');
    await page.locator('#searchBtn').click();
    await expect(page.locator('#searchResults .result-row')).toHaveCount(STATIONS.length);
    await page.locator('#topBtn').click();
    await expect(page.locator('#topBtn')).toHaveAttribute('aria-pressed', 'true');
    await expect(q).toHaveValue('');
  });

  test('17b. emptying the search field takes its results away at once, without Search', async ({ app, mock }) => {
    const { page } = app;
    const q = page.locator('#searchQ');
    await q.fill('rock');
    await page.locator('#searchBtn').click();
    await expect(page.locator('#searchResults .result-row')).toHaveCount(STATIONS.length);
    await mock.resetCalls();
    await q.fill('');
    await expect(page.locator('#searchResults .result-row')).toHaveCount(0);
    await expect(page.locator('#searchCount')).toBeHidden();
    expect(await mock.count('RadioSearchDetailed')).toBe(0);
  });
});
