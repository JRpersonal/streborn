// The UI 2.0 Speakers area (#1287, docs/UI-2.0.md): one tab for Speaker
// settings, Multi-room and Set up speaker; its places (one speaker with six
// tabs, Groups, Add speaker, and the list of every speaker); how a sidebar
// row relates to one speaker's page; and the classic layout, which must not
// change at all.
//
// Since 2026-12-06 the area opens on the settings of the speaker you control
// (Jens: after choosing a speaker in the sidebar, the list was in the way of
// its settings). Its places are a row of tabs, the one Music services has
// (tabrow.js): Speaker settings, Groups, Add speaker, each with a short
// status line; the list of every speaker opens from "All speakers" and keeps
// the settings tab selected.
//
// One speaker's Display tab (Jens, 2026-12-06: the display settings had hidden
// under Sound) is there only on a speaker with a display: the SoundTouch 20
// and the Portable have it, the SoundTouch 10 has none, so its tab row stays
// at five and its clock note stays on Sound.
//
// The network is the phase 3 fixture (testkit/demo-data.mjs SPEAKERS3, ten
// speakers, one in every state), so the parts built on this skeleton can
// extend these checks with the states their rows and cards show.
//
//   E2E_PORT=4182 npx playwright test specs/desktop-ui2-speakers-nav.spec.mjs
//   E2E_SHOTS=<dir> also saves the tab row light, dark and high contrast, and
//   the Display tab light and dark.

import { test, expect } from '../fixtures.mjs';
import { en } from '../helpers/i18n.mjs';
import { ROSTER, SPEAKERS3 } from '../../testkit/demo-data.mjs';
import { mergeScenario, speakersScenario } from '../../testkit/scenario.mjs';

const SHOTS = process.env.E2E_SHOTS || '';

const LR = ROSTER.livingRoom;
const BR = ROSTER.bedroom;
const KITCHEN = ROSTER.kitchen;
const HOSTS = SPEAKERS3.boxes.map((k) => ROSTER[k].host);
// The list draws a stereo pair as one card, led by its master (the left half
// here), as the sidebar does: one row fewer than speakers.
const ROW_HOSTS = HOSTS.filter((h) => h !== ROSTER.terraceRight.host);
// The tabs of the Bedroom, a SoundTouch 10: no display, so no Display tab.
const TABS = ['Overview', 'Sound', 'Network', 'Keys and alarms', 'Maintenance'];
// The tabs of a speaker with a display (the Living Room, a SoundTouch 20).
const TABS_DISPLAY = ['Overview', 'Sound', 'Display', 'Network', 'Keys and alarms', 'Maintenance'];
const GARDEN = ROSTER.garden;

const nav = (page, view) => page.locator(`#ui2Tabs .ui2-nav-item[data-view="${view}"]`);
const sub = (page, route) => page.locator(`#ui2SpkSubnav .spa-sub[data-route="${route}"]`);
const subState = (page, route) => page.locator(`#ui2SpkSubState-${route}`);
const allBtn = (page) => page.locator('#ui2SpkAll');
const ROUTES = ['speaker', 'groups', 'add'];
const listRow = (page, host) => page.locator(`#view-speakers .spl-open[data-host="${host}"]`);
const pick = (page, host) => page.locator(`#ui2SpkLists .ui2-spk-pick[data-host="${host}"]`);
const tab = (page, name) => page.locator('#ui2SpkTabs [role="tab"]', { hasText: name });

// shownViews lists the views on screen in the main pane: exactly one, always.
const shownViews = (page) => page.locator('#ui2MainInner > [id^="view-"]').evaluateAll((els) => els
  .filter((e) => !e.classList.contains('hidden')).map((e) => e.id));

// expectSelected: the one tab selected, the only one in the Tab order.
async function expectSelected(page, route) {
  for (const r of ROUTES) {
    await expect(sub(page, r)).toHaveAttribute('aria-selected', String(r === route));
    await expect(sub(page, r)).toHaveAttribute('tabindex', r === route ? '0' : '-1');
  }
}

async function openList(page) {
  await nav(page, 'speakers').click();
  await expect(page.locator('#ui2MainInner > #view-settings')).toBeVisible();
  await allBtn(page).click();
  await expect(page.locator('#ui2MainInner > #view-speakers')).toBeVisible();
  await expect(page.locator('#view-speakers .spl-open')).toHaveCount(ROW_HOSTS.length);
}

