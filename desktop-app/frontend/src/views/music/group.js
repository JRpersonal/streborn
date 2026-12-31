// views/music/group.js: the group control panel of the Music view (member chips,
// group volume, the effective play target of a grouped speaker).

import { BoxSettings, DissolveZone, FormZone, SetBoxVolume, Stop, WakeBox, setBoxMute, setZoneMute } from '../../api.js';
import {
  applyOptimisticZone,
  groupCandidates,
  groupMemberBoxes,
  groupMembersOf,
  inAnyStereoPair,
  notifyZoneLive,
  pairUnitBox,
  pairUnitName,
  resolvePlayTarget,
} from '../../groups.js';
import { t } from '../../i18n/index.js';
import { setSpeakerVolume, watchSpeakerVolume } from '../../speakervolume.js';
import { state } from '../../state.js';
import { WHEEL_END, WHEEL_START, steppedValue } from '../../sliderwheel.js';
import { $, escapeAttr, escapeHtml, getBoxLabel, showError, showToast } from '../../utils.js';
// The UI 2.0 sidebar shows the same pending marks and the player the same
// group volume; both are no-ops while the preview shell is not mounted.
import { renderShellSpeakers, syncShellGroupPanel } from '../../shell2/mount.js';
import { isSwitchedOffError } from '../../switchedoff.js';
import { deps } from './deps.js';
// The stored display name of a stereo pair, for its one group chip.
import { pairDisplayName } from '../../stereoNames.js';
import { clearConsoleHint, consoleHintDue, isConsoleBox, noteConsoleForm } from '../../consolehint.js';
import { groupVolumeRowHTML, GROUP_VOLUME_VALUE_ID, volStepHTML } from '../../groupvolrow.js';
import {
  GROUP_MUTE_ID,
  groupAllMuted,
  groupMuteAfterPress,
  groupMuteView,
  memberMuteView,
  muteButtonHTML,
  zoneMuteAnswered,
} from '../../groupmute.js';
import { muteAfterPress } from '../../mutebutton.js';
import { setHTMLIfChanged } from '../../domwrite.js';
import { paintMainMute, setMainMuteDelegate } from './mainmute.js';
import { createStepper, markStepsBusy, stepNeedsFreshRead } from './volumestep.js';

// ---- Group control (below the presets, next to Transfer) ----
// Chips to add/remove the other speakers to a multiroom group led by the
// selected speaker, plus one volume slider for the whole group. Bose forms the
// zone natively; the group's name comes from the master (see the Multi-Room tab).

// currentGroupSlaves returns the speakers in the group of the selected box,
// master excluded: groups.js's groupMemberBoxes, the same list the UI 2.0
// sidebar pins, so the group volume and the Levels sliders cover exactly the
// speakers the sidebar shows in the group.
function currentGroupSlaves() {
  const box = groupControlBox();
  if (!box || !box.deviceID) return [];
  return groupMemberBoxes(box, state.zoneLive, state.boxes);
}

// effectivePlayTarget returns the box a play command must actually go to: a
// zone FOLLOWER rejects direct UPnP control (the firmware answers 501 "Can't
// control member of group", #70), so when the selected box follows a master,
// the play belongs on that master and it distributes the audio to the group.
// Falls back to the selected box (standalone, master, or master not found).
// The decision itself is groups.js's resolvePlayTarget; this wraps it around
// the app state and logs the retarget.
export function effectivePlayTarget() {
  const box = state.currentBox;
  const target = resolvePlayTarget(box, state.zoneLive, state.boxes);
  if (target !== box && target) {
    try { console.info(`play retargeted to group lead ${target.host} (selected box is a zone follower)`); } catch {}
  }
  return target;
}

// groupControlBox returns the box the group controls operate on. A zone FOLLOWER
// has no followers of its own and the firmware rejects zone edits aimed at it, so
// the group panel used to render empty for a selected member: membership could
// only be changed while the master was selected, and picking a member to adjust
// its volume dropped the group controls with no hint the box was still grouped
// (akuethe, 8-box zone, 2026-07-14). Resolve to the master so the chips + group
// volume work from any selected member. A standalone or master box returns itself.
function groupControlBox() {
  return resolvePlayTarget(state.currentBox, state.zoneLive, state.boxes) || state.currentBox;
}

// setGroupVolume moves the master AND every follower to pct, so the slider
// controls the whole group. Sent while the slider moves, like the speaker's
// own slider: it used to wait for a pause of 120 ms, so the group stood still
// during a drag and then jumped to wherever the hand happened to rest.
//
// groupVol holds the per-member levels the user set, plus the group slider
// position they were captured at.
//
// The group slider is RELATIVE, and that is the whole point of #401: speakers of
// different types need different levels to sound equally loud, and the old
// behaviour of writing one absolute value to every member destroyed that balance
// on the first group adjustment. Now the group slider shifts every member by the
// same offset, and the offset is always computed against the captured baseline
// rather than against the current levels. That matters at the ends: without it,
// members that hit 0 or 100 would silently lose their spacing and never get it
// back. Computing from the baseline means returning the slider to where it was
// restores exactly the levels the user dialled in.
//
// levelAt is when each speaker's level was last read or sent. unknown are the
// speakers whose last read failed: members still holds the old number for their
// row, but nothing is worked out from it. A speaker turned down on itself while
// it did not answer was sent the group's old level for it.
const groupVol = { base: {}, at: null, members: {}, muted: {}, levelAt: {}, missedAt: {}, unknown: new Set() };

// captureGroupBaseline snapshots the members' current levels as the reference
// the group slider offsets from.
function captureGroupBaseline(anchor) {
  groupVol.base = {};
  Object.keys(groupVol.members).forEach(h => { if (!groupVol.unknown.has(h)) groupVol.base[h] = groupVol.members[h]; });
  groupVol.at = anchor;
  groupAnchor = groupKeyOf(groupVolumeBoxes());
}

// groupAnchor names the speakers the group slider was last set against, '' for
// a slider that was just drawn anew.
let groupAnchor = '';
const groupKeyOf = (boxes) => boxes.map((b) => b.host).join(' ');

// groupDragSent are the speakers the drag that is going on has moved.
const groupDragSent = new Set();

// noteSpeakerLevel hears every level any slider sends. The music and settings
// sliders used to leave groupVol behind: a speaker turned down from 40 to 10
// there went to 39 on the group's next step down. A level the group slider or
// a speaker's own row sent is in groupVol.members already.
//
// A write that failed leaves the level unknown, so the speaker sits out until
// it is read again. Not within a drag that has moved it: the level the slider
// is released at still has to reach it.
function noteSpeakerLevel(host, level) {
  if (level === null) {
    delete groupVol.members[host];
    delete groupVol.levelAt[host];
    if (!groupDragSent.has(host)) delete groupVol.base[host];
    return;
  }
  groupVol.levelAt[host] = Date.now();
  if (!groupVol.unknown.delete(host) && groupVol.members[host] === level) return;
  groupVol.members[host] = level;
  if (groupVol.at === null) return;
  const slider = $('groupVolume');
  groupVol.base[host] = level - (slider ? parseInt(slider.value, 10) - groupVol.at : 0);
}
watchSpeakerVolume(noteSpeakerLevel);

