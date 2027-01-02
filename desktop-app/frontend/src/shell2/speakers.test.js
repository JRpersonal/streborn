// The UI 2.0 sidebar speaker list (#1284): one row per speaker, the playing
// group pinned, "+" and "-" exactly where the group edit would act.
import { describe, it, expect } from 'vitest';
import { LOCK_ICON } from '../glyphs.js';
import { readFileSync } from 'node:fs';
import { actionLabel, pairIconShown, rovingIndex, rowNameShown, sidebarHTML, sidebarModel, sidebarSignature, speakerRowLabel } from './speakers.js';
import { groupMemberBoxes, stereoPairsOf } from '../groups.js';
import en from '../i18n/bundles/en.json';
import { setLocale } from '../i18n/index.js';

setLocale('en');

const css = readFileSync(new URL('./shell2.css', import.meta.url), 'utf8');

const box = (n, id, name, extra = {}) => ({ host: `192.0.2.${n}`, port: 8888, deviceID: id, kind: 'STR', friendlyName: name, ...extra });
const M = box(20, 'MMM', 'Living room');
const F = box(21, 'FFF', 'Kitchen');
const P1 = box(22, 'P1P', 'Terrace left');
const P2 = box(23, 'P2P', 'Terrace right');
const O = box(24, 'OOO', 'Garage', { offline: true });
const S = box(25, 'SSS', 'Bedroom', { kind: 'stock', port: 8090 });
const I1 = box(26, 'II1', 'Office');
const I2 = box(27, 'II2', 'Hall');
const I3 = box(28, 'II3', 'Bath');
const NET = [M, F, P1, P2, O, S, I1, I2, I3];

const ZONES = {
  MMM: { master: 'MMM', members: [{ deviceID: 'MMM', ip: M.host }, { deviceID: 'FFF', ip: F.host }] },
  FFF: { master: 'MMM' },
  P1P: { stereo: { masterDeviceID: 'P1P', name: 'Terrace', members: [{ deviceID: 'P1P', role: 'LEFT' }, { deviceID: 'P2P', role: 'RIGHT' }] } },
  P2P: {},
  II1: {},
  II2: {},
  II3: {},
};
const PLAYING = { MMM: true, FFF: true, P1P: false, P2P: false, II1: false, II2: false, II3: false };

function model(over = {}) {
  const zoneLive = over.zoneLive || ZONES;
  return sidebarModel(over.boxes || NET, {
    currentBox: M,
    zoneLive,
    stereoPairs: stereoPairsOf(zoneLive),
    boxPlaying: PLAYING,
    pairName: (p) => p.name || '',
    ...over,
  });
}
const byHost = (m, b) => [...m.pinned, ...m.others].find((r) => r.hosts.includes(b.host));

