// The red "Blocked" badge on a Spotify key whose account Spotify blocks on the
// speaker (#2353, spotifykeyblock.js). Only keys that really stay silent get
// it: a key the speaker plays with another account (keysPlay) and a key of an
// account that works carry none. The badge says its word, holds its whole
// tooltip for a screen reader, opens the tooltip on hover and on keyboard
// focus, never plays the key when pressed, and leaves the tile's height
// alone. Checked in the UI 2.0 Radio keys, the UI 2.0 key editor, the classic
// layout, right to left, and against an agent that sends no list.
//
//   E2E_PORT=4191 npx playwright test specs/desktop-spotify-key-badge.spec.mjs --project=desktop
//   E2E_SHOTS=<dir> also saves the keys before (no list) and after, EN and DE,
//   with the tooltip open.

import { test, expect } from '../fixtures.mjs';
import { bundle, en } from '../helpers/i18n.mjs';
import { PRESETS, ROSTER } from '../../testkit/demo-data.mjs';
import { mergeScenario, speakersScenario } from '../../testkit/scenario.mjs';

const LR = ROSTER.livingRoom;
const SHOTS = process.env.E2E_SHOTS || '';
// Modern Spotify account ids: opaque, never drawn.
const BEN = 'b9c8d7e6f5a4b3c2d1e0f9a8b7';
const NONAME = 'c0ffee0c0ffee0c0ffee0c0ffe';
const CARL = 'ca71ca71ca71ca71ca71ca71ca';
const art = PRESETS[0].art;

const spotify = (slot, name, account, uri = 'spotify:playlist:37i9dQZF1DXcBWIGoYBM5M') => ({
  slot, name, type: 'spotify', stream_url: '', uri, account, art,
});
// Key 2 is Ben's (refused), key 3 anna's (works), key 5 an account whose
// login Spotify rejected, key 6 Carl's (refused, but the speaker plays his
// keys with anna). Keys 1 and 4 are stations.
const KEYS = [
  PRESETS[0],
  spotify(2, 'Morning Mix', BEN),
  spotify(3, 'Road Trip', 'anna'),
  PRESETS[3],
  spotify(5, 'Dinner Jazz', NONAME),
  spotify(6, 'Focus', CARL),
];
const BLOCKED = [
  { account: NONAME, kind: 'loginRejected' },
  { account: BEN, kind: 'refused' },
  { account: CARL, kind: 'refused', keysPlay: true },
];
const info = (blocked) => ({
  account: 'anna', canRecall: true, product: 'premium', accountNames: { [BEN]: 'Ben', [CARL]: 'Carl', anna: 'Anna' },
  ...(blocked ? { blockedAccounts: blocked } : {}),
});
const scenario = (blocked = BLOCKED, base = {}) => mergeScenario(base, {
  presets: { livingRoom: KEYS },
  bindings: { SpotifyNowPlaying: { value: info(blocked) } },
});

const tile = (page, slot) => page.locator(`#presets .preset[data-slot="${slot}"]`);
const badge = (page, slot) => tile(page, slot).locator('.key-blocked');
const tip = (page) => page.locator('#keyBlockedTip');

// tipText is the tooltip as the app composes it (spotifykeyblock.js keyBlockTip).
function tipText(kind, lang = 'en') {
  const b = bundle(lang);
  const fill = (s, v) => s.replace(/\{\{\s*(\w+)\s*\}\}/g, (_, k) => v[k]);
  if (kind === 'login') return [b['preset.spotifyBlocked.login'], b['spotify.blocked.loginStep'], b['preset.spotifyBlocked.reassign']].join(' ');
  return [b['preset.spotifyBlocked.refused'],
    fill(b['preset.spotifyBlocked.refusedStep'], { services: b['nav.spotify'], copy: b['spotify.refusedSupportCopy'] }),
    b['preset.spotifyBlocked.reassign']].join(' ');
}

async function shot(page, name) {
  if (!SHOTS) return;
  await page.locator('#presets').scrollIntoViewIfNeeded();
  const g = await page.locator('#presets').boundingBox();
  const t = (await tip(page).isVisible()) ? await tip(page).boundingBox() : null;
  const bottom = Math.max(g.y + g.height, t ? t.y + t.height : 0);
  await page.screenshot({
    path: `${SHOTS}/${name}.png`,
    animations: 'disabled',
    clip: { x: Math.max(0, g.x - 12), y: Math.max(0, g.y - 12), width: g.width + 24, height: bottom - g.y + 24 },
  });
}