// noteLevelMissed: this speaker's level was asked for and did not come. It
// stays where it is until it is read again, and joins from there.
function noteLevelMissed(host) {
  groupVol.unknown.add(host);
  groupVol.missedAt[host] = Date.now();
  if (!groupDragSent.has(host)) delete groupVol.base[host];
}

// levelIsFresh reports whether a step may start from what is known of a
// speaker. A level on its way to it is ahead of what a read would say.
function levelIsFresh(host, now = Date.now()) {
  return typeof groupVol.members[host] === 'number' && !groupVol.unknown.has(host)
    && (setSpeakerVolume.touchedSince(now - 1200, host) || !stepNeedsFreshRead(now, groupVol.levelAt[host] || 0));
}

// groupVolumeBoxes are the speakers the group slider moves, groupDragBoxes
// those of the drag that is going on (beginGroupDrag), or null.
let groupDragBoxes = null;
function groupVolumeBoxes() {
  const box = groupControlBox();
  return box ? [box, ...currentGroupSlaves()] : [];
}

// paintGroupVolumeValue writes the group slider's level beside its name. The
// slider itself is the source, so the number can never disagree with it.
function paintGroupVolumeValue() {
  const slider = $('groupVolume');
  const val = $(GROUP_VOLUME_VALUE_ID);
  if (slider && val) val.textContent = slider.value;
}

//
// A drag moves the speakers that were in the group when it began, to its end:
// one zone answer without the group used to leave the others on the level the
// slider was passing at that moment. A speaker whose level is not known yet
// stays where it is, because a guess can be louder than what was asked for.
function setGroupVolume(pct) {
  const all = groupDragBoxes || groupVolumeBoxes();
  if (groupVol.at === null) captureGroupBaseline(pct);
  const delta = pct - groupVol.at;
  askMissedAgain(all);
  all.forEach(b => {
    const base = groupVol.base[b.host];
    if (typeof base !== 'number') return;
    const v = Math.max(0, Math.min(100, Math.round(base + delta)));
    groupVol.members[b.host] = v;
    if (groupDragBoxes) groupDragSent.add(b.host);
    setSpeakerVolume(b.host, b.port, v);
    const el = document.getElementById('memberVol-' + cssId(b.host));
    if (el && document.activeElement !== el) {
      el.value = String(v);
      const lbl = document.getElementById('memberVolVal-' + cssId(b.host));
      if (lbl) lbl.textContent = String(v);
    }
  });
}

// setMemberVolume sets ONE speaker in the group and makes that the new balance:
// the baseline is re-captured so the next group move offsets from what the user
// just dialled in.
function setMemberVolume(host, port, pct) {
  groupVol.members[host] = pct;
  groupVol.unknown.delete(host);
  const slider = $('groupVolume');
  captureGroupBaseline(slider ? parseInt(slider.value, 10) : pct);
  setSpeakerVolume(host, port, pct);
}

// groupSliderMoved sends the group slider's level, whatever moved it.
function groupSliderMoved(vol) {
  noteGroupPanelWrite();
  paintGroupVolumeValue();
  // Moving a muted group means "I want to hear it", as on the speaker's
  // own slider: the group's mute goes, once per gesture.
  if (groupMutedNow()) setGroupMute(false);
  setGroupVolume(parseInt(vol.value, 10));
}

// memberSliderMoved is the same for a speaker's own row.
function memberSliderMoved(el) {
  const { host } = el.dataset;
  const port = parseInt(el.dataset.port, 10);
  noteGroupPanelWrite();
  const lbl = document.getElementById('memberVolVal-' + cssId(host));
  if (lbl) lbl.textContent = el.value;
  // A muted speaker's level moved: its own mute goes, once per gesture.
  if (groupVol.muted[host] === true) setMemberMute(host, port, false);
  setMemberVolume(host, port, parseInt(el.value, 10));
}

const sentTo = (boxes) => boxes.map((b) => setSpeakerVolume.asks(b.host)).join();

// A press on - or + beside the group slider reads the speakers whose level is
// too old first (volumestep.js). Those that did not answer in time stay where
// they are, and later presses do not wait for them again while the others are
// known.
const stepGroup = createStepper({
  target: () => {
    const boxes = groupVolumeBoxes();
    return boxes.length > 1 ? boxes : null;
  },
  same: (boxes) => groupKeyOf(boxes) === groupKeyOf(groupVolumeBoxes()),
  touched: sentTo,
  needsRead: (boxes, now) => groupAnchor !== groupKeyOf(boxes)
    || !boxes.some((b) => levelIsFresh(b.host, now))
    || boxes.some((b) => !groupVol.unknown.has(b.host) && !levelIsFresh(b.host, now)),
  read: (boxes) => Promise.all(boxes.filter((b) => !levelIsFresh(b.host)).map(readSpeakerLevel)),
  ready: (boxes) => {
    const vol = $('groupVolume');
    if (!vol || state.groupVolBusy) return false;
    boxes.forEach((b) => { if (!levelIsFresh(b.host)) noteLevelMissed(b.host); });
    const rep = loudestKnown(boxes);
    // No level of this group is known: a step from a guess can be louder than
    // what was asked for.
    if (rep === null) return false;
    // Also when the slider has the focus.
    vol.value = String(rep);
    paintGroupVolumeValue();
    captureGroupBaseline(rep);
    return true;
  },
  move: (_, by) => {
    const vol = $('groupVolume');
    if (!vol) return;
    const next = String(steppedValue(vol, by));
    if (next === vol.value) return;
    vol.value = next;
    groupSliderMoved(vol);
  },
  busy: (on) => markStepsBusy([$('groupVolDown'), $('groupVolUp')], on),
});

// One stepper per speaker, so presses on two rows never add up. It reads and
// waits for its own speaker only.
const memberSteppers = new Map();
function stepMember(host, by) {
  if (!memberSteppers.has(host)) {
    const row = () => groupVolumeBoxes().find((b) => b.host === host) || null;
    memberSteppers.set(host, createStepper({
      target: row,
      same: () => !!row(),
      touched: (b) => sentTo([b]),
      needsRead: (b, now) => !levelIsFresh(host, now),
      read: readSpeakerLevel,
      ready: () => {
        if (state.groupVolBusy) return false;
        if (levelIsFresh(host)) return true;
        noteLevelMissed(host);
        return false;
      },
      move: (_, n) => {
        const el = document.getElementById('memberVol-' + cssId(host));
        const level = groupVol.members[host];
        if (!el || typeof level !== 'number') return;
        // The row does not follow every other slider at once.
        el.value = String(level);
        const next = String(steppedValue(el, n));
        if (next === el.value) return;
        el.value = next;
        memberSliderMoved(el);
      },
      busy: (on) => markStepsBusy([...document.querySelectorAll('.group-member-vol .vol-step')].filter((el) => el.dataset.host === host), on),
    }));
  }
  memberSteppers.get(host)(by);
}

