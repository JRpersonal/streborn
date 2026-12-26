// phone-hold-fill: holding a key of the phone remote fills it from the start
// edge until the save goes out, and the key shows what is being saved at once,
// however long the speaker takes to confirm it. Letting go early changes
// nothing: no save, no other music, the key as it was.
//
// E2E_SHOTS=<dir> also saves pictures of the fill at 0, 50 and 90 % there.

import { test, expect } from '../fixtures.mjs';
import { runFor, settle } from '../helpers/clock.mjs';
import { PHONE } from '../../testkit/demo-data.mjs';

const SHOTS = process.env.E2E_SHOTS || '';
// Past the end of a hold (1100 ms), and into its fill, on the fake clock.
const PAST_HOLD_MS = 1400;
const INTO_FILL_MS = 600;

const tile = (page, slot) => page.locator(`#presets .preset[data-slot="${slot}"]`);
const name = (page, slot) => tile(page, slot).locator('.name');
const NEW = { name: 'Harbour FM', loc: 'http://example.com/harbour' };
// Everything that changes something on the speaker, and the key plays among it.
const writes = (handler) => handler.calls.filter((c) => c.method !== 'GET').map((c) => `${c.method} ${new URL(c.url).pathname}`);
const plays = (handler) => writes(handler).filter((c) => c.includes('/api/play/'));

async function boot(page) {
  await expect(page.locator('#presets .preset.has-art')).toHaveCount(6);
  // The page knows what plays.
  await expect.poll(() => page.evaluate(() => !!window.playNow)).toBe(true);
}

// freeze stops the page's clock: a hold then lasts exactly as long as runFor
// says, however slow the test machine is.
async function freeze(page) {
  await page.clock.install();
  await settle(page, 0);
}

// touch sends the raw touch events of a finger on a key: Playwright has no
// press-and-hold for touch. A step is an event type, or [type, dx, dy] for a
// finger that far from where it came down.
const touch = (page, slot, ...steps) => page.evaluate(([s, list]) => {
  const el = document.querySelector(`#presets .preset[data-slot="${s}"]`);
  const r = el.getBoundingClientRect();
  for (const step of list) {
    const [type, dx = 0, dy = 0] = [].concat(step);
    const t = new Touch({ identifier: 1, target: el, clientX: r.left + 40 + dx, clientY: r.top + 40 + dy });
    const on = type === 'touchstart' || type === 'touchmove';
    el.dispatchEvent(new TouchEvent(type, { bubbles: true, cancelable: true, touches: on ? [t] : [], changedTouches: [t] }));
  }
}, [slot, steps]);

// lift ends a touch the way a phone does when it takes the press for a tap:
// touchend, then the mouse events and the click.
const lift = (page, slot) => page.evaluate((s) => {
  const el = document.querySelector(`#presets .preset[data-slot="${s}"]`);
  el.dispatchEvent(new TouchEvent('touchend', { bubbles: true, cancelable: true }));
  for (const t of ['mousedown', 'mouseup', 'click']) el.dispatchEvent(new MouseEvent(t, { bubbles: true, cancelable: true, button: 0 }));
}, slot);

