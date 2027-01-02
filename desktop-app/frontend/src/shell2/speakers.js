// shell2/speakers.js: every speaker in the UI 2.0 sidebar (#1284).
//
// DrDBanner's sidebar, adopted on #1284 on 14 October in place of the room
// switcher and the Output popover of the first draft. One list answers both
// questions of the window:
//
//   - which speaker you control: one click on its row;
//   - who plays along: "+" on an idle speaker adds it to what's playing (or,
//     with nothing playing, to the speaker you control), "-" on a member
//     takes it out again.
//
// The playing group is pinned on top, the rest scrolls on its own, so with
// eight or more speakers the navigation below never scrolls away. A stereo pair
// is one row ("Living room (stereo)"), because it only plays as a whole, and
// it joins another speaker's group as that one row.
//
// Pure: data in, markup out. The rows come from rooms.js (speakertile.js
// flags), the membership from groups.js: groupMembersOf is the very list the
// group edit acts on, and groupCandidates the set the Music view's chips
// offer, so a "+" never shows the opposite of what its click does. The click
// itself goes to toggleGroupMember (views/music/group.js), the one group edit
// path; nothing here forms or dissolves a zone.

import { t } from '../i18n/index.js';
import { CROWN_ICON, PAUSE_ICON, LOCK_ICON, PLAY_ICON, sized } from '../glyphs.js';
import { escapeAttr, escapeHtml } from '../utils.js';
import { consoleHintDue } from '../consolehint.js';
import { fixedGroupRoles, groupCandidates, groupMemberBoxes, groupMembersOf, inAnyStereoPair, isFixedGroup, masterOf, resolvePlayTarget } from '../groups.js';
import { roomItems } from './rooms.js';
import { CHIP_LABEL_KEYS, chipHTML, pillLabel, pillTitle, statusPillHTML, updateTitle } from './pill.js';
import { discoveryPhase, noSpeakersState } from './state.js';
import { pausedNow, rowTransport, rowTransportLabel } from './sessionplay.js';
import { joinReview } from './playclaim.js';
import { isUpdateRunning } from '../updaterunning.js';
import { lockHTML, lockModel, lockNoteHTML, lockNoteModel } from './grouplock.js';
import { labelVia } from '../boxes.js';
import { playingMarkSVG, SPEAKER_ICONS_MIN_PX, speakerIconHTML, speakerIconsWidth } from '../speakericon.js';
import { noMatchHTML } from './spksearch.js';
import { wifiOfMany, wifiSymbolHTML, wifiWords } from '../wifisignal.js';

const has = (o, k) => !!o && !!k && Object.prototype.hasOwnProperty.call(o, k);

