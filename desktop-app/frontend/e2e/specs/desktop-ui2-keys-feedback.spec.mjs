// The key tiles of the UI 2.0 preview report in their own line (#1286 phase 5,
// docs/UI-2.0.md rules 2 and 3): a recall the speaker refused, a save from a
// hold (the hold saves what plays, as in the classic layout),
// a rename and the Transfer say what happened where it happened, named with
// the key and the speaker, done only after the speaker's read-back, and the
// keyboard stays on the key. The last block checks the current layout.
//
//   E2E_PORT=4182 npx playwright test specs/desktop-ui2-keys-feedback.spec.mjs

import { test, expect } from '../fixtures.mjs';
import { onHost } from '../helpers/mockclient.mjs';
import { settle, runFor } from '../helpers/clock.mjs';
import { en } from '../helpers/i18n.mjs';
import { pressTransfer } from '../helpers/keyactions.mjs';
import { PRESETS, ROSTER } from '../../testkit/demo-data.mjs';

const LR = ROSTER.livingRoom;
const BR = ROSTER.bedroom;
const tile = (page, slot) => page.locator(`#presets .preset[data-slot="${slot}"]`);
const line = (page, slot) => tile(page, slot).locator('.ui2-key-status');

// holdKey presses a key tile for longer than the 1.1 s hold that saves what
// plays, on the page clock (the fakeClock option).
async function holdKey(page, slot) {
  await tile(page, slot).locator('.preset-body').hover();
  await page.mouse.down();
  await runFor(page, 1_300);
  await page.mouse.up();
}

// holdToSave is the same save in the UI 2.0 preview, where the hold saves
// what plays straight onto the key too (ui2keyedit.js holdAction, since 25
// November 2026), and opens no choices.
// renameFromChoices opens the key's choices from the keyboard and picks Rename.
async function renameFromChoices(page, slot) {
  await tile(page, slot).locator('.preset-body').focus();
  await page.keyboard.press('Shift+Enter');
  const ren = page.locator('#ui2KeyEdit [data-ke="rename"]');
  await expect(ren).toBeVisible();
  await ren.focus();
  await page.keyboard.press('Enter');
}

async function holdToSave(page, slot) {
  await holdKey(page, slot);
  await expect(page.locator('#ui2KeyEdit')).toBeHidden();
}

// Key 6 is not one of STR's keys but the speaker's own (a Deezer mix), which
// a press recalls through the speaker's hardware key.
const NATIVE = {
  presets: { livingRoom: PRESETS.filter((p) => p.slot !== 6) },
  bindings: {
    BoxPresets: { value: [{ slot: 6, name: 'Deezer Mix', source: 'DEEZER', location: 'deezer:mix' }] },
    RecallBoxPreset: { error: 'status 503: speaker busy' },
  },
};

