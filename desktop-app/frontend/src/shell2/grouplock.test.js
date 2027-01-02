import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  beforeToggle, changedText, createGroupLock, failText, LOCK_NOTE_MS, LOCK_REPRESS_MS, lockHTML, lockModel, lockNoteHTML, lockNoteModel, nameList,
} from './grouplock.js';
import { sidebarHTML, sidebarModel, sidebarSignature } from './speakers.js';
import { applyOptimisticZone, fetchZoneLive, fixedGroupRoles, holdPermanent, isFixedGroup, resetZoneLivePoll } from '../groups.js';
import { LOCK_ICON, LOCK_OPEN_ICON } from '../glyphs.js';
import { state } from '../state.js';
import { clearUpdateRunning, setUpdateRunning } from '../updaterunning.js';
import { setLocale, t } from '../i18n/index.js';

setLocale('en');

const M = { host: '192.0.2.1', port: 8888, deviceID: 'AA11BB22CC01', kind: 'str', friendlyName: 'Living Room', version: '1.0' };
const A = { host: '192.0.2.2', port: 8888, deviceID: 'AA11BB22CC02', kind: 'str', friendlyName: 'Kitchen', version: '1.0' };
const B = { host: '192.0.2.3', port: 8888, deviceID: 'AA11BB22CC03', kind: 'str', friendlyName: 'Bath', version: '1.0' };
const members = [M, A].map((b) => ({ deviceID: b.deviceID, ip: b.host }));
const zone = (extra = {}) => ({ master: M.deviceID, senderIP: M.host, members, permanentToggle: true, ...extra });
const model = (own = {}, ctx = {}, boxes = [M, A, B]) => sidebarModel(boxes, {
  currentBox: M, zoneLive: { [M.deviceID]: zone(own), [A.deviceID]: zone(), [B.deviceID]: {} }, ...ctx,
});
const deferred = () => { let ok, no; const p = new Promise((a, b) => { ok = a; no = b; }); return { p, ok, no }; };

describe('the lock in the sidebar', () => {
  it('is an open lock with "Group", or a closed one with "Fixed group"', () => {
    const open = sidebarHTML(model());
    expect(open).toContain(`${LOCK_OPEN_ICON} <span>${t('ui2.side.lock.group')}</span>`);
    expect(open).toContain('aria-pressed="false"');
    expect(open).toContain(`aria-label="${t('ui2.side.lock.makeFixed')}" title="${t('ui2.side.lock.makeFixed')}"`);
    expect(open).not.toContain('is-fixed');
    const shut = sidebarHTML(model({ permanent: true }));
    expect(shut).toContain(`${LOCK_ICON} <span>${t('ui2.speakers.groups.pillFixed')}</span>`);
    expect(shut).toContain('aria-pressed="true"');
    expect(shut).toContain('is-fixed has-lock');
    // One mark, in the place of the plain one.
    expect(shut.match(/<li class="ui2-spk-fixed">/g)).toHaveLength(1);
    expect(open).toContain('<li class="ui2-spk-fixed"><button type="button" class="ui2-spk-lock" aria-pressed="false"');
  });

  it('is closed for a fixed group that plays with guests on top', () => {
    expect(model({ permanentWithGuests: true }).lock.fixed).toBe(true);
    expect(model({ permanentWithGuests: true }).groupFixed).toBe(true);
    expect(isFixedGroup({ permanentWithGuests: true })).toBe(true);
    expect(isFixedGroup({})).toBe(false);
    expect(isFixedGroup(null)).toBe(false);
  });

  it('is the plain mark on a speaker that cannot change it, or cannot be reached', () => {
    const old = model({ permanentToggle: undefined, permanent: true });
    expect(old.lock).toBeNull();
    expect(sidebarHTML(old)).toContain('ui2-spk-fixed');
    expect(sidebarHTML(old)).not.toContain('ui2-spk-lock');
    expect(sidebarHTML(model({ permanentToggle: undefined }))).not.toContain('<li class="ui2-spk-fixed"');
    const args = { grouped: true, groupSize: 2, entry: zone({ permanent: true }) };
    expect(lockModel({ ...args, master: { ...M, offline: true } })).toBeNull();
    expect(lockModel({ ...args, master: M })).not.toBeNull();
  });

  it('is not there for a lone speaker', () => {
    expect(sidebarModel([M, A], { currentBox: M, zoneLive: { [M.deviceID]: { permanentToggle: true } } }).lock).toBeNull();
    expect(lockModel({ grouped: true, groupSize: 1, master: M, entry: zone() })).toBeNull();
  });

  it('changes the repaint signature with every state it can show', () => {
    const note = { host: M.host, port: M.port, tone: 'ok', fixed: false, text: 'x' };
    const sigs = [model(), model({ permanent: true }), model({}, { lockBusy: new Set([M.host]) }), model({}, { lockNote: note }), model({ permanentToggle: undefined })]
      .map((m) => sidebarSignature(m));
    expect(new Set(sigs).size).toBe(sigs.length);
  });

  it('takes no press while the speaker has not answered', () => {
    expect(lockHTML({ fixed: true, host: M.host, port: 1, busy: true })).toContain('aria-busy="true" aria-disabled="true"');
    expect(lockHTML({ fixed: true, host: M.host, port: 1, busy: false })).not.toContain('aria-disabled');
    expect(lockHTML(null)).toBe('');
  });
});

