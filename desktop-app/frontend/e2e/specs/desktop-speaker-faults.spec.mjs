// A fault of the speaker itself that its agent is certain of
// (internal/webui/speakerfaults.go, src/speakerfaults.js): the first is a
// Portable whose battery no longer answers, which can stay silent while its
// display works (2026-12-06). The app says so where the owner looks: on the
// speaker's sidebar row (a chip), its card in Speakers, the top of its
// Overview, and in the classic layout the speaker issue banner. No buttons;
// the sentence says what to try.
//
// The second, group-audio-lost (#2300), is a speaker in a group that keeps
// losing the group's sound: a notice in the warn colour, since the group
// plays on.
//
// The garden roster speaker carries the fault (scenario banners.speakerFault).
//
//   E2E_PORT=4186 npx playwright test specs/desktop-speaker-faults.spec.mjs
//   E2E_SHOTS=../../../docs/screenshots ... writes the screenshots

import { test, expect } from '../fixtures.mjs';
import { settle } from '../helpers/clock.mjs';
import { KILL_ANIM } from '../helpers/a11y.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';

const GARDEN = ROSTER.garden;
const TITLE = `Check the battery of ${GARDEN.friendlyName}.`;
const TEXT = 'The battery does not answer. On a Portable this usually means the battery is worn out, and the speaker can '
  + 'then stay silent even though the display works. Try Bluetooth from your phone: if it stays silent too, the battery needs replacing.';

const nav = (page, view) => page.locator(`#ui2Tabs .ui2-nav-item[data-view="${view}"]`);
const listCard = (page, host) => page.locator(`#view-speakers li.spl-item[data-host="${host}"]`);
const shot = (loc, name) => (process.env.E2E_SHOTS ? loc.screenshot({ path: `${process.env.E2E_SHOTS}/${name}` }) : null);

test.describe('UI 2.0, a Portable whose battery does not answer', () => {
  test.use({ ui2: true, fakeClock: true, scenario: { banners: { speakerFault: true } } });

  test('the row wears the chip, the card and the Overview say what is wrong and what to try', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await page.addStyleTag({ content: KILL_ANIM });

    // The sidebar row: a chip in the danger colour, the speaker cannot play.
    const row = page.locator(`#ui2SpkLists .ui2-spk-row:has(.ui2-spk-pick[data-host="${GARDEN.host}"])`);
    const chip = row.locator('.ui2-spk-attn');
    await expect(chip).toBeVisible();
    await expect(chip).toHaveText('Needs attention');
    // No other speaker carries one.
    await expect(page.locator('#ui2SpkLists .ui2-spk-attn')).toHaveCount(1);
    await shot(row, 'speaker-fault-battery-row.png');

    // The card in Speakers > list.
    await nav(page, 'speakers').click();
    await page.locator('#ui2SpkAll').click();
    const note = listCard(page, GARDEN.host).locator('.spl-attn');
    await expect(note).toBeVisible();
    await expect(note).toHaveClass(/spl-attn--danger/);
    await expect(note.locator('li[data-kind="fault"]')).toHaveCount(1);
    await expect(note).toContainText(TITLE);
    await expect(note).toContainText(TEXT);
    await expect(note.locator('button')).toHaveCount(0);
    await shot(listCard(page, GARDEN.host), 'speaker-fault-battery-list.png');

    // The top of its Overview, headed by its name.
    await page.locator(`#view-speakers .spl-open[data-host="${GARDEN.host}"]`).click();
    await expect(page.locator('#ui2SpkPageName')).toHaveText(GARDEN.friendlyName);
    const attn = page.getByRole('tabpanel', { name: 'Overview' }).locator('.sps-attn');
    await expect(attn).toBeVisible();
    await expect(attn.getByRole('heading', { name: `${GARDEN.friendlyName} needs your attention` })).toBeVisible();
    await expect(attn).toContainText(TITLE);
    await expect(attn).toContainText(TEXT);
    await shot(attn, 'speaker-fault-battery-overview.png');
  });

  test('a healthy speaker\'s Overview carries no fault card', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await nav(page, 'speakers').click();
    await page.locator('#ui2SpkAll').click();
    await expect(listCard(page, ROSTER.bedroom.host).locator('.spl-attn')).toHaveCount(0);
  });
});

test.describe('UI 2.0, a code this app does not know', () => {
  test.use({
    ui2: true,
    fakeClock: true,
    scenario: { banners: { speakerFault: true }, boxPatches: { garden: { speakerFaults: 'some-future-fault' } } },
  });

  test('shows nothing at all, never the raw code', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await expect(page.locator('#ui2SpkLists .ui2-spk-attn')).toHaveCount(0);
    await nav(page, 'speakers').click();
    await page.locator('#ui2SpkAll').click();
    await expect(listCard(page, GARDEN.host)).toBeVisible();
    await expect(listCard(page, GARDEN.host).locator('.spl-attn')).toHaveCount(0);
    await expect(page.locator('body')).not.toContainText('some-future-fault');
  });
});

