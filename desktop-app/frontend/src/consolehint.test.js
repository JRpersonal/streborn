// The CineMate group hint (#2755): when it is due on each place of the app and
// on the phone page, and that both know a console by the agent's own rule.
import { describe, it, expect, beforeAll, afterAll } from 'vitest';
import { readFileSync } from 'node:fs';
import { consoleHintDue, hasConsoleGroup, isConsoleModel, noteConsoleGroup } from './consolehint.js';
import { state } from './state.js';
import { setLocale } from './i18n/index.js';
import { renderMultiroom } from './views/multiroom.js';
import en from './i18n/bundles/en.json';
import de from './i18n/bundles/de.json';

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
  it('needs a group, with the console as main speaker or as member', () => {
    expect(hasConsoleGroup([cine])).toBe(false);
    expect(hasConsoleGroup([cine, null])).toBe(false);
    expect(hasConsoleGroup([st10, st30])).toBe(false);
    expect(hasConsoleGroup([cine, st10])).toBe(true);
    expect(hasConsoleGroup([st10, cine])).toBe(true);
  });

  it('outlives the group for five minutes, because the hang ends the group', () => {
    noteConsoleGroup(st10.host, [st10, cine], 1000);
    expect(consoleHintDue(st10.host, [st10], 1000 + 4 * MIN)).toBe(true);
    expect(consoleHintDue(st30.host, [st30], 1000 + 4 * MIN)).toBe(false);
    expect(consoleHintDue(st10.host, [st10], 1000 + 5 * MIN)).toBe(false);
  });

  it('goes with a group that is dissolved on purpose', () => {
    noteConsoleGroup(st10.host, [st10, cine], 1000);
    noteConsoleGroup(st10.host, [], 2000);
    expect(consoleHintDue(st10.host, [st10], 3000)).toBe(false);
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

describe('the phone page', () => {
  const lift = (sig) => {
    const start = page.indexOf(sig);
    expect(start, sig).toBeGreaterThan(-1);
    return page.slice(start, page.indexOf('\n}\n', start) + 2);
  };
  const src = ['function isConsoleModel(', 'function noteConsoleJoin(', 'function consoleNoteDue(', 'function paintConsoleNote(', 'function zoneHasMember(', 'function joinPeer(', 'function leavePeer(']
    .map(lift).join('\n');
  const load = ({ self = 'SoundTouch 10', ui2 = false } = {}) => {
    const els = { groupConsoleNote: { hidden: true }, peersConsoleNote: { hidden: true } };
    const p = new Function('els', 'ui2On', 'lastBoxModel', `
      var CONSOLE_NOTE_MS = 300000, consoleJoinAt = 0, T = { cmGrpHint: 'HINT' };
      var zone = { grouped: false, members: [] };
      var peersList = [{ name: 'TV', ip: '192.0.2.20', deviceID: 'CCC', model: 'Cinemate' }, { name: 'Den', ip: '192.0.2.22', deviceID: 'BBB', model: 'SoundTouch 30' }, { name: 'Old', ip: '192.0.2.23', deviceID: 'DDD' }];
      var document = { getElementById: function(id){ return els[id]; } };
      function queueGroupOp() {}
      ${src}
      return { joinPeer: joinPeer, leavePeer: leavePeer, paint: paintConsoleNote, peers: peersList,
        setZone: function(z){ zone = z; paintConsoleNote(); }, age: function(ms){ consoleJoinAt -= ms; paintConsoleNote(); } };`)(els, ui2, self);
    return { ...p, shown: () => Object.keys(els).filter((k) => !els[k].hidden), els };
  };
  const group = (...ips) => ({ grouped: true, stereo: false, members: [{ isSelf: true, ip: '192.0.2.21' }, ...ips.map((ip) => ({ ip }))] });

  it('says nothing until a CineMate is asked to join', () => {
    const p = load();
    p.paint();
    expect(p.shown()).toEqual([]);
    p.joinPeer(p.peers[1]);
    p.joinPeer(p.peers[2]); // an older ST Reborn may not know the model
    expect(p.shown()).toEqual([]);
    p.joinPeer(p.peers[0]);
    expect(p.shown()).toEqual(['peersConsoleNote']);
    expect(p.els.peersConsoleNote.textContent).toBe('HINT');
  });

  it('stays when the group fell apart, and goes after five minutes or when it is taken out', () => {
    const p = load();
    p.joinPeer(p.peers[0]);
    p.setZone(group('192.0.2.20'));
    expect(p.shown()).toEqual(['groupConsoleNote']);
    p.setZone({ grouped: false, members: [] });
    expect(p.shown()).toEqual(['peersConsoleNote']);
    p.age(300000);
    expect(p.shown()).toEqual([]);
    p.joinPeer(p.peers[0]);
    p.leavePeer({ ip: '192.0.2.20' });
    p.paint();
    expect(p.shown()).toEqual([]);
  });

  it('shows for a CineMate that leads, and not for a group without one or a pair', () => {
    const p = load({ self: 'Cinemate' });
    p.paint();
    expect(p.shown()).toEqual([]);
    p.setZone(group('192.0.2.22'));
    expect(p.shown()).toEqual(['groupConsoleNote']);
    const q = load();
    q.setZone(group('192.0.2.22'));
    expect(q.shown()).toEqual([]);
    q.setZone({ ...group('192.0.2.20'), stereo: true });
    expect(q.shown()).toEqual([]);
  });

  it('also says it in the speaker list of the new layout, which opens apart from the group card', () => {
    const p = load({ ui2: true });
    p.setZone(group('192.0.2.20'));
    expect(p.shown()).toEqual(['groupConsoleNote', 'peersConsoleNote']);
  });

  it('uses the words of the app', () => {
    expect(page).toContain(`cmGrpHint:"${en['group.consoleHint']}"`);
    expect(page).toContain(`cmGrpHint:"${de['group.consoleHint']}"`);
  });
});
