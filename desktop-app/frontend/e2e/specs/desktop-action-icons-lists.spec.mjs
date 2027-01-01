// One action, one icon (discussion #2796), the lists and forms of both layouts:
// Play, save to a key, look again, remove an entry and show a password wear the
// same drawing everywhere, and a press on a button survives the status poll.
// The player, the sidebar and the Library are in desktop-action-icons.spec.mjs.
//
//   E2E_PORT=4190 npx playwright test specs/desktop-action-icons-lists.spec.mjs
//   E2E_SHOTS=<dir> adds a picture of the whole window for each place.

import { test, expect } from '../fixtures.mjs';
import { settle } from '../helpers/clock.mjs';
import { bundle } from '../helpers/i18n.mjs';
import { expectIcon } from '../helpers/icons.mjs';
import { openUi2View } from '../helpers/ui2nav.mjs';
import { DEMO, ROSTER, STOCK_BOX } from '../../testkit/demo-data.mjs';

const SHOTS = process.env.E2E_SHOTS;
const LANG = process.env.E2E_SHOT_LANG || 'en';
const TEXT = bundle(LANG);
const shot = async (page, name) => { if (SHOTS) await page.screenshot({ path: `${SHOTS}/${name}-${LANG}.png`, animations: 'disabled' }); };

const QUEUE = {
  active: true, shuffle: true, repeat: 'all', pos: 0,
  items: [1, 2].map((n) => ({ url: `http://192.0.2.60/${n}.flac`, title: `Track ${n}`, artist: 'Ada Demo Trio' })),
};
const RING = [
  { ts: '2026-10-23T17:40:00Z', source: 'radio', cardKey: 'rock', cardName: 'Best Of Rock.FM', cardArt: '', cardURL: 'http://example.com/rock', track: 'The Demo Band - Morning Light' },
  { ts: '2026-10-23T16:40:00Z', source: 'radio', cardKey: 'jazz', cardName: 'Jazz24', cardArt: '', cardURL: 'http://example.com/jazz', track: '' },
];
const SONGS = [
  { id: 's1', artist: 'Dire Straits', title: 'Sultans of Swing', station: 'Rock Example', source: 'radio', ts: 1792000000000, speaker: 'Living Room' },
  { id: 's2', artist: 'Nina Simone', title: 'Feeling Good', station: 'Jazz folder', source: 'library', url: 'http://192.0.2.5:9000/a.flac', mime: 'audio/flac', ts: 1792000000000, speaker: 'Living Room' },
];
const GONE = { ...ROSTER.bedroom, offline: true, unreachable: true };
const STATIONS = ['Shuffle', 'Jazz Radio'].map((name, i) => ({ name, location: String(100 + i), type: 'stationurl', art: '', presetable: true }));
const ALARMS = {
  zone: 'Europe/Berlin', rev: 4, skipDates: ['2026-12-24'],
  alarms: [{ id: 'a1', enabled: true, hour: 6, minute: 45, days: [1, 2, 3, 4, 5], slot: 2, volume: 20, autoOff: 60, snooze: 9 }],
  status: { clockTrusted: true, zoneResolved: true, nextFire: '2026-11-25T05:45:00Z', maxSkipDates: 60 },
};