// store is a small preset store in front of the mock: a gate holds a write
// back until open() is called, and a status other than 200 refuses it.
function store(page, { playing = NEW, status = 200, body = null } = {}) {
  const st = { list: PHONE.PRESETS.map((p) => ({ ...p })), writes: [], status, body };
  st.shut = () => { st.gate = new Promise((r) => { st.open = r; }); };
  st.shut();
  const json = (route, b, code = 200) => route.fulfill({ status: code, contentType: 'application/json', body: JSON.stringify(b) });
  st.ready = page.route(/\/api\/(presets|box\/save-playing|box\/preset-move)/, async (route) => {
    const req = route.request();
    const path = new URL(req.url()).pathname;
    if (req.method() === 'GET') return json(route, st.list);
    const b = req.method() === 'DELETE' ? {} : req.postDataJSON();
    st.writes.push({ method: req.method(), path, body: b });
    await st.gate;
    if (st.status !== 200 && !(st.moves && path.endsWith('/preset-move'))) return json(route, st.body || { error: 'no' }, st.status);
    const slot = Number(path.match(/presets\/(\d+)/)?.[1] || b.slot || 0);
    const put = (p) => { st.list = [...st.list.filter((x) => x.slot !== p.slot), p].sort((x, y) => x.slot - y.slot); };
    if (path.endsWith('/preset-move')) {
      const p = { ...st.list.find((x) => x.slot === b.from), slot: b.to };
      st.list = st.list.filter((x) => x.slot !== b.from);
      put(p);
      return json(route, p);
    }
    if (req.method() === 'DELETE') { st.list = st.list.filter((x) => x.slot !== slot); return route.fulfill({ status: 204 }); }
    if (req.method() === 'PATCH') { const p = { ...st.list.find((x) => x.slot === slot), name: b.name }; put(p); return json(route, p); }
    if (path.endsWith('/save-playing')) {
      put({ slot, type: 'radio', name: playing.name, stream_url: playing.loc });
      return json(route, { slot, kind: 'stream', name: playing.name });
    }
    const p = { ...b, slot };
    put(p);
    return json(route, p);
  });
  return st;
}