// sidebarModel sorts the rows into the pinned group and the others.
//
//   ctx  everything roomItems reads, plus
//        zoneLive    the shared zone poll (state.zoneLive)
//        pending     the hosts whose group edit waits, runs or waits for
//                    the zone poll: a Set, or a Map host -> 'in' | 'out'
//                    (where the speaker is going; '' when not known yet,
//                    then the row's own "+" or "-" says it)
//        discovery   main.js state.discovery ({ phase, error, at, last }):
//                    the empty list says searching, none found or failed
//                    from it (state.js discoveryPhase). Without it, the old
//                    flag: searching (discovery has not answered yet)
//        notes       Map or object host -> { tone, text, action, label,
//                    master, port }: what happened to a row (an offline pick,
//                    a group edit that failed), shown under its name
//        attention   (host) => '' | true | 'words' | { items, chip, why }: a
//                    worded chip from the speaker package
//                    (deps.speakerAttention, shell2/attention.js returns
//                    { items, chip, why }, chip null when nothing is wrong;
//                    why, the reason, makes the chip a button); none
//                    without it
//        connectOpen the empty state's Connect by address block is open
//        boxPaused   { deviceID: bool } from the every-speaker poll: a paused
//                    row offers Play (sessionplay.js), and its "+" opens
//                    the join review, since joining ends the paused session
//        boxPlayAction { deviceID: 'pause' | 'wake' | 'resume' } from the
//                    every-speaker poll: a row in standby or stopped offers
//                    Play too, the player's own Play there (sessionplay.js)
//        transportPending  Map or object host -> 'pause' | 'resume' | 'wake':
//                    a row's own Play/Pause press that waits for the speaker
//        nowName     what the speaker you control plays (state.nowName), with
//        nowSource   its source (state.nowSource) and
//        nowLocation its stream (state.nowLocation)
//        boxNow      { deviceID: { name, source, location } } of what every
//                    other speaker plays, from the every-speaker poll
//                    (state.boxNow, shell2/playclaim.js statusNowItem)
//        review      the host whose join review is open ('' for none)
//        updateBusy  an update runs, or one a row's "Update" started is still
//                    on its way: every row's "Update" takes no press
//
// The pinned group is the group that plays (#1284: "the playing group stays
// pinned on top", "`+` on the idle ones ... adding it to what's playing"):
//
//   - the group of the speaker you control, when it plays;
//   - else the first group that plays, in the list's order (you control an
//     idle speaker while music plays elsewhere: "+" adds to that music);
//   - else, with nothing playing, the group of the speaker you control, so a
//     group can be put together before pressing Play.
//
// The group is its master (the speaker itself, or the master it follows) and
// the master's members. "+" and "-" edit exactly that group: the markup hands
// its master to the click (data-master), so the edit never lands on another.
export function sidebarModel(boxes, ctx = {}) {
  const list = (boxes || []).filter(Boolean);
  const zl = ctx.zoneLive || {};
  const rows = roomItems(list, ctx);
  const boxOf = (host) => list.find((b) => b.host === host);
  const sel = ctx.currentBox ? (boxOf(ctx.currentBox.host) || ctx.currentBox) : null;
  const strSel = sel && sel.kind !== 'stock' ? sel : null;
  const playingHosts = new Set(rows.filter((r) => r.playing && !r.offline).flatMap((r) => r.hosts));
  const groupOf = (m) => {
    const members = groupMembersOf(m, zl, list);
    const memberHosts = new Set(members.map((x) => x.ip).filter(Boolean));
    return { master: m, memberHosts, hosts: new Set([m.host, ...memberHosts]) };
  };
  const plays = (g) => !!g && [...g.hosts].some((h) => playingHosts.has(h));
  const controlled = strSel ? groupOf(resolvePlayTarget(strSel, zl, list) || strSel) : null;
  let anchor = plays(controlled) ? controlled : null;
  if (!anchor) {
    for (const r of rows) {
      if (r.kind === 'stock' || !r.playing || r.offline) continue;
      const b = boxOf(r.host);
      const m = b ? (resolvePlayTarget(b, zl, list) || b) : null;
      if (m && m.kind !== 'stock') { anchor = groupOf(m); break; }
    }
  }
  if (!anchor) anchor = controlled;
  const master = anchor ? anchor.master : null;
  const memberHosts = anchor ? anchor.memberHosts : new Set();
  const groupHosts = anchor ? anchor.hosts : new Set();
  const isControlled = !!anchor && anchor === controlled;
  // The members the player shows (group volume, Levels) belong to the speaker
  // you control, which is not always the pinned group: the same list as the
  // player, so "+ n more" never counts a speaker the player leaves out.
  const memberCount = controlled ? groupMemberBoxes(controlled.master, zl, list).length : 0;
  const anchorCount = master ? groupMemberBoxes(master, zl, list).length : 0;
  // A stereo pair can join a group but cannot lead one (#792: a zone on a
  // pair master never starts the audio): while a pair leads the pinned
  // group, nothing can be added to it. A pair is offered to OTHER groups as
  // its one row, by its pair master (groupCandidates).
  const pairAlone = !!master && inAnyStereoPair(master, zl);
  const groupable = !!master && !pairAlone;
  const candidates = new Set(groupable ? groupCandidates(master, zl, list).map((b) => b.host) : []);
  const playing = ctx.boxPlaying || {};
  const pending = ctx.pending || new Set();
  // pendingOf is where a row's group edit takes the speaker: 'in', 'out', or
  // 'edit' while the edit has not said it (a Set, or a Map entry without a
  // direction); '' when no edit is running for it.
  const pendingOf = (hosts) => {
    for (const h of hosts || []) {
      if (!pending.has(h)) continue;
      const v = typeof pending.get === 'function' ? pending.get(h) : '';
      return v === 'in' || v === 'out' ? v : 'edit';
    }
    return '';
  };
  // A sidebar Play/Pause press that waits for the speaker: Map or object host
  // -> 'pause' | 'resume' | 'wake'.
  const transportPendingOf = (host) => {
    const tw = ctx.transportPending;
    if (!tw || !host) return '';
    const v = typeof tw.get === 'function' ? tw.get(host) : tw[host];
    return v === 'pause' || v === 'resume' || v === 'wake' ? v : '';
  };
  // The main speaker of every fixed group carries a star after its name, while
  // the group plays and while it is idle (#2357): a fixed group forms when its
  // main speaker plays, and with nothing playing yet the list did not say
  // which speaker that is. The same zone answers the list already reads
  // (groups.js fixedGroupRoles, also behind Speakers > All speakers). In the
  // frame of the pinned group its live leader wears it whatever the group is,
  // as on the phone page.
  const roles = fixedGroupRoles(zl, list, (b) => labelVia(ctx.label, b));
  const groupMainOf = (r, leads) => {
    const fixed = fixedMainOf(r);
    return fixed || (leads && anchorCount > 0 ? t('ui2.side.mainSpeaker') : '');
  };
  const fixedMainOf = (r) => {
    if (r.kind !== 'str' || r.inPair) return '';
    const role = roles.get(r.host);
    return role && role.role === 'main' ? groupMainWords(role.members) : '';
  };
  const notes = ctx.notes || null;
  const noteOf = (host) => {
    if (!notes || !host) return null;
    const n = typeof notes.get === 'function' ? notes.get(host) : notes[host];
    return n && n.text ? n : null;
  };
  // What a speaker plays ({ name, source, location }): the speaker you
  // control from its own status poll (fresher), every other one from the
  // every-speaker poll. The source and the stream come along because the
  // name alone does not say two speakers play the same music (sameMusic).
  const nowOf = (b) => {
    const none = { name: '', source: '', location: '' };
    if (!b) return none;
    if (ctx.currentBox && b.host === ctx.currentBox.host && ctx.nowName) {
      return { name: String(ctx.nowName), source: String(ctx.nowSource || ''), location: String(ctx.nowLocation || '') };
    }
    const items = ctx.boxNow || {};
    const it = has(items, b.deviceID) ? items[b.deviceID] : null;
    return it && typeof it === 'object' ? it : none;
  };
  // attentionOf: { label, why } of the speaker's chip, null without one.
  const attentionOf = (host) => {
    if (typeof ctx.attention !== 'function' || !host) return null;
    let a = '';
    try { a = ctx.attention(host); } catch (_) { a = ''; }
    if (!a) return null;
    if (typeof a === 'string') return { label: a, why: '' };
    // shell2/attention.js speakerAttention: { items, chip, why }, chip null
    // when the speaker has nothing to say. Only a chip makes a chip.
    if (typeof a === 'object') return a.chip ? { label: a.chip.label || t('ui2.state.needsAttention'), why: a.why || '' } : null;
    return { label: t('ui2.state.needsAttention'), why: '' };
  };

  const decorate = (r) => {
    const pinned = r.hosts.some((h) => groupHosts.has(h));
    const isMaster = !!master && r.hosts.includes(master.host);
    let action = '';
    let review = null;
    // A pair row is one unit: its host is the pair master (rooms.js), which
    // is the candidate. A half shown on its own row is not.
    const unit = r.kind === 'pair' || (r.kind === 'str' && !r.inPair);
    if (groupable && unit && candidates.has(r.host)) {
      if (pinned && !isMaster && memberHosts.has(r.host)) {
        action = 'remove';
      } else if (!pinned && !r.offline) {
        // "+" only on a speaker known to be free: in no zone of its own or of
        // another master, and with its play state read at least once. Before
        // the first every-speaker poll every row looks idle, and forming a zone with
        // a speaker that follows another master pulls it out of that group.
        const b = boxOf(r.host);
        const known = !!b && has(zl, b.deviceID) && has(playing, b.deviceID);
        if (known && masterOf(b.deviceID, zl) === '') {
          action = 'add';
          // A speaker that plays music of its own may join too, but joining
          // ends that music: its "+" first opens a review in the row that
          // says what stops and what plays instead (joinReview). So does a
          // paused one, whose paused session joining ends just as silently
          // (sessionplay.js pausedNow, the same read as its Play button).
          // Idle and standby speakers join at once, as before.
          review = joinReview({
            name: r.name,
            playing: r.playing,
            paused: !r.playing && pausedNow(b, {
              currentBox: ctx.currentBox,
              nowPlayState: ctx.nowPlayState,
              nowSource: ctx.nowSource,
              boxPaused: ctx.boxPaused,
            }),
            stops: nowOf(b),
            plays: nowOf(master),
            master: master ? labelVia(ctx.label, master) : '',
          });
        }
      }
    }
    const edit = pendingOf(r.hosts);
    const row = {
      ...r,
      pinned,
      isMaster,
      action,
      pending: !!edit,
      master: action && master ? master.host : '',
    };
    const groupMain = groupMainOf(r, isMaster);
    if (groupMain) row.groupMain = groupMain;
    // Where the running edit takes the speaker. Before the speakers answered,
    // the row's own "+" or "-" says it; once they did, the row has already
    // moved (the optimistic zone puts a joining speaker into the group, where
    // it shows "-"), so the edit's own direction counts (mount.js awaiting).
    if (edit) {
      const want = edit === 'edit' ? ({ add: 'in', remove: 'out' }[action] || '') : edit;
      if (want) row.pendingWant = want;
    }
    // Play/Pause of the session this row plays (sessionplay.js): on a single
    // speaker, a group's master and a stereo pair, never on a follower.
    const tp = rowTransport(r, {
      boxes: list,
      zoneLive: zl,
      currentBox: ctx.currentBox,
      nowPlayState: ctx.nowPlayState,
      nowSource: ctx.nowSource,
      boxPaused: ctx.boxPaused,
      boxPlayAction: ctx.boxPlayAction,
    });
    if (tp.kind) {
      row.transport = tp.kind;
      row.transportGroup = tp.group;
      // Play on a speaker in standby switches it on first (#2433).
      if (tp.wake) row.transportWake = true;
      const want = transportPendingOf(r.host);
      if (want) row.transportPending = want;
    }
    if (review) {
      row.review = review.text;
      if (review.paused) row.reviewPaused = true;
      row.reviewOpen = !!ctx.review && ctx.review === r.host;
    }
    const note = r.hosts.map(noteOf).find(Boolean) || null;
    if (note) {
      row.note = {
        tone: note.tone || 'busy',
        text: note.text,
        action: note.action || '',
        master: note.master || '',
        port: note.port != null ? String(note.port) : '',
        host: note.host || r.host,
      };
    }
    // Either half of a stereo pair may need something, or both.
    const attention = r.hosts.map(attentionOf).filter(Boolean);
    if (attention.length) {
      row.attention = attention[0].label;
      const why = attention.map((a) => a.why).filter(Boolean).join('\n');
      if (why) row.attentionWhy = why;
    }
    // "Update" is a button that updates this speaker (discussion #1587).
    // While any update runs, or one pressed here is still starting (its
    // checks and questions come first), it takes no press.
    if (rowUpdates(row) && ctx.updateBusy) row.updateBusy = true;
    // The Wi-Fi symbol (wifisignal.js): the speaker's own signal reading, a
    // stereo pair's weaker half. An offline row shows none.
    if (!r.offline) {
      const wifi = wifiOfMany((r.hosts || []).map(boxOf).filter(Boolean));
      if (wifi) row.wifi = wifi;
    }
    if (r.kind === 'pair') {
      // The name already says it is a pair, so the pill does not repeat it.
      row.name = t('ui2.side.pairName', { name: r.name });
      // On screen the two drawn halves left of the name say it as well, so
      // the visible name drops "(stereo)" (discussion #2280); the row's
      // accessible name and every label that names it keep the suffix.
      if (pairIconShown(r)) row.shownName = r.name;
      if (row.pill === 'stereoPair') row.pill = '';
    }
    return row;
  };

  const all = rows.map(decorate);
  const pinnedRows = all.filter((r) => r.pinned);
  const masterRow = pinnedRows.find((r) => r.isMaster);
  const pinned = masterRow ? [masterRow, ...pinnedRows.filter((r) => r !== masterRow)] : pinnedRows;
  // "Playing together" only while the group plays: a group is pinned whether
  // or not it plays, and a stopped one is just a group. Music that plays on a
  // speaker you do not control is headed by what it does, not "You control".
  const grouped = anchorCount > 0;
  const nowPlays = pinned.some((r) => r.playing);
  let headingKey = 'ui2.side.controlling';
  if (grouped) headingKey = nowPlays ? 'ui2.side.together' : 'ui2.side.group';
  else if (!isControlled && nowPlays) headingKey = 'ui2.pill.playing';
  // "Playing together" over the group already says that every member plays,
  // so the rows inside it do not repeat it on screen (discussion #2296). The
  // row's accessible name still says it (rowState reads the pill).
  if (headingKey === 'ui2.side.together') for (const r of pinned) r.playsInGroup = true;
  // The list without a row says why: still searching, none found, or the
  // search failed (discovery, never a guess from an empty array). With rows
  // that are all unreachable, a summary above them (never instead of them).
  const disc = ctx.discovery !== undefined
    ? discoveryPhase(ctx.discovery)
    : { phase: ctx.searching ? 'searching' : 'none', busy: !!ctx.searching, error: '' };
  const emptyPhase = all.length ? '' : disc.phase;
  // A CineMate in the pinned group, or just asked to join it (consolehint.js).
  const consoleHint = !!master && consoleHintDue([master, ...groupMemberBoxes(master, zl, list)]);
  const allOffline = all.length > 0 && all.every((r) => r.offline);
  const groupSize = grouped ? pinned.reduce((n, r) => n + ((r.hosts || []).length || 1), 0) : 0;
  const masterZone = (master && master.deviceID && zl[master.deviceID]) || null;
  // The group's lock (grouplock.js), null where the plain mark stands.
  const lock = lockModel({
    grouped, groupSize, master, entry: masterZone, busy: ctx.lockBusy,
    update: !!master && !isUpdateRunning(master.host) && typeof ctx.needsUpdate === 'function' && !!ctx.needsUpdate(master),
  });
  if (lock && lock.needsUpdate) lock.main = labelVia(ctx.label, master);
  return {
    pinned,
    // In the list's own order, never re-sorted: rows do not jump under the
    // pointer when a speaker starts or stops playing.
    others: all.filter((r) => !r.pinned),
    headingKey,
    // The pinned group as a group: how many speakers it holds (a stereo pair
    // is one row and two speakers) and whether it is a fixed group, which
    // the list frames in another colour and names.
    grouped,
    groupSize,
    groupFixed: grouped && isFixedGroup(masterZone),
    lock,
    lockNote: lockNoteModel(ctx.lockNote, { master, lock }),
    groupable,
    pairAlone,
    consoleHint,
    searching: emptyPhase === 'searching',
    emptyPhase,
    emptyError: emptyPhase === 'failed' ? (disc.error || '') : '',
    allOffline,
    connectOpen: !!ctx.connectOpen,
    master,
    memberCount,
  };
}

