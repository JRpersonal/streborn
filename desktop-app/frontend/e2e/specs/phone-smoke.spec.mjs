// phone-smoke: the phone remote (internal/webui/assets/index.html, the page
// every STR speaker serves on :8888) boots on testkit/phone-mock.mjs, every
// tab opens, search, a preset tap and the group card reach the agent paths
// they should, both first-class languages render without raw keys or
// overflow, a failed preset read shows the offline note, and an axe scan of
// the Play tab stays inside baselines/a11y-phone.json.
//
// Owns baselines/a11y-phone.json and baselines/unmocked-phone.json.

import { test, expect } from '../fixtures.mjs';
import { expectDriftList } from '../helpers/mockclient.mjs';
import { KILL_ANIM, scan } from '../helpers/a11y.mjs';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { PHONE, STATUS_IDLE } from '../../testkit/demo-data.mjs';

const UNMOCKED_FILE = 'baselines/unmocked-phone.json';
// E2E_SHOTS=<dir> also saves a screenshot of Play in standby there.
const SHOTS = process.env.E2E_SHOTS || '';

const TABS = ['Play', 'Browse', 'Speakers', 'More'];

// The tab buttons of the bottom bar; each one shows its #panel<Name>.
async function openTab(page, name) {
  await page.locator('#tab' + name).click();
  await expect(page.locator('#panel' + name)).toBeVisible();
  await expect(page.locator('#panel' + name)).not.toHaveAttribute('hidden', /.*/);
  await expect(page.locator('#tab' + name)).toHaveAttribute('aria-selected', 'true');
}

// The page shows the Speakers tab only once it knows other speakers.
async function speakersTabReady(page) {
  await expect(page.locator('#tabSpeakers')).toBeVisible();
}

async function bootDone(page) {
  await expect(page.locator('#presets .preset.has-art')).toHaveCount(6);
}

// Text the page shows (text nodes and the labelling attributes) that is
// exactly one of the page's own en dictionary keys (I18N.en, I18N2.en), or
// that still carries a {{ }} placeholder. Hidden panels count too: their text
// is filled by the same applyStaticI18n pass.
function rawTextProblems() {
  const keys = new Set([
    ...Object.keys((window.I18N && window.I18N.en) || {}),
    ...Object.keys((window.I18N2 && window.I18N2.en) || {}),
  ]);
  const out = [];
  const check = (where, s) => {
    const v = String(s || '').trim();
    if (!v) return;
    if (keys.has(v)) out.push(`${where}: raw key "${v}"`);
    if (/\{\{|\}\}/.test(v)) out.push(`${where}: placeholder in "${v.slice(0, 80)}"`);
  };
  const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
  for (let n = walker.nextNode(); n; n = walker.nextNode()) {
    const p = n.parentElement;
    if (!p || p.closest('script,style,template,noscript')) continue;
    check(`<${p.tagName.toLowerCase()}${p.id ? '#' + p.id : ''}>`, n.nodeValue);
  }
  for (const el of document.body.querySelectorAll('[aria-label],[title],[placeholder],[alt]')) {
    for (const a of ['aria-label', 'title', 'placeholder', 'alt']) {
      if (el.hasAttribute(a)) check(`${el.tagName.toLowerCase()}${el.id ? '#' + el.id : ''}[${a}]`, el.getAttribute(a));
    }
  }
  return out;
}

