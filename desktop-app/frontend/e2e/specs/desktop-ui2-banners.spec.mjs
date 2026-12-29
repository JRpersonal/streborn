// UI 2.0 phase 5: the banner region in the shell's tokens (shell2/banners.css)
// and the notices about ONE speaker moved to that speaker (shell2/attention.js,
// main.js). The speaker update card reads --u-tint and --u-text in every
// theme and names the one speaker that is behind; the wedge and box issue
// banners are hidden in the preview and say the same, with the same buttons,
// on the speaker's card in the list and at the top of its Overview (no
// internet among them), and their buttons report there; an update that
// failed hands over its report on the speaker's own page, or under its row
// of the Update all window while that window is open.
//
// The classic look of all of it is pinned in desktop-banners.spec.mjs.
//
//   E2E_PORT=4183 npx playwright test specs/desktop-ui2-banners.spec.mjs

import { test, expect } from '../fixtures.mjs';
import { settle } from '../helpers/clock.mjs';
import { KILL_ANIM } from '../helpers/a11y.mjs';
import { en } from '../helpers/i18n.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';
import { onHost } from '../helpers/mockclient.mjs';

const LR = ROSTER.livingRoom;
const BR = ROSTER.bedroom;
const OLD = ROSTER.oldAgent;

const nav = (page, view) => page.locator(`#ui2Tabs .ui2-nav-item[data-view="${view}"]`);
const listCard = (page, host) => page.locator(`#view-speakers li.spl-item[data-host="${host}"]`);

// tokenColour resolves a --u-* token to the rgb() string the browser paints.
const tokenColour = (page, token) => page.evaluate((tk) => {
  const probe = document.createElement('div');
  probe.style.color = `var(${tk})`;
  document.getElementById('ui2Banners').appendChild(probe);
  const c = getComputedStyle(probe).color;
  probe.remove();
  return c;
}, token);

for (const theme of ['dark', 'light', 'contrast']) {
  test.describe(`speaker update card, ${theme}`, () => {
    test.use({ ui2: true, theme, fakeClock: true, scenario: { banners: { speakerUpdate: true } } });

    test('reads the tint and text tokens, names the one speaker behind, and is a named region', async ({ app }) => {
      const { page } = app;
      await settle(page, 9_000);
      await page.addStyleTag({ content: KILL_ANIM });
      const cardEl = page.locator('#ui2Banners #speakerUpdateCard');
      await expect(cardEl).toBeVisible();
      const got = await cardEl.evaluate((el) => ({
        bg: getComputedStyle(el).backgroundColor,
        title: getComputedStyle(el.querySelector('.suc-title')).color,
        icon: getComputedStyle(el.querySelector('.suc-body'), '::before').backgroundColor,
        barWidth: getComputedStyle(el).borderInlineStartWidth,
      }));
      // A quiet tinted row with an accent icon, no heavy bar down its side.
      expect(got.bg).toBe(await tokenColour(page, '--u-tint'));
      expect(got.title).toBe(await tokenColour(page, '--u-text'));
      expect(got.icon).toBe(await tokenColour(page, '--u-accent'));
      expect(got.barWidth).toBe('1px');
      // One speaker behind: the title names it (rule 1).
      await expect(cardEl.locator('.suc-title')).toHaveText(`${OLD.friendlyName} needs an update`);
      await expect(cardEl).toHaveAttribute('role', 'region');
      await expect(cardEl).toHaveAttribute('aria-label', `${OLD.friendlyName} needs an update`);
      // The buttons look like the shell's: the primary in the action colour.
      const btn = await cardEl.locator('#sucUpdate').evaluate((el) => getComputedStyle(el).backgroundColor);
      expect(btn).toBe(await tokenColour(page, '--u-action'));
    });
  });
}

