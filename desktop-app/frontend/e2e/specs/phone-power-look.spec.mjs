// phone-power-look: the power button in the phone remote's header shows at a
// glance whether the speaker is on (discussion #2209). On is a solid accent
// fill with the glyph in the page colour and a halo; standby is the flat grey
// button. aria-pressed carries the same state for a screen reader.
//
//   E2E_PORT=4194 npx playwright test specs/phone-power-look.spec.mjs --project=phone

import { test, expect } from '../fixtures.mjs';

// contrast is the WCAG ratio of two opaque rgb() colours.
function contrast(a, b) {
  const lum = (c) => {
    const [r, g, bl] = c.match(/\d+(\.\d+)?/g).slice(0, 3).map((v) => {
      const x = Number(v) / 255;
      return x <= 0.03928 ? x / 12.92 : ((x + 0.055) / 1.055) ** 2.4;
    });
    return 0.2126 * r + 0.7152 * g + 0.0722 * bl;
  };
  const [x, y] = [lum(a), lum(b)].sort((p, q) => q - p);
  return (x + 0.05) / (y + 0.05);
}

for (const theme of ['dark', 'light', 'contrast']) {
  test(`${theme}: on is a solid accent fill with a readable glyph, standby is flat`, async ({ phone }) => {
    const { page } = phone;
    await expect(page.locator('#presets .preset.has-art')).toHaveCount(6);
    await page.evaluate((t) => {
      const c = document.documentElement.classList;
      c.remove('a11y-light', 'a11y-contrast');
      if (t !== 'dark') c.add('a11y-' + t);
    }, theme);
    const power = page.locator('#powerBtn');
    await expect(power).toHaveAttribute('aria-pressed', 'true');
    await expect(power).toHaveClass(/\bon\b/);
    const read = () => power.evaluate((el) => {
      const cs = getComputedStyle(el);
      const probe = document.createElement('span');
      el.parentElement.appendChild(probe);
      probe.style.color = 'var(--accent)';
      const accent = getComputedStyle(probe).color;
      probe.remove();
      return { bg: cs.backgroundColor, color: cs.color, shadow: cs.boxShadow, accent };
    });
    const on = await read();
    expect(on.bg, JSON.stringify(on)).toBe(on.accent);
    expect(on.shadow).not.toBe('none');
    expect(contrast(on.color, on.bg), JSON.stringify(on)).toBeGreaterThanOrEqual(4.5);
    // A press flash does not grey out the lit button.
    await power.evaluate((el) => el.classList.add('active'));
    expect((await read()).bg).toBe(on.accent);
    await power.evaluate((el) => { el.classList.remove('active', 'on'); el.setAttribute('aria-pressed', 'false'); });
    const off = await read();
    expect(off.bg).not.toBe(on.bg);
    expect(off.shadow).toBe('none');
  });
}