// sidebarSignature is what the sidebar would draw from a model, as one string:
// mount.js repaints only when it changes, so it carries every field
// sidebarHTML reads. It used to be written out in mount.js and missed the
// group's own fields: a group that became a fixed one (its main speaker's zone
// now reporting `permanent`) with the same rows drew the same signature, and
// the frame never got its "Fixed group" line (Jens, 2026-12-06). extra holds
// what the caller draws beside the list (the player's Levels, a busy search).
//
// And nothing the list does not show: a closed join review is not drawn, but
// its words name what the speakers play, so every new song on the radio
// changed the signature and redrew the whole list. Each redraw took away the
// tooltip the pointer rested on, and the Wi-Fi symbol's showed only now and
// then (Jens, 2026-12-06). A closed review counts only as being there (the
// "+" says it opens one).
export function sidebarSignature(model, extra = {}) {
  const m = model || {};
  return JSON.stringify({
    pinned: (m.pinned || []).map(shownRow),
    others: (m.others || []).map(shownRow),
    head: m.headingKey || '',
    grouped: !!m.grouped,
    size: m.groupSize || 0,
    fixed: !!m.groupFixed,
    lock: m.lock || null,
    lockNote: m.lockNote || null,
    alone: !!m.pairAlone,
    consoleHint: !!m.consoleHint,
    searching: !!m.searching,
    empty: m.emptyPhase || '',
    emptyError: m.emptyError || '',
    allOffline: !!m.allOffline,
    connectOpen: !!m.connectOpen,
    search: m.search || null,
    ...extra,
  });
}