// Six speakers behind (a whole household after an app update): the card lists
// them side by side and fits the banner region without a scrollbar, in the
// default window and in the smallest one (Jens, 2026-11-02: the card scrolled).
const BEHIND = { version: 'v1.0.10', build: '2026-09-30' };
for (const vp of [{ width: 1240, height: 740 }, { width: 1000, height: 600 }]) {
  test.describe(`six speakers behind, ${vp.width}x${vp.height}`, () => {
    test.use({
      ui2: true,
      fakeClock: true,
      viewport: vp,
      scenario: {
        boxes: ['livingRoom', 'bedroom', 'office', 'hall', 'nursery', 'dining'],
        boxPatches: { livingRoom: BEHIND, bedroom: BEHIND, office: BEHIND, hall: BEHIND, nursery: BEHIND, dining: BEHIND },
        banners: { speakerUpdate: true },
      },
    });

    test('the card fits the banner region without scrolling', async ({ app }) => {
      const { page } = app;
      await settle(page, 9_000);
      await page.addStyleTag({ content: KILL_ANIM });
      const cardEl = page.locator('#ui2Banners #speakerUpdateCard');
      await expect(cardEl).toBeVisible();
      // The names are in the sidebar, not a second time in here (#1587).
      await expect(cardEl.locator('.suc-list')).toHaveCount(0);
      if (process.env.SHOT) await page.screenshot({ path: `${process.env.SHOT}-${page.viewportSize().width}.png` });
      const region = await page.locator('#ui2Banners').evaluate((el) => ({ client: el.clientHeight, scroll: el.scrollHeight }));
      expect(region.scroll).toBeLessThanOrEqual(region.client + 1);
      await expect(cardEl.locator('#sucUpdate')).toBeInViewport();
    });
  });
}

test.describe('notices about one speaker', () => {
  test.use({
    ui2: true,
    fakeClock: true,
    scenario: {
      boxPatches: {
        bedroom: { boxHealth: 'wedged' },
        livingRoom: { conflictingMod: 'AfterTouch' },
      },
    },
  });

  test('are hidden in the banner region and stand on the speaker\'s card and Overview instead', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    // The classic banners still render (main.js is unchanged), out of sight.
    await expect(page.locator('#boxWedgeBanner')).not.toHaveClass(/hidden/);
    await expect(page.locator('#boxIssueBanner')).not.toHaveClass(/hidden/);
    await expect(page.locator('#boxWedgeBanner')).toBeHidden();
    await expect(page.locator('#boxIssueBanner')).toBeHidden();

    await nav(page, 'speakers').click();
    await page.locator('#ui2SpkAll').click();
    const bed = listCard(page, BR.host).locator('.spl-attn');
    await expect(bed).toBeVisible();
    await expect(bed).toContainText('Speaker not responding:');
    await expect(bed).toContainText(BR.friendlyName);
    const lr = listCard(page, LR.host).locator('.spl-attn');
    await expect(lr).toContainText(`${LR.friendlyName}: leftovers of another SoundTouch tool (AfterTouch)`);
    await expect(lr.getByRole('button', { name: 'Remove leftovers' })).toBeVisible();
    await expect(lr.getByRole('button', { name: 'Dismiss' })).toBeVisible();

    // The same on the speaker's Overview, headed by its name.
    await page.locator(`#view-speakers .spl-open[data-host="${LR.host}"]`).click();
    await expect(page.locator('#ui2SpkPageName')).toHaveText(LR.friendlyName);
    const attn = page.getByRole('tabpanel', { name: 'Overview' }).locator('.sps-attn');
    await expect(attn).toBeVisible();
    await expect(attn.getByRole('heading', { name: `${LR.friendlyName} needs your attention` })).toBeVisible();
    await expect(attn).toContainText('AfterTouch');
    // Another tab: the card is part of Overview only.
    await page.locator('#ui2SpkTab-sound').click();
    await expect(attn).toBeHidden();
    await page.locator('#ui2SpkTab-overview').click();

    // Dismiss keeps the classic per-speaker key, and the note goes.
    await attn.getByRole('button', { name: 'Dismiss' }).click();
    await expect(page.locator('#ui2SpkPanels .sps-attn')).toHaveCount(0);
    const key = await page.evaluate(() => Object.keys(localStorage).find((k) => k.startsWith('warnDismiss:') && k.endsWith(':conflict')));
    expect(key).toBeTruthy();
    await nav(page, 'speakers').click();
    await page.locator('#ui2SpkAll').click();
    await expect(listCard(page, LR.host).locator('.spl-attn')).toHaveCount(0);
    await expect(listCard(page, BR.host).locator('.spl-attn')).toBeVisible();
  });
});

