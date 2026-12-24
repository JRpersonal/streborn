// phone-battery-line: the Portable's charge is one quiet line at the end of
// More. The page's header has the battery only when the speaker runs on it and
// is about to stop; on its power supply it takes no room there.
//
//   E2E_PORT=4239 npx playwright test specs/phone-battery-line.spec.mjs --project=phone

import { test, expect } from '../fixtures.mjs';

for (const ui2 of [false, true]) {
  test(`the battery stays out of the header until it runs out, ${ui2 ? 'UI 2.0' : 'current layout'}`, async ({ phone }) => {
    const { page } = phone;
    await page.addInitScript((on) => { if (on) localStorage.setItem('str.ui2Preview', '1'); }, ui2);
    await page.reload();
    await expect(page.locator('#presets .preset.has-art')).toHaveCount(6);
    await page.locator('#tabMore').click();
    const chip = page.locator('#batt'), line = page.locator('#battLine');
    // The status poll of the demo speaker has no battery and would hide it.
    const say = (h) => page.evaluate((v) => { window.statusBattery(v); return [document.getElementById('batt').hidden, document.getElementById('battLine').hidden, document.getElementById('battLine').textContent]; }, h);
    await expect(line).toBeHidden();
    expect(await say('72,mains')).toEqual([true, false, 'Battery 72%']);
    expect(await line.evaluate((el) => { window.statusBattery('72,mains'); return el.getClientRects().length; })).toBe(1);
    expect(await say('15,charging')).toEqual([true, false, 'Battery 15%']);
    expect(await say('55,battery')).toEqual([true, false, 'Battery 55%']);
    expect(await say('20,battery')).toEqual([false, false, 'Battery 20%']);
    expect(await chip.evaluate((el) => { window.statusBattery('20,battery'); return el.getClientRects().length; })).toBe(1);
    expect((await say(''))[1]).toBe(true);
    expect(await chip.evaluate((el) => el.hidden)).toBe(true);
  });
}