for (const ui2 of [false, true]) {
  const layout = ui2 ? 'ui2' : 'classic';
  test.describe(`${ui2 ? 'UI 2.0' : 'classic'}`, () => {
    test.use({
      ui2, fakeClock: true, appLocale: LANG,
      scenario: {
        boxes: ['livingRoom', 'dining', 'kitchen', GONE, STOCK_BOX],
        playing: { livingRoom: 'PLAY_STATE' },
        savedSongs: SONGS,
        bindings: {
          GetQueue: { value: QUEUE },
          RecentPlayed: { value: RING },
          USServicesStatus: { value: { standIn: { us: true }, boxSources: { PANDORA: { status: 'READY', hasAccount: true } } } },
          PandoraStations: { value: { stations: STATIONS } },
        },
      },
    });

    const open = (page, view) => (ui2 ? openUi2View(page, view, { tick: () => settle(page, 1_000) }) : page.locator(`.tab-btn[data-view="${view}"]`).first().click());

    test('a press held over a status poll still counts, on every player button', async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 10_000);
      if (ui2) await page.locator('#ui2MoreBtn').click();
      const rep = page.locator('#queueRepeatBtn');
      await expectIcon(rep, 'REPEAT');
      await expect(rep).toHaveAccessibleName(TEXT['ui2.library.repeatAll']);
      // The mouse goes down on the icon itself, two polls pass, it comes up.
      await mock.resetCalls();
      const box = await rep.locator('svg').boundingBox();
      await page.mouse.move(box.x + box.width / 2, box.y + 3);
      await page.mouse.down();
      await settle(page, 10_000);
      expect(await mock.count('GetQueue'), 'no poll ran').toBeGreaterThan(0);
      await page.mouse.up();
      await mock.expectCalled('QueueRepeat', { times: 1 });

      // The same for every other button with an icon: a poll that changes nothing
      // leaves the very same drawing in it. (The speaker row above the page is
      // drawn anew as a whole when its list is refreshed.)
      const player = ['pauseBtn', 'stopBtn', 'trackPrevBtn', 'trackNextBtn', 'saveSongBtn', 'powerBtn', 'queuePrevBtn', 'queueNextBtn', 'queueShuffleBtn', 'queueRepeatBtn'];
      const names = await page.evaluate(() => {
        window.__icons = [...document.querySelectorAll('button svg')].map((svg) => ({ svg, btn: svg.closest('button') }))
          .map((x) => ({ ...x, name: x.btn.id || x.btn.className }));
        return window.__icons.map(({ name }) => name);
      });
      expect(names).toEqual(expect.arrayContaining(player));
      await settle(page, 40_000);
      expect(await page.evaluate((ids) => window.__icons
        .filter(({ svg, btn, name }) => !svg.isConnected && (btn.isConnected || ids.includes(name))).map(({ name }) => name), player)).toEqual([]);
    });

    test('Recently played and Saved songs: play, save to key, remove', async ({ app }) => {
      const { page } = app;
      await settle(page, 10_000);
      await open(page, 'recent');
      const card = page.locator('#recentList .recent-card', { hasText: 'Jazz24' });
      await expectIcon(card.locator('.rc-play'), 'PLAY');
      await expectIcon(card.locator('.rc-pick'), 'PLUS');
      await expectIcon(card.locator('.rc-del'), 'TRASH');
      await shot(page, `recent-${layout}`);
      await page.locator('#recentTabSaved').click();
      const row = page.locator('#ssList .ss-row', { hasText: 'Nina Simone' });
      await expectIcon(row.locator('[data-act="play"]'), 'PLAY');
      await expectIcon(row.locator('[data-act="remove"]'), 'TRASH');
      await expect(row.locator('[data-act="remove"]')).toContainText(TEXT['savedSongs.remove']);
      await shot(page, `saved-${layout}`);
    });

    test('the menu of a key clears it with the same wastebasket', async ({ app }) => {
      const { page } = app;
      await settle(page, 10_000);
      const more = page.locator('.key-more[data-slot="1"]');
      await more.focus();
      await more.press('Enter');
      await expectIcon(page.locator('#keyMenu [data-act="clear"]'), 'TRASH');
      await shot(page, `keymenu-${layout}`);
    });

    test('the Pandora list: play and save to key', async ({ app }) => {
      const { page } = app;
      await settle(page, 10_000);
      await page.locator('#pandoraModeBtn').click();
      const row = page.locator('#searchResults .result-row').first();
      await expectIcon(row.locator('.pandora-play'), 'PLAY');
      await expectIcon(row.locator('.pandora-pick'), 'PLUS');
      await shot(page, `pandora-${layout}`);
    });

    // An open eye offers to show, a crossed-out one to hide; the name says the
    // same in words.
    async function expectEye(btn, input) {
      await input.fill('example-password');
      for (const [icon, name, type] of [['EYE', 'settingsView.wlanShowPass', 'password'], ['EYE_OFF', 'setup.hidePassword', 'text'], ['EYE', 'settingsView.wlanShowPass', 'password']]) {
        await expectIcon(btn, icon);
        await expect(btn).toHaveAccessibleName(TEXT[name]);
        await expect(btn).toHaveAttribute('title', TEXT[name]);
        await expect(input).toHaveAttribute('type', type);
        await btn.click();
      }
      await expect(input).toHaveValue('example-password');
      await expectIcon(btn, 'EYE_OFF');
    }

    test('the Wi-Fi settings: look again, show the password', async ({ app }) => {
      const { page } = app;
      await settle(page, 10_000);
      await open(page, 'settings');
      if (ui2) {
        await settle(page, 1_000);
        await page.locator('#ui2SpkTab-network').click();
      } else {
        await page.evaluate(() => document.querySelectorAll('#settingsBody details').forEach((d) => { d.open = true; }));
      }
      await page.locator('#wlanSwitchToggle').click();
      await expectIcon(page.locator('#boxWlanRefresh'), 'REFRESH');
      await page.locator('#boxWlanPass').scrollIntoViewIfNeeded();
      await expectEye(page.locator('#boxWlanShowPass'), page.locator('#boxWlanPass'));
      await shot(page, `wifi-${layout}`);
    });

    if (!ui2) {
      test('the install card: look again, show the password', async ({ app }) => {
        const { page } = app;
        await settle(page, 10_000);
        await open(page, 'setup');
        await page.locator(`.setup-target-card[data-host="${STOCK_BOX.host}"]`).click();
        await expectIcon(page.locator('#netWlanRefresh'), 'REFRESH');
        await page.locator('#netWlanPass').scrollIntoViewIfNeeded();
        await expectEye(page.locator('#netWlanShowPass'), page.locator('#netWlanPass'));
        await shot(page, `setup-${layout}`);
      });

      test('the stick form: look again, show the password', async ({ app }) => {
        const { page } = app;
        await settle(page, 10_000);
        await open(page, 'setup');
        await page.evaluate(() => document.querySelectorAll('#view-setup details').forEach((d) => { d.open = true; }));
        await expectIcon(page.locator('#wlanRefresh'), 'REFRESH');
        await page.locator('#wlanPass').scrollIntoViewIfNeeded();
        await expectEye(page.locator('#wlanShowPass'), page.locator('#wlanPass'));
        await shot(page, `stick-${layout}`);
      });

      test('a speaker that is gone leaves the list with the wastebasket', async ({ app, mock }) => {
        const { page } = app;
        await settle(page, 10_000);
        await expectIcon(page.locator(`.box-remove[data-host="${GONE.host}"]`), 'TRASH');
        await shot(page, `gone-${layout}`);
        // It asks first, and the yes takes the entry off the list.
        await mock.set('RemoveSpeakerFromList', { value: 'removed' });
        await page.locator(`.box-remove[data-host="${GONE.host}"]`).click();
        await page.locator('#warnConfirm').click();
        await mock.expectCalled('RemoveSpeakerFromList', { times: 1 });
        await expect(page.locator(`.box-remove[data-host="${GONE.host}"]`)).toHaveCount(0);
      });

      test('a media server added by hand', async ({ app, mock }) => {
        const { page } = app;
        await mock.set('ListMediaServers', { value: DEMO.mediaServers.map((s) => ({ ...s, manual: true })) });
        await settle(page, 10_000);
        await open(page, 'library');
        await expectIcon(page.locator('#libManualRemoveBtn'), 'TRASH');
        await shot(page, `library-${layout}`);
        const udn = await page.locator('#libServerSelect').inputValue();
        await mock.set('RemoveManualMediaServer', { value: null });
        await page.locator('#libManualRemoveBtn').click();
        await mock.expectCalled('RemoveManualMediaServer', { pred: (c) => c.args[0] === udn, times: 1 });
        await expect(page.locator(`#libServerSelect option[value="${udn}"]`)).toHaveCount(0);
      });
    } else {
      test('an account on the Spotify page', async ({ app, mock }) => {
        const { page } = app;
        await mock.set('SpotifyNowPlaying', { value: { account: 'aaaaaaaaaaaaaaaaaaaaaa', canRecall: true, product: 'premium', accountNames: { aaaaaaaaaaaaaaaaaaaaaa: 'Anna' } } });
        await settle(page, 10_000);
        await open(page, 'spotify');
        await settle(page, 1_000);
        await expectIcon(page.locator('.sp2-acct-x').first(), 'TRASH');
        await shot(page, `spotify-${layout}`);
      });
    }

    test('a day without an alarm', async ({ app }) => {
      const { page } = app;
      await page.route('**/api/alarms', (r) => r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(ALARMS) }));
      await settle(page, 10_000);
      await open(page, 'settings');
      if (ui2) {
        await settle(page, 1_000);
        await page.locator('#ui2SpkTab-keys').click();
      } else {
        await page.evaluate(() => document.querySelectorAll('#settingsBody details').forEach((d) => { d.open = true; }));
      }
      const x = page.locator('.alarms-chip-x');
      await expectIcon(x, 'TRASH');
      await expect(x).toHaveAttribute('title', await x.getAttribute('aria-label'));
      await x.scrollIntoViewIfNeeded();
      await shot(page, `alarm-${layout}`);
    });
  });
}