test.describe('the classic layout keeps its banners', () => {
  test.use({
    ui2: false,
    fakeClock: true,
    scenario: { boxPatches: { bedroom: { boxHealth: 'wedged' }, livingRoom: { conflictingMod: 'AfterTouch' } } },
  });

  test('wedge and issue banners show on top, with no attention notes anywhere', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await expect(page.locator('#boxWedgeBanner')).toBeVisible();
    await expect(page.locator('#boxWedgeBanner')).toContainText(BR.friendlyName);
    await expect(page.locator('#boxIssueBanner')).toBeVisible();
    await expect(page.locator('#boxIssueBanner #boxIssueConflictBtn')).toBeVisible();
    await expect(page.locator('.spl-attn, .sps-attn')).toHaveCount(0);
  });
});

test.describe('an update that failed', () => {
  test.use({
    ui2: true,
    scenario: {
      banners: { speakerUpdate: true },
      routes: { '/api/stick/status': { status: 200, body: { mounted: false } } },
      bindings: {
        RunSpeakerUpdate: { error: 'upload refused' },
        UpdateFailureReport: { value: 'STR update report\nphase: update\nerror: upload refused' },
      },
    },
  });

  test('hands its report over on the speaker\'s page, heading focused, with the classic overlay unused', async ({ app, mock }) => {
    const { page } = app;
    await nav(page, 'speakers').click();
    await page.locator('#ui2SpkAll').click();
    await page.locator(`#view-speakers .spl-act[data-act="update"][data-host="${OLD.host}"]`).click();
    await mock.expectCalled('RunSpeakerUpdate', { pred: onHost(OLD.host), times: 1 });
    // The classic flow's error dialog comes first; close it.
    await expect(page.locator('#errorModal')).toBeVisible();
    await page.locator('#errorClose').click();
    await expect(page.locator('#errorModal')).toBeHidden();
    await expect(page.locator('#ui2SpkPageName')).toHaveText(OLD.friendlyName);
    const report = page.getByRole('tabpanel', { name: 'Overview' }).locator('#ui2SpkReport');
    await expect(report).toBeVisible();
    const heading = report.getByRole('heading', { name: `The update for ${OLD.friendlyName} did not finish` });
    await expect(heading).toBeVisible();
    await expect(heading).toBeFocused();
    await expect(report.locator('#failReportText')).toHaveValue(/upload refused/);
    // Copy, Save logs, Mail and Close, as in the classic report.
    for (const id of ['failReportCopy', 'failReportSaveLogs', 'failReportMail', 'failReportClose']) {
      await expect(report.locator(`#${id}`), id).toBeVisible();
    }
    await expect(page.locator('#updateFailureReport')).toBeHidden();
    await expect(page.locator('#updateFailureReport')).toBeEmpty();
    await report.locator('#failReportClose').click();
    await expect(report).toBeHidden();
  });
});

// During Update all the report about a speaker that failed stays in the Update
// all window, under that speaker's row: opening its page would pick it as the
// speaker you control and change the view behind the window while the other
// speakers are still updating (review of #1645).
test.describe('a speaker that fails during Update all', () => {
  test.use({
    ui2: true,
    scenario: {
      banners: { speakerUpdate: true },
      routes: { '/api/stick/status': { status: 200, body: { mounted: false } } },
      bindings: {
        RunFleetUpdate: { value: { rows: [{ host: OLD.host, outcome: 'failed', err: 'upload refused' }] } },
        UpdateFailureReport: { value: 'STR update report\nphase: update-all\nerror: upload refused' },
      },
    },
  });

  test('keeps its report in its row of the window, and neither the view nor the controlled speaker changes', async ({ app, mock }) => {
    const { page } = app;
    const pick = (host) => page.locator(`#ui2SpkLists .ui2-spk-pick[data-host="${host}"]`);
    await expect(pick(LR.host)).toHaveAttribute('aria-current', 'true');
    await nav(page, 'speakers').click();
    await page.locator('#ui2SpkAll').click();
    await page.locator('#view-speakers .spl-act[data-act="updateAll"]').click();
    await page.locator('#warnConfirm').click();
    await mock.expectCalled('RunFleetUpdate', { times: 1 });
    const overlay = page.locator('#updateAllOverlay');
    await expect(overlay).toBeVisible();
    const report = overlay.locator(`.ua-row[data-host="${OLD.host}"] .ua-report`);
    await expect(report).toBeVisible();
    const heading = report.getByRole('heading', { name: `The update for ${OLD.friendlyName} did not finish` });
    await expect(heading).toBeFocused();
    await expect(report.locator('#failReportText')).toHaveValue(/upload refused/);
    if (process.env.SHOOT_DIR) await overlay.locator('.ua-modal').screenshot({ path: `${process.env.SHOOT_DIR}/dark-24-update-all-row-report.png` });
    // Behind the window: still the Speakers list, still Living Room in control.
    await expect(page.locator('#ui2MainInner > #view-speakers')).toBeVisible();
    await expect(page.locator('#ui2SpkPage')).toBeHidden();
    await expect(pick(LR.host)).toHaveAttribute('aria-current', 'true');
    await expect(pick(OLD.host)).not.toHaveAttribute('aria-current', 'true');
    // Nothing on the speaker page, nothing in the classic overlay host.
    await expect(page.locator('#ui2SpkReport')).toBeHidden();
    await expect(page.locator('#updateFailureReport')).toBeEmpty();
    // Close takes the report away; Close on the window leaves the list.
    await report.locator('#failReportClose').click();
    await expect(report).toBeHidden();
    await overlay.locator('#uaClose').click();
    await expect(overlay).toBeHidden();
    await expect(page.locator('#ui2MainInner > #view-speakers')).toBeVisible();
  });
});

