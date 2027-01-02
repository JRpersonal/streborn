// The marks of a group (discussion #2796): the crown of the main speaker is
// larger than the text beside it and in the accent everywhere, its words open
// on a tap too, and "Fixed group" is quiet words instead of an outlined pill
// that looks like a button.
//
//   E2E_PORT=4461 npx playwright test specs/desktop-group-marks.spec.mjs --project=desktop
//   E2E_SHOTS=<dir> adds pictures of the whole page.

import { test, expect } from '../fixtures.mjs';
import { noHorizontalOverflow } from '../helpers/layout.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';
import { speakersScenario } from '../../testkit/scenario.mjs';

const SHOTS = process.env.E2E_SHOTS;
const LR = ROSTER.livingRoom;
const BR = { ...ROSTER.bedroom, friendlyName: 'Bedroom upstairs next to the big wardrobe' };
const ZONE = {
  master: LR.deviceID,
  senderIP: LR.host,
  permanent: true,
  members: [{ deviceID: LR.deviceID, ip: LR.host }, { deviceID: BR.deviceID, ip: BR.host }],
};
// A fixed group that plays (Living Room) next to the stored one of the
// Speakers fixture (Dining room), which is idle.
const base = speakersScenario();
const scenario = {
  ...base,
  boxes: base.boxes.map((b) => (b === 'bedroom' || b.host === BR.host ? BR : b)),
  zones: { ...base.zones, [LR.host]: ZONE, [BR.host]: ZONE },
};

const look = (loc) => loc.evaluate((el) => {
  const s = getComputedStyle(el);
  return { color: s.color, border: s.borderTopColor, w: el.getBoundingClientRect().width, font: parseFloat(getComputedStyle(el.parentElement).fontSize) };
});
const token = (page, name) => page.evaluate((n) => {
  const i = document.createElement('i');
  i.style.color = `var(${n})`;
  document.getElementById('ui2Shell').appendChild(i);
  const c = getComputedStyle(i).color;
  i.remove();
  return c;
}, name);

async function openSpeakers(page, route) {
  await page.locator('#ui2Tabs .ui2-nav-item[data-view="speakers"]').click();
  await page.locator(`#ui2SpkSubnav .spa-sub[data-route="${route}"]`).click();
}
const fixedCard = (page) => page.locator('#view-multiroom .ui2-grp-sec[data-sec="fixed"] .ui2-grp-card[data-kind="zone"]');

for (const theme of ['dark', 'light']) {
  for (const appLocale of ['en', 'ar', 'fi']) {
    test.describe(`${theme} ${appLocale}`, () => {
      test.use({ ui2: true, theme, appLocale, scenario });

      test('crown in the accent, "Fixed group" without an outline, nothing cut off', async ({ app }) => {
        const { page } = app;
        await openSpeakers(page, 'groups');
        const card = fixedCard(page);
        await expect(card).toHaveCount(1);
        const accent = await token(page, '--u-accent');
        const muted = await token(page, '--u-muted');
        for (const crown of [card.locator('.box-group-master svg'), page.locator('#ui2SpkLists .ui2-spk-main svg').first()]) {
          const c = await look(crown);
          expect(c.color).toBe(accent);
          expect(c.w).toBeGreaterThanOrEqual(c.font + 2);
        }
        // "Main:" stands apart from the speaker's name, in its size.
        const word = await card.locator('.box-group-master').evaluate((el) => [getComputedStyle(el, '::after').content, getComputedStyle(el).fontSize, getComputedStyle(el.parentElement).fontSize]);
        expect(word[0]).toBe('":"');
        expect(word[1]).toBe(word[2]);
        const fixed = card.locator('.u-pill').first();
        expect(await look(fixed)).toMatchObject({ color: muted, border: 'rgba(0, 0, 0, 0)' });
        expect((await look(page.locator('.ui2-spk-fixed'))).color).toBe(muted);
        // "Playing together" keeps its outline and its green.
        const live = await look(card.locator('.u-pill').nth(1));
        expect(live.border).toBe(live.color);
        expect(live.color).toBe(await token(page, '--u-ok'));
        for (const [name, width, height] of [['narrow', 1000, 536], ['medium', 1240, 740], ['wide', 1920, 1080]]) {
          await page.setViewportSize({ width, height });
          await noHorizontalOverflow(page);
          if (!SHOTS) continue;
          await card.scrollIntoViewIfNeeded();
          await page.screenshot({ path: `${SHOTS}/desktop-groups-${theme}-${appLocale}-${name}.png` });
        }
        if (SHOTS) {
          await card.screenshot({ path: `${SHOTS}/card-${theme}-${appLocale}.png` });
          await page.locator('#ui2SpkAll').click();
          await page.locator('#view-speakers .spl-item').first().waitFor();
          await page.screenshot({ path: `${SHOTS}/desktop-list-${theme}-${appLocale}-wide.png` });
        }
      });
    });
  }
}