async function openSpeaker(page, host, name) {
  await openList(page);
  await listRow(page, host).click();
  await expect(page.locator('#ui2MainInner > #view-settings')).toBeVisible();
  await expect(page.locator('#ui2SpkPageName')).toHaveText(name);
}

test.describe('UI 2.0 Speakers area', () => {
  test.use({ ui2: true, scenario: speakersScenario() });

  test('1. Speakers opens the settings of the speaker you control, as the first of three tabs', async ({ app }) => {
    const { page } = app;
    await expect(page.locator('#ui2SpkArea')).toBeHidden();
    await nav(page, 'speakers').click();
    await expect(nav(page, 'speakers')).toHaveAttribute('aria-current', 'page');
    await expect(nav(page, 'speakers')).toHaveAttribute('data-views', 'speakers settings multiroom setup');
    for (const v of ['settings', 'multiroom', 'setup']) await expect(nav(page, v)).toHaveCount(0);
    await expect(page.locator('#ui2SpkArea')).toBeVisible();
    await expect(page.locator('#ui2SpkAreaTitle')).toHaveText('Speakers');
    // The speaker chosen in the sidebar, straight away: no list in between.
    expect(await shownViews(page)).toEqual(['view-settings']);
    await expect(page.locator('#ui2SpkPage')).toBeVisible();
    await expect(page.locator('#ui2SpkPageName')).toHaveText(LR.friendlyName);
    await expect(pick(page, LR.host)).toHaveAttribute('aria-current', 'true');
    // The row of places is a tablist named by the title: Speaker settings,
    // Groups, Add speaker, each its name over a status line.
    const row = page.getByRole('tablist', { name: 'Speakers' });
    await expect(row).toBeVisible();
    await expect(row.locator('.spa-sub-name')).toHaveText([en('ui2.speakers.settings'), en('ui2.speakers.groups'), en('ui2.speakers.add')]);
    await expectSelected(page, 'speaker');
    // Under the settings, whose they are.
    await expect(subState(page, 'speaker')).toHaveText(LR.friendlyName);
    await expect(page.getByRole('tab', { name: `${en('ui2.speakers.settings')} ${LR.friendlyName}` })).toHaveAttribute('aria-selected', 'true');
    // Under Groups, the count its badge used to show.
    await expect(subState(page, 'groups')).toHaveText(/^(Active|Saved): \d+$/);
    await expect(subState(page, 'add')).toHaveText('');
    // The selected tab controls the view on screen, which is its panel.
    await expect(sub(page, 'speaker')).toHaveAttribute('aria-controls', 'view-settings');
    await expect(page.locator('#view-settings')).toHaveAttribute('role', 'tabpanel');
    await expect(page.locator('#view-settings')).toHaveAttribute('aria-labelledby', 'ui2SpkSub-speaker');
    // The tab underlined in the accent colour.
    const accent = await page.evaluate(() => getComputedStyle(document.documentElement).getPropertyValue('--u-accent').trim());
    const line = await sub(page, 'speaker').evaluate((e) => getComputedStyle(e).borderBottomColor);
    const want = await page.evaluate((c) => { const d = document.createElement('div'); d.style.color = c; document.body.appendChild(d); const v = getComputedStyle(d).color; d.remove(); return v; }, accent);
    expect(line).toBe(want);
    expect(await sub(page, 'groups').evaluate((e) => getComputedStyle(e).borderBottomColor)).not.toBe(want);
    // The sidebar speaker list is phase 1's, unchanged: still there, still
    // choosing the speaker you control.
    await expect(page.locator('#ui2SpkLists .ui2-spk-row').first()).toBeVisible();
  });

  test('2. All speakers opens the list under the settings tab; Groups and Add speaker their views', async ({ app }) => {
    const { page } = app;
    await nav(page, 'speakers').click();
    // The speaker due an update is counted on the way to the list, where
    // "Update all speakers" is (also in the head, beside it).
    await expect(page.locator('#ui2SpkAllBadge')).toHaveText('1');
    await expect(page.locator('#ui2SpkAllBadge')).toHaveAttribute('aria-label', en('ui2.nav.updatesCount', { n: 1 }));
    await allBtn(page).click();
    expect(await shownViews(page)).toEqual(['view-speakers']);
    await expect(allBtn(page)).toHaveAttribute('aria-current', 'page');
    await expect(page.locator('#ui2SpkPage')).toBeHidden();
    // Every speaker of the fixture (in the app's own order), the current one marked.
    expect((await page.locator('#view-speakers .spl-open').evaluateAll((els) => els.map((e) => e.dataset.host))).sort())
      .toEqual([...ROW_HOSTS].sort());
    await expect(listRow(page, LR.host)).toHaveAttribute('aria-current', 'true');
    await expect(page.locator('#view-speakers .spl-open[aria-current]')).toHaveCount(1);
    // The list is where another speaker's settings are chosen: the settings
    // tab stays selected and controls the list.
    await expectSelected(page, 'speaker');
    await expect(sub(page, 'speaker')).toHaveAttribute('aria-controls', 'view-speakers');
    await sub(page, 'groups').click();
    await expect(page.locator('#ui2MainInner > #view-multiroom')).toBeVisible();
    expect(await shownViews(page)).toEqual(['view-multiroom']);
    await expectSelected(page, 'groups');
    await expect(allBtn(page)).not.toHaveAttribute('aria-current', /.*/);
    await expect(nav(page, 'speakers')).toHaveAttribute('aria-current', 'page');
    await expect(page.locator('#view-multiroom')).toHaveAttribute('data-ui2-route', 'groups');
    await sub(page, 'add').click();
    await expect(page.locator('#ui2MainInner > #view-setup')).toBeVisible();
    expect(await shownViews(page)).toEqual(['view-setup']);
    await expectSelected(page, 'add');
    // Add speaker is the setup wizard (phase 4); its first step lists the speakers.
    await expect(page.locator('#view-setup #ui2SetupWizard #w2FindList input.w2-radio').first()).toBeVisible();
    await sub(page, 'speaker').click();
    await expect(page.locator('#ui2MainInner > #view-settings')).toBeVisible();
    await expect(page.locator('#ui2SpkPageName')).toHaveText(LR.friendlyName);
    // Outside the area its head goes away.
    await nav(page, 'box').click();
    await expect(page.locator('#ui2SpkArea')).toBeHidden();
    await expect(nav(page, 'speakers')).not.toHaveAttribute('aria-current', 'page');
  });

  test('3. a row of the list opens that speaker with five named tabs, and it becomes the one you control', async ({ app }) => {
    const { page } = app;
    await openSpeaker(page, BR.host, BR.friendlyName);
    expect(await shownViews(page)).toEqual(['view-settings']);
    await expect(page.locator('#ui2SpkPage')).toBeVisible();
    await expect(page.locator('#ui2SpkPageMeta')).toHaveText(`${BR.model} · ${BR.host}`);
    await expectSelected(page, 'speaker');
    await expect(subState(page, 'speaker')).toHaveText(BR.friendlyName);
    await expect(nav(page, 'speakers')).toHaveAttribute('aria-current', 'page');
    const tablist = page.getByRole('tablist', { name: `Settings for ${BR.friendlyName}` });
    await expect(tablist).toBeVisible();
    await expect(tablist.getByRole('tab')).toHaveText(TABS);
    await expect(page.getByRole('tab', { name: 'Overview' })).toHaveAttribute('aria-selected', 'true');
    for (const name of TABS.slice(1)) await expect(page.getByRole('tab', { name })).toHaveAttribute('aria-selected', 'false');
    await expect(page.getByRole('tabpanel', { name: 'Overview' })).toBeVisible();
    // The panels sit in the view they belong to, #view-settings (speaker.js).
    await expect(page.locator('#ui2SpkPanels [role="tabpanel"]:visible')).toHaveCount(1);
    // Lock-step with the classic Settings view and the sidebar.
    await expect(page.locator('#settingsBoxSelect')).toHaveValue(BR.deviceID);
    await expect(page.locator('#boxNameCombo #boxNameInput')).toHaveValue(BR.friendlyName);
    await expect(pick(page, BR.host)).toHaveAttribute('aria-current', 'true');
    // Speakers opens this speaker from now on, the one you control.
    await nav(page, 'box').click();
    await nav(page, 'speakers').click();
    await expect(page.locator('#ui2SpkPageName')).toHaveText(BR.friendlyName);
    // A sidebar pick moves the settings tab's line along.
    await pick(page, LR.host).click();
    await expect(page.locator('#ui2SpkPageName')).toHaveText(LR.friendlyName);
    await expect(subState(page, 'speaker')).toHaveText(LR.friendlyName);
  });

  test('3b. the row of places works with the keyboard: arrows open at once and wrap, Home and End, one tab stop', async ({ app }) => {
    const { page } = app;
    await nav(page, 'speakers').click();
    await expect(page.locator('#ui2MainInner > #view-settings')).toBeVisible();
    await sub(page, 'speaker').focus();
    const step = async (key, route, view) => {
      await page.keyboard.press(key);
      await expect(sub(page, route)).toBeFocused();
      await expectSelected(page, route);
      expect(await shownViews(page)).toEqual([view]);
    };
    await step('ArrowRight', 'groups', 'view-multiroom');
    await step('ArrowRight', 'add', 'view-setup');
    await step('ArrowRight', 'speaker', 'view-settings');
    await step('ArrowLeft', 'add', 'view-setup');
    await step('Home', 'speaker', 'view-settings');
    await step('End', 'add', 'view-setup');
    await expect(page.locator('#ui2SpkSubnav [role="tab"][tabindex="0"]')).toHaveCount(1);
    // A visible focus ring on the tab reached with the keyboard.
    expect(await sub(page, 'add').evaluate((el) => getComputedStyle(el).outlineStyle)).not.toBe('none');
    // One Tab stop in the row: Tab leaves it for All speakers.
    await page.keyboard.press('Tab');
    await expect(allBtn(page)).toBeFocused();
    await page.keyboard.press('Enter');
    expect(await shownViews(page)).toEqual(['view-speakers']);
    await expectSelected(page, 'speaker');
  });

  test('4. the tabs work with the keyboard: arrows wrap, Home and End, one tab stop', async ({ app }) => {
    const { page } = app;
    await openSpeaker(page, LR.host, LR.friendlyName);
    await tab(page, 'Overview').focus();
    await page.keyboard.press('ArrowRight');
    await expect(tab(page, 'Sound')).toBeFocused();
    await expect(tab(page, 'Sound')).toHaveAttribute('aria-selected', 'true');
    await expect(page.getByRole('tabpanel', { name: 'Sound' })).toBeVisible();
    await expect(page.locator('#ui2SpkPanel-overview')).toBeHidden();
    await page.keyboard.press('End');
    await expect(tab(page, 'Maintenance')).toBeFocused();
    await page.keyboard.press('ArrowRight');
    await expect(tab(page, 'Overview')).toBeFocused();
    await page.keyboard.press('ArrowLeft');
    await expect(tab(page, 'Maintenance')).toBeFocused();
    await page.keyboard.press('Home');
    await expect(tab(page, 'Overview')).toBeFocused();
    await expect(page.locator('#ui2SpkTabs [role="tab"][tabindex="0"]')).toHaveCount(1);
    // Tab leaves the row for the open panel.
    await page.keyboard.press('Tab');
    await expect(page.locator('#ui2SpkPanel-overview')).toBeFocused();
    // A click selects too.
    await tab(page, 'Keys and alarms').click();
    await expect(page.getByRole('tabpanel', { name: 'Keys and alarms' })).toBeVisible();
  });

  test('5. choosing another sidebar row moves the open page with it', async ({ app }) => {
    const { page } = app;
    await openSpeaker(page, LR.host, LR.friendlyName);
    await tab(page, 'Network').click();
    await pick(page, BR.host).click();
    await expect(page.locator('#ui2SpkPageName')).toHaveText(BR.friendlyName);
    await expect(page.getByRole('tablist', { name: `Settings for ${BR.friendlyName}` })).toBeVisible();
    await expect(page.locator('#settingsBoxSelect')).toHaveValue(BR.deviceID);
    // The tab stays where it was.
    await expect(tab(page, 'Network')).toHaveAttribute('aria-selected', 'true');
    await expect(page.locator('#ui2MainInner > #view-settings')).toBeVisible();
  });

  test('6. a Bose original in the list opens Add speaker on it', async ({ app }) => {
    const { page } = app;
    await openList(page);
    await expect(listRow(page, KITCHEN.host)).toHaveAttribute('data-route', 'add');
    await listRow(page, KITCHEN.host).click();
    await expect(page.locator('#ui2MainInner > #view-setup')).toBeVisible();
    await expectSelected(page, 'add');
    // The wizard's Find step opens with it chosen (phase 4).
    await expect(page.locator(`#w2FindList input.w2-radio[value="${KITCHEN.host}"]`)).toBeChecked();
    // A stock speaker is never the controlled one.
    await expect(pick(page, LR.host)).toHaveAttribute('aria-current', 'true');
  });
});