// ---- Group mute (#2113) ----
// The mute beside the group volume mutes every speaker of the group and
// brings every one back; the mute in a speaker's own row of the per-speaker
// list mutes that speaker alone. groupVol.muted holds each speaker's flag as
// its own settings last said (loadGroupMemberVolumes) or as a press left it,
// and the group's button shows "muted" only when every speaker is
// (groupmute.js). groupMuteUntil keeps a read that left before a press from
// painting the old state over it.
let groupMuteUntil = 0;
let groupMuteBusy = false;

// groupMuteBoxes are the speakers the group's mute acts on: the group's main
// speaker and its members, or none without a group.
function groupMuteBoxes() {
  const box = groupControlBox();
  const slaves = currentGroupSlaves();
  return box && slaves.length ? [box, ...slaves] : [];
}

function groupMutedNow() {
  return groupAllMuted(groupMuteBoxes().map((b) => groupVol.muted[b.host]));
}

// mainMuteIsGroupMute reports whether the player's own mute button stands
// beside the GROUP volume: UI 2.0 with a group playing, where the group slider
// takes the place of the speaker's own (shell2/mount.js applyPlayerGroup).
function mainMuteIsGroupMute() {
  if (!state.ui2Shell) return false;
  const player = $('ui2Player');
  const slot = $('ui2GroupVolSlot');
  return !!(player && player.classList.contains('is-grouped') && slot && slot.querySelector('#groupVolume'));
}

// The player's mute button is the group's while it stands beside the group
// slider (mainmute.js).
setMainMuteDelegate({ active: mainMuteIsGroupMute, press: () => setGroupMute(!groupMutedNow()) });

function applyMuteView(el, v) {
  setHTMLIfChanged(el, v.glyph);
  el.setAttribute('aria-pressed', v.pressed ? 'true' : 'false');
  if (el.getAttribute('aria-label') !== v.label) {
    el.setAttribute('aria-label', v.label);
    el.title = v.label;
  }
  el.classList.toggle('is-muted', v.pressed);
}

// paintGroupMute draws every mute button of the group from groupVol.muted:
// the group's, each speaker's, and the player's own while it is the group's.
function paintGroupMute() {
  const all = groupMutedNow();
  const btn = $(GROUP_MUTE_ID);
  if (btn) applyMuteView(btn, groupMuteView(t, all));
  document.querySelectorAll('.group-member-mute').forEach((el) => {
    applyMuteView(el, memberMuteView(t, el.dataset.name || el.dataset.host, groupVol.muted[el.dataset.host] === true));
  });
  if (mainMuteIsGroupMute()) paintMainMute(all);
}

// setGroupMute brings every speaker of the group to want, through the main
// speaker's agent, which reaches every member on the member's own port. An
// agent too old for that is answered by each speaker's own agent instead.
async function setGroupMute(want) {
  if (groupMuteBusy) return;
  const boxes = groupMuteBoxes();
  if (!boxes.length) return;
  const hosts = boxes.map((b) => b.host);
  const before = Object.fromEntries(hosts.map((h) => [h, groupVol.muted[h]]));
  groupMuteBusy = true;
  // Drawn at once: a button that looks dead for a second gets pressed twice.
  hosts.forEach((h) => { groupVol.muted[h] = want; });
  groupMuteUntil = Date.now() + 1500;
  paintGroupMute();
  try {
    const res = await setZoneMute(boxes[0], want);
    let after;
    if (zoneMuteAnswered(res)) {
      after = groupMuteAfterPress(res, hosts, boxes[0].host, before);
    } else {
      const rs = await Promise.all(boxes.map((b) => setBoxMute(b, want)));
      after = Object.fromEntries(hosts.map((h, i) => [h, rs[i] ? muteAfterPress(rs[i], want) : before[h]]));
    }
    Object.assign(groupVol.muted, after);
  } catch {
    Object.assign(groupVol.muted, before);
  } finally {
    groupMuteBusy = false;
    groupMuteUntil = Date.now() + 1500;
    paintGroupMute();
  }
}

// setMemberMute mutes or unmutes ONE speaker of the group, through its own
// agent, and no other.
async function setMemberMute(host, port, want) {
  const box = (state.boxes || []).find((b) => b && b.host === host) || { host, port };
  groupVol.muted[host] = want;
  groupMuteUntil = Date.now() + 1500;
  paintGroupMute();
  const res = await setBoxMute(box, want);
  groupVol.muted[host] = muteAfterPress(res, want);
  groupMuteUntil = Date.now() + 1500;
  paintGroupMute();
}

// cssId makes a host safe to embed in an element id.
function cssId(host) { return String(host).replace(/[^a-zA-Z0-9]/g, '_'); }

// readSpeakerLevel reads one speaker's level and mute into groupVol and its row.
// A read that is still out is waited for, not repeated.
const levelReads = new Map();
function readSpeakerLevel(b) {
  if (levelReads.has(b.host)) return levelReads.get(b.host);
  const askedAt = Date.now();
  const read = (async () => {
    let v;
    try {
      const data = await BoxSettings(b.host, b.port);
      const mu = data && data.volume && data.volume.muted;
      if (typeof mu === 'boolean' && Date.now() >= groupMuteUntil) groupVol.muted[b.host] = mu;
      v = data && data.volume && data.volume.actual;
    } catch {}
    // Asked before this speaker was sent a level: the next move would start from
    // one it has left (#2929). What was sent to another speaker does not count,
    // or one slider touched during the read threw every fresh level away.
    if (setSpeakerVolume.touchedSince(askedAt, b.host)) return;
    if (typeof v !== 'number') { noteLevelMissed(b.host); return; }
    noteSpeakerLevel(b.host, v);
    const el = document.getElementById('memberVol-' + cssId(b.host));
    if (el && document.activeElement !== el) {
      el.value = String(v);
      const lbl = document.getElementById('memberVolVal-' + cssId(b.host));
      if (lbl) lbl.textContent = String(v);
    }
  })().finally(() => { levelReads.delete(b.host); });
  levelReads.set(b.host, read);
  return read;
}

// askMissedAgain asks the speakers that sit out for their level once more while
// the group slider moves, so they come along as soon as they answer.
function askMissedAgain(boxes) {
  const now = Date.now();
  boxes.forEach((b) => {
    if (groupVol.unknown.has(b.host) && stepNeedsFreshRead(now, groupVol.missedAt[b.host])) readSpeakerLevel(b);
  });
}

// loudestKnown is where the group slider stands: the level of the loudest
// member. The slider is relative, so if it sits at 0 while the members are at 29
// it can only ADD an offset, never subtract, and the group cannot be turned down
// at all (screenshot 2026-09-03: group slider 0, members 29, and every box had
// to be lowered by hand). From the loudest member, dragging the slider down
// lowers every speaker. Only these: groupVol.members knows other speakers too.
function loudestKnown(members) {
  const levels = members.filter((b) => !groupVol.unknown.has(b.host)).map((b) => groupVol.members[b.host]).filter((v) => typeof v === 'number' && v >= 0);
  return levels.length ? Math.max(...levels) : null;
}