test.describe('boot and tabs', () => {
  test('boots with six presets with art and the speaker name', async ({ phone }) => {
    const { page } = phone;
    await bootDone(page);
    await expect(page.locator('#devName')).toHaveText(PHONE.SETTINGS.info.name);
    await expect(page).toHaveTitle(PHONE.TITLE);
    expect(phone.errors).toEqual([]);
  });

  test('every tab shows its panel', async ({ phone }) => {
    const { page } = phone;
    await bootDone(page);
    await speakersTabReady(page);
    for (const name of [...TABS.slice(1), 'Play']) {
      await openTab(page, name);
      for (const other of TABS.filter((t) => t !== name)) {
        await expect(page.locator('#panel' + other)).toBeHidden();
      }
    }
  });

  test('the agent paths the page asks for without a model stay as listed', async ({ phone }) => {
    const { page, handler } = phone;
    await bootDone(page);
    await speakersTabReady(page);
    for (const name of TABS) await openTab(page, name);
    // Search, so the library search the Browse tab makes is part of the walk.
    await openTab(page, 'Browse');
    await page.locator('#q').fill('rock');
    await page.locator('#btnSearch').click();
    await expect(page.locator('#results .station').first()).toBeVisible();
    // Some of those requests come from background loaders after the tab
    // opened. Wait until the listed ones were seen; a listed path that never
    // comes then fails below as stale, and a new one fails as added.
    let listed = [];
    try { listed = JSON.parse(readFileSync(fileURLToPath(new URL(`../${UNMOCKED_FILE}`, import.meta.url)), 'utf8')); } catch { listed = []; }
    if (listed.length && !process.env.E2E_UPDATE_UNMOCKED) {
      await expect.poll(() => listed.every((n) => handler.unmocked.has(n)), { timeout: 10_000 })
        .toBe(true)
        .catch(() => {});
    } else {
      // Refreshing (or seeding an empty list): take the set once it has not
      // grown for three seconds of polling.
      let last = -1, streak = 0;
      await expect.poll(() => {
        const n = handler.unmocked.size;
        streak = n === last && n > 0 ? streak + 1 : 0;
        last = n;
        return streak;
      }, { timeout: 20_000, intervals: [500] }).toBeGreaterThanOrEqual(6).catch(() => {});
    }
    expectDriftList([...handler.unmocked], UNMOCKED_FILE);
  });
});

