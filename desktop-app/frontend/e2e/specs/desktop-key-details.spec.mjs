// What a preset key prints besides its name (discussion #1587). The keys on
// the Radio screen made a tester's screen busy with a bitrate, "from
// <music server>", "from Pandora" and, in Spotify green, the account a key was
// saved under. Now:
//
//   - a key on the Radio screen prints its name (and the state line of its
//     stream) and nothing else, in both layouts; the details stand in the
//     name's hover title and in a line a screen reader reads. The streaming
//     service is one quiet word beside the key's number;
//   - the key map under Speakers > Keys and alarms prints them, without the
//     "from": "Pandora", the media server's name, the bitrate, the account;
//   - the account is muted like the other details, never green, and every
//     detail clears AA contrast in the dark, light and high-contrast themes.
//
//   E2E_PORT=4233 npx playwright test specs/desktop-key-details.spec.mjs --project=desktop
//   E2E_SHOTS=<dir> also saves the Radio keys and the Keys and alarms map.

import AxeBuilder from '@axe-core/playwright';
import { test, expect } from '../fixtures.mjs';
import { KILL_ANIM } from '../helpers/a11y.mjs';
import { en } from '../helpers/i18n.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';
import { mergeScenario, speakersScenario } from '../../testkit/scenario.mjs';

const LR = ROSTER.livingRoom;
const NAME = LR.friendlyName;
const SHOTS = process.env.E2E_SHOTS || '';

// The reporter's six keys. The account ids are made up: opaque ids the
// speaker knows no name for, so they read "Account 316r7m…".
const ACCOUNT_A = '316r7mqzk4xv2bn8wd5tjc6p';
const ACCOUNT_B = '31ususk9fj2xq7wm4ra8ze3n';
const KEYS = [
  { slot: 1, name: 'Eclectic mix2', type: 'spotify', stream_url: '', uri: 'spotify:playlist:demo1', account: ACCOUNT_A },
  { slot: 2, name: 'Manhattan Project', type: 'queue', stream_url: '', source: 'MinimServer[Eileen]' },
  { slot: 3, name: 'Adroit Jazz Underground', type: 'radio', stream_url: 'http://demobox.local:8888/stream/3', bitrate: 320 },
  { slot: 4, name: 'Ideas Only Spread Because People Like Them', type: 'spotify', stream_url: '', uri: 'spotify:playlist:demo4', account: ACCOUNT_B },
  { slot: 5, name: 'Shuffle', type: 'native', stream_url: '', source: 'Pandora', native: { source: 'PANDORA', location: 'shuffle', type: 'stationurl' } },
  { slot: 6, name: 'Liked Songs (Grace playlist copy)', type: 'spotify', stream_url: '', uri: 'spotify:playlist:demo6', account: 'alex.demo' },
];
const DETAILS = {
  1: 'Account 316r7m…',
  2: 'MinimServer[Eileen]',
  3: '320 kbit/s',
  4: 'Account 31usus…',
  5: 'Pandora',
  6: 'Account: alex.demo',
};
// The key map prints a name as it is, the hover title says that it is an account.
const PRINTED = { ...DETAILS, 6: 'alex.demo' };

const SERVICE = { 1: 'Spotify', 4: 'Spotify', 5: 'Pandora', 6: 'Spotify' };

// seen is the words of a key a sighted user reads: everything in its text
// column but the line only a screen reader reads and the state line (a
// playing key says so, the demo speaker plays one).
const seen = (tile) => tile.locator('.preset-text').evaluate((el) => {
  const c = el.cloneNode(true);
  c.querySelectorAll('.preset-details, .preset-state').forEach((n) => n.remove());
  return c.textContent.replace(/\s+/g, ' ').trim();
});

const scenario = mergeScenario(speakersScenario(), { presets: { livingRoom: KEYS } });

