// Every key webhook can carry a note that says what it does (webhooknote.js,
// the agent's webhooks.Action.Note). The remote key map lists every key that
// sends something, with its note or, without one, a description made from the
// entry: Home Assistant's STR integration by name, else the host. A row opens
// its key; the note is edited beside the address and saved with it. A note is
// shown as text, never as markup. Same section in the classic layout and on
// the UI 2.0 speaker page.
//
//   E2E_PORT=4196 npx playwright test specs/desktop-webhook-notes.spec.mjs --project=desktop
//   E2E_SHOTS=<dir> also saves the overview in both layouts.

import { test, expect } from '../fixtures.mjs';
import { en } from '../helpers/i18n.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';
import { mergeScenario, speakersScenario } from '../../testkit/scenario.mjs';

const SHOTS = process.env.E2E_SHOTS || '';
const LR = ROSTER.livingRoom;
const HA = 'http://192.0.2.5:8123/api/webhook/str-keys';
const DOC = {
  thumb: {},
  buttons: {
    preset1: { enabled: true, type: 'http', method: 'POST', url: HA, body: `{"key":"preset1","speaker":"${LR.deviceID}"}`, content_type: 'application/json', mode: 'additional' },
    preset3: { enabled: true, type: 'http', method: 'GET', url: 'http://192.0.2.8/lamp/toggle', note: 'Turns the living-room lamp on and off' },
    aux: { enabled: true, type: 'http', method: 'GET', url: 'http://192.0.2.7:8080/aux' },
    power: { enabled: true, type: 'wol', mac: 'AA:BB:CC:DD:EE:FF', note: 'Wakes the media PC' },
    // A note no agent would keep (it drops angle brackets): the app drops
    // them too, and shows the rest as text (an entity stays as typed).
    thumbsUp: { enabled: true, type: 'http', method: 'GET', url: 'http://192.0.2.9/like', note: '<img src=x onerror="window.__xss=1">Liked &lt;b&gt;' },
    // Switched off: not in the overview.
    preset2: { enabled: false, type: 'http', method: 'GET', url: 'http://192.0.2.10/off', note: 'Old' },
  },
};

// What the screenshots show: a speaker set up the way people use it.
const SHOT_DOC = {
  thumb: {},
  buttons: {
    power: { enabled: true, type: 'wol', mac: 'AA:BB:CC:DD:EE:FF', note: 'Wakes the media PC in the study' },
    aux: { enabled: true, type: 'http', method: 'GET', url: 'http://192.0.2.7:8080/tv/input/hdmi1' },
    preset1: DOC.buttons.preset1,
    preset3: { enabled: true, type: 'http', method: 'POST', url: 'http://192.0.2.5:8123/api/webhook/lamp', body: '{}', note: 'Turns the living-room lamp on and off via Home Assistant' },
    thumbsUp: { enabled: true, type: 'http', method: 'POST', url: HA, body: `{"key":"thumbs_up","speaker":"${LR.deviceID}"}`, note: 'Home Assistant: fires the thumbs_up event of Living Room for automations' },
  },
};

const rows = (page) => page.locator('#webhookOverviewList .wh-overview-row');
const kept = (page) => page.evaluate((h) => window.__strMock.state.webhooks[h], LR.host);

async function checkOverview(page) {
  const overview = page.locator('#webhookOverview');
  await expect(overview).toBeVisible();
  await expect(overview).toContainText(en('settingsView.webhookOverviewHeading'));
  // Remote order, top to bottom; the switched-off key is left out.
  await expect(rows(page).locator('.wh-overview-key')).toHaveText(['Power', 'AUX', en('preset.key', { n: 1 }), en('preset.key', { n: 3 }), en('settingsView.webhookKeyThumbsUp')]);
  await expect(rows(page).locator('.wh-overview-what')).toHaveText([
    'Wakes the media PC',
    '192.0.2.7:8080',
    en('settingsView.webhookAutoHa'),
    'Turns the living-room lamp on and off',
    'img src=x onerror="window.__xss=1"Liked &lt;b&gt;',
  ]);
  // The automatic descriptions look different from the user's own words.
  await expect(rows(page).nth(1).locator('.wh-overview-what')).toHaveClass(/is-auto/);
  await expect(rows(page).nth(3).locator('.wh-overview-what')).not.toHaveClass(/is-auto/);
  // The note is text: no element came out of it, nothing ran.
  await expect(page.locator('#webhookOverviewList img')).toHaveCount(0);
  expect(await page.evaluate(() => window.__xss)).toBeUndefined();
}