// The Display tab: every display setting answers as on a speaker whose panel
// STR draws on, a game was played, and the SoundTouch 10 says what its agent
// says there (no display to show a track on, internal/webui handleDisplayTrack).
const DISPLAY_BINDINGS = {
  GetDisplayMessages: { value: { enabled: true, hasDisplay: true, lastShown: { text: 'Key 3 is empty' } } },
  GetDisplaySplash: { value: { supported: true, enabled: true } },
  GetDisplayNotices: { value: { supported: true, enabled: true } },
  GetDisplayClock: { value: { supported: true, enabled: true } },
  GetDisplayTrack: {
    value: { enabled: true, mode: 'both', onPanel: true, supported: true },
    byHost: { [BR.host]: { value: { enabled: false, mode: 'both', onPanel: false, supported: false } } },
  },
  GetArcade: { value: [{ id: 'blockfall', title: 'blockfall', rounds: 4, best: 1840, last: 960, lastRows: 14 }] },
};
const displayScenario = () => mergeScenario(speakersScenario(), {
  boxes: [...SPEAKERS3.boxes, 'garden'],
  bindings: DISPLAY_BINDINGS,
});
const DISPLAY_SECTIONS = ['#clockSection', '#displayTrackSection', '#displayMsgSection', '#displaySplashSection',
  '#displayNoticesSection', '#arcadeSection'];