// shownRow is a row as far as rowHTML draws it: a review's words only while
// the review is open.
function shownRow(row) {
  if (!row || !row.review || row.reviewOpen) return row;
  return { ...row, review: true };
}

// pairIconShown reports whether a row draws the stereo pair's two halves left
// of its name (speakericon.js draws one shape per model, two for a pair).
export function pairIconShown(row) {
  return !!row && Array.isArray(row.models) && row.models.length > 1;
}

// rowNameShown is the name a row shows on screen: a pair whose two halves are
// drawn beside it without "(stereo)", every other row its full name.
export function rowNameShown(row) {
  if (!row) return '';
  return row.shownName || row.name || '';
}

// nameTextHTML is a name's text. A short last word ("Hall 2") is marked, so that
// it stays readable when the words before it are cut (shell2.css .is-short).
function nameTextHTML(name) {
  const m = /^(.*\S)(\s+\S{1,3})$/u.exec(name);
  return m ? `<span class="name-head">${escapeHtml(m[1])}</span><span class="name-tail">${escapeHtml(m[2])}</span>` : escapeHtml(name);
}

// rowNameTitle is the tooltip of a row's name: the full name, which the list
// cuts after two lines (a stereo pair's with "(stereo)"). The name's own title
// covers the pick button's tooltip ("Offline, last seen ...") wherever the
// pointer rests on the name, so that one follows on a line of its own.
export function rowNameTitle(row) {
  if (!row || !row.name) return '';
  return row.title ? `${row.name}\n${row.title}` : row.name;
}

// groupMainWords names what the crown on a fixed group's main speaker means,
// with the members it plays to: its tooltip and part of the row's accessible
// name (the same words as Speakers > All speakers). Without names (guests on top,
// and the speaker did not say who is saved) only that it leads.
export function groupMainWords(members) {
  const names = (members || []).filter(Boolean).join(', ');
  return names ? t('ui2.speakers.list.groupMain', { names }) : t('ui2.side.mainSpeaker');
}