async function editNotes(page) {
  // A row opens its key in the form, note and all.
  await rows(page).nth(3).click();
  await expect(page.locator('#webhookTarget')).toHaveValue('preset3');
  const note = page.locator('#webhookNote');
  await expect(note).toHaveValue('Turns the living-room lamp on and off');
  await expect(note).toHaveAttribute('maxlength', '120');
  await expect(rows(page).nth(3)).toHaveClass(/is-sel/);
  // A new note is saved with the entry and shows in the overview.
  await note.fill('Floor lamp\nin the  corner');
  await page.locator('#webhookSaveBtn').click();
  await expect.poll(async () => (await kept(page)).buttons.preset3.note).toBe('Floor lamp in the corner');
  await expect(rows(page).nth(3).locator('.wh-overview-what')).toHaveText('Floor lamp in the corner');
  // Clearing Power's note brings the automatic
  // description back; the cleared note goes out empty, not left out.
  await rows(page).nth(0).click();
  await expect(page.locator('#webhookTarget')).toHaveValue('power');
  await note.fill('');
  await page.locator('#webhookSaveBtn').click();
  await expect.poll(async () => (await kept(page)).buttons.power.note).toBe('');
  await expect(rows(page).nth(0).locator('.wh-overview-what')).toHaveText(`${en('settingsView.webhookTypeWol')} AA:BB:CC:DD:EE:FF`);
  // The other keys stayed as they were.
  const doc = await kept(page);
  expect(doc.buttons.preset1).toEqual(DOC.buttons.preset1);
  expect(doc.buttons.aux).toEqual(DOC.buttons.aux);
}

test.describe('classic layout: webhook notes', () => {
  test.use({ ui2: false, scenario: { webhooks: { livingRoom: DOC } } });

  test('the key map lists every key with its note or what it does, and a note is edited and saved', async ({ app }) => {
    const { page } = app;
    await page.locator('.tab-btn[data-view="settings"]').click();
    // The expert sections sit in a closed group; open them all.
    await page.evaluate(() => document.querySelectorAll('#settingsBody details').forEach((d) => { d.open = true; }));
    await checkOverview(page);
    await editNotes(page);
  });
});

test.describe('UI 2.0 speaker page: webhook notes', () => {
  test.use({ ui2: true, scenario: mergeScenario(speakersScenario(), { webhooks: { livingRoom: DOC } }), viewport: { width: 1240, height: 1300 } });

  test('the same overview on the Keys and alarms tab', async ({ app }) => {
    const { page } = app;
    await page.locator('#ui2Tabs .ui2-nav-item[data-view="speakers"]').click();
    await page.locator('#ui2SpkAll').click();
    await page.locator(`#view-speakers .spl-open[data-host="${LR.host}"]`).click();
    await page.locator('#ui2SpkTab-keys').click();
    await page.locator('#webhookSection > summary').click();
    await checkOverview(page);
    await editNotes(page);
  });
});

// The screenshots for the pull request, only with E2E_SHOTS: the overview in
// both layouts, with a note being edited.
test.describe('screenshots', () => {
  test.skip(!SHOTS, 'E2E_SHOTS not set');
  test.use({ viewport: { width: 1240, height: 1300 } });

  test.describe('classic', () => {
    test.use({ ui2: false, scenario: { webhooks: { livingRoom: SHOT_DOC } } });
    test('classic layout', async ({ app }) => {
      const { page } = app;
      await page.locator('.tab-btn[data-view="settings"]').click();
      await page.evaluate(() => document.querySelectorAll('#settingsBody details').forEach((d) => { d.open = true; }));
      await rows(page).nth(3).click();
      await expect(page.locator('#webhookNote')).toHaveValue(SHOT_DOC.buttons.preset3.note);
      await page.locator('#webhookSection').screenshot({ path: `${SHOTS}/classic-webhook-overview.png`, animations: 'disabled' });
    });
  });

  test.describe('ui2', () => {
    test.use({ ui2: true, scenario: mergeScenario(speakersScenario(), { webhooks: { livingRoom: SHOT_DOC } }) });
    test('UI 2.0 layout', async ({ app }) => {
      const { page } = app;
      await page.locator('#ui2Tabs .ui2-nav-item[data-view="speakers"]').click();
      await page.locator('#ui2SpkAll').click();
      await page.locator(`#view-speakers .spl-open[data-host="${LR.host}"]`).click();
      await page.locator('#ui2SpkTab-keys').click();
      const later = page.getByRole('button', { name: 'Later' });
      if (await later.isVisible()) await later.click();
      // The key editor's Webhook tab with the note field, key 1.
      await page.locator('#ui2KeyEditor .kae-key[data-slot="1"]').click();
      await page.locator('#ui2KeyEditor').getByRole('tab', { name: en('ui2.speakers.keyEditor.srcWebhook') }).click();
      await page.locator('#kaeWhNote').fill('Tells Home Assistant to dim the lights');
      await page.locator('#ui2KeyEditor').screenshot({ path: `${SHOTS}/ui2-key-editor-note.png`, animations: 'disabled' });
      await page.locator('#webhookSection > summary').click();
      await rows(page).nth(3).click();
      await page.locator('#webhookOverview').evaluate((el) => el.scrollIntoView({ block: 'start' }));
      await page.screenshot({ path: `${SHOTS}/ui2-webhook-overview.png`, animations: 'disabled' });
    });
  });
});