// The no-internet notice moves onto its speaker in the preview: the words
// and the hint on its list card and its Overview, the chip on its own row.
test.describe('no internet on one speaker', () => {
  test.use({ ui2: true, fakeClock: true, scenario: { banners: { noInternet: true } } });

  test('is said on that speaker\'s card, Overview and row, not window-wide', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await expect(page.locator('#boxIssueBanner')).toBeHidden();
    const title = en('speaker.noInternetBanner', { name: LR.friendlyName });
    const hint = en('speaker.noInternetHint');
    const lrRow = page.locator('#ui2SpkLists .ui2-spk-row').filter({ has: page.locator(`.ui2-spk-pick[data-host="${LR.host}"]`) });
    await expect(lrRow.locator('[data-chip="attention"]')).toBeVisible();
    await expect(page.locator('#ui2SpkLists [data-chip="attention"]')).toHaveCount(1);
    await nav(page, 'speakers').click();
    await page.locator('#ui2SpkAll').click();
    const card = listCard(page, LR.host).locator('.spl-attn');
    await expect(card).toContainText(title);
    await expect(card).toContainText(hint);
    await expect(listCard(page, BR.host).locator('.spl-attn')).toHaveCount(0);
    await page.locator(`#view-speakers .spl-open[data-host="${LR.host}"]`).click();
    const attn = page.getByRole('tabpanel', { name: 'Overview' }).locator('.sps-attn');
    await expect(attn).toContainText(title);
    await expect(attn).toContainText(hint);
  });
});

// The buttons of an attention item report where they were pressed (rule 3).
// A speaker without STR's copy of its Wi-Fi has no item at all since
// 2026-11-15: the app keeps the copy itself (desktop-wifi-copy.spec.mjs).
test.describe('attention buttons', () => {
  test.use({
    ui2: true,
    fakeClock: true,
    scenario: {
      boxPatches: { livingRoom: { wlanCredsMissing: true }, bedroom: { storm1036: true } },
      bindings: { RestartSpeaker: { error: 'refused' } },
    },
  });

  test('a refused restart says so in its item; no item for a missing Wi-Fi copy', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 9_000);
    await nav(page, 'speakers').click();
    await page.locator('#ui2SpkAll').click();
    // A refused restart: a line in the Bedroom item, no dialog, no toast.
    const bed = listCard(page, BR.host).locator('.spl-attn');
    await bed.getByRole('button', { name: en('speaker.stormRestartBtn') }).click();
    // The chassis-aware restart (restartspeaker.js); a refusal never falls
    // back to the plain reboot.
    await mock.expectCalled('RestartSpeaker', { pred: onHost(BR.host) });
    expect(await mock.count('RebootBox')).toBe(0);
    const line = bed.locator('.spl-attn-item[data-kind="storm"] .u-report');
    await expect(line).toHaveAttribute('role', 'alert');
    await expect(line).toContainText('refused');
    await expect(page.locator('#errorModal')).toBeHidden();
    await expect(page.locator('#toast')).not.toHaveClass(/\bshow\b/);
    // Living Room reports no Wi-Fi copy: nothing on its card, and the app
    // kept the copy by itself.
    await expect(listCard(page, LR.host).locator('.spl-attn')).toHaveCount(0);
    await mock.expectCalled('KeepSpeakerWiFiCopy', { pred: onHost(LR.host) });
  });
});