for (const ui2 of [true, false]) {
  const layout = ui2 ? 'UI 2.0' : 'classic';

  test.describe(`Blocked Spotify keys, ${layout}`, () => {
    test.use({ ui2, viewport: { width: 1240, height: 900 }, scenario: scenario() });

    test('1. badges the keys that stay silent, and only those', async ({ app }) => {
      const { page } = app;
      await expect(badge(page, 2)).toBeVisible();
      await expect(badge(page, 2).locator('.key-blocked-word')).toHaveText(en('preset.spotifyBlocked.badge'));
      await expect(badge(page, 2)).toHaveAttribute('data-kind', 'refused');
      await expect(badge(page, 5)).toHaveAttribute('data-kind', 'login');
      // A rejected login, which one tap usually clears, says the step and
      // not "Blocked" (#2318).
      await expect(badge(page, 5).locator('.key-blocked-word')).toHaveText(en('musicServices.tab.signInAgain'));
      for (const slot of [1, 3, 4, 6]) await expect(badge(page, slot)).toHaveCount(0);
      // Its words for a screen reader are the tooltip's, not the colour.
      await expect(badge(page, 2)).toHaveAccessibleName(`${en('preset.spotifyBlocked.badge')}: ${tipText('refused')}`);
      await expect(badge(page, 5)).toHaveAccessibleName(`${en('musicServices.tab.signInAgain')}: ${tipText('login')}`);
      // No account id on the page.
      const text = await page.locator('#presets').innerText();
      expect(text).not.toContain(BEN);
      expect(text).not.toContain(NONAME);
      // Both looks side by side, no tooltip open.
      await shot(page, `after-${ui2 ? 'ui2' : 'classic'}-en-badges`);
    });

    test('2. the tile keeps its height and the key number shows in full', async ({ app }) => {
      const { page } = app;
      await expect(badge(page, 2)).toBeVisible();
      const h = async (slot) => (await tile(page, slot).boundingBox()).height;
      expect(Math.abs((await h(2)) - (await h(3)))).toBeLessThanOrEqual(0.5);
      expect(Math.abs((await h(5)) - (await h(6)))).toBeLessThanOrEqual(0.5);
      // Nothing in the head runs out of the tile.
      const out = await tile(page, 2).evaluate((t) => {
        const r = t.getBoundingClientRect();
        return [...t.querySelectorAll('.preset-head *')].some((e) => e.getBoundingClientRect().right > r.right + 1);
      });
      expect(out).toBe(false);
      // Under the name, so the key number in the head shows in full (#1587).
      await expect(tile(page, 5).locator('.preset-text .preset-badge .key-blocked')).toBeVisible();
      await expect(tile(page, 5).locator('.preset-head .key-blocked')).toHaveCount(0);
      const cut = await tile(page, 5).locator('.preset-head .num').evaluate((n) => n.scrollWidth > n.clientWidth + 1);
      expect(cut).toBe(false);
    });

    test('3. the tooltip opens on hover and on keyboard focus, and Escape closes it', async ({ app }) => {
      const { page } = app;
      await badge(page, 2).hover();
      await expect(tip(page)).toBeVisible();
      await expect(tip(page)).toHaveText(tipText('refused'));
      await shot(page, `after-${ui2 ? 'ui2' : 'classic'}-en`);
      await page.mouse.move(5, 5);
      await expect(tip(page)).toBeHidden();
      await badge(page, 5).focus();
      await expect(tip(page)).toBeVisible();
      await expect(tip(page)).toHaveText(tipText('login'));
      await page.keyboard.press('Escape');
      await expect(tip(page)).toBeHidden();
      // The tooltip sits inside the window.
      await badge(page, 2).hover();
      const b = await tip(page).boundingBox();
      expect(b.x).toBeGreaterThanOrEqual(0);
      expect(b.x + b.width).toBeLessThanOrEqual(1240);
    });

    test('4. a press on the badge never plays the key', async ({ app, mock }) => {
      const { page } = app;
      await mock.resetCalls();
      await badge(page, 2).click();
      await expect(tip(page)).toBeVisible();
      await badge(page, 2).focus();
      await page.keyboard.press('Enter');
      // Enter toggles the open tooltip shut: once it is hidden, the key
      // handler has run, and it must not have played the key.
      await expect(tip(page)).toBeHidden();
      expect(await mock.count('PlaySlot')).toBe(0);
    });
  });

  test.describe(`Blocked Spotify keys, ${layout}: an older agent`, () => {
    test.use({ ui2, viewport: { width: 1240, height: 900 }, scenario: scenario(null) });

    test('5. draws no badge without the list', async ({ app }) => {
      const { page } = app;
      await expect(tile(page, 2)).toBeVisible();
      await expect(page.locator('#presets .key-blocked')).toHaveCount(0);
      await shot(page, `before-${ui2 ? 'ui2' : 'classic'}-en`);
    });
  });
}