describe('sidebar speaker model', () => {
  it('lists every speaker once, a live pair as one row named "(stereo)"', () => {
    const m = model();
    const rows = [...m.pinned, ...m.others];
    expect(rows).toHaveLength(8);
    const pair = byHost(m, P2);
    expect(pair).toBe(byHost(m, P1));
    expect(pair.kind).toBe('pair');
    expect(pair.name).toBe('Terrace (stereo)');
    expect(pair.pill).toBe('');
    // The pair joins the playing group as one member, by its pair master.
    expect(pair.action).toBe('add');
    expect(pair.master).toBe(M.host);
    expect(pair.host).toBe(P1.host);
  });

  // Discussion #2280: the two drawn halves left of a pair's name say it is a
  // pair, so the name on screen leaves "(stereo)" out; the full name stays
  // the row's name for every label.
  it('shows a pair without "(stereo)" only where its two halves are drawn', () => {
    const m = model();
    const pair = byHost(m, P1);
    expect(pairIconShown(pair)).toBe(true);
    expect(rowNameShown(pair)).toBe('Terrace');
    expect(speakerRowLabel(pair)).toMatch(/^Terrace \(stereo\)/);
    expect(rowNameShown(byHost(m, M))).toBe(byHost(m, M).name);
    // A pair row without both shapes keeps the suffix on screen.
    expect(pairIconShown({ kind: 'pair', models: ['SoundTouch 10'] })).toBe(false);
    expect(rowNameShown({ name: 'Terrace (stereo)' })).toBe('Terrace (stereo)');
    expect(rowNameShown(null)).toBe('');
  });

  // A stereo pair joins a group as ONE member, by its pair master, the way the
  // Bose app forms it (field bundle 2026-11-15): the leader's zone names the
  // pair master alone, the other half reports only its pair.
  it('pins a pair that is a member of the group as one row with a "-"', () => {
    const zl = {
      ...ZONES,
      MMM: { master: 'MMM', members: [{ deviceID: 'MMM', ip: M.host }, { deviceID: 'FFF', ip: F.host }, { deviceID: 'P1P', ip: P1.host }] },
      P1P: { master: 'MMM', senderIP: M.host, stereo: ZONES.P1P.stereo },
    };
    const m = model({ zoneLive: zl });
    const pair = byHost(m, P2);
    expect(pair).toBe(byHost(m, P1));
    expect(pair.pinned).toBe(true);
    expect(pair.action).toBe('remove');
    expect(pair.master).toBe(M.host);
    expect(m.pinned.map((r) => r.host)).toEqual([M.host, F.host, P1.host]);
  });

  it('pins the group you control, master first, and keeps the others in list order', () => {
    const m = model();
    expect(m.pinned.map((r) => r.host)).toEqual([M.host, F.host]);
    expect(m.headingKey).toBe('ui2.side.together');
    expect(m.others.map((r) => r.host)).toEqual([P1.host, O.host, S.host, I1.host, I2.host, I3.host]);
    // A selected follower pins its master's group, master first.
    const f = model({ currentBox: F });
    expect(f.pinned.map((r) => r.host)).toEqual([M.host, F.host]);
    // Alone and with nothing playing, the speaker you control is pinned by itself.
    const solo = model({ currentBox: I1, boxPlaying: { ...PLAYING, MMM: false, FFF: false } });
    expect(solo.pinned.map((r) => r.host)).toEqual([I1.host]);
    expect(solo.headingKey).toBe('ui2.side.controlling');
    expect(solo.memberCount).toBe(0);
  });

  it('pins the group that plays while you control an idle speaker, and "+" adds to it (#1284)', () => {
    // You control the idle Office while Living room + Kitchen play.
    const m = model({ currentBox: I1 });
    expect(m.pinned.map((r) => r.host)).toEqual([M.host, F.host]);
    expect(m.headingKey).toBe('ui2.side.together');
    const office = byHost(m, I1);
    expect(office.pinned).toBe(false);
    expect(office.isCurrent).toBe(true);
    // "+" on Hall (and on the Office you control) goes to the playing group's master.
    expect(byHost(m, I2)).toMatchObject({ action: 'add', master: M.host });
    expect(byHost(m, I1)).toMatchObject({ action: 'add', master: M.host });
    expect(byHost(m, F)).toMatchObject({ action: 'remove', master: M.host });
    expect(sidebarHTML(m)).toMatch(/data-host="192\.0\.2\.27"[^>]*data-master="192\.0\.2\.20"/);
    // The player still counts the speaker you control, which plays alone.
    expect(m.memberCount).toBe(0);
    // A single speaker playing that you do not control is headed "Playing".
    const one = model({ currentBox: I1, boxPlaying: { ...PLAYING, MMM: false, FFF: false, II2: true } });
    expect(one.pinned.map((r) => r.host)).toEqual([I2.host]);
    expect(one.headingKey).toBe('ui2.pill.playing');
    expect(byHost(one, I1)).toMatchObject({ action: 'add', master: I2.host });
    // Nothing plays: the speaker you control is pinned, to build a group before Play.
    const quiet = model({ currentBox: I1, boxPlaying: { ...PLAYING, MMM: false, FFF: false } });
    expect(quiet.pinned.map((r) => r.host)).toEqual([I1.host]);
    expect(quiet.headingKey).toBe('ui2.side.controlling');
    expect(byHost(quiet, I2)).toMatchObject({ action: 'add', master: I1.host });
    // Your own group plays too: yours comes first, the other one stays below.
    const both = model({
      currentBox: I1,
      boxPlaying: { ...PLAYING, II1: true },
    });
    expect(both.pinned.map((r) => r.host)).toEqual([I1.host]);
    expect(byHost(both, M).pinned).toBe(false);
  });

  it('offers "+" only on free, online, known STR speakers outside the group', () => {
    const m = model();
    // The idle stereo pair is offered as its one row (its pair master).
    expect([...m.pinned, ...m.others].filter((r) => r.action === 'add').map((r) => r.host)).toEqual([P1.host, I1.host, I2.host, I3.host]);
    for (const b of [O, S]) expect(byHost(m, b).action, b.friendlyName).toBe('');
    // An idle speaker joins at once: no review.
    expect(byHost(m, I1).review).toBeUndefined();
    // Playing on its own: "+" too, behind a review (the join review).
    const busy = model({ boxPlaying: { ...PLAYING, II1: true } });
    expect(byHost(busy, I1).action).toBe('add');
    expect(byHost(busy, I1).review).toBeTruthy();
    // Play state not read yet, or in another zone: no "+".
    const { II2: _unknown, ...noI2 } = PLAYING;
    expect(byHost(model({ boxPlaying: noI2 }), I2).action).toBe('');
    const zoned = model({ zoneLive: { ...ZONES, II3: { master: 'XXX' } } });
    expect(byHost(zoned, I3).action).toBe('');
    const { II3: _gone, ...noZoneI3 } = ZONES;
    expect(byHost(model({ zoneLive: noZoneI3 }), I3).action).toBe('');
  });

  it('offers nothing while you control a stock speaker and nothing plays, or a stereo pair', () => {
    const stock = model({ currentBox: S, boxPlaying: { ...PLAYING, MMM: false, FFF: false } });
    expect(stock.pinned).toEqual([]);
    expect([...stock.pinned, ...stock.others].some((r) => r.action)).toBe(false);
    // With music playing, a Bose original selected still lets you add to it.
    const busy = model({ currentBox: S });
    expect(busy.pinned.map((r) => r.host)).toEqual([M.host, F.host]);
    expect(byHost(busy, I1)).toMatchObject({ action: 'add', master: M.host });
    const pair = model({ currentBox: P2, boxPlaying: { ...PLAYING, MMM: false, FFF: false } });
    expect(pair.pairAlone).toBe(true);
    expect(pair.groupable).toBe(false);
    expect(pair.pinned.map((r) => r.kind)).toEqual(['pair']);
    expect([...pair.pinned, ...pair.others].some((r) => r.action)).toBe(false);
    expect(sidebarHTML(pair)).toContain(en['ui2.side.pairAlone']);
  });

  it('says what helps while a CineMate is in the pinned group (#2755)', () => {
    const hint = 'console can hang on DOWNLOAD';
    const plain = model();
    expect(plain.consoleHint).toBe(false);
    expect(sidebarHTML(plain)).not.toContain(hint);
    const was = F.model;
    F.model = 'Cinemate';
    try {
      const m = model();
      expect(m.consoleHint).toBe(true);
      expect(sidebarHTML(m)).toContain(hint);
      expect(sidebarSignature(m)).not.toBe(sidebarSignature({ ...m, consoleHint: false }));
    } finally { F.model = was; }
  });

  it('offers "-" on the members, never on the master, from the edit\'s own membership', () => {
    const m = model();
    expect(byHost(m, M).action).toBe('');
    expect(byHost(m, F).action).toBe('remove');
    // A follower only the master still lists (its own report is missing).
    const { FFF: _self, ...masterOnly } = ZONES;
    const k = model({ zoneLive: masterOnly });
    expect(k.pinned.map((r) => r.host)).toEqual([M.host, F.host]);
    expect(byHost(k, F).action).toBe('remove');
  });

  it('says "Playing together" only while the group plays', () => {
    const idle = model({ boxPlaying: { ...PLAYING, MMM: false, FFF: false } });
    expect(idle.pinned.map((r) => r.host)).toEqual([M.host, F.host]);
    expect(idle.headingKey).toBe('ui2.side.group');
    expect(sidebarHTML(idle)).toContain(en['ui2.side.group']);
    expect(model().headingKey).toBe('ui2.side.together');
  });

  it('counts the same members the player shows, a master-listed one included', () => {
    // Kitchen has no self-report; only the master's member list names it.
    const { FFF: _self, ...masterOnly } = ZONES;
    const k = model({ zoneLive: masterOnly });
    expect(k.memberCount).toBe(1);
    expect(groupMemberBoxes(M, masterOnly, NET)).toEqual([F]);
    // A member the master lists that discovery does not know has no row and no
    // slider, so it is not counted either.
    const ghost = { ...masterOnly, MMM: { master: 'MMM', members: [...masterOnly.MMM.members, { deviceID: 'GGG', ip: '192.0.2.99' }] } };
    expect(model({ zoneLive: ghost }).memberCount).toBe(1);
    expect(groupMemberBoxes(M, ghost, NET)).toEqual([F]);
  });

  it('never offers a lone pair half for a group', () => {
    const m = model({ boxes: [M, F, P1, I1] });
    const half = byHost(m, P1);
    expect(half.kind).toBe('str');
    expect(half.action).toBe('');
  });

  it('works for nine speakers: a group of two pinned, six others below', () => {
    const m = model();
    expect(m.pinned).toHaveLength(2);
    expect(m.others).toHaveLength(6);
  });

  it('pins a big group whole, shows every member, counts them and marks a fixed group', () => {
    const many = Array.from({ length: 8 }, (_, i) => box(40 + i, `G${i}G`, `Room ${i}`));
    const zl = {
      G0G: { master: 'G0G', members: many.map((b) => ({ deviceID: b.deviceID, ip: b.host })) },
      ...Object.fromEntries(many.slice(1).map((b) => [b.deviceID, { master: 'G0G' }])),
    };
    const m = model({ boxes: [...many, I1], currentBox: many[0], zoneLive: zl, stereoPairs: [] });
    expect(m.pinned).toHaveLength(8);
    expect(m.memberCount).toBe(7);
    // Every member shows: the pinned list has no row cap and is never a
    // scroll box of its own.
    expect(css).not.toMatch(/--u-spk-pinned/);
    expect(css).toMatch(/\.ui2-spk-pinned \.ui2-spk-list \{\s*flex: 0 0 auto;\s*\}/);
    expect(css).not.toMatch(/\.ui2-spk-pinned \.ui2-spk-list \{[^}]*overflow/);
    expect(m.grouped).toBe(true);
    expect(m.groupSize).toBe(8);
    expect(m.groupFixed).toBe(false);
    const html = sidebarHTML(m);
    expect(html).toContain('ui2-spk-pinned is-group has-current"');
    expect(html).toContain(`${en[m.headingKey]} (8)`);
    // A fixed group is framed in another colour and says what it is.
    const fixedZl = { ...zl, G0G: { ...zl.G0G, permanent: true } };
    const fm = model({ boxes: [...many, I1], currentBox: many[0], zoneLive: fixedZl, stereoPairs: [] });
    expect(fm.groupFixed).toBe(true);
    const fhtml = sidebarHTML(fm);
    expect(fhtml).toContain('ui2-spk-pinned is-group is-fixed has-current"');
    expect(fhtml).toContain(en['ui2.speakers.groups.pillFixed']);
    expect(css).toMatch(/\.ui2-spk-pinned\.is-group \.ui2-spk-list \{[^}]*border: 2px solid var\(--u-ok\)/);
    expect(css).toMatch(/\.ui2-spk-pinned\.is-fixed \.ui2-spk-list \{[^}]*border-color: var\(--u-accent\)/);
    // The others fill what the sidebar has left and scroll there.
    expect(css).toMatch(/\.ui2-spk-scroll \{[^}]*flex: 1 1 0;[^}]*overflow-y: auto/);
    expect(css).toMatch(/html\.ui2 \.ui2-spk \{[^}]*flex: 1 1 0;[^}]*min-height: calc\(var\(--u-spk-row\) \* 3\)/);
    // #2513: in a window too short for the speakers and Support STR, the box
    // holding both scrolls rather than squeezing the list to nothing.
    expect(css).toMatch(/html\.ui2 \.ui2-side-body \{[^}]*flex: 1 1 0;[^}]*min-height: 0;[^}]*overflow: hidden auto/);
  });
});

