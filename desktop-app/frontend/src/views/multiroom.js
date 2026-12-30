// views/multiroom.js — the "Multi-Room" (zones + stereo pair) view (#70).
//
// Extracted from the main.js monolith, same pattern as views/recent.js: the
// module pulls shared things (state, utils, i18n, api) from their modules and
// receives the few main.js-local helpers it needs (boxNeedsUpdate, zoneLabel,
// discoverBoxes) via initMultiroomView, so it never imports back into main.js.

import { state } from '../state.js';
import { speakerIconHTML } from '../speakericon.js';
import { up } from '../boxes.js';
import { $, escapeHtml, escapeAttr, getBoxLabel, balanceLabel, groupFollowerNames, STEREO_ICON, GROUP_ICON } from '../utils.js';
import { t, getLocale } from '../i18n/index.js';
import { clearConsoleHint, consoleHintDue, isConsoleBox, noteConsoleForm, noteConsoleGroup } from '../consolehint.js';
import { FormZone, RunSavedGroup, SetSavedGroupAutostart, DissolveZone, ForgetPermanentGroup, RemoveGroupMember, DissolveStereoPair, PushStereoPairNameToBox, WakeBox, BrowserOpenURL, readBoxBalance, GetGroupKeys, SaveGroupKeys, GetWebhooks, GetKeyActions } from '../api.js';
// Group keys (#863): a saved group on a thumbs key of one speaker's remote.
// The pure document helpers live in groupkeys.js; this view only paints and
// writes the document of the speaker whose remote is used.
import { gkMembersForSave, normalizeDoc, templateFromBoxes, templateFromStored, validateTemplate, withTemplate, withoutTemplate, keyOf, bindKey, describeTemplate, savedGroupLive, savedGroupAutostart, groupKeyWebhookWarnKey } from '../groupkeys.js';
import { normalizeKeyActions, sleepOn, snoozeOn, bassOn, playModeOn } from '../keyactions.js';
// Group membership + the shared zoneLive poll live in groups.js: ONE
// implementation for this tab, the music-tab frames and the group chips.
import { masterOf as zoneMasterOf, zoneBoxes as strZoneBoxes, fetchZoneLive, groupMembersOf, stereoPairsOf, stereoPairKey, stereoSelectionPick, pairMemberBoxes, stereoUndoTargets, groupColorMap, zoneOrPairMaster, masterBoxForKey, storedPermanentGroupsOf, pairBlockedHosts, defaultZoneMasterID, livePairFor, dropOfflineMembers, boxUnreachable, inAnyStereoPair, isPairMaster, pairMasterBox, pairOfBox, pairUnitBox, pairUnitName } from '../groups.js';
// What the editors do and say about a speaker the app cannot reach (#1741).
import { groupCreateBlock, zoneFormFailure, stereoReachBlock, stereoFormFailure } from '../zonereach.js';
// App-side pair display name (STR keeps its own, survives updates): see stereoNames.js.
import { pairDisplayName, setPairName, storedPairName } from '../stereoNames.js';
import { rememberPairName, rememberedPairName } from '../pairnamememory.js';
// A speaker stuck as half of an old stereo pair (see stalestereo.js).
import { staleNoticeText } from '../stalestereo.js';
import { stereoFormMessage } from '../stereoformmsg.js';
import { isSwitchedOffError } from '../switchedoff.js';

// Injected main.js helpers (see initMultiroomView).
let deps = {
  boxNeedsUpdate: () => false,
  discoverBoxes: async () => {},
  selectBox: () => {},
};
export function initMultiroomView(d) {
  deps = { ...deps, ...d };
}

// Render hooks for a layout that arranges this view's markup differently (the
// UI 2.0 preview's Speakers > Groups, shell2/speakers/groups.js). None is set
// in the classic layout. before(root) runs right before the markup is rebuilt
// and may return a value; after(root, thatValue) runs once the new markup is
// wired, on every paint, so the arrangement survives the 5 s live repaints.
let renderHooks = null;
export function setMultiroomRenderHooks(h) {
  renderHooks = h || null;
}

// zoneLabel is the speaker's display name, used in the group list and the stereo
// pair dropdown. friendlyName first: the backend always fills name with a
// "str-<ip>"/"STR-<hex>" fallback, so name-first never reached the real speaker
// name (Michal's group menu showing str-192.168.x.y). Fall back to name/host only
// when no friendly name resolved. Matches the box switcher and the recent view.
function zoneLabel(b) { return getBoxLabel(b); }

// unitLabel names a speaker the way a group shows it: half of a stereo pair as
// the pair, by the pair's name with "(stereo)" (the UI 2.0 sidebar's pair row
// name), because a pair joins a group as ONE member; any other speaker by its
// own name. A frame used to show a pair in a group as "Kitchen left" alone.
function unitLabel(b) {
  const name = pairUnitName(b, state.zoneLive, strZoneBoxes(state.boxes),
    (p) => pairDisplayName(p, () => renderMultiroom(false)), zoneLabel);
  return name ? t('ui2.side.pairName', { name }) : zoneLabel(b);
}

// liveZoneMaster returns the speaker that is leading a group RIGHT NOW, or
// null when the speakers report none. It reads the same cached self-reports
// the cards do, so the summary above the grid and the badges inside it can
// never disagree.
//
// The picked master goes first only as a tie-break: when it is leading, the
// summary describes the group the user is looking at rather than an equally
// live one somewhere else in the list.
function liveZoneMaster(strBoxes) {
  const leads = (b) => {
    const m = zoneMasterOf(b.deviceID, state.zoneLive);
    return !!m && m === String(b.deviceID || '').toUpperCase();
  };
  const picked = strBoxes.find(b => b.deviceID === state.zoneMaster);
  if (picked && leads(picked)) return picked;
  const leader = strBoxes.find(leads);
  if (leader) return leader;
  // Last resort, from the followers' side: a follower names its master even
  // when that master's own poll came back empty-handed, and a group whose
  // leader was briefly busy is still a group the user should be told about.
  for (const b of strBoxes) {
    const m = zoneMasterOf(b.deviceID, state.zoneLive);
    if (!m) continue;
    const mb = strBoxes.find(x => String(x.deviceID || '').toUpperCase() === m);
    if (mb) return mb;
  }
  return null;
}

// A success notice is transient: it confirms the action just taken and then
// has to get out of the way. state.stereoMsg used to be set and never cleared,
// so the green "pair created" confirmation stayed on screen forever and ended
// up sitting above a status that had since changed and contradicted it - the
// screenshot in #821 showed "Stereo pair created ..." right over "No stereo
// pair on these speakers right now." Only the green confirmations auto-clear;
// errors and warnings stay until the next action, since the user still has to
// act on them. The token guards a newer message from being wiped by an older
// timer, and the identity check makes sure we only clear the message we set.
// Cached stereo-pair balance readout. Without it the balance div was rendered
// `hidden` on every one of the 5s live repaints and revealed async after a box
// read, so the Multi-Room panel jumped a line each time (#821). Cache the text
// keyed on the pair master and render it in place, so the div keeps its height
// across repaints; a different pair does not show the previous one's value.
let pairBalanceText = '';
let pairBalanceMaster = '';

let stereoMsgToken = 0;
function flashStereoMsg(html) {
  state.stereoMsg = html;
  const mine = ++stereoMsgToken;
  setTimeout(() => {
    if (stereoMsgToken === mine && state.stereoMsg === html) {
      state.stereoMsg = '';
      if (state.view === 'multiroom') renderMultiroom(false);
    }
  }, 8000);
}

// The zone (multiroom group) confirmation is transient too. It used to be
// written to state.zoneMsg and never cleared, and a second Ungroup press also
// fired a toast, so the same "Group dissolved" line showed twice at once and
// then sat in the panel forever, still there after leaving the tab and coming
// back (#843). One confirmation, no toast duplicate, gone after a few seconds.
// Only green confirmations auto-clear; errors stay until the next action
// because the user still has to act on them.
let zoneMsgToken = 0;

// ZONE_MSG_FLASH_MS is how long a transient note stays up: long enough to be
// read after the action that wrote it, short enough that it is gone before the
// page can contradict it.
export const ZONE_MSG_FLASH_MS = 8000;

// setZoneMsg is the ONE writer of state.zoneMsg. Every branch states its policy
// in the call: transient:true for a confirmation, transient:false for something
// the user still has to act on. It is an explicit flag and not a look at the
// html on purpose - a writer that guessed from `setup-ok` would silently pick
// the wrong policy for the next class of note somebody adds, which is exactly
// how the green "Group active: 2 speaker(s) joined" came to sit on the page
// long after the group was gone, over a line that said "No group right now"
// (field, 2026-09-07). The self-clearing flash existed by then; the form branch
// simply did not use it, because using it was optional.
//
// The token moves on EVERY write, transient or not, so a timer armed by an
// earlier confirmation can never wipe the note that has since replaced it, and
// the identity check makes each timer clear only the note it was armed for.
export function setZoneMsg(html, opts) {
  state.zoneMsg = html;
  const mine = ++zoneMsgToken;
  if (!opts || opts.transient !== true) return;
  setTimeout(() => {
    if (zoneMsgToken === mine && state.zoneMsg === html) {
      state.zoneMsg = '';
      if (state.view === 'multiroom') renderMultiroom(false);
    }
  }, ZONE_MSG_FLASH_MS);
}

// resetMultiroomNotes clears both result notes. switchView calls it when the
// user LEAVES the tab. An error note is meant to stay until the next action,
// because the user still has to act on it, but "the next action" was never
// meant to include coming back to the tab: renderMultiroom re-emits the note
// on every paint, so a group refused the last time the tab was open greeted
// the user on every return (#882, screenshot: "the message is still there").
// Bumping the tokens disarms any flash timer still pending, so an old timer
// cannot clear a note written after the return either.
export function resetMultiroomNotes() {
  state.zoneMsg = '';
  state.stereoMsg = '';
  zoneMsgToken++;
  stereoMsgToken++;
}

// finishAction paints the outcome of an action. Unless the user has left the
// tab while it was in flight: the note the action just wrote is then dropped
// instead of painted, or it would sit in the hidden panel and be the first
// thing shown on the next visit, which is the #882 note in another guise.
function finishAction() {
  if (state.view !== 'multiroom') { resetMultiroomNotes(); return; }
  renderMultiroom(true);
}

// pairMemberIds is the set of every deviceID that belongs to a live stereo pair,
// uppercased. Ungroup uses it to refuse to act on a pair (a pair is not a
// multiroom group; it has its own "Undo stereo pair").
function pairMemberIds(zoneLive) {
  return new Set(
    stereoPairsOf(zoneLive).flatMap(p =>
      (p.members || []).map(m => String((m && m.deviceID) || '').toUpperCase())
        .concat(p.master ? [String(p.master).toUpperCase()] : []))
      .filter(Boolean));
}

// Live pair/zone status has to track changes made ELSEWHERE - the phone page,
// the Bose app, a second PC - while this screen sits open. renderMultiroom
// fetches every speaker's live zone once on entry and then never again, so an
// external unpair used to show as stale here until the user left the tab and
// came back (#821: "The Multimode screen needs to reflect the pairing status
// without requiring the user to go to another screen and come back."). A gentle
// interval, running ONLY while this is the visible view, re-polls and repaints.
// It self-stops the moment the view changes, and switchView clears it too, so
// it can never outlive the tab or stack a second timer.
let liveTimer = null;
function startMultiroomLive() {
  if (liveTimer) return;
  liveTimer = setInterval(() => {
    if (state.view !== 'multiroom') { stopMultiroomLive(); return; }
    refreshZoneLive();
  }, 5000);
}
export function stopMultiroomLive() {
  if (liveTimer) { clearInterval(liveTimer); liveTimer = null; }
}

// multiroomStrBoxes is the speakers the editors work on: STR speakers with an
// address and an id (the live-zone map is keyed by deviceID). The press
// handlers read it at the moment of the press, not from the paint: the minute
// refresh replaces state.boxes without repainting this view, so a list kept
// from the paint can be a whole outage old (#1741).
export function multiroomStrBoxes() {
  return strZoneBoxes(state.boxes);
}

// zoneFormBusy is true while a group create is on its way. The Create button
// is disabled for that time, and a second press is ignored.
let zoneFormBusy = false;

// clearZoneNoteOnEdit drops the last group note when the user changes the
// selection: whatever it said was about the selection before. Left standing,
// a "Tap at least one other speaker" from a press during the outage (the
// ticks had just been dropped as offline) was still on screen after three
// speakers were ticked, and read as the answer to the next press, which went
// on to create the group (#1741). Not while a create is on its way: its
// "loading" note is the current one.
export function clearZoneNoteOnEdit() {
  if (zoneFormBusy || !state.zoneMsg) return;
  setZoneMsg('', { transient: false });
}