test.describe('Blocked Spotify keys in German', () => {
  test.use({ ui2: true, appLocale: 'de', viewport: { width: 1240, height: 900 }, scenario: scenario() });

  test('6. says it in German, du-form', async ({ app }) => {
    const { page } = app;
    await expect(badge(page, 2).locator('.key-blocked-word')).toHaveText('Gesperrt');
    await badge(page, 2).hover();
    await expect(tip(page)).toHaveText(tipText('refused', 'de'));
    await expect(tip(page)).toContainText('Du kannst');
    await shot(page, 'after-ui2-de');
  });
});

test.describe('Blocked Spotify keys in German, before', () => {
  test.use({ ui2: true, appLocale: 'de', viewport: { width: 1240, height: 900 }, scenario: scenario(null) });

  test('7. no badge from an agent without the list', async ({ app }) => {
    const { page } = app;
    await expect(tile(page, 2)).toBeVisible();
    await expect(page.locator('#presets .key-blocked')).toHaveCount(0);
    await shot(page, 'before-ui2-de');
  });
});

test.describe('Blocked Spotify keys, right to left', () => {
  test.use({ ui2: true, appLocale: 'ar', viewport: { width: 1240, height: 900 }, scenario: scenario() });

  test('8. the badge and its tooltip stay inside the window', async ({ app }) => {
    const { page } = app;
    await expect(badge(page, 2)).toBeVisible();
    await badge(page, 2).hover();
    await expect(tip(page)).toBeVisible();
    const b = await tip(page).boundingBox();
    expect(b.x).toBeGreaterThanOrEqual(0);
    expect(b.x + b.width).toBeLessThanOrEqual(1240);
    const t = await tile(page, 2).boundingBox();
    const g = await badge(page, 2).boundingBox();
    expect(g.x).toBeGreaterThanOrEqual(t.x);
    expect(g.x + g.width).toBeLessThanOrEqual(t.x + t.width);
  });
});

for (const theme of ['light', 'contrast']) {
  for (const ui2 of [true, false]) {
    test.describe(`Blocked Spotify keys, ${ui2 ? 'UI 2.0' : 'classic'}, ${theme} theme`, () => {
      test.use({ ui2, theme, viewport: { width: 1240, height: 900 }, scenario: scenario() });

      test('10. the badge reads in the theme: its own colour, an edge, and the word', async ({ app }) => {
        const { page } = app;
        await expect(badge(page, 2)).toBeVisible();
        const look = await badge(page, 2).evaluate((el) => {
          const cs = getComputedStyle(el);
          const tile = getComputedStyle(el.closest('.preset'));
          return { color: cs.color, edge: cs.borderTopColor, edgeWidth: cs.borderTopWidth, tileBg: tile.backgroundColor };
        });
        expect(look.color).not.toBe(look.tileBg);
        expect(look.edge).not.toBe('rgba(0, 0, 0, 0)');
        expect(look.edgeWidth).toBe('1px');
        await expect(badge(page, 2).locator('.key-blocked-word')).toHaveText(en('preset.spotifyBlocked.badge'));
        // The rejected login is drawn in the warning colour, not the refusal's
        // red (#2318).
        const loginColor = await badge(page, 5).evaluate((el) => getComputedStyle(el).color);
        expect(loginColor).not.toBe(look.color);
        expect(loginColor).not.toBe(look.tileBg);
        await badge(page, 2).hover();
        await expect(tip(page)).toBeVisible();
        await shot(page, `after-${ui2 ? 'ui2' : 'classic'}-en-${theme}`);
      });
    });
  }
}

