// A double-click on a button of the setup wizard is one press. Its second click
// lands on the button that took the place of the first one: "Next" becomes
// "Install STR on X", and that becomes the button that installs, with a form
// nobody has seen. The page clock is paused, so every gap is exact.
import { test, expect } from '../fixtures.mjs';
import { runFor, settle } from '../helpers/clock.mjs';
import { settled } from '../helpers/press.mjs';
import { ROSTER, SETUP_CHECK } from '../../testkit/demo-data.mjs';
import { installOutcome } from '../../testkit/scenario.mjs';

const KITCHEN = ROSTER.kitchen;
const SCENARIO = { boxes: ['kitchen'], current: null, playing: {}, installFlow: true, seed: { cachedBoxes: false } };
const GAPS = [0, 120, 300, 600, 700];
const SIZES = [{ width: 1240, height: 740 }, { width: 1000, height: 536 }];

const foot = (page, act) => page.locator(`#w2Foot .w2-act[data-act="${act}"]`);
const install = (page) => page.locator('#setupHeroInstall');

async function toFind(page) {
  await page.locator('#ui2Tabs .ui2-nav-item[data-view="speakers"]').click();
  await page.locator('#ui2SpkSubnav .spa-sub[data-route="add"]').click();
  await page.locator(`#w2FindList input.w2-radio[value="${KITCHEN.host}"]`).check();
  await expect(foot(page, 'next')).not.toHaveAttribute('aria-disabled', 'true');
}

async function toCheck(page) {
  await toFind(page);
  await foot(page, 'next').click();
  await expect(foot(page, 'install')).not.toHaveAttribute('aria-disabled', 'true');
  await settled(page);
}

// at: the middle of the button, where a hand without any scrolling presses.
async function at(loc) {
  await expect(loc).toBeInViewport({ ratio: 0.9 });
  const b = await loc.boundingBox();
  return [b.x + b.width / 2, b.y + b.height / 2];
}

const installs = (mock, times) => mock.expectCalled('InstallSpeaker', { times });

for (const viewport of SIZES) {
  test.describe(`${viewport.width} by ${viewport.height}`, () => {
    test.use({ ui2: true, fakeClock: true, viewport, scenario: SCENARIO });

    for (const gap of GAPS) {
      test(`a double-click on "Install STR on X" opens the form only, ${gap} ms`, async ({ app, mock }) => {
        const { page } = app;
        await toCheck(page);
        await settle(page, 100);
        const [x, y] = await at(foot(page, 'install'));
        await page.mouse.click(x, y);
        await runFor(page, gap);
        await page.mouse.click(x, y);
        await runFor(page, 2000);
        await expect(page.locator('#w2PanelInstall')).toBeVisible();
        await installs(mock, 0);
        // The button was there all along for a screen reader, not locked.
        await expect(install(page)).toBeEnabled();
        await expect(install(page)).not.toHaveAttribute('aria-hidden', /.*/);
        // Meant this time.
        await page.mouse.click(...await at(install(page)));
        await installs(mock, 1);
      });
    }

    test('a burst of five clicks opens the form only', async ({ app, mock }) => {
      const { page } = app;
      await toCheck(page);
      await settle(page, 100);
      await page.mouse.move(...await at(foot(page, 'install')));
      for (let clickCount = 1; clickCount <= 5; clickCount++) {
        await page.mouse.down({ clickCount });
        await page.mouse.up({ clickCount });
        await runFor(page, 300);
      }
      await expect(page.locator('#w2PanelInstall')).toBeVisible();
      await installs(mock, 0);
    });

    test('steady presses every 800 ms do install, once', async ({ app, mock }) => {
      const { page } = app;
      await toCheck(page);
      await settle(page, 100);
      const [x, y] = await at(foot(page, 'install'));
      for (let i = 0; i < 9; i++) {
        await page.mouse.click(x, y);
        await runFor(page, 800);
      }
      await installs(mock, 1);
    });

    for (const off of [60, 90]) {
      test(`a second click ${off} px further on the same button opens the form only`, async ({ app, mock }) => {
        const { page } = app;
        await toCheck(page);
        await settle(page, 100);
        const first = await foot(page, 'install').boundingBox();
        const y = first.y + first.height / 2;
        // Both on the button that installs, which ends at the same edge.
        const x = first.x + first.width - 5;
        await page.mouse.click(x - off, y);
        await runFor(page, 120);
        const now = await install(page).boundingBox();
        expect(x - 1).toBeLessThan(now.x + now.width);
        await page.mouse.click(x - 1, y);
        await runFor(page, 2000);
        await expect(page.locator('#w2PanelInstall')).toBeVisible();
        await installs(mock, 0);
      });
    }

    test('a double-click on "Next" stops at the check', async ({ app, mock }) => {
      const { page } = app;
      await toFind(page);
      await settle(page, 100);
      const [x, y] = await at(foot(page, 'next'));
      await page.mouse.click(x, y);
      // The check is through before the second click comes.
      await expect.poll(async () => { await runFor(page, 50); return foot(page, 'install').getAttribute('aria-disabled'); }).toBe(null);
      await page.mouse.click(x, y);
      await runFor(page, 100);
      await expect(page.locator('#w2PanelCheck')).toBeVisible();
      await expect(page.locator('#w2PanelInstall')).toBeHidden();
      await installs(mock, 0);
    });

    test('a double-click on "Back" goes back one step', async ({ app }) => {
      const { page } = app;
      await toCheck(page);
      await foot(page, 'install').click();
      await settled(page);
      await settle(page, 100);
      const [x, y] = await at(foot(page, 'back'));
      await page.mouse.click(x, y);
      await runFor(page, 200);
      await page.mouse.click(x, y);
      await runFor(page, 100);
      await expect(page.locator('#w2PanelCheck')).toBeVisible();
    });

    test('a quick click at another spot counts at once', async ({ app }) => {
      const { page } = app;
      await toCheck(page);
      await settle(page, 100);
      await page.mouse.click(...await at(foot(page, 'install')));
      await runFor(page, 50);
      await page.mouse.click(...await at(foot(page, 'back')));
      await runFor(page, 50);
      await expect(page.locator('#w2PanelCheck')).toBeVisible();
    });
  });
}

