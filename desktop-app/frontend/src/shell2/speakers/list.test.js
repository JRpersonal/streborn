// Speakers > list (#1287, phase 3): the pill precedence of a card, the fixed
// groups, the cards the list builds from the sidebar's rows, and the markup
// (named actions, words for every state, the offline card's note).
import { describe, it, expect } from 'vitest';
import { LOCK_ICON } from '../../glyphs.js';
import {
  LIST_PILL_ORDER, fixedGroupRoles, listPillHTML, listPillKind, listPillLabel,
  speakerListHTML, speakerListModel,
} from './list.js';
import { setLocale } from '../../i18n/index.js';
import { setUpdateRunning } from '../../updaterunning.js';
import { noteStrStarting } from '../../strstarting.js';

setLocale('en');

const ALL = {
  updateRunning: true, updateFinishing: true, offline: true, startingUp: true, strNotRunning: true, firmwareFirst: true, stock: true, playing: true,
  standby: true, updateReady: true, stereoPair: true, fixedGroup: true,
};
const FLAG = {
  updateRunning: 'updateRunning', updateFinishing: 'updateFinishing', notReachable: 'offline', startingUp: 'startingUp', strNotRunning: 'strNotRunning', firmwareFirst: 'firmwareFirst', boseOriginal: 'stock',
  playing: 'playing', standby: 'standby', updateReady: 'updateReady', stereoPair: 'stereoPair', fixedGroup: 'fixedGroup',
};

describe('listPillKind', () => {
  it('names every state alone', () => {
    for (const kind of LIST_PILL_ORDER) {
      const f = { [FLAG[kind]]: true };
      // A speaker whose STR stopped is a Bose original with the marker.
      if (kind === 'strNotRunning') f.stock = true;
      expect(listPillKind(f), kind).toBe(kind);
    }
    expect(listPillKind({})).toBe('');
    expect(listPillKind(null)).toBe('');
  });

  it('keeps the precedence: an update running, not reachable, starting up, kind, doing, needs, belongs', () => {
    expect(LIST_PILL_ORDER).toEqual(['updateRunning', 'updateFinishing', 'notReachable', 'startingUp', 'strNotRunning', 'firmwareFirst', 'boseOriginal',
      'playing', 'standby', 'updateReady', 'stereoPair', 'fixedGroup']);
    // Take the winner away one by one: the next in line shows.
    const f = { ...ALL };
    const seen = [];
    for (;;) {
      const k = listPillKind(f);
      if (!k) break;
      seen.push(k);
      if (k === 'strNotRunning') f.strNotRunning = false;
      else f[FLAG[k]] = false;
    }
    expect(seen).toEqual(LIST_PILL_ORDER);
  });

  it('shows a repair, not a first install, for a speaker whose STR stopped', () => {
    expect(listPillKind({ stock: true, strNotRunning: true })).toBe('strNotRunning');
    expect(listPillKind({ stock: true })).toBe('boseOriginal');
  });

  it('says what a playing speaker does before it says it is due an update or paired', () => {
    expect(listPillKind({ playing: true, updateReady: true, stereoPair: true })).toBe('playing');
    expect(listPillKind({ updateReady: true, fixedGroup: true })).toBe('updateReady');
    expect(listPillKind({ offline: true, playing: true })).toBe('notReachable');
  });

  it('draws every pill with words, the dot or the lock hidden', () => {
    for (const kind of LIST_PILL_ORDER) {
      const html = listPillHTML(kind);
      expect(html, kind).toContain(`data-kind="${kind}"`);
      expect(html, kind).toContain(kind === 'fixedGroup' ? LOCK_ICON : '<span class="u-pill-dot" aria-hidden="true"></span>');
      expect(listPillLabel(kind), kind).toBeTruthy();
      expect(html, kind).toContain(listPillLabel(kind));
    }
    expect(listPillLabel('updateReady')).toBe('Update ready');
    expect(listPillLabel('fixedGroup')).toBe('Fixed group');
    expect(listPillLabel('boseOriginal')).toBe('Ready for STR');
    expect(listPillHTML('')).toBe('');
  });
});