test.describe('Blocked Spotify keys in the UI 2.0 key editor', () => {
  test.use({ ui2: true, viewport: { width: 1240, height: 900 }, scenario: scenario(BLOCKED, speakersScenario()) });

  test('9. the editor marks the key and says why for the chosen one', async ({ app }) => {
    const { page } = app;
    await page.locator('#ui2Tabs .ui2-nav-item[data-view="speakers"]').click();
    await page.locator('#ui2SpkAll').click();
    await page.locator(`#view-speakers .spl-open[data-host="${LR.host}"]`).click();
    await page.locator('#ui2SpkTab-keys').click();
    const ed = page.locator('#ui2KeyEditor');
    const k2 = ed.locator('.kae-key[data-slot="2"]');
    await expect(k2.locator('.key-blocked')).toBeVisible();
    await expect(k2).toContainText(en('preset.spotifyBlocked.badge'));
    await expect(ed.locator('.kae-key[data-slot="3"] .key-blocked')).toHaveCount(0);
    await k2.click();
    await expect(ed.locator('#kaeHint')).toContainText(tipText('refused'));
    await k2.locator('.key-blocked').hover();
    await expect(tip(page)).toHaveText(tipText('refused'));
    if (SHOTS) await page.locator('#ui2KeyEditor .kae-keyrows').screenshot({ path: `${SHOTS}/after-ui2-editor-en.png`, animations: 'disabled' });
  });
});

// A key saved without an account (while the phone played to the speaker's
// native entry, not the "(STR)" one) plays with the account logged in now.
// With that account refused, it used to read "Blocked" and send its owner to
// Spotify support, although the key has no account of its own (#2318). It
// now reads "No account", amber, and its tooltip says how to give it one.
const NO_ACCOUNT_KEYS = [
  PRESETS[0],
  spotify(2, 'Morning Mix', BEN),
  spotify(3, 'Saved from the native entry', ''),
  PRESETS[3],
];
const noAccountScenario = () => mergeScenario({}, {
  presets: { livingRoom: NO_ACCOUNT_KEYS },
  bindings: {
    SpotifyNowPlaying: {
      value: {
        account: BEN, canRecall: true, product: 'premium', accountNames: { [BEN]: 'Ben' },
        blockedAccounts: [{ account: BEN, kind: 'refused' }],
      },
    },
  },
});
const noAccountTip = (lang = 'en') => {
  const b = bundle(lang);
  return [b['preset.spotifyNoAccount.why'], b['preset.spotifyNoAccount.step'], b['preset.spotifyBlocked.reassign']].join(' ');
};

for (const ui2 of [true, false]) {
  test.describe(`A Spotify key without an account, ${ui2 ? 'UI 2.0' : 'classic'}`, () => {
    test.use({ ui2, viewport: { width: 1240, height: 900 }, scenario: noAccountScenario() });

    test('11. says "No account" and how to fix it, never Spotify support', async ({ app }) => {
      const { page } = app;
      await expect(badge(page, 3)).toBeVisible();
      await expect(badge(page, 3)).toHaveAttribute('data-kind', 'noAccount');
      await expect(badge(page, 3).locator('.key-blocked-word')).toHaveText(en('preset.spotifyNoAccount.badge'));
      // The key of the refused account itself keeps its own badge.
      await expect(badge(page, 2)).toHaveAttribute('data-kind', 'refused');
      await badge(page, 3).hover();
      await expect(tip(page)).toHaveText(noAccountTip());
      await expect(tip(page)).not.toContainText(en('spotify.refusedSupportCopy'));
      // Amber like a rejected login, not the red of a refusal.
      const [own, refused] = await Promise.all([3, 2].map((s) => badge(page, s).evaluate((el) => getComputedStyle(el).color)));
      expect(own).not.toBe(refused);
      await shot(page, `after-${ui2 ? 'ui2' : 'classic'}-en-no-account`);
    });
  });
}

test.describe('A Spotify key without an account, in German', () => {
  test.use({ ui2: true, appLocale: 'de', viewport: { width: 1240, height: 900 }, scenario: noAccountScenario() });

  test('12. says it in German, du-form', async ({ app }) => {
    const { page } = app;
    await expect(badge(page, 3).locator('.key-blocked-word')).toHaveText('Ohne Konto');
    await badge(page, 3).hover();
    await expect(tip(page)).toHaveText(noAccountTip('de'));
    await expect(tip(page)).toContainText('speichere die Taste dann neu');
    await shot(page, 'after-ui2-de-no-account');
  });
});