// openOne opens a speaker from the list, whatever the list holds.
async function openOne(page, host, name) {
  await nav(page, 'speakers').click();
  await allBtn(page).click();
  await listRow(page, host).click();
  await expect(page.locator('#ui2MainInner > #view-settings')).toBeVisible();
  await expect(page.locator('#ui2SpkPageName')).toHaveText(name);
}

test.describe('UI 2.0 one speaker: the Display tab', () => {
  test.use({ ui2: true, scenario: displayScenario() });

  test('10. a speaker with a display has Display after Sound, with the clock, the track, the messages and the games', async ({ app }) => {
    const { page } = app;
    for (const [host, name] of [[LR.host, LR.friendlyName], [GARDEN.host, GARDEN.friendlyName]]) {
      await openOne(page, host, name);
      await expect(page.getByRole('tablist', { name: `Settings for ${name}` }).getByRole('tab')).toHaveText(TABS_DISPLAY);
      await tab(page, 'Display').click();
      await expect(tab(page, 'Display')).toHaveAttribute('aria-selected', 'true');
      const panel = page.getByRole('tabpanel', { name: 'Display' });
      for (const sel of DISPLAY_SECTIONS) await expect(panel.locator(sel), `${sel} on ${name}`).toBeVisible();
      await expect(panel.locator('#boxClockOn')).toBeVisible();
      await expect(panel.locator('#arcadeGames .arcade-game')).toHaveCount(1);
      // Sound keeps what you hear, and nothing of the display.
      await tab(page, 'Sound').click();
      const sound = page.getByRole('tabpanel', { name: 'Sound' });
      await expect(sound.locator('#boxVolume')).toBeVisible();
      await expect(sound.locator('#resumeOnPowerOn')).toBeVisible();
      for (const sel of DISPLAY_SECTIONS) await expect(page.locator(sel)).toBeHidden();
    }
  });

  test('11. a SoundTouch 10 has no Display tab: its clock note stays on Sound and the arrows go from Sound to Network', async ({ app }) => {
    const { page } = app;
    await openOne(page, BR.host, BR.friendlyName);
    await expect(page.getByRole('tablist', { name: `Settings for ${BR.friendlyName}` }).getByRole('tab')).toHaveText(TABS);
    await expect(page.locator('#ui2SpkTab-display')).toBeHidden();
    await tab(page, 'Sound').click();
    const sound = page.getByRole('tabpanel', { name: 'Sound' });
    // What the classic layout showed it: the clock is not supported (#299).
    await expect(sound.locator('#clockNotSupportedRow')).toBeVisible();
    await expect(sound.locator('#boxClockOn')).toBeHidden();
    await expect(page.locator('#displayTrackSection')).toBeHidden();
    await tab(page, 'Sound').focus();
    await page.keyboard.press('ArrowRight');
    await expect(tab(page, 'Network')).toBeFocused();
    await page.keyboard.press('ArrowLeft');
    await expect(tab(page, 'Sound')).toBeFocused();
    await expect(page.locator('#ui2SpkTabs [role="tab"][tabindex="0"]')).toHaveCount(1);
  });

  test('12. the open Display tab shows Sound on a speaker without one, and comes back on the next with one', async ({ app }) => {
    const { page } = app;
    await openOne(page, LR.host, LR.friendlyName);
    await tab(page, 'Display').click();
    await pick(page, BR.host).click();
    await expect(page.locator('#ui2SpkPageName')).toHaveText(BR.friendlyName);
    await expect(tab(page, 'Sound')).toHaveAttribute('aria-selected', 'true');
    await expect(page.getByRole('tabpanel', { name: 'Sound' }).locator('#clockNotSupportedRow')).toBeVisible();
    await pick(page, LR.host).click();
    await expect(page.locator('#ui2SpkPageName')).toHaveText(LR.friendlyName);
    await expect(tab(page, 'Display')).toHaveAttribute('aria-selected', 'true');
    await expect(page.getByRole('tabpanel', { name: 'Display' }).locator('#boxClockOn')).toBeVisible();
  });

  test('13. a link to the clock opens the Display tab of the speaker you control, Sound on a SoundTouch 10', async ({ app }) => {
    const { page } = app;
    // A Speakers link of Help (data-tab, help.js), aimed at the clock's tab:
    // the way into a tab every link of the app takes (openSpeakers).
    const followClockLink = async () => {
      await page.locator('#ui2NavHelp').click();
      const link = page.locator('#view-help .hlp-pointer .hlp-link');
      await link.evaluate((el) => { el.dataset.tab = 'display'; });
      await link.click();
      await expect(page.locator('#ui2MainInner > #view-settings')).toBeVisible();
    };
    await followClockLink();
    await expect(page.locator('#ui2SpkPageName')).toHaveText(LR.friendlyName);
    await expect(tab(page, 'Display')).toHaveAttribute('aria-selected', 'true');
    await expect(page.getByRole('tabpanel', { name: 'Display' }).locator('#boxClockOn')).toBeVisible();
    // The Bedroom becomes the speaker you control: the same link lands on
    // Sound, where its clock note is.
    await pick(page, BR.host).click();
    await expect(page.locator('#ui2SpkPageName')).toHaveText(BR.friendlyName);
    await tab(page, 'Overview').click();
    await followClockLink();
    await expect(page.locator('#ui2SpkPageName')).toHaveText(BR.friendlyName);
    await expect(tab(page, 'Sound')).toHaveAttribute('aria-selected', 'true');
    await expect(page.getByRole('tabpanel', { name: 'Sound' }).locator('#clockNotSupportedRow')).toBeVisible();
  });
});