const box = (n, id, name, extra = {}) => ({
  host: `192.0.2.${n}`, port: 8888, deviceID: id, friendlyName: name, model: 'SoundTouch 10',
  version: 'v1.0.19', kind: 'STR', ...extra,
});
const LR = box(50, 'AAA', 'Living room', { model: 'SoundTouch 30' });
const BED = box(52, 'BBB', 'Bedroom');
const OLD = box(54, 'CCC', 'Hallway', { model: 'SoundTouch 20', version: 'v1.0.10' });
const NUR = box(75, 'DDD', 'Nursery', { strSilent: true });
const OFF = box(53, 'EEE', 'Office', { offline: true, offlineSinceSec: 600 });
const TL = box(71, 'F01', 'Terrace left');
const TR = box(72, 'F02', 'Terrace right');
const DIN = box(73, 'F03', 'Dining room', { model: 'SoundTouch 20' });
const HALL = box(74, 'F04', 'Hall');
const KIT = { host: '192.0.2.51', port: 8090, deviceID: 'KKK', friendlyName: 'Kitchen', model: 'SoundTouch 10', kind: 'stock' };
const BOXES = [LR, BED, OLD, NUR, OFF, TL, TR, DIN, HALL, KIT];
const PAIR = { id: 'p', master: 'F01', name: 'Terrace', members: [{ deviceID: 'F01', ip: TL.host, role: 'LEFT' }, { deviceID: 'F02', ip: TR.host, role: 'RIGHT' }] };
const ZONES = {
  F03: { members: [], permanent: true, remembered: [{ deviceID: 'F04', ip: HALL.host, name: 'Hall' }] },
};

const ctx = (extra = {}) => ({
  currentBox: LR,
  nowPlayState: 'PLAY_STATE',
  nowSource: 'INTERNET_RADIO',
  nowName: 'Best Of Rock.FM',
  boxPlaying: { AAA: true },
  needsUpdate: (b) => b.version === 'v1.0.10',
  stereoPairs: [PAIR],
  zoneLive: ZONES,
  pairName: (p) => p.name,
  appVersion: 'v1.0.19',
  ...extra,
});

describe('fixedGroupRoles', () => {
  it('finds a stored fixed group: the main speaker and its members', () => {
    const roles = fixedGroupRoles(ZONES, BOXES);
    expect(roles.get(DIN.host)).toEqual({ role: 'main', members: ['Hall'] });
    expect(roles.get(HALL.host)).toEqual({ role: 'member', main: 'Dining room' });
    expect(roles.size).toBe(2);
  });

  it('finds a live fixed group by its members, and ignores a plain live group', () => {
    const live = { F03: { permanent: true, members: [{ deviceID: 'F03', ip: DIN.host }, { deviceID: 'F04', ip: HALL.host }] } };
    expect(fixedGroupRoles(live, BOXES).get(DIN.host)).toEqual({ role: 'main', members: ['Hall'] });
    const plain = { F03: { members: [{ deviceID: 'F03' }, { deviceID: 'F04' }] } };
    expect(fixedGroupRoles(plain, BOXES).size).toBe(0);
    expect(fixedGroupRoles(null, BOXES).size).toBe(0);
  });

  it('marks only the main speaker while guests play on top of the fixed group', () => {
    const zone = { master: 'F03', permanentWithGuests: true, setAside: { members: [{ deviceID: 'F04', ip: HALL.host }] },
      members: [DIN, HALL, BED].map((b) => ({ deviceID: b.deviceID, ip: b.host })) };
    const rows = speakerListModel(BOXES, ctx({ zoneLive: { F03: zone } })).rows;
    const of = (b) => rows.find((r) => r.host === b.host);
    expect(of(DIN).pill).toBe('fixedGroup');
    expect(of(DIN).pillTitle).toBe('Fixed group: the other speakers play along whenever this one plays.');
    for (const b of [HALL, BED]) expect(of(b).pill).not.toBe('fixedGroup');
  });
});

