// phone-contrast (discussion #2796): what the phone remote paints is readable
// on all four tabs and in the menus, in both layouts. Text 4.5:1 and, for the
// secondary text of the dark theme, 7:1; icons and the edge of every control
// 3:1 (WCAG 2.1 AA). A disabled control is exempt, as it is in WCAG.
//
//   E2E_PORT=4643 npx playwright test specs/phone-contrast.spec.mjs

import { test, expect } from '../fixtures.mjs';
import { measureContrast } from '../helpers/contrast.mjs';

const native = (slot, name, source, label) => ({ slot, name, type: 'native', source: label, native: { source, location: `loc-${slot}`, itemName: name } });
const KEYS = [
  { slot: 1, name: 'Eclectic mix', type: 'spotify', uri: 'spotify:playlist:demo2', account: '' },
  { slot: 2, name: 'Best Of Rock.FM', type: 'radio', stream_url: 'http://example.com/rock' },
  native(3, 'Flow', 'DEEZER', 'Deezer'),
  native(4, 'Blues Radio', 'PANDORA', 'Pandora'),
  { slot: 5, name: 'Manhattan Project', type: 'queue', source: 'MinimServer' },
  { slot: 7, name: 'KEXP', type: 'radio', stream_url: 'http://example.com/kexp' },
];

for (const [layout, stored] of [['new', '1'], ['classic', '0']]) test.describe(`${layout} layout`, () => {
  test.use({ phoneGrouped: true, phoneOverrides: { '/api/presets': { body: KEYS }, '/spotify/info': { body: { account: '', canRecall: false } } } });
  for (const theme of ['dark', 'light', 'contrast']) test(`everything is readable in the ${theme} theme`, async ({ phone }) => {
    test.slow();
    const { page } = phone;
    await page.evaluate(([l, t]) => { localStorage.setItem('str.ui2Preview', l); localStorage.setItem('a11yTheme', t); }, [stored, theme]);
    await page.reload();
    await expect(page.locator('#recentList .station').first()).toBeVisible();
    await expect(page.locator('#presets .preset.active')).toHaveCount(1);

    const low = [];
    const muted = await page.evaluate(() => {
      const probe = document.body.appendChild(document.createElement('i'));
      probe.style.color = 'var(--muted)';
      const c = getComputedStyle(probe).color.match(/\d+/g).slice(0, 3).map((v) => Number(v).toString(16).padStart(2, '0')).join('');
      probe.remove();
      return `#${c}`;
    });
    const check = async (state) => {
      const rows = await measureContrast(page);
      expect(rows.length, state).toBeGreaterThan(20);
      for (const r of rows.filter((x) => !x.off)) {
        const want = r.kind !== 'text' ? 3 : (theme === 'dark' && r.fg === muted ? 7 : 4.5);
        if (r.ratio < want) low.push(`${state}: ${r.kind} ${r.what} "${r.text}" ${r.ratio}:1, ${r.fg} on ${r.bg}`);
      }
    };
    await check('Listen');
    await page.locator('#a11yTrigger').click();
    await check('Aa menu');
    await page.keyboard.press('Escape');
    await page.locator('#btnKeyActs').click();
    await check('key menu');
    await page.keyboard.press('Escape');
    await page.locator('#presets .preset[data-slot="1"] .ren').click();
    await check('key editor');
    await page.locator('#tabBrowse').click();
    await page.locator('#q').fill('rock');
    await page.locator('#btnSearch').click();
    await page.locator('#results .btn.fill').first().click();
    await expect(page.locator('#results .slotpick button').first()).toBeVisible();
    await check('Find');
    await page.locator('#tabSpeakers').click();
    await expect(page.locator('#members .member').first()).toBeVisible();
    await check('Speakers');
    await page.locator('#tabMore').click();
    await page.evaluate(() => document.querySelectorAll('#panelMore details').forEach((d) => { d.open = true; }));
    await check('More');
    // The speaker stops answering: its name is greyed, the card is not faded.
    await page.locator('#tabPlay').click();
    phone.handler.options.overrides = { ...phone.handler.options.overrides, '/api/status': { abort: true } };
    await page.evaluate(async () => { for (let i = 0; i < 4; i++) await window.refreshStatus(); });
    await expect(page.locator('#statusCard')).toHaveClass(/\boffline\b/);
    await check('offline');
    expect([...new Set(low)]).toEqual([]);
  });
});