// renderMultiroom paints the Multi-Room view. fetchLive triggers a non-blocking
// parallel poll of every speaker's live zone after paint (skipped on repaints).
export function renderMultiroom(fetchLive) {
  const root = $('view-multiroom');
  if (!root) return;
  // Require deviceID too: the live-zone map is keyed by deviceID, so a box
  // without one (very early discovery) would key an entry under undefined and
  // collide with the music-tab group frames that share state.zoneLive.
  const strBoxes = multiroomStrBoxes();
  const enough = strBoxes.length >= 2;
  if (!state.zoneLive) state.zoneLive = {};
  if (!state.zoneSlaves) state.zoneSlaves = {};
  // The MAIN star follows the LIVE leader on every repaint, not only when
  // nothing was selected yet. Guarding this on "zoneMaster unset" left the
  // Multiroom screen on its stale default while a group led by another
  // speaker played, so it named a different main speaker than the music tab
  // (field re-test on v0.9.50, 2026-08-19: the display-loss half was healed,
  // this half persisted, reproduced with both group directions). The one
  // thing that may override the live leader is the USER's own hand-pick: it
  // is the pending choice for the next group and must not be snatched away
  // by the poll, so it pins until it either became the live leader or every
  // group is gone.
  const liveNow = liveZoneMaster(strBoxes);
  const anyLive = strBoxes.some(b => zoneMasterOf(b.deviceID, state.zoneLive));
  if (state.zoneMasterPicked && (!anyLive || (liveNow && liveNow.deviceID === state.zoneMaster))) {
    state.zoneMasterPicked = false;
  }
  if (liveNow && !state.zoneMasterPicked) {
    state.zoneMaster = liveNow.deviceID;
  }
  // The halves of a live stereo pair are worked out BEFORE the master default
  // (#882): a pair can JOIN a group but never LEAD one (#792, a zone on a pair
  // master never starts the audio), so neither the default nor a stale
  // selection may name a pair half as the main speaker. The default once
  // picked strBoxes[0], a pair half; the agent refused, and the refusal landed
  // as a note the user could not act on from this screen.
  //
  // zoneBoxes are the speakers that can LEAD (the star, "make main"):
  // never a pair half. memberBoxes are the cards the grid offers as members:
  // those plus ONE card per pair, its pair master's, named after the pair. The
  // Bose app forms a pair into a group exactly so, by its pair master alone,
  // and it plays (a SoundTouch 30 leading a pair of SoundTouch 10s, field
  // bundle 2026-11-15). The pair's other half has no card: on its own it
  // served two masters and played out of step with its pair (#792).
  const groupablePairIDs = new Set(
    stereoPairsOf(state.zoneLive).flatMap(pp => (pp.members || []).map(m => String(m.deviceID || '').toUpperCase())));
  const inPair = (b) => groupablePairIDs.has(String((b && b.deviceID) || '').toUpperCase()) || inAnyStereoPair(b, state.zoneLive);
  const zoneBoxes = strBoxes.filter(b => !inPair(b));
  const memberBoxes = strBoxes.filter(b => !inPair(b) || isPairMaster(b, state.zoneLive, strBoxes));
  for (const id of Object.keys(state.zoneSlaves)) {
    if (strBoxes.some(b => b.deviceID === id && inPair(b) && !isPairMaster(b, state.zoneLive, strBoxes))) delete state.zoneSlaves[id];
  }
  if (inPair(strBoxes.find(b => b.deviceID === state.zoneMaster))) delete state.zoneSlaves[state.zoneMaster];
  // An offline speaker cannot join a group: a tick made while it was still
  // answering is dropped the moment the list marks it offline, so it is
  // neither sent nor named in the "keep permanently" help.
  dropOfflineMembers(state.zoneSlaves, strBoxes);
  // Without a live group, a star the user did not hand-pick is a default and
  // is re-derived on every repaint, so it settles on the stored permanent
  // group's main speaker once the zone answers arrive instead of keeping the
  // first-card default from the very first paint (or a leader that has since
  // gone idle). A hand-pick (zoneMasterHandPick) keeps winning.
  const autoStar = !liveNow && state.zoneMaster !== state.zoneMasterHandPick;
  if (autoStar || !state.zoneMaster || !zoneBoxes.some(b => b.deviceID === state.zoneMaster)) {
    // No live group and nothing valid selected: default to the stored
    // permanent group's main speaker, else the first groupable speaker. liveZoneMaster returns the box OBJECT; zoneMaster
    // holds a deviceID string everywhere else (card badges compare,
    // doFormZone looks it up). Assigning the object (v0.9.48) made every
    // comparison false: no card ever showed MAIN and forming silently
    // no-oped on fleets with a live zone answer.
    //
    // A default never lands on a speaker the app cannot reach while another
    // one answers: it would carry the star into a create that fails for sure
    // (#1741). A hand-pick is left alone; the Create button says why it waits.
    const starPool = zoneBoxes.filter(b => !boxUnreachable(b));
    state.zoneMaster = (liveNow && !inPair(liveNow) && liveNow.deviceID) || defaultZoneMasterID(state.zoneLive, strBoxes, starPool.length ? starPool : zoneBoxes);
  }
  const anyOutdated = strBoxes.some(b => deps.boxNeedsUpdate(b));

  const intro =
    `<div class="zone-intro">` +
    `<h2>${escapeHtml(t('multiroom.heading'))}</h2>` +
    `<p>${escapeHtml(t('multiroom.intro1'))}</p></div>`;

  // The live groups and stereo pairs, framed in the exact colours the speaker
  // picker on the Music tab uses (groupColorMap is the shared scheme), so an
  // existing group reads the same on both pages (Jens 2026-08-30). Read-only
  // status; the controls below are what change it. colorMap is also used to tint
  // the stereo channel cards, so this is computed once here.
  const colorMap = groupColorMap(state.zoneLive, strBoxes);
  const livePairsTop = stereoPairsOf(state.zoneLive);
  const pairForMasterKey = (mk) => livePairsTop.find(p => {
    const bxs = pairMemberBoxes(p, strBoxes).map(x => x.box).filter(Boolean);
    const mb = bxs.find(b => (b.deviceID || '').toUpperCase() === (p.master || '').toUpperCase()) || bxs[0] || null;
    return mb && (mb.deviceID || '').toUpperCase() === mk;
  }) || null;
  // A pair that is a MEMBER of a group has no frame key of its own (its halves
  // belong to the group, zoneOrPairMaster), but it is still a pair the user
  // may want to change or undo: it keeps its own frame, after the groups, in
  // the colour of the group it joined. Without it the pair vanished from the
  // UI 2.0 "Stereo pairs" section while it played in a group.
  const memberPairKeys = livePairsTop
    .map(p => pairMasterBox(p, strBoxes))
    .filter(pm => pm && zoneMasterOf(pm.deviceID, state.zoneLive) && !colorMap[up(pm.deviceID)])
    .map(pm => up(pm.deviceID));
  const frameColor = (mk) => colorMap[mk]
    || colorMap[zoneMasterOf((strBoxes.find(b => up(b.deviceID) === mk) || {}).deviceID, state.zoneLive)] || 1;
  const frameKeys = [...Object.keys(colorMap).sort(), ...memberPairKeys.filter(k => !colorMap[k])];
  // Permanent groups that are stored but not live right now: the main speaker
  // reports them under `remembered` with `permanent` set. They get a dashed
  // frame of their own, so the user sees the group exists and can remove it
  // with the same x as a live one.
  const storedGroups = storedPermanentGroupsOf(state.zoneLive, strBoxes)
    .filter(g => !colorMap[g.masterKey]);
  const storedFramesHtml = storedGroups.map(g => {
    const xTip = t('multiroom.forgetPermanentTip');
    const xBtn = `<button class="box-group-x" data-dissolve="${escapeAttr(g.masterKey)}" data-dissolve-kind="stored" title="${escapeAttr(xTip)}" aria-label="${escapeAttr(xTip)}">&times;</button>`;
    const label = zoneLabel(g.masterBox);
    // The main speaker's chip carries the same star as on a live frame, and
    // the note names it: a stored group listed its speakers as equals, so
    // nothing said which one the group forms from, nor that a play on any
    // OTHER member does not form it (Jens, 2026-09-07).
    const masterMark = `<span class="box-group-master" title="${escapeAttr(t('multiroom.groupMasterTitle'))}">&#9733; ${escapeHtml(t('multiroom.mainBadge'))}</span>`;
    // The main speaker deliberately has no x of its own: taking IT out is
    // deleting the group, which is what the frame's x above already does.
    const memberX = (ip, name) => ip
      ? `<button class="zone-chip-x" data-gkill="${escapeAttr(g.masterKey)}" data-gkill-ip="${escapeAttr(ip)}"` +
        ` title="${escapeAttr(t('multiroom.removeMemberTip', { name }))}"` +
        ` aria-label="${escapeAttr(t('multiroom.removeMemberTip', { name }))}">&times;</button>`
      : '';
    const chips = (g.masterBox ? `<span class="zone-frame-chip">${masterMark}${escapeHtml(label)}</span>` : '') +
      g.members.filter(m => m.box).map(m =>
        `<span class="zone-frame-chip">${escapeHtml(unitLabel(m.box))}${memberX(m.box.host || m.ip, unitLabel(m.box))}</span>`).join('') +
      g.members.filter(m => !m.box).map(m =>
        `<span class="zone-frame-chip">${escapeHtml(m.name || m.ip)}${memberX(m.ip, m.name || m.ip)}</span>`).join('');
    return `<div class="box-group box-group-stored">` + xBtn +
      `<span class="box-group-label" title="${escapeAttr(t('speaker.groupLabelTitle', { name: label }))}">${GROUP_ICON} ${escapeHtml(label)}</span>` +
      chips + `<span class="zone-frame-note">${escapeHtml(t('multiroom.storedPermanentNote', { master: label }))}</span></div>`;
  }).join('');
  const liveFramesHtml = (frameKeys.length || storedGroups.length)
    ? `<div class="zone-frames">` + frameKeys.map(mk => {
        const members = memberPairKeys.includes(mk)
          ? pairMemberBoxes(pairForMasterKey(mk), strBoxes).map(x => x.box).filter(Boolean)
          : strBoxes
          .filter(b => zoneOrPairMaster(b, state.zoneLive, strBoxes) === mk)
          .sort((a, b) => (((b.deviceID || '').toUpperCase() === mk ? 1 : 0) - ((a.deviceID || '').toUpperCase() === mk ? 1 : 0)));
        const pair = pairForMasterKey(mk);
        // NOT a plain deviceID lookup: the master key comes from the speakers'
        // own zone documents, so it names the master by the identity the
        // SPEAKER answers with, and the app's record for that speaker can carry
        // a different one (three single-chip SoundTouch 10s did, field bundle
        // 2026-09-07). The lookup then missed and the frame printed the raw hex
        // key as its name. masterBoxForKey asks by address and by group shape
        // as well, and answers null rather than guessing.
        const masterBox = masterBoxForKey(mk, state.zoneLive, strBoxes);
        // A raw ID is never a label: it tells the user nothing and reads like a
        // fault. With no name to show, the generic word for a group is honest.
        const label = pair
          ? (pairDisplayName(pair, () => renderMultiroom(false)) || t('multiroom.stereoHeading'))
          : (masterBox ? zoneLabel(masterBox) : t('multiroom.groupLabelPrefix'));
        // The main speaker's chip is named as such, and a permanent group
        // says so on its frame (Jens, 2026-09-06: neither could be told
        // apart from a temporary group or a plain member).
        const permanent = !pair && masterBox && !!(((state.zoneLive || {})[masterBox.deviceID] || {}).permanent);
        const permBadge = permanent
          ? ` <span class="box-group-perm" title="${escapeAttr(t('speaker.permanentTitle'))}">&#128257; ${escapeHtml(t('speaker.permanentBadge'))}</span>`
          : '';
        // A stereo pair that is a member of this group is ONE chip, named
        // after the pair: both halves belong to the group (zoneOrPairMaster),
        // and listing them as two speakers, or the pair master alone under its
        // own name, read as a group of separate speakers.
        const pairChipsDone = new Set();
        const chips = members.map(b => {
          // Compared by HOST, not by deviceID: the ID is the untrustworthy
          // field here (see masterBoxForKey), and wherever it disagrees the
          // star sat on no chip at all, so the frame showed a group with no
          // main speaker in it.
          const isMaster = !pair && !!masterBox && b.host === masterBox.host;
          const mark = isMaster ? `<span class="box-group-master" title="${escapeAttr(t('multiroom.groupMasterTitle'))}">&#9733; ${escapeHtml(t('multiroom.mainBadge'))}</span>` : '';
          const memberPair = !pair && !isMaster ? pairOfBox(b, state.zoneLive) : null;
          if (memberPair) {
            const k = stereoPairKey(memberPair) || memberPair.id || b.host;
            if (pairChipsDone.has(k)) return '';
            pairChipsDone.add(k);
            return `<span class="zone-frame-chip zone-frame-chip-pair" title="${escapeAttr(t('speaker.stereoPairTitle'))}">${STEREO_ICON} ${escapeHtml(unitLabel(b))}</span>`;
          }
          return `<span class="zone-frame-chip">${mark}${escapeHtml(zoneLabel(b))}</span>`;
        }).join('') + (permanent ? notJoinedChips(((state.zoneLive || {})[masterBox.deviceID] || {}).notJoined, strBoxes) : '');
        // A dismiss control per frame: the honest place to take THIS group apart,
        // where the user is looking at it, instead of the one shared Ungroup
        // button that could only reach whichever group liveZoneMaster happened to
        // pick (asked for by Jens; audit finding). A pair frame undoes the pair,
        // a group frame dissolves the group.
        const xTip = pair ? t('multiroom.undoPairTip') : t('multiroom.dissolveGroupTip');
        const xBtn = `<button class="box-group-x" data-dissolve="${escapeAttr(mk)}" data-dissolve-kind="${pair ? 'pair' : 'zone'}" title="${escapeAttr(xTip)}" aria-label="${escapeAttr(xTip)}">&times;</button>`;
        // #775: mark a pair with the two-speaker icon and show the user's own
        // name as-is, instead of prepending the word "Stereo" to it. Matches how
        // the music tab already labels the same frame (main.js groupLabel).
        const frameIcon = pair ? STEREO_ICON : GROUP_ICON;
        const frameTip = pair ? t('speaker.stereoPairTitle') : t('speaker.groupLabelTitle', { name: label });
        return `<div class="box-group box-group-c${frameColor(mk)}">` + xBtn +
          `<span class="box-group-label" title="${escapeAttr(frameTip)}">${frameIcon} ${escapeHtml(label)}${permBadge}</span>` +
          chips + `</div>`;
      }).join('') + storedFramesHtml + `</div>`
    : '';

  const topbar = `<div class="zone-topbar"><button id="zoneRefresh" class="btn btn-mini">${escapeHtml(t('common.refresh'))}</button></div>`;
  const previewNote = enough ? '' :
    `<div class="setup-warn small" style="margin-bottom:10px">${escapeHtml(t('multiroom.previewNote'))}</div>`;
  const updateWarn = anyOutdated ?
    `<div class="setup-warn small" style="margin-bottom:10px">${escapeHtml(t('multiroom.updateWarn'))}</div>` : '';

  // Per-card live status from the last parallel fetch. EVERY card gets this
  // row, always. It used to be dropped entirely for a speaker that had not
  // answered the poll, so those cards were one line shorter than the rest: the
  // grid then had cards of two different heights and the second row of cards
  // started at a ragged edge. A missing answer is also the one state a user
  // most needs told, and silence was the worst way to tell it, because a card
  // with no status line looks exactly like a card whose status is still
  // loading.
  //
  // Three states, and they are what the speaker itself reports: it leads a
  // group, it follows one, or it is on its own. A speaker with no entry in the
  // map has told us nothing (never answered, or its last answer aged out of
  // the carry window in groups.js), so it is reported as not answering rather
  // than quietly counted as standalone.
  const liveLine = (b) => {
    const zl = state.zoneLive[b.deviceID];
    if (zl === undefined) {
      return `<div class="zone-live">&#9675; ${escapeHtml(t('multiroom.liveNoAnswer'))}</div>`;
    }
    const m = zoneMasterOf(b.deviceID, state.zoneLive);
    if (m) {
      const isLead = m === (b.deviceID || '').toUpperCase();
      const txt = isLead ? t('multiroom.liveLeading', { names: groupFollowerNames(zl.members, state.boxes, b.deviceID, getLocale()) }) : t('multiroom.liveInGroup');
      return `<div class="zone-live in">&#9679; ${escapeHtml(txt)}</div>`;
    }
    return `<div class="zone-live">&#9675; ${escapeHtml(t('multiroom.liveStandalone'))}</div>`;
  };

  // The speaker's shape left of its name (speakericon.js); a pair's card
  // shows both halves side by side, which says "stereo pair" on its own.
  const pairModels = (unit) => {
    const halves = pairMemberBoxes(pairOfBox(unit, state.zoneLive), strBoxes);
    return halves.length >= 2 ? halves.map(x => (x.box ? x.box.model : unit.model) || '') : [unit.model, unit.model];
  };

  // A live stereo pair is ONE card in the grid (memberBoxes): it joins as a
  // unit, by its pair master. Enrolling its other half on its own serves two
  // masters and plays out of sync with its own pair, and a zone stacked on
  // the pair's master never starts the firmware's audio distribution
  // (log-proven, 12-speaker household 2026-08-30), so the pair's card can be
  // ticked and never made the main speaker. groupablePairIDs / zoneBoxes are
  // computed above the master default, so the default can never land on a
  // pair half (#882).
  const cards = memberBoxes.length
    ? memberBoxes.map(b => {
        // A stereo pair's card: it joins as one member and cannot be the main
        // speaker, so it carries the reason where "make main" sits on the
        // others, and its name is the pair's.
        const pairCard = inPair(b);
        const isMaster = !pairCard && b.deviceID === state.zoneMaster;
        // An offline speaker (the list's own offline mark) is shown so the
        // grid matches the speaker list, but it is not a member or main
        // candidate: it is marked disabled with the reason in place of the
        // "make main" control, and a click on it does nothing.
        //
        // "Offline" here is everything the app knows it cannot reach: the
        // grey offline tile, and a speaker that missed the latest refresh but
        // keeps its tile through the reboot grace (#1741). The main speaker
        // keeps its star but carries the same note, so the disabled Create
        // button below has its reason in place.
        const unreachable = boxUnreachable(b);
        const offline = !isMaster && unreachable;
        const selected = !isMaster && !offline && !!state.zoneSlaves[b.deviceID];
        const outdated = deps.boxNeedsUpdate(b);
        const model = (b.model && b.model !== 'SoundTouch')
          ? `<span class="box-model">${escapeHtml(b.model)}</span>` : '';
        const offlineWhy = unreachable ? t(b.offline ? 'multiroom.offlineNotSelectable' : 'multiroom.notReachableNotSelectable') : '';
        const foot = isMaster
          ? `<span class="zone-badge">${escapeHtml(t('multiroom.mainBadge'))}</span>`
            + (unreachable ? ` <span class="zone-offline-note">${escapeHtml(offlineWhy)}</span>` : '')
          : offline
            ? `<span class="zone-offline-note">${escapeHtml(offlineWhy)}</span>`
            : pairCard
              ? `<span class="zone-pair-note">${escapeHtml(t('multiroom.pairJoinOnly'))}</span>`
              : `<button class="zone-makemain" data-id="${escapeAttr(b.deviceID)}">${escapeHtml(t('multiroom.makeMain'))}</button>`;
        // A BUTTON, not a span. It looked exactly like the button beside it and
        // did nothing, and the click fell through to the card, which selected
        // the outdated speaker for the group anyway: the control did the
        // opposite of what it said.
        const upd = outdated && !offline ? `<button class="zone-update-badge" data-update-id="${escapeAttr(b.deviceID)}">${escapeHtml(t('multiroom.updateFirst'))}</button>` : '';
        const offAttrs = offline ? ` aria-disabled="true" title="${escapeAttr(offlineWhy)}"` : '';
        return `<div class="zone-card${isMaster ? ' master' : ''}${selected ? ' selected' : ''}${outdated ? ' outdated' : ''}${offline ? ' offline' : ''}${pairCard ? ' pair' : ''}" data-id="${escapeAttr(b.deviceID)}"${pairCard ? ` data-unit-name="${escapeAttr(unitLabel(b))}"` : ''} role="button" tabindex="0"${offAttrs}>
            <span class="zone-card-tick">${selected ? '&#10003;' : (isMaster ? '&#9733;' : '')}</span>
            <div class="zone-card-name">${speakerIconHTML(pairCard ? pairModels(b) : b.model)}${escapeHtml(pairCard ? unitLabel(b) : zoneLabel(b))} ${model}</div>
            <small class="zone-card-host">${escapeHtml(b.host)}</small>
            ${liveLine(b)}
            <div class="zone-card-foot">${foot}${upd}</div>
          </div>`;
      }).join('')
    : `<div class="muted">${escapeHtml(t('multiroom.noSpeaker'))}</div>`;
  const dis = enough ? '' : ' disabled';
  // Create group waits, with its reason beside it, while the speakers it
  // would need cannot be reached, and while a create is already on its way
  // (a second press would send the same group twice, #1741).
  const zoneMasterBox = zoneBoxes.find(b => b.deviceID === state.zoneMaster) || null;
  const createBlock = enough ? groupCreateBlock(zoneMasterBox, memberBoxes, zoneLabel) : null;
  const createDis = (!enough || createBlock || zoneFormBusy) ? ' disabled' : '';
  const createWhy = createBlock
    ? `<div class="setup-warn small zone-create-why">${escapeHtml(t(createBlock.key, createBlock.params))}</div>`
    : '';

  // A CineMate among the picked speakers or as their main one, or in a group
  // formed a moment ago, a saved one started below included (consolehint.js).
  const pickedBoxes = memberBoxes.filter(b => b.deviceID !== state.zoneMaster && state.zoneSlaves[b.deviceID]);
  const consoleHint = consoleHintDue([zoneMasterBox, ...pickedBoxes])
    ? `<div class="zone-console-note muted small">${escapeHtml(t('group.consoleHint'))}</div>`
    : '';

  // Summary line: the group that is LIVE on the speakers, not the group the
  // card selection would make. It used to read state.zoneMaster only, which is
  // the star the user last tapped and defaults to the first speaker in the
  // list, so with the star on a speaker that is on its own the line announced
  // "no group right now" while another speaker was leading two others right
  // there in the same grid. Undoing a stereo pair was taught the same lesson
  // (doDissolveStereo below): what is true is what the speakers report, not
  // what the picker points at.
  const masterBox = liveZoneMaster(strBoxes);
  // "No group" is a claim about the speakers, so it needs both to be earned:
  // at least one speaker must have answered (before that the app knows
  // nothing), and none of them may be reporting a master. The second half
  // covers a group led by a speaker this PC has not discovered: there is no
  // name to put in the line, but the group is real and denying it would
  // contradict the cards, which say "in a group" for its members.
  const anyAnswered = strBoxes.some(b => state.zoneLive[b.deviceID] !== undefined);
  const anyGrouped = strBoxes.some(b => zoneMasterOf(b.deviceID, state.zoneLive));
  let currentHtml = '';
  if (masterBox) {
    // groupMembersOf unions the master's own member list with the followers'
    // self-reports, so a member whose master missed a poll (or the other way
    // round) still shows up by name instead of dropping out of the line.
    const names = groupMembersOf(masterBox, state.zoneLive, strBoxes)
      .map(m => m.box ? unitLabel(m.box) : (m.ip || m.deviceID));
    currentHtml = `<b>${escapeHtml(t('multiroom.currentZone'))}:</b> ` +
      escapeHtml(zoneLabel(masterBox) + (names.length ? ' + ' + names.join(', ') : ''));
  } else if (anyAnswered && !anyGrouped) {
    currentHtml = escapeHtml(t('multiroom.noZone'));
  }

  // Stereo pair (scaffold). Bose stereo pairing is a SoundTouch 10 feature, so
  // only ST10s are offered as candidates (matches the "needs two SoundTouch 10"
  // copy). \b10\b matches "SoundTouch 10" but not 20/30/300/Portable.
  //
  // Minus the speakers that belong to a saved permanent group: a speaker keeps
  // ONE zone document, so pairing one of them replaces the group with the pair
  // and the group is gone for good. The group is invisible to every live check
  // while its main speaker is idle (storedGroupHostsOf), which is exactly when
  // the picker used to offer its members as if they were free.
  //
  // A speaker that is half of a LIVE pair is never fenced off (pairBlockedHosts
  // subtracts those): the pair is what its document already holds, and taking
  // it out of the dropdowns would take away the only place it can be renamed or
  // undone.
  const storedGroupHosts = pairBlockedHosts(state.zoneLive, strBoxes);
  const pairCands = strBoxes.filter(b => /\b10\b/.test(b.model || '') && !storedGroupHosts.has(b.host));
  const pairInGroupCount = strBoxes.filter(b => /\b10\b/.test(b.model || '') && storedGroupHosts.has(b.host)).length;
  const canPair = pairCands.length >= 2;
  // WHY the picker is empty, which is a different question from whether it is.
  // The blanket "needs two SoundTouch 10" was shown to an owner of six of them,
  // all fenced off because they belong to saved permanent groups, and the only
  // conclusion left to him was that STR was broken (#938). Count the ST10s that
  // exist before the fence, so the note can name the real reason.
  const st10s = strBoxes.filter(b2 => /\b10\b/.test(b2.model || ''));
  const fencedByGroup = st10s.length >= 2 && pairCands.length < 2;
  // Which two speakers the dropdowns show, in order of trust: the pair that is
  // actually live on the speakers, then what the user last picked, then the
  // first two candidates. The last one used to be the ONLY rule, so with three
  // SoundTouch 10s the controls sat on two speakers that were not the paired
  // ones and every repaint put them back there ("die Lautsprecherauswahl
  // springt immer auf den nicht gepaarten Lautsprecher", field 2026-08-04).
  const livePairs = stereoPairsOf(state.zoneLive);
  // Which two speakers the dropdowns show: a still-valid USER pick wins per
  // slot, the first live pair only fills what the user has not chosen (the
  // 2026-08-04 "sit on a real pair by default" behaviour, first paint has no
  // remembered pick), and the first candidates are the last resort. The old
  // order put the live pair FIRST, which reverted every dropdown change on
  // the spot: the untouched second select still matched the existing pair,
  // the whole pair snapped back in, and forming a NEW pair while any pair
  // existed was impossible (field report 2026-08-29). Reaching a second
  // existing pair by picking one of its members (the 1e0eb40 intent) now
  // lives in the onchange handlers below, keyed on the FRESH pick alone.
  const liveBoxes = pairMemberBoxes(livePairs[0] || null, strBoxes).map(x => x.box).filter(Boolean);
  const pairPick = stereoSelectionPick({
    left: state.stereoLeft,
    right: state.stereoRight,
    liveIDs: liveBoxes.map(b => b.deviceID),
    candIDs: pairCands.map(b => b.deviceID),
  });
  state.stereoLeft = pairPick[0];
  state.stereoRight = pairPick[1];
  // The pair the dropdowns describe: the live pair whose members match the L/R
  // selection (stereoPairKey normalizes case+order). null while forming a NEW
  // pair, so the rename/dissolve controls never act on the wrong existing pair.
  const formingPair = livePairFor(livePairs, pairPick[0], pairPick[1]);
  const pairOpts = (sel) => pairCands
    .map(b => `<option value="${escapeAttr(b.deviceID)}"${b.deviceID === pairPick[sel] ? ' selected' : ''}>${escapeHtml(zoneLabel(b))}</option>`)
    .join('') || `<option>${escapeHtml(t('multiroom.noSpeaker'))}</option>`;
  const pairDis = canPair ? '' : ' disabled';
  // Say whether a pair exists at all. Until now the section gave no sign
  // either way, so a user could not tell a dissolve that did nothing from one
  // that worked.
  const pairStatus = (formingPair
    ? `<div class="muted small">${escapeHtml(t('multiroom.stereoCurrent', {
        names: pairMemberBoxes(formingPair, strBoxes)
          .map(x => x.box ? zoneLabel(x.box) : (x.member.ip || x.member.deviceID)).join(' + '),
      }))}</div>`
    : `<div class="muted small">${escapeHtml(t('multiroom.stereoNoPair'))}</div>`)
    // Say why a speaker the user can see is not in the dropdowns. Left unsaid,
    // a missing speaker reads as a bug rather than as the group protecting
    // itself.
    + (pairInGroupCount > 0 ? `<div class="muted small">${escapeHtml(t('multiroom.groupNotPairable'))}</div>` : '');

  // The pair's own display name, kept app-side (stereoNames.js). Prefilled from
  // the store for the SELECTED pair; the async lookup repaints once it lands.
  // Also for two speakers that are not paired right now: the store is keyed on
  // the two members, so a pair that is undone and formed again starts with its
  // old name in the field instead of an empty one (#1077, issue 5).
  const pickedPair = { members: [{ deviceID: pairPick[0] }, { deviceID: pairPick[1] }] };
  //
  // Two speakers that are not a pair yet and have no stored name start with
  // the name typed last, for these two or else at all (#1683). Undoing a pair
  // forgets its stored name (#1579), so without this the field was empty every
  // time a pair was formed again. A pair that exists keeps showing its own
  // name, or the empty field when it carries only the default.
  const knownName = pairDisplayName(formingPair || pickedPair, () => renderMultiroom(false)) || '';
  const pickedTwo = !!(pairPick[0] && pairPick[1] && pairPick[0] !== pairPick[1]);
  const pairName = knownName || (!formingPair && pickedTwo ? rememberedPairName(pickedPair) : '');

  // Two channel cards that show the picked speakers by name and fill in with the
  // --brand highlight the moment the selected pair is actually live (Jens
  // 2026-08-30). They mirror the dropdowns below, so the pair reads at a glance:
  // "Living room is Left, Kitchen is Right", lit up when the pair exists.
  const stereoBoxById = (id) => strBoxes.find(b => (b.deviceID || '').toUpperCase() === String(id || '').toUpperCase());
  const stereoChannelCard = (ch, roleLabel, box) => {
    const nm = box ? zoneLabel(box) : '—';
    return `<div class="stereo-card${formingPair ? ' on' : ''}">` +
      `<span class="stereo-card-ch">${ch}</span>` +
      `<span class="stereo-card-label">${escapeHtml(roleLabel)}</span>` +
      `<span class="stereo-card-name${box ? '' : ' empty'}">${escapeHtml(nm)}</span></div>`;
  };
  const stereoCardsHtml = canPair
    ? `<div class="stereo-cards">` +
        stereoChannelCard('L', t('multiroom.stereoLeft'), stereoBoxById(pairPick[0])) +
        stereoChannelCard('R', t('multiroom.stereoRight'), stereoBoxById(pairPick[1])) +
      `</div>`
    : '';

  // The "keep permanently" help is written for the group the user is building
  // right now (Jens 2026-08-30): it names the chosen main speaker and the
  // members currently ticked, so it reads as "press a preset on Wohnzimmer and
  // Kueche + Buero come along", not an abstract rule. Falls back to naming just
  // the main speaker until members are picked, and to the generic line if there
  // is no main yet.
  const permMasterBox = strBoxes.find(b => b.deviceID === state.zoneMaster);
  const permMasterName = permMasterBox ? zoneLabel(permMasterBox) : '';
  const permMemberNames = memberBoxes
    .filter(b => b.deviceID !== state.zoneMaster && state.zoneSlaves && state.zoneSlaves[b.deviceID])
    .map(b => unitLabel(b));
  const permanentHelpText = permMasterName
    ? (permMemberNames.length
        ? t('multiroom.permanentHelpConcrete', { master: permMasterName, members: permMemberNames.join(', ') })
        : t('multiroom.permanentHelpMasterOnly', { master: permMasterName }))
    : t('multiroom.permanentHelp');

  // The pair's balance is shown here, where the pair is made and undone, because
  // that is where people were looking for it (#70 asked twice). It stays a
  // READ-OUT here and the control lives in Speaker settings, next to the volume:
  // one slider in one place, and this page paints a card grid that a live
  // control would have to be kept in step with on every repaint.
  //
  // It was read-only everywhere until 2026-09-10, and an owner reported exactly
  // that: "steht neben dem Lautstaerkeregler und hat auch keinen Effekt"
  // (2026-08-09). The write hung the firmware's HTTP endpoint every time, and
  // the missing piece was the interface: Bose's own client sends it on the
  // speaker's WebSocket (gesellix, #70). So this line now says where to change
  // it instead of sending people to the Bose app.
  const fpMaster = formingPair ? String(formingPair.master || '').toUpperCase() : '';
  const showBal = !!(formingPair && pairBalanceText && fpMaster === pairBalanceMaster);
  const pairBalance = formingPair
    ? `<div class="muted small" id="pairBalance"${showBal ? '' : ' hidden'}>${showBal ? escapeHtml(pairBalanceText) : ''}</div>`
    : '';

  // Group keys (#863): painted from the cached document of the chosen remote
  // speaker; the fetch runs after paint (see the end of this function).
  const groupKeysHtml = renderGroupKeysSection(strBoxes);

  // A speaker stuck as half of a pair that no longer exists does not play at
  // all, so this goes first: it explains every other symptom on the page.
  const staleList = state.staleStereo || [];
  const staleHtml = staleList.map((f, i) =>
    `<div class="setup-warn stale-stereo">${escapeHtml(staleNoticeText(f, t))}
       <button class="btn btn-mini stale-stereo-fix" data-stale="${i}">${escapeHtml(t('stereoStale.fixBtn'))}</button></div>`).join('');

  const hookCtx = renderHooks && renderHooks.before ? renderHooks.before(root) : null;
  root.innerHTML = intro + staleHtml + liveFramesHtml + topbar + previewNote + updateWarn +
    `<div class="zone-pick-hint muted small">${escapeHtml(t('multiroom.pickHint'))}</div>
     <div class="zone-cards">${cards}</div>
     ${pairBalance}
     <div class="zone-controls">
       <label class="zone-permanent-card${state.zonePermanent ? ' on' : ''}">
         <input type="checkbox" id="zonePermanent"${state.zonePermanent ? ' checked' : ''}/>
         <span class="zone-permanent-body">
           <span class="zone-permanent-title"><span class="zone-permanent-icon" aria-hidden="true">&#128257;</span>${escapeHtml(t('multiroom.permanentLabel'))}<span class="str-badge" title="${escapeAttr(t('common.strOnlyHint'))}">${escapeHtml(t('common.strOnly'))}</span></span>
           <span class="muted small">${escapeHtml(permanentHelpText)}</span>
           <span class="muted small" id="zonePermanentHint"${state.zonePermanent ? '' : ' hidden'}>${escapeHtml(t('multiroom.permanentApplyHint'))}</span>
         </span>
       </label>
       <div class="zone-name-note muted small">${escapeHtml(t('multiroom.groupNameNote'))}</div>
       ${consoleHint}
       <div class="zone-actions">
         <button id="zoneCreate" class="btn"${createDis}>${escapeHtml(t(state.zonePermanent ? 'multiroom.createPermanentBtn' : 'multiroom.createBtn'))}</button>
         <button id="zoneUngroup" class="btn btn-mini"${dis}>${escapeHtml(t('multiroom.ungroupBtn'))}</button>
       </div>
       ${createWhy}
       <div id="zoneResult">${state.zoneMsg || ''}</div>
       <div id="zoneCurrent" class="muted small" style="margin-top:10px">${currentHtml}</div>
     </div>

     <div class="zone-controls" style="margin-top:22px;border-top:1px solid var(--c-border);padding-top:16px">

       <b>${escapeHtml(t('multiroom.stereoHeading'))}</b>
       <div class="muted small">${escapeHtml(t('multiroom.stereoNote'))}</div>
       ${canPair ? '' : `<div class="setup-warn small">${escapeHtml(t(fencedByGroup ? 'multiroom.stereoBlockedByGroup' : 'multiroom.stereoNeedTwo'))}</div>`}
       ${canPair ? pairStatus : ''}
       ${stereoCardsHtml}
       <label class="zone-field"><span>${escapeHtml(t('multiroom.stereoLeft'))}</span>
         <select id="stereoLeft"${pairDis}>${pairOpts(0)}</select></label>
       <label class="zone-field"><span>${escapeHtml(t('multiroom.stereoRight'))}</span>
         <select id="stereoRight"${pairDis}>${pairOpts(1)}</select></label>
       <label class="zone-field"><span>${escapeHtml(t('multiroom.stereoName'))}</span>
         <input id="stereoName" type="text" maxlength="40" placeholder="${escapeAttr(t('multiroom.stereoNamePlaceholder'))}" value="${escapeAttr(state.stereoName != null ? state.stereoName : pairName)}"${pairDis}></label>
       <div class="zone-actions">
         <button id="stereoCreate" class="btn"${pairDis}>${escapeHtml(t(formingPair ? 'multiroom.stereoUpdateBtn' : 'multiroom.stereoCreateBtn'))}</button>
         ${formingPair ? `<button id="stereoNameSave" class="btn btn-mini">${escapeHtml(t('multiroom.stereoNameSaveBtn'))}</button>` : ''}
         <button id="stereoDissolve" class="btn btn-mini"${pairDis}>${escapeHtml(t('multiroom.stereoDissolveBtn'))}</button>
       </div>
       <div id="stereoResult">${state.stereoMsg || ''}</div>
     </div>
     ${groupKeysHtml}`;

  // Read-only, filled after the markup exists, and only when a pair does. Skip
  // the async re-read entirely once the value is already cached for THIS pair
  // (showBal): the row is then rendered synchronously above at its full height,
  // so a post-paint readBoxBalance + el.hidden=false on every 5s repaint only
  // reflowed the "bottom half from the balance row down" for nothing (#840,
  // stereo-pair-only jitter). The read runs once, when the pair first appears or
  // its master changes; a genuine balance change still shows on the next entry.
  if (formingPair && !showBal) fillPairBalance(formingPair, strBoxes).catch(() => {});

  const refreshBtn = $('zoneRefresh');
  if (refreshBtn) refreshBtn.onclick = async () => {
    refreshBtn.disabled = true;
    try { await deps.discoverBoxes(); } catch {}
    gk.host = ''; // re-read the group keys too (a failed read is retried here)
    renderMultiroom(true);
  };

  // The x on a single member chip of a SAVED group: take that one speaker out
  // and leave the rest of the group standing. Separate from the frame x above,
  // which deletes the whole group.
  root.querySelectorAll('.zone-chip-x').forEach(x => {
    x.onclick = (e) => {
      e.stopPropagation();
      const mk = String(x.dataset.gkill || '').toUpperCase();
      const ip = String(x.dataset.gkillIp || '');
      const mb = masterBoxForKey(mk, state.zoneLive, strBoxes);
      if (!mb || !ip) {
        setZoneMsg(`<div class="setup-err">${escapeHtml(t('multiroom.dissolveIncomplete'))}</div>`, { transient: false });
        finishAction();
        return;
      }
      doRemoveGroupMemberAt(mb, ip);
    };
  });

  // Per-frame dismiss: dissolve exactly the group/pair whose frame carries the x.
  root.querySelectorAll('.box-group-x').forEach(x => {
    x.onclick = (e) => {
      e.stopPropagation();
      const mk = String(x.dataset.dissolve || '').toUpperCase();
      if (x.dataset.dissolveKind === 'stored') {
        // The x on a SAVED group's dashed frame. Its tooltip has promised
        // "delete this permanent group" in thirteen languages while doing the
        // same thing as the live frame's x, which by design leaves the saved
        // group alone. So the button could not do what it said, and with no
        // other control anywhere a saved group could not be removed from the
        // app at all: reported as "the multiroom connection cannot be
        // separated", with three dissolves in ninety seconds in the log (#119).
        const mb = masterBoxForKey(mk, state.zoneLive, strBoxes);
        if (!mb) {
          setZoneMsg(`<div class="setup-err">${escapeHtml(t('multiroom.dissolveIncomplete'))}</div>`, { transient: false });
          finishAction();
          return;
        }
        doForgetPermanentAt(mb);
      } else if (x.dataset.dissolveKind === 'pair') {
        const pair = stereoPairsOf(state.zoneLive).find(p =>
          String(p.master || '').toUpperCase() === mk ||
          (p.members || []).some(m => String((m && m.deviceID) || '').toUpperCase() === mk));
        doDissolveStereoPair(pair, strBoxes);
      } else {
        // Through the same resolver the frame's LABEL uses, so the x can never
        // aim at nothing while the frame carries a name (a plain deviceID
        // lookup missed wherever the app's record and the speaker's own answer
        // name the box differently, and doDissolveZoneAt(undefined) returned
        // without a word: the button did nothing, silently, every time it was
        // pressed).
        const mb = masterBoxForKey(mk, state.zoneLive, strBoxes);
        if (!mb) {
          setZoneMsg(`<div class="setup-err">${escapeHtml(t('multiroom.dissolveIncomplete'))}</div>`, { transient: false });
          finishAction();
          return;
        }
        doDissolveZoneAt(mb);
      }
    };
  });

  root.querySelectorAll('.stale-stereo-fix').forEach(btn => {
    btn.onclick = () => {
      const f = staleList[Number(btn.dataset.stale)];
      if (!f) return;
      // The same fan-out undo the pair frame's x uses: it asks every reachable
      // half, and the half that still holds the pair is the one that clears it.
      state.staleStereo = (state.staleStereo || []).filter(x => x !== f);
      doDissolveStereoPair(f.pair, strBoxes);
    };
  });

  // Card interactions: the "set as main" button promotes to master; a tap on
  // the rest of a non-master card toggles it in/out of the group. These repaint
  // only (no fetch) so toggling is instant.
  root.querySelectorAll('.zone-card').forEach(card => {
    card.onclick = (e) => {
      const up = e.target.closest('.zone-update-badge');
      if (up) {
        e.stopPropagation();
        const target = (deps.allBoxes ? deps.allBoxes() : []).find(b => b.deviceID === up.dataset.updateId)
          || strBoxes.find(b => b.deviceID === up.dataset.updateId);
        if (target && deps.openSpeakerSettings) deps.openSpeakerSettings(target);
        return;
      }
      const mk = e.target.closest('.zone-makemain');
      if (mk) {
        state.zoneMaster = mk.dataset.id;
        // A hand-pick pins the star against the live-leader tracking above,
        // so preparing the next group is not undone by the running one.
        state.zoneMasterPicked = true;
        // Remembered beyond the live-leader pin: while nothing is live the
        // star is otherwise re-derived (stored group's main speaker first).
        state.zoneMasterHandPick = mk.dataset.id;
        delete state.zoneSlaves[state.zoneMaster];
        clearZoneNoteOnEdit();
        renderMultiroom();
        return;
      }
      const id = card.dataset.id;
      if (!enough || id === state.zoneMaster || card.getAttribute('aria-disabled') === 'true') return;
      state.zoneSlaves[id] = !state.zoneSlaves[id];
      clearZoneNoteOnEdit();
      renderMultiroom();
    };
  });
  if (enough) {
    const perm = $('zonePermanent');
    if (perm) perm.onchange = () => {
      state.zonePermanent = perm.checked;
      const card = perm.closest('.zone-permanent-card');
      if (card) card.classList.toggle('on', perm.checked);
      // The tick alone does nothing yet: say so next to it and on the button
      // that actually applies it. Ticking the card and waiting was a real
      // reading of the page (Jens 2026-09-06).
      const hint = $('zonePermanentHint');
      if (hint) hint.hidden = !perm.checked;
      const create = $('zoneCreate');
      if (create) create.textContent = t(perm.checked ? 'multiroom.createPermanentBtn' : 'multiroom.createBtn');
    };
    $('zoneCreate').onclick = () => doFormZone(multiroomStrBoxes());
    $('zoneUngroup').onclick = () => doDissolveZone(strBoxes);
  }
  if (canPair) {
    // Remember the user's choice so the next repaint (they happen on every
    // live-zone poll) does not throw it away.
    const left = $('stereoLeft'), right = $('stereoRight');
    // Dropping the in-progress name on a selection change re-seeds the single
    // Name field from the newly selected pair's stored name, so typing for one
    // pair never leaks onto another.
    //
    // snapPair keys ONLY on the freshly picked id: picking a member of an
    // existing pair loads both of its members (so rename/dissolve reach a
    // second pair, the 1e0eb40 intent), while picking an unpaired speaker
    // sticks and lets a NEW pair be formed next to the existing one (field
    // report 2026-08-29). The old render-time snap matched against BOTH
    // selects, so the untouched side re-attached the old pair on every click.
    const selUpper = (id) => String(id || '').toUpperCase();
    const snapPair = (pickedId) => {
      const p = livePairs.find(pr => (pr.members || []).some(m => selUpper(m && m.deviceID) === selUpper(pickedId)));
      const mb = p ? pairMemberBoxes(p, strBoxes).map(x => x.box).filter(Boolean) : [];
      if (mb.length === 2) {
        state.stereoLeft = mb[0].deviceID;
        state.stereoRight = mb[1].deviceID;
      }
    };
    if (left) left.onchange = () => { state.stereoLeft = left.value; snapPair(left.value); delete state.stereoName; renderMultiroom(false); };
    if (right) right.onchange = () => { state.stereoRight = right.value; snapPair(right.value); delete state.stereoName; renderMultiroom(false); };
    $('stereoCreate').onclick = () => doFormStereo(pairCands, multiroomStrBoxes());
    // Keep the typed name across the automatic live-poll repaints (which rebuild
    // this markup wholesale), the same way the L/R selects persist to state.
    const nm = $('stereoName');
    if (nm) nm.oninput = () => { state.stereoName = nm.value; };
    // Rename an existing pair: STR stores the name app-side, keyed on the pair's
    // member deviceIDs, so it survives an update. A blank name clears it back to
    // the default heading. Clear the in-progress state so the field re-seeds from
    // the freshly stored name.
    const ns = $('stereoNameSave');
    if (ns) ns.onclick = async () => {
      const newName = $('stereoName').value;
      let saved = false;
      try { await setPairName(formingPair, newName); saved = true; } catch {}
      rememberPairName(formingPair, newName);
      // Push the name into BOTH members' firmware pair records too: that is
      // the record the Bose app reads and edits, so the rename shows up there
      // as well (field report, 2026-08-30). Best effort per member; the
      // app-side store above already carries the STR display.
      try {
        const members = pairMemberBoxes(formingPair, strBoxes).map(x => x.box).filter(Boolean);
        const pushed = await Promise.allSettled(members.map(b => PushStereoPairNameToBox(b.host, b.port, newName.trim())));
        if (pushed.some(r => r.status === 'fulfilled')) saved = true;
      } catch {}
      delete state.stereoName;
      // Confirm the rename the way Create and Undo confirm theirs (#1766):
      // without it the click gave no sign that anything was stored.
      if (saved) flashStereoMsg(`<div class="setup-ok">${escapeHtml(t('multiroom.stereoRenamed'))}</div>`);
      renderMultiroom(false);
    };
    // A pair could be created but never undone: the button to make one sat
    // right there while its counterpart did not exist, so the only way out
    // was the old Bose app (discussion #499). Dissolving is the operation
    // the zone section already offers, applied to the speakers chosen above.
    $('stereoDissolve').onclick = () => doDissolveStereo(pairCands);
  }
  wireGroupKeys(strBoxes);

  // Live status: parallel, non-blocking, after paint. Never blocks the tab.
  // The one-shot fetch keeps entry snappy; startMultiroomLive then keeps the
  // pair/zone status current against changes made elsewhere while this screen
  // stays open (#821). Guarded, so the repeated renderMultiroom(true) from the
  // form/dissolve handlers never stacks a second interval.
  if (fetchLive && strBoxes.length) setTimeout(() => refreshZoneLive(), 0);
  if (strBoxes.length && state.view === 'multiroom') startMultiroomLive();
  if (renderHooks && renderHooks.after) renderHooks.after(root, hookCtx);
}

