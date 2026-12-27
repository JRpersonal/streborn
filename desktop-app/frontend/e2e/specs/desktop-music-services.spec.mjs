// The Music services view (the tab once called "Spotify & Deezer",
// views/spotify.js): one section per service in the order Spotify, Deezer,
// Pandora & iHeartRadio, SiriusXM. Each opens with the service's name and
// one line on where it stands on the selected speaker, and holds only that
// service's controls. Pandora & iHeartRadio moved here from Speaker settings,
// which keeps one line that leads to it; outside the US the section is folded.
// In the Spotify section the two how-to texts (Play from Spotify, presets) are
// folded too; Play from Spotify starts open while the speaker has no login.
// A row of tabs shows one section at a time (the tabs themselves:
// desktop-music-services-tabs.spec.mjs).
//
//   E2E_PORT=4186 npx playwright test specs/desktop-music-services.spec.mjs
//   SHOOT_DIR=<dir> ... saves the view in each layout at 1440 x 900.

import { test, expect } from '../fixtures.mjs';
import { en } from '../helpers/i18n.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';

const LR = ROSTER.livingRoom;
const ACCOUNT = 'user@example.com';
const US = {
  region: { country: 'US' },
  standIn: { us: true, optIn: false, services: [{ type: 'PANDORA', mode: 'us', username: ACCOUNT, registered: true }, { type: 'IHEART', mode: 'us' }] },
  boxSources: { PANDORA: { hasAccount: 'true', status: 'READY' } },
};
const DE = { region: { country: 'DE' }, standIn: { us: false, optIn: false } };
const bindings = (us) => ({
  DeezerStatus: { value: { state: 'connected', account: ACCOUNT } },
  SpotifyQuality: { value: { ok: true, bitrate: 320, autoSupported: true, choice: 0, reason: 'premium-default', pending: false } },
  SpotifyNowPlaying: { value: { account: ACCOUNT, canRecall: true, product: 'premium' } },
  USServicesStatus: { value: us },
});

// Each section and the controls that must sit inside it, never in another.
const OWN = {
  msSpotify: ['#spotifySyncBtn', '#spotifyQualityList', '#spotifyKeyNotes', '#spotifyRemoteSkip', '#spotifyIssueLink'],
  msDeezer: ['#deezerCard', '#deezerSupportVote', '#deezerRefresh'],
  usServicesSection: ['#usServicesBody', '[data-usdisconnect="pandora"]', '#usUser-iheart', '#usPass-iheart'],
  msSiriusxm: ['#siriusxmVoteLink', '#siriusxmServerURL', '#siriusxmServerSave'],
};

// openView opens Music services; with a service key it then chooses that
// service's tab (one section shows at a time, desktop-music-services-tabs.spec.mjs).
async function openView(page, ui2, service = '') {
  if (ui2) await page.locator('#ui2Tabs .ui2-nav-item[data-view="spotify"]').click();
  else await page.locator('.tab-btn[data-view="spotify"]').click();
  await expect(page.locator('#msTabs')).toBeVisible();
  if (service) await page.locator(`#msTab-${service}`).click();
  await expect(page.locator(`#msPanel-${service || 'spotify'}`)).toBeVisible();
}