// rowState is everything a row shows as words: the pill, every chip, and the
// crown of a main speaker.
function rowState(row) {
  return [pillLabel(row.pill), ...(row.chips || []).map((c) => (CHIP_LABEL_KEYS[c] ? t(CHIP_LABEL_KEYS[c]) : '')), row.attention || '', row.groupMain || '']
    .filter(Boolean).join(', ');
}

// speakerRowLabel is the accessible name of a row's pick button: the name and
// the state it shows, so status is never told by colour alone. A Bose
// original also says that choosing it opens the setup.
export function speakerRowLabel(row) {
  if (!row) return '';
  const state = rowState(row);
  if (row.kind === 'stock') return t('ui2.side.rowLabelSetUp', { name: row.name, state });
  return state ? t('ui2.side.rowLabel', { name: row.name, state }) : row.name;
}

// actionLabel names the "+" or "-" with the speaker it acts on. While the edit
// waits or runs it says what is happening, which is not always what the button
// would do next: a joining speaker already shows "-" in the group while the
// speakers confirm. aria-busy alone is not announced on a button.
export function actionLabel(row) {
  if (!row || !row.action) return '';
  if (row.pending) {
    const want = row.pendingWant || (row.action === 'add' ? 'in' : 'out');
    return t(want === 'in' ? 'ui2.side.adding' : 'ui2.side.removing', { name: row.name });
  }
  return t(row.action === 'add' ? 'ui2.side.add' : 'ui2.side.remove', { name: row.name });
}

// busyHTML is what a row says while its group edit runs, on its state line
// under the name, in place of the state: "Joining the group..." or "Leaving
// the group...", until the speakers report it (or a note says what went wrong,
// which then stands under the row instead). Forming a zone takes the speakers
// several seconds, and a "+" that only changed its outline looked ignored, so
// it was pressed again (Jens, 2026-12-06).
function busyHTML(row) {
  if (!row.pending || !row.pendingWant || row.note) return '';
  const words = t(row.pendingWant === 'in' ? 'ui2.side.joining' : 'ui2.side.leaving');
  return `<span class="ui2-spk-busy" data-kind="busy">${escapeHtml(words)}</span>`;
}

// tabbableHost picks the one pick button of the list that takes Tab: the one
// that had focus, else the controlled speaker, else the first row.
function tabbableHost(rows, focusHost) {
  if (focusHost && rows.some((r) => r.host === focusHost)) return focusHost;
  const cur = rows.find((r) => r.isCurrent);
  return cur ? cur.host : (rows[0] ? rows[0].host : '');
}

// playingMarkHTML is how a sidebar row says it plays: the classic layout's
// small green speaker with sound waves right after the name, not the word
// "Playing" under it (discussion #2296: the word in the sidebar beside "Now
// playing" in the main pane was busy). The mark carries the words as its
// name and tooltip; the row's own accessible name says them too.
function playingMarkHTML() {
  const words = pillLabel('playing');
  return `<span class="ui2-spk-playing" data-kind="playing" role="img" aria-label="${escapeAttr(words)}" title="${escapeAttr(words)}">`
    + `${playingMarkSVG(14)}</span>`;
}

// groupMainMarkHTML is the crown after the name of a fixed group's main
// speaker, and of the speaker that leads the group in the frame: the same crown the Multi-Room page puts on a group's main speaker.
// The words are its name and its tooltip, which a tap shows too (data-tap-tip,
// focustip.js); the pick button's accessible name says them as well (rowState).
// The tap still chooses the speaker: the crown is no button of its own.
function groupMainMarkHTML(row) {
  if (!row.groupMain) return '';
  return `<span class="ui2-spk-main" data-kind="groupMain" role="img" aria-label="${escapeAttr(row.groupMain)}" title="${escapeAttr(row.groupMain)}" data-tap-tip>${CROWN_ICON}</span>`;
}

// wifiId is the id of a row's Wi-Fi words, from its host like joinId.
function wifiId(host) {
  return `ui2SpkWifi-${String(host || '').replace(/[^A-Za-z0-9_-]/g, '-')}`;
}

// wifiMarkHTML is the row's Wi-Fi symbol at the right end of the name's first
// line, and its words for screen readers. The symbol is hidden from them and
// carries the words as its tooltip; the words reach the pick button as its
// description (aria-describedby), not its name: eleven rows that each start
// with "Wi-Fi signal: strong" would bury the names and states the list is
// read for, while a description is read after a pause, once the row has
// focus.
function wifiMarkHTML(row) {
  if (!row.wifi) return { mark: '', words: '', id: '' };
  const words = wifiWords(row.wifi);
  if (!words) return { mark: '', words: '', id: '' };
  const id = wifiId(row.host);
  return {
    mark: wifiSymbolHTML(row.wifi, { cls: 'ui2-spk-wifi', labelled: false }),
    words: `<span class="u-sr-only" id="${escapeAttr(id)}">${escapeHtml(words)}</span>`,
    id,
  };
}

// rowUpdates reports whether a row's "Update" chip is a button that updates
// the speaker (discussion #1587: the blue chip looked exactly like "Update
// all 3 now" on the update card, and pressing it only chose the speaker). A
// speaker that is not reachable cannot be updated, so its chip stays words.
export function rowUpdates(row) {
  return !!row && row.kind !== 'stock' && !row.offline && !!row.updateHost
    && (row.chips || []).includes('update');
}

// updateLabel is the accessible name of a row's "Update" button: the chip's
// own word, then the speaker it updates.
export function updateLabel(row) {
  return row ? t('ui2.side.updateLabel', { name: row.name }) : '';
}

