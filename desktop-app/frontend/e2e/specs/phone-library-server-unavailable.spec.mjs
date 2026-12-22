// The phone remote's message for a media server that is off (discussion
// #2734). Tapping an offline MinimServer in the Find tab's library browser
// said "MinimServer[...] did not answer, so nothing there was searched. ...
// Answering right now: 192.0.2.x - Sonos Beam - RINCON_...": the agent's list
// of every media server that answered its discovery round, a Sonos soundbar
// the user never added among them. The message now names only the server that
// was tapped and reads like the desktop app's: "The media server X is
// unavailable. The computer it runs on is probably switched off or asleep. ..."
//
//   E2E_PORT=4187 npx playwright test specs/phone-library-server-unavailable.spec.mjs

import { test, expect } from '../fixtures.mjs';

const MINIM = { udn: 'uuid:demo-minim', name: 'MinimServer[demo-mac.local]' };
const SONOS = { udn: 'uuid:RINCON_000000000000001400_MS', name: '192.0.2.248 - Sonos Beam - RINCON_000000000000001400' };
const OTHER = { udn: 'uuid:demo-minim-2', name: 'MinimServer[demo-mac-2.local]' };

const EN_OFF = (name) => `The media server ${name} is unavailable. The computer it runs on is probably switched off or asleep. Wake it or switch it on, then try again.`;

// browseOffline answers every browse like the agent does for a registered
// server it cannot reach: offline, the registered name, and the servers that
// did answer its fresh discovery round.
async function browseOffline(page, server, seen) {
  await page.route('**/api/library/browse*', (route) => route.fulfill({
    status: 200, contentType: 'application/json',
    body: JSON.stringify({ offline: true, server: server.name, seen: seen.map((s) => s.name) }),
  }));
}

async function tapServer(page, server) {
  await page.locator('#tabBrowse').click();
  await expect(page.locator('#panelBrowse')).toBeVisible();
  await page.locator('#browseSrv button', { hasText: server.name }).click();
  await expect(page.locator('#browseMsg')).toBeVisible();
}

test.describe('phone, media server unavailable', () => {
  test.use({ phoneOverrides: { '/api/library/servers': { body: [OTHER, MINIM] } } });

  test('1. names only the tapped server, never a Sonos that merely answered', async ({ phone }) => {
    const { page } = phone;
    await browseOffline(page, MINIM, [SONOS, OTHER]);
    await tapServer(page, MINIM);
    const msg = page.locator('#browseMsg');
    await expect(msg).toHaveText(EN_OFF(MINIM.name));
    await expect(msg).not.toContainText('Sonos');
    await expect(msg).not.toContainText(OTHER.name);
    await expect(msg).not.toContainText('answer');
  });

  test('2. a server without a name in the reply is named after its button', async ({ phone }) => {
    const { page } = phone;
    await page.route('**/api/library/browse*', (route) => route.fulfill({
      status: 200, contentType: 'application/json', body: JSON.stringify({ offline: true, seen: [SONOS.name] }),
    }));
    await tapServer(page, MINIM);
    await expect(page.locator('#browseMsg')).toHaveText(EN_OFF(MINIM.name));
  });
});

test.describe('phone, a Sonos media server unavailable', () => {
  test.use({ phoneOverrides: { '/api/library/servers': { body: [MINIM, SONOS] } } });

  test('3. a Sonos is named when it is the server that was tapped', async ({ phone }) => {
    const { page } = phone;
    await browseOffline(page, SONOS, [MINIM]);
    await tapServer(page, SONOS);
    const msg = page.locator('#browseMsg');
    await expect(msg).toHaveText(EN_OFF(SONOS.name));
    await expect(msg).not.toContainText(MINIM.name);
  });
});

test.describe('phone, media server unavailable, in German', () => {
  test.use({ phoneLang: 'de', phoneOverrides: { '/api/library/servers': { body: [MINIM] } } });

  test('4. says nicht erreichbar', async ({ phone }) => {
    const { page } = phone;
    await browseOffline(page, MINIM, [SONOS]);
    await tapServer(page, MINIM);
    const msg = page.locator('#browseMsg');
    await expect(msg).toHaveText(`Der Medienserver ${MINIM.name} ist nicht erreichbar. Der Rechner, auf dem er läuft, ist wahrscheinlich aus oder schläft. Weck ihn auf oder schalte ihn ein und versuch es dann noch einmal.`);
    await expect(msg).not.toContainText('Sonos');
  });
});