// loadGroupMemberVolumes reads each member's current level so the per-speaker
// sliders start where the speakers actually are, not at a guess.
async function loadGroupMemberVolumes(members) {
  await Promise.all(members.map(readSpeakerLevel));
  paintGroupMute();
  // Re-anchor from the freshly read levels, but never while the user is
  // touching the panel: doing that mid-drag measured the next move against
  // levels our own writes had already changed, which is how a drag gave away
  // most of its travel.
  if (groupPanelBusy()) return;
  const rep = loudestKnown(members);
  const slider = $('groupVolume');
  if (slider && rep !== null && document.activeElement !== slider) {
    slider.value = String(rep);
    paintGroupVolumeValue();
    captureGroupBaseline(rep);
  } else {
    captureGroupBaseline(slider ? parseInt(slider.value, 10) : 0);
  }
}

// toggleGroupMember adds/removes the speaker at host to/from the group led by
// the selected box. Removing the last one dissolves the zone; a removed
// speaker is stopped so the music stops on it too. The edit starts from
// groups.js's groupMembersOf — the union of the followers' self-reports and
// the master's own member list — so a follower whose single zone poll failed
// or that briefly dropped out of discovery is preserved instead of being
// silently kicked by an unrelated add/remove.
// Group edits run strictly one at a time.
//
// Forming a zone drives the master's firmware and takes a few seconds: eleven
// speakers took eighteen. Nothing stopped a second click starting a second
// drive on top of the first, and an owner who taps again because nothing has
// visibly happened is the normal case, not an unusual one. A field log from a
// twelve-speaker household (2026-08-08) shows the shape exactly: the group of
// twelve formed perfectly, then ten overlapping requests for a smaller group
// inside nineteen seconds, after which the master's /setZone stopped answering
// at all and every attempt after that timed out.
//
// Serialising is most of the fix: each edit still happens, it just waits its
// turn, and the queued one recomputes the membership when it actually runs, so
// it sees the result of the edit before it.
//
// The rest is refusing a repeat for a speaker whose edit has not finished. That
// is a toggle, so without it a second impatient tap on the same speaker would
// faithfully undo the first, and the owner who tapped twice because it felt
// slow would end up with the speaker they wanted OUT of the group. A later tap,
// once the first has completed, is a real change of mind and still works.
const groupOpPending = new Set();
let groupOpChain = Promise.resolve();

// Several chips clicked in a row become ONE group edit.
//
// Each click used to drive its own zone form, and a zone form takes seconds and
// interrupts the audio, so adding three speakers meant three interruptions and
// three repaints while the owner was still clicking. The phone remote already
// behaves the way people expect: every press is acknowledged at once and the
// speakers join together.
//
// So a click marks the chip immediately and records the intent, and the edit
// runs once the clicking stops. The window is short enough that a single click
// still feels immediate.
const GROUP_EDIT_COALESCE_MS = 600;
const pendingGroupEdits = new Map();
 // host -> port
let groupEditTimer = null;
// The master the waiting batch belongs to: the group that was on screen when
// its first click landed.
//
// The edit used to look the group up when the batch RAN, after the coalesce
// window and after any edit queued in front of it. By then the selection can
// have moved on, and in the UI 2.0 sidebar a speaker's "+" and its row sit
// side by side: "+" on Kitchen, then Kitchen's row inside the window, made
// Kitchen the group's master AND its own follower in one FormZone. Choosing
// any other speaker in that window sent the edit to that speaker's group.
let pendingGroupMaster = '';
// The report callback of the waiting batch (toggleGroupMember's report), or
// null: the batch then says its result with the classic toasts and dialog.
let pendingGroupReport = null;

// toggleGroupMember is the one way a speaker is taken in or out of the group
// led by the selected speaker: the Music view's chips and the UI 2.0 sidebar's
// "+" and "-" both call it, so there is a single group edit path.
//
// report (optional, the UI 2.0 sidebar) takes the batch's result instead of
// the toast and the error dialog: report({ tone: 'ok' | 'warn' | 'error',
// text, hosts, ports, master, added, removed, kind }), so the sidebar can keep
// the row pending until the zone poll confirms and put a failure into the row
// itself. kind tells the two warnings apart: 'stale' (the group changed
// before the edit ran; nothing was sent) and 'partial' (a dissolve the master
// did not finish). Without report, the toasts and the dialog say it exactly
// as before.
//
// masterHost names the group explicitly. The UI 2.0 sidebar pins the group
// that PLAYS, which is not the selected speaker's while you control an idle
// one, and its "+" must add to that music (#1284), so it passes the pinned
// group's master. Without it the group is the selected speaker's.
export function toggleGroupMember(host, port, masterHost, report) {
  if (groupOpPending.has(host)) return groupOpChain;
  const lead = masterHost ? null : groupControlBox();
  const leadHost = masterHost || (lead && lead.host) || '';
  // A click for a different group than the waiting batch's: that batch was
  // meant for the group it was clicked in, so it goes now, and this click
  // starts a batch of its own.
  if (pendingGroupEdits.size && pendingGroupMaster !== leadHost) {
    if (groupEditTimer) clearTimeout(groupEditTimer);
    runPendingGroupEdits();
  }
  if (!pendingGroupEdits.size) {
    pendingGroupMaster = leadHost;
    pendingGroupReport = null;
  }
  if (typeof report === 'function') pendingGroupReport = report;
  // Toggling the same speaker twice before the edit runs is a change of mind,
  // and the two cancel out rather than queueing.
  if (pendingGroupEdits.has(host)) pendingGroupEdits.delete(host);
  else pendingGroupEdits.set(host, port);
  markGroupChipPending();
  if (groupEditTimer) clearTimeout(groupEditTimer);
  groupEditTimer = setTimeout(runPendingGroupEdits, GROUP_EDIT_COALESCE_MS);
  return groupOpChain;
}

// groupEditPendingHosts lists the speakers whose group edit is waiting or
// running, for the UI 2.0 sidebar's pending marks.
export function groupEditPendingHosts() {
  return new Set([...pendingGroupEdits.keys(), ...groupOpPending]);
}

// markGroupChipPending gives the click its feedback straight away: the chip
// shows the state it is about to have, so a second click is never made because
// the first looked ignored.
function markGroupChipPending() {
  document.querySelectorAll('.group-chip').forEach(chip => {
    // Marked while the click is WAITING for the batch AND while the batch is
    // running. Keying it on the waiting list alone made the mark disappear at
    // the very moment the work started, which is when the user most needs to
    // see that something is happening: forming a group across five speakers
    // takes several seconds.
    const h = chip.dataset.host;
    chip.classList.toggle('pending', pendingGroupEdits.has(h) || groupOpPending.has(h));
  });
  // The sidebar repaints from groupEditPendingHosts. This runs on every change
  // of the pending set, including the batch's end on a path that repaints
  // nothing else (a refusal, a stock master, a batch that was dropped).
  renderShellSpeakers(true);
}