// updateButtonHTML is the button behind a row's "Update" chip. The chip
// stays where it was, on the state line inside the pick button, and keeps
// its look; a button cannot sit inside another button, so this one is the
// pick's sibling, laid exactly over the chip (mount.js alignRowChips
// measures it after every paint and resize), and draws nothing of its own
// but the hover and the focus ring (shell2.css). A press on it updates the
// speaker; a press anywhere else on the row still chooses it. Its tooltip is
// the chip's: which version runs and which one the app brings.
function updateButtonHTML(row, tab) {
  if (!rowUpdates(row)) return '';
  const tip = row.updateBusy
    ? t('ui2.speakers.list.updateRunning')
    : updateTitle({ name: row.name, ...(row.update || {}) });
  return `<button type="button" class="ui2-spk-upd" data-host="${escapeAttr(row.host)}" data-port="${escapeAttr(row.port)}"`
    + ` data-update-host="${escapeAttr(row.updateHost)}" data-update-port="${escapeAttr(row.updatePort)}" tabindex="${tab}"`
    + ` aria-label="${escapeAttr(updateLabel(row))}"`
    + (tip ? ` title="${escapeAttr(tip)}"` : '')
    + (row.updateBusy ? ' aria-disabled="true"' : '')
    + '></button>';
}

// attentionButtonHTML is the button behind a row's "Needs attention" chip,
// laid over it like the "Update" one (discussion #1587: the chip said neither
// what was wrong nor where to read it). Its tooltip is the reason, for the
// mouse, the keyboard (focustip.js) and, as its description, a screen reader.
// A press opens the speaker's card in Speakers, where the same words stand
// with their buttons, so a finger gets there too.
function attentionButtonHTML(row, tab) {
  if (!row.attention || !row.attentionWhy) return '';
  return `<button type="button" class="ui2-spk-why" data-host="${escapeAttr(row.host)}" tabindex="${tab}"`
    + ` aria-label="${escapeAttr(t('ui2.side.rowLabel', { name: row.name, state: row.attention }))}"`
    + ` title="${escapeAttr(row.attentionWhy)}"></button>`;
}

// rowPlays is the one read of "this row plays" the sidebar draws from: the
// green speaker mark, the green tint of the speaker you control and the
// tint of a group you control all follow it.
function rowPlays(row) {
  return row.pill === 'playing';
}

function rowHTML(row, tabHost) {
  const tab = row.host === tabHost ? '0' : '-1';
  const plays = rowPlays(row);
  // is-playing: the speaker you control and that plays wears the green of
  // "Playing", alone just as inside a group (discussion #2296, shell2.css).
  const cls = ['ui2-spk-row',
    row.isCurrent ? 'is-current' : '',
    plays ? 'is-playing' : '',
    row.offline ? 'is-offline' : '',
    row.kind === 'stock' ? 'is-stock' : '',
    row.kind === 'pair' ? 'is-pair' : '',
    row.pinned ? 'is-member' : '',
    row.note ? 'has-note' : '',
    row.reviewOpen ? 'has-join' : ''];
  const busy = busyHTML(row);
  const pill = busy || (plays ? '' : statusPillHTML(row.pill, { title: pillTitle(row.pill) }));
  const chips = (row.chips || []).map((c) => chipHTML(c, { name: row.name, ...(row.update || {}) })).join('')
    + (row.attention ? `<span class="u-chip ui2-spk-attn" data-chip="attention">${escapeHtml(row.attention)}</span>` : '');
  // has-state: a line under the name (shell2.css puts Play/Pause's glyph on
  // the name's line, not the middle of both). has-tp: the row has its own
  // Play/Pause, laid over the drawing; tp-pending: it waits and stays in sight.
  if (pill || chips) cls.push('has-state');
  if (row.transport) cls.push('has-tp', row.transportPending ? 'tp-pending' : '');
  const upd = updateButtonHTML(row, tab);
  if (upd) cls.push('has-upd');
  const why = attentionButtonHTML(row, tab);
  const liCls = cls.filter(Boolean).join(' ');
  const wifi = wifiMarkHTML(row);
  const pick = `<button type="button" class="ui2-spk-pick" data-host="${escapeAttr(row.host)}" data-port="${escapeAttr(row.port)}" tabindex="${tab}"`
    + (row.isCurrent ? ' aria-current="true"' : '')
    + ` aria-label="${escapeAttr(speakerRowLabel(row))}"`
    + (wifi.id ? ` aria-describedby="${escapeAttr(wifi.id)}"` : '')
    + (row.title ? ` title="${escapeAttr(row.title)}"` : '')
    + '>'
    // The name wraps onto a second line before it is cut (discussion #2280);
    // data-name keeps the full name for what names the row in words.
    + `<span class="ui2-spk-name" data-name="${escapeAttr(row.name)}">${speakerIconHTML(row.models || [row.model])}`
    + `<span class="ui2-spk-text name-fit name-fit--2" title="${escapeAttr(rowNameTitle(row))}">${nameTextHTML(rowNameShown(row))}</span>`
    + groupMainMarkHTML(row)
    + (plays && !row.playsInGroup ? playingMarkHTML() : '')
    + '</span>'
    // A sibling of the name, not part of it: it gives way to the name
    // (shell2.css .ui2-spk-wifi).
    + wifi.mark
    + wifi.words
    + (pill || chips ? `<span class="ui2-room-badges">${pill}${chips}</span>` : '')
    + '</button>';
  // The row's own Play/Pause: its own host and port, never the pick (it
  // does not change the speaker you control). The glyph is drawn in CSS
  // (shell2.css), the words are its name and tooltip. It is a sibling of the
  // pick, laid over the speaker's drawing while it shows, so it takes no
  // width from the name (Jens, 2026-12-06: beside "+" it left "Badezimmer"
  // 70 px and the name broke). A stereo pair's two drawings are wider than
  // one: the button covers both (--ui2-spk-draw, the slot's width).
  let tp = '';
  if (row.transport) {
    const name = rowTransportLabel(row);
    const draw = speakerIconsWidth(row.models || [row.model]);
    tp = `<button type="button" class="u-btn u-btn--icon ui2-spk-tp${row.transportPending ? ' pending' : ''}" data-tp="${row.transport}"`
      + (row.transportWake ? ' data-wake="1"' : '')
      + ` data-host="${escapeAttr(row.host)}" data-port="${escapeAttr(row.port)}" tabindex="${tab}"`
      + ` aria-label="${escapeAttr(name)}" title="${escapeAttr(name)}"${row.transportPending ? ' aria-busy="true"' : ''}`
      + (draw > SPEAKER_ICONS_MIN_PX ? ` style="--ui2-spk-draw: ${draw}px"` : '')
      + '><span class="ui2-spk-tp-glyph" aria-hidden="true">' + sized(row.transport === 'play' ? PLAY_ICON : PAUSE_ICON, 18) + '</span></button>';
  }
  let act = '';
  const reviews = row.action === 'add' && !!row.review && !row.pending;
  if (row.action) {
    const name = actionLabel(row);
    // A "+" that opens the join review says whether the review is open, and
    // points at it while it is.
    const expand = reviews
      ? ` data-review="1" aria-expanded="${row.reviewOpen ? 'true' : 'false'}"`
        + (row.reviewOpen ? ` aria-controls="${escapeAttr(joinId(row.host))}"` : '')
      : '';
    // While the edit runs the glyph is a spinner (a still ring with reduced
    // motion, shell2.css), and the button takes no click: aria-disabled, not
    // disabled, so the keyboard stays on it (mount.js ignores the press).
    const glyph = row.pending
      ? '<span class="ui2-spk-spin" aria-hidden="true"></span>'
      : `<span aria-hidden="true">${row.action === 'add' ? '+' : '&minus;'}</span>`;
    act = `<button type="button" class="u-btn u-btn--icon ui2-spk-act${row.pending ? ' pending' : ''}" data-group-toggle data-act="${row.action}"`
      + ` data-host="${escapeAttr(row.host)}" data-port="${escapeAttr(row.port)}" data-master="${escapeAttr(row.master || '')}" tabindex="${tab}"`
      + ` aria-label="${escapeAttr(name)}" title="${escapeAttr(name)}"${row.pending ? ' aria-busy="true" aria-disabled="true"' : ''}${expand}>`
      + `${glyph}</button>`;
  }
  return `<li class="${liCls}">${pick}${tp}${upd}${why}${act}${reviews && row.reviewOpen ? joinHTML(row) : ''}${noteHTML(row)}</li>`;
}

