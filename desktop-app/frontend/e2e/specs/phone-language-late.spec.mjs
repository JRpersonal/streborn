// phone-language-late: a phone in one language in front of a speaker set to
// another. The speaker answers with its language only after the page has put up
// its first words, and the picker under More can change it at any time. The Aa
// menu, the Deezer card and the "off" of the start and maximum volume used to
// keep the phone's language then, so a German page was half English.
//
//   E2E_PORT=4644 npx playwright test specs/phone-language-late.spec.mjs

import { test, expect } from '../fixtures.mjs';

test.use({
  locale: 'en-US',
  phoneLayout: 'unset',
  phoneOverrides: {
    '/api/box/language': { body: { sysLanguage: 2 } },
    '/api/box/start-volume': { body: { supported: true, volume: 0 } },
    '/api/box/max-volume': { body: { supported: true, volume: 0 } },
    '/api/deezer/account': { body: { state: 'not-connected' } },
  },
});

async function words(page) {
  return page.evaluate(() => ({
    theme: document.getElementById('a11yThemeLabel').textContent,
    dark: document.querySelector('#a11yMenu button[data-theme="dark"]').textContent,
    menuLang: document.getElementById('a11yMenu').getAttribute('lang'),
    menuDir: document.getElementById('a11yMenu').getAttribute('dir'),
    dzSum: document.getElementById('lblDzSum').textContent === window.T.dzSum,
    dzState: document.getElementById('dzState').textContent === window.T.dzStNotConnected,
    startVol: document.getElementById('startVolVal').textContent === window.T.svOff,
    maxVol: document.getElementById('maxVolVal').textContent === window.T.svOff,
    off: window.T.svOff,
  }));
}
const all = { dzSum: true, dzState: true, startVol: true, maxVol: true };

test('every part follows the speaker\'s language and the picker', async ({ phone }) => {
  const { page } = phone;
  await expect.poll(() => words(page)).toEqual({ ...all, theme: 'Darstellung', dark: 'Dunkel', menuLang: 'de', menuDir: null, off: 'aus' });
  await page.locator('#tabMore').click();
  await page.locator('#langPick').selectOption('ar');
  await expect.poll(() => words(page)).toMatchObject({ ...all, menuLang: 'ar', menuDir: 'rtl' });
  await page.locator('#langPick').selectOption('en');
  await expect.poll(() => words(page)).toEqual({ ...all, theme: 'Theme', dark: 'Dark', menuLang: 'en', menuDir: null, off: 'off' });
});