function runPendingGroupEdits() {
  groupEditTimer = null;
  const edits = [...pendingGroupEdits.entries()];
  const masterHost = pendingGroupMaster;
  const report = pendingGroupReport;
  pendingGroupEdits.clear();
  pendingGroupMaster = '';
  pendingGroupReport = null;
  if (edits.length === 0) return;
  edits.forEach(([h]) => groupOpPending.add(h));
  markGroupChipPending();
  groupOpChain = groupOpChain
    .then(() => runGroupMemberToggle(edits, masterHost, report))
    .catch(() => {})
    .finally(() => {
      edits.forEach(([h]) => groupOpPending.delete(h));
      markGroupChipPending();
    });
  return groupOpChain;
}

// dissolveIncompleteMessage turns the agent's refusal into something the user
// can act on. "remaining" is how many speakers the master still reports after
// every teardown route was tried, and naming it is the difference between "it
// did not work" and "four speakers are still in this group".
export function dissolveIncompleteMessage(res) {
  const left = res && Number(res.remaining) > 0 ? Number(res.remaining) : 0;
  return left
    ? t('multiroom.dissolveIncompleteN', { n: left })
    : t('multiroom.dissolveIncomplete');
}

// runGroupMemberToggle applies a whole batch of toggles as ONE zone edit.
// edits is [[host, port], ...]; a single click is simply a batch of one.
// masterHost is the master the batch was clicked for (toggleGroupMember).
// report, when set, takes every result the toasts and the dialog would say.
async function runGroupMemberToggle(edits, masterHost, report) {
  const base = {
    hosts: edits.map(([h]) => h),
    ports: Object.fromEntries(edits.map(([h, p]) => [h, p])),
    master: masterHost || '',
  };
  const say = (text, tone = 'ok', extra = {}) => {
    if (typeof report === 'function') report({ ...base, ...extra, tone, text });
    else showToast(text);
  };
  const fail = (text) => {
    if (typeof report === 'function') report({ ...base, tone: 'error', text });
    else showError(text);
  };
  // Edit the group the clicks were made in. When a follower was selected, its
  // master is the box that must receive the FormZone/DissolveZone (a follower
  // rejects zone control); groupControlBox resolved that at click time. A
  // master that has left the list, or that follows another speaker by now, is
  // no longer the group the clicks were about: the batch is dropped and says
  // so, rather than landing on a group nobody chose.
  const lead = masterHost ? (state.boxes || []).find(b => b && b.host === masterHost) : null;
  const box = lead && resolvePlayTarget(lead, state.zoneLive, state.boxes) === lead ? lead : null;
  if (!box) {
    if (masterHost) say(t('group.editStale'), 'warn', { kind: 'stale' });
    return;
  }
  if (box.kind === 'stock') return;
  // A stereo pair can join a group but cannot lead one (#792): a zone on a
  // pair master never starts the firmware's audio distribution. The chips
  // offer nothing to a pair (groupCandidates); this is the click-time guard
  // for a pair that formed while the row was stale.
  if (inAnyStereoPair(box, state.zoneLive)) {
    fail(t('multiroom.pairNotGroupable'));
    return;
  }
  // A speaker is never its own follower, whatever the clicks were. A stereo
  // pair joins as ONE member, by its pair master (pairUnitBox): its other half
  // on its own served two masters and played out of step with its pair (#792).
  // A pair whose master is not in the list cannot be addressed and is said.
  const targets = [];
  let unaddressable = 0;
  for (const [h] of edits) {
    const b = (state.boxes || []).find(x => x.host === h);
    if (!b) continue;
    const unit = pairUnitBox(b, state.zoneLive, state.boxes);
    if (!unit) { unaddressable++; continue; }
    if (unit.host === box.host || targets.some(x => x.host === unit.host)) continue;
    targets.push(unit);
  }
  if (unaddressable) fail(t('multiroom.pairNotGroupable'));
  if (targets.length === 0) return;
  const members = groupMembersOf(box, state.zoneLive, state.boxes);
  // Apply every toggle to one membership list, so the speakers join or leave
  // together instead of one zone form per click.
  let next = targets.reduce((acc, tgt) => acc.some(m => m.ip === tgt.host)
    ? acc.filter(m => m.ip !== tgt.host)
    : [...acc, { deviceID: tgt.deviceID, ip: tgt.host, box: tgt }], members);
  const removed = targets.filter(tgt => members.some(m => m.ip === tgt.host) && !next.some(m => m.ip === tgt.host));
  // The speakers that just JOINED, symmetric with `removed` and derived from
  // the same two lists so it stays right for a coalesced batch where some chips
  // add and some remove in one edit.
  let added = targets.filter(tgt => !members.some(m => m.ip === tgt.host));
  const target = targets[0];
  const wasIn = removed.length > 0 && targets.length === 1;
  try {
    if (next.length === 0) {
      // Same rule as the group frame's x: a refusal from the speaker must not
      // come out as a green tick, or the group the user is looking at keeps
      // playing while the app says it is gone.
      const res = await DissolveZone(box.host, box.port);
      if (res && res.ok === false) {
        say(dissolveIncompleteMessage(res), 'warn', { kind: 'partial', removed: targets.map((x) => x.host) });
      } else {
        if (!(res && res.nothing)) clearConsoleHint();
        // Stop the ex-followers we can reach (their agent port is only known
        // for discovered boxes).
        await Promise.allSettled(members.filter(m => m.box).map(m => Stop(m.box.host, m.box.port)));
        say(t(res && res.nothing ? 'multiroom.nothingToUngroup' : 'group.dissolvedToast'), 'ok',
          { added: [], removed: targets.map((x) => x.host) });
      }
    } else {
      // Preserve the group's mode when the agent reports one (a mirror group
      // must not be silently converted to native by an add/remove); older
      // agents carry no mode field, then native is what today's zones are.
      const own = (state.zoneLive || {})[box.deviceID];
      const mode = (own && typeof own.mode === 'string' && own.mode) ? own.mode : 'native';
      // Wake every member before enrolling it (#70): a box a user switched off at
      // the speaker still answers STR (the agent stays up in standby), so the
      // firmware would add it to the zone but it stays silent. Waking an
      // already-awake box is a fast no-op, so this is safe to do for all members.
      //
      // All at once, then a single retry for the ones that did not take it.
      // One wake per speaker with no retry meant a speaker that was busy at
      // that moment was enrolled asleep and stayed silent, and doing them in
      // sequence would add every speaker's wake time to the wait before the
      // group even starts forming.
      // ... except a member the app itself lists as offline: it cannot be
      // woken, and with the port fallback a dead address costs up to two 6 s
      // transport timeouts PER ROUND, so one unplugged speaker held every
      // group edit for over 20 seconds before the zone even started forming
      // (field, 2026-08-29). FormZone's preflight still drops an unreachable
      // member cleanly (notReady), so skipping its wake loses nothing.
      const wakeTargets = next.filter(m => m.box && !m.box.offline);
      // Bounded per speaker: a box that neither answers nor refuses (agent
      // wedged, just unplugged, offline flag not set yet) must not hold the
      // whole batch for the full transport timeouts either. A wake slower
      // than this window counts as failed and gets the one retry below;
      // enrolment continues either way.
      const WAKE_WAIT_MS = 4000;
      // A speaker the user switched off while it was waking stays off and out
      // of the group, whenever that answer comes. So a wake that is only slow
      // is waited for once more instead of being sent again: a second request
      // is a new wake and would switch the speaker back on.
      const off = new Set();
      const running = new Map(); // ip -> the wake still on its way
      const wakeOne = (m) => {
        if (!running.has(m.ip)) {
          running.set(m.ip, WakeBox(m.box.host, m.box.port).catch((e) => {
            running.delete(m.ip);
            if (isSwitchedOffError(e)) off.add(m.ip);
            else throw e;
          }));
        }
        return Promise.race([
          running.get(m.ip),
          new Promise((_, reject) => setTimeout(() => reject(new Error('wake window elapsed')), WAKE_WAIT_MS)),
        ]);
      };
      const wakeOnce = (list) => Promise.allSettled(list.map(wakeOne))
        .then(rs => list.filter((_, i) => rs[i].status === 'rejected'));
      const failed = await wakeOnce(wakeTargets);
      if (failed.length) {
        console.warn('group: retrying wake for', failed.map(m => m.ip));
        await wakeOnce(failed);
      }
      const leftOut = off.size
        ? t('multiroom.memberSwitchedOff', { names: next.filter(m => off.has(m.ip)).map(m => getBoxLabel(m.box)).join(', ') })
        : '';
      const sayLeftOut = () => {
        const out = wakeTargets.filter(m => off.has(m.ip));
        say(leftOut, 'error', { hosts: out.map(m => m.ip), ports: Object.fromEntries(out.map(m => [m.ip, m.box.port])) });
      };
      if (off.size) {
        next = next.filter(m => !off.has(m.ip));
        added = added.filter(tgt => !off.has(tgt.host));
        if (!next.length && removed.length) {
          // Nobody is left to form a group with, and somebody was to leave
          // it: take the whole group apart.
          await runGroupMemberToggle(members.filter(m => m.box).map(m => [m.box.host, m.box.port]), masterHost, report);
          sayLeftOut();
          return;
        }
        if (!next.length) {
          fail(leftOut);
          deps.refreshMusicZones(true);
          renderGroupControl();
          return;
        }
      }
      const res = await noteConsoleForm(FormZone(box.host, box.port, {
        master: { deviceID: box.deviceID, ip: box.host },
        slaves: next.map(m => ({ deviceID: m.deviceID, ip: m.ip })),
        stereo: false, mode,
      }), [box, ...next.map(m => m.box)]);
      if (res && res.ok === false) {
        // HTTP 200 with ok:false means the firmware formed NOTHING (#70).
        // Treating it as success painted checked chips and a group volume
        // slider that controlled a phantom group.
        //
        // But ok:false is not always the firmware shrugging. FormZone also
        // REFUSES on purpose, with a reason, when a participant is half of a
        // live stereo pair (#792): that shape starves the audio, so the app
        // never even asks the box. The Multi-Room view has said so since then;
        // this one did not, and answered a deliberate refusal with "try Mirror
        // mode, hit Refresh, or update the speakers, then send logs". A user
        // with a stereo pair on his terrace followed exactly that advice and
        // sent the logs (mail 2026-09-25), which is a round trip he should
        // never have been sent on.
        const inPair = Array.isArray(res.inPair) && res.inPair.length;
        fail(inPair
          ? t('multiroom.pairNotGroupable')
          : res.switchedOff
          ? t('multiroom.mainSwitchedOff')
          : ((res.error && String(res.error)) || t('multiroom.formedNone')));
        deps.refreshMusicZones(true);
        renderGroupControl();
        return;
      }
      if (removed.some(isConsoleBox) && ![box, ...next.map(m => m.box)].some(isConsoleBox)) clearConsoleHint();
      // Every speaker taken out of the group stops, not only the first one.
      await Promise.allSettled(removed.map(tgt => Stop(tgt.host, tgt.port)));
      // Speakers that just joined start at the group's volume. The master's own
      // agent does this too and is the authority (it can tell a confirmed join
      // from a failed one, which the app cannot); this covers a group whose
      // master still runs an older agent, and seeds the panel so the new
      // member's slider shows the right number straight away instead of the
      // level it happened to wake up at.
      //
      // Never the speakers that were already in the group: the group slider is
      // relative on purpose, and one absolute number written across every
      // member destroys the per-speaker balance behind it (#401).
      if (added.length) {
        try {
          const ms = await BoxSettings(box.host, box.port);
          // Target over actual, matching the agent: a muted or mid-ramp master
          // reports actual 0 while target still carries the real level.
          const mv = (ms && ms.volume && (ms.volume.target || ms.volume.actual)) || 0;
          // A master that reports nothing usable must not silence the joiner:
          // a speaker that is provably in the group and provably silent is the
          // hardest thing there is to tell apart from one that never joined.
          if (mv > 0) {
            // Two different "did not join" answers, and both have to be
            // subtracted. notReady is the app's own pre-flight drop: the agent
            // never answered, so the speaker was not sent to the firmware at
            // all. missing is the master's verify-first verdict for a slave it
            // DID send but whose own zone read never named the master. The
            // agent skips exactly that set in its own applier, so writing it
            // here would hand the group's level to a speaker sitting in another
            // room in no group at all.
            //
            // missing carries deviceIDs, not addresses, and on a two-chip
            // chassis the firmware's id is not the one discovery knows, so it
            // is resolved through the members list the agent returned.
            const notReady = new Set((res && Array.isArray(res.notReady) ? res.notReady : [])
              .map(nr => (nr && nr.ip) || nr).filter(Boolean));
            const missingIDs = new Set((res && Array.isArray(res.missing) ? res.missing : [])
              .map(id => String(id).toLowerCase()));
            const missingIPs = new Set((res && Array.isArray(res.members) ? res.members : [])
              .filter(m => m && m.deviceID && missingIDs.has(String(m.deviceID).toLowerCase()))
              .map(m => m.ip).filter(Boolean));
            const joined = added.filter(tgt =>
              !notReady.has(tgt.host) &&
              !missingIPs.has(tgt.host) &&
              !missingIDs.has(String(tgt.deviceID || '').toLowerCase()));
            await Promise.allSettled(joined.map(tgt => SetBoxVolume(tgt.host, tgt.port, mv)));
            joined.forEach(tgt => { groupVol.members[tgt.host] = mv; });
          }
        } catch { /* the agent is the authority; this is only the seed */ }
      }
      const moved = { added: added.map((x) => x.host), removed: removed.map((x) => x.host) };
      if (leftOut) {
        // Two results for the sidebar: the rows that changed, and the speaker
        // that stayed out with the reason in its own row.
        if (typeof report === 'function' && (moved.added.length || moved.removed.length)) say('', 'ok', moved);
        sayLeftOut();
      } else if (targets.length === 1) {
        say(t(wasIn ? 'group.removedToast' : 'group.addedToast', { name: getBoxLabel(target) }), 'ok', moved);
      } else {
        say(t('group.batchToast', { count: targets.length }), 'ok', moved);
      }
    }
    // Optimistic zone update so the chips + frames + Multi-Room summary
    // reflect the change at once, in the same shape a real poll returns
    // (including the master's OWN entry); the confirming poll below
    // corrects it shortly after.
    state.zoneLive = applyOptimisticZone(state.zoneLive, box, next);
    notifyZoneLive();
    deps.renderBoxSelect();
  } catch (e) {
    fail(String(e));
  }
  // Confirming fetch: force past the 8s debounce, which used to swallow this
  // call entirely and left the optimistic state on screen until the next
  // unrelated discovery cycle. Slightly delayed because a follower's own
  // zone self-report can lag the form/removal by around a second.
  setTimeout(() => deps.refreshMusicZones(true), 1200);
  renderGroupControl();
}