// refreshZoneLive queries every speaker's live zone through the shared
// groups.js poll (non-blocking) and repaints the badges without re-fetching.
// maxAgeMs 0 keeps this tab's always-fetch behavior; when the music-tab poll
// is already in flight the call shares its result instead of skipping the
// repaint (which used to leave stale badges).
async function refreshZoneLive() {
  const ran = await fetchZoneLive(state.boxes, { maxAgeMs: 0, minBoxes: 1 });
  if (!ran) return;
  // Do not repaint while the user is typing the pair name. The repaint rebuilds
  // the input, which drops focus mid-word and swallows the keystrokes, so the
  // box beeps and nothing lands in the field (#775). The live poll waits a
  // cycle; the value is already mirrored into state.stereoName by its oninput,
  // so nothing is lost, and the next poll after they click away still picks up
  // any change made elsewhere.
  const active = document.activeElement;
  if (active && (active.id === 'stereoName' || active.id === 'gkName')) return;
  renderMultiroom(false);
}

// ---- Group keys (#863) -------------------------------------------------
//
// One speaker's document at a time: the speaker whose remote is used
// ("Remote of"). Every change (a template saved, a key picked, a template
// removed) is written to THAT speaker at once, because a write is a user
// action and the speaker stores nothing on a key press. The document is
// fetched once per chosen speaker and kept here across the 5 s repaints.
const gk = {
  remoteID: '',   // deviceID of the chosen remote speaker
  host: '',       // host the cached document/webhooks belong to
  doc: null,      // normalized document, null until fetched
  webhooks: null, // that speaker's webhook config, for the conflict warning
  sleep: null,    // that speaker's key actions: a thumbs key with the sleep timer cannot carry a group
  loading: false,
  error: '',
  unsupported: false, // the speaker's agent predates /api/groupkeys
  name: '',       // the template name being typed
  msg: '',        // last save/load outcome (HTML)
  busy: false,    // a save, a start or a stop in flight
  running: '',    // the saved group being started or stopped
};