test.describe('the fill', () => {
  test.use({ phonePlaying: NEW });

  test('runs over the hold and is full when the save goes out', async ({ phone }) => {
    const { page, handler } = phone;
    await boot(page);
    await page.emulateMedia({ reducedMotion: 'no-preference' });
    await freeze(page);
    await touch(page, 3, 'touchstart');
    await runFor(page, INTO_FILL_MS);
    await expect(tile(page, 3)).toHaveClass(/filling/);
    // Begun after 200 ms and full at 1100, when the save goes out.
    const len = await tile(page, 3).evaluate((el) => parseFloat(getComputedStyle(el, '::before').animationDuration) * 1000);
    expect(Math.abs(len - 900)).toBeLessThan(80);
    await runFor(page, 1000 - INTO_FILL_MS);
    expect(writes(handler)).toEqual([]); // nothing goes out before the key is full
    await expect(tile(page, 3)).toHaveClass(/filling/);
    await runFor(page, PAST_HOLD_MS - 1000);
    await expect.poll(() => writes(handler)).toEqual(['POST /api/box/save-playing']);
    await lift(page, 3);
    await expect(page.locator('#holdNote')).toBeVisible();
    expect(plays(handler)).toEqual([]);
  });

  test('a finger that moves about on the key still saves', async ({ phone }) => {
    const { page, handler } = phone;
    await boot(page);
    await freeze(page);
    await touch(page, 3, 'touchstart');
    await runFor(page, INTO_FILL_MS);
    await touch(page, 3, ['touchmove', 6], ['touchmove', 90, 20], ['touchmove', -30, -30]);
    await expect(tile(page, 3)).toHaveClass(/filling/);
    await runFor(page, PAST_HOLD_MS);
    await expect.poll(() => writes(handler)).toEqual(['POST /api/box/save-playing']);
    await lift(page, 3);
    await expect(page.locator('#holdNote')).toBeVisible();
    expect(plays(handler)).toEqual([]);
  });

  test('a short tap plays the key as ever and never shows it', async ({ phone }) => {
    const { page, handler } = phone;
    await boot(page);
    await freeze(page);
    await page.evaluate(() => {
      const el = document.querySelector('#presets .preset[data-slot="5"]');
      window.flashed = false;
      new MutationObserver(() => { if (el.classList.contains('filling')) window.flashed = true; }).observe(el, { attributes: true });
    });
    await touch(page, 5, 'touchstart');
    await runFor(page, 80);
    await lift(page, 5);
    await expect.poll(() => plays(handler)).toEqual(['POST /api/play/5']);
    await runFor(page, PAST_HOLD_MS);
    expect(await page.evaluate(() => window.flashed)).toBe(false);
    expect(writes(handler)).toEqual(['POST /api/play/5']);
  });

  test('the page scrolls under a quick move, and stays put once the key fills', async ({ phone }) => {
    const { page, handler } = phone;
    await boot(page);
    await freeze(page);
    // moved answers whether the key kept this move from scrolling the page.
    const moved = (dy) => page.evaluate((d) => {
      const el = document.querySelector('#presets .preset[data-slot="3"]');
      const b = el.getBoundingClientRect();
      const t = new Touch({ identifier: 1, target: el, clientX: b.left + 40, clientY: b.top + 40 + d });
      return !el.dispatchEvent(new TouchEvent('touchmove', { bubbles: true, cancelable: true, touches: [t], changedTouches: [t] }));
    }, dy);
    await touch(page, 3, 'touchstart');
    await runFor(page, 60);
    expect(await moved(20)).toBe(false);
    await expect(tile(page, 3)).not.toHaveClass(/holding/);
    await touch(page, 3, 'touchend');
    await touch(page, 3, 'touchstart');
    await runFor(page, INTO_FILL_MS);
    expect(await moved(20)).toBe(true);
    await expect(tile(page, 3)).toHaveClass(/filling/);
    await touch(page, 3, 'touchcancel');
    await runFor(page, PAST_HOLD_MS);
    expect(writes(handler)).toEqual([]);
  });

  test('a slow tap still plays the key and saves nothing', async ({ phone }) => {
    const { page, handler } = phone;
    await boot(page);
    await freeze(page);
    await touch(page, 5, 'touchstart');
    await runFor(page, 400);
    await expect(tile(page, 5)).toHaveClass(/filling/);
    await lift(page, 5);
    await expect(tile(page, 5)).not.toHaveClass(/filling/);
    await expect.poll(() => plays(handler)).toEqual(['POST /api/play/5']);
    await runFor(page, PAST_HOLD_MS);
    expect(writes(handler)).toEqual(['POST /api/play/5']);
  });

  for (const [what, end, scroll] of [
    ['letting go early', []],
    ['a finger that leaves the key, then lifts', [['touchmove', 0, -70]]],
    ['a finger that leaves the key and comes back', [['touchmove', 0, -70], ['touchmove', 0]]],
    ['a touch the browser takes over', [['touchmove', 2], 'touchcancel']],
    ['a page that scrolls under a still finger', [['touchmove', 0, 3]], true],
  ]) {
    test(`${what} empties the key at once, saves nothing, plays nothing and keeps what was on it`, async ({ phone }) => {
      const { page, handler } = phone;
      const st = store(page);
      await st.ready;
      await boot(page);
      const before = await tile(page, 3).innerHTML();
      await freeze(page);
      await touch(page, 3, 'touchstart');
      await runFor(page, INTO_FILL_MS);
      await expect(tile(page, 3)).toHaveClass(/filling/);
      await touch(page, 3, ...end);
      if (scroll) {
        await page.evaluate(() => window.scrollBy(0, 4));
        await expect(tile(page, 3)).not.toHaveClass(/filling/);
      }
      await lift(page, 3);
      expect(await tile(page, 3).getAttribute('class')).not.toMatch(/filling|holding|saving|saved/);
      await runFor(page, PAST_HOLD_MS);
      expect(st.writes).toEqual([]);
      expect(writes(handler)).toEqual([]);
      expect(await tile(page, 3).innerHTML()).toBe(before);
      expect(st.list).toEqual(PHONE.PRESETS);
      await expect(page.locator('#holdNote')).toBeHidden();
      await expect(tile(page, 3)).not.toHaveClass(/active/);
      // The next tap on the key is a tap again.
      await tile(page, 3).click();
      await expect.poll(() => plays(handler)).toEqual(['POST /api/play/3']);
    });
  }

  test('the same with a mouse, let go on the key or beside it', async ({ phone }) => {
    const { page, handler } = phone;
    await boot(page);
    const b = await tile(page, 3).boundingBox();
    await freeze(page);
    for (const off of [false, true]) {
      await page.mouse.move(b.x + 20, b.y + 40);
      await page.mouse.down();
      await runFor(page, INTO_FILL_MS);
      await expect(tile(page, 3)).toHaveClass(/filling/);
      if (off) {
        await page.mouse.move(2, 2);
        await expect(tile(page, 3)).not.toHaveClass(/filling/);
      }
      await page.mouse.up();
      await expect(tile(page, 3)).not.toHaveClass(/filling/);
      await runFor(page, PAST_HOLD_MS);
      expect(writes(handler)).toEqual([]);
      await expect(name(page, 3)).toHaveText('NPR News');
    }
  });

  test('runs from the right in a right-to-left page, and in still steps with less motion', async ({ phone }) => {
    const { page } = phone;
    await boot(page);
    await touch(page, 3, 'touchstart');
    await expect(tile(page, 3)).toHaveClass(/filling/);
    const [calm, rtl] = await tile(page, 3).evaluate((el) => {
      const look = () => {
        const c = getComputedStyle(el, '::before');
        return { name: c.animationName, steps: c.animationTimingFunction, ms: parseFloat(c.animationDuration) * 1000 };
      };
      const ltr = look();
      document.documentElement.dir = 'rtl';
      return [ltr, look()];
    });
    await lift(page, 3);
    expect(calm.name).toBe('keyfill'); // the suite runs with less motion
    expect(calm.steps).toContain('steps(4');
    expect(calm.ms).toBeGreaterThan(700);
    expect(rtl.name).toBe('keyfillrtl');
  });

  test('a repaint that comes during a press waits for its end', async ({ phone }) => {
    const { page } = phone;
    const st = store(page);
    await st.ready;
    await boot(page);
    st.list = st.list.map((p) => (p.slot === 1 ? { ...p, name: 'Changed Elsewhere' } : p));
    const during = await page.evaluate(async () => {
      const el = document.querySelector('#presets .preset[data-slot="3"]');
      el.dispatchEvent(new TouchEvent('touchstart', { bubbles: true, cancelable: true }));
      await window.loadPresets();
      const same = el.isConnected;
      el.dispatchEvent(new TouchEvent('touchend', { bubbles: true, cancelable: true }));
      return same;
    });
    expect(during).toBe(true);
    await expect(name(page, 1)).toHaveText('Changed Elsewhere');
  });
});