describe('sidebar speaker markup', () => {
  it('parts what you control from the other speakers: a panel, then a heading on a divider', () => {
    const html = sidebarHTML(model());
    const pinnedAt = html.indexOf('<div class="ui2-spk-pinned');
    const headAt = html.indexOf(`<div class="ui2-spk-subhead ui2-spk-othershead" id="ui2SpkOthersHead">${en['ui2.side.others']}</div>`);
    const scrollAt = html.indexOf('<div class="ui2-spk-scroll">');
    expect(pinnedAt).toBeGreaterThanOrEqual(0);
    expect(headAt).toBeGreaterThan(pinnedAt);
    expect(scrollAt).toBeGreaterThan(headAt);
    expect(html).toContain('<ul class="ui2-spk-list" aria-labelledby="ui2SpkOthersHead">');
    // The panel: its own ground, edge, corners and room below it.
    expect(css).toMatch(/html\.ui2 \.ui2-spk-pinned \{[^}]*margin: 0 0 6px;[^}]*border: 1px solid var\(--u-hairline\);[^}]*border-radius: var\(--u-radius-card\);[^}]*background: var\(--u-surface\);/);
    // The divider runs on from the heading's words, in the same line.
    expect(css).toMatch(/html\.ui2 \.ui2-spk-othershead::after \{[^}]*flex: 1 1 auto;[^}]*border-top: 1px solid var\(--u-hairline\)/);
    // "Fixed group" on the frame's line stands on the panel's ground now.
    expect(css).not.toMatch(/var\(--u-sidebar\) 50%\)/);
  });

  it('keeps the list a plain list with no heading when nothing is pinned or nothing else is there', () => {
    const none = sidebarHTML(model({ currentBox: null }));
    if (!none.includes('ui2-spk-pinned')) {
      expect(none).not.toContain('ui2SpkOthersHead');
      expect(none).toContain(`aria-label="${en['ui2.side.others']}"`);
    }
    const alone = sidebarHTML(sidebarModel([M], { currentBox: M }));
    expect(alone).toContain('ui2-spk-pinned');
    expect(alone).not.toContain('ui2SpkOthersHead');
  });

  it('says Offline in words and in the name, and keeps the row clickable', () => {
    const out = sidebarHTML(model());
    const row = out.match(/<li class="[^"]*is-offline[^"]*">[\s\S]*?<\/li>/)[0];
    expect(row).toContain(`>${en['ui2.pill.offline']}<`);
    expect(row).toContain(`aria-label="Garage, ${en['ui2.pill.offline']}"`);
    expect(row).not.toContain('disabled');
  });

  it('names a Bose original as ready for STR and that it opens the setup', () => {
    const m = model();
    const s = byHost(m, S);
    expect(speakerRowLabel(s)).toBe(`Bedroom, ${en['speaker.needsInstallBadge']}. Opens the setup`);
    expect(sidebarHTML(m)).toContain(en['speaker.needsInstallBadge']);
  });

  it('marks exactly one current row and gives Tab to one row', () => {
    const out = sidebarHTML(model());
    expect(out.match(/aria-current="true"/g)).toHaveLength(1);
    expect(out).toMatch(/data-host="192\.0\.2\.20"[^>]*tabindex="0"[^>]*aria-current="true"/);
    expect(out.match(/class="ui2-spk-pick"[^>]*tabindex="0"/g)).toHaveLength(1);
    // Only that row's action could take Tab too; the master has none.
    expect(out.match(/ui2-spk-act[^>]*tabindex="0"/g)).toBeNull();
    const moved = sidebarHTML(model(), { focusHost: F.host });
    expect(moved).toMatch(/class="ui2-spk-pick" data-host="192\.0\.2\.21"[^>]*tabindex="0"/);
    expect(moved.match(/ui2-spk-act[^>]*tabindex="0"/g)).toHaveLength(1);
  });

  it('names the action with the speaker, and says while it runs', () => {
    const m = model({ pending: new Set([I1.host]) });
    const r = byHost(m, I1);
    expect(r.pending).toBe(true);
    expect(actionLabel(r)).toBe('Adding Office...');
    expect(actionLabel(byHost(m, I2))).toBe('Play on Hall too');
    expect(actionLabel(byHost(m, F))).toBe('Take Kitchen out');
    const out = sidebarHTML(m);
    expect(out).toMatch(/class="u-btn u-btn--icon ui2-spk-act pending"[^>]*data-host="192\.0\.2\.26"[^>]*aria-busy="true"/);
    expect(out.match(/aria-busy="true"/g)).toHaveLength(1);
  });

  // Jens, 2026-12-06: the "+" only got a dotted outline on a button without
  // one, so nothing visible changed for the seconds a zone takes to form, and
  // the "+" was pressed again.
  it('shows a running group edit: a spinner that takes no click, and the words in the row', () => {
    const m = model({ pending: new Set([I1.host]) });
    const r = byHost(m, I1);
    expect(r.pendingWant).toBe('in');
    const out = sidebarHTML(m);
    const row = out.match(/<li class="[^"]*">(?:(?!<\/li>)[\s\S])*data-host="192\.0\.2\.26"[\s\S]*?<\/li>/g).find((li) => li.includes('ui2-spk-act'));
    expect(row).toMatch(/ui2-spk-act pending"[^>]*aria-busy="true" aria-disabled="true"[^>]*><span class="ui2-spk-spin" aria-hidden="true"><\/span><\/button>/);
    expect(row).not.toMatch(/>\+</);
    // On the row's state line, in place of the state.
    expect(row).toContain(`<span class="ui2-room-badges"><span class="ui2-spk-busy" data-kind="busy">${en['ui2.side.joining']}</span></span>`);
    // A row without an edit keeps its "+" and says nothing more.
    const idle = out.match(/<li class="[^"]*">(?:(?!<\/li>)[\s\S])*data-host="192\.0\.2\.27"[\s\S]*?<\/li>/)[0];
    expect(idle).toContain('<span aria-hidden="true">+</span>');
    expect(idle).not.toContain('aria-disabled');
    expect(idle).not.toContain('ui2-spk-busy');
    // "-" on a member: leaving.
    const out2 = sidebarHTML(model({ pending: new Set([F.host]) }));
    expect(out2).toContain(`data-kind="busy">${en['ui2.side.leaving']}</span>`);
    expect(actionLabel(byHost(model({ pending: new Set([F.host]) }), F))).toBe('Taking Kitchen out...');
    // The spinner turns only when motion is welcome; with reduced motion it
    // is a still ring.
    expect(css).toMatch(/@media \(prefers-reduced-motion: no-preference\) \{[^}]*\.ui2-spk-spin \{ animation: spin/);
    expect(css).not.toMatch(/\nhtml\.ui2 \.ui2-spk-spin \{[^}]*animation/);
  });

  it('says where a confirmed edit takes the speaker, not what its button would do next', () => {
    // The speakers accepted the join: the optimistic zone already puts Office
    // into the group, where its button is "-", while the poll confirms.
    const zl = { ...ZONES, MMM: { ...ZONES.MMM, members: [...ZONES.MMM.members, { deviceID: 'II1', ip: I1.host }] }, II1: { master: 'MMM' } };
    const m = model({ zoneLive: zl, pending: new Map([[I1.host, 'in']]) });
    const r = byHost(m, I1);
    expect(r.pinned).toBe(true);
    expect(r.action).toBe('remove');
    expect(r.pendingWant).toBe('in');
    expect(actionLabel(r)).toBe('Adding Office...');
    expect(sidebarHTML(m)).toContain(`data-kind="busy">${en['ui2.side.joining']}</span>`);
    // Leaving the other way round.
    const out = model({ pending: new Map([[I2.host, 'out']]) });
    expect(actionLabel(byHost(out, I2))).toBe('Taking Hall out...');
    // A Map entry without a direction (the edit still waits for its batch)
    // reads the row's own button.
    expect(byHost(model({ pending: new Map([[I2.host, '']]) }), I2).pendingWant).toBe('in');
    // A failure note stands there instead of the words.
    const noted = sidebarHTML(model({ pending: new Set([I1.host]), notes: { [I1.host]: { tone: 'error', text: 'Nope' } } }));
    expect(noted).not.toContain('ui2-spk-busy');
  });

  // Jens, 2026-12-06: a group made fixed with the same speakers kept its frame
  // and never got the "Fixed group" line. The repaint signature did not carry
  // the flag, so the poll that brought `permanent` repainted nothing.
  it('repaints when a group becomes a fixed one with the same rows', () => {
    const temp = model();
    const fixed = model({ zoneLive: { ...ZONES, MMM: { ...ZONES.MMM, permanent: true } } });
    expect(temp.groupFixed).toBe(false);
    expect(fixed.groupFixed).toBe(true);
    // Same rows, same heading: only the group's own flag differs, and the
    // main speaker's star (#2357), which the signature must not be the only
    // carrier of the flag for.
    const noStar = (rows) => rows.map(({ groupMain: _star, ...r }) => r);
    expect(fixed.pinned[0].groupMain).not.toBe(temp.pinned[0].groupMain);
    expect(JSON.stringify(noStar(fixed.pinned))).toBe(JSON.stringify(noStar(temp.pinned)));
    expect(sidebarSignature({ ...fixed, pinned: temp.pinned })).not.toBe(sidebarSignature(temp));
    expect(fixed.headingKey).toBe(temp.headingKey);
    expect(sidebarSignature(fixed)).not.toBe(sidebarSignature(temp));
    expect(sidebarHTML(fixed)).toContain(`<li class="ui2-spk-fixed">${LOCK_ICON} ${en['ui2.speakers.groups.pillFixed']}</li>`);
    expect(sidebarHTML(temp)).not.toContain('ui2-spk-fixed');
    // A short last word is marked: it stays readable when the rest is cut.
    const two = sidebarHTML(sidebarModel([{ ...M, friendlyName: 'Hall <b> 2' }], { currentBox: M }));
    expect(two).toContain('<span class="name-head">Hall &lt;b&gt;</span><span class="name-tail"> 2</span>');
    // Every model field sidebarHTML reads is in the signature.
    const base = sidebarSignature(temp);
    for (const [k, v] of [['grouped', false], ['groupSize', 9], ['pairAlone', true], ['connectOpen', true], ['emptyPhase', 'none'], ['allOffline', true]]) {
      expect(sidebarSignature({ ...temp, [k]: v }), k).not.toBe(base);
    }
    expect(sidebarSignature(temp, { levels: 'a' })).not.toBe(sidebarSignature(temp, { levels: 'b' }));
  });

  it('includes the state in every row name', () => {
    const m = model();
    expect(speakerRowLabel(byHost(m, M))).toBe(`Living room, ${en['ui2.pill.playing']}, ${en['ui2.side.mainSpeaker']}`);
    expect(speakerRowLabel(byHost(m, I1))).toBe('Office');
  });

  it('escapes speaker names', () => {
    const evil = box(30, 'EEE', '<img src=x onerror=alert(1)>');
    const out = sidebarHTML(model({ boxes: [M, evil] }));
    expect(out).not.toContain('<img');
    expect(out).toContain('&lt;img');
  });

  it('explains an empty list', () => {
    const empty = { pinned: [], others: [] };
    expect(sidebarHTML({ ...empty, searching: true })).toContain(en['speaker.searching']);
    expect(sidebarHTML(empty)).toContain(en['ui2.side.empty']);
  });
});