test.describe('UI 2.0 one speaker: the Display tab at the smallest window, in German', () => {
  test.use({ ui2: true, appLocale: 'de', viewport: { width: 1000, height: 600 }, scenario: displayScenario() });

  test('14. all six tabs fit on one row, Anzeige after Klang', async ({ app }) => {
    const { page } = app;
    await openOne(page, LR.host, LR.friendlyName);
    const tabs = page.locator('#ui2SpkTabs [role="tab"]:visible');
    await expect(tabs).toHaveText(['Übersicht', 'Klang', 'Anzeige', 'Netzwerk', 'Tasten und Wecker', 'Wartung']);
    const tops = await tabs.evaluateAll((els) => els.map((e) => Math.round(e.getBoundingClientRect().top)));
    expect(new Set(tops).size).toBe(1);
    expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBeLessThanOrEqual(0);
  });
});

if (SHOTS) {
  for (const theme of ['light', 'dark']) {
    test.describe(`UI 2.0 one speaker's Display tab, ${theme}: screenshot`, () => {
      test.use({ ui2: true, theme, viewport: { width: 1240, height: 900 }, scenario: displayScenario() });

      test('15. the Display tab of a SoundTouch 20', async ({ app }) => {
        const { page } = app;
        await openOne(page, LR.host, LR.friendlyName);
        await tab(page, 'Display').click();
        await expect(page.locator('#arcadeGames .arcade-game')).toHaveCount(1);
        await expect(page.locator('#displayPreview')).toBeVisible();
        await page.screenshot({ path: `${SHOTS}/speaker-display-tab-ui2-${theme}.png`, animations: 'disabled' });
      });
    });
  }
}

