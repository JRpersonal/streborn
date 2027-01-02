// The UI 2.0 page for one speaker (#1287, phase 3; shell2/speakers/speaker.js):
// the six tabs hold the classic Speaker settings, every control of it in a
// fixed tab (rule 4, "nothing disappears"), the confirmations name the
// speaker (rule 1), a speaker that does not answer explains itself in the
// open tab (rule 3), and the classic layout is unchanged.
//
// CONTROLS below is the checklist made from views/settings/*: every control
// of today's Speaker settings and the tab it lives on now. A control the
// demo speaker renders always is checked visible on its tab and hidden on
// the others; the ones that appear only in a state (an update ready, a home
// theater, SSH open, ...) are checked for their tab wherever they render.
//
//   E2E_PORT=4183 npx playwright test specs/desktop-ui2-speakers-page.spec.mjs

import { test, expect } from '../fixtures.mjs';
import { DEMO, ROSTER } from '../../testkit/demo-data.mjs';
import { mergeScenario, speakersScenario } from '../../testkit/scenario.mjs';
import { onHost } from '../helpers/mockclient.mjs';

const LR = ROSTER.livingRoom;
const BR = ROSTER.bedroom;
const OLD = ROSTER.oldAgent;
const OFFICE = ROSTER.office;
const NURSERY = ROSTER.nursery;
const TL = ROSTER.terraceLeft;
const TR = ROSTER.terraceRight;

const TAB_NAME = { overview: 'Overview', sound: 'Sound', display: 'Display', network: 'Network', keys: 'Keys and alarms', maintenance: 'Maintenance' };

// tab -> { shown: always on screen on that tab, placed: rendered in some
// state only, or folded inside an expert section }
const CONTROLS = {
  overview: {
    shown: ['#stickInfoBody', '#boxNameInput', '#boxNameToggle', '#boxNameSave', '#boxLangSelect', '#boxLangSave',
      '#phoneUrlCopy', '#phoneQrImg', '#ui2SpkTech > summary'],
    placed: ['.sources-grid', '.sps-to-tab', '#stickInfoStickRow', '#stickInfoUpdateBtn', '#settingsUpdateAllBtn', '#securityRebootBtn', '#fwUpdateBtn', '#phoneHowto', '#phoneUrlSwap'],
  },
  sound: {
    shown: ['#boxVolume', '#boxBass', '#boxBassReset', '#resumeOnPowerOn', '#resumeOnPowerOff'],
    placed: ['#boxStartVolMark', '#boxStartVolOn', '#boxBalanceSlider', '#boxBalanceCentre', '#boxLevelCentre', '#boxLevelSurround',
      '#batteryToneOn', '#batteryToneOff', '#airplayOptOn', '#airplayOptOff',
      '#announceText', '#announceLang', '#announceTranslate', '#announceSend', '#announceVolume', '#announceCopy'],
  },
  // What the speaker's own display shows (Jens, 2026-12-06: it had hidden
  // under Sound). The Living Room is a SoundTouch 20, which has a display.
  display: {
    shown: ['#boxClockOn', '#boxClockOff', '#boxClockFormat', '#displayTrackOn', '#displayTrackOff'],
    placed: ['#displayTrackModeArtist', '#displayTrackModeTitle', '#displayTrackModeBoth', '#displayClockOn', '#displayClockOff',
      '#displayMsgOn', '#displayMsgOff', '#displaySplashOn', '#displaySplashOff', '#displayNoticesOn', '#displayNoticesOff',
      '#arcadeOpenThread'],
  },
  network: {
    shown: ['#wlanSwitchToggle', '#appRegionSelect', '#appRegionSave', '#wlanStoredList', '#musicLibList'],
    placed: ['#boxWlanSelect', '#boxWlanRefresh', '#boxWlanSSID', '#boxWlanHidden', '#boxWlanPass', '#boxWlanShowPass',
      '#boxWlanForgetOthers', '#boxWlanSave', '#wlanForgetOthersBtn', '#wlanCopyBtn', '#usServicesMovedLink'],
  },
  keys: {
    shown: ['#boxSyncPresetsBtn', '#folderKeysFromTopOn', '#folderKeysFromTopOff', '#webhookSection > summary', '#alarmsSection', '#sleepTimerSection'],
    placed: ['#webhookKeyMap', '#webhookTarget', '#webhookMode', '#keyActionSelect', '#webhookType', '#webhookUrl',
      '#webhookMethod', '#webhookBody', '#webhookMac', '#webhookUdpHost', '#webhookUdpPort', '#webhookUdpEnc',
      '#webhookUdpPayload', '#webhookOn', '#webhookOff', '#webhookTestBtn', '#webhookSaveBtn', '#webhookHaGuideBtn',
      '#urlPresetSlot', '#urlPresetName', '#urlPresetUrl', '#urlPresetSaveBtn',
      '#voiceGuideBtn'],
  },
  maintenance: {
    shown: ['#boxIdentifyBtn', '#boxSaveLogsBtn', '#boxEmailSupportBtn', '#boxRebootBtn', '#boxTrueFactoryResetBtn',
      '#boxRemoveSTRBtn', '#backupExportBtn', '#backupImportBtn'],
    placed: ['#boxRemoveConflictBtn', '#sshOn', '#sshOff', '#foreignList', '#boxRestoreXml', '#boxRestoreBtn'],
  },
};
// Every section on the page: 33 of the 34 of the classic view (the syncKeys
// expert section empties into the page's hwKeys card and goes) and the
// page's own two cards. Library keys from track 1 (#2488), the alarm clock
// (#2090), the Portable's battery (#2165) and the sleep timer are the newest.
const ALL_SECTIONS = 36;