// The sidebar says who leads: the frame's leader for every group, and the main
// speaker of a fixed group that is only stored.
const PLAYS = { livingRoom: 'PLAY_STATE', bedroom: 'PLAY_STATE' };
const live = (extra) => ({ ...scenario, playing: PLAYS, zones: { ...base.zones, dining: {}, [LR.host]: { ...ZONE, permanentToggle: true, ...extra }, [BR.host]: ZONE } });
const SIDEBAR = [
  ['standby', { ...scenario, playing: {}, zones: base.zones }, ROSTER.dining, 'Hauptlautsprecher einer festen Gruppe mit '],
  ['ordinary', live({ permanent: undefined }), LR, 'Hauptlautsprecher'],
  ['fixed', live({}), LR, 'Hauptlautsprecher einer festen Gruppe mit '],
];
for (const theme of ['dark', 'light']) {
  for (const [name, sc, lead, words] of SIDEBAR) {
    test.describe(`sidebar ${name} ${theme}`, () => {
      test.use({ ui2: true, theme, appLocale: 'de', scenario: sc });
      test('the crown stands on the main speaker only', async ({ app }) => {
        const { page } = app;
        const crown = page.locator('#ui2SpkLists .ui2-spk-main');
        await expect(crown).toHaveCount(1, { timeout: 15_000 });
        const label = await crown.getAttribute('aria-label');
        if (name === 'ordinary') expect(label).toBe(words);
        else expect(label.startsWith(words)).toBe(true);
        await expect(crown).toHaveAttribute('title', label);
        const row = page.locator('#ui2SpkLists .ui2-spk-row', { has: page.locator('.ui2-spk-main') });
        await expect(row.locator('.ui2-spk-pick')).toHaveAttribute('data-host', lead.host);
        await expect(page.locator('.ui2-spk-pinned .ui2-spk-main')).toHaveCount(name === 'standby' ? 0 : 1);
        await noHorizontalOverflow(page);
        if (SHOTS) await page.screenshot({ path: `${SHOTS}/crown-${name}-de-${theme}.png` });
      });
    });
  }
}

test.describe('a finger', () => {
  test.use({ ui2: true, scenario, hasTouch: true });

  test('a tap on the crown says what it means and still chooses the speaker', async ({ app }) => {
    const { page } = app;
    const row = page.locator('#ui2SpkLists .ui2-spk-row', { has: page.locator(`.ui2-spk-pick[data-host="${ROSTER.dining.host}"]`) });
    const crown = row.locator('.ui2-spk-main');
    await expect(crown).toHaveAttribute('aria-label', /^Main speaker of a fixed group with /);
    await crown.tap();
    await expect(page.locator('#focusTip')).toHaveText(await crown.getAttribute('aria-label'));
    await expect(row.locator('.ui2-spk-pick')).toHaveAttribute('aria-current', 'true');
    if (SHOTS) await page.screenshot({ path: `${SHOTS}/desktop-crown-tap.png` });
    await page.locator('#ui2MainInner').tap({ position: { x: 5, y: 5 } });
    await expect(page.locator('#focusTip')).toBeHidden();
  });

  test('a mouse click opens no second tooltip', async ({ app }) => {
    const { page } = app;
    await page.locator('#ui2SpkLists .ui2-spk-main').first().click();
    await expect(page.locator('#focusTip')).toHaveCount(0);
  });
});

test.describe('classic layout', () => {
  for (const theme of ['dark', 'light']) {
    test.describe(theme, () => {
      test.use({ theme, scenario });
      test('the same marks on the group frame', async ({ app }) => {
        const { page } = app;
        await page.locator('.tab-btn[data-view="multiroom"]').click();
        const frame = page.locator('#view-multiroom .zone-frames .box-group').first();
        const c = await look(frame.locator('.box-group-master svg'));
        expect(c.w).toBeGreaterThanOrEqual(c.font + 2);
        expect(await frame.locator('.box-group-perm').evaluate((el) => getComputedStyle(el).borderTopWidth)).toBe('0px');
        if (SHOTS) await page.screenshot({ path: `${SHOTS}/classic-multiroom-${theme}.png` });
      });
    });
  }
});