// gkRemoteBox is the speaker whose remote the section edits: the user's
// pick, else the main speaker of the group being composed, else the first.
function gkRemoteBox(strBoxes) {
  return strBoxes.find(b => b.deviceID === gk.remoteID)
    || strBoxes.find(b => b.deviceID === state.zoneMaster)
    || strBoxes[0] || null;
}

// gkComposedTemplate builds the template "Save the current group" would
// store: the composed selection (main + ticked members, permanent per the
// checkbox) when members are ticked, else the main speaker's stored
// permanent group. Returns null when neither exists.
function gkComposedTemplate(strBoxes, name) {
  const master = strBoxes.find(b => b.deviceID === state.zoneMaster);
  if (!master) return null;
  const sel = state.zoneSlaves || {};
  const picked = strBoxes.filter(b => b.deviceID !== master.deviceID && sel[b.deviceID]);
  // Who is in the group right now. Missing until 2026-09-13, which is why a
  // user looking at a running group and pressing this button got a validation
  // warning and an empty store. See gkMembersForSave.
  const live = groupMembersOf(master, state.zoneLive, strBoxes)
    .map(m => m.box)
    .filter(b => b && b.deviceID !== master.deviceID);
  const stored = storedPermanentGroupsOf(state.zoneLive, strBoxes)
    .find(g => g.masterBox && g.masterBox.deviceID === master.deviceID);

  const chosen = gkMembersForSave({
    picked,
    live,
    stored: stored ? (stored.members || []).map(m => m.box).filter(Boolean) : [],
  });
  if (!chosen.members.length) return null;
  if (chosen.from === 'stored' && stored) {
    return templateFromStored(stored, name, zoneLabel);
  }
  // A live group that is also the saved permanent one keeps that badge; the
  // checkbox only speaks for a group the user is composing by hand.
  const permanent = chosen.from === 'picked' ? !!state.zonePermanent : !!stored;
  return templateFromBoxes({ name, master, members: chosen.members, permanent, label: zoneLabel });
}