test.describe('nothing to save', () => {
  for (const [what, xml] of [
    ['standby', '<nowPlaying source="STANDBY"><ContentItem source="STANDBY"></ContentItem></nowPlaying>'],
    ['an input', '<nowPlaying source="AUX"><ContentItem source="AUX" location=""><itemName>AUX IN</itemName></ContentItem><playStatus>PLAY_STATE</playStatus></nowPlaying>'],
  ]) {
    test(`${what} does not fill and keeps the message`, async ({ phone }) => {
      const { page, handler } = phone;
      await boot(page);
      await page.route('**/api/status', (r) => r.fulfill({ status: 200, contentType: 'application/xml', body: xml }));
      handler.options.overrides = { '/api/box/save-playing': { status: 422, body: { code: 'nothing-playing' } } };
      await page.evaluate(() => window.refreshStatus());
      await freeze(page);
      await touch(page, 3, 'touchstart');
      await runFor(page, 900);
      await expect(tile(page, 3)).toHaveClass(/holding/);
      await expect(tile(page, 3)).not.toHaveClass(/filling/);
      await runFor(page, PAST_HOLD_MS - 900);
      await expect(page.locator('#holdNote')).toContainText('Nothing is playing right now');
      await expect(name(page, 3)).toHaveText('NPR News');
    });
  }

  test('a Spotify account the speaker cannot play keys with does not fill', async ({ phone }) => {
    const { page, handler } = phone;
    await boot(page);
    handler.options.playing = { name: 'Evening list', loc: 'http://127.0.0.1:8888/spotify/stream.ogg' };
    handler.options.overrides = {
      '/spotify/info': { body: { context: 'spotify:playlist:abc', account: 'free-user', canRecall: true, blockedAccounts: [{ account: 'free-user', kind: 'refused', free: true }] } },
      '/api/presets/3': { status: 422, body: { code: 'spotify-key-account-cannot-play' } },
    };
    await page.evaluate(() => window.refreshStatus());
    await freeze(page);
    await touch(page, 3, 'touchstart');
    await runFor(page, 900);
    await expect(tile(page, 3)).toHaveClass(/holding/);
    await expect(tile(page, 3)).not.toHaveClass(/filling/);
    await runFor(page, PAST_HOLD_MS - 900);
    await expect(page.locator('#holdNote')).toBeVisible();
    await expect(name(page, 3)).toHaveText('NPR News');
  });
});

