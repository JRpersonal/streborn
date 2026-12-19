import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

// The phone remote (internal/webui/assets/index.html) kept running the old
// page's script after the speaker's ST Reborn was updated, so the fixes of the
// update only showed after a manual reload (#2478). noteAgentIdentity now
// compares every /api/agent/version answer with the agent the page first
// talked to, puts up a reload bar on a change, and reloads by itself only on
// the way back to the page and only when nothing of the user's is under way.
// Lifted off the served page, the same way phonemuteglyph.test.js does it.

const here = dirname(fileURLToPath(import.meta.url));
const page = readFileSync(join(here, '..', '..', '..', 'internal', 'webui', 'assets', 'index.html'), 'utf8');

function lift(signature) {
  const start = page.indexOf(signature);
  expect(start, `${signature} missing from the phone page`).toBeGreaterThan(-1);
  const end = page.indexOf('\n}\n', start);
  return page.slice(start, end + 2);
}

function liftLine(signature) {
  const start = page.indexOf(signature);
  expect(start, `${signature} missing from the phone page`).toBeGreaterThan(-1);
  return page.slice(start, page.indexOf('\n', start) + 1);
}

const src = [
  liftLine('var pageAgent = '),
  liftLine('var AGENT_RELOAD_WINDOW_MS = '),
  lift('function agentIdentity('),
  lift('function noteAgentIdentity('),
  lift('function agentReloadSafe('),
  lift('function reloadForAgentUpdateIfSafe('),
  lift('function reloadForAgentUpdate('),
].join('\n');

function load({ now = 1000000, active = null, run = null } = {}) {
  const header = { classes: new Set(), classList: { add(c) { header.classes.add(c); } } };
  const bar = { hidden: true, parentNode: header };
  const btn = { textContent: '' };
  const env = { now, reloads: 0 };
  const doc = {
    activeElement: active,
    getElementById: (id) => (id === 'agentUpdated' ? bar : id === 'agentUpdatedBtn' ? btn : null),
  };
  const storage = { getItem: (k) => (k === 'str.su.run' && run ? JSON.stringify(run) : null) };
  const fns = new Function('document', 'localStorage', 'location', 'Date', 'T', 'env',
    `var favDrag = null, memberDragging = null;
     ${src}
     return {
       note: noteAgentIdentity,
       safe: agentReloadSafe,
       shown(at) { pageShownAt = at; },
       finger(on) { pageFingerDown = on; },
       drag(on) { favDrag = on ? {} : null; },
       updated() { return agentUpdated; },
     };`)(
    doc,
    storage,
    { reload() { env.reloads++; } },
    { now: () => env.now },
    { agentUpdated: 'ST Reborn on this speaker was updated.' },
    env,
  );
  return { ...fns, bar, btn, header, env, doc };
}

const v1 = { version: 'v1.20.1', build: '2026-12-18-2100' };
const v2 = { version: 'v1.20.2', build: '2026-12-19-1322' };

describe('phone page notices an updated agent', () => {
  it('remembers the first agent and shows nothing while it stays', () => {
    const p = load();
    p.note(v1);
    p.note({ ...v1, boxHealth: 'ok' });
    expect(p.updated()).toBe(false);
    expect(p.bar.hidden).toBe(true);
    expect(p.env.reloads).toBe(0);
  });

  it('ignores answers that carry no identity', () => {
    const p = load();
    p.note(null);
    p.note('');
    p.note({});
    p.note(v1);
    p.note(null);
    expect(p.updated()).toBe(false);
  });

  it('puts the translated bar up when another agent answers, without reloading mid-use', () => {
    const p = load();
    p.note(v1);
    p.note(v2);
    expect(p.updated()).toBe(true);
    expect(p.bar.hidden).toBe(false);
    expect(p.btn.textContent).toBe('ST Reborn on this speaker was updated.');
    expect(p.header.classes.has('has-upd')).toBe(true);
    expect(p.env.reloads).toBe(0);
  });

  it('counts a new build of the same version as an update', () => {
    const p = load();
    p.note({ version: 'v1.20.2', build: 'a' });
    p.note({ version: 'v1.20.2', build: 'b' });
    expect(p.updated()).toBe(true);
  });

  it('reloads by itself when the change shows right after a return to the page', () => {
    const p = load();
    p.note(v1);
    p.shown(p.env.now - 2000);
    p.note(v2);
    expect(p.env.reloads).toBe(1);
    // Both version reads of the same refresh arrive; one reload is enough.
    p.note(v2);
    expect(p.env.reloads).toBe(1);
  });

  it('leaves it to the bar once the return is long past', () => {
    const p = load();
    p.note(v1);
    p.shown(p.env.now - 60000);
    p.note(v2);
    expect(p.env.reloads).toBe(0);
    expect(p.bar.hidden).toBe(false);
  });

  it('does not reload under a typing field, a finger, a drag or a running update', () => {
    const field = load({ active: { tagName: 'INPUT', getAttribute: () => 'search' } });
    field.note(v1); field.shown(field.env.now); field.note(v2);
    expect(field.env.reloads).toBe(0);

    const finger = load();
    finger.finger(true); finger.note(v1); finger.shown(finger.env.now); finger.note(v2);
    expect(finger.env.reloads).toBe(0);

    const drag = load();
    drag.drag(true); drag.note(v1); drag.shown(drag.env.now); drag.note(v2);
    expect(drag.env.reloads).toBe(0);

    const run = load({ run: { mode: 'running' } });
    run.note(v1); run.shown(run.env.now); run.note(v2);
    expect(run.env.reloads).toBe(0);
    expect(run.bar.hidden).toBe(false);
  });

  it('treats a focused button or slider as safe', () => {
    const p = load({ active: { tagName: 'INPUT', getAttribute: () => 'range' } });
    expect(p.safe()).toBe(true);
    const b = load({ active: { tagName: 'BUTTON', getAttribute: () => null } });
    expect(b.safe()).toBe(true);
    const finished = load({ run: { mode: 'finished' } });
    expect(finished.safe()).toBe(true);
  });
});

describe('phone page wiring of the update bar', () => {
  it('feeds both version reads and the return to the page into it', () => {
    expect(page).toMatch(/async function refreshWedge\(\) \{\n {2}try \{\n {4}const av = await api\('\/api\/agent\/version'\);\n {4}noteAgentIdentity\(av\);/);
    expect(page).toMatch(/async function loadVersion\(\) \{\n {2}const v = await api\('\/api\/agent\/version'\);\n {2}noteAgentIdentity\(v\);/);
    expect(page).toContain('pageShownAt = Date.now();\n  reloadForAgentUpdateIfSafe();');
    expect(page).toContain('<div id="agentUpdated" role="status" hidden><button type="button" id="agentUpdatedBtn" onclick="reloadForAgentUpdate()">');
    expect(page).toContain("set('agentUpdatedBtn', T.agentUpdated);");
  });
});