function renderGroupKeysSection(strBoxes) {
  const remote = gkRemoteBox(strBoxes);
  if (remote && gk.remoteID !== remote.deviceID) gk.remoteID = remote.deviceID;
  const doc = (remote && gk.host === remote.host && gk.doc) ? gk.doc : null;
  const remoteName = remote ? zoneLabel(remote) : '';
  const opts = strBoxes.map(b =>
    `<option value="${escapeAttr(b.deviceID)}"${remote && b.deviceID === remote.deviceID ? ' selected' : ''}>${escapeHtml(zoneLabel(b))}</option>`).join('');
  // A thumbs key that carries a key action (the sleep timer, snooze or a bass
  // step) cannot carry a group as well: it is offered disabled, marked, and a
  // hint below says where to change it.
  const sleepKey = (v) => !!v && sleepOn(gk.sleep, v);
  const snoozeKey = (v) => !!v && snoozeOn(gk.sleep, v);
  const bassKey = (v) => !!v && bassOn(gk.sleep, v);
  const playModeKey = (v) => !!v && playModeOn(gk.sleep, v);
  const keyOpts = (sel) => [['', t('multiroom.groupKeysKeyNone')], ['thumbsUp', t('multiroom.groupKeysKeyUp')], ['thumbsDown', t('multiroom.groupKeysKeyDown')]]
    .map(([v, l]) => {
      const blocked = (sleepKey(v) || snoozeKey(v) || bassKey(v) || playModeKey(v)) && v !== sel;
      const mark = snoozeKey(v) ? t('multiroom.groupKeysKeySnooze')
        : (bassKey(v) ? t('multiroom.groupKeysKeyBass')
          : (playModeKey(v) ? t('multiroom.groupKeysKeyPlayMode') : t('multiroom.groupKeysKeySleep')));
      const label = blocked ? `${l} ${mark}` : l;
      return `<option value="${v}"${v === sel ? ' selected' : ''}${blocked ? ' disabled' : ''}>${escapeHtml(label)}</option>`;
    }).join('');
  const sleepHint = !doc ? ''
    : (sleepKey('thumbsUp') || sleepKey('thumbsDown'))
      ? `<div class="muted small">${escapeHtml(t('multiroom.groupKeysSleepHint'))}</div>`
      : ((snoozeKey('thumbsUp') || snoozeKey('thumbsDown'))
        ? `<div class="muted small">${escapeHtml(t('multiroom.groupKeysSnoozeHint'))}</div>`
        : ((bassKey('thumbsUp') || bassKey('thumbsDown'))
          ? `<div class="muted small">${escapeHtml(t('multiroom.groupKeysBassHint'))}</div>`
          : ((playModeKey('thumbsUp') || playModeKey('thumbsDown'))
            ? `<div class="muted small">${escapeHtml(t('multiroom.groupKeysPlayModeHint'))}</div>` : '')));
  let list = '';
  if (!remote) {
    list = `<div class="muted">${escapeHtml(t('multiroom.noSpeaker'))}</div>`;
  } else if (gk.host === remote.host && gk.unsupported) {
    list = `<div class="setup-warn small">${escapeHtml(t('multiroom.groupKeysNeedsUpdate', { name: remoteName }))}</div>`;
  } else if (gk.host === remote.host && gk.error) {
    list = `<div class="setup-err small">${escapeHtml(t('multiroom.groupKeysLoadFailed', { name: remoteName, err: gk.error }))}</div>`;
  } else if (!doc) {
    list = `<div class="muted small">${escapeHtml(t('common.loading'))}</div>`;
  } else if (!doc.templates.length) {
    list = `<div class="muted small">${escapeHtml(t('multiroom.groupKeysNone'))}</div>`;
  } else {
    list = `<div class="gk-list">` + doc.templates.map(tp => {
      const key = keyOf(doc, tp.name);
      const main = strBoxes.find(b => up(b.deviceID) === up(tp.master.deviceID)) || strBoxes.find(b => b.host === tp.master.ip);
      const mainName = main ? zoneLabel(main) : (tp.master.name || tp.master.ip);
      const live = savedGroupLive(tp, strBoxes, (id) => zoneMasterOf(id, state.zoneLive));
      const auto = savedGroupAutostart(tp, main && state.zoneLive && state.zoneLive[main.deviceID]);
      const runLabel = live ? t('multiroom.savedGroupStop') : t('multiroom.savedGroupStart');
      // The other thumbs key's group or key action decides whether the shared
      // thumbs webhook still fires there, so the warning gets both.
      const warnKey = key ? groupKeyWebhookWarnKey(gk.webhooks, key, {
        bindings: doc.bindings, keyActionOn: (k) => sleepKey(k) || snoozeKey(k) || bassKey(k) || playModeKey(k),
      }) : '';
      const warn = warnKey
        ? `<small class="gk-warn setup-warn small">${escapeHtml(t(warnKey, { name: remoteName, entry: t('settingsView.webhookKeyThumb') }))}</small>` : '';
      return `<div class="gk-row">` +
        `<span class="gk-row-name">${escapeHtml(tp.name)}</span>` +
        `<span class="gk-row-members muted small">${escapeHtml(describeTemplate(tp, strBoxes, zoneLabel))}</span>` +
        `<label class="zone-field"><span>${escapeHtml(t('multiroom.groupKeysKeyLabel'))}</span>` +
        `<select class="gk-key" data-gk="${escapeAttr(tp.name)}"${gk.busy ? ' disabled' : ''}>${keyOpts(key)}</select></label>` +
        `<button class="btn btn-mini gk-run" data-gk="${escapeAttr(tp.name)}" data-run="${live ? 'stop' : 'start'}" aria-label="${escapeAttr(`${runLabel}: ${tp.name}`)}"${gk.busy ? ' disabled' : ''}>${escapeHtml(gk.running === tp.name ? t('multiroom.savedGroupBusy') : runLabel)}</button>` +
        `<button class="btn btn-mini gk-remove" data-gk="${escapeAttr(tp.name)}"${gk.busy ? ' disabled' : ''}>${escapeHtml(t('multiroom.groupKeysRemove'))}</button>` +
        `<label class="gk-auto-label small" title="${escapeAttr(t('speaker.permanentTitle'))}"><input type="checkbox" class="gk-auto" data-gk="${escapeAttr(tp.name)}"${auto ? ' checked' : ''}${gk.busy ? ' disabled' : ''}> ${escapeHtml(t('multiroom.savedGroupAuto', { name: mainName }))}</label>` +
        warn + `</div>`;
    }).join('') + `</div>`;
  }
  const canSave = !!(remote && doc && !gk.busy);
  return `<div class="zone-controls" style="margin-top:22px;border-top:1px solid var(--c-border);padding-top:16px">
       <b>${escapeHtml(t('multiroom.groupKeysHeading'))}<span class="str-badge" title="${escapeAttr(t('common.strOnlyHint'))}">${escapeHtml(t('common.strOnly'))}</span></b>
       <div class="muted small">${escapeHtml(t('multiroom.groupKeysIntro'))}</div>
       ${remote ? `<div class="muted small">${escapeHtml(t('multiroom.savedGroupIntro', { name: remoteName }))}</div>` : ''}
       <label class="zone-field"><span>${escapeHtml(t('multiroom.groupKeysRemoteOf'))}</span>
         <select id="gkRemote"${remote ? '' : ' disabled'}>${opts || `<option>${escapeHtml(t('multiroom.noSpeaker'))}</option>`}</select></label>
       <div class="muted small">${escapeHtml(t('multiroom.groupKeysRemoteHelp'))}</div>
       ${list}
       ${sleepHint}
       <div class="zone-actions" style="align-items:center">
         <input id="gkName" type="text" maxlength="60" placeholder="${escapeAttr(t('multiroom.groupKeysNamePlaceholder'))}" value="${escapeAttr(gk.name)}"${canSave ? '' : ' disabled'} style="flex:1 1 180px">
         <button id="gkSave" class="btn btn-mini"${canSave ? '' : ' disabled'}>${escapeHtml(t('multiroom.groupKeysSaveCurrent'))}</button>
       </div>
       <div class="muted small">${escapeHtml(t('multiroom.groupKeysSaveHelp'))}</div>
       <div id="gkResult">${gk.msg || ''}</div>
       <div class="muted small" style="margin-top:8px">${escapeHtml(t('multiroom.groupKeysHint'))}</div>
       <div class="muted small">${escapeHtml(t('multiroom.groupKeysDisplayNote'))}</div>
       <div class="zone-actions"><button id="gkKeyMap" class="btn btn-mini"${remote ? '' : ' disabled'}>${escapeHtml(t('multiroom.groupKeysOpenKeyMap'))}</button></div>
     </div>`;
}