// groupPanelState remembers what the panel currently shows and whether the user
// is touching it, so a repaint cannot happen underneath a finger.
//
// The panel used to be rebuilt from scratch on every call, and it is called
// from the zone poll AND from renderPresets, which fires on things as unrelated
// as a Spotify cover change. A rebuild replaces the slider element, reseeds it
// from the master's own volume slider, and re-anchors the balance from levels
// our in-flight writes have already moved. Dragging to 53 across five speakers
// arrived at 39. The phone got these guards on 2026-08-15; this is the same
// treatment for the desktop.
const groupPanelState = { signature: '', wroteAt: 0, heldBack: false };
// state.groupVolBusy is the id of the group or per-speaker slider under the
// pointer, '' without one. The id and not a flag: pressing one slider takes
// the focus from another, and that one's blur must not end the new drag.
const GROUP_PANEL_SETTLE_MS = 1500;

// groupPanelBusy reports whether a rebuild would land on top of the user. A
// drag in progress is obvious; the settle window covers the moment between our
// write and the poll that reflects it, however long a slow speaker takes.
function groupPanelBusy() {
  const since = Date.now() - GROUP_PANEL_SETTLE_MS;
  return !!state.groupVolBusy || setSpeakerVolume.touchedSince(since) || groupPanelState.wroteAt > since;
}