// Discussion #2296: a group that plays together is one thing in the sidebar.
// "Playing together" over it already says that every member plays, so no row
// in it repeats "Playing"; everywhere else a playing row shows the classic
// layout's small green speaker after its name instead of the word. The whole
// card of a group you control wears the selected tint.
describe('playing rows and the group as one (discussion #2296)', () => {
  const PLAYING_WORD = en['ui2.pill.playing'];
  const pickOf = (html, b) => html.match(new RegExp(`<button type="button" class="ui2-spk-pick" data-host="${b.host.replace(/\./g, '\\.')}"[\\s\\S]*?</button>`))[0];
  const pinnedOf = (html) => html.match(/<div class="ui2-spk-pinned[\s\S]*?<\/ul>/)[0];

  it('shows no "Playing" on the rows of a group that plays together', () => {
    const m = model();
    expect(m.headingKey).toBe('ui2.side.together');
    const html = sidebarHTML(m);
    const group = pinnedOf(html);
    expect(group).toContain(en['ui2.side.together']);
    // Neither the word pill nor the mark on any member row.
    expect(group).not.toContain('data-kind="playing"');
    expect(group).not.toContain('u-pill--ok');
    expect(group).not.toContain(`>${PLAYING_WORD}<`);
    for (const b of [M, F]) expect(byHost(m, b).playsInGroup).toBe(true);
  });

  it('keeps "Playing" in the accessible name of every row, inside the group too', () => {
    const m = model();
    const html = sidebarHTML(m);
    expect(speakerRowLabel(byHost(m, M))).toBe(`Living room, ${PLAYING_WORD}, ${en['ui2.side.mainSpeaker']}`);
    expect(speakerRowLabel(byHost(m, F))).toBe(`Kitchen, ${PLAYING_WORD}`);
    expect(pickOf(html, M)).toContain(`aria-label="Living room, ${PLAYING_WORD}, ${en['ui2.side.mainSpeaker']}"`);
    expect(pickOf(html, F)).toContain(`aria-label="Kitchen, ${PLAYING_WORD}"`);
  });

  it('keeps the other chips of a member row in a playing group', () => {
    const tile = (r) => (r.host === F.host ? { ...r, chips: ['update'] } : r);
    const m = model();
    const withChip = { ...m, pinned: m.pinned.map(tile) };
    const row = pickOf(sidebarHTML(withChip), F);
    expect(row).toContain('data-chip="update"');
    expect(row).not.toContain('data-kind="playing"');
    expect(speakerRowLabel(withChip.pinned[1])).toBe(`Kitchen, ${PLAYING_WORD}, ${en['speaker.updateChip']}`);
  });

  it('draws the green speaker mark, not the word, on a playing row outside a playing group', () => {
    // Hall plays on its own while you control the playing group.
    const m = model({ boxPlaying: { ...PLAYING, II2: true } });
    const hall = byHost(m, I2);
    expect(hall.pinned).toBe(false);
    expect(hall.pill).toBe('playing');
    const row = pickOf(sidebarHTML(m), I2);
    expect(row).toContain('class="ui2-spk-playing" data-kind="playing" role="img"');
    expect(row).toContain(`aria-label="${PLAYING_WORD}" title="${PLAYING_WORD}"`);
    expect(row).toContain('<polygon points="11 5 6 9 2 9 2 15 6 15 11 19 11 5">');
    // The mark sits in the name, after the words; no pill, no word on screen.
    expect(row).toMatch(/<span class="ui2-spk-text name-fit name-fit--2" title="Hall">Hall<\/span><span class="ui2-spk-playing"/);
    expect(row).not.toContain('u-pill');
    expect(row).not.toContain('ui2-room-badges');
    expect(row).toContain(`aria-label="Hall, ${PLAYING_WORD}"`);

    // The speaker you control, playing on its own: the mark too.
    const solo = model({ currentBox: I1, boxPlaying: { ...PLAYING, MMM: false, FFF: false, II1: true } });
    expect(solo.headingKey).toBe('ui2.side.controlling');
    const own = pickOf(sidebarHTML(solo), I1);
    expect(own).toContain('data-kind="playing" role="img"');
    expect(own).toContain(`aria-label="Office, ${PLAYING_WORD}"`);

    // A group that is not playing has no "Playing together" and nothing plays.
    const idle = model({ boxPlaying: { ...PLAYING, MMM: false, FFF: false } });
    expect(sidebarHTML(idle)).not.toContain('data-kind="playing"');
  });

  it('leaves the other pills as they were', () => {
    const html = sidebarHTML(model());
    expect(pickOf(html, O)).toContain(`<span class="u-pill-text">${en['ui2.pill.offline']}</span>`);
  });

  it('tints the whole card of a group you control while it plays, and only that one', () => {
    const own = sidebarHTML(model());
    expect(own).toContain('<div class="ui2-spk-pinned is-group has-current is-playing"');
    // Still exactly one row is yours.
    expect(own.match(/aria-current="true"/g)).toHaveLength(1);
    expect(pinnedOf(own).match(/ui2-spk-row is-current/g)).toHaveLength(1);
    // A follower you control: the same group, the same tint.
    expect(sidebarHTML(model({ currentBox: F }))).toContain('ui2-spk-pinned is-group has-current is-playing"');
    // The group plays while you control a speaker outside it: no tint.
    const outside = sidebarHTML(model({ currentBox: I1 }));
    expect(outside).toContain('<div class="ui2-spk-pinned is-group is-playing"');
    // A paused group you control is still yours, but not green: it shows the
    // plain card with your row selected.
    const paused = sidebarHTML(model({ boxPlaying: { ...PLAYING, MMM: false, FFF: false } }));
    expect(paused).toContain('<div class="ui2-spk-pinned is-group has-current"');
    expect(pinnedOf(paused)).not.toContain('is-playing');
    // A single speaker is no group.
    const solo = sidebarHTML(model({ currentBox: I1, boxPlaying: { ...PLAYING, MMM: false, FFF: false } }));
    expect(solo).not.toContain('has-current');
    // shell2.css: the card wears the green tint of "Playing", not the
    // selected blue of a playing key (#1587), only while it plays; your row
    // is a stronger green without the bar, and the contrast theme keeps the
    // bar and outlines it.
    expect(css).toMatch(/\.ui2-spk-pinned\.is-group\.has-current\.is-playing \.ui2-spk-list \{ background: color-mix\(in srgb, var\(--u-ok\) 14%, var\(--u-surface\)\); \}/);
    expect(css).toMatch(/\.ui2-spk-pinned\.is-group\.has-current\.is-playing \.ui2-spk-row\.is-current \.ui2-spk-pick:not\(:hover\) \{ background: color-mix\(in srgb, var\(--u-ok\) 26%, var\(--u-surface\)\); \}/);
    expect(css).toMatch(/html\.ui2:not\(\.a11y-contrast\) \.ui2-spk-pinned\.is-group \.ui2-spk-row\.is-current \.ui2-spk-pick::before \{ content: none; \}/);
    expect(css).toMatch(/\.ui2-spk-row\.is-current \.ui2-spk-pick::before \{[^}]*background: var\(--u-accent\)/);
    expect(css).toMatch(/html\.ui2\.a11y-contrast \.ui2-spk-pinned\.is-group\.has-current\.is-playing \.ui2-spk-row\.is-current \.ui2-spk-pick \{[^}]*outline: 1px solid var\(--u-accent\)/);
    expect(css).not.toMatch(/\.ui2-spk-pinned\.is-group\.has-current \.ui2-spk-list \{/);
    expect(css).toMatch(/\.ui2-spk-playing \{[^}]*color: var\(--u-ok\)/);
  });

  it('gives a single speaker you control that plays the same green as a playing group', () => {
    // The group was taken apart and Office, the speaker you control, plays on
    // its own (discussion #2296, 2026-12-09): green row and green speaker
    // mark, never the selected blue.
    const solo = model({ currentBox: I1, boxPlaying: { ...PLAYING, MMM: false, FFF: false, II1: true } });
    const html = sidebarHTML(solo);
    expect(html).toMatch(/<li class="ui2-spk-row is-current is-playing[ "]/);
    expect(pickOf(html, I1)).toContain('data-kind="playing" role="img"');
    // The same speaker idle: selected, not playing.
    const idle = sidebarHTML(model({ currentBox: I1, boxPlaying: { ...PLAYING, MMM: false, FFF: false } }));
    expect(idle).toMatch(/<li class="ui2-spk-row is-current[ "]/);
    expect(idle).not.toContain('is-current is-playing');
    // Another speaker that plays is marked playing, but only the speaker you
    // control is tinted (shell2.css needs is-current as well).
    const other = sidebarHTML(model({ boxPlaying: { ...PLAYING, II2: true } }));
    expect(other).toMatch(/<li class="ui2-spk-row is-playing[ "]/);
    // shell2.css: the row's tint is the group's tint, the green of "Playing".
    const tint = 'color-mix\\(in srgb, var\\(--u-ok\\) 14%, var\\(--u-surface\\)\\)';
    expect(css).toMatch(new RegExp(`html\\.ui2 \\.ui2-spk-row\\.is-current\\.is-playing \\.ui2-spk-pick \\{ background: ${tint}; \\}`));
  });
});

