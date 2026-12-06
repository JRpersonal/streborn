// testkit/agent-routes.mjs: the agent HTTP endpoints the desktop frontend
// fetch()es directly from a speaker (http://<speaker>:8888/api/...), answered
// with demo data. Runs in Node as a Playwright route handler:
//
//   const api = agentRoutes(resolveScenario(sc));
//   await page.route('**/api/**', api);
//   api.calls   // [{ method, url, t }] every request it answered
//
// scenario.routes overrides one path: { '/api/stick/status': { status, body } }
// answers that (an object body goes out as JSON), { abort: true } fails the
// request the way an unreachable speaker does.

import { DEMO } from './demo-data.mjs';

export function agentRoutes(scenario = {}, demo = DEMO) {
  const overrides = scenario.routes || {};
  const appInfo = Object.assign({}, demo.appInfo, scenario.appInfo || {});
  const calls = [];
  // The sleep timer (internal/webui/sleeptimer.go), per speaker host: a
  // deadline like the agent's. scenario.sleep { host: { remainingSec,
  // minutes, group } } starts one already running.
  const sleep = {};
  for (const [h, s] of Object.entries(scenario.sleep || {})) {
    sleep[h] = { deadline: Date.now() + (s.remainingSec || 0) * 1000, minutes: s.minutes || 0, group: !!s.group };
  }
  const sleepState = (h) => {
    const s = sleep[h];
    if (!s || s.deadline <= Date.now()) return { active: false };
    return { active: true, remainingSec: Math.ceil((s.deadline - Date.now()) / 1000), group: s.group, minutes: s.minutes };
  };
  const sleepAnswer = (req, url) => {
    let h = '';
    try { h = new URL(url).hostname; } catch { h = ''; }
    if (req.method() === 'DELETE') delete sleep[h];
    if (req.method() === 'POST') {
      let b = {};
      try { b = JSON.parse(req.postData() || '{}'); } catch { b = {}; }
      const m = Number(b.minutes) || 0;
      if (m <= 0) delete sleep[h];
      else sleep[h] = { deadline: Date.now() + m * 60000, minutes: m, group: !!b.group };
    }
    return sleepState(h);
  };
  const handler = async (route) => {
    const req = route.request();
    const url = req.url();
    let pathname = '';
    try { pathname = new URL(url).pathname; } catch { pathname = url; }
    calls.push({ method: req.method(), url, t: Date.now() });
    const ov = overrides[pathname];
    if (ov) {
      if (ov.abort) return route.abort('connectionrefused');
      const isText = typeof ov.body === 'string';
      return route.fulfill({
        status: ov.status || 200,
        contentType: ov.contentType || (isText ? 'text/plain' : 'application/json'),
        body: isText ? ov.body : JSON.stringify(ov.body === undefined ? {} : ov.body),
      });
    }
    const json = (body) => route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(body) });
    if (url.includes('/api/radio/search') || url.includes('/api/radio/top')) return json(demo.stations);
    if (url.includes('/api/radio/languages')) return json(demo.languages);
    if (url.includes('/api/radio/tags')) return json([]);
    if (url.includes('/api/region')) return json({ countryCode: 'US', country: 'United States' });
    if (url.includes('/api/agent/version')) {
      // presetRows follows the speaker the request went to (#1110).
      let host = '';
      try { host = new URL(url).hostname; } catch { host = ''; }
      const box = [...(scenario.boxes || []), scenario.current].find((b) => b && b.host === host);
      return json({ version: appInfo.version, build: appInfo.build, ...(box && box.presetRows ? { presetRows: box.presetRows } : {}) });
    }
    if (pathname === '/api/box/sleep') return json(sleepAnswer(req, url));
    if (url.includes('/api/box/settings')) return json(demo.settings);
    if (url.includes('/api/stick/status')) return json({});
    if (url.includes('/api/debug/state')) return json({});
    return json([]); // safe default for any other /api/* call
  };
  handler.calls = calls;
  handler.sleepState = sleepState;
  return handler;
}