test.describe('the keyboard', () => {
  test.use({ ui2: true, fakeClock: true, scenario: SCENARIO });

  test('a held Enter opens the form only', async ({ app, mock }) => {
    const { page } = app;
    await toCheck(page);
    await settle(page, 100);
    await foot(page, 'install').focus();
    for (let i = 0; i < 30; i++) {
      await page.keyboard.down('Enter');
      await runFor(page, 40);
      // Also with the focus on the new button, where a held key must not act.
      if (i === 2) await install(page).focus();
    }
    await page.keyboard.up('Enter');
    await runFor(page, 2000);
    await installs(mock, 0);
    await install(page).focus();
    await page.keyboard.press('Enter');
    await installs(mock, 1);
  });
});

test.describe('a finger', () => {
  // The real clock: the browser itself counts the taps of a double tap by it.
  test.use({ ui2: true, hasTouch: true, scenario: SCENARIO });

  test('a double tap opens the form only', async ({ app, mock }) => {
    const { page } = app;
    await toCheck(page);
    const [x, y] = await at(foot(page, 'install'));
    await page.touchscreen.tap(x, y);
    await page.touchscreen.tap(x + 15, y - 8);
    await settled(page);
    await expect(page.locator('#w2PanelInstall')).toBeVisible();
    await installs(mock, 0);
    await page.touchscreen.tap(...await at(install(page)));
    await installs(mock, 1);
  });
});

test.describe('the same button with a new meaning', () => {
  const old = { blocked: true, firmware: '9.0.41', model: 'SoundTouch 10', moduleType: 'sm2', variant: 'rhino', source: 'speaker' };
  test.use({ ui2: true, fakeClock: true, scenario: { ...SCENARIO, bindings: { InstallFirmwareGate: { sequence: [{ value: old }, { value: { blocked: false } }] } } } });

  test('a double-click on "Check again" does not install once the firmware is new', async ({ app, mock }) => {
    const { page } = app;
    await toCheck(page);
    await foot(page, 'install').click();
    await expect(page.locator('#setupPrimaryAction [data-hero-gate="firmware-too-old"]')).toBeVisible();
    await settled(page);
    await settle(page, 100);
    const [x, y] = await at(install(page));
    await page.mouse.click(x, y);
    await expect(page.locator('#setupHeroForm')).toBeVisible();
    await runFor(page, 300);
    await page.mouse.click(x, y);
    await runFor(page, 2000);
    await installs(mock, 0);
    await page.mouse.click(...await at(install(page)));
    await installs(mock, 1);
  });
});

test.describe('Update firmware', () => {
  test.use({
    ui2: true,
    fakeClock: true,
    scenario: {
      ...SCENARIO,
      bindings: { GetBoxFirmware: { value: SETUP_CHECK.routeA }, GetFirmwareGuide: { value: SETUP_CHECK.guideOne }, FlashBoseFirmware: { never: true } },
    },
  });

  test('a double-click opens the question and does not answer it', async ({ app, mock }) => {
    const { page } = app;
    await toFind(page);
    await foot(page, 'next').click();
    const flash = page.locator('#w2CheckBody [data-check="flash"]');
    await expect(flash).toBeVisible();
    await settled(page);
    await settle(page, 100);
    await flash.scrollIntoViewIfNeeded();
    const [x, y] = await at(flash);
    // Where the dialog's button falls depends on the window and the language:
    // here it falls right under the pointer.
    await page.locator('#warnConfirm').evaluate((el, p) => Object.assign(el.style, { position: 'fixed', left: `${p.x - 30}px`, top: `${p.y - 15}px`, zIndex: 9999 }), { x, y });
    await page.mouse.click(x, y);
    await expect(page.locator('#warnConfirm')).toBeVisible();
    await runFor(page, 200);
    await page.mouse.click(x, y);
    await runFor(page, 2000);
    await expect(page.locator('#warnModal')).toBeVisible();
    await mock.expectCalled('FlashBoseFirmware', { times: 0 });
    await page.mouse.click(x, y);
    await mock.expectCalled('FlashBoseFirmware', { times: 1 });
  });
});

test.describe('an install that is refused at once', () => {
  test.use({
    ui2: true,
    fakeClock: true,
    scenario: { ...SCENARIO, bindings: { InstallSpeaker: { value: installOutcome({ step: 'ssh', code: 'not-reachable', ok: false, message: 'no answer', log: '', firmware: '27.0.6', model: 'SoundTouch 10' }) } } },
  });

  test('a double-click on Install does not start it a second time', async ({ app, mock }) => {
    const { page } = app;
    await toCheck(page);
    await foot(page, 'install').click();
    await settled(page);
    await settle(page, 100);
    const [x, y] = await at(install(page));
    await page.mouse.click(x, y);
    await expect(page.locator('#w2InstallNote [role="alert"]')).toBeVisible();
    await runFor(page, 200);
    await page.mouse.click(x, y);
    await runFor(page, 2000);
    await installs(mock, 1);
  });
});
