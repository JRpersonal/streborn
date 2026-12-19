// The key editor's Webhook tab on a speaker's Keys and alarms tab in the UI
// 2.0 preview (shell2/speakers/keyeditor.js, keywebhook.js): next to Radio,
// Library and Spotify, the web request a key sends when it is pressed (keys 1
// to 6, the agent's webhook document). Switched on, an address, the method,
// the body (by default the key and the speaker), in addition to the key's
// music or instead of it, a Test the speaker sends, and a save that reads the
// whole document fresh, changes this key's entry and writes it back, so the
// other keys, the thumbs entry and what Home Assistant put there stay. A key
// that sends one says so on its tile. The remote key map below leads here and
// back. The last test checks the classic layout.
//
//   E2E_PORT=4194 npx playwright test specs/desktop-ui2-key-webhook.spec.mjs --project=desktop
//   E2E_SHOTS=<dir> also saves the tab in the dark and the light theme.

import AxeBuilder from '@axe-core/playwright';
import { test, expect } from '../fixtures.mjs';
import { onHost } from '../helpers/mockclient.mjs';
import { en } from '../helpers/i18n.mjs';
import { KILL_ANIM, WCAG_TAGS } from '../helpers/a11y.mjs';
import { PRESETS, PRESETS_ROW2, ROSTER } from '../../testkit/demo-data.mjs';
import { mergeScenario, speakersScenario } from '../../testkit/scenario.mjs';

const SHOTS = process.env.E2E_SHOTS || '';
const LR = ROSTER.livingRoom;
const NAME = LR.friendlyName;
const HA = 'http://192.0.2.5:8123/api/webhook/str-keys';
const FOUR = [...PRESETS.filter((p) => p.slot <= 4), ...PRESETS_ROW2];
// What the speaker keeps before the editor touches it: a request on key 1
// (Home Assistant's), a Wake-on-LAN packet on key 2, AUX and the shared
// thumbs entry from the remote key map.
const KEPT = {
  thumb: { enabled: true, type: 'http', method: 'GET', url: 'http://192.0.2.6/thumb' },
  buttons: {
    preset1: { enabled: true, type: 'http', method: 'POST', url: HA, body: `{"key":"preset1","speaker":"${LR.deviceID}"}`, content_type: 'application/json', mode: 'additional' },
    preset2: { enabled: true, type: 'wol', mac: 'AA:BB:CC:DD:EE:FF' },
    aux: { enabled: true, type: 'http', method: 'GET', url: 'http://192.0.2.7/aux' },
  },
};

const scenario = (patch = {}) => mergeScenario(speakersScenario(), mergeScenario({ presets: { livingRoom: FOUR }, webhooks: { livingRoom: KEPT } }, patch));
const nav = (page, view) => page.locator(`#ui2Tabs .ui2-nav-item[data-view="${view}"]`);
const editor = (page) => page.locator('#ui2KeyEditor');
const key = (page, slot) => editor(page).locator(`.kae-key[data-slot="${slot}"]`);
const result = (page) => page.locator('#kaeResult');
const L = (k, v) => en(`ui2.speakers.keyEditor.${k}`, v);
const kept = (page) => page.evaluate((h) => window.__strMock.state.webhooks[h], LR.host);

async function openKeys(page) {
  await nav(page, 'speakers').click();
  await page.locator('#ui2SpkAll').click();
  await page.locator(`#view-speakers .spl-open[data-host="${LR.host}"]`).click();
  await expect(page.locator('#ui2SpkPageName')).toHaveText(NAME);
  await page.locator('#ui2SpkTab-keys').click();
  await expect(editor(page).getByRole('heading', { name: L('title', { name: NAME }) })).toBeVisible();
}

// openWebhookTab chooses key slot and opens the Webhook tab by keyboard: End
// from the Radio tab, the ARIA tabs pattern.
async function openWebhookTab(page, slot) {
  await key(page, slot).click();
  await editor(page).getByRole('tab', { name: L('srcRadio') }).focus();
  await page.keyboard.press('End');
  const tab = editor(page).getByRole('tab', { name: L('srcWebhook') });
  await expect(tab).toBeFocused();
  await expect(tab).toHaveAttribute('aria-selected', 'true');
  await expect(tab).toHaveAttribute('tabindex', '0');
  await expect(editor(page).getByRole('tab', { name: L('srcRadio') })).toHaveAttribute('tabindex', '-1');
}

