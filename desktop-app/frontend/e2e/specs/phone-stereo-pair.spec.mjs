// The stereo pair on the phone remote's Speakers tab (#2796): two SoundTouch 10
// made into left and right, and separated again.
//
//   E2E_PORT=4198 npx playwright test specs/phone-stereo-pair.spec.mjs
//   E2E_SHOTS=<dir> adds pictures.

import { test, expect } from '../fixtures.mjs';

const SHOTS = process.env.E2E_SHOTS;
const SELF = 'AABBCCDDEE01', PART = 'AABBCCDDEE02', IP = '192.0.2.51';
const card = (page) => page.locator('#stereoCard');
const free = (over) => ({ supported: true, canPair: true, ip: '192.0.2.50', deviceID: SELF, ...over });
const kitchen = { name: 'Kitchen', ip: IP, url: `http://${IP}:8888/`, deviceID: PART };
const pairOf = (master) => ({ name: 'Den', masterDeviceID: master, members: [{ deviceID: SELF, ip: '192.0.2.50' }, { deviceID: PART, ip: IP }] });
const paired = (master) => free({ canPair: false, block: 'pair', pair: pairOf(master) });

async function open(phone, stereo) {
  phone.handler.options.stereo = { log: [], ...stereo };
  await phone.page.locator('#tabSpeakers').click();
  return phone.handler.options.stereo;
}
const shot = async (page, name) => { if (SHOTS) await page.screenshot({ path: `${SHOTS}/${name}.png`, fullPage: false }); };

test('no second SoundTouch 10, no card', async ({ phone }) => {
  const asked = phone.page.waitForResponse((r) => r.url().includes('/api/box/stereo'));
  await open(phone, { self: free() });
  await asked;
  await expect(card(phone.page)).toBeHidden();
});

test('an ST Reborn without the endpoint shows no card', async ({ phone }) => {
  const asked = phone.page.waitForResponse((r) => r.url().includes('/api/box/stereo'));
  await phone.page.locator('#tabSpeakers').click();
  await asked;
  await expect(card(phone.page)).toBeHidden();
});

test('this speaker left: it gets the pairing, the right one writes it down', async ({ phone }) => {
  const { page } = phone;
  const st = await open(phone, { self: free({ candidates: [kitchen] }), peers: { [IP]: free({ deviceID: PART }) } });
  st.answer = (b) => {
    if (b.action !== 'pair') return null;
    st.self = paired(SELF);
    return [200, { ok: true, stereo: true, partnerMargeSynced: false }];
  };
  await shot(page, 'phone-stereo-1-offer');
  await card(page).getByRole('button', { name: 'Create a stereo pair' }).click();
  await card(page).getByLabel('Name (optional)').fill('Den');
  await expect(page.locator('#stpPlan')).toContainText('Right: Kitchen.');
  await shot(page, 'phone-stereo-2-form');
  await card(page).getByRole('button', { name: 'Create pair', exact: true }).click();
  await expect(page.locator('#stereoMsg')).toContainText('Kitchen (right) are a stereo pair now.');
  expect(st.log).toEqual([{ to: 'self', action: 'pair', partner: IP, name: 'Den' }, { to: IP, action: 'record' }]);
  expect(phone.errors).toEqual([]);
});

test('this speaker right: the other one gets the pairing', async ({ phone }) => {
  const { page } = phone;
  const st = await open(phone, { self: free({ candidates: [kitchen] }), peers: { [IP]: free({ deviceID: PART }) } });
  st.answer = (b) => (b.action === 'pair' ? [200, { ok: true, stereo: true, partnerMargeSynced: true }] : null);
  await card(page).getByRole('button', { name: 'Create a stereo pair' }).click();
  await card(page).getByRole('button', { name: 'Right', exact: true }).click();
  await expect(page.locator('#stpPlan')).toContainText('Left: Kitchen.');
  await card(page).getByRole('button', { name: 'Create pair', exact: true }).click();
  await expect(page.locator('#stereoMsg')).toContainText('Kitchen (left)');
  expect(st.log).toEqual([{ to: IP, action: 'pair', partner: '192.0.2.50', name: '' }]);
});