function wireGroupKeys(strBoxes) {
  const remote = gkRemoteBox(strBoxes);
  const sel = $('gkRemote');
  if (sel) sel.onchange = () => {
    gk.remoteID = sel.value;
    gk.host = '';
    gk.doc = null;
    gk.msg = '';
    renderMultiroom(false);
  };
  const nm = $('gkName');
  if (nm) nm.oninput = () => { gk.name = nm.value; };
  const save = $('gkSave');
  if (save) save.onclick = () => {
    if (!remote || !gk.doc) return;
    const tpl = gkComposedTemplate(strBoxes, gk.name);
    const why = validateTemplate(tpl, gk.doc);
    if (why) {
      gk.msg = `<div class="setup-warn">${escapeHtml(t(why))}</div>`;
      renderMultiroom(false);
      return;
    }
    gk.name = '';
    saveGroupKeys(remote, withTemplate(gk.doc, tpl));
  };
  document.querySelectorAll('.gk-key').forEach(s => {
    s.onchange = () => {
      if (!remote || !gk.doc) return;
      saveGroupKeys(remote, bindKey(gk.doc, s.dataset.gk, s.value));
    };
  });
  document.querySelectorAll('.gk-remove').forEach(b => {
    b.onclick = () => {
      if (!remote || !gk.doc) return;
      saveGroupKeys(remote, withoutTemplate(gk.doc, b.dataset.gk));
    };
  });
  document.querySelectorAll('.gk-run').forEach(b => {
    b.onclick = () => { if (remote && gk.doc) savedGroupAct(remote, b.dataset.gk, () => runSavedGroup(remote, b.dataset.gk, b.dataset.run === 'start', strBoxes)); };
  });
  document.querySelectorAll('.gk-auto').forEach(c => {
    c.onchange = () => { if (remote && gk.doc) savedGroupAct(remote, c.dataset.gk, () => SetSavedGroupAutostart(remote.host, remote.port, c.dataset.gk, c.checked)); };
  });
  const km = $('gkKeyMap');
  if (km) km.onclick = () => { if (remote && deps.openWebhookKeyMap) deps.openWebhookKeyMap(remote); };
  // Fetch the chosen speaker's document once; the repaints reuse it. A failed
  // read is kept (with its reason) until the speaker is re-picked or the
  // tab's Refresh is used, so a dead speaker is not asked every 5 s.
  if (remote && gk.host !== remote.host && !gk.loading) loadGroupKeys(remote);
}

async function loadGroupKeys(box) {
  gk.loading = true;
  gk.host = box.host;
  gk.doc = null;
  gk.error = '';
  gk.unsupported = false;
  gk.webhooks = null;
  gk.sleep = null;
  const [d, w, ka] = await Promise.allSettled([GetGroupKeys(box.host, box.port), GetWebhooks(box.host, box.port), GetKeyActions(box.host, box.port)]);
  gk.loading = false;
  if (gk.host !== box.host) return; // the user picked another speaker meanwhile
  if (d.status === 'fulfilled') {
    gk.doc = normalizeDoc(d.value);
  } else {
    const err = String(d.reason || '');
    // An agent that predates the endpoint answers its index page (HTML) or
    // a 404 here; both read as "update that speaker", not as a fault.
    gk.unsupported = /invalid character|404|not found/i.test(err);
    gk.error = err;
  }
  gk.webhooks = w.status === 'fulfilled' ? w.value : null;
  gk.sleep = normalizeKeyActions(ka.status === 'fulfilled' ? ka.value : null);
  if (state.view === 'multiroom') renderMultiroom(false);
}

// runSavedGroup starts or stops a saved group. A start really forms it, a
// permanent one too: the agent plays its main speaker.
async function runSavedGroup(remote, name, start, boxes) {
  const tpl = gk.doc.templates.find(x => x.name === name);
  const res = await RunSavedGroup(remote.host, remote.port, name, start);
  // "unchanged": it was not playing, so the stop took nothing apart.
  if (res && res.ok === true && !start) { if (res.outcome !== 'unchanged') clearConsoleHint(); } else if (res && res.ok === true && tpl) {
    noteConsoleGroup([tpl.master, ...tpl.members].map(m => boxes.find(b => up(b.deviceID) === up(m.deviceID) || b.host === m.ip)));
  }
  return res;
}

// savedGroupAct runs one start, stop or autostart change (#2777) and then reads
// the groups again, so the button and the checkbox show what the speakers say.
async function savedGroupAct(box, name, call) {
  if (gk.busy) return;
  gk.busy = true;
  gk.running = name;
  gk.msg = '';
  renderMultiroom(false);
  try {
    const res = await call();
    if (!res || res.ok !== true) gk.msg = `<div class="setup-err">${escapeHtml(t(res && res.kind === 'switched-off' ? 'multiroom.mainSwitchedOff' : 'multiroom.savedGroupFailed'))}</div>`;
    else if (Array.isArray(res.templates) && gk.host === box.host && gk.doc) gk.doc = normalizeDoc({ ...gk.doc, templates: res.templates });
  } catch (e) {
    // An agent without these calls answers its index page or a 404.
    const old = /invalid character|404|not found/i.test(String(e));
    gk.msg = old
      ? `<div class="setup-warn">${escapeHtml(t('multiroom.groupKeysNeedsUpdate', { name: zoneLabel(box) }))}</div>`
      : `<div class="setup-err">${escapeHtml(t('multiroom.savedGroupFailed'))}</div>`;
  } finally {
    gk.busy = false;
    gk.running = '';
  }
  finishAction();
}

let gkMsgToken = 0;
async function saveGroupKeys(box, doc) {
  gk.busy = true;
  renderMultiroom(false);
  try {
    await SaveGroupKeys(box.host, box.port, doc);
    gk.doc = normalizeDoc(doc);
    gk.msg = `<div class="setup-ok">${escapeHtml(t('multiroom.groupKeysSaved', { name: zoneLabel(box) }))}</div>`;
    const mine = ++gkMsgToken;
    setTimeout(() => {
      if (gkMsgToken === mine) { gk.msg = ''; if (state.view === 'multiroom') renderMultiroom(false); }
    }, 6000);
  } catch (e) {
    gk.msg = `<div class="setup-err">${escapeHtml(t('multiroom.groupKeysSaveFailed', { err: String(e) }))}</div>`;
  } finally {
    gk.busy = false;
  }
  if (state.view === 'multiroom') renderMultiroom(false);
}

// doFormStereo creates a real left/right stereo pair on two SoundTouch 10s
// (#70). The agent drives the firmware-native POST /addGroup (LEFT = the picked
// left speaker as master, RIGHT = the partner); only the ST10 actually pairs, so
// the agent surfaces the firmware's error verbatim if a box refuses. The result
// also shows in /getGroup and the logs.
async function doFormStereo(pairCands, allBoxes) {
  const leftId = $('stereoLeft').value;
  const rightId = $('stereoRight').value;
  // Read the typed name before any await, while this DOM is still live.
  const wantName = $('stereoName') ? $('stereoName').value : '';
  if (leftId === rightId) {
    state.stereoMsg = `<div class="setup-warn">${escapeHtml(t('multiroom.stereoSamePicked'))}</div>`;
    renderMultiroom(false);
    return;
  }
  const left = pairCands.find(b => b.deviceID === leftId);
  const right = pairCands.find(b => b.deviceID === rightId);
  if (!left || !right) return;
  // These two may already be a live pair: then the press changes that pair
  // (sides, name) rather than creating one, and the message says so.
  const editing = !!livePairFor(stereoPairsOf(state.zoneLive), leftId, rightId);
  // The mirror image of pairNotGroupable, and it was guarded in one direction
  // only: forming a GROUP out of a pair half was refused, forming a PAIR out of
  // two speakers that are already in a group was checked nowhere. The firmware
  // keeps that group standing behind the fresh pair, so a third speaker follows
  // the pair's master into every station and then starts refusing them, and
  // STR's single-slot zone store loses the group document to the pair (field,
  // 2026-09-07). The agent refuses this too, and is the authority; saying it
  // here means the request is not sent against speakers the app can already see
  // are grouped.
  //
  // Live AND saved: a permanent group whose main speaker is idle is not live,
  // and pairing one of its speakers replaces the saved group with the pair, so
  // the group is gone with nothing to restore it from. The dropdowns no longer
  // offer those speakers, so this catches the stale selection that survived the
  // group being saved in another window. Through the same pairBlockedHosts the
  // dropdowns use, so re-forming or renaming a LIVE pair is not refused here
  // after the picker deliberately kept offering it.
  const storedHosts = pairBlockedHosts(state.zoneLive, allBoxes || pairCands);
  const grouped = [left, right].filter(b => zoneMasterOf(b.deviceID, state.zoneLive) || storedHosts.has(b.host));
  if (grouped.length) {
    state.stereoMsg = `<div class="setup-warn">${escapeHtml(t('multiroom.groupNotPairable'))}</div>`;
    renderMultiroom(false);
    return;
  }
  // A half the app already knows it cannot reach is said in plain words
  // instead of being sent, which came back as "box_not_ready: master" (#1741).
  // Read from the list as it is now: the dropdowns were painted earlier.
  const nowRec = (b) => (allBoxes || []).find(x => x.deviceID === b.deviceID) || b;
  const unreach = stereoReachBlock(nowRec(left), nowRec(right), zoneLabel);
  if (unreach) {
    state.stereoMsg = `<div class="setup-warn">${escapeHtml(t(unreach.key, unreach.params))}</div>`;
    renderMultiroom(false);
    return;
  }
  // The "loading" note goes through state, like every other note: written to
  // the DOM only, the next live repaint put the previous note back while the
  // pairing was still on its way.
  state.stereoMsg = `<div class="muted">${escapeHtml(t('common.loading'))}</div>`;
  renderMultiroom(false);
  try {
    // An empty field still means "the name these two already have". Sent
    // empty, the agent writes its default "Stereo pair" into the speakers'
    // pair document, and that is what the Spotify picker and the phone remote
    // then show, while this app keeps showing the stored name (#1077, issue 5).
    let pairName = wantName.trim();
    if (!pairName) {
      try {
        pairName = await storedPairName({ members: [{ deviceID: left.deviceID }, { deviceID: right.deviceID }] });
      } catch {}
    }
    // The picked left speaker is the master (LEFT channel); the agent assigns
    // the partner the RIGHT channel.
    const res = await FormZone(left.host, left.port, {
      master: { deviceID: left.deviceID, ip: left.host },
      slaves: [{ deviceID: right.deviceID, ip: right.host }],
      // The typed name goes into the firmware pair document from the start,
      // so the Bose app shows it too instead of "Stereo pair (L+R)".
      name: pairName, stereo: true,
    });
    // The agent answers 200 with ok:false when the firmware silently dropped a
    // member (incomplete pair) - and FormZone answers ok:false with notReady
    // when the partner's agent was still starting. Neither is success: only
    // one speaker would play, so show what actually happened.
    const fail = stereoFormMessage(res, ip => { const b = pairCands.find(x => x.host === ip); return b ? zoneLabel(b) : ''; });
    if (fail) {
      // The agent's reason (the pair was undone because it did not form on both
      // speakers) wins over its English error text; see stereoformmsg.js.
      const params = fail.key === 'multiroom.formFailed' ? { err: fail.params.err || t('multiroom.formedNone') } : fail.params;
      state.stereoMsg = `<div class="${fail.cls}">${escapeHtml(t(fail.key, params))}</div>`;
    } else {
      flashStereoMsg(`<div class="setup-ok">${escapeHtml(t(editing ? 'multiroom.stereoUpdated' : 'multiroom.stereoFormed'))}</div>`);
      // Persist the user-given name app-side, keyed on the two members. The
      // desktop normalizes these deviceIDs to the firmware /info id, so the key
      // matches the one the live pair reports at display time.
      if (wantName.trim()) {
        try {
          await setPairName({ members: [{ deviceID: left.deviceID }, { deviceID: right.deviceID }] }, wantName);
        } catch {}
        // And as the suggestion for the next pair formed here (#1683).
        rememberPairName({ members: [{ deviceID: left.deviceID }, { deviceID: right.deviceID }] }, wantName);
      }
      // Drop the in-progress name so the field re-seeds from the stored value.
      delete state.stereoName;
    }
  } catch (e) {
    const f = stereoFormFailure(e, zoneLabel(left), zoneLabel(right));
    state.stereoMsg = `<div class="setup-err">${escapeHtml(t(f.key, f.params))}</div>`;
  }
  finishAction();
}

