// A speaker's name wraps between its words and never inside one, wherever it is
// shown (style.css .name-fit): "Wohnzimmer" with a crown and a Wi-Fi symbol lost
// its last letter to a line of its own. A word wider than its place ends in "…",
// with the whole name as tooltip.
//
//   E2E_PORT=4491 npx playwright test specs/desktop-speaker-names.spec.mjs --project=desktop
//   E2E_SHOTS=<dir> adds pictures of the whole window.

import { test, expect } from '../fixtures.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';
import { noHorizontalOverflow } from '../helpers/layout.mjs';

const SHOTS = process.env.E2E_SHOTS;
const KEYS = ['livingRoom', 'bedroom', 'dining', 'hall', 'garden', 'terraceLeft', 'nursery', 'kitchen', 'office', 'oldAgent'];
const SIGNALS = ['EXCELLENT_SIGNAL', 'GOOD_SIGNAL', 'MARGINAL_SIGNAL', 'POOR_SIGNAL'];
const SETS = {
  german: ['Wohnzimmer', 'Badezimmer', 'Schlafzimmer', 'Hauswirtschaftsraum', 'Dachgeschosswohnzimmer 2', 'Küche/Esszimmer', 'Arbeitszimmer oben', 'Gästezimmer', 'Wohn-Esszimmer', 'Terrasse hinten links'],
  mixed: ['Bibliothèque du rez-de-chaussée', 'Pokój dzienny', 'غرفة المعيشة', 'リビングルームのスピーカー', '客厅里的大音箱和小音箱', 'K', 'Kitchen 🎵', 'SoundTouch20LivingRoom', 'Living room upstairs', 'Łazienka/Korytarz 12'],
  long: ['Donaudampfschifffahrtsgesellschaftsraum2', 'Wohnzimmer oben neben dem Bücherregal 12', 'ABCDEFGHIJKLMNOPQRSTUVWXY', 'Kinderzimmer von Anna', 'The very long name of this speaker here', 'Büro', 'Werkstatt EG', 'Hobby-Musik-Zimmer', 'Partykellerraumbeschallung links', 'Flur'],
};

const scenarioOf = (names, { fixed = true, old = false } = {}) => {
  const lead = [ROSTER[KEYS[0]], ROSTER[KEYS[1]]];
  const zone = { master: lead[0].deviceID, senderIP: lead[0].host, permanent: fixed, permanentToggle: true, members: lead.map((b) => ({ deviceID: b.deviceID, ip: b.host })) };
  return {
    boxes: KEYS,
    current: KEYS[0],
    playing: { [KEYS[0]]: 'PLAY_STATE', [KEYS[1]]: 'PLAY_STATE' },
    zones: { [KEYS[0]]: zone, [KEYS[1]]: zone },
    boxPatches: Object.fromEntries(KEYS.map((k, i) => [k, {
      name: names[i], friendlyName: names[i], wifiSignal: SIGNALS[i % 4], wifiLink: 'wifi', speakerFaults: '', strSilent: false,
      ...(old && i % 2 === 0 ? { version: 'v1.0.10', build: '2026-09-30' } : {}),
    }])),
  };
};

// splitWords lists every name on screen whose line ends inside a word. Chinese
// and Japanese have no spaces and break between any two characters.
const splitWords = (page) => page.evaluate(() => {
  const bad = [];
  const word = /[\p{L}\p{M}\p{N}]/u;
  const free = /[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}ー]/u;
  let seen = 0;
  for (const el of document.querySelectorAll('.name-fit')) {
    if (!el.getClientRects().length || !el.textContent.trim()) continue;
    seen += 1;
    if (!el.title) bad.push(`no tooltip: ${el.textContent}`);
    const walk = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
    let before = null;
    for (let n = walk.nextNode(); n; n = walk.nextNode()) {
      let at = 0;
      for (const ch of n.data) {
        const r = document.createRange();
        r.setStart(n, at);
        r.setEnd(n, at + ch.length);
        at += ch.length;
        const b = r.getBoundingClientRect();
        if (!b.height) { before = null; continue; }
        if (before && b.top > before.bottom - 2 && word.test(ch) && word.test(before.ch) && !free.test(ch) && !free.test(before.ch)) {
          bad.push(`${el.className}: "${el.textContent}" breaks at ${before.ch}|${ch}`);
        }
        before = { ch, bottom: b.bottom };
      }
    }
  }
  return { seen, bad };
});