describe('the lock of a main speaker on older STR software', () => {
  const old = (own = {}, { version = 'v1.27.0', needsUpdate = () => true, ...ctx } = {}, more = {}) => {
    const m = { ...M, version, ...more };
    return sidebarModel([m, A, B], {
      currentBox: A, needsUpdate, zoneLive: { [M.deviceID]: zone({ permanentToggle: undefined, ...own }), [A.deviceID]: zone(), [B.deviceID]: {} }, ...ctx,
    });
  };
  afterEach(() => clearUpdateRunning());

  it('looks the same and says what it needs, fixed or not', () => {
    const shut = sidebarHTML(old({ permanent: true }));
    expect(shut).toContain(`${LOCK_ICON} <span>${t('ui2.speakers.groups.pillFixed')}</span>`);
    expect(shut).toContain(`title="${t('ui2.side.lock.oldFixed', { name: 'Living Room' })}"`);
    expect(shut).toContain('data-needs-update aria-expanded="false"');
    expect(shut).not.toContain('aria-pressed');
    expect(shut.match(/<li class="ui2-spk-fixed">/g)).toHaveLength(1);
    const open = sidebarHTML(old());
    expect(open).toContain(`${LOCK_OPEN_ICON} <span>${t('ui2.side.lock.group')}</span>`);
    expect(open).toContain(`aria-label="${t('ui2.side.lock.oldGroup', { name: 'Living Room' })}"`);
  });

  it('is the plain mark whenever the software is not known to be too old', () => {
    const plain = [
      old({ permanent: true }, { version: '' }),
      old({ permanent: true }, { version: 'v1.28.1' }),
      old({ permanent: true }, { version: 'v1.27.0-40-gabc1234' }),
      old({ permanent: true }, { version: 'v1.0.0' }),
      // Current, updated elsewhere, or still finishing its update.
      old({ permanent: true }, { needsUpdate: () => false }),
      old({ permanent: true }, { needsUpdate: null }),
      old({ permanent: true }, {}, { offline: true }),
      old({}, { zoneLive: { [M.deviceID]: null, [A.deviceID]: zone({ permanentToggle: undefined }) } }),
    ];
    for (const m of plain) expect(m.lock).toBeNull();
    for (const m of plain.slice(0, 6)) expect(sidebarHTML(m)).toContain('ui2-spk-fixed');
    setUpdateRunning(M.host, true);
    expect(old({ permanent: true }).lock).toBeNull();
    clearUpdateRunning();
    expect(old({ permanent: true }).lock).not.toBeNull();
    // A speaker that says it can, can: whatever version the list still shows.
    expect(old({ permanentToggle: true }).lock.needsUpdate).toBeUndefined();
  });

  it('reads versions as releases only', () => {
    for (const v of ['v1.28.0', 'v1.27.0', '1.9.12', 'v0.9.88']) expect(beforeToggle(v), v).toBe(true);
    for (const v of ['v1.28.1', 'v1.29.0', 'v2.0.0', 'dev', '', undefined, '1.0.0']) expect(beforeToggle(v), String(v)).toBe(false);
  });

  it('keeps its note only while the speaker still needs the update', () => {
    const note = { host: M.host, port: M.port, tone: 'update', text: failText('too-old', 'Living Room') };
    const shown = old({ permanent: true }, { lockNote: note });
    expect(shown.lockNote).toBe(note);
    const html = sidebarHTML(shown);
    expect(html).toContain('aria-expanded="true"');
    expect(html).toContain(`<button type="button" class="ui2-spk-locklink ui2-spk-lockupd" data-host="${M.host}"`);
    expect(html).toContain(t('ui2.side.lock.toUpdate'));
    expect(html).not.toContain('ui2-spk-lockundo');
    expect(model({ permanent: true }, { lockNote: note }).lockNote).toBeNull();
    expect(old({ permanent: true }, { lockNote: note, needsUpdate: () => false }).lockNote).toBeNull();
    expect(sidebarSignature(shown)).not.toBe(sidebarSignature(old({ permanent: true })));
  });
});