async function doFormZone(strBoxes) {
  // One create at a time: the button is disabled while one is on its way,
  // and a press that still reaches here (a stale handler) is dropped.
  if (zoneFormBusy) return;
  // A stereo pair can JOIN a group but never LEAD one (#792): a zone on a
  // pair master never starts the firmware's audio distribution. So the main
  // speaker comes from the speakers that are not half of a pair; a pair half
  // used to slip in as the default master, and the agent's refusal landed as
  // a note nobody could act on (#882). When the pick is a pair half or no
  // speaker that could lead is left, say so here, through the flash, instead
  // of sending a request that is refused for sure.
  const pairs = pairMemberIds(state.zoneLive);
  const isHalf = (b) => pairs.has(String(b.deviceID || '').toUpperCase()) || inAnyStereoPair(b, state.zoneLive);
  const groupable = strBoxes.filter(b => !isHalf(b));
  const master = groupable.find(b => b.deviceID === state.zoneMaster);
  const sel = state.zoneSlaves || {};
  // The members: a ticked pair joins as ONE member, its pair master (the
  // pair's card is the pair master's; a tick on its other half, from a stale
  // selection, means the pair too). Never an unreachable member, even from a
  // tick that predates the mark.
  const memberPool = strBoxes.filter(b => !isHalf(b) || isPairMaster(b, state.zoneLive, strBoxes));
  const slaveBoxes = [];
  for (const b of strBoxes) {
    if (b.deviceID === state.zoneMaster || !sel[b.deviceID]) continue;
    const unit = isHalf(b) ? pairUnitBox(b, state.zoneLive, strBoxes) : b;
    if (!unit || unit.deviceID === state.zoneMaster || boxUnreachable(unit)) continue;
    if (!slaveBoxes.some(x => x.host === unit.host)) slaveBoxes.push(unit);
  }
  if (!master || (!slaveBoxes.length && memberPool.length < 2)) {
    setZoneMsg(`<div class="setup-warn">${escapeHtml(t('multiroom.pairNotGroupable'))}</div>`, { transient: true });
    renderMultiroom(false);
    return;
  }
  let slaves = slaveBoxes.map(b => ({ deviceID: b.deviceID, ip: b.host }));
  let stopped = '', leftOut = '';
  // The speakers this needs cannot be reached: say that, not "tap a speaker"
  // (the ticks of unreachable speakers were just dropped) and not the code
  // the create would come back with (#1741).
  const block = groupCreateBlock(master, memberPool, zoneLabel);
  if (block) {
    setZoneMsg(`<div class="setup-warn">${escapeHtml(t(block.key, block.params))}</div>`, { transient: false });
    renderMultiroom(false);
    return;
  }
  if (!slaves.length) {
    setZoneMsg(`<div class="setup-warn">${escapeHtml(t('multiroom.pickAtLeastOne'))}</div>`, { transient: false });
    renderMultiroom(false);
    return;
  }
  // Native only: the firmware keeps the group in sync. The mirror mode (each
  // speaker pulling the same stream) stayed a beta switch nobody used once
  // native worked, so the choice is gone from the page (Jens 2026-09-06).
  const mode = 'native';
  // The "loading" note goes through the one writer, so the 5 s live repaint
  // that lands while the speakers wake keeps showing it. Written to the DOM
  // only, that repaint put the PREVIOUS note back for the seconds the create
  // took: a stale "Tap at least one other speaker" stood there, then the
  // green "Group active" replaced it (#1741).
  zoneFormBusy = true;
  setZoneMsg(`<div class="muted">${escapeHtml(t('common.loading'))}</div>`, { transient: false });
  renderMultiroom(false);
  try {
    // Wake the master and every selected member before enrolling them (#70): a box
    // switched off at the speaker still answers STR but would join the zone silent.
    // Waking an already-awake box is a fast no-op.
    //
    // NOT for a permanent group, though: waking a standby speaker resumes its
    // last station, so waking to create a permanent group started music on the
    // speakers. A permanent group is not formed now anyway, it is stored and the
    // box forms it (waking the members) the next time the master plays, so the
    // boxes are left exactly as they are.
    if (!state.zonePermanent) {
      const woken = await Promise.allSettled([master, ...slaveBoxes].map(b => WakeBox(b.host, b.port)));
      // A speaker the user switched off while it was waking stays off: without
      // the main speaker there is no group, and a member is left out.
      const off = [master, ...slaveBoxes].filter((_, i) => woken[i].status === 'rejected' && isSwitchedOffError(woken[i].reason));
      const members = slaveBoxes.filter(b => !off.includes(b));
      if (off.includes(master)) stopped = t('multiroom.mainSwitchedOff');
      else if (off.length) leftOut = t('multiroom.memberSwitchedOff', { names: off.map(zoneLabel).join(', ') });
      if (!members.length) stopped = stopped || leftOut;
      slaves = members.map(b => ({ deviceID: b.deviceID, ip: b.host }));
    }
    if (stopped) {
      setZoneMsg(`<div class="setup-warn">${escapeHtml(stopped)}</div>`, { transient: false });
      zoneFormBusy = false;
      finishAction();
      return;
    }
    const boxes = [master, ...slaveBoxes.filter(b => slaves.some(s => s.ip === b.host))];
    const res = await noteConsoleForm(FormZone(master.host, master.port, {
      master: { deviceID: master.deviceID, ip: master.host },
      slaves, stereo: false, mode,
      // Opt-in: the group re-forms (and wakes its members) whenever the
      // master starts music (#70).
      permanent: !!state.zonePermanent,
    }), boxes);
    // Real feedback: native returns the live zone, so verify the firmware
    // actually took the members.
    if (res && res.ok === false) {
      // The agent refused the form outright (it answers ok:false with a reason),
      // e.g. the master or a member is half of a stereo pair, which cannot join a
      // group (#792). This must NOT fall through to the count below: with no
      // verified/missing fields the fallback assumed slaves.length joined and
      // showed a green "Group active" for a group that was never formed (#775).
      const inPair = Array.isArray(res.inPair) && res.inPair.length;
      // No member answered the readiness probe: the app answers ok:false
      // with only notReady. Name them; "the main speaker reports no members,
      // try Mirror mode" was about another failure.
      const notReadyOnly = !inPair && !res.error && Array.isArray(res.notReady) && res.notReady.length
        ? res.notReady.map(ip => { const b = strBoxes.find(x => x.host === ip); return b ? zoneLabel(b) : ip; }).join(', ')
        : '';
      const msg = inPair
        ? t('multiroom.pairNotGroupable')
        : res.switchedOff
        ? t('multiroom.mainSwitchedOff')
        : notReadyOnly
          ? t('multiroom.notReady', { names: notReadyOnly })
          : ((res.error && String(res.error)) || t('multiroom.formedNone'));
      setZoneMsg(`<div class="setup-err">${escapeHtml(msg)}</div>`, { transient: false });
    } else if (res && (res.deferred || res.defined)) {
      // The box only STORED the permanent group: its master was idle, so it was
      // not woken and no live zone was formed; the group forms itself on the
      // master's next play. Nobody joined anything right now, so the member
      // count below would have announced a formed group that is not there. Say
      // what actually happened instead (2026-08-31).
      setZoneMsg(`<div class="setup-ok">${escapeHtml(t('multiroom.permanentSaved', { master: zoneLabel(master) }))}</div>`, { transient: true });
    } else {
      if (!boxes.some(isConsoleBox)) clearConsoleHint();
      // Trust the followers' own zone self-report, not the master's optimistic
      // member list (#70). notReady = speakers that were still starting and were
      // not enrolled (app-side readiness gate); missing = speakers enrolled but
      // that never self-confirmed they joined (agent-side verify); verified =
      // speakers that confirmed. Name any not-ready speakers so the user retries.
      const notReady = (res && Array.isArray(res.notReady)) ? res.notReady : [];
      const missing = (res && Array.isArray(res.missing)) ? res.missing : [];
      const verified = (res && typeof res.verified === 'number')
        ? res.verified
        : Math.max(0, slaves.length - missing.length - notReady.length);
      const notReadyNames = notReady
        .map(ip => { const b = strBoxes.find(x => x.host === ip); return b ? zoneLabel(b) : ip; })
        .join(', ');
      if (verified <= 0 && notReady.length) {
        setZoneMsg(`<div class="setup-warn">${escapeHtml(t('multiroom.notReady', { names: notReadyNames }))}</div>`, { transient: false });
      } else if (verified <= 0) {
        setZoneMsg(`<div class="setup-warn">${escapeHtml(t('multiroom.formedNone'))}</div>`, { transient: false });
      } else if (missing.length || notReady.length || leftOut) {
        let msg = missing.length || notReady.length
          ? t('multiroom.formedPartial', { joined: verified, total: slaves.length })
          : t('multiroom.formedN', { n: verified });
        if (leftOut) msg += ' ' + leftOut;
        if (notReady.length) msg += ' ' + t('multiroom.notReady', { names: notReadyNames });
        setZoneMsg(`<div class="setup-warn">${escapeHtml(msg)}</div>`, { transient: false });
      } else {
        setZoneMsg(`<div class="setup-ok">${escapeHtml(t('multiroom.formedN', { n: verified }))}</div>`, { transient: true });
      }
    }
    // Move the app's playback selection to the group master (#70 scenario c):
    // leaving it on a previous (possibly just-ungrouped) speaker sent the next
    // play command to a box OUTSIDE the fresh group, so music came out of the
    // wrong speaker while the group stayed silent.
    if (state.currentBox && state.currentBox.host !== master.host) {
      deps.selectBox(master);
    }
  } catch (e) {
    const f = zoneFormFailure(e, zoneLabel(master));
    setZoneMsg(`<div class="setup-err">${escapeHtml(t(f.key, f.params))}</div>`, { transient: false });
  } finally {
    zoneFormBusy = false;
  }
  finishAction();
}

// doDissolveStereo undoes a stereo pair and reports it WHERE THE USER IS
// LOOKING. Both buttons used to call doDissolveZone, which writes its outcome
// into the zone section further up the page and phrases it as "no group right
// now". So pressing "Undo stereo pair" looked like nothing had happened: the
// confirmation existed, but in another part of the page and about another
// feature. A user asked for exactly this, having watched the pair come apart
// with no sign that it had (2026-07-31). The toast makes it visible even when
// the stereo section has scrolled out of view.
//
// It also has to go to a speaker that is actually IN the pair. It used to aim
// at state.zoneMaster, the MULTIROOM master selection, which defaults to the
// first speaker in the list and has nothing to do with the pair. A user with
// three SoundTouch 10s pressed undo twice; both calls went to a speaker that
// was not paired, both returned "nothing to dissolve", the app reported
// success, and the pair was still there in the Bose app (field, 2026-08-04).
// EVERY member of the pair gets the undo, master first, because the pair does
// not reliably live where we expected. The rule used to be "ask the master, only
// its firmware reports the pair", and that held while a pair was healthy. It
// does not hold once one half has let go: measured 2026-08-10 on two SoundTouch
// 10s, the MASTER answered /getGroup with an empty group while the right-hand
// speaker still held the whole document naming the master as LEFT. Every undo
// went to the master, was told there was nothing to undo, and the app then said
// both "current stereo pair: ..." and "there is no stereo pair to undo" in the
// same panel. Sending it to the other half cleared both speakers at once.
//
// So neither half can be assumed to be the one holding it. Asking both is
// harmless (a speaker not in a pair answers "nothing to undo" and is left
// alone) and it is the only way a one-sided leftover can be cleared at all.
// notJoinedChips draws the stored members of a live permanent group that are
// not in it right now, dimmed and labelled. Without them the frame showed only
// the live zone, so a member that stayed out read as removed from the group
// and then came back once the group ended (#1576). The agent reports them as
// `notJoined` on the main speaker's zone answer.
function notJoinedChips(list, boxes) {
  return (list || []).map((m) => {
    const box = (boxes || []).find((x) => x && x.deviceID && m.deviceID && up(x.deviceID) === up(m.deviceID))
      || (boxes || []).find((x) => x && x.host && m.ip && x.host === m.ip) || null;
    const name = box ? unitLabel(box) : (m.name || m.ip || '');
    if (!name) return '';
    const tip = t('multiroom.notJoinedTip', { name });
    return `<span class="zone-frame-chip zone-chip-out" title="${escapeAttr(tip)}">${escapeHtml(name)}` +
      ` <span class="zone-chip-out-note">${escapeHtml(t('multiroom.notJoined'))}</span></span>`;
  }).join('');
}