const sidebarRows = (page) => page.locator('#ui2SpkLists .ui2-spk-row');

for (const [set, names] of Object.entries(SETS)) {
  for (const scale of ['1', '2', '3']) {
    for (const old of [false, true]) {
      test.describe(`${set}, text size ${scale}${old ? ', with Update' : ''}`, () => {
        test.use({ ui2: true, scale, appLocale: set === 'mixed' ? 'ar' : 'de', theme: old ? 'dark' : 'light', viewport: { width: 1000, height: 740 }, scenario: scenarioOf(names, { old }) });
        test('no name breaks inside a word, in any list', async ({ app }) => {
          const { page } = app;
          await expect(sidebarRows(page)).toHaveCount(KEYS.length);
          await expect(page.locator('#ui2SpkLists .ui2-spk-pinned.is-group .ui2-spk-wifi')).toHaveCount(2, { timeout: 15_000 });
          const check = async (where, least) => {
            const got = await splitWords(page);
            expect(got.bad, where).toEqual([]);
            expect(got.seen, where).toBeGreaterThanOrEqual(KEYS.length + least);
            await noHorizontalOverflow(page);
            if (SHOTS) await page.screenshot({ path: `${SHOTS}/names-${set}-${scale}-${old ? 'update' : 'plain'}-${where}.png` });
          };
          await check('sidebar', 0);
          // The name is never cut while the Wi-Fi symbol could make room.
          const cut = await sidebarRows(page).evaluateAll((rows) => rows.filter((li) => {
            const text = li.querySelector('.ui2-spk-text');
            if (!text.classList.contains('is-short')) return false;
            const probe = text.cloneNode(true);
            probe.className = '';
            probe.style.cssText = 'position:absolute;white-space:nowrap;visibility:hidden';
            text.parentElement.appendChild(probe);
            const own = probe.offsetWidth;
            probe.remove();
            const pick = li.querySelector('.ui2-spk-pick');
            return own < pick.clientWidth - text.offsetLeft - 40;
          }).map((li) => li.textContent));
          expect(cut).toEqual([]);

          await page.locator('#ui2Tabs .ui2-nav-item[data-view="speakers"]').click();
          await expect(page.locator('#ui2SpkPageName')).toHaveText(names[0]);
          await check('page', 1);
          await page.locator('#ui2SpkAll').click();
          await expect(page.locator('#view-speakers .spl-name').first()).toBeVisible();
          await check('list', 5);
          await page.locator('#ui2SpkSubnav .spa-sub[data-route="groups"]').click();
          await expect(page.locator('#view-multiroom .ui2-grp-card').first()).toBeVisible();
          await check('groups', 2);
        });
      });
    }
  }
}

test.describe('the usual names', () => {
  test.use({ ui2: true, appLocale: 'de', scenario: scenarioOf(SETS.german) });
  test('the marks give way, the name stays whole', async ({ app }) => {
    const { page } = app;
    await expect(page.locator('#ui2SpkLists .ui2-spk-pinned.is-group .ui2-spk-wifi')).toHaveCount(2, { timeout: 15_000 });
    const rows = await sidebarRows(page).evaluateAll((els) => els.map((li) => {
      const text = li.querySelector('.ui2-spk-text');
      const wifi = li.querySelector('.ui2-spk-wifi');
      const act = li.querySelector('.ui2-spk-act');
      const mid = (e) => { const r = e.getBoundingClientRect(); return r.top + r.height / 2; };
      return {
        name: text.textContent, short: text.classList.contains('is-short'), height: li.offsetHeight,
        wifiOver: !!wifi && wifi.getBoundingClientRect().left < text.getBoundingClientRect().right - 1 && wifi.getBoundingClientRect().top < text.getBoundingClientRect().bottom - 4,
        actOff: act ? Math.abs(mid(act) - mid(li)) : 0,
      };
    }));
    const msg = JSON.stringify(rows);
    for (const r of rows) {
      expect(r.wifiOver, msg).toBe(false);
      expect(r.actOff, msg).toBeLessThanOrEqual(1);
      expect(r.height, msg).toBeLessThanOrEqual(66);
      if (['Wohnzimmer', 'Badezimmer', 'Schlafzimmer', 'Gästezimmer'].includes(r.name)) expect(r.short, msg).toBe(false);
    }
  });
});