test.describe('UI 2.0 key tiles', () => {
  test.use({ ui2: true });

  test.describe('a recall the speaker refuses', () => {
    test.use({ scenario: NATIVE });

    test('1. says so in the key, not in the error dialog, and the keyboard stays on the key', async ({ app, mock }) => {
      const { page } = app;
      const body = tile(page, 6).locator('.preset-body');
      await expect(body).toHaveAttribute('role', 'button');
      await expect(line(page, 6)).toHaveAttribute('role', 'status');
      await expect(line(page, 6)).toHaveText('');
      await body.focus();
      await page.keyboard.press('Enter');
      await mock.expectCalled('RecallBoxPreset', { pred: (c) => onHost(LR.host)(c) && c.args[2] === 6 });
      await expect(line(page, 6)).toContainText(`Key 6 did not start on ${LR.friendlyName}.`);
      await expect(line(page, 6)).toHaveClass(/is-error/);
      // The reason shows first in the tile (discussion #2434); the sentence
      // with key and speaker is the tooltip and is read out by a screen reader.
      const shown = await line(page, 6).evaluate((el) => el.firstChild.nodeValue);
      expect(shown).toMatch(/^Did not start: \S/);
      expect(shown).not.toContain(LR.friendlyName);
      await expect(line(page, 6)).toHaveAttribute('title', new RegExp(`^Key 6 did not start on ${LR.friendlyName}\\. `));
      await expect(line(page, 6).locator('.u-sr-only')).toContainText(`Key 6 did not start on ${LR.friendlyName}.`);
      await expect(page.locator('#errorModal')).toBeHidden();
      await expect.poll(() => page.evaluate(() => {
        const a = document.activeElement;
        return a && a.closest('.preset') ? a.closest('.preset').dataset.slot : '';
      })).toBe('6');
      // The other keys say nothing.
      await expect(line(page, 3)).toHaveText('');
    });
  });

  test.describe('hold-to-save', () => {
    test.use({ fakeClock: true });

    test('2. says done only after the speaker read the key back', async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 9_000);
      await expect(tile(page, 4)).toContainText('Jazz24');
      // The read-back takes a moment, so the line can be seen before it.
      await mock.set('GetPresets', { delayMs: 1500 });
      await mock.resetCalls();
      await holdToSave(page, 4);
      // Living Room plays its key 2, so the hold copies key 2 onto key 4.
      await mock.expectCalled('SetPreset', { pred: (c) => onHost(LR.host)(c) && c.args[2] === 4 });
      await expect(line(page, 4)).toHaveText(en('ui2.radio.saving', { n: 4, speaker: LR.friendlyName }));
      await runFor(page, 2_000);
      await expect(line(page, 4)).toHaveText(en('ui2.radio.saved', { n: 4, speaker: LR.friendlyName }));
      await expect(line(page, 4)).toHaveClass(/is-ok/);
      await expect(tile(page, 4)).toContainText('Best Of Rock.FM');
      await expect(page.locator('#toast')).not.toHaveClass(/show/);
      // The done leaves after a few seconds; the key's station says it (#2122).
      await runFor(page, 6_500);
      await expect(line(page, 4)).toHaveText('');
      await expect(tile(page, 4)).toContainText('Best Of Rock.FM');
    });
  });

  test.describe('a save the speaker does not keep', () => {
    // The speaker answers the save but its list still has the old station.
    test.use({ fakeClock: true, scenario: { bindings: { SetPreset: { value: null } } } });

    test('3. is not called done', async ({ app }) => {
      const { page } = app;
      await settle(page, 9_000);
      await holdToSave(page, 4);
      await runFor(page, 1_000);
      await expect(line(page, 4)).toHaveText(en('ui2.radio.notConfirmed', { n: 4, speaker: LR.friendlyName }));
      await expect(line(page, 4)).toHaveClass(/is-warn/);
      await expect(page.locator('#toast')).not.toHaveClass(/show/);
      // A warning stays longer than a done, long enough to read it...
      await runFor(page, 7_000);
      await expect(line(page, 4)).toHaveText(en('ui2.radio.notConfirmed', { n: 4, speaker: LR.friendlyName }));
      // ...and then goes: it answers one save and is no state of the key
      // (discussion #2434, a save notice still on the key half an hour later).
      await runFor(page, 14_000);
      await expect(line(page, 4)).toHaveText('');
    });
  });

  test.describe('a Spotify stream no account on the speaker can play', () => {
    // Discussion #2434: the agent refuses the key before anything is stored
    // (spotifysavegate.go). The tile says so in two short lines, without
    // "Key 3 of Living Room was not changed" (the note sits in key 3), and
    // the steps are its tooltip and are read out by a screen reader.
    test.use({ fakeClock: true });

    test('3b. says so in two short lines in the key, with the steps as the tooltip and for a screen reader', async ({ app, mock }) => {
      const { page } = app;
      const PLAYLIST = 'spotify:playlist:37i9dQZF1DXcBWIGoYBM5M';
      const location = `/playback/container/${Buffer.from(PLAYLIST).toString('base64')}`;
      await page.evaluate(([h, it]) => {
        window.__strMock.state.playing[h] = 'PLAY_STATE';
        window.__strMock.state.item[h] = it;
      }, [LR.host, { source: 'SPOTIFY', location, name: 'Creed Popular', art: '' }]);
      await mock.set('SpotifyNowPlaying', { value: { context: PLAYLIST, account: 'acct', canRecall: true, premiumRequired: true, product: 'free', keySaveGate: true } });
      await mock.set('SaveSpotifyPreset', { error: 'status 422: {"code":"spotify-key-account-cannot-play","error":"The Spotify account on this speaker cannot play keys here.","reason":"free"}' });
      await settle(page, 9_000);
      await holdToSave(page, 3);
      await mock.expectCalled('SaveSpotifyPreset', { pred: (c) => onHost(LR.host)(c) && c.args[2] === 3 && c.args[4] === PLAYLIST });
      await runFor(page, 500);
      const short = en('preset.spotifyKeyRefused');
      const full = `${en('preset.spotifyKeyRefusedAccount')} ${en('preset.spotifyKeyRefusedHelp')}`;
      expect(short).toBe("Stream not saved to key: Connect a Spotify Premium account to the speaker's (STR) entry.");
      // What shows: the short words only, in the error colour.
      await expect(line(page, 3)).toHaveClass(/is-error/);
      await expect(line(page, 3)).toHaveAttribute('role', 'status');
      await expect(line(page, 3)).toHaveAttribute('title', full);
      expect(await line(page, 3).evaluate((el) => el.firstChild.nodeValue)).toBe(short);
      await expect(line(page, 3)).not.toContainText(LR.friendlyName);
      // What a screen reader reads: the short words and then the steps.
      await expect(line(page, 3).locator('.u-sr-only')).toHaveText(full);
      await expect(line(page, 3)).toHaveText(`${short} ${full}`);
      const access = await line(page, 3).evaluate((el) => el.innerText);
      expect(access).toContain(short);
      // No more than two lines of the tile, whatever the length.
      const fit = await line(page, 3).evaluate((el) => {
        const cs = getComputedStyle(el);
        return { h: el.getBoundingClientRect().height, lh: parseFloat(cs.lineHeight) };
      });
      expect(fit.h).toBeLessThanOrEqual(2 * fit.lh + 1);
      if (process.env.STR_SHOT) await tile(page, 3).screenshot({ path: process.env.STR_SHOT });
      await expect(page.locator('#errorModal')).toBeHidden();
      // The key is untouched.
      await expect(tile(page, 3)).not.toContainText('Creed Popular');
    });

    // #2676: a hold while the speaker plays through its OWN Spotify entry (no
    // "(STR)") saves the playlist, and the key plays it later with the login of
    // the (STR) entry, which may be another account. The speaker never says
    // which account plays on its own entry, so the save says which login the
    // key plays with, and does not refuse.
    test('3e. a save from the speaker\'s own Spotify entry names the (STR) login the key plays with', async ({ app, mock }) => {
      const { page } = app;
      const PLAYLIST = 'spotify:playlist:1olnmZsYtBu0DuIldoHD5a';
      const ACCOUNT = '31usufq7k2vbx9mzt4hl0pwnae';
      const location = `/playback/container/${Buffer.from(PLAYLIST).toString('base64')}`;
      await page.evaluate(([h, it]) => {
        window.__strMock.state.playing[h] = 'PLAY_STATE';
        window.__strMock.state.item[h] = it;
      }, [LR.host, { source: 'SPOTIFY', location, name: 'the most coffee shop playlist ever', art: '' }]);
      await mock.set('SpotifyNowPlaying', { value: { context: '', account: ACCOUNT, canRecall: true, premiumRequired: false, product: 'premium', keySaveGate: true } });
      await settle(page, 9_000);
      await holdToSave(page, 3);
      await mock.expectCalled('SaveSpotifyPreset', { pred: (c) => onHost(LR.host)(c) && c.args[2] === 3 && c.args[4] === PLAYLIST && c.args[5] === ACCOUNT });
      await runFor(page, 2_000);
      const note = en('preset.spotifyKeyOwnEntryNamed', { account: en('spotify.accountIdPrefix', { id: '31usuf\u2026' }) });
      expect(note).toBe("Saved. The key will play this with the Spotify login of this speaker's (STR) entry (Account 31usuf\u2026), not with the account playing on the speaker's own Spotify entry right now.");
      await expect(line(page, 3)).toHaveAttribute('title', new RegExp(note.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')));
      await expect(tile(page, 3)).toContainText('the most coffee shop playlist ever');
      await expect(page.locator('#errorModal')).toBeHidden();
      if (process.env.STR_SHOT) await tile(page, 3).screenshot({ path: process.env.STR_SHOT });
    });

    test('3c. any long key note stops after two lines, the whole text stays its tooltip', async ({ app }) => {
      const { page } = app;
      await settle(page, 9_000);
      const long = 'A long note about this key. '.repeat(12).trim();
      // Any note goes through the same line (keyReport); a note this long is
      // put there the way a key action does it.
      await page.evaluate(([text]) => {
        const l = document.querySelector('#presets .preset[data-slot="2"]');
        const p = document.createElement('p');
        p.className = 'ui2-key-status is-warn';
        p.setAttribute('role', 'status');
        p.textContent = text;
        p.title = text;
        l.appendChild(p);
      }, [long]);
      const fit = await line(page, 2).last().evaluate((el) => {
        const cs = getComputedStyle(el);
        return { h: el.getBoundingClientRect().height, lh: parseFloat(cs.lineHeight), full: el.scrollHeight };
      });
      expect(fit.full).toBeGreaterThan(2 * fit.lh + 1);
      expect(fit.h).toBeLessThanOrEqual(2 * fit.lh + 1);
      await expect(line(page, 2).last()).toHaveAttribute('title', long);
    });
  });

  test.describe('a save the speaker refuses', () => {
    test.use({ fakeClock: true, scenario: { bindings: { SetPreset: { error: 'status 500: speaker busy' } } } });

    test('3d. shows the reason first in the key, the key and speaker in the tooltip and for a screen reader', async ({ app }) => {
      const { page } = app;
      await settle(page, 9_000);
      await holdToSave(page, 4);
      await runFor(page, 500);
      await expect(line(page, 4)).toHaveClass(/is-error/);
      const shown = await line(page, 4).evaluate((el) => el.firstChild.nodeValue);
      expect(shown).toMatch(/^Not changed: \S/);
      expect(shown).not.toContain(LR.friendlyName);
      const full = await line(page, 4).getAttribute('title');
      expect(full).toMatch(new RegExp(`^Key 4 of ${LR.friendlyName} was not changed: \\S`));
      await expect(line(page, 4).locator('.u-sr-only')).toHaveText(full);
      const fit = await line(page, 4).evaluate((el) => ({ h: el.getBoundingClientRect().height, lh: parseFloat(getComputedStyle(el).lineHeight) }));
      expect(fit.h).toBeLessThanOrEqual(2 * fit.lh + 1);
      if (process.env.STR_SHOT) await tile(page, 4).screenshot({ path: process.env.STR_SHOT });
      await expect(page.locator('#errorModal')).toBeHidden();
    });
  });

  // The UI 2.0 tile has no rename icon (#1587): the keyboard renames through
  // the key's choices, Shift+Enter on the key and then Rename.
  test('4. a rename from the keyboard is confirmed in the key, and the keyboard is back on the key', async ({ app, mock }) => {
    const { page } = app;
    // The mock has no rename of its own: the speaker's list takes the new name
    // while the call is out, after it was sent and before it answered.
    await mock.set('RenamePreset', { delayMs: 2_000, value: null });
    await expect(tile(page, 3).locator('.ren')).toHaveCount(0);
    await renameFromChoices(page, 3);
    const input = page.locator('#presetRenameInput');
    await expect(input).toBeFocused();
    await input.fill('Morning News');
    await page.keyboard.press('Enter');
    await mock.expectCalled('RenamePreset', { pred: (c) => c.args[2] === 3 && c.args[3] === 'Morning News' });
    await expect(line(page, 3)).not.toHaveText(en('ui2.feedback.keyRenamed', { n: 3, speaker: LR.friendlyName, name: 'Morning News' }));
    await page.evaluate(([host]) => {
      const list = window.__strMock.state.presets[host];
      const p = list && list.find((x) => x.slot === 3);
      if (p) p.name = 'Morning News';
    }, [LR.host]);
    await expect(line(page, 3)).toHaveText(en('ui2.feedback.keyRenamed', { n: 3, speaker: LR.friendlyName, name: 'Morning News' }), { timeout: 10_000 });
    await expect(page.locator('#toast')).not.toHaveClass(/show/);
    await expect.poll(() => page.evaluate(() => {
      const a = document.activeElement;
      return a && a.closest('.preset') ? `${a.closest('.preset').dataset.slot}:${a.classList.contains('preset-body') ? 'body' : a.className}` : '';
    })).toBe('3:body');
  });

  test('4b. a rename the speaker accepts but does not keep is not called done', async ({ app, mock }) => {
    const { page } = app;
    // RenamePreset answers, but the speaker's list keeps the old name.
    await mock.set('RenamePreset', { value: null });
    const before = await page.evaluate(([host]) => {
      const list = window.__strMock.state.presets[host];
      const p = list && list.find((x) => x.slot === 3);
      return p ? p.name : '';
    }, [LR.host]);
    expect(before).not.toBe('Morning News');
    await renameFromChoices(page, 3);
    await page.locator('#presetRenameInput').fill('Morning News');
    await page.keyboard.press('Enter');
    await mock.expectCalled('RenamePreset', { pred: (c) => c.args[2] === 3 && c.args[3] === 'Morning News' });
    await expect(line(page, 3)).toHaveText(en('ui2.radio.notConfirmed', { n: 3, speaker: LR.friendlyName }), { timeout: 10_000 });
    await expect(line(page, 3)).toHaveClass(/is-warn/);
    await expect(line(page, 3)).not.toHaveText(en('ui2.feedback.keyRenamed', { n: 3, speaker: LR.friendlyName, name: 'Morning News' }));
    await expect(page.locator('#toast')).not.toHaveClass(/show/);
  });

  test.describe('Transfer to a speaker without keys', () => {
    test.use({ scenario: { presets: { bedroom: [] } } });

    test('5. Transfer reports under the keys heading, naming both speakers', async ({ app, mock }) => {
      const { page } = app;
      await mock.resetCalls();
      await pressTransfer(page);
      await page.locator('#presetXferTarget').selectOption(`${BR.host}|${BR.port}`);
      await page.locator('#warnConfirm').click();
      // UI 2.0 first reviews the copy (desktop-ui2-copy-keys-review.spec.mjs),
      // naming the speaker the keys come from, and copies those keys on Copy.
      await expect(page.locator('#ui2XferReview')).toContainText(en('ui2.keyReview.intro', { source: LR.friendlyName }));
      await page.locator('#ui2XferReviewCopy').click();
      await mock.expectCalled('CopyPresetKeysAcrossBoxes', { pred: (c) => c.args[0] === LR.host && c.args[2] === BR.host });
      const status = page.locator('#ui2XferStatus');
      await expect(status).toHaveAttribute('role', 'status');
      // Bedroom keeps one row: keys 1 to 6 go, the two keys pressed twice cannot.
      await expect(status).toHaveText(
        en('presets.keyCopyCopied', { target: BR.friendlyName, keys: [1, 2, 3, 4, 5, 6].map((n) => en('preset.key', { n })).join(', ') }) + ' '
        + en('presets.keyCopyNotKept', { target: BR.friendlyName, keys: [1, 3].map((n) => en('preset.row2.key', { num: n + 6, n })).join(', ') }),
      );
      await expect(status).toHaveClass(/is-warn/);
      await expect(page.locator('#toast')).not.toHaveClass(/show/);
    });
  });
});

test.describe('current layout', () => {
  test.describe('a recall the speaker refuses', () => {
    test.use({ scenario: NATIVE });

    test('6. keeps its error dialog and draws no key line', async ({ app }) => {
      const { page } = app;
      const body = tile(page, 6).locator('.preset-body');
      await body.click();
      await expect(page.locator('#errorModal')).toBeVisible();
      await expect(page.locator('#presets .ui2-key-status')).toHaveCount(0);
    });
  });

  test.describe('hold-to-save', () => {
    test.use({ fakeClock: true });

    test('7. keeps its toast', async ({ app }) => {
      const { page } = app;
      await settle(page, 9_000);
      await holdKey(page, 4);
      await runFor(page, 500);
      await expect(page.locator('#toast')).toHaveClass(/show/);
      await expect(page.locator('#presets .ui2-key-status')).toHaveCount(0);
    });
  });
});
