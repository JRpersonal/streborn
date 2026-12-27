// phone-speaker-name: the speaker's name can be changed on the phone page, in
// both layouts. The stored form comes back from the speaker (it cannot handle
// "&"), and a refusal is said and keeps what was typed.

import { test, expect } from '../fixtures.mjs';

for (const ui2 of [true, false]) {
  test(ui2 ? 'UI 2.0' : 'classic look', async ({ phone }) => {
    const { page } = phone;
    await page.addInitScript((on) => { try { localStorage.setItem('str.ui2Preview', on ? '1' : '0'); } catch (e) { /* none */ } }, ui2);
    await page.reload();
    await page.locator(ui2 ? '#tabSpeakers' : '#tabMore').click();
    const name = page.locator('#spkName'), save = page.locator('#btnSpkName'), msg = page.locator('#spkNameMsg');
    await expect(name).toHaveValue(await page.locator('#devName').textContent());
    await expect(name).toHaveAccessibleName('Speaker name');

    // As wide as the card allows, like the search field.
    const n = await name.boundingBox(), c = await page.locator('#nameCard').boundingBox(), b = await save.boundingBox();
    expect(b.x + b.width).toBeGreaterThan(c.x + c.width - 20);
    expect(b.x - (n.x + n.width)).toBeLessThan(12);

    await name.fill('Kids & dog');
    await save.click();
    await expect(msg).toHaveText('Speaker name saved: Kids + dog');
    await expect(name).toHaveValue('Kids + dog');
    await expect(page.locator('#devName')).toHaveText('Kids + dog');

    phone.handler.options.overrides = { '/api/box/name': { status: 502, body: 'no' } };
    await name.fill('Attic');
    await name.press('Enter');
    await expect(msg).toHaveClass(/bad/);
    await expect(name).toHaveValue('Attic');
    await expect(page.locator('#devName')).toHaveText('Kids + dog');
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
  });
}