// joinId is the id of a row's join review, from its host (an address or a
// name with dots and colons, which an id reference must not carry).
function joinId(host) {
  return `ui2SpkJoin-${String(host || '').replace(/[^A-Za-z0-9_-]/g, '-')}`;
}

// joinHTML is the join review in the row itself, under the speaker's name:
// what it stops and what it plays instead, then Add and Cancel. Inline where
// the "+" was pressed, never a dialog or a toast across the window (UI 2.0
// rule 3). Add carries the same host, port and master as the "+", so it makes
// exactly the edit the "+" would have made.
function joinHTML(row) {
  const id = joinId(row.host);
  const add = t('ui2.side.joinAddLabel', { name: row.name });
  // Cancel leaves the speaker as it was: playing, or paused.
  const cancel = t(row.reviewPaused ? 'ui2.side.joinPausedCancelLabel' : 'ui2.side.joinCancelLabel', { name: row.name });
  return `<div class="ui2-spk-join" id="${escapeAttr(id)}" role="group" aria-labelledby="${escapeAttr(id)}-text">`
    + `<p class="ui2-spk-join-text" id="${escapeAttr(id)}-text">${escapeHtml(row.review)}</p>`
    + '<div class="ui2-spk-join-acts">'
    + `<button type="button" class="u-btn u-btn--primary ui2-spk-join-btn" data-join="add" data-host="${escapeAttr(row.host)}"`
    + ` data-port="${escapeAttr(row.port)}" data-master="${escapeAttr(row.master || '')}" aria-label="${escapeAttr(add)}">${escapeHtml(t('ui2.side.joinAdd'))}</button>`
    + `<button type="button" class="u-btn u-btn--secondary ui2-spk-join-btn" data-join="cancel" data-host="${escapeAttr(row.host)}"`
    + ` aria-label="${escapeAttr(cancel)}">${escapeHtml(t('common.cancel'))}</button>`
    + '</div></div>';
}

// noteHTML is what happened to a row, under its name: an offline pick that
// searches again, a group edit that failed. A failure is an alert in the row
// itself; the rest is said once through the sidebar's live region (mount.js).
// Its button repeats or explains: Try again (the same toggle, the same
// master) or What to try (the speaker's card in the Speakers list).
function noteHTML(row) {
  const n = row.note;
  if (!n) return '';
  const role = n.tone === 'error' ? ' role="alert"' : '';
  let btn = '';
  if (n.action === 'retry') {
    const label = t('ui2.state.tryAgainLabel', { name: row.name });
    btn = '<button type="button" class="u-btn u-btn--secondary ui2-spk-note-act" data-note-act="retry"'
      + ` data-host="${escapeAttr(n.host)}" data-port="${escapeAttr(n.port || row.port)}" data-master="${escapeAttr(n.master)}"`
      + ` aria-label="${escapeAttr(label)}">${escapeHtml(t('ui2.state.tryAgain'))}</button>`;
  } else if (n.action === 'whatToTry') {
    const label = t('ui2.state.whatToTryLabel', { name: row.name });
    btn = '<button type="button" class="u-btn u-btn--secondary ui2-spk-note-act" data-note-act="whatToTry"'
      + ` data-host="${escapeAttr(n.host)}" aria-label="${escapeAttr(label)}">${escapeHtml(t('ui2.state.whatToTry'))}</button>`;
  }
  return `<p class="ui2-spk-note ui2-spk-rownote" data-tone="${escapeAttr(n.tone)}"${role}>${escapeHtml(n.text)}</p>${btn}`;
}