const nav = (page, view) => page.locator(`#ui2Tabs .ui2-nav-item[data-view="${view}"]`);
const tab = (page, key) => page.locator(`#ui2SpkTab-${key}`);
const pick = (page, host) => page.locator(`#ui2SpkLists .ui2-spk-pick[data-host="${host}"]`);

async function openSpeaker(page, host, name) {
  await nav(page, 'speakers').click();
  await page.locator('#ui2SpkAll').click();
  await page.locator(`#view-speakers .spl-open[data-host="${host}"]`).click();
  await expect(page.locator('#ui2SpkPageName')).toHaveText(name);
}

// tabOf is the tab whose wrapper holds the first match of sel ('' if none).
const tabOf = (page, sel) => page.locator(sel).first().evaluate((el) => {
  const w = el.closest('.sps-sec[data-ui2-tab]');
  return w ? w.dataset.ui2Tab : '';
});

test.describe('UI 2.0 one speaker page', () => {
  test.use({ ui2: true, scenario: speakersScenario() });

  test('1. every classic control has its tab, and each tab shows only its own', async ({ app }) => {
    const { page } = app;
    await openSpeaker(page, LR.host, LR.friendlyName);
    await expect(page.locator('#ui2SpkPanels .sps-sec')).toHaveCount(6);
    // Three of them sit one level down, inside the "About this speaker" card,
    // and three in the "Technical details" fold.
    await expect(page.locator('#ui2SpkPanels .sps-sec .settings-section[data-ui2-sec]')).toHaveCount(ALL_SECTIONS);
    await expect(page.locator('#ui2SpkPanels .sps-sec > .sps-about > .settings-section[data-ui2-sec]')).toHaveCount(3);
    await expect(page.locator('#ui2SpkTech > .sps-tech-body > .settings-section[data-ui2-sec]')).toHaveCount(3);
    // The accordion groups are gone in the preview; the tabs replace them.
    await expect(page.locator('#settingsBody details.settings-group')).toHaveCount(0);
    for (const [key, { shown, placed }] of Object.entries(CONTROLS)) {
      await tab(page, key).click();
      await expect(tab(page, key)).toHaveAttribute('aria-selected', 'true');
      const panel = page.getByRole('tabpanel', { name: TAB_NAME[key] });
      await expect(panel).toBeVisible();
      for (const sel of shown) {
        await expect(panel.locator(sel).first(), `${sel} on ${key}`).toBeVisible();
        expect(await tabOf(page, sel), sel).toBe(key);
      }
      for (const sel of placed) {
        if (await page.locator(sel).count()) expect(await tabOf(page, sel), sel).toBe(key);
      }
      // The other tabs' controls are out of sight.
      for (const [other, c] of Object.entries(CONTROLS)) {
        if (other !== key) await expect(page.locator(c.shown[0]).first(), `${c.shown[0]} on ${key}`).toBeHidden();
      }
    }
  });

  test('2. the head says which speaker, its state and what it plays; the list refresh moved into it', async ({ app }) => {
    const { page } = app;
    await openSpeaker(page, LR.host, LR.friendlyName);
    await expect(page.locator('#ui2SpkPageState .u-pill')).toHaveText('Playing');
    await expect(page.locator('#ui2SpkPageActions #settingsRefreshBtn')).toBeVisible();
    await expect(page.locator('#ui2SpkPageActions #settingsRefreshBtn')).toHaveAccessibleName('Search speaker list again');
    // The classic title and dropdown are the page head's and the sidebar's job.
    await expect(page.locator('#view-settings > h2')).toBeHidden();
    await expect(page.locator('#settingsBoxSelect')).toBeHidden();
    await openSpeaker(page, OLD.host, OLD.friendlyName);
    await expect(page.locator('#ui2SpkPageState [data-chip="update"]')).toBeVisible();
    // Update ready: the update sits in the Overview's STR card, named for the speaker.
    await expect(page.getByRole('tabpanel', { name: 'Overview' }).locator('#stickInfoUpdateBtn')).toBeVisible();
    await expect(page.locator('#stickInfoBody')).toContainText(OLD.friendlyName);
  });

  test('3. the technical details are folded away; the Network summary in them leads to the Network tab', async ({ app }) => {
    const { page } = app;
    await openSpeaker(page, LR.host, LR.friendlyName);
    const card = page.locator('[data-ui2-sec="netSummary"]');
    for (const sec of ['speakerInfo', 'netSummary', 'sources']) await expect(page.locator(`[data-ui2-sec="${sec}"]`), sec).toBeHidden();
    // What one sets on this page is in sight without opening anything.
    for (const id of ['boxNameInput', 'boxLangSelect']) await expect(page.locator(`#${id}`)).toBeVisible();
    await page.locator('#ui2SpkTech > summary').click();
    for (const sec of ['speakerInfo', 'netSummary', 'sources']) await expect(page.locator(`[data-ui2-sec="${sec}"]`), sec).toBeVisible();
    // A reload of the settings (here: another speaker) leaves the fold open.
    await pick(page, BR.host).click();
    await expect(page.locator('#ui2SpkPageName')).toHaveText(BR.friendlyName);
    await expect(card).toBeVisible();
    await pick(page, LR.host).click();
    await expect(page.locator('#ui2SpkPageName')).toHaveText(LR.friendlyName);
    await expect(card).toBeVisible();
    await card.getByRole('button', { name: 'Network details' }).click();
    await expect(tab(page, 'network')).toHaveAttribute('aria-selected', 'true');
    await expect(tab(page, 'network')).toBeFocused();
    await expect(page.locator('#wlanSwitchToggle')).toBeVisible();
  });

  test('4. restart, factory reset and remove STR ask first and name the speaker', async ({ app, mock }) => {
    const { page } = app;
    await openSpeaker(page, LR.host, LR.friendlyName);
    await tab(page, 'maintenance').click();
    await mock.resetCalls();
    for (const id of ['boxRebootBtn', 'boxTrueFactoryResetBtn', 'boxRemoveSTRBtn']) {
      await page.locator(`#${id}`).click();
      await expect(page.locator('#warnModal')).toBeVisible();
      await expect(page.locator('#warnModal .warn-title')).toContainText(`${LR.friendlyName}: `);
      await page.locator('#warnCancel').click();
      await expect(page.locator('#warnModal')).toBeHidden();
    }
    for (const b of ['RebootBox', 'RestartSpeaker', 'TrueFactoryReset', 'UninstallSTR']) expect(await mock.count(b), b).toBe(0);
    // Confirmed, the restart goes to this speaker and nowhere else, through
    // the chassis-aware restart (restartspeaker.js).
    await page.locator('#boxRebootBtn').click();
    await page.locator('#warnConfirm').click();
    await mock.expectCalled('RestartSpeaker', { pred: onHost(LR.host) });
    expect(await mock.count('RebootBox')).toBe(0);
  });

  // The fold must never hide something that needs the owner (#1278).
  test.describe('a speaker with old Bose firmware and a stick still in it', () => {
    test.use({
      scenario: mergeScenario(speakersScenario(), {
        bindings: { BoxSettings: { byHost: { [LR.host]: { value: { ...DEMO.settings, info: { ...DEMO.settings.info, name: LR.friendlyName, type: 'SoundTouch 20', version: '14.0.33.32614' } } } } } },
        routes: { '/api/stick/status': { status: 200, body: { mounted: true, version: 'v1.0.19' } } },
      }),
    });

    test('14. both stay in sight with the fold closed', async ({ app }) => {
      const { page } = app;
      await openSpeaker(page, LR.host, LR.friendlyName);
      await expect(page.locator('#ui2SpkTech')).not.toHaveAttribute('open');
      await expect(page.locator('#fwUpdateBanner')).toBeVisible();
      await expect(page.locator('#fwUpdateBtn')).toBeVisible();
      await expect(page.locator('#stickInfoStickRow')).toBeVisible();
      await expect(page.locator('#ui2SpkTech .sources-grid')).toBeHidden();
      if (process.env.STR_SHOT) await page.screenshot({ path: process.env.STR_SHOT });
    });
  });

  // #2829: the Bose settings the install saved can go back with the removal.
  test.describe('a speaker whose Bose settings were saved before the install', () => {
    const removed = { step: 'done', ok: true, removedFiles: ['/mnt/nv/streborn'], boseRestore: 'done' };
    test.use({
      scenario: mergeScenario(speakersScenario(), {
        bindings: {
          BoseBackupFor: { value: { found: true, savedAt: '2026-10-04T10:00:00Z' } },
          UninstallSTR: { value: { ...removed, boseRestore: '' } },
          UninstallSTRRestoreBose: { value: removed },
        },
      }),
    });

    test('12. Remove STR offers to put them back, unticked, and does it only when ticked', async ({ app, mock }) => {
      const { page } = app;
      await openSpeaker(page, LR.host, LR.friendlyName);
      await tab(page, 'maintenance').click();
      await page.locator('#boxRemoveSTRBtn').click();
      const box = page.locator('#removeSTRRestoreBose');
      await expect(box).toBeVisible();
      await expect(box).not.toBeChecked();
      if (process.env.STR_SHOT) await page.screenshot({ path: process.env.STR_SHOT });
      await box.check();
      await page.locator('#warnConfirm').click();
      await mock.expectCalled('UninstallSTRRestoreBose', { pred: onHost(LR.host) });
      expect(await mock.count('UninstallSTR')).toBe(0);
      await expect(page.locator('#settingsRemovedBose')).toContainText('are back on it');
    });

    test('13. left unticked, the removal is the plain one', async ({ app, mock }) => {
      const { page } = app;
      await openSpeaker(page, LR.host, LR.friendlyName);
      await tab(page, 'maintenance').click();
      await page.locator('#boxRemoveSTRBtn').click();
      await expect(page.locator('#removeSTRRestoreBose')).toBeVisible();
      await page.locator('#warnConfirm').click();
      await mock.expectCalled('UninstallSTR', { pred: onHost(LR.host) });
      expect(await mock.count('UninstallSTRRestoreBose')).toBe(0);
      await expect(page.locator('#settingsRemovedBose')).toHaveCount(0);
    });
  });

  test.describe('a speaker a full restart can leave dark', () => {
    test.use({
      scenario: mergeScenario(speakersScenario(), {
        bindings: {
          SpeakerRestartPlan: { value: { mode: 'agent', battery: false, fallback: false } },
          RestartSpeaker: { value: { mode: 'agent', battery: false, fallback: false } },
        },
      }),
    });

    test('11. Restart says first and after that only ST Reborn restarts, and how to restart it fully', async ({ app, mock }) => {
      const { page } = app;
      await openSpeaker(page, LR.host, LR.friendlyName);
      await tab(page, 'maintenance').click();
      await page.locator('#boxRebootBtn').click();
      await expect(page.locator('#warnModal')).toBeVisible();
      await expect(page.locator('#warnModal')).toContainText('only ST Reborn restarts');
      await expect(page.locator('#warnModal')).toContainText('unplug the speaker for ten seconds');
      await page.locator('#warnConfirm').click();
      await mock.expectCalled('RestartSpeaker', { pred: onHost(LR.host) });
      await expect(page.locator('#toast')).toContainText(`Only ST Reborn is restarting on ${LR.friendlyName}`);
      expect(await mock.count('RebootBox')).toBe(0);
    });
  });

  // The flows that end in a restart do not restart such a speaker by
  // software either (2026-12-10): they do their part and ask the owner to
  // unplug it.
  test.describe('a flow that ends in a restart, on a speaker a full restart can leave dark', () => {
    test.use({
      scenario: mergeScenario(speakersScenario(), {
        boxPatches: { livingRoom: { conflictingMod: 'OpenCloudTouch' } },
        bindings: {
          SpeakerRestartPlan: { value: { mode: 'agent', battery: false, fallback: false } },
          RemoveConflictingMod: { value: JSON.stringify({ removed: ['/mnt/nv/opencloudtouch'] }) },
          GetAirplayOpt: { value: { supported: true, enabled: true } },
          SetAirplayOpt: { value: { ok: true, enabled: false, rebooting: false, unplug: true, battery: true } },
        },
      }),
    });

    test('13. the AirPlay optimization saves without a restart question and says how to restart a Portable', async ({ app, mock }) => {
      const { page } = app;
      await openSpeaker(page, LR.host, LR.friendlyName);
      await tab(page, 'sound').click();
      await mock.resetCalls();
      await page.locator('#airplayOptOff').click();
      await mock.expectCalled('SetAirplayOpt', { pred: onHost(LR.host) });
      await expect(page.locator('#warnModal')).toBeHidden();
      await expect(page.locator('#toast')).toContainText('applies the setting only after a restart');
      await expect(page.locator('#toast')).toContainText('hold AUX for about ten seconds');
      expect(await mock.count('RebootBox')).toBe(0);
    });

    test('12. the rival-tool cleanup asks no restart and says to unplug the speaker', async ({ app, mock }) => {
      const { page } = app;
      await openSpeaker(page, LR.host, LR.friendlyName);
      await tab(page, 'maintenance').click();
      await mock.resetCalls();
      await page.locator('#boxRemoveConflictBtn').click();
      await expect(page.locator('#warnModal')).toBeVisible();
      await page.locator('#warnConfirm').click();
      await mock.expectCalled('RemoveConflictingMod', { pred: onHost(LR.host) });
      await mock.expectCalled('SpeakerRestartPlan', { pred: onHost(LR.host) });
      await expect(page.locator('#toast')).toContainText(`unplug ${LR.friendlyName} for about ten seconds`);
      // No second question: the restart is the owner's.
      await expect(page.locator('#warnModal')).toBeHidden();
      expect(await mock.count('RebootBox')).toBe(0);
      expect(await mock.count('RestartSpeaker')).toBe(0);
    });
  });

  test('5. the tab stays when the sidebar moves the page to another speaker', async ({ app, mock }) => {
    const { page } = app;
    await openSpeaker(page, LR.host, LR.friendlyName);
    await tab(page, 'sound').click();
    await mock.resetCalls();
    await pick(page, BR.host).click();
    await expect(page.locator('#ui2SpkPageName')).toHaveText(BR.friendlyName);
    await expect(tab(page, 'sound')).toHaveAttribute('aria-selected', 'true');
    await expect(page.locator('#boxNameInput')).toHaveValue(BR.friendlyName);
    await expect(page.getByRole('tabpanel', { name: 'Sound' }).locator('#boxVolume')).toBeVisible();
    await expect(page.locator('#boxVolume')).toHaveValue('18');
    await page.locator('#boxBassReset').click();
    await mock.expectCalled('SetBoxBass', { pred: onHost(BR.host) });
  });

  test.describe('a speaker that does not answer', () => {
    // Nor does it answer a status question: an answer would prove it is back.
    const down = { byHost: { [OFFICE.host]: { error: 'down' } } };
    test.use({ scenario: mergeScenario(speakersScenario(), { bindings: { BoxSettings: down, Status: down } }) });

    test('6. explains itself in the open tab, with nothing of the previous speaker left', async ({ app }) => {
      const { page } = app;
      await openSpeaker(page, LR.host, LR.friendlyName);
      await tab(page, 'network').click();
      await expect(page.locator('#wlanSwitchToggle')).toBeVisible();
      await openSpeaker(page, OFFICE.host, OFFICE.friendlyName);
      await expect(page.locator('#ui2SpkPageState .u-pill')).toHaveText('Offline');
      await expect(tab(page, 'network')).toHaveAttribute('aria-selected', 'true');
      const panel = page.getByRole('tabpanel', { name: 'Network' });
      await expect(panel.locator('#settingsBody .reconnect-banner')).toBeVisible();
      await expect(page.locator('#settingsBody .settings-section')).toHaveCount(0);
      // The same explanation on every tab: it is not a section of one.
      await tab(page, 'overview').click();
      await expect(page.getByRole('tabpanel', { name: 'Overview' }).locator('.reconnect-banner')).toBeVisible();
    });
  });

  test('7. a speaker starting up says so in its head', async ({ app }) => {
    const { page } = app;
    await openSpeaker(page, NURSERY.host, NURSERY.friendlyName);
    await expect(page.locator('#ui2SpkPageState .u-pill')).toHaveText('STR starting');
  });

  test('9. both halves of a stereo pair have their page; the restart names the half', async ({ app, mock }) => {
    const { page } = app;
    // The pair's card opens its main speaker, which leads to the other half.
    await openSpeaker(page, TL.host, TL.friendlyName);
    const other = page.getByRole('button', { name: `Open the other half: ${TR.friendlyName}` });
    await other.click();
    await expect(page.locator('#ui2SpkPageName')).toHaveText(TR.friendlyName);
    await expect(page.locator('#boxNameInput')).toHaveValue(TR.friendlyName);
    await expect(page.getByRole('button', { name: `Open the other half: ${TL.friendlyName}` })).toBeVisible();
    await tab(page, 'maintenance').click();
    await mock.resetCalls();
    await page.locator('#boxRebootBtn').click();
    await expect(page.locator('#warnModal .warn-title')).toContainText(`${TR.friendlyName}: `);
    await page.locator('#warnConfirm').click();
    await mock.expectCalled('RestartSpeaker', { pred: onHost(TR.host) });
    expect(await mock.count('RestartSpeaker', (c) => c.args[0] !== TR.host)).toBe(0);
    // A speaker outside a pair has no such way.
    await openSpeaker(page, LR.host, LR.friendlyName);
    await expect(page.locator('#ui2SpkPageHalf')).toBeHidden();
  });
});