async function doDissolveStereo(pairCands) {
  // Undo the pair the user has SELECTED in the dropdowns, not just the first
  // live one, so a household with two pairs dissolves the right one.
  const livePairs = stereoPairsOf(state.zoneLive);
  const pair = livePairs.find(p =>
    stereoPairKey(p) === stereoPairKey({ members: [{ deviceID: state.stereoLeft }, { deviceID: state.stereoRight }] }))
    || livePairs[0] || null;
  const targets = stereoUndoTargets(pair, state.boxes || []);
  if (!targets.length) {
    // No pair was identified anywhere, so this is the one-sided-leftover
    // fallback: ask the speaker the user picked on the left, because a pair
    // half can hold the record on its own.
    //
    // It must NOT fire on a speaker that is simply in a group. #907: three
    // speakers in a plain multiroom group and no pair at all, and every
    // left/right combination "succeeded" here and took the group apart, because
    // the guess went out and the agent's ?stereo=1 path fell through to the
    // multiroom teardown. The agent refuses that now; refusing before the
    // request is sent is what lets the panel say which operation the user
    // actually wants.
    const guess = pairCands.find(b => b.deviceID === ($('stereoLeft') || {}).value);
    if (guess && zoneMasterOf(guess.deviceID, state.zoneLive)) {
      const right = pairCands.find(b => b.deviceID === ($('stereoRight') || {}).value);
      state.stereoMsg = `<div class="setup-warn">${escapeHtml(t('multiroom.stereoUndoNotAGroup', {
        names: [guess, right].filter(Boolean).map(zoneLabel).join(', '),
      }))}</div>`;
      renderMultiroom(false);
      return;
    }
    if (guess) targets.push(guess);
  }
  if (!targets.length) {
    state.stereoMsg = `<div class="setup-warn">${escapeHtml(t('multiroom.stereoNothingToUndo'))}</div>`;
    renderMultiroom(false);
    return;
  }
  // A target the app lists as offline gets no DELETE: the call cannot clear
  // anything on a speaker that is not there, it just burns the transport
  // timeouts and surfaces a raw dial error (field, 2026-08-29: the no-pair
  // fallback aimed at an unplugged speaker and the panel showed connectex
  // noise). Say which speaker is out instead; the reachable half of a pair
  // is still asked below and clears its side.
  const offline = targets.filter(b => b.offline);
  const reachable = targets.filter(b => !b.offline);
  if (!reachable.length) {
    state.stereoMsg = `<div class="setup-warn">${escapeHtml(t('multiroom.stereoOffline', {
      names: offline.map(b => zoneLabel(b)).join(', '),
    }))}</div>`;
    renderMultiroom(false);
    return;
  }
  $('stereoResult').innerHTML = `<div class="muted">${escapeHtml(t('common.loading'))}</div>`;
  let dissolved = false;
  let failure = null;
  let unconfirmed = false;
  for (const box of reachable) {
    try {
      // The stereo-intent endpoint: it also dissolves a firmware pair the agent
      // has no persisted record of (agent reinstalled, pair formed elsewhere),
      // which the plain dissolve deliberately leaves alone.
      await DissolveStereoPair(box.host, box.port);
      dissolved = true;
    } catch (e) {
      // "This speaker is not in a pair" is not an error the user should read as
      // a failure, and it must not read as success either (which is what it used
      // to do, because the agent answers 200 for it). With more than one target
      // it is also the EXPECTED answer from the half that already let go, so it
      // never stops the sweep.
      const msg = String((e && e.message) || e || '');
      // Two sentinels come back from the agent, and only one of them was known
      // here. stereo-undo-unconfirmed means the speaker did not confirm the pair
      // came apart; printing the token itself is what the user got until
      // 2026-09-11 ("Could not change the group: stereo-undo-unconfirmed").
      if (msg.includes('stereo-undo-unconfirmed')) unconfirmed = true;
      else if (!msg.includes('stereo-not-paired')) failure = e;
    }
  }
  if (dissolved) {
    // The pair is gone, so its name goes too: a pair formed again from the same
    // two speakers starts without the old one (#1579).
    const undone = pair || { members: [{ deviceID: state.stereoLeft }, { deviceID: state.stereoRight }] };
    try { await setPairName(undone, ''); } catch {}
    const okHtml = `<div class="setup-ok">${escapeHtml(t('multiroom.stereoDissolved'))}</div>`;
    if (offline.length) {
      // The skipped offline half keeps its side of the pair until it is back;
      // name it so a later "the pair is still there" has its explanation. This
      // carries an actionable warning, so it stays put rather than auto-clearing.
      state.stereoMsg = okHtml + `<div class="setup-warn">${escapeHtml(t('multiroom.stereoOffline', {
          names: offline.map(b => zoneLabel(b)).join(', '),
        }))}</div>`;
    } else {
      flashStereoMsg(okHtml);
    }
    // No toast on top of the inline confirmation: the two said the same thing and
    // overlapped (#843 problem 2). The inline message sits in the stereo panel
    // right where the Undo button is, so it is already in view after the click.
  } else if (unconfirmed) {
    // Not an error and not a success. The agent sent the teardown and the
    // speaker did not confirm it came apart, so the honest thing is to say that
    // and let the user look.
    state.stereoMsg = `<div class="setup-warn">${escapeHtml(t('multiroom.stereoUndoUnconfirmed'))}</div>`;
  } else if (failure) {
    state.stereoMsg = `<div class="setup-err">${escapeHtml(t('multiroom.formFailed', { err: String(failure) }))}</div>`;
  } else {
    // Inline only: the transient toast duplicated this same "nothing to undo"
    // text and the two overlapped (#851).
    state.stereoMsg = `<div class="setup-warn">${escapeHtml(t('multiroom.stereoNothingToUndo'))}</div>`;
  }
  finishAction();
}

// The shared Ungroup button at the bottom. It dissolves the LIVE group, not
// whatever the star happens to sit on: dissolving through an uninvolved speaker
// did nothing and still reported success, so the group played on. A stereo pair
// is NOT a multiroom group and Ungroup must never take one apart (#843): that is
// what "Undo stereo pair" is for, and the per-frame x also handles a pair. If
// the only thing this button could reach is a pair, or nothing leads a group at
// all, say there is nothing to ungroup instead of dissolving the pair or
// claiming success on an empty action.
async function doDissolveZone(strBoxes) {
  const master = liveZoneMaster(strBoxes) || strBoxes.find(b => b.deviceID === state.zoneMaster);
  const pairs = pairMemberIds(state.zoneLive);
  if (!master || pairs.has(String(master.deviceID || '').toUpperCase())) {
    setZoneMsg(`<div class="setup-warn">${escapeHtml(t('multiroom.nothingToUngroup'))}</div>`, { transient: true });
    renderMultiroom(false);
    return;
  }
  await doDissolveZoneAt(master);
}

// doForgetPermanentAt deletes the SAVED group led by this master, so it stops
// re-forming itself the next time that speaker plays. The live group goes with
// it, which is what the user is asking for when they press the x on the saved
// group's own frame.
async function doForgetPermanentAt(master) {
  if (!master) return;
  try {
    await ForgetPermanentGroup(master.host, master.port);
    clearConsoleHint();
    // Transient: a confirmation that the thing the user just asked for
    // happened, and the frame disappearing from the tab says it too.
    setZoneMsg(`<div class="setup-ok">${escapeHtml(t('multiroom.permanentForgotten'))}</div>`, { transient: true });
  } catch (e) {
    setZoneMsg(`<div class="setup-err">${escapeHtml(t('multiroom.formFailed', { err: String(e) }))}</div>`, { transient: false });
  }
  finishAction();
}

// doRemoveGroupMemberAt takes ONE speaker out of the saved group led by this
// master. The rest of the group stays.
//
// Same shape as doForgetPermanentAt: no startAction, one finishAction, and the
// speaker's own answer decides what is reported. groupGone is called out
// separately, because removing the last member ends the group and the frame
// disappearing would otherwise look like something else went wrong.
async function doRemoveGroupMemberAt(master, memberIP) {
  if (!master || !memberIP) return;
  try {
    const res = await RemoveGroupMember(master.host, master.port, memberIP);
    if ((res && res.groupGone) || isConsoleBox((state.boxes || []).find(b => b.host === memberIP))) clearConsoleHint();
    const msg = (res && res.groupGone)
      ? t('multiroom.memberRemovedGroupGone')
      : t('multiroom.memberRemoved');
    setZoneMsg(`<div class="setup-ok">${escapeHtml(msg)}</div>`, { transient: true });
  } catch (e) {
    setZoneMsg(`<div class="setup-err">${escapeHtml(t('multiroom.memberRemoveFailed', { err: String(e) }))}</div>`, { transient: false });
  }
  finishAction();
}

// doDissolveZoneAt dissolves the group led by a SPECIFIC master box. Shared by
// the bottom Ungroup button and the per-frame x, so both take the group apart
// the same way and confirm the same way: one flashed confirmation, no toast
// duplicate, and it clears itself instead of sitting in the panel forever.
async function doDissolveZoneAt(master) {
  if (!master) return;
  try {
    // Trust the speaker's verdict, do not treat every 200 as success. nothing:
    // there was no group to take apart (Ungroup on a groupless box used to show
    // a green "Group dissolved", #843); ok:false: the firmware did not empty the
    // group; otherwise it is really gone.
    const res = await DissolveZone(master.host, master.port);
    if (res && res.nothing) {
      setZoneMsg(`<div class="setup-warn">${escapeHtml(t('multiroom.nothingToUngroup'))}</div>`, { transient: true });
    } else if (res && res.ok === false) {
      // Say how many speakers are still in it. "Could not be taken apart" sends
      // the user round the loop; "four speakers are still in this group" is
      // something they can act on.
      const left = Number(res.remaining) > 0 ? Number(res.remaining) : 0;
      const msg = left ? t('multiroom.dissolveIncompleteN', { n: left }) : t('multiroom.dissolveIncomplete');
      setZoneMsg(`<div class="setup-err">${escapeHtml(msg)}</div>`, { transient: false });
    } else {
      clearConsoleHint();
      setZoneMsg(`<div class="setup-ok">${escapeHtml(t('multiroom.zoneDissolved'))}</div>`, { transient: true });
    }
  } catch (e) {
    setZoneMsg(`<div class="setup-err">${escapeHtml(t('multiroom.formFailed', { err: String(e) }))}</div>`, { transient: false });
  }
  finishAction();
}

// doDissolveStereoPair undoes ONE specific live pair (the per-frame x), sending
// the undo to every reachable member because a one-sided leftover only clears
// when the half that still holds the pair is asked (the same reason
// doDissolveStereo asks both halves).
async function doDissolveStereoPair(pair, boxes) {
  if (!pair) {
    setZoneMsg(`<div class="setup-warn">${escapeHtml(t('multiroom.stereoNothingToUndo'))}</div>`, { transient: true });
    renderMultiroom(false);
    return;
  }
  const targets = stereoUndoTargets(pair, boxes || []);
  const reachable = targets.filter(b => !b.offline);
  if (!reachable.length) {
    setZoneMsg(`<div class="setup-warn">${escapeHtml(t('multiroom.stereoNothingToUndo'))}</div>`, { transient: true });
    renderMultiroom(false);
    return;
  }
  let dissolved = false;
  let failure = null;
  let unconfirmed = false;
  for (const box of reachable) {
    try {
      await DissolveStereoPair(box.host, box.port);
      dissolved = true;
    } catch (e) {
      const msg = String((e && e.message) || e || '');
      // Two sentinels come back from the agent, and only one of them was known
      // here. stereo-undo-unconfirmed means the speaker did not confirm the pair
      // came apart; printing the token itself is what the user got until
      // 2026-09-11 ("Could not change the group: stereo-undo-unconfirmed").
      if (msg.includes('stereo-undo-unconfirmed')) unconfirmed = true;
      else if (!msg.includes('stereo-not-paired')) failure = e;
    }
  }
  if (dissolved) {
    // Same as doDissolveStereo: the undone pair's name is forgotten (#1579).
    try { await setPairName(pair, ''); } catch {}
    flashStereoMsg(`<div class="setup-ok">${escapeHtml(t('multiroom.stereoDissolved'))}</div>`);
  } else if (unconfirmed) {
    // Not an error and not a success. The agent sent the teardown and the
    // speaker did not confirm it came apart, so the honest thing is to say that
    // and let the user look.
    state.stereoMsg = `<div class="setup-warn">${escapeHtml(t('multiroom.stereoUndoUnconfirmed'))}</div>`;
  } else if (failure) {
    state.stereoMsg = `<div class="setup-err">${escapeHtml(t('multiroom.formFailed', { err: String(failure) }))}</div>`;
  } else {
    flashStereoMsg(`<div class="setup-warn">${escapeHtml(t('multiroom.stereoNothingToUndo'))}</div>`);
  }
  finishAction();
}

// fillPairBalance shows the pair's balance as information, and says where to
// change it. Asked from the pair's MASTER whichever half is selected: only the
// master reports one, and only the master takes the write (#70).
async function fillPairBalance(pair, boxes) {
  const el = document.getElementById('pairBalance');
  if (!el || !pair) return;
  const master = pairMemberBoxes(pair, boxes).map(x => x.box)
    .find(b => b && String(b.deviceID || '').toUpperCase() === String(pair.master || '').toUpperCase());
  const src = master || pairMemberBoxes(pair, boxes).map(x => x.box).find(Boolean);
  if (!src || src.kind === 'stock') return;
  const v = await readBoxBalance(src);
  if (v === null) return;
  pairBalanceText = balanceLabel(v) + '. ' + t('controls.balanceInSettings');
  pairBalanceMaster = String(pair.master || '').toUpperCase();
  el.textContent = pairBalanceText;
  el.hidden = false;
}