test.describe('classic layout', () => {
  test.use({ ui2: false, fakeClock: true, scenario: { banners: { speakerFault: true } } });

  test('the speaker issue banner names the speaker and says what to try', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await page.addStyleTag({ content: KILL_ANIM });
    const banner = page.locator('#boxIssueBanner');
    await expect(banner).toBeVisible();
    await expect(banner).toContainText(TITLE);
    await expect(banner).toContainText(TEXT);
    await expect(page.locator('.spl-attn, .sps-attn')).toHaveCount(0);
    await shot(banner, 'speaker-fault-battery-classic.png');
  });
});

test.describe('German', () => {
  test.use({ ui2: true, fakeClock: true, appLocale: 'de', scenario: { banners: { speakerFault: true } } });

  test('says du, with real umlauts', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await nav(page, 'speakers').click();
    await page.locator('#ui2SpkAll').click();
    const note = listCard(page, GARDEN.host).locator('.spl-attn');
    await expect(note).toContainText(`Prüf den Akku von ${GARDEN.friendlyName}.`);
    await expect(note).toContainText('Probier Bluetooth von deinem Handy aus');
  });
});

// The second fault (#2300): a speaker in a group that keeps losing the sound
// its group's main speaker sends it, typically because the path between the
// two runs over a mesh node or repeater. The group plays on, so a notice in
// the warn colour, not an error. The garden roster speaker reports it here.
const GROUP_TITLE = `${GARDEN.friendlyName} keeps losing the group's sound.`;
const GROUP_TEXT = 'The music reaches it from the group\'s main speaker over your network, and that path keeps breaking. '
  + 'This often happens when the path between the two speakers runs over a mesh node or repeater, also when one of them is on a cable. '
  + 'Connect both to the same access point, or connect the mesh node or repeater to your router by cable.';
const withCodes = (codes) => ({ banners: { speakerFault: true }, boxPatches: { garden: { speakerFaults: codes } } });

test.describe('UI 2.0, a speaker that keeps losing the group\'s sound', () => {
  test.use({ ui2: true, fakeClock: true, scenario: withCodes('group-audio-lost') });

  test('a notice, not an error, on the row, the card and the Overview', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await page.addStyleTag({ content: KILL_ANIM });

    const row = page.locator(`#ui2SpkLists .ui2-spk-row:has(.ui2-spk-pick[data-host="${GARDEN.host}"])`);
    await expect(row.locator('.ui2-spk-attn')).toHaveText('Needs attention');
    await expect(page.locator('#ui2SpkLists .ui2-spk-attn')).toHaveCount(1);
    await shot(row, 'speaker-fault-group-audio-row.png');

    await nav(page, 'speakers').click();
    await page.locator('#ui2SpkAll').click();
    const note = listCard(page, GARDEN.host).locator('.spl-attn');
    await expect(note).toBeVisible();
    await expect(note).toHaveClass(/spl-attn--warn/);
    await expect(note.locator('li[data-kind="fault"]')).toHaveCount(1);
    await expect(note).toContainText(GROUP_TITLE);
    await expect(note).toContainText(GROUP_TEXT);
    await expect(note.locator('button')).toHaveCount(0);
    await shot(listCard(page, GARDEN.host), 'speaker-fault-group-audio-list.png');

    await page.locator(`#view-speakers .spl-open[data-host="${GARDEN.host}"]`).click();
    const attn = page.getByRole('tabpanel', { name: 'Overview' }).locator('.sps-attn');
    await expect(attn).toBeVisible();
    await expect(attn).toContainText(GROUP_TITLE);
    await expect(attn).toContainText(GROUP_TEXT);
    await shot(attn, 'speaker-fault-group-audio-overview.png');
  });
});

test.describe('UI 2.0, beside a battery that does not answer', () => {
  test.use({ ui2: true, fakeClock: true, scenario: withCodes('group-audio-lost,battery-no-answer') });

  test('both are said, and the battery makes it danger', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await nav(page, 'speakers').click();
    await page.locator('#ui2SpkAll').click();
    const note = listCard(page, GARDEN.host).locator('.spl-attn');
    await expect(note).toHaveClass(/spl-attn--danger/);
    await expect(note.locator('li[data-kind="fault"]')).toHaveCount(2);
    await expect(note).toContainText(GROUP_TITLE);
    await expect(note).toContainText(TITLE);
  });
});

test.describe('classic layout, a speaker that keeps losing the group\'s sound', () => {
  test.use({ ui2: false, fakeClock: true, scenario: withCodes('group-audio-lost') });

  test('the speaker issue banner says it with the usual cause', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await page.addStyleTag({ content: KILL_ANIM });
    const banner = page.locator('#boxIssueBanner');
    await expect(banner).toBeVisible();
    await expect(banner).toContainText(GROUP_TITLE);
    await expect(banner).toContainText(GROUP_TEXT);
    await shot(banner, 'speaker-fault-group-audio-classic.png');
  });
});

test.describe('German, a speaker that keeps losing the group\'s sound', () => {
  test.use({ ui2: true, fakeClock: true, appLocale: 'de', scenario: withCodes('group-audio-lost') });

  test('says du, with real umlauts', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await nav(page, 'speakers').click();
    await page.locator('#ui2SpkAll').click();
    const note = listCard(page, GARDEN.host).locator('.spl-attn');
    await expect(note).toContainText(`${GARDEN.friendlyName} verliert immer wieder den Ton der Gruppe.`);
    await expect(note).toContainText('über dein Netzwerk');
    await expect(note).toContainText('Verbinde beide mit demselben Zugangspunkt');
  });
});