if (SHOTS) {
  for (const theme of ['light', 'dark', 'contrast']) {
    test.describe(`UI 2.0 Speakers tabs, ${theme}: screenshots`, () => {
      test.use({ ui2: true, theme, viewport: { width: 1240, height: 740 }, scenario: speakersScenario() });

      test('8. the settings tab, Groups and the list', async ({ app }) => {
        const { page } = app;
        await nav(page, 'speakers').click();
        await expect(page.locator('#ui2SpkPageName')).toHaveText(LR.friendlyName);
        await expect(subState(page, 'groups')).not.toHaveText('');
        await page.screenshot({ path: `${SHOTS}/speakers-tabs-ui2-${theme}-settings.png`, animations: 'disabled' });
        if (theme === 'contrast') return;
        await sub(page, 'groups').click();
        await expect(page.locator('#ui2MainInner > #view-multiroom')).toBeVisible();
        await page.screenshot({ path: `${SHOTS}/speakers-tabs-ui2-${theme}-groups.png`, animations: 'disabled' });
        await allBtn(page).click();
        await expect(page.locator('#view-speakers .spl-open')).toHaveCount(ROW_HOSTS.length);
        await page.screenshot({ path: `${SHOTS}/speakers-tabs-ui2-${theme}-list.png`, animations: 'disabled' });
      });
    });
  }
}