describe('speakerListModel', () => {
  const model = speakerListModel(BOXES, ctx());
  const row = (host) => model.rows.find((r) => r.hosts.includes(host));

  it('has one card per speaker and one for the stereo pair, in the app order', () => {
    expect(model.rows.map((r) => r.name)).toEqual(['Living room', 'Bedroom', 'Hallway', 'Nursery', 'Office',
      'Terrace', 'Dining room', 'Hall', 'Kitchen']);
    expect(row(TL.host)).toBe(row(TR.host));
    expect(row(TL.host).hosts).toEqual([TL.host, TR.host]);
  });

  it('gives every speaker the pill of its state', () => {
    expect(row(LR.host).pill).toBe('playing');
    expect(row(OLD.host).pill).toBe('updateReady');
    expect(row(NUR.host).pill).toBe('startingUp');
    expect(row(OFF.host).pill).toBe('notReachable');
    expect(row(TL.host).pill).toBe('stereoPair');
    expect(row(DIN.host).pill).toBe('fixedGroup');
    expect(row(HALL.host).pill).toBe('fixedGroup');
    expect(row(KIT.host).pill).toBe('boseOriginal');
    // Standby is known for the speaker you control only, as in the sidebar.
    expect(row(BED.host).pill).toBe('');
    const asleep = speakerListModel(BOXES, ctx({ currentBox: BED, nowSource: 'STANDBY', nowPlayState: '', boxPlaying: {} }));
    expect(asleep.rows.find((r) => r.host === BED.host).pill).toBe('standby');
  });

  it('says what the speaker is, what plays and which group it belongs to', () => {
    expect(row(LR.host).meta).toBe('SoundTouch 30 · STR v1.0.19');
    expect(row(LR.host).now).toBe('Best Of Rock.FM');
    expect(row(BED.host).now).toBe('');
    expect(row(TL.host).meta).toBe('Stereo pair of Terrace left + Terrace right');
    // A pair without a name of its own is named by its halves: no repeat.
    const unnamed = speakerListModel(BOXES, ctx({ pairName: () => '' }));
    expect(unnamed.rows.find((r) => r.host === TL.host).name).toBe('Terrace left + Terrace right');
    expect(unnamed.rows.find((r) => r.host === TL.host).meta).toBe('SoundTouch 10');
    expect(row(KIT.host).meta).toBe('SoundTouch 10 · Bose original');
    expect(row(DIN.host).group).toBe('Main speaker of a fixed group with Hall');
    expect(row(HALL.host).group).toBe('In the fixed group of Dining room');
    expect(row(OLD.host).updateLine).toBe('STR v1.0.10 installed, v1.0.19 is ready. The speaker restarts once.');
  });

  it('offers the list-level actions: update, set up STR, nothing on an offline or starting speaker', () => {
    expect(row(OLD.host).action).toBe('update');
    expect(row(KIT.host).action).toBe('setup');
    expect(row(LR.host).action).toBe('');
    const due = speakerListModel(BOXES, ctx({ needsUpdate: () => true }));
    expect(due.rows.find((r) => r.host === OFF.host).action).toBe('');
    expect(due.rows.find((r) => r.host === NUR.host).action).toBe('');
    // A playing speaker that is due an update keeps "Playing" and gets the chip.
    expect(due.rows.find((r) => r.host === LR.host).pill).toBe('playing');
    expect(due.rows.find((r) => r.host === LR.host).chips).toEqual(['update']);
    expect(due.rows.find((r) => r.host === OLD.host).chips).toEqual([]);
    expect(due.rows.find((r) => r.host === OFF.host).chips).toEqual([]);
    // While its update runs, the card says so instead of offering it again.
    const running = speakerListModel(BOXES, ctx({ otaHost: OLD.host, otaRunning: true }));
    expect(running.rows.find((r) => r.host === OLD.host).action).toBe('updating');
    expect(running.updating).toBe(true);
  });

  it('counts the reachable speakers waiting for an update', () => {
    expect(model.waiting).toBe(1);
    expect(speakerListModel(BOXES, ctx({ needsUpdate: () => true })).waiting).toBe(8);
    expect(speakerListModel(BOXES, ctx({ needsUpdate: undefined })).waiting).toBe(0);
  });

  it('carries the offline speaker\'s last sighting and its search state', () => {
    expect(row(OFF.host).offlineSince).toBe(600);
    const s = speakerListModel(BOXES, ctx({ search: new Map([[OFF.host, 'still']]) }));
    expect(s.rows.find((r) => r.host === OFF.host).search).toBe('still');
  });

  it('marks the speaker you control', () => {
    expect(model.rows.filter((r) => r.current).map((r) => r.host)).toEqual([LR.host]);
  });

  it('keeps a way to each half of a stereo pair', () => {
    expect(row(TL.host).halves).toEqual([{ host: TL.host, name: 'Terrace left' }, { host: TR.host, name: 'Terrace right' }]);
    expect(row(LR.host).halves).toEqual([]);
  });

  it('offers no setup on a Bose original that is not reachable', () => {
    const gone = speakerListModel([{ ...KIT, offline: true }], ctx());
    expect(gone.rows[0].pill).toBe('notReachable');
    expect(gone.rows[0].action).toBe('');
  });
});