describe('the note', () => {
  const lock = { fixed: true, host: M.host };
  const ok = { host: M.host, port: 8888, tone: 'ok', fixed: true, text: 'a <b>' };

  it('stands under its own group, and a success only while it is true', () => {
    expect(lockNoteModel(ok, { master: M, lock })).toBe(ok);
    expect(lockNoteModel(ok, { master: A, lock })).toBeNull();
    expect(lockNoteModel(ok, { master: M, lock: { ...lock, fixed: false } })).toBeNull();
    expect(lockNoteModel(ok, { master: M, lock: null })).toBeNull();
    // The group is gone: that is what the failure says.
    expect(lockNoteModel({ ...ok, tone: 'error' }, { master: M, lock: null })).not.toBeNull();
  });

  it('offers Undo after a success, and is an alert without it after a failure', () => {
    expect(lockNoteHTML(ok)).toContain('data-want="loose"');
    expect(lockNoteHTML({ ...ok, fixed: false })).toContain('data-want="fixed"');
    expect(lockNoteHTML(ok)).toContain('a &lt;b&gt;');
    expect(lockNoteHTML(ok)).not.toContain('role="alert"');
    const bad = lockNoteHTML({ ...ok, tone: 'error' });
    expect(bad).toContain('role="alert"');
    expect(bad).not.toContain('<button');
  });

  it('names the speakers the way the language does', () => {
    expect(nameList(['A', 'B'], 'de')).toBe('A und B');
    expect(nameList(['A', 'B', 'C'], 'en')).toBe('A, B, and C');
    expect(changedText(true, 'Living Room', ['Kitchen'])).toBe('From now on Kitchen plays along whenever Living Room plays.');
    expect(changedText(true, 'Living Room', ['Kitchen', 'Bath'])).toBe('From now on Kitchen and Bath play along whenever Living Room plays.');
    expect(changedText(false, 'Living Room', [])).toBe(t('ui2.side.lock.nowLoose'));
  });

  it('has words of its own for every refusal', () => {
    const all = ['no-group', 'stereo-pair', 'save-failed', 'too-old', ''].map((c) => failText(c, 'Kitchen'));
    expect(new Set(all).size).toBe(all.length);
    for (const s of all) expect(s).toContain('Kitchen');
    expect(failText('something-new', 'Kitchen')).toBe(failText('save-failed', 'Kitchen'));
  });
});