test.describe('UI 2.0 Speakers tabs at the smallest window, in German', () => {
  test.use({ ui2: true, appLocale: 'de', viewport: { width: 1000, height: 600 }, scenario: speakersScenario() });

  test('9. the title, All speakers and the tabs fit without being cut off, no sideways scroll', async ({ app }) => {
    const { page } = app;
    await nav(page, 'speakers').click();
    await expect(page.locator('#ui2MainInner > #view-settings')).toBeVisible();
    const over = await page.evaluate(() => {
      const head = document.querySelector('#ui2SpkArea .spa-head');
      const r = head.getBoundingClientRect();
      const cut = [...head.querySelectorAll('.spa-sub, .spa-sub *, #ui2SpkAll, #ui2SpkAll *')].filter((el) => el.checkVisibility()).filter((el) => {
        const b = el.getBoundingClientRect();
        return b.right > r.right + 1 || b.left < r.left - 1 || el.scrollWidth > el.clientWidth + 1;
      });
      return { doc: document.documentElement.scrollWidth - document.documentElement.clientWidth, cut: cut.map((el) => `${el.id || el.className} ${el.scrollWidth}/${el.clientWidth}`), head: head.scrollWidth - head.clientWidth };
    });
    expect(over.doc).toBeLessThanOrEqual(0);
    expect(over.head).toBeLessThanOrEqual(0);
    expect(over.cut).toEqual([]);
  });
});

test.describe('classic layout with the phase 3 network', () => {
  test.use({ ui2: false, scenario: speakersScenario() });

  test('7. is unchanged: no Speakers area, the eight tabs, each opens its view', async ({ app }) => {
    const { page } = app;
    await expect(page.locator('html')).not.toHaveClass(/\bui2\b/);
    for (const id of ['ui2SpkArea', 'ui2SpkPage', 'view-speakers', 'ui2Shell']) await expect(page.locator(`#${id}`)).toHaveCount(0);
    const tabs = page.locator('.tab-btn[data-view]:not([hidden])');
    expect(await tabs.evaluateAll((els) => els.map((e) => e.dataset.view)))
      .toEqual(['box', 'library', 'recent', 'settings', 'setup', 'multiroom', 'spotify', 'wishes']);
    await page.locator('.tab-btn[data-view="settings"]').click();
    await expect(page.locator('#view-settings')).toBeVisible();
    await expect(page.locator('#settingsBoxSelect option')).toHaveCount(HOSTS.length);
    await expect(page.locator('#settingsBoxSelect')).toHaveValue(LR.deviceID);
    await expect(page.locator('#view-settings .settings-group').first()).toBeVisible();
    await page.locator('.tab-btn[data-view="multiroom"]').click();
    await expect(page.locator('#view-multiroom')).toBeVisible();
    await expect(page.locator('#view-multiroom')).not.toHaveAttribute('data-ui2-route', /.*/);
    await page.locator('.tab-btn[data-view="setup"]').click();
    await expect(page.locator('#view-setup .setup-target-card').first()).toBeVisible();
    await expect(page.locator('#view-speakers')).toHaveCount(0);
  });
});