test.describe('UI 2.0 key editor, Webhook tab', () => {
  test.use({ ui2: true, scenario: scenario() });

  test('1. sets a key\'s request, tests it from the speaker and saves it into the whole document', async ({ app, mock }) => {
    const { page } = app;
    await openKeys(page);
    // Key 1 carries Home Assistant's request: its tile says so, key 3 does not.
    await expect(key(page, 1)).toContainText(L('whBadge'));
    await expect(key(page, 3)).not.toContainText(L('whBadge'));
    await openWebhookTab(page, 3);
    const panel = editor(page).getByRole('tabpanel');
    await expect(panel).toContainText(L('whIntro', { n: 3, name: NAME }));
    // A new request: switched off, POST, the key and the speaker in the body.
    const on = panel.getByLabel(L('whEnabled', { n: 3 }));
    await expect(on).not.toBeChecked();
    await expect(panel.getByLabel(L('whMethod'))).toHaveValue('POST');
    await expect(panel.getByLabel(L('whBody'))).toHaveValue(`{"key":"preset3","speaker":"${LR.deviceID}"}`);
    await expect(panel.getByLabel(L('whMode', { n: 3 }), { exact: true })).toHaveValue('additional');
    await on.check();
    await panel.getByLabel(L('whUrl')).fill(HA);
    await panel.getByLabel(L('whMode', { n: 3 }), { exact: true }).selectOption('replace');

    await mock.resetCalls();
    await panel.getByRole('button', { name: L('whTestName', { n: 3, name: NAME }) }).click();
    await mock.expectCalled('TestWebhookAction', {
      pred: (c) => onHost(LR.host)(c) && JSON.parse(c.args[2]).url === HA && JSON.parse(c.args[2]).method === 'POST'
        && JSON.parse(c.args[2]).body.includes('"preset3"'),
    });
    await expect(result(page)).toHaveText(L('whTestOk', { name: NAME, status: 200 }));
    await expect(result(page)).toHaveClass(/kae-result--ok/);
    // A test is no save.
    expect(await mock.count('SaveWebhookConfig')).toBe(0);

    await panel.getByRole('button', { name: L('whSaveName', { n: 3, name: NAME }) }).click();
    await expect(result(page)).toHaveText(L('whSaved', { n: 3, name: NAME }));
    await expect(result(page)).toHaveClass(/kae-result--ok/);
    // The speaker got the whole document: key 3's entry, everything else as it was.
    const doc = await kept(page);
    expect(doc.buttons.preset3).toEqual({
      enabled: true, type: 'http', method: 'POST', url: HA, body: `{"key":"preset3","speaker":"${LR.deviceID}"}`, content_type: '', note: '', mode: 'replace',
    });
    expect(doc.buttons.preset1).toEqual(KEPT.buttons.preset1);
    expect(doc.buttons.preset2).toEqual(KEPT.buttons.preset2);
    expect(doc.buttons.aux).toEqual(KEPT.buttons.aux);
    expect(doc.thumb).toEqual(KEPT.thumb);
    await expect(key(page, 3)).toContainText(L('whBadge'));
    await expect(page.locator('#errorModal')).toBeHidden();
  });

  test('2. a save reads the document fresh, so what Home Assistant added meanwhile stays', async ({ app }) => {
    const { page } = app;
    await openKeys(page);
    await openWebhookTab(page, 4);
    // After the editor read the document, an integration put a request on Power.
    await page.evaluate((h) => {
      window.__strMock.state.webhooks[h].buttons.power = { enabled: true, type: 'http', method: 'POST', url: 'http://192.0.2.5:8123/api/webhook/power' };
    }, LR.host);
    const panel = editor(page).getByRole('tabpanel');
    await panel.getByLabel(L('whEnabled', { n: 4 })).check();
    await panel.getByLabel(L('whUrl')).fill(`${HA}/4`);
    await panel.getByLabel(L('whMethod')).selectOption('GET');
    // A GET sends no body: its field goes.
    await expect(panel.getByLabel(L('whBody'))).toBeHidden();
    // Enter in the address field saves.
    await panel.getByLabel(L('whUrl')).press('Enter');
    await expect(result(page)).toHaveText(L('whSaved', { n: 4, name: NAME }));
    const doc = await kept(page);
    expect(doc.buttons.power.url).toBe('http://192.0.2.5:8123/api/webhook/power');
    expect(doc.buttons.preset4).toMatchObject({ enabled: true, method: 'GET', url: `${HA}/4`, body: '', mode: 'additional' });
    expect(doc.buttons.preset1).toEqual(KEPT.buttons.preset1);
  });

  test('3. a request switched on without an address is refused at the field, nothing is written', async ({ app, mock }) => {
    const { page } = app;
    await openKeys(page);
    await openWebhookTab(page, 3);
    const panel = editor(page).getByRole('tabpanel');
    await panel.getByLabel(L('whEnabled', { n: 3 })).check();
    await mock.resetCalls();
    await panel.getByRole('button', { name: L('whSaveName', { n: 3, name: NAME }) }).click();
    await expect(result(page)).toHaveText(L('whUrlRequired'));
    await expect(result(page)).toHaveClass(/kae-result--error/);
    const url = panel.getByLabel(L('whUrl'));
    await expect(url).toBeFocused();
    await expect(url).toHaveAttribute('aria-invalid', 'true');
    await url.fill('homeassistant.local/x');
    await expect(url).not.toHaveAttribute('aria-invalid', /.*/);
    await panel.getByRole('button', { name: L('whTestName', { n: 3, name: NAME }) }).click();
    await expect(result(page)).toHaveText(L('whUrlScheme'));
    expect(await mock.count('SaveWebhookConfig')).toBe(0);
    expect(await mock.count('TestWebhookAction')).toBe(0);
  });

  test('4. switching a key\'s request off keeps the address and takes the tag off the key', async ({ app }) => {
    const { page } = app;
    await openKeys(page);
    await openWebhookTab(page, 1);
    const panel = editor(page).getByRole('tabpanel');
    await expect(panel.getByLabel(L('whUrl'))).toHaveValue(HA);
    await panel.getByLabel(L('whEnabled', { n: 1 })).uncheck();
    await panel.getByRole('button', { name: L('whSaveName', { n: 1, name: NAME }) }).click();
    await expect(result(page)).toHaveText(L('whSavedOff', { n: 1, name: NAME }));
    await expect(key(page, 1)).not.toContainText(L('whBadge'));
    const doc = await kept(page);
    expect(doc.buttons.preset1).toEqual({ ...KEPT.buttons.preset1, enabled: false, note: '' });
  });

  test('5. a key pressed twice and a Wake-on-LAN key say where their webhook is, and lead there', async ({ app }) => {
    const { page } = app;
    await openKeys(page);
    await openWebhookTab(page, 7);
    const panel = editor(page).getByRole('tabpanel');
    await expect(panel).toContainText(L('whRowTwo'));
    await expect(panel.getByLabel(L('whUrl'))).toHaveCount(0);
    await key(page, 2).click();
    await expect(panel).toContainText(L('whOtherWol', { n: 2 }));
    await expect(panel.getByLabel(L('whUrl'))).toHaveCount(0);
    await panel.getByRole('button', { name: L('whMoreBtn') }).click();
    const section = page.locator('#webhookSection');
    await expect(section).toHaveAttribute('open', '');
    await expect(section.locator(':scope > summary')).toBeFocused();
  });

  test('6. the remote key map leads to the Webhook tab, and its own save keeps the editor\'s', async ({ app }) => {
    const { page } = app;
    await openKeys(page);
    // The editor saves key 3 first.
    await openWebhookTab(page, 3);
    const panel = editor(page).getByRole('tabpanel');
    await panel.getByLabel(L('whEnabled', { n: 3 })).check();
    await panel.getByLabel(L('whUrl')).fill(HA);
    await panel.getByRole('button', { name: L('whSaveName', { n: 3, name: NAME }) }).click();
    await expect(result(page)).toHaveText(L('whSaved', { n: 3, name: NAME }));
    // The remote key map below, read before that save, changes AUX only.
    const section = page.locator('#webhookSection');
    await section.locator(':scope > summary').click();
    await page.locator('#webhookTarget').selectOption('aux');
    await page.locator('#webhookUrl').fill('http://192.0.2.7/aux2');
    await page.locator('#webhookSaveBtn').click();
    await expect.poll(async () => (await kept(page)).buttons.aux.url).toBe('http://192.0.2.7/aux2');
    const doc = await kept(page);
    expect(doc.buttons.preset3).toMatchObject({ enabled: true, url: HA });
    expect(doc.buttons.preset1).toEqual(KEPT.buttons.preset1);
    // Its line leads to the editor's Webhook tab.
    await section.getByRole('button', { name: en('ui2.speakers.speaker.keyMapToEditorBtn') }).click();
    const tab = editor(page).getByRole('tab', { name: L('srcWebhook') });
    await expect(tab).toBeFocused();
    await expect(tab).toHaveAttribute('aria-selected', 'true');
  });

  test('6b. a key\'s note is written in the editor, kept with the request and shown on the key\'s tag', async ({ app }) => {
    const { page } = app;
    await openKeys(page);
    await openWebhookTab(page, 3);
    const panel = editor(page).getByRole('tabpanel');
    await panel.getByLabel(L('whEnabled', { n: 3 })).check();
    await panel.getByLabel(L('whUrl')).fill('http://192.0.2.8/lamp/on');
    const note = panel.getByLabel(en('settingsView.webhookNoteLabel'));
    await expect(note).toHaveAttribute('maxlength', '120');
    await note.fill('Living-room <b>lamp</b> on');
    await panel.getByRole('button', { name: L('whSaveName', { n: 3, name: NAME }) }).click();
    await expect(result(page)).toHaveText(L('whSaved', { n: 3, name: NAME }));
    // Saved as plain text; the tag on the key says it, the tag on key 1
    // (Home Assistant's, no note) gives the automatic description.
    expect((await kept(page)).buttons.preset3.note).toBe('Living-room blamp/b on');
    await expect(key(page, 3).locator('.kae-key-badge')).toHaveAttribute('title', 'Living-room blamp/b on');
    await expect(key(page, 1).locator('.kae-key-badge')).toHaveAttribute('title', en('settingsView.webhookAutoHa'));
    // Back on the key, the form shows the note again.
    await key(page, 1).click();
    await key(page, 3).click();
    await expect(panel.getByLabel(en('settingsView.webhookNoteLabel'))).toHaveValue('Living-room blamp/b on');
  });

  for (const theme of ['dark', 'light']) {
    test.describe(`${theme} theme`, () => {
      // Tall enough for the whole editor above the player bar (the shots).
      test.use({ theme, viewport: { width: 1240, height: 1300 } });

      test(`7. the Webhook tab passes the WCAG scan (${theme})`, async ({ app }) => {
        const { page } = app;
        await openKeys(page);
        await openWebhookTab(page, 1);
        await page.addStyleTag({ content: KILL_ANIM });
        const res = await new AxeBuilder({ page }).withTags(WCAG_TAGS).include('#ui2KeyEditor').analyze();
        expect(res.violations.map((v) => `${v.id}: ${v.nodes.map((x) => x.target.join(' ')).join(', ')}`)).toEqual([]);
        if (SHOTS) {
          await page.evaluate(() => document.activeElement && document.activeElement.blur());
          await editor(page).screenshot({ path: `${SHOTS}/ui2-key-webhook-${theme}.png`, animations: 'disabled' });
        }
      });
    });
  }
});

test.describe('the classic layout', () => {
  test.use({ ui2: false });

  test('8. keeps the remote key map as it is, without the key editor\'s line', async ({ app }) => {
    const { page } = app;
    await expect(page.locator('#ui2KeyEditor')).toHaveCount(0);
    await page.locator('.tab-btn[data-view="settings"]').click();
    await expect(page.locator('#webhookSection')).toHaveCount(1);
    await expect(page.locator('.sps-keymap-editor')).toHaveCount(0);
  });
});