test.describe('the key shows the save at once', () => {
  test.use({ phonePlaying: NEW });

  async function hold(page, slot) {
    await touch(page, slot, 'touchstart');
    await expect(tile(page, slot)).toHaveClass(/saving/);
    await lift(page, slot);
  }

  test('while the speaker is slow, against a poll with the old list, and settles', async ({ phone }) => {
    const { page, handler } = phone;
    const st = store(page);
    await st.ready;
    await boot(page);
    await hold(page, 3);
    await expect(name(page, 3)).toHaveText('Harbour FM');
    await expect(tile(page, 3)).toHaveAttribute('aria-busy', 'true');
    // Not called saved before it is.
    await expect(page.locator('#holdNote')).toBeHidden();
    // The 15 s re-read still brings the old list.
    await page.evaluate(() => window.loadPresets());
    expect(await name(page, 3).textContent()).toBe('Harbour FM');
    await expect(tile(page, 3)).toHaveClass(/saving/);
    st.open();
    await expect(page.locator('#holdNote')).toHaveText('Saved to key 3');
    await expect(tile(page, 3)).not.toHaveClass(/saving/);
    await expect(tile(page, 3)).not.toHaveAttribute('aria-busy', /./);
    await expect(name(page, 3)).toHaveText('Harbour FM');
    await expect.poll(() => page.evaluate(() => Object.keys(window.keyWrites).length)).toBe(0);
    expect(plays(handler)).toEqual([]);
    // From now on the speaker's list counts again.
    st.list = st.list.filter((p) => p.slot !== 3);
    await page.evaluate(() => window.loadPresets());
    await expect(tile(page, 3)).toHaveClass(/empty/);
  });

  test('a list read before the confirmation does not bring the old station back after it', async ({ phone }) => {
    const { page } = phone;
    const st = store(page);
    await st.ready;
    await boot(page);
    await hold(page, 3);
    // The old list is on its way and answers last.
    await page.evaluate(() => {
      const f = window.fetch;
      let first = true;
      window.fetch = async (u, ...a) => {
        if (u !== '/api/presets' || !first) return f(u, ...a);
        first = false;
        const r = await f(u, ...a);
        await new Promise((ok) => { window.lateList = ok; });
        return r;
      };
      window.late = window.loadPresets();
    });
    await expect.poll(() => page.evaluate(() => !!window.lateList)).toBe(true);
    st.open();
    await expect(page.locator('#holdNote')).toHaveText('Saved to key 3');
    await page.evaluate(() => { window.lateList(); return window.late; });
    expect(await name(page, 3).textContent()).toBe('Harbour FM');
  });

  test('a refused save puts the old station back and says so', async ({ phone }) => {
    const { page } = phone;
    const st = store(page, { status: 500 });
    await st.ready;
    await boot(page);
    await hold(page, 3);
    await expect(name(page, 3)).toHaveText('Harbour FM');
    st.open();
    await expect(name(page, 3)).toHaveText('NPR News');
    await expect(tile(page, 3)).not.toHaveClass(/saving|saved/);
    await expect(tile(page, 3).locator('img.art')).toHaveAttribute('src', `${PHONE.ART_HOST}/npr.svg`);
    await expect(page.locator('#holdNote')).toBeVisible();
  });

  test('an empty key of the second row takes the station, and letting go does not play it', async ({ phone }) => {
    const { page, handler } = phone;
    const st = store(page);
    await st.ready;
    await boot(page);
    await page.locator('#presetRowSw button[data-row="2"]').click();
    const b = await tile(page, 9).boundingBox();
    await page.mouse.move(b.x + 20, b.y + 40);
    await page.mouse.down();
    await expect(name(page, 9)).toHaveText('Harbour FM');
    await page.mouse.up();
    st.open();
    await expect(page.locator('#holdNote')).toHaveText('Saved to key 9 (3 ×2)');
    await expect(name(page, 9)).toHaveText('Harbour FM');
    expect(plays(handler)).toEqual([]);
    // The next press of the key is a press again.
    await tile(page, 9).click();
    await expect.poll(() => plays(handler)).toEqual(['POST /api/play/9']);
  });

  test('a Spotify playlist shows its name, service and cover', async ({ phone }) => {
    const { page, handler } = phone;
    const st = store(page);
    await st.ready;
    await boot(page);
    handler.options.playing = { name: 'Evening list', loc: 'http://127.0.0.1:8888/spotify/stream.ogg' };
    handler.options.overrides = { '/spotify/info': { body: { context: 'spotify:playlist:abc', account: 'me', track: 'Song', artist: 'Band', cover: `${PHONE.ART_HOST}/kexp.svg`, canRecall: true } } };
    await page.evaluate(() => window.refreshStatus());
    await hold(page, 4);
    await expect(name(page, 4)).toHaveText('Evening list');
    await expect(tile(page, 4).locator('.svc')).toHaveText('Spotify');
    await expect(tile(page, 4).locator('img.art')).toHaveAttribute('src', `${PHONE.ART_HOST}/kexp.svg`);
    st.open();
    await expect(page.locator('#holdNote')).toHaveText('Saved to key 4');
    expect(st.writes[0].body).toMatchObject({ slot: 4, type: 'spotify', uri: 'spotify:playlist:abc', account: 'me' });
  });

  test('a station another key holds asks to move it, and the move shows at once', async ({ phone }) => {
    const { page, handler } = phone;
    const st = store(page, { status: 409, body: { code: 'already-on-slot', slot: 2, name: 'Best Of Rock.FM' } });
    await st.ready;
    await boot(page);
    handler.options.playing = { name: 'Best Of Rock.FM', loc: 'http://example.com/rock' };
    await page.evaluate(() => window.refreshStatus());
    await hold(page, 3);
    await expect(name(page, 3)).toHaveText('NPR News'); // never pretended
    st.open();
    const move = page.locator('#moveCard button').first();
    await expect(move).toBeVisible();
    // Both answers are in view, not behind the tab bar.
    const bar = await page.locator('nav').last().boundingBox();
    const keep = await page.locator('#moveCard button').last().boundingBox();
    expect(keep.y + keep.height).toBeLessThanOrEqual(bar.y);
    st.status = 200;
    st.shut();
    await move.click();
    await expect(name(page, 3)).toHaveText('Best Of Rock.FM');
    await expect(tile(page, 2)).toHaveClass(/empty/);
    st.open();
    await expect(tile(page, 3)).not.toHaveClass(/saving/);
    await expect(name(page, 3)).toHaveText('Best Of Rock.FM');
  });
});