// sidebarHTML renders both lists: the pinned group with its heading, and the
// other speakers, which scroll on their own. One pick button takes Tab (plus
// the Play/Pause and the action next to it); Up and Down move between rows
// (rovingIndex), Right and Left along one row.
export function sidebarHTML(model, opts = {}) {
  const m = model || { pinned: [], others: [] };
  const rows = [...(m.pinned || []), ...(m.others || [])];
  const tabHost = tabbableHost(rows, opts.focusHost);
  let pinned = '';
  if ((m.pinned || []).length) {
    // A group says how many speakers it holds, and a fixed group says that it
    // is one: the frame's colour only repeats those words. The words sit
    // inside the frame as a quiet last line, not as a pill over it (Jens,
    // 2026-11-29).
    const count = m.grouped && m.groupSize > 1 ? ` (${m.groupSize})` : '';
    // Where the main speaker can change it, or could after an update, the same
    // words in the same place can be pressed, for every group (grouplock.js).
    const mark = m.grouped && m.groupFixed && !m.lock
      ? `<li class="ui2-spk-fixed">${LOCK_ICON} ${escapeHtml(t('ui2.speakers.groups.pillFixed'))}</li>`
      : '';
    // A group you control is one thing (discussion #2296): while it plays the
    // whole card wears the green of "Playing", the same tint a single speaker
    // you control wears while it plays (rowHTML is-playing), and the speaker
    // whose keys you see keeps its accent bar and aria-current (shell2.css).
    // A paused or stopped group you control shows the plain selected row. A
    // group that plays while you control a speaker outside it is not tinted:
    // the tint means "yours, and it plays".
    const ownGroup = m.grouped && m.pinned.some((r) => r.isCurrent);
    const groupPlays = m.grouped && m.pinned.some(rowPlays);
    pinned = `<div class="ui2-spk-pinned${m.grouped ? ' is-group' : ''}${m.grouped && m.groupFixed ? ' is-fixed' : ''}${m.lock ? ' has-lock' : ''}${ownGroup ? ' has-current' : ''}${groupPlays ? ' is-playing' : ''}" role="group" aria-labelledby="ui2SpkNowHead">`
      + `<div class="ui2-spk-subhead" id="ui2SpkNowHead">${escapeHtml(t(m.headingKey || 'ui2.side.controlling') + count)}</div>`
      + `<ul class="ui2-spk-list">${m.pinned.map((r) => rowHTML(r, tabHost)).join('')}${mark}${lockHTML(m.lock, { main: m.lock && m.lock.main, open: !!m.lockNote })}</ul>`
      + lockNoteHTML(m.lockNote)
      + (m.pairAlone ? `<p class="ui2-spk-note">${escapeHtml(t('ui2.side.pairAlone'))}</p>` : '')
      + (m.consoleHint ? `<p class="ui2-spk-note">${escapeHtml(t('group.consoleHint'))}</p>` : '')
      + '</div>';
  }
  const others = (m.others || []).map((r) => rowHTML(r, tabHost)).join('');
  // A model without the phase (an older caller) keeps the one-line text.
  // A search that leaves no row says so (spksearch.js); it never reads as
  // "no speakers found", which is about the network, not the search.
  const search = m.search && m.search.query ? m.search : null;
  let empty = '';
  if (search && search.noMatch) {
    empty = noMatchHTML(search.query);
  } else if (!rows.length && !search) {
    empty = m.emptyPhase
      ? noSpeakersState(m.emptyPhase, { id: 'ui2SpkState', brief: true, error: m.emptyError, connectOpen: m.connectOpen, level: 3 })
      : `<p class="ui2-spk-empty">${escapeHtml(t(m.searching ? 'speaker.searching' : 'ui2.side.empty'))}</p>`;
  }
  // Every speaker unreachable: said once above the rows, which stay.
  const summary = rows.length && m.allOffline
    ? `<div class="ui2-spk-summary">${noSpeakersState('allOffline', { id: 'ui2SpkOffline', level: 3 })}</div>`
    : '';
  // Under the pinned card, the other speakers get a heading of their own on a
  // divider, so what you control and what you could add read as two areas
  // (Jens, 2026-12-06: "nicht gut sichtbar"). Without a pinned card the list
  // is every speaker, and a heading "Other speakers" would have nothing to be
  // other than: the list keeps its name for screen readers only.
  const othersHead = pinned && others
    ? `<div class="ui2-spk-subhead ui2-spk-othershead" id="ui2SpkOthersHead">${escapeHtml(t('ui2.side.others'))}</div>`
    : '';
  const othersName = othersHead
    ? 'aria-labelledby="ui2SpkOthersHead"'
    : `aria-label="${escapeAttr(t('ui2.side.others'))}"`;
  const scroll = '<div class="ui2-spk-scroll">'
    + summary
    + (others ? `<ul class="ui2-spk-list" ${othersName}>${others}</ul>` : '')
    + empty
    + '</div>';
  return pinned + othersHead + scroll;
}

// rovingIndex is where an arrow key moves in a list of n rows from index at:
// Down and Up one step (stopping at the ends), Home and End to the ends. -1
// for any other key, which the list leaves alone.
export function rovingIndex(key, at, n) {
  if (!(n > 0)) return -1;
  const i = at < 0 ? -1 : Math.min(at, n - 1);
  if (key === 'ArrowDown') return i < 0 ? 0 : Math.min(n - 1, i + 1);
  if (key === 'ArrowUp') return i < 0 ? n - 1 : Math.max(0, i - 1);
  if (key === 'Home') return 0;
  if (key === 'End') return n - 1;
  return -1;
}
