// speakertile.js: what one speaker's tile says about it, as plain flags.
//
// Two places draw a speaker with its live state: the speaker picker on the
// Music tab (renderBoxSelect in main.js) and the sidebar speaker list of the UI 2.0
// preview (shell2/rooms.js). They must never disagree about whether a speaker
// is playing, offline or due an update, so both read the flags from here and
// only the markup differs.
//
// Pure: everything it needs comes in through ctx, so vitest covers it without
// a DOM, the Wails runtime or main.js.
//
//   ctx.currentBox          the speaker the Music tab controls (or null)
//   ctx.nowPlayState        that speaker's last play state from the status poll
//   ctx.nowSource           that speaker's last source ('STANDBY' when asleep)
//   ctx.boxPlaying          { deviceID: bool } from the every-speaker poll
//   ctx.needsUpdate(b)      boxNeedsUpdate from main.js
//   ctx.cannotReachInternet(b)  boxCannotReachInternet from nointernet.js
//   ctx.stereoPairs         live pairs (groups.js stereoPairsOf)
//   ctx.installHolds        { host: hold } of speakers an update from this app
//                           is still finishing on (installhold.js)
//
// Whether an update from this app runs on a speaker right now comes from
// updaterunning.js, which main.js keeps (#1764); whether one is still starting
// up comes from strstarting.js, which main.js feeds as well (#2096).

import { inStereoPair } from './groups.js';
import { isUpdateRunning } from './updaterunning.js';
import { isStrStarting } from './strstarting.js';
import { isPlaying } from './boxes.js';

export function speakerTileState(b, ctx = {}) {
  const box = b || {};
  const stock = box.kind === 'stock';
  const offline = !!box.offline;
  const cur = ctx.currentBox;
  const isCurrent = !!(cur && cur.host === box.host);
  // The selected box is marked live from nowPlayState (no poll lag); the others
  // from the refreshBoxPlaying poll. Exactly the rule behind the picker's small
  // speaker icon on a tile whose speaker is playing.
  const playing = !!((ctx.boxPlaying && ctx.boxPlaying[box.deviceID])
    || (isCurrent && isPlaying(ctx.nowPlayState)));
  const standby = isCurrent && !playing
    && (ctx.nowSource === 'STANDBY' || ctx.nowPlayState === 'STANDBY_STATE');
  const pairs = ctx.stereoPairs || [];
  // An update from this app is still finishing on it: the agent is silent
  // because it is restarting into the new version, so the speaker looks stock
  // (or "STR not running") without being either, and nothing may invite an
  // install on it (field case 2026-10-30).
  const holds = ctx.installHolds || {};
  const updateFinishing = stock && !offline && !!box.host
    && Object.prototype.hasOwnProperty.call(holds, box.host) && !!holds[box.host];
  return {
    offline,
    stock,
    // A box STR once ran on whose agent went silent while the stock firmware
    // still answers: a repair, not a first install. Not while an update is
    // finishing on it, which is neither.
    strNotRunning: stock && !updateFinishing && !!box.strNotRunning,
    // A speaker without STR whose firmware is too old for the install
    // (discovery_probe.go): the firmware update comes first.
    firmwareTooOld: stock && !!box.firmwareTooOld,
    // A speaker STR ran on whose Bose side answers again while its agent is
    // not up yet, inside the start-up window (strstarting.js, #2096): it says
    // "STR starting", not "STR not running", and offers no install.
    strStarting: !offline && !updateFinishing && !isUpdateRunning(box.host) && isStrStarting(box),
    updateFinishing,
    // An update from this app runs on it right now: it uploads and restarts,
    // so it may look offline or stock for a while, and must not be used.
    updateRunning: isUpdateRunning(box.host),
    playing,
    // Stock speakers have no agent to update and no agent to ask about the
    // internet, so both chips are STR-only.
    needsUpdate: !stock && typeof ctx.needsUpdate === 'function' && !!ctx.needsUpdate(box),
    noInternet: !stock && typeof ctx.cannotReachInternet === 'function' && !!ctx.cannotReachInternet(box),
    isCurrent,
    standby,
    inStereoPair: !stock && pairs.some((p) => inStereoPair(box, p)),
  };
}