for (const ui2 of [false, true]) {
  test.describe(`the keys on the Radio screen, ${ui2 ? 'UI 2.0' : 'classic layout'}`, () => {
    test.use({ ui2, scenario, theme: 'light' });

    test('print the name only and keep the details in the hover title and for a screen reader', async ({ app }) => {
      const { page } = app;
      const tiles = page.locator('#presets .preset');
      await expect(tiles.first()).toContainText('Eclectic mix2');
      await page.addStyleTag({ content: KILL_ANIM });
      for (const p of KEYS) {
        const tile = page.locator(`#presets .preset[data-slot="${p.slot}"]`);
        // What a sighted user reads is the name, besides the state line; the
        // details line is clipped to nothing.
        expect(await seen(tile), `key ${p.slot}`).toBe(p.name);
        // The streaming service stands beside the key's number; where it is
        // the only detail there is no second line that says it again.
        await expect(tile.locator('.key-service')).toHaveText(SERVICE[p.slot] ? [SERVICE[p.slot]] : []);
        const details = tile.locator('.preset-details');
        if (DETAILS[p.slot] === SERVICE[p.slot]) await expect(details).toHaveCount(0);
        else {
          expect(await details.evaluate((el) => el.getBoundingClientRect().width * el.getBoundingClientRect().height)).toBeLessThanOrEqual(1);
          await expect(details).toHaveText(DETAILS[p.slot]);
        }
        await expect(tile.locator('.name')).toHaveAttribute('title', new RegExp(`^${p.name.replace(/[()]/g, '\\$&')}\\n${DETAILS[p.slot].replace(/[[\]]/g, '\\$&')}(\\n|$)`));
        if (ui2) {
          for (const word of [DETAILS[p.slot], SERVICE[p.slot] || '']) {
            await expect(tile.locator('.preset-body')).toHaveAttribute('aria-label', new RegExp(word.replace(/[[\]]/g, '\\$&')));
          }
        }
      }
      for (const tile of await tiles.all()) expect(await seen(tile)).not.toMatch(/from |kbit\/s|Account/);
      if (SHOTS) await page.locator('#presets').screenshot({ path: `${SHOTS}/radio-keys-${ui2 ? 'ui2' : 'classic'}-after.png` });
    });
  });
}

const editor = (page) => page.locator('#ui2KeyEditor');
const L = (k, v) => en(`ui2.speakers.keyEditor.${k}`, v);

async function openKeys(page) {
  await page.locator('#ui2Tabs .ui2-nav-item[data-view="speakers"]').click();
  await page.locator('#ui2SpkAll').click();
  await page.locator(`#view-speakers .spl-open[data-host="${LR.host}"]`).click();
  await expect(page.locator('#ui2SpkPageName')).toHaveText(NAME);
  await page.locator('#ui2SpkTab-keys').click();
  await expect(editor(page).getByRole('heading', { name: L('title', { name: NAME }) })).toBeVisible();
}

for (const theme of ['dark', 'light', 'contrast']) {
  test.describe(`the key map under Speakers > Keys and alarms, ${theme} theme`, () => {
    test.use({ ui2: true, scenario, theme });

    test('prints every detail without "from", muted and readable, the account not green', async ({ app }) => {
      const { page } = app;
      await openKeys(page);
      await page.addStyleTag({ content: KILL_ANIM });
      for (const p of KEYS) {
        const key = editor(page).locator(`.kae-key[data-slot="${p.slot}"]`);
        await expect(key.locator('.kae-key-name')).toHaveText(p.name);
        await expect(key.locator('.kae-key-detail')).toHaveText([PRINTED[p.slot]]);
        // Part of the key's name for a screen reader.
        await expect(key).toHaveAccessibleName(new RegExp(PRINTED[p.slot].replace(/[[\]]/g, '\\$&')));
      }
      await expect(editor(page).locator('#kaeKeyArea')).not.toContainText('from ');
      // The account is the colour of every other detail and of an unchosen
      // key's name: the muted grey, never a green that reads like a status.
      const colours = await page.evaluate(() => {
        const c = (sel) => getComputedStyle(document.querySelector(sel)).color;
        return {
          account: c('#ui2KeyEditor .kae-key[data-slot="1"] .kae-key-detail'),
          server: c('#ui2KeyEditor .kae-key[data-slot="2"] .kae-key-detail'),
          rate: c('#ui2KeyEditor .kae-key[data-slot="3"] .kae-key-detail'),
          pandora: c('#ui2KeyEditor .kae-key[data-slot="5"] .kae-key-detail'),
        };
      });
      expect(new Set(Object.values(colours)).size, JSON.stringify(colours)).toBe(1);
      const [r, g, b] = colours.account.match(/\d+/g).map(Number);
      expect(g - Math.max(r, b), `account colour ${colours.account}`).toBeLessThan(40);
      // AA on every key, the chosen one too.
      const res = await new AxeBuilder({ page }).include('#kaeKeyArea').withRules(['color-contrast']).analyze();
      expect(res.violations.flatMap((v) => v.nodes.map((n) => n.target.join(' ')))).toEqual([]);
      if (SHOTS) await editor(page).locator('.kae-keys').screenshot({ path: `${SHOTS}/keys-and-alarms-${theme}-after.png` });
    });
  });
}