// noteGroupPanelWrite marks the moment a volume left the app, so the next poll
// does not overrule it.
function noteGroupPanelWrite() { groupPanelState.wroteAt = Date.now(); }

// beginGroupDrag is a press on the group slider or a speaker's own.
function beginGroupDrag(el) {
  state.groupVolBusy = el.id;
  groupDragBoxes = groupVolumeBoxes();
}

// endGroupDrag is its release: a repaint that came in during the drag happens
// now.
function endGroupDrag(el) {
  if (state.groupVolBusy !== el.id) return;
  state.groupVolBusy = '';
  groupDragBoxes = null;
  groupDragSent.forEach(h => { if (typeof groupVol.members[h] !== 'number') delete groupVol.base[h]; });
  groupDragSent.clear();
  noteGroupPanelWrite();
  // The sidebar and the player's Levels button waited too (shell2/mount.js).
  renderShellSpeakers();
  if (!groupPanelState.heldBack) return;
  groupPanelState.heldBack = false;
  renderGroupControl();
}

// renderGroupControl paints the group chips + (when a group is active) the group
// volume slider into #groupControl, based on the selected box.
//
// In the UI 2.0 preview the player has a slot for the group volume
// (#ui2GroupVolSlot): the group slider goes there, next to the speaker volume,
// and the chips and per-speaker levels stay in #groupControl, which the shell
// shows as the Levels panel. Without the slot (the preview off) the markup is
// exactly what it always was.
export function renderGroupControl() {
  const cont = $('groupControl');
  if (!cont) return;
  const slot = $('ui2GroupVolSlot');
  // Nothing moves while a slider is being dragged. One zone answer without the
  // group in it used to take the group look off the player mid-drag: the
  // sliders moved under the pointer, which then stood at 0 or 100 (#2929).
  if (state.groupVolBusy && cont.querySelector('.group-chips')) {
    groupPanelState.heldBack = true;
    return;
  }
  const sel = state.currentBox;
  if (!sel || sel.kind === 'stock') { clearGroupControl(cont, slot); return; }
  // Manage the group through its master: when the selected speaker is a zone
  // follower, box is its master (so chips + volume act on the real group and the
  // member can be removed from any selection); otherwise box is the selection.
  const box = groupControlBox();
  const isMember = !!box && box.host !== sel.host;
  // Chips are every other STR speaker relative to the MASTER (not the selection),
  // so the selected follower itself appears as an in-group chip that can be removed.
  // A live stereo pair is ONE chip, its pair master's, named after the pair
  // ("Kitchen (stereo)"): it joins a group as a unit. Its other half is not
  // offered, and a pair as the selected speaker offers no chips, because a pair
  // cannot lead a group (#792). The same set the Multi-room grid and the UI 2.0
  // sidebar offer, via the shared groupCandidates helper; the click-time guard
  // in runGroupMemberToggle stays as a defensive fallback for a pair that forms
  // while the row is stale.
  const others = groupCandidates(box, state.zoneLive, state.boxes);
  if (others.length === 0) { clearGroupControl(cont, slot); return; }
  const slaves = currentGroupSlaves();
  // The tick must come from the SAME list the click acts on. It used to be
  // painted from each speaker's own zone self-report while toggleGroupMember
  // works from groupMembersOf, which is the union of that and the master's
  // member list. A follower the master knows about but which does not report
  // itself therefore drew a "+", and pressing it re-formed the group WITHOUT
  // that speaker and stopped its music: the button did the opposite of what it
  // showed. Three of five speakers were in exactly that state on 2026-08-15.
  const editable = groupMembersOf(box, state.zoneLive, state.boxes);
  const inGroup = new Set(editable.map(m => m.ip).filter(Boolean));
  const chips = others.map(b => {
    const on = inGroup.has(b.host);
    const label = groupUnitLabel(b);
    return `<button class="group-chip${on ? ' in-group' : ''}" data-host="${b.host}" data-port="${b.port}" `
      + `title="${escapeAttr(t(on ? 'group.removeTitle' : 'group.addTitle', { name: label }))}">`
      + `<span class="group-chip-mark" aria-hidden="true">${on ? '&#10003;' : '&#43;'}</span>${escapeHtml(label)}</button>`;
  }).join('');
  // One slider per member below the group slider (#401): speakers of different
  // types need different levels to sound equally loud, and the group slider then
  // moves them together while keeping that balance.
  const members = slaves.length > 0 ? [box, ...slaves] : [];
  const memberRows = members.map(b => {
    const id = cssId(b.host);
    const v = typeof groupVol.members[b.host] === 'number' ? groupVol.members[b.host] : 0;
    const name = groupUnitLabel(b);
    // The speaker's own mute (#2113): the one way to mute a single speaker
    // inside a group. paintGroupMute keeps its state.
    const mute = muteButtonHTML(memberMuteView(t, name, groupVol.muted[b.host] === true), 'group-member-mute',
      `data-host="${escapeAttr(b.host)}" data-port="${escapeAttr(String(b.port))}" data-name="${escapeAttr(name)}"`);
    return `<div class="group-member-vol">`
      + `<span class="group-member-name" title="${escapeAttr(name)}">${escapeHtml(name)}</span>`
      + mute
      + volStepHTML(t, -1, name, `data-host="${escapeAttr(b.host)}"`)
      + `<input type="range" id="memberVol-${id}" data-host="${b.host}" data-port="${b.port}" min="0" max="100" step="1" value="${v}" aria-label="${escapeAttr(t('group.memberVolumeLabel', { name }))}" />`
      + volStepHTML(t, 1, name, `data-host="${escapeAttr(b.host)}"`)
      + `<span class="vol-val" id="memberVolVal-${id}">${v}</span></div>`;
  }).join('');
  // The group slider names itself (groupvolrow.js): in UI 2.0 it stands in the
  // player in place of the speaker's own volume, and without its label it was
  // taken for that.
  const groupVolRow = slaves.length > 0 ? groupVolumeRowHTML(t, !!slot) : '';
  const memberVols = slaves.length > 0 ? `<div class="group-member-vols">${memberRows}</div>` : '';
  const volRow = groupVolRow + memberVols;
  // When a member is selected, name the group it belongs to so it is clear the
  // panel below now manages that group (not the empty state it used to show).
  const memberNote = isMember
    ? `<div class="group-member-note muted small">${escapeHtml(t('group.memberOf', { name: getBoxLabel(box) }))}</div>`
    : '';
  // A CineMate in the group (consolehint.js). The note's class hides it in the
  // UI 2.0 Levels panel together with the chips: there the sidebar says it.
  const consoleHint = consoleHintDue([box, ...slaves])
    ? `<div class="group-member-note muted small">${escapeHtml(t('group.consoleHint'))}</div>`
    : '';
  // Rebuild only when the panel would actually look different, and never while
  // the user is touching it. Everything below re-binds handlers to elements the
  // rebuild creates, so skipping here keeps the live ones and their state.
  const signature = JSON.stringify([box.host, isMember, others.map(b => b.host), slaves.map(b => b.host), !!consoleHint]);
  // The panel is whole when its chips are drawn and, with the player's slot,
  // the group slider sits in the slot whenever there is a group.
  const drawn = !!cont.querySelector('.group-chips')
    && (!slot || slaves.length === 0 || !!slot.querySelector('#groupVolume'));
  syncShellGroupPanel(slaves.length > 0);
  if (signature === groupPanelState.signature && drawn) {
    // Same speakers as last time: only write the values into the rows that
    // already exist, and not even that while a finger is on a slider.
    if (!groupPanelBusy() && members.length) loadGroupMemberVolumes(members);
    return;
  }
  if (groupPanelBusy() && drawn) return;
  groupPanelState.signature = signature;
  if (slot) {
    slot.innerHTML = groupVolRow;
    cont.innerHTML = `<span class="group-label muted small">${escapeHtml(t('group.label'))}</span>`
      + memberNote
      + `<div class="group-chips">${chips}</div>${consoleHint}${memberVols}`;
  } else {
    cont.innerHTML = `<span class="group-label muted small">${escapeHtml(t('group.label'))}</span>`
      + memberNote
      + `<div class="group-chips">${chips}</div>${consoleHint}${volRow}`;
  }
  cont.querySelectorAll('.group-chip').forEach(chip => {
    chip.onclick = () => toggleGroupMember(chip.dataset.host, parseInt(chip.dataset.port, 10));
  });
  const vol = $('groupVolume');
  const seed = $('musicVolume');
  if (vol && seed && seed.value && !groupPanelBusy()) vol.value = seed.value; // start at the master's level
  paintGroupVolumeValue();
  groupAnchor = '';
  if (vol) {
    vol.onpointerdown = () => {
      beginGroupDrag(vol);
      captureGroupBaseline(parseInt(vol.value, 10));
    };
    const endDrag = () => endGroupDrag(vol);
    vol.onpointerup = endDrag;
    vol.onpointercancel = endDrag;
    vol.onblur = endDrag;
    // A wheel or touchpad gesture in UI 2.0 (sliderwheel.js) is a drag too:
    // the baseline is the level it starts from, and the poll waits for it.
    vol.addEventListener(WHEEL_START, () => {
      beginGroupDrag(vol);
      captureGroupBaseline(parseInt(vol.value, 10));
    });
    vol.addEventListener(WHEEL_END, endDrag);
    vol.oninput = () => groupSliderMoved(vol);
    // The slider's own row, in the panel or in the player's slot.
    vol.parentElement.querySelectorAll('.vol-step').forEach((el) => {
      el.onclick = () => stepGroup(Number(el.dataset.by));
    });
  }
  const gm = $(GROUP_MUTE_ID);
  if (gm) gm.onclick = () => setGroupMute(!groupMutedNow());
  cont.querySelectorAll('.group-member-mute').forEach((el) => {
    el.onclick = () => setMemberMute(el.dataset.host, parseInt(el.dataset.port, 10), groupVol.muted[el.dataset.host] !== true);
  });
  cont.querySelectorAll('.group-member-vol input[type=range]').forEach(el => {
    el.onpointerdown = () => beginGroupDrag(el);
    el.onpointerup = () => endGroupDrag(el);
    el.onpointercancel = () => endGroupDrag(el);
    el.onblur = () => endGroupDrag(el);
    el.addEventListener(WHEEL_START, () => beginGroupDrag(el));
    el.addEventListener(WHEEL_END, () => endGroupDrag(el));
    el.oninput = () => memberSliderMoved(el);
  });
  cont.querySelectorAll('.group-member-vol .vol-step').forEach((el) => {
    el.onclick = () => stepMember(el.dataset.host, Number(el.dataset.by));
  });
  paintGroupMute();
  if (members.length) loadGroupMemberVolumes(members);
}