test('a group is named, and nothing is offered', async ({ phone }) => {
  const { page } = phone;
  await open(phone, { self: free({ canPair: false, block: 'saved-group', candidates: [kitchen] }) });
  await expect(card(page)).toContainText('belongs to a saved group');
  await expect(card(page).getByRole('button')).toHaveCount(0);
});

for (const [why, peers, text] of [
  ['is in a pair', { [IP]: free({ canPair: false, block: 'pair' }) }, 'Kitchen is already in a stereo pair'],
  ['is in a group', { [IP]: free({ canPair: false, block: 'group' }) }, 'Kitchen is in a group'],
  ['does not answer', {}, 'Kitchen did not answer'],
]) {
  test(`the second speaker ${why}: said, and nothing sent`, async ({ phone }) => {
    const { page } = phone;
    const st = await open(phone, { self: free({ candidates: [kitchen] }), peers });
    await card(page).getByRole('button', { name: 'Create a stereo pair' }).click();
    await card(page).getByRole('button', { name: 'Create pair', exact: true }).click();
    await expect(page.locator('#stereoMsg')).toContainText(text);
    expect(st.log).toEqual([]);
  });
}

test('a failed pairing says so and cleans the other half', async ({ phone }) => {
  const { page } = phone;
  const st = await open(phone, { self: free({ candidates: [kitchen] }), peers: { [IP]: free() } });
  st.answer = (b) => (b.action === 'pair' ? [200, { ok: false, reason: 'partnerDidNotStore', partnerMargeCleared: false }] : null);
  await card(page).getByRole('button', { name: 'Create a stereo pair' }).click();
  await card(page).getByRole('button', { name: 'Create pair', exact: true }).click();
  await expect(page.locator('#stereoMsg')).toContainText('could not be created');
  await shot(page, 'phone-stereo-3-failed');
  expect(st.log.map((l) => `${l.to} ${l.action}`)).toEqual(['self pair', `${IP} clear`]);
});

const leftZone = {
  grouped: true, stereo: true, stereoName: 'Den', average: 20,
  members: [{ ip: '192.0.2.50', name: 'Living Room', volume: 20, isSelf: true, isMaster: true }, { ip: IP, name: 'Kitchen', volume: 20 }],
};

test('the left half asks on its group card, then separates', async ({ phone }) => {
  const { page } = phone;
  const st = await open(phone, { self: paired(SELF), peers: { [IP]: free() }, zone: leftZone });
  const deletes = [];
  st.undo = (q) => { deletes.push(q); st.self = free({ candidates: [kitchen] }); st.zone = null; return { ok: true }; };
  await page.locator('#btnUngroup').click();
  await expect(page.locator('#pairAsk')).toContainText('play on their own again');
  await shot(page, 'phone-stereo-4-separate');
  await page.locator('#pairAsk').getByRole('button', { name: 'Cancel' }).click();
  await expect(page.locator('#btnUngroup')).toBeVisible();
  expect(deletes).toEqual([]);
  await page.locator('#btnUngroup').click();
  await page.locator('#pairAsk').getByRole('button', { name: 'Separate' }).click();
  await expect(page.locator('#stereoMsg')).toContainText('The pair is separated.');
  expect(deletes).toEqual(['?stereo=1']);
  expect(st.log).toEqual([{ to: IP, action: 'clear' }]);
});

test('the right half separates on the stereo card and says when the left one is silent', async ({ phone }) => {
  const { page } = phone;
  const st = await open(phone, { self: paired(PART), peers: {} });
  st.undo = () => { st.self = free({ candidates: [kitchen] }); return { ok: true }; };
  await card(page).getByRole('button', { name: 'Undo stereo pair' }).click();
  await shot(page, 'phone-stereo-5-right-half');
  await card(page).getByRole('button', { name: 'Separate' }).click();
  await expect(page.locator('#stereoMsg')).toContainText('Kitchen did not answer');
});