test.describe('a station of another key held onto an empty key', () => {
  test('moves there without a question', async ({ phone }) => {
    const { page, handler } = phone;
    const st = store(page, { status: 409, body: { code: 'already-on-slot', slot: 2, name: 'Best Of Rock.FM' } });
    st.moves = true;
    await st.ready;
    await boot(page);
    st.list = st.list.filter((p) => p.slot !== 5);
    await page.evaluate(() => window.loadPresets());
    handler.options.playing = { name: 'Best Of Rock.FM', loc: 'http://example.com/rock' };
    await page.evaluate(() => window.refreshStatus());
    await expect(tile(page, 5)).toHaveClass(/empty/);
    await touch(page, 5, 'touchstart');
    await expect(tile(page, 5)).toHaveClass(/saving/);
    await lift(page, 5);
    st.open();
    await expect(page.locator('#holdNote')).toBeVisible();
    await expect(name(page, 5)).toHaveText('Best Of Rock.FM');
    await expect(tile(page, 2)).toHaveClass(/empty/);
    await expect(page.locator('#moveCard')).toBeHidden();
    expect(st.writes.at(-1)).toMatchObject({ path: '/api/box/preset-move', body: { from: 2, to: 5 } });
    expect(plays(handler)).toEqual([]);
  });
});

