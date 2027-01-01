// helpers/speakers.mjs: speakers with a volume of their own. The mock answers
// BoxVolume with a fixed reply; these keep the level they were sent or turned
// to by hand, and can answer late, not at all, or not take a level.
//
//   const box = await speakers(page, { [LR.host]: 40, [BR.host]: 36 });
//   await box.set({ readMs: { [BR.host]: 1500 } });
//   await box.old();                        // every level the app knows is old
//   await box.set({ level: { [BR.host]: 5 } });  // turned down by hand

import { expect } from '@playwright/test';
import { runFor } from './clock.mjs';
import { SETTINGS } from '../../testkit/demo-data.mjs';

export async function speakers(page, levels) {
  await page.evaluate(([level, settings]) => {
    const app = window.go.main.App;
    const s = window.__speakers = { level, muted: {}, readMs: {}, readFails: {}, writeMs: {}, writeFails: {}, sent: [], asked: [], out: 0, last: 0 };
    const late = (ms) => new Promise((r) => { if (ms) setTimeout(r, ms); else r(); });
    const own = {
      BoxVolume: async (h) => {
        s.asked.push(h);
        s.last = Date.now();
        const fails = s.readFails[h];
        s.out++;
        await late(s.readMs[h]);
        s.out--;
        s.last = Date.now();
        if (fails) throw 'timeout'; // as Wails rejects
        return { value: s.level[h], target: s.level[h], muted: !!s.muted[h] };
      },
      BoxSettings: async (h) => {
        const o = structuredClone(settings);
        Object.assign(o.volume, { actual: s.level[h], target: s.level[h], muted: !!s.muted[h] });
        return o;
      },
      SetBoxVolume: async (h, _port, v) => {
        s.sent.push([h, s.level[h], v]);
        s.last = Date.now();
        const fails = s.writeFails[h];
        await late(s.writeMs[h]);
        s.last = Date.now();
        if (fails) throw 'timeout'; // as Wails rejects
        s.level[h] = v;
      },
    };
    window.go.main.App = new Proxy({}, {
      has: () => true,
      get: (_t, name) => (own[name] ? (h, ...rest) => (h in s.level ? own[name](h, ...rest) : app[name](h, ...rest)) : app[name]),
    });
  }, [levels, SETTINGS]);
  const hosts = Object.keys(levels);
  const get = (key) => page.evaluate((k) => structuredClone(window.__speakers[k]), key);
  const box = {
    set: (patch) => page.evaluate((p) => { for (const [k, v] of Object.entries(p)) Object.assign(window.__speakers[k], v); }, patch),
    // The levels the speakers are at, in the order they were given.
    at: async () => { const level = await get('level'); return hosts.map((h) => level[h]); },
    // Every level sent since the last forget, as "number of the speaker:from>to".
    sent: async () => (await get('sent')).map(([h, from, to]) => `${hosts.indexOf(h)}:${from}>${to}`),
    asked: async () => (await get('asked')).map((h) => hosts.indexOf(h)),
    forget: () => page.evaluate(() => { window.__speakers.sent.length = 0; window.__speakers.asked.length = 0; }),
    // old runs the page to a moment when nothing was read or sent for more than
    // three seconds, wherever the polls stand, and starts counting from there.
    old: async () => {
      let quiet = false;
      for (let i = 0; i < 300 && !quiet; i++) {
        await runFor(page, 250);
        quiet = await page.evaluate(() => !window.__speakers.out && Date.now() - window.__speakers.last > 3_600);
      }
      expect(quiet, 'a moment without a read').toBe(true);
      await box.forget();
    },
  };
  // The app's own first look at them.
  await runFor(page, 16_000);
  await box.forget();
  return box;
}