test.describe('classic Speaker settings with the phase 3 network', () => {
  test.use({ ui2: false, scenario: speakersScenario() });

  test('8. is unchanged: the groups, the title, the dropdown, no tabs', async ({ app, mock }) => {
    const { page } = app;
    await page.locator('.tab-btn[data-view="settings"]').click();
    await expect(page.locator('#view-settings > h2')).toBeVisible();
    await expect(page.locator('#settingsBoxSelect')).toBeVisible();
    await expect(page.locator('.settings-box-switcher #settingsRefreshBtn')).toBeVisible();
    await expect(page.locator('#view-settings > #settingsBody > details.settings-group').first()).toBeVisible();
    for (const id of ['ui2SpkPanels', 'ui2SpkPage']) await expect(page.locator(`#${id}`)).toHaveCount(0);
    await expect(page.locator('#settingsBody .sps-sec, #settingsBody .sps-own')).toHaveCount(0);
    // The repair button sits in its own expert section of the Advanced group,
    // no longer in the Actions grid.
    await expect(page.locator('details.settings-group details[data-ui2-sec="syncKeys"] #boxSyncPresetsBtn')).toHaveCount(1);
    await expect(page.locator('.actions-grid #boxSyncPresetsBtn')).toHaveCount(0);
    // Restart asks with its classic title.
    const group = page.locator('#settingsBody details.settings-group').filter({ has: page.locator('#boxRebootBtn') });
    await group.locator('summary').click();
    await page.locator('#boxRebootBtn').click();
    await expect(page.locator('#warnModal .warn-title')).not.toContainText(`${LR.friendlyName}:`);
    await page.locator('#warnCancel').click();
    expect(await mock.count('RebootBox')).toBe(0);
    expect(await mock.count('RestartSpeaker')).toBe(0);
  });

  test('10. the preview switched on late sorts the open settings into the tabs', async ({ app }) => {
    const { page } = app;
    await page.locator('.tab-btn[data-view="settings"]').click();
    await expect(page.locator('#view-settings > #settingsBody > details.settings-group').first()).toBeVisible();
    // The storage that holds the preview switch answers only now (a late
    // WebView restore): the next list refresh mounts the shell around the
    // settings that are already on screen.
    await page.evaluate(() => localStorage.setItem('str.ui2Preview', '1'));
    // The Music view's refresh (out of sight here) runs that list refresh.
    await page.locator('#refreshBtn').evaluate((b) => b.click());
    await expect(page.locator('#ui2SpkTabs')).toBeVisible();
    await expect(page.locator('#settingsBody details.settings-group')).toHaveCount(0);
    await expect(page.locator('#ui2SpkPanels .sps-sec')).toHaveCount(6);
    await expect(page.getByRole('tabpanel', { name: 'Overview' }).locator('#boxNameInput')).toBeVisible();
    await expect(page.locator('#boxRebootBtn')).toBeHidden();
    await page.locator('#ui2SpkTab-maintenance').click();
    await expect(page.getByRole('tabpanel', { name: 'Maintenance' }).locator('#boxRebootBtn')).toBeVisible();
    await expect(page.locator('#boxNameInput')).toBeHidden();
  });
});
