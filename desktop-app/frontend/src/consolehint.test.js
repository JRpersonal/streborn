// The CineMate group hint (#2755): when it is due in the app, and that the app
// and the phone page know a console by the agent's own rule. The phone page
// itself is e2e/specs/phone-cinemate-group-hint.spec.mjs.
import { describe, it, expect, vi, beforeAll, beforeEach, afterAll, afterEach } from 'vitest';
import { readFileSync } from 'node:fs';
import { clearConsoleHint, consoleHintDue, isConsoleModel, noteConsoleGroup } from './consolehint.js';
import { state } from './state.js';
import { setLocale } from './i18n/index.js';
import { renderMultiroom } from './views/multiroom.js';

const read = (rel) => readFileSync(new URL(rel, import.meta.url), 'utf8').replace(/\r\n/g, '\n');
const page = read('../../../internal/webui/assets/index.html');
const MIN = 60 * 1000;

const cine = { host: '192.0.2.20', port: 8888, deviceID: 'CCC', kind: 'STR', model: 'Cinemate', friendlyName: 'TV' };
const st10 = { host: '192.0.2.21', port: 8888, deviceID: 'AAA', kind: 'STR', model: 'SoundTouch 10', friendlyName: 'Kitchen' };
const st30 = { host: '192.0.2.22', port: 8888, deviceID: 'BBB', kind: 'STR', model: 'SoundTouch 30', friendlyName: 'Den' };

describe('console models', () => {
  it('knows a console by the rule the agent uses, in the app and on the phone page', () => {
    const rule = read('../../../internal/webui/consoleinput.go').match(/consoleModelRE = regexp\.MustCompile\(`([^`]+)`\)/)[1];
    expect(read('./consolehint.js')).toContain(`/${rule}/`);
    expect(page).toContain(`/${rule}/.test(`);
  });

  it('means the CineMate range and no other speaker', () => {
    for (const m of ['Cinemate', 'CineMate 520', 'SoundTouch 120', 'SoundTouch 520']) expect(isConsoleModel(m), m).toBe(true);
    for (const m of ['SoundTouch 10', 'SoundTouch 20', 'SoundTouch 300', 'Lifestyle', '', undefined]) expect(isConsoleModel(m), String(m)).toBe(false);
  });
});

describe('when the hint is due', () => {
  beforeEach(() => { vi.useFakeTimers(); clearConsoleHint(); });
  afterEach(() => { clearConsoleHint(); vi.useRealTimers(); });

  it('needs a group, with the console as main speaker or as member', () => {
    expect(consoleHintDue([cine])).toBe(false);
    expect(consoleHintDue([cine, null])).toBe(false);
    expect(consoleHintDue([st10, st30])).toBe(false);
    expect(consoleHintDue([cine, st10])).toBe(true);
    expect(consoleHintDue([st10, cine])).toBe(true);
  });

  it('outlives the group for five minutes on every speaker, because the hang ends the group', () => {
    noteConsoleGroup([st10, cine]);
    vi.advanceTimersByTime(4 * MIN);
    noteConsoleGroup([st10, st30]); // another group says nothing about it
    for (const b of [st10, cine, st30]) expect(consoleHintDue([b])).toBe(true);
    vi.advanceTimersByTime(MIN);
    expect(consoleHintDue([st10])).toBe(false);
  });
});

// runSavedGroup, lifted: the page offers Stop only from the live poll.
describe('stopping a saved group', () => {
  const view = read('./views/multiroom.js');
  const src = view.slice(view.indexOf('async function runSavedGroup('), view.indexOf('// savedGroupAct runs one start,'));
  const stop = (outcome) => new Function('gk', 'RunSavedGroup', 'clearConsoleHint', `${src}\nreturn runSavedGroup;`)(
    { doc: { templates: [] } }, async () => ({ ok: true, outcome }), clearConsoleHint)(st10, 'Film', false, []);

  it('ends the hint only when there was a group to stop', async () => {
    noteConsoleGroup([st10, cine]);
    await stop('unchanged'); // the hang ended the group already
    expect(consoleHintDue([st10])).toBe(true);
    await stop('dissolved');
    expect(consoleHintDue([st10])).toBe(false);
  });
});

describe('the Multi-room page', () => {
  // The page asks for the group keys and the balance after it painted; here
  // nobody answers.
  beforeAll(() => { globalThis.window = { go: { main: { App: new Proxy({}, { get: () => () => new Promise(() => {}) }) } } }; });
  afterAll(() => { delete globalThis.window; });
  const paint = (master, slaves) => {
    const root = { innerHTML: '', querySelectorAll: () => [], querySelector: () => null };
    const stub = () => new Proxy({ classList: { toggle() {}, add() {}, remove() {} } }, { get: (o, k) => (k in o ? o[k] : null), set: () => true });
    const els = {};
    globalThis.document = { getElementById: (id) => (id === 'view-multiroom' || id === 'multiroomContent' || id === 'multiroomBody' ? root : (els[id] ||= stub())), querySelectorAll: () => [], querySelector: () => null };
    setLocale('en');
    Object.assign(state, {
      boxes: [cine, st10, st30], zoneLive: { AAA: {}, BBB: {}, CCC: {} }, view: 'multiroom', currentBox: st10,
      zoneMaster: master.deviceID, zoneMasterPicked: true, zoneMasterHandPick: master.deviceID,
      zoneSlaves: Object.fromEntries(slaves.map((b) => [b.deviceID, true])),
    });
    try { renderMultiroom(false); } finally { delete globalThis.document; }
    return root.innerHTML;
  };
  // Not the whole text: escapeHtml turns its apostrophe into an entity.
  const hint = /console can hang on DOWNLOAD/;

  it('shows it while a CineMate is ticked or leads, for both kinds of group', () => {
    for (const permanent of [false, true]) {
      state.zonePermanent = permanent;
      expect(paint(st10, [cine])).toMatch(hint);
      expect(paint(cine, [st10])).toMatch(hint);
    }
  });

  it('shows nothing for other speakers or before a second one is picked', () => {
    const html = paint(st10, [st30]);
    expect(html).toContain('zoneCreate');
    expect(html).not.toMatch(hint);
    expect(paint(cine, [])).not.toMatch(hint);
  });
});