for (const ui2 of [false, true]) {
  const layout = ui2 ? 'UI 2.0' : 'classic';
  const tab = (page) => (ui2
    ? page.locator('#ui2Tabs .ui2-nav-item[data-view="spotify"]')
    : page.locator('.tab-btn[data-view="spotify"]'));

  test.describe(`Music services, ${layout} layout, a US speaker`, () => {
    test.use({ ui2, viewport: { width: 1440, height: 900 }, scenario: { bindings: bindings(US) } });

    test('1. the tab is called Music services and every service has its own section', async ({ app }) => {
      const { page } = app;
      await expect(tab(page)).toHaveText(en('nav.spotify'));
      expect(en('nav.spotify')).toBe('Music services');
      await openView(page, ui2);
      await expect(page.locator('#view-spotify .spotify-hero h2')).toHaveText(en('musicServices.title'));

      // The order on the page.
      const ids = await page.locator('#view-spotify .ms-service').evaluateAll((els) => els.map((e) => e.id));
      expect(ids).toEqual(['msSpotify', 'msDeezer', 'usServicesSection', 'msSiriusxm']);
      await expect(page.locator('#msSpotify .ms-title')).toHaveText('Spotify');
      await expect(page.locator('#msDeezer .ms-title')).toContainText('Deezer');
      await expect(page.locator('#usServicesSection .ms-title')).toHaveText('Pandora & iHeartRadio');
      await expect(page.locator('#msSiriusxm .ms-title')).toHaveText('SiriusXM');

      // One line under each name says where the service stands.
      const name = LR.friendlyName;
      await expect(page.locator('#msSpotifyState')).toHaveText(en('musicServices.speakerState', { name, state: en('musicServices.spotify.withPlan', { state: en('ui2.spotify.acct.inAs', { account: ACCOUNT }), plan: en('musicServices.spotify.planPremium') }) }));
      await expect(page.locator('#deezerState')).toHaveText(en('musicServices.speakerState', { name, state: en('musicServices.connectedAs', { account: ACCOUNT }) }));
      await expect(page.locator('#usServicesState')).toHaveText(en('musicServices.us.state', {
        name, pandora: en('musicServices.us.ready', { account: ACCOUNT }), iheart: en('musicServices.us.unlinked'),
      }));
      await expect(page.locator('#msSiriusxm .ms-state')).toHaveText(en('musicServices.siriusxm.state'));

      // Every control inside its own service's section, in none of the others.
      for (const [own, sels] of Object.entries(OWN)) {
        for (const sel of sels) {
          await expect(page.locator(`#${own} ${sel}`), `${sel} in #${own}`).toHaveCount(1);
          for (const other of Object.keys(OWN)) {
            if (other !== own) await expect(page.locator(`#${other} ${sel}`), `${sel} not in #${other}`).toHaveCount(0);
          }
        }
      }
      if (ui2) {
        await expect(page.locator('#msSpotify #sp2Accounts')).toHaveCount(1);
        await expect(page.locator('#msSpotify #sp2Accounts #spotifySyncBtn')).toHaveCount(1);
      }

      if (process.env.SHOOT_DIR) {
        await page.screenshot({ path: `${process.env.SHOOT_DIR}/music-services-${ui2 ? 'ui2' : 'classic'}.png`, animations: 'disabled' });
        // The Spotify how-to further down, scrolled to the top of the view.
        await page.locator('#msSpotify :is(#spotifyPlayFold, .sp-card)').first().evaluate((el) => el.scrollIntoView({ block: 'start' }));
        await page.screenshot({ path: `${process.env.SHOOT_DIR}/music-services-${ui2 ? 'ui2' : 'classic'}-howto.png`, animations: 'disabled' });
      }

      // A US speaker: Pandora & iHeartRadio open on its tab, the sign-in in reach.
      await page.locator('#msTab-us').click();
      await expect(page.locator('#usServicesSection')).toHaveAttribute('open', '');
      await expect(page.locator('#usUser-iheart')).toBeVisible();
    });

    test('2. SiriusXM says why it is missing and where to vote', async ({ app, mock }) => {
      const { page } = app;
      await openView(page, ui2, 'siriusxm');
      await expect(page.locator('#msSiriusxm > .ms-note')).toContainText(en('musicServices.siriusxm.why'));
      // The only field is the address of an own SiriusXM server
      // (desktop-siriusxm-server.spec.mjs); nothing to sign in to.
      await expect(page.locator('#msSiriusxm input')).toHaveCount(1);
      await expect(page.locator('#msSiriusxm input[type="password"], #msSiriusxm form')).toHaveCount(0);
      await page.locator('#siriusxmVoteLink').click();
      await expect.poll(async () => (await mock.calls('runtime.BrowserOpenURL')).map((c) => c.args[0]))
        .toContain('https://github.com/JRpersonal/streborn/discussions/997');
    });

    test('6. a logged-in speaker: the Spotify how-to is folded, the controls are not', async ({ app }) => {
      const { page } = app;
      await openView(page, ui2);
      await expect(page.locator('#msSpotifyState')).toHaveText(en('musicServices.speakerState', {
        name: LR.friendlyName,
        state: en('musicServices.spotify.withPlan', { state: en('ui2.spotify.acct.inAs', { account: ACCOUNT }), plan: en('musicServices.spotify.planPremium') }),
      }));
      const play = page.locator('#spotifyPlayFold');
      const presets = page.locator('#spotifyPresetsFold');
      // Folded under their own headings, the same <details> as What works.
      for (const [fold, title] of [[play, 'spotify.playTitle'], [presets, ui2 ? 'ui2.spotify.keyNotes' : 'spotify.presetsTitle']]) {
        await expect(fold).toHaveClass(/\bsp-details\b/);
        await expect(fold.locator(':scope > summary')).toHaveText(en(title));
        await expect(fold).not.toHaveAttribute('open', '');
      }
      await expect(page.locator('#spotifyKeyNotes')).toBeHidden();
      // Two folds, no more: "What works" and "Good to know" are gone, their
      // notes sit where they apply (Jens, 2026-12-06).
      await expect(page.locator('#msSpotify details.sp-details')).toHaveCount(2);
      await expect(page.locator('#msSpotify')).not.toContainText('Good to know');
      await expect(page.locator('#msSpotify')).not.toContainText('What works');
      // The remote's skip keys sit with the thumbs keys.
      await expect(page.locator('#msSpotify .sp-tools #spotifyRemoteSkip')).toHaveText(en('spotify.remoteSkip'));
      // What people act on stays open.
      await expect(page.locator('#spotifyQualityList')).toBeVisible();
      await expect(page.locator('#msSpotify .sp-tools')).toContainText(en('spotify.thumbsTitle'));
      if (ui2) {
        await expect(page.locator('#sp2Keys')).toBeVisible();
        await expect(page.locator('#sp2Accounts')).toBeVisible();
      } else await expect(page.locator('#spotifySyncBtn')).toBeVisible();

      // Opens from the keyboard with a visible focus ring, content in reach.
      const summary = presets.locator(':scope > summary');
      await play.locator(':scope > summary').focus();
      await page.keyboard.press('Tab');
      await expect(summary).toBeFocused();
      expect(await summary.evaluate((el) => getComputedStyle(el).outlineStyle)).not.toBe('none');
      await page.keyboard.press('Enter');
      await expect(presets).toHaveAttribute('open', '');
      // The classic hold-to-save steps; UI 2.0 has its own in the card at the top.
      if (ui2) await expect(page.locator('#spotifyPresetsTwice')).toHaveCount(0);
      else await expect(page.locator('#spotifyPresetsTwice')).toBeVisible();
      if (!ui2) await expect(presets).toContainText(en('spotify.presetsNeedTitle'));
      await expect(page.locator('#spotifyKeyNotes li')).toHaveText([
        ...(ui2 ? [en('spotify.presetsNeedPremium')] : []),
        en('spotify.presetsKeeps'), en('spotify.accountSwitchNote'), en('spotify.keyDisplayNote'),
      ]);
      await page.keyboard.press('Space');
      await expect(presets).not.toHaveAttribute('open', '');
      await play.locator(':scope > summary').click();
      await expect(play).toContainText(en('spotify.nativeStep1'));
      await expect(play).toContainText(en('spotify.dualConnectNote'));
    });

    test('3. fits 1110 px without a sideways scroll', async ({ app }) => {
      const { page } = app;
      await page.setViewportSize({ width: 1110, height: 800 });
      await openView(page, ui2);
      // Measured with the folded how-to open, so its content counts too.
      await expect(page.locator('#msSpotifyState')).toContainText(ACCOUNT);
      await page.locator('#msSpotify details.sp-details').evaluateAll((els) => els.forEach((d) => { d.open = true; }));
      await expect(page.locator('#spotifyKeyNotes')).toBeVisible();
      const over = await page.evaluate(() => {
        const v = document.getElementById('view-spotify');
        const r = v.getBoundingClientRect();
        const wide = [...v.querySelectorAll('.ms-service *')].filter((el) => el.getBoundingClientRect().right > r.right + 1);
        return { doc: document.documentElement.scrollWidth - document.documentElement.clientWidth, wide: wide.length };
      });
      expect(over.doc).toBeLessThanOrEqual(0);
      expect(over.wide).toBe(0);
    });
  });

  test.describe(`Music services, ${layout} layout, a speaker without a Spotify login`, () => {
    test.use({
      ui2,
      viewport: { width: 1440, height: 900 },
      scenario: { bindings: { ...bindings(DE), SpotifyNowPlaying: { value: { account: '', canRecall: false } } } },
    });

    test('7. Play from Spotify starts open, the presets how-to stays folded', async ({ app }) => {
      const { page } = app;
      if (ui2) await page.locator('#ui2Tabs .ui2-nav-item[data-view="spotify"]').click();
      else await page.locator('.tab-btn[data-view="spotify"]').click();
      // The speaker uses Deezer and not Spotify: the view opens on Deezer.
      await expect(page.locator('#msTab-deezer')).toHaveAttribute('aria-selected', 'true');
      await openView(page, ui2, 'spotify');
      await expect(page.locator('#msSpotifyState')).toHaveText(en('musicServices.speakerState', {
        name: LR.friendlyName, state: en('ui2.spotify.acct.pillNone'),
      }));
      const play = page.locator('#spotifyPlayFold');
      await expect(play).toHaveAttribute('open', '');
      await expect(play).toContainText(en('spotify.nativeStep1'));
      await expect(page.locator('#spotifyPresetsFold')).not.toHaveAttribute('open', '');
      await expect(page.locator('#spotifyKeyNotes')).toBeHidden();
      // The owner folds it, and a reread of the same speaker leaves it folded.
      await play.locator(':scope > summary').click();
      await expect(play).not.toHaveAttribute('open', '');
      await openView(page, ui2);
      await expect(page.locator('#msSpotifyState')).toContainText(en('ui2.spotify.acct.pillNone'));
      await expect(play).not.toHaveAttribute('open', '');

      if (process.env.SHOOT_DIR) {
        await play.locator(':scope > summary').click();
        await play.evaluate((el) => el.scrollIntoView({ block: 'start' }));
        await page.screenshot({ path: `${process.env.SHOOT_DIR}/music-services-${ui2 ? 'ui2' : 'classic'}-nologin.png`, animations: 'disabled' });
      }
    });
  });

  // #2324: the speaker kept an iHeartRadio sign-in from the Bose app without
  // listing IHEART in its sources, and refused every new sign-in with
  // SOURCE_ALREADY_EXISTS while the row offered no Disconnect.
  test.describe(`Music services, ${layout} layout, an older iHeartRadio sign-in blocks a new one`, () => {
    const OLD = 'ol***@example.com';
    const STALE = {
      region: { country: 'US' },
      standIn: { us: true, optIn: false, services: [
        { type: 'PANDORA', mode: 'us', username: ACCOUNT, registered: true, hasCredential: true },
        { type: 'IHEART', mode: 'us', carriedOver: OLD, registered: false, hasCredential: false },
      ] },
      boxSources: { PANDORA: { hasAccount: 'true', status: 'READY' }, IHEART: { status: 'absent' } },
    };
    // An agent from before the fix passes the firmware's refusal on as text.
    const REFUSED = 'status 502: {"code":"account-refused","error":"the speaker refused the account (speaker error 1024 SOURCE_ALREADY_EXISTS)"}\n';
    test.use({ ui2, scenario: { bindings: {
      ...bindings(STALE),
      LinkMusicService: { sequence: [{ error: REFUSED }, { value: null }] },
      UnlinkMusicService: { value: null },
    } } });

    test('8. the row offers Disconnect, and a refused sign-in removes the old one and signs in again', async ({ app, mock }) => {
      const { page } = app;
      await openView(page, ui2, 'us');
      await expect(page.locator('#usServicesBody')).toContainText(en('usServices.stateStale', { service: 'iHeartRadio', account: OLD }));
      await expect(page.locator('[data-usdisconnect="iheart"]')).toBeVisible();
      await expect(page.locator('#usUser-iheart')).toBeVisible();

      await page.locator('#usUser-iheart').fill(ACCOUNT);
      await page.locator('#usPass-iheart').fill('pw');
      await page.locator('[data-usconnect="iheart"]').click();
      const msg = page.locator('#usServicesMsg');
      await expect(msg).toContainText(en('usServices.connectAccountExists'));
      const removeOld = msg.locator('[data-usremoveold="iheart"]');
      await expect(removeOld).toHaveText(en('usServices.removeOldSignIn'));

      await removeOld.click();
      const modal = page.locator('#warnModal');
      await expect(modal).toBeVisible();
      await modal.locator('#warnConfirm').click();
      await expect(msg).toContainText(en('usServices.connectSent'));
      const unlinks = await mock.calls('UnlinkMusicService');
      expect(unlinks.map((c) => c.args[2])).toEqual(['iheart']);
      const links = await mock.calls('LinkMusicService');
      expect(links.map((c) => c.args.slice(2))).toEqual([['iheart', ACCOUNT, 'pw'], ['iheart', ACCOUNT, 'pw']]);
    });
  });

  // #2324, second round: the agent removed every candidate, the speaker's
  // own store held no iHeartRadio entry, and the speaker still refused. The
  // removal offer only looped, so the app says the firmware blocks it.
  test.describe(`Music services, ${layout} layout, the speaker's firmware blocks the account`, () => {
    const BLOCKED = 'status 502: {"code":"account-blocked","error":"The speaker keeps refusing this account although no older sign-in is left that STR can remove. The block sits inside the speaker\'s firmware."}\n';
    test.use({ ui2, scenario: { bindings: {
      ...bindings(US),
      LinkMusicService: { error: BLOCKED },
    } } });

    test('9. a sign-in the firmware blocks says so and offers no removal', async ({ app, mock }) => {
      const { page } = app;
      await openView(page, ui2, 'us');
      await page.locator('#usUser-iheart').fill(ACCOUNT);
      await page.locator('#usPass-iheart').fill('pw');
      await page.locator('[data-usconnect="iheart"]').click();
      const msg = page.locator('#usServicesMsg');
      await expect(msg).toContainText(en('usServices.connectAccountBlocked'));
      await expect(msg.locator('[data-usremoveold]')).toHaveCount(0);
      expect(await mock.calls('UnlinkMusicService')).toEqual([]);
    });
  });

  test.describe(`Music services, ${layout} layout, a speaker outside the US`, () => {
    test.use({ ui2, scenario: { bindings: bindings(DE) } });

    test('4. Pandora & iHeartRadio is folded, says why, and opens from the keyboard', async ({ app }) => {
      const { page } = app;
      await openView(page, ui2, 'us');
      const sec = page.locator('#usServicesSection');
      await expect(page.locator('#usServicesState')).toHaveText(en('musicServices.us.off', { name: LR.friendlyName }));
      await expect(sec).not.toHaveAttribute('open', '');
      await expect(page.locator('#usServicesOptIn')).toBeHidden();
      const summary = sec.locator('summary');
      // Reached with the keyboard, so the focus ring shows (:focus-visible):
      // from its tab, past the panel, to the fold's heading.
      await page.locator('#msTab-us').focus();
      await page.keyboard.press('Tab');
      await expect(page.locator('#msPanel-us')).toBeFocused();
      await page.keyboard.press('Tab');
      await expect(summary).toBeFocused();
      // Visible focus: the summary draws a ring.
      const ring = await summary.evaluate((el) => getComputedStyle(el).outlineStyle);
      expect(ring).not.toBe('none');
      await page.keyboard.press('Enter');
      await expect(sec).toHaveAttribute('open', '');
      await expect(sec).toContainText(en('usServices.notUSNote'));
      await expect(page.locator('#usServicesOptIn')).toBeVisible();
      await expect(page.locator('#usUser-pandora')).toHaveCount(0);
    });

    test('5. Speaker settings keeps one line that leads to the section, opened', async ({ app }) => {
      const { page } = app;
      if (ui2) {
        await page.locator('#ui2Tabs .ui2-nav-item[data-view="speakers"]').click();
        await page.locator('#ui2SpkAll').click();
        await page.locator(`#view-speakers .spl-open[data-host="${LR.host}"]`).click();
        await page.locator('#ui2SpkTab-network').click();
      } else {
        await page.locator('.tab-btn[data-view="settings"]').click();
        // Classic Speaker settings folds its groups; the line sits where the
        // card was, in its group.
        const group = page.locator('details.settings-group', { has: page.locator('#usServicesMoved') });
        await group.locator(':scope > summary').click();
      }
      const link = page.locator('#usServicesMovedLink');
      await link.scrollIntoViewIfNeeded();
      await expect(link).toBeVisible();
      await expect(page.locator('#usServicesMoved')).toContainText(en('musicServices.usMoved'));
      await expect(page.locator('#view-settings #usServicesBody, #view-speakers #usServicesBody')).toHaveCount(0);
      await link.click();
      // Music services opens on the Pandora & iHeartRadio tab.
      await expect(page.locator('#msTab-us')).toHaveAttribute('aria-selected', 'true');
      await expect(page.locator('#usServicesSection')).toBeVisible();
      await expect(page.locator('#msSpotify')).toBeHidden();
      await expect(page.locator('#usServicesSection')).toHaveAttribute('open', '');
      // The fold does not close again once the speaker's state arrives.
      await expect(page.locator('#usServicesState')).toHaveText(en('musicServices.us.off', { name: LR.friendlyName }));
      await expect(page.locator('#usServicesSection')).toHaveAttribute('open', '');
      await expect(page.locator('#usServicesSection summary')).toBeFocused();
    });
  });
}