describe('speakerListHTML', () => {
  const html = speakerListHTML(speakerListModel(BOXES, ctx()));

  it('opens each speaker, a Bose original the setup, and marks the current one', () => {
    expect(html).toContain(`data-host="${LR.host}" data-route="speaker" aria-current="true"`);
    expect(html).toContain(`data-host="${KIT.host}" data-route="add" aria-label="Kitchen, Ready for STR. Opens the setup"`);
    expect((html.match(/aria-current="true"/g) || []).length).toBe(1);
    expect((html.match(/class="spl-open /g) || []).length).toBe(9);
  });

  it('names each half of a pair on its button, and searches for an offline Bose original', () => {
    expect(html).toContain(`data-act="half" data-host="${TR.host}">Settings of Terrace right</button>`);
    const gone = speakerListHTML(speakerListModel([{ ...KIT, offline: true }], ctx()));
    expect(gone).toContain(`data-host="${KIT.host}" data-route="search"`);
    expect(gone).not.toContain('Opens the setup');
    expect(gone).not.toContain('data-act="setup"');
  });

  it('names the speaker in every action', () => {
    expect(html).toContain('data-act="update" data-host="192.0.2.54" aria-label="Update STR on Hallway">Update</button>');
    expect(html).toContain('data-act="setup" data-host="192.0.2.51" aria-label="Set up STR on Kitchen">Set up STR</button>');
    expect(html).toContain('data-act="search" data-host="192.0.2.53" aria-label="Search again for Office">Search again</button>');
  });

  it('explains an offline speaker in its own card', () => {
    expect(html).toContain('Not reachable, last seen 10 minutes ago.');
    expect(html).toContain('Check that it has power and is in the same network as this computer, then search again. If your Wi-Fi changed, press Check.');
    const busy = speakerListHTML(speakerListModel(BOXES, ctx({ search: new Map([[OFF.host, 'busy']]) })));
    expect(busy).toContain('aria-disabled="true" aria-busy="true"');
    const still = speakerListHTML(speakerListModel(BOXES, ctx({ search: new Map([[OFF.host, 'still']]) })));
    expect(still).toContain('class="spl-note-result">Office is still not reachable.');
  });

  it('explains a speaker starting up', () => {
    expect(html).toContain('STR is starting on this speaker.');
  });

  it('ends with groups, update all speakers and add speaker', () => {
    expect(html).toContain('data-act="groups" aria-label="Set up stereo pairs and fixed groups">Set up</button>');
    // "1 needs an update" beside the blue "Update all speakers" (the
    // gradient .btn-primary of "Update now"), the same words as the head
    // (updateall.js).
    expect(html).toContain('<span class="spl-foot-text">1 needs an update</span>');
    expect(html).toContain('class="btn btn-primary ui2-upd-all spl-act" data-act="updateAll" aria-label="Update all speakers, 1 needs an update">Update all speakers</button>');
    const two = speakerListHTML(speakerListModel(BOXES, ctx({ needsUpdate: (b) => b.kind !== 'stock' })));
    expect(two).toMatch(/<span class="spl-foot-text">\d+ need an update<\/span>/);
    expect(html).toContain('data-act="add">Add speaker</button>');
    const none = speakerListHTML(speakerListModel(BOXES, ctx({ needsUpdate: () => false })));
    expect(none).not.toContain('data-act="updateAll"');
  });

  it('escapes names and says so when there is no speaker', () => {
    const odd = speakerListHTML(speakerListModel([{ ...LR, friendlyName: 'Living <Room>' }], ctx()));
    expect(odd).toContain('Living &lt;Room&gt;');
    expect(speakerListHTML(speakerListModel([], ctx()))).toContain('No speakers found yet.');
    expect(speakerListHTML(null)).toContain('No speakers found yet.');
  });
});

describe('the speaker check on the cards', () => {
  const GONE = { ...KIT, host: '192.0.2.60', deviceID: 'GGG', friendlyName: 'Cellar', strNotRunning: true };
  const list = [...BOXES, GONE];
  const rowOf = (m, host) => m.rows.find((r) => r.hosts.includes(host));
  const found = (verdict) => ({ host: GONE.host, verdict, pcNetworks: '192.0.2.0/24 on WLAN', summary: '' });

  it('checks a speaker whose STR stopped instead of sending it to the setup', () => {
    const m = speakerListModel(list, ctx());
    expect(rowOf(m, GONE.host).pill).toBe('strNotRunning');
    expect(rowOf(m, GONE.host).action).toBe('check');
    const html = speakerListHTML(m);
    expect(html).toContain(`data-act="check" data-host="${GONE.host}" aria-label="Check why Cellar is not answering">Check</button>`);
    expect(html).toContain(`data-host="${GONE.host}" data-route="check"`);
    expect(html).not.toContain(`data-act="setup" data-host="${GONE.host}"`);
    // A first-time Bose original is still set up directly.
    expect(rowOf(m, KIT.host).action).toBe('setup');
  });

  it('offers the setup again only when the check finds STR gone from an answering speaker', () => {
    const silent = speakerListModel(list, ctx({ checks: new Map([[GONE.host, found('str-silent')]]) }));
    expect(rowOf(silent, GONE.host).action).toBe('setup');
    expect(speakerListHTML(silent)).toContain(`data-host="${GONE.host}" data-route="add"`);
    for (const v of ['off-network', 'no-answer', 'other-network', 'hung', 'pc-offline', 'ok']) {
      const m = speakerListModel(list, ctx({ checks: new Map([[GONE.host, found(v)]]) }));
      expect(rowOf(m, GONE.host).action, v).toBe('check');
    }
  });

  it('shows what the check found with its steps, in the card', () => {
    const m = speakerListModel(list, ctx({ checks: new Map([[GONE.host, found('hung')]]) }));
    const html = speakerListHTML(m);
    expect(html).toContain('Cellar is on the network, but its Bose software does not answer.');
    expect(html).toContain('<ol class="spk-check-steps"><li>Unplug the speaker for ten seconds');
  });

  it('puts a Check next to Search again on an offline card, busy while it runs', () => {
    const html = speakerListHTML(speakerListModel(BOXES, ctx()));
    expect(html).toContain('data-act="check" data-host="192.0.2.53" aria-label="Check why Office is not answering">Check</button>');
    const busy = speakerListHTML(speakerListModel(BOXES, ctx({ checks: new Map([[OFF.host, 'busy']]) })));
    expect(busy).toContain('data-act="check" data-host="192.0.2.53" aria-disabled="true" aria-busy="true" aria-label="Checking Office...">Checking Office...</button>');
    const off = speakerListHTML(speakerListModel(BOXES, ctx({ checks: new Map([[OFF.host, { ...found('off-network'), host: OFF.host }]]) })));
    expect(off).toContain('Nothing answers at 192.0.2.53, not even a ping. Office is probably switched off or no longer on your Wi-Fi.');
    expect(off).toContain('Add speaker');
    expect(off).toContain('New router, Wi-Fi name or password?');
    const wired = BOXES.map((b) => (b.host === OFF.host ? { ...b, wiredAddrs: OFF.host } : b));
    const cable = speakerListHTML(speakerListModel(wired, ctx({ checks: new Map([[OFF.host, { ...found('off-network'), host: OFF.host }]]) })));
    expect(cable).toContain('Add speaker');
    expect(cable).not.toContain('New router');
  });

  it('tells an offline Bose original that answers again it can be set up, not installed "again"', () => {
    const KOFF = { ...KIT, host: '192.0.2.61', deviceID: 'KOF', friendlyName: 'Garage', offline: true };
    const m = speakerListModel([...BOXES, KOFF], ctx({ checks: new Map([[KOFF.host, { ...found('str-silent'), host: KOFF.host }]]) }));
    expect(rowOf(m, KOFF.host).checkBox).toMatchObject({ kind: 'stock', strNotRunning: false });
    const html = speakerListHTML(m);
    expect(html).toContain('Garage answers again. You can set it up now.');
    expect(html).not.toContain('but STR does not answer on it');
    expect(html).not.toContain('install STR again');
  });

  it('restarts a hung Portable with AUX instead of unplugging it', () => {
    const PORT = { ...GONE, host: '192.0.2.62', deviceID: 'PPP', friendlyName: 'Patio', model: 'SoundTouch Portable' };
    const m = speakerListModel([...BOXES, PORT], ctx({ checks: new Map([[PORT.host, { ...found('hung'), host: PORT.host }]]) }));
    const html = speakerListHTML(m);
    expect(html).toContain('<ol class="spk-check-steps"><li>Put the Portable on its charger, then hold AUX');
    expect(html).not.toContain('Unplug the speaker for ten seconds');
  });

  it('carries no check on a speaker that answers', () => {
    const m = speakerListModel(BOXES, ctx({ checks: new Map([[LR.host, found('off-network')]]) }));
    expect(rowOf(m, LR.host).check).toBe('');
  });
});

// "Remove from list" (#1852): only on a card whose speaker is not reachable.
describe('remove from list', () => {
  const rowOf = (m, host) => m.rows.find((r) => r.hosts.includes(host));
  const REMOVE = 'data-act="remove" data-host="192.0.2.53" aria-label="Remove Office from the list">Remove from list</button>';

  it('offers it on the offline card only', () => {
    const m = speakerListModel(BOXES, ctx());
    expect(m.rows.filter((r) => r.remove).map((r) => r.host)).toEqual([OFF.host]);
    expect(rowOf(m, OFF.host).remove).toBe('offer');
    const html = speakerListHTML(m);
    expect(html).toContain(REMOVE);
    expect(html.match(/data-act="remove"/g)).toHaveLength(1);
  });

  it('offers it on an offline Bose original too', () => {
    const m = speakerListModel([{ ...KIT, offline: true }], ctx());
    expect(m.rows[0].remove).toBe('offer');
  });

  it('does not offer it while an update from this app restarts the speaker', () => {
    setUpdateRunning(OFF.host, true);
    try {
      const m = speakerListModel(BOXES, ctx());
      expect(rowOf(m, OFF.host).pill).toBe('updateRunning');
      expect(rowOf(m, OFF.host).remove).toBe('');
      expect(speakerListHTML(m)).not.toContain('data-act="remove"');
    } finally {
      setUpdateRunning(OFF.host, false);
    }
    const pending = speakerListModel([{ ...OFF, otaPending: true }], ctx());
    expect(pending.rows[0].remove).toBe('');
    const held = speakerListModel([OFF], ctx({ installHolds: { [OFF.host]: { since: 1 } } }));
    expect(held.rows[0].remove).toBe('');
  });

  it('does not offer it on a stereo pair\'s card', () => {
    const m = speakerListModel([{ ...TL, offline: true }, { ...TR, offline: true }], ctx());
    expect(m.rows[0].kind).toBe('pair');
    expect(m.rows[0].offline).toBe(true);
    expect(m.rows[0].remove).toBe('');
  });

  it('is busy while it runs, and says in the card why an entry stays', () => {
    const busy = speakerListModel(BOXES, ctx({ removals: new Map([[OFF.host, 'busy']]) }));
    expect(rowOf(busy, OFF.host).remove).toBe('busy');
    expect(speakerListHTML(busy)).toContain('data-act="remove" data-host="192.0.2.53" aria-disabled="true" aria-busy="true"');
    const stays = speakerListModel(BOXES, ctx({ removals: new Map([[OFF.host, 'Office answers again, so it stays in the list.']]) }));
    expect(rowOf(stays, OFF.host).remove).toBe('offer');
    expect(speakerListHTML(stays)).toContain('class="spl-note-result">Office answers again, so it stays in the list.</p>');
    // A note for a speaker that answers is not shown.
    const other = speakerListModel(BOXES, ctx({ removals: new Map([[LR.host, 'x']]) }));
    expect(rowOf(other, LR.host).removeNote).toBe('');
  });
});

// Discussion #2096: a speaker STR ran on that is only starting up again after
// a restart says so on its card, offers no install and no check, and says
// "STR not running" again once the start-up window has passed.
describe('a speaker STR ran on that is starting up again', () => {
  const REP = { host: '192.0.2.61', port: 8090, deviceID: 'RRR', friendlyName: 'Den', model: 'SoundTouch 10', kind: 'stock', strNotRunning: true };
  const cardOf = (now) => {
    noteStrStarting([REP], now);
    return speakerListModel([REP], ctx()).rows[0];
  };

  it('says "STR starting" with the wait note, and nothing to press', () => {
    noteStrStarting([{ ...REP, offline: true }], Date.now() - 1000);
    const card = cardOf(Date.now());
    expect(card.pill).toBe('startingUp');
    expect(card.startingUp).toBe(true);
    expect(card.action).toBe('');
    expect(card.check).toBe('');
    const html = speakerListHTML(speakerListModel([REP], ctx()));
    expect(html).toContain('STR starting');
    expect(html).toContain('STR is starting on this speaker.');
    expect(html).not.toContain('STR not running');
  });

  it('says "STR not running" again after the window', () => {
    noteStrStarting([{ ...REP, offline: true }], Date.now() - 10 * 60 * 1000);
    const card = cardOf(Date.now() - 9 * 60 * 1000);
    expect(card.pill).toBe('strNotRunning');
  });
});