describe('rovingIndex', () => {
  it('steps and stops at the ends, jumps with Home and End', () => {
    expect(rovingIndex('ArrowDown', 0, 3)).toBe(1);
    expect(rovingIndex('ArrowDown', 2, 3)).toBe(2);
    expect(rovingIndex('ArrowUp', 0, 3)).toBe(0);
    expect(rovingIndex('ArrowUp', 2, 3)).toBe(1);
    expect(rovingIndex('Home', 2, 3)).toBe(0);
    expect(rovingIndex('End', 0, 3)).toBe(2);
    expect(rovingIndex('ArrowDown', -1, 3)).toBe(0);
  });
  it('leaves every other key alone', () => {
    expect(rovingIndex('Enter', 1, 3)).toBe(-1);
    expect(rovingIndex('ArrowRight', 1, 3)).toBe(-1);
    expect(rovingIndex('ArrowDown', 0, 0)).toBe(-1);
  });
});

// Phase 5: the states of the list. The empty list says why from the
// discovery itself, every speaker unreachable is said above the rows, and a
// row carries a note (an offline pick, a failed group edit) and the speaker
// package's attention chip, all part of the model and so of the signature.
describe('sidebar states (phase 5)', () => {
  const sig = (m) => JSON.stringify({ pinned: m.pinned, others: m.others, empty: m.emptyPhase, allOffline: m.allOffline });

  it('stays on searching until discovery is done, never a guess from an empty list', () => {
    for (const discovery of [null, { phase: 'searching', last: null }]) {
      const m = sidebarModel([], { discovery });
      expect(m.emptyPhase).toBe('searching');
      expect(m.searching).toBe(true);
      expect(sidebarHTML(m)).toContain(en['ui2.state.searchingTitle']);
    }
    const done = sidebarModel([], { discovery: { phase: 'done', found: 0 } });
    expect(done.emptyPhase).toBe('none');
    const html = sidebarHTML(done);
    expect(html).toContain(en['ui2.side.empty']);
    // Search again, Add speaker, Connect by address, in that order.
    expect([...html.matchAll(/data-state-act="(\w+)"/g)].map((x) => x[1])).toEqual(['search', 'add', 'connect']);
  });

  it('shows a failed search with its detail folded and Search again', () => {
    const m = sidebarModel([], { discovery: { phase: 'failed', error: 'mdns: no interface' } });
    expect(m.emptyPhase).toBe('failed');
    const html = sidebarHTML(m);
    expect(html).toContain(en['ui2.state.failedTitle']);
    expect(html).toContain('<details class="u-state-detail">');
    expect(html).toContain('mdns: no interface');
    expect(html).toContain('data-state-act="search"');
    expect(html).toContain('role="alert"');
  });

  it('keeps the old one-line text for a model without the phase', () => {
    expect(sidebarHTML({ pinned: [], others: [] })).toContain('class="ui2-spk-empty"');
  });

  it('says all offline above the rows, never instead of them', () => {
    const off = [box(40, 'O1', 'Attic', { offline: true }), box(41, 'O2', 'Cellar', { offline: true })];
    const m = sidebarModel(off, { discovery: { phase: 'done' } });
    expect(m.allOffline).toBe(true);
    const html = sidebarHTML(m);
    const summary = html.indexOf('data-phase="allOffline"');
    expect(summary).toBeGreaterThan(-1);
    expect(summary).toBeLessThan(html.indexOf('class="ui2-spk-row'));
    expect((html.match(/class="ui2-spk-row/g) || []).length).toBe(2);
    expect(model().allOffline).toBe(false);
  });

  it('puts the attention chip into the row, its name and the signature', () => {
    const plain = model();
    const marked = model({ attention: (h) => h === I1.host });
    expect(byHost(plain, I1).attention).toBeUndefined();
    expect(byHost(marked, I1).attention).toBe(en['ui2.state.needsAttention']);
    expect(sig(marked)).not.toBe(sig(plain));
    const html = sidebarHTML(marked);
    expect(html).toContain(`data-chip="attention">${en['ui2.state.needsAttention']}</span>`);
    expect(speakerRowLabel(byHost(marked, I1))).toContain(en['ui2.state.needsAttention']);
    // Worded by the speaker package itself.
    expect(byHost(model({ attention: () => 'Update failed' }), I1).attention).toBe('Update failed');
    // Without the dep: nothing.
    expect(sidebarHTML(plain)).not.toContain('data-chip="attention"');
  });

  it('reads the speaker package shape { items, chip }: a chip only when chip is set', () => {
    // shell2/attention.js speakerAttention always returns an object; a speaker
    // with nothing to say has chip null and must not get a chip.
    const quiet = model({ attention: () => ({ items: [], chip: null }) });
    expect(byHost(quiet, I1).attention).toBeUndefined();
    expect(sidebarHTML(quiet)).not.toContain('data-chip="attention"');
    const loud = model({ attention: (h) => (h === I1.host ? { items: [{ kind: 'storm' }], chip: { kind: 'danger', label: 'Needs attention' } } : { items: [], chip: null }) });
    expect(byHost(loud, I1).attention).toBe('Needs attention');
    expect((sidebarHTML(loud).match(/data-chip="attention"/g) || []).length).toBe(1);
  });

  // The chip said neither what was wrong nor where to read it (#1587).
  it('lays a button over the chip that carries the reason, and only where there is one', () => {
    const chip = { kind: 'warn', label: 'Needs attention' };
    const why = 'Kitchen: key "3" could not be kept.';
    const m = model({ attention: (h) => (h === I1.host ? { items: [{}], chip, why } : { items: [], chip: null, why: '' }) });
    const html = sidebarHTML(m);
    const btns = html.match(/<button type="button" class="ui2-spk-why"[^>]*>/g);
    expect(btns).toHaveLength(1);
    expect(btns[0]).toContain(`data-host="${I1.host}"`);
    expect(btns[0]).toContain('title="Kitchen: key &quot;3&quot; could not be kept."');
    expect(btns[0]).toMatch(/aria-label="[^"]*, Needs attention"/);
    // Another reason behind the same chip is another list.
    const other = model({ attention: (h) => (h === I1.host ? { items: [{}], chip, why: 'Something else' } : null) });
    expect(sidebarSignature(other)).not.toBe(sidebarSignature(m));
    expect(sidebarHTML(model({ attention: (h) => h === I1.host }))).not.toContain('ui2-spk-why');
  });

  it('puts an offline pick note into the row model, the signature and the row', () => {
    const notes = new Map([[O.host, { tone: 'busy', text: 'Garage is not reachable. Searching again...', host: O.host }]]);
    const plain = model();
    const noted = model({ notes });
    expect(byHost(noted, O).note).toMatchObject({ tone: 'busy', text: 'Garage is not reachable. Searching again...' });
    expect(sig(noted)).not.toBe(sig(plain));
    const html = sidebarHTML(noted);
    expect(html).toMatch(/<li class="ui2-spk-row[^"]*has-note[^"]*">[\s\S]*?<p class="ui2-spk-note ui2-spk-rownote" data-tone="busy">Garage is not reachable\. Searching again\.\.\.<\/p><\/li>/);
    // Not a failure: no alert, said by the live region instead.
    expect(html).not.toContain('role="alert"');
    const still = model({ notes: new Map([[O.host, { tone: 'warn', text: 'Still not reachable.', action: 'whatToTry', host: O.host }]]) });
    expect(sidebarHTML(still)).toContain(`data-note-act="whatToTry" data-host="${O.host}" aria-label="What to try for Garage">What to try</button>`);
  });

  it('gives a failed group edit an alert and Try again with the same master', () => {
    const notes = { [I1.host]: { tone: 'error', text: 'The group did not change.', action: 'retry', master: M.host, port: 8888, host: I1.host } };
    const html = sidebarHTML(model({ notes }));
    expect(html).toContain('data-tone="error" role="alert">The group did not change.</p>');
    expect(html).toContain(`data-note-act="retry" data-host="${I1.host}" data-port="8888" data-master="${M.host}" aria-label="Try again for Office">Try again</button>`);
  });
});

// The join review: "+" on a speaker that plays something else of its own
// first says, in that row, what it stops and what it plays instead.
describe('join review in the sidebar', () => {
  const FLUX = 'http://radio.example/fluxfm';
  const radio = (name, location = `http://radio.example/${name.toLowerCase()}`) => ({ name, source: 'INTERNET_RADIO', location });
  const busy = (over = {}) => model({
    boxPlaying: { ...PLAYING, II1: true },
    nowName: 'FluxFM',
    nowSource: 'INTERNET_RADIO',
    nowLocation: FLUX,
    boxNow: { II1: radio('Jazz24') },
    ...over,
  });

  it('builds the sentence from what the speaker and the group play', () => {
    expect(byHost(busy(), I1).review).toBe('Office stops Jazz24 and plays FluxFM.');
    // The group's music from the every-speaker poll when you control an idle one.
    const other = busy({ currentBox: I2, nowName: '', boxNow: { II1: radio('Jazz24'), MMM: radio('Radio Paradise') } });
    expect(byHost(other, I1).review).toBe('Office stops Jazz24 and plays Radio Paradise.');
    // Unnamed group music: the main speaker is named instead.
    expect(byHost(busy({ nowName: '' }), I1).review).toBe('Office stops Jazz24 and plays along with Living room.');
    // The very station the group plays: nothing to review, "+" acts at once.
    expect(byHost(busy({ boxNow: { II1: radio('FluxFM', FLUX) } }), I1).review).toBeUndefined();
    // Idle and standby speakers never get one.
    expect(byHost(busy(), I2).review).toBeUndefined();
  });

  it('still reviews a speaker whose music only shares the name with the group', () => {
    const along = 'Office stops what it is playing and plays along with Living room.';
    // Another stream of the same name.
    expect(byHost(busy({ boxNow: { II1: radio('FluxFM', 'http://other.example/flux') } }), I1).review).toBe(along);
    // Both on an AUX input of their own, from the speaker you control and
    // from the every-speaker poll.
    const aux = { name: 'AUX IN', source: 'AUX', location: '' };
    expect(byHost(busy({ nowName: 'AUX IN', nowSource: 'AUX', nowLocation: '', boxNow: { II1: { ...aux } } }), I1).review).toBe(along);
    // Two Spotify accounts, one playlist name.
    const liked = { name: 'Liked Songs', source: 'SPOTIFY', location: '/playback/container/x' };
    const other = busy({ currentBox: I2, nowName: '', boxNow: { II1: { ...liked }, MMM: { ...liked } } });
    expect(byHost(other, I1).review).toBe(along);
  });

  it('marks the "+" as a disclosure and draws the review only while it is open', () => {
    const closed = sidebarHTML(busy());
    expect(closed).toMatch(/ui2-spk-act"[^>]*data-host="192\.0\.2\.26"[^>]*data-review="1" aria-expanded="false"/);
    expect(closed).not.toContain('ui2-spk-join');
    // An idle speaker's "+" is a plain button.
    expect(closed).not.toMatch(/data-host="192\.0\.2\.27"[^>]*data-review/);
    const m = busy({ review: I1.host });
    expect(byHost(m, I1).reviewOpen).toBe(true);
    const open = sidebarHTML(m);
    expect(open).toMatch(/data-review="1" aria-expanded="true" aria-controls="ui2SpkJoin-192-0-2-26"/);
    expect(open).toMatch(/<li class="ui2-spk-row[^"]*has-join[^"]*">/);
    expect(open).toContain('<div class="ui2-spk-join" id="ui2SpkJoin-192-0-2-26" role="group" aria-labelledby="ui2SpkJoin-192-0-2-26-text">');
    expect(open).toContain('<p class="ui2-spk-join-text" id="ui2SpkJoin-192-0-2-26-text">Office stops Jazz24 and plays FluxFM.</p>');
    // Add makes exactly the edit the "+" would: same host, port and master.
    expect(open).toContain(`data-join="add" data-host="${I1.host}" data-port="8888" data-master="${M.host}" aria-label="Add Office">Add</button>`);
    expect(open).toContain(`data-join="cancel" data-host="${I1.host}" aria-label="Cancel, Office keeps playing">Cancel</button>`);
    // The primary action uses the action colour.
    expect(open).toMatch(/class="u-btn u-btn--primary ui2-spk-join-btn" data-join="add"/);
    // Only one review, on its own row.
    expect(open.match(/class="ui2-spk-join"/g)).toHaveLength(1);
  });

  // Jens, 2026-12-06: the Wi-Fi tooltip came only now and then. A closed
  // review is not drawn, but its words changed with every new song, and
  // the signature with them: the whole list was redrawn under the pointer.
  it('repaints for a new song only while the review that names it is open', () => {
    const before = busy();
    const after = busy({ nowName: 'Song 2' });
    expect(byHost(after, I1).review).not.toBe(byHost(before, I1).review);
    expect(sidebarHTML(after)).toBe(sidebarHTML(before));
    expect(sidebarSignature(after)).toBe(sidebarSignature(before));
    // Coming or going, the review still counts: the "+" says it opens one.
    expect(sidebarSignature(busy({ boxNow: { II1: radio('FluxFM', FLUX) } }))).not.toBe(sidebarSignature(before));
    // Open, its words are on screen, so a new song repaints.
    const open = busy({ review: I1.host });
    const openAfter = busy({ review: I1.host, nowName: 'Song 2' });
    expect(sidebarHTML(openAfter)).not.toBe(sidebarHTML(open));
    expect(sidebarSignature(openAfter)).not.toBe(sidebarSignature(open));
  });

  it('closes while the edit runs: a pending "+" is a plain toggle again', () => {
    const out = sidebarHTML(busy({ review: I1.host, pending: new Set([I1.host]) }));
    expect(out).not.toContain('ui2-spk-join');
    expect(out).not.toMatch(/data-host="192\.0\.2\.26"[^>]*data-review/);
  });

  it('escapes what the speakers report', () => {
    const out = sidebarHTML(busy({ boxNow: { II1: radio('<b>x</b>') }, review: I1.host }));
    expect(out).not.toContain('<b>x</b>');
    expect(out).toContain('&lt;b&gt;x&lt;/b&gt;');
  });

  // A paused speaker counted as idle and joined at once, ending its paused
  // session without a word.
  describe('a paused speaker', () => {
    const paused = (over = {}) => model({
      nowName: 'FluxFM',
      nowSource: 'INTERNET_RADIO',
      nowLocation: FLUX,
      boxPaused: { II1: true },
      boxNow: { II1: radio('Jazz24') },
      ...over,
    });

    it('gets the review too, worded for a paused session', () => {
      const m = paused();
      expect(byHost(m, I1).action).toBe('add');
      expect(byHost(m, I1).review).toBe('Office ends its paused Jazz24 and plays FluxFM.');
      expect(byHost(m, I1).reviewPaused).toBe(true);
      // Nothing named: the main speaker it plays along with.
      expect(byHost(paused({ boxNow: {}, nowName: '' }), I1).review).toBe('Office ends what it has paused and plays along with Living room.');
      // A playing speaker keeps its own wording.
      expect(byHost(busy(), I1).reviewPaused).toBeUndefined();
    });

    it('says Cancel leaves it paused', () => {
      const open = sidebarHTML(paused({ review: I1.host }));
      expect(open).toContain('<p class="ui2-spk-join-text" id="ui2SpkJoin-192-0-2-26-text">Office ends its paused Jazz24 and plays FluxFM.</p>');
      expect(open).toContain(`data-join="cancel" data-host="${I1.host}" aria-label="Cancel, Office stays paused">Cancel</button>`);
    });

    it('reads the speaker you control from its own status poll', () => {
      // You control Office (paused) while the living room plays: the "+" on
      // Office adds it to the living room's music.
      const ctx = { currentBox: I1, nowPlayState: 'PAUSE_STATE', nowSource: 'INTERNET_RADIO', nowName: 'Jazz24', nowLocation: 'http://radio.example/jazz24', boxPaused: {}, boxNow: { MMM: radio('FluxFM', FLUX) } };
      expect(byHost(model(ctx), I1).review).toBe('Office ends its paused Jazz24 and plays FluxFM.');
      // Paused in standby is asleep: it joins at once.
      expect(byHost(model({ ...ctx, nowSource: 'STANDBY' }), I1).review).toBeUndefined();
    });

    it('joins at once when it paused the very station the group plays, or is idle', () => {
      expect(byHost(paused({ boxNow: { II1: radio('FluxFM', FLUX) } }), I1).review).toBeUndefined();
      expect(byHost(paused({ boxPaused: {} }), I1).review).toBeUndefined();
      expect(byHost(paused(), I2).review).toBeUndefined();
    });
  });
});