test.describe('actions', () => {
  test('a search on Browse lists stations and asks radio-browser for the term', async ({ phone }) => {
    const { page, handler } = phone;
    await bootDone(page);
    await openTab(page, 'Browse');
    await page.locator('#q').fill('rock');
    await page.locator('#btnSearch').click();
    await expect(page.locator('#results .station')).toHaveCount(PHONE.STATIONS.length);
    await expect(page.locator('#results .station').first()).toContainText(PHONE.STATIONS[0].name);
    const rb = handler.calls.filter((c) => /radio-browser\.info\//.test(c.url));
    expect(rb.length).toBeGreaterThan(0);
    expect(rb.some((c) => /[?&]name=rock(&|$)/.test(c.url))).toBe(true);
  });

  test('a tap on preset 1 starts slot 1 on the speaker', async ({ phone }) => {
    const { page, handler } = phone;
    await bootDone(page);
    const before = handler.calls.length;
    await page.locator('#presets .preset').first().click();
    await expect.poll(() => handler.calls.slice(before)
      .filter((c) => c.method === 'POST' && new URL(c.url).pathname.startsWith('/api/play/'))
      .map((c) => new URL(c.url).pathname)).toEqual(['/api/play/1']);
    await expect(page.locator('#presets .preset').first()).toHaveClass(/\bactive\b/);
  });

  // #1920: the Play key of the Bose remote starts a speaker with what it
  // played last. The page's one Play/Pause button did nothing in standby.
  test.describe('on a speaker in standby', () => {
    test.use({ phoneOverrides: {
      '/api/status': { contentType: 'application/xml', body: STATUS_IDLE },
      '/api/box/power': { body: { on: true } },
    } });

    test('Play wakes the speaker with what it played last, and sends nothing else', async ({ phone }) => {
      const { page, handler } = phone;
      await bootDone(page);
      const pp = page.locator('#btnPause');
      await expect(pp).toBeVisible();
      await expect(pp).toBeEnabled();
      await expect(pp).toHaveAttribute('aria-label', 'Play');
      await expect(pp.locator('svg.ic-play')).toBeVisible();
      await expect(pp.locator('svg.ic-pause')).toBeHidden();
      await expect(page.locator('#powerBtn')).toHaveAttribute('aria-pressed', 'false');
      if (SHOTS) await page.screenshot({ path: `${SHOTS}/phone-play-in-standby.png` });
      const before = handler.calls.length;
      const sent = page.waitForRequest((r) => r.method() === 'POST' && new URL(r.url()).pathname === '/api/box/power');
      await pp.click();
      expect(JSON.parse((await sent).postData())).toEqual({ on: true });
      await expect(page.locator('#powerBtn')).toHaveAttribute('aria-pressed', 'true');
      const posts = handler.calls.slice(before).filter((c) => c.method !== 'GET').map((c) => new URL(c.url).pathname);
      expect(posts).toEqual(['/api/box/power']);
      expect(await page.locator('.transport button').count()).toBe(6);
    });
  });

  // The playback, mute and tab buttons draw their icons as SVG in the page's
  // colours. An emoji glyph came from the phone's own font and looked different
  // on every phone.
  test.describe('drawn icons', () => {
    test.use({ phoneOverrides: { '/api/box/mute': { body: { muted: true } } } });

    test('no emoji on the buttons, and the state picks the shape', async ({ phone }) => {
      const { page } = phone;
      await bootDone(page);
      const emoji = await page.evaluate(() => [...document.querySelectorAll('.transport button, #volMute, .tabbar button')]
        .filter((b) => /\p{Extended_Pictographic}/u.test(b.textContent)).map((b) => b.id));
      expect(emoji).toEqual([]);
      for (const id of ['btnPrev', 'btnNext', 'btnShuffle', 'btnRepeat', 'btnStop']) {
        await expect(page.locator(`#${id} svg`)).toBeVisible();
      }
      for (const id of ['tabPlay', 'tabBrowse', 'tabMore']) {
        await expect(page.locator(`#${id} .ti2 svg`)).toBeVisible();
      }
      const pp = page.locator('#btnPause');
      await expect(pp).toHaveAttribute('aria-label', 'Pause');
      await expect(pp.locator('svg.ic-pause')).toBeVisible();
      await expect(pp.locator('svg.ic-play')).toBeHidden();
      const mute = page.locator('#volMute');
      await expect(mute.locator('svg.ic-on')).toBeVisible();
      await expect(mute.locator('svg.ic-off')).toBeHidden();
      await mute.click();
      await expect(mute).toHaveAttribute('aria-pressed', 'true');
      await expect(mute.locator('svg.ic-off')).toBeVisible();
      await expect(mute.locator('svg.ic-on')).toBeHidden();
      const box = await mute.boundingBox();
      expect(box.height).toBeGreaterThanOrEqual(44);
    });
  });

  // #1869: the start volume the desktop app has, on the phone page. The
  // speaker's flash is written once, when the slider is let go.
  test('More shows the start volume and writes it once on release', async ({ phone }) => {
    const { page, handler } = phone;
    await bootDone(page);
    await openTab(page, 'More');
    const slider = page.locator('#startVol');
    await expect(page.locator('#svCard')).toBeVisible();
    await expect(slider).toHaveValue('30');
    await expect(page.locator('#startVolVal')).toHaveText('30');
    const before = handler.calls.length;
    // A drag is a run of input events and one change at the end.
    const drag = (v) => slider.evaluate((el, val) => {
      el.value = val;
      el.dispatchEvent(new Event('input', { bubbles: true }));
    }, v);
    await drag('0');
    await expect(page.locator('#startVolVal')).toHaveText('off');
    await drag('45');
    await expect(page.locator('#startVolVal')).toHaveText('45');
    await slider.dispatchEvent('change');
    await expect(page.locator('#svMsg')).toHaveText('Saved.');
    const posts = handler.calls.slice(before)
      .filter((c) => c.method === 'POST' && new URL(c.url).pathname === '/api/box/start-volume');
    expect(posts.length).toBe(1);
  });

  // - and + beside the start volume: each tap shows the new level at once, and
  // a run of taps is written to the speaker's flash once, with the last level.
  test('the start volume - and + step by one and write once after the taps', async ({ phone }) => {
    const { page, handler } = phone;
    await bootDone(page);
    await openTab(page, 'More');
    await expect(page.locator('#svCard')).toBeVisible();
    await expect(page.locator('#startVolVal')).toHaveText('30');
    await expect(page.locator('#svUp')).toHaveAttribute('aria-label', /Start volume/);
    const before = handler.calls.length;
    const sent = page.waitForRequest((r) => r.method() === 'POST' && new URL(r.url()).pathname === '/api/box/start-volume');
    await page.locator('#svUp').click();
    await page.locator('#svUp').click();
    await page.locator('#svUp').click();
    await page.locator('#svDown').click();
    await expect(page.locator('#startVolVal')).toHaveText('32');
    await expect(page.locator('#startVol')).toHaveValue('32');
    await expect(page.locator('#svMsg')).toHaveText('Saved.');
    const posts = handler.calls.slice(before)
      .filter((c) => c.method === 'POST' && new URL(c.url).pathname === '/api/box/start-volume');
    expect(posts.length).toBe(1);
    expect(JSON.parse((await sent).postData()).volume).toBe(32);
  });
});

// #2783: the ceiling the desktop app has, on the phone page. The loud end is
// "off", and the page's own volume slider stops at the ceiling.
test('More sets the max volume, and the volume slider stops at it', async ({ phone }) => {
  const { page, handler } = phone;
  await bootDone(page);
  await openTab(page, 'More');
  await expect(page.locator('#mvCard')).toBeVisible();
  await expect(page.locator('#maxVolVal')).toHaveText('off');
  await expect(page.locator('#maxVol')).toHaveAttribute('aria-valuetext', 'off');
  const posts = (path, from) => handler.calls.slice(from)
    .filter((c) => c.method !== 'GET' && new URL(c.url).pathname === path);
  const slide = (sel, v) => page.locator(sel).evaluate((el, val) => {
    el.value = val;
    el.dispatchEvent(new Event('input', { bubbles: true }));
  }, v);

  let from = handler.calls.length;
  let sent = page.waitForRequest((r) => r.method() === 'POST' && new URL(r.url()).pathname === '/api/box/max-volume');
  await slide('#maxVol', '60');
  await slide('#maxVol', '40');
  await expect(page.locator('#maxVolVal')).toHaveText('40');
  await page.locator('#maxVol').dispatchEvent('change');
  expect(JSON.parse((await sent).postData()).volume).toBe(40);
  await expect(page.locator('#mvMsg')).toHaveText('Saved.');
  expect(posts('/api/box/max-volume', from).length).toBe(1);
  if (SHOTS) {
    await page.locator('#mvCard').scrollIntoViewIfNeeded();
    await page.screenshot({ path: SHOTS + '/phone-max-volume.png' });
  }

  await openTab(page, 'Play');
  sent = page.waitForRequest((r) => r.method() === 'PUT' && new URL(r.url()).pathname === '/api/box/volume');
  await slide('#vol', '90');
  expect(JSON.parse((await sent).postData()).value).toBe(40);
  await expect(page.locator('#vol')).toHaveValue('40');
  await expect(page.locator('#volval')).toHaveText('40');
});

test.describe('grouped', () => {
  test.use({ phoneGrouped: true });

  test('Speakers lists the peers and shows the group card with its members', async ({ phone }) => {
    const { page } = phone;
    await bootDone(page);
    await speakersTabReady(page);
    await openTab(page, 'Speakers');
    await expect(page.locator('#peers .peer')).toHaveCount(PHONE.PEERS.length);
    await expect(page.locator('#groupCard')).toBeVisible();
    await expect(page.locator('#groupCard #members')).toBeVisible();
    // The crown names the main speaker, and only that one (#2796).
    await expect(page.locator('#members .member').filter({ has: page.getByRole('img', { name: 'Main speaker' }) })).toHaveCount(1);
    await expect(page.locator('#lblGroup svg')).toHaveCount(0);
  });
});

for (const lang of ['en', 'de']) {
  test.describe(`language ${lang}`, () => {
    test.use({ phoneLang: lang });

    test('no raw keys, no placeholders, no sideways scroll on any tab', async ({ phone }) => {
      const { page } = phone;
      await bootDone(page);
      await expect(page.locator('html')).toHaveAttribute('lang', lang);
      await speakersTabReady(page);
      await page.addStyleTag({ content: KILL_ANIM });
      for (const name of TABS) {
        await openTab(page, name);
        expect(await page.evaluate(rawTextProblems), `tab ${name}`).toEqual([]);
        const w = await page.evaluate(() => document.documentElement.scrollWidth);
        expect(w, `tab ${name} scrolls sideways`).toBeLessThanOrEqual(390);
      }
    });
  });
}

// The narrowest phone, every language: a long word in one of them made More
// scroll sideways. Arial, so the answer does not depend on the machine. One
// load each: a language switch in the page leaves the values already shown.
// Then the same with extra large text, where - and + of the two volume
// settings also stay in place when the value goes from "off" to a number.
for (const lang of ['en', 'de', 'nl', 'fr', 'es', 'pl', 'cs', 'tr', 'ar', 'ja', 'lt', 'lv', 'uk', 'zh', 'pt', 'sv', 'da', 'nb', 'fi', 'it', 'zh-Hant']) {
  test.describe(`320px, ${lang}`, () => {
    test.use({ phoneLang: lang, phoneFont: 'arial', viewport: { width: 320, height: 700 } });

    test('no sideways scroll on any tab, also with extra large text', async ({ phone }) => {
      const { page } = phone;
      await bootDone(page);
      await expect(page.locator('html')).toHaveAttribute('lang', { zh: 'zh-Hans', pt: 'pt-BR' }[lang] || lang);
      await speakersTabReady(page);
      await page.addStyleTag({ content: KILL_ANIM });
      for (const scale of ['1', '3']) {
        await page.evaluate((v) => { localStorage.setItem('a11yScale', v); window.a11yApply(); }, scale);
        for (const name of TABS) {
          await openTab(page, name);
          // The max volume card comes with an answer of the speaker.
          if (name === 'More') await expect(page.locator('#mvCard')).toBeVisible();
          const w = await page.evaluate(() => document.documentElement.scrollWidth);
          expect(w, `tab ${name}, text size ${scale}, scrolls sideways`).toBeLessThanOrEqual(320);
        }
        const moved = await page.evaluate(() => {
          const out = [];
          for (const [slider, off, on, ids] of [['startVol', 0, 30, ['svDown', 'svUp']], ['maxVol', 100, 99, ['mvDown', 'mvUp']]]) {
            const el = document.getElementById(slider);
            const at = (v) => {
              el.value = v;
              el.dispatchEvent(new Event('input', { bubbles: true }));
              const card = el.closest('.card').getBoundingClientRect();
              return ids.map((id) => { const b = document.getElementById(id).getBoundingClientRect(); return [b.left - card.left, b.top - card.top].map(Math.round).join(); }).join(' ');
            };
            const a = at(off), b = at(on);
            if (a !== b) out.push(`${slider}: ${a} -> ${b}`);
          }
          return out;
        });
        expect(moved, `- and + move, text size ${scale}`).toEqual([]);
      }
    });
  });
}

test.describe('a failed preset read', () => {
  test.use({ phoneOverrides: { '/api/presets': { status: 500, body: '' } } });

  test('shows the offline note instead of six empty keys', async ({ phone }) => {
    const { page } = phone;
    const note = page.locator('#presets .grid-note');
    await expect(note).toBeVisible();
    const offline = await page.evaluate(() => window.T && window.T.offline);
    expect(offline).toBeTruthy();
    await expect(note).toHaveText(offline);
    await expect(page.locator('#presets .preset')).toHaveCount(0);
    expect(phone.errors).toEqual([]);
  });
});

test.describe('accessibility', () => {
  test('the Play tab stays inside the axe baseline', async ({ phone }) => {
    const { page } = phone;
    await bootDone(page);
    // Everything the scan judges has to be painted first, or the counts move:
    // the speaker name in #dev and both alarm rows.
    await expect(page.locator('#devName')).toHaveText(PHONE.SETTINGS.info.name);
    await expect(page.locator('#alarmList input[data-alarm-on]')).toHaveCount(PHONE.ALARMS.alarms.length);
    await page.addStyleTag({ content: KILL_ANIM });
    await scan(page, 'phone|play', 'baselines/a11y-phone.json');
  });
});