describe('a press', () => {
  let at, timers, sent, said, held, answer, lingers, lock, refreshed;
  beforeEach(() => {
    at = 10_000; timers = []; sent = []; said = []; held = []; refreshed = 0; lingers = false;
    lock = createGroupLock({
      now: () => at,
      later: (fn, ms) => timers.push([fn, ms]),
      send: (...args) => { sent.push(args); answer = deferred(); return answer.p; },
      hold: (b, fixed) => { held.push(['hold', fixed]); return { done: (v) => held.push(['done', v]), failed: () => held.push(['failed']) }; },
      boxFor: (h) => [M, A].find((b) => b.host === h) || null,
      nameOf: (b) => b.friendlyName,
      memberNames: (b, ms) => (ms || [{ name: 'Kitchen' }]).map((m) => m.name),
      repaint: () => {}, say: (x) => said.push(x), refresh: () => { refreshed += 1; }, lingers: () => lingers,
    });
  });

  it('explains a lock that waits for an update, sends nothing, and goes with a second press', () => {
    lock.explain(M.host);
    const text = failText('too-old', 'Living Room');
    expect(lock.note()).toMatchObject({ host: M.host, tone: 'update', text });
    expect(said).toEqual([text]);
    // The other half of a double click leaves it.
    at += LOCK_REPRESS_MS - 1;
    lock.explain(M.host);
    expect(lock.note()).not.toBeNull();
    at += LOCK_REPRESS_MS;
    lock.explain(M.host);
    expect(lock.note()).toBeNull();
    at += LOCK_REPRESS_MS;
    lock.explain(M.host);
    const [drop, ms] = timers[timers.length - 1];
    expect(ms).toBe(LOCK_NOTE_MS);
    drop();
    expect(lock.note()).toBeNull();
    expect(sent).toEqual([]);
    expect(held).toEqual([]);
    expect(refreshed).toBe(0);
  });

  it('shows the new state at once, says what it means, and offers Undo', async () => {
    const p = lock.press(M.host, true);
    expect(held).toEqual([['hold', true]]);
    expect(lock.busy.has(M.host)).toBe(true);
    answer.ok({ ok: true, permanent: true, members: [{ name: 'Kitchen' }] });
    await p;
    expect(sent).toEqual([[M.host, M.port, true, false]]);
    expect(held).toEqual([['hold', true], ['done', true]]);
    expect(lock.busy.size).toBe(0);
    expect(lock.note()).toMatchObject({ host: M.host, tone: 'ok', fixed: true, text: changedText(true, 'Living Room', ['Kitchen']) });
    expect(said).toEqual([lock.note().text]);
    expect(refreshed).toBe(1);
  });

  it('sends nothing for the second half of a double click, before or after the answer', async () => {
    const p = lock.press(M.host, true);
    lock.press(M.host, false);
    answer.ok({ ok: true, permanent: true });
    await p;
    at += LOCK_REPRESS_MS - 1;
    lock.press(M.host, false);
    expect(sent).toHaveLength(1);
    at += 1;
    lock.press(M.host, false);
    expect(sent).toHaveLength(2);
  });

  it('Undo sends the state from before the tap with undo, and leaves no new note', async () => {
    const p = lock.press(M.host, false);
    answer.ok({ ok: true, permanent: false });
    await p;
    const q = lock.press(M.host, true, { undo: true });
    expect(lock.note()).toBeNull();
    answer.ok({ ok: true, permanent: true, members: [{ name: 'Kitchen' }] });
    await q;
    expect(sent[1]).toEqual([M.host, M.port, true, true]);
    expect(lock.note()).toBeNull();
    expect(said).toHaveLength(2);
  });

  it('goes back and says why when the speaker refuses or does not answer', async () => {
    for (const [end, text] of [
      [(a) => a.ok({ ok: false, code: 'no-group' }), failText('no-group', 'Living Room')],
      [(a) => a.ok(null), failText('save-failed', 'Living Room')],
      [(a) => a.no(new Error('timeout')), failText('', 'Living Room')],
    ]) {
      at += 10_000;
      held = [];
      const p = lock.press(M.host, true);
      end(answer);
      await p;
      expect(held).toEqual([['hold', true], ['failed']]);
      expect(lock.note()).toMatchObject({ tone: 'error', text });
      expect(lock.busy.size).toBe(0);
    }
    expect(said).toEqual([]);
  });

  it('follows the state the speaker reports, guests included', async () => {
    const p = lock.press(M.host, true);
    answer.ok({ ok: true, permanent: false });
    await p;
    expect(held[1]).toEqual(['done', false]);
    const q = lock.press(M.host, true, { undo: true });
    answer.ok({ ok: true, permanent: false, permanentWithGuests: true });
    await q;
    expect(held[3]).toEqual(['done', true]);
  });

  it('keeps the note while the pointer or the keyboard is on it', async () => {
    const p = lock.press(M.host, true);
    answer.ok({ ok: true, permanent: true });
    await p;
    const [drop, ms] = timers.pop();
    expect(ms).toBe(LOCK_NOTE_MS);
    lingers = true;
    drop();
    expect(lock.note()).not.toBeNull();
    lingers = false;
    timers.pop()[0]();
    expect(lock.note()).toBeNull();
  });

  it('turns "did not answer" into the success once the speaker shows that it did it', async () => {
    const shut = (fixed, busy = false) => ({ host: M.host, port: M.port, fixed, busy });
    const p = lock.press(M.host, true);
    answer.no(new Error('timeout'));
    await p;
    expect(lock.confirm(shut(false))).toBe(false);
    expect(lock.confirm(null)).toBe(false);
    expect(lock.confirm(shut(true, true))).toBe(false);
    expect(lock.confirm({ ...shut(true), host: A.host })).toBe(false);
    expect(lock.note()).toMatchObject({ tone: 'error' });
    expect(lock.confirm(shut(true))).toBe(true);
    expect(lock.note()).toMatchObject({ host: M.host, port: M.port, tone: 'ok', fixed: true, text: changedText(true, 'Living Room', ['Kitchen']) });
    expect(said).toEqual([lock.note().text]);
    expect(lock.confirm(shut(true))).toBe(false);
    // An Undo that did work is said, without another Undo.
    const q = lock.press(M.host, false, { undo: true });
    answer.no(new Error('timeout'));
    await q;
    expect(lock.confirm(shut(false))).toBe(true);
    expect(lock.note()).toBeNull();
    expect(said).toHaveLength(2);
    // A refusal is an answer: it stays what it is.
    at += 10_000;
    const r = lock.press(M.host, true);
    answer.ok({ ok: false, code: 'save-failed' });
    await r;
    expect(lock.confirm(shut(true))).toBe(false);
  });

  it('knows the second click of a double one, on the lock and on Undo', async () => {
    expect(lock.doubleClick()).toBe(false);
    const p = lock.press(M.host, true);
    answer.ok({ ok: true, permanent: true });
    await p;
    expect(lock.doubleClick()).toBe(true);
    at += LOCK_REPRESS_MS;
    expect(lock.doubleClick()).toBe(false);
    lock.press(M.host, false, { undo: true });
    expect(lock.doubleClick()).toBe(true);
    at += LOCK_REPRESS_MS;
    expect(lock.doubleClick()).toBe(false);
  });

  it('a clock that is set back does not stop the list from taking clicks', async () => {
    vi.useFakeTimers({ toFake: ['Date'] });
    try {
      const l = createGroupLock({
        later: () => {}, send: async () => ({ ok: true, permanent: true }), hold: () => ({ done() {}, failed() {} }),
        boxFor: () => M, nameOf: () => '', memberNames: () => [], repaint() {}, say() {}, refresh() {}, lingers: () => false,
      });
      const start = performance.now();
      const mono = vi.spyOn(performance, 'now').mockReturnValue(start);
      await l.press(M.host, true);
      vi.setSystemTime(Date.now() - 3_600_000);
      mono.mockReturnValue(start + LOCK_REPRESS_MS + 1);
      expect(l.doubleClick()).toBe(false);
      mono.mockRestore();
    } finally { vi.useRealTimers(); }
  });

  it('does nothing for a speaker that left the list', async () => {
    await lock.press('192.0.2.99', true);
    expect(sent).toEqual([]);
  });
});