test.describe('the other ways to change a key', () => {
  test('a rename and a clear show at once, and go back when refused', async ({ phone }) => {
    const { page } = phone;
    const st = store(page);
    await st.ready;
    await boot(page);
    await tile(page, 3).locator('.ren').click();
    await page.locator('.renin').fill('My News');
    await page.locator('.renrow .btn').first().click();
    await expect(name(page, 3)).toHaveText('My News');
    await expect(tile(page, 3)).toHaveClass(/saving/);
    st.open();
    await expect(tile(page, 3)).not.toHaveClass(/saving/);

    st.shut();
    st.status = 500;
    await tile(page, 3).locator('.ren').click();
    await page.locator('.renclr').click();
    await page.locator('.renrow .danger').click();
    await expect(tile(page, 3)).toHaveClass(/empty/);
    st.open();
    await expect(name(page, 3)).toHaveText('My News');
  });

  test('the key picker of Find shows the station while the speaker saves', async ({ phone }) => {
    const { page } = phone;
    const st = store(page, { status: 500 });
    await st.ready;
    await boot(page);
    await page.locator('#tabBrowse').click();
    await page.locator('#q').fill('rock');
    await page.locator('#btnSearch').click();
    await page.locator('#results .station').first().getByRole('button', { name: /^Save to key/ }).click();
    const pick = page.locator('.slotpick button[data-slot="3"]');
    await pick.click();
    await expect(pick).toHaveClass(/saving/);
    const sent = st.writes[0].body.name;
    await expect(pick).toContainText(sent);
    await expect(name(page, 3)).toHaveText(sent);
    st.open();
    await expect(pick).toContainText('NPR News');
    await expect(pick).toBeEnabled();
    await expect(name(page, 3)).toHaveText('NPR News');
  });
});

for (const theme of ['dark', 'light', 'contrast']) {
  test.describe(`text over the fill, ${theme}`, () => {
    test.use({ phonePlaying: NEW });
    test('stays readable', async ({ phone }) => {
      const { page } = phone;
      await boot(page);
      await page.emulateMedia({ reducedMotion: 'no-preference' });
      // The page took the light theme from the browser; dark is no class at all.
      await page.evaluate((t) => {
        document.documentElement.classList.remove('a11y-light', 'a11y-contrast');
        if (t !== 'dark') document.documentElement.classList.add(`a11y-${t}`);
      }, theme);
      const ratio = await page.evaluate(async () => {
        // Stop the clock of the hold: the pictures need the fill to stand.
        const el = document.querySelector('#presets .preset[data-slot="3"]');
        el.style.setProperty('--hold-ms', '900ms');
        el.style.transition = 'none';
        el.classList.add('holding', 'filling');
        const c = document.createElement('canvas').getContext('2d');
        const lum = (css) => {
          c.clearRect(0, 0, 1, 1); c.fillStyle = css; c.fillRect(0, 0, 1, 1);
          const [r, g, b] = [...c.getImageData(0, 0, 1, 1).data].map((v) => { const s = v / 255; return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4; });
          return 0.2126 * r + 0.7152 * g + 0.0722 * b;
        };
        const bg = lum(getComputedStyle(el, '::before').backgroundColor);
        return ['.num', '.name', '.ren'].map((s) => {
          const fg = lum(getComputedStyle(el.querySelector(s)).color);
          return (Math.max(fg, bg) + 0.05) / (Math.min(fg, bg) + 0.05);
        });
      });
      for (const r of ratio) expect(r).toBeGreaterThan(4.5);
      if (!SHOTS) return;
      for (const pct of [0, 50, 90]) {
        await page.evaluate((p) => {
          const a = document.getAnimations().find((x) => x.animationName === 'keyfill');
          a.pause();
          a.currentTime = 900 * p / 100;
        }, pct);
        await page.screenshot({ path: `${SHOTS}/hold-${theme}-${pct}.png` });
      }
    });
  });
}