// groupUnitLabel names a group member: a speaker by its own name, a stereo
// pair (its pair master's chip) by the pair's name with "(stereo)", the way
// the UI 2.0 sidebar names pair rows.
export function groupUnitLabel(b) {
  const pair = pairUnitName(b, state.zoneLive, state.boxes,
    (p) => pairDisplayName(p, () => { groupPanelState.signature = ''; renderGroupControl(); }), getBoxLabel);
  return pair ? t('ui2.side.pairName', { name: pair }) : getBoxLabel(b);
}

// clearGroupControl empties the panel, and the player's group volume slot
// with it, when there is no group to manage.
function clearGroupControl(cont, slot) {
  cont.innerHTML = '';
  if (slot) slot.innerHTML = '';
  syncShellGroupPanel(false);
}

// purgeGroupStateForSpeaker drops the pending group edits of a speaker STR was
// removed from (the onSpeakerPurge hook in main.js).
export function purgeGroupStateForSpeaker(host) {
  groupOpPending.delete(host);
  pendingGroupEdits.delete(host);
  // The waiting batch was clicked for this speaker's group: with the master
  // gone there is no group left to edit, so the batch goes quietly instead of
  // ending in the "group changed" toast.
  if (host && pendingGroupMaster === host) {
    if (groupEditTimer) clearTimeout(groupEditTimer);
    groupEditTimer = null;
    pendingGroupEdits.clear();
    pendingGroupMaster = '';
    markGroupChipPending();
  }
}