describe('the zone rounds during a press', () => {
  const fixed = () => isFixedGroup(state.zoneLive[M.deviceID]);
  const round = (own) => fetchZoneLive([M, A], {}, async (h) => (h === M.host ? zone(own) : zone()));
  beforeEach(() => {
    vi.useFakeTimers();
    resetZoneLivePoll();
    state.zoneLive = { [M.deviceID]: zone(), [A.deviceID]: zone() };
  });
  afterEach(() => { resetZoneLivePoll(); state.zoneLive = {}; vi.useRealTimers(); });

  it('a round with the old state does not open the lock again', async () => {
    const h = holdPermanent(M, true);
    expect(fixed()).toBe(true);
    await round();
    expect(fixed()).toBe(true);
    // Under way when the speaker answered: still the old state.
    const gate = deferred();
    const late = fetchZoneLive([M, A], {}, async () => { await gate.p; return zone(); });
    vi.advanceTimersByTime(50);
    h.done(true);
    gate.ok();
    await late;
    expect(fixed()).toBe(true);
    // One that started after the answer counts, whatever it says.
    vi.advanceTimersByTime(50);
    await round({ permanent: true });
    expect(fixed()).toBe(true);
    await round();
    expect(fixed()).toBe(false);
  });

  it('a round right after the answer counts within the same millisecond', async () => {
    holdPermanent(M, true).done(true);
    await round();
    expect(fixed()).toBe(false);
  });

  it('a speaker that misses the round after the answer keeps what it answered', async () => {
    holdPermanent(M, true).done(true);
    vi.advanceTimersByTime(50);
    await fetchZoneLive([M, A], {}, async (h) => { if (h === M.host) throw new Error('busy'); return zone(); });
    expect(fixed()).toBe(true);
  });

  it('a failure puts back exactly what was there', () => {
    state.zoneLive[M.deviceID] = zone({ permanentWithGuests: true });
    const h = holdPermanent(M, false);
    expect(fixed()).toBe(false);
    h.failed();
    expect(state.zoneLive[M.deviceID]).toMatchObject({ permanent: false, permanentWithGuests: true });
  });

  it('a speaker added with "+" leaves the lock in place', () => {
    const next = [A, B].map((b) => ({ deviceID: b.deviceID, ip: b.host }));
    const own = (z) => applyOptimisticZone({ [M.deviceID]: z }, M, next)[M.deviceID];
    expect(own(zone({ permanent: true }))).toMatchObject({ permanentToggle: true, permanentWithGuests: true });
    expect(own(zone({ permanent: true })).permanent).toBeUndefined();
    expect(isFixedGroup(own(zone({ permanentWithGuests: true })))).toBe(true);
    expect(isFixedGroup(own(zone()))).toBe(false);
    // A stored fixed group at rest is not the group now put together.
    expect(isFixedGroup(own({ permanent: true, permanentToggle: true, remembered: [{ ip: A.host }] }))).toBe(false);
  });

  describe('a speaker taken out with "-"', () => {
    const f = (b) => ({ deviceID: b.deviceID, ip: b.host });
    const all = [M, A, B].map(f);
    const edit = (z, ...next) => applyOptimisticZone({ [M.deviceID]: z }, M, next.map(f))[M.deviceID];

    it('opens the lock of a fixed group at once, and "+" closes it again', () => {
      const out = edit(zone({ permanent: true, members: all }), A);
      expect(isFixedGroup(out)).toBe(false);
      expect(out.permanentToggle).toBe(true);
      expect(isFixedGroup(edit(out, A, B))).toBe(true);
    });

    it('a saved one that is only away does not open it', () => {
      const G = { host: '192.0.2.4', deviceID: 'AA11BB22CC04' };
      const H = { host: '192.0.2.5', deviceID: 'AA11BB22CC05' };
      const aside = { setAside: { master: M.deviceID, members: [f(A), f(B)] } };
      const guests = (...on) => zone({ permanentWithGuests: true, members: [M, A, ...on].map(f), ...aside });
      // Fixed A+B, B away: "+" G.
      const plus = edit(zone({ permanent: true, notJoined: [f(B)] }), A, G);
      expect(plus).toMatchObject({ permanentWithGuests: true, setAside: { members: [f(A), f(B)] } });
      // And on from there, and from what the speaker says itself: "+" H, "-" H.
      expect(isFixedGroup(edit(plus, A, G, H))).toBe(true);
      expect(isFixedGroup(edit(guests(G), A, G, H))).toBe(true);
      expect(isFixedGroup(edit(guests(G, H), A, G))).toBe(true);
      // The saved one that plays still opens it, and then all have to be back.
      const out = edit(guests(G, H), G, H);
      expect(isFixedGroup(out)).toBe(false);
      expect(isFixedGroup(edit(out, A, G, H))).toBe(false);
      expect(isFixedGroup(edit(out, A, B, G, H))).toBe(true);
    });

    it('with guests on top, only a saved one opens it', () => {
      const z = zone({ permanentWithGuests: true, members: all, setAside: { master: M.deviceID, members: [f(A)] } });
      expect(isFixedGroup(edit(z, A))).toBe(true);
      expect(isFixedGroup(edit(z, B))).toBe(false);
      // Who is saved is not known: no closed lock on a guess.
      expect(isFixedGroup(edit(zone({ permanentWithGuests: true, members: all }), A))).toBe(false);
    });

    it('a group just let go does not close again on "+"', () => {
      state.zoneLive[M.deviceID] = zone({ permanentWithGuests: true, setAside: { members: [f(A)] } });
      holdPermanent(M, false);
      expect(isFixedGroup(edit(state.zoneLive[M.deviceID], A, B))).toBe(false);
    });
  });

  it('with guests on top only the main speaker has a role, with the saved names', () => {
    const roles = (extra) => fixedGroupRoles({ [M.deviceID]: zone({ permanentWithGuests: true, members: [M, A, B].map((b) => ({ deviceID: b.deviceID, ip: b.host })), ...extra }) }, [M, A, B]);
    expect([...roles({ setAside: { members: [{ ip: A.host }] } })]).toEqual([[M.host, { role: 'main', members: ['Kitchen'] }]]);
    expect([...roles({})]).toEqual([[M.host, { role: 'main', members: [] }]]);
    const row = model({ permanentWithGuests: true }).pinned[0];
    expect(row.groupMain).toBe('Main speaker');
  });
});
