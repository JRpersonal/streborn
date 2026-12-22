// speakerautopick.js: which speaker the app controls when nobody chose one in
// this session. Both shells end here (views/boxpicker.js renderBoxSelect after
// every list change, and main.js bootFromCache before the first search), so
// the app opens with a speaker selected instead of a "No speaker chosen" card
// whose only way out was the speaker list.
//
//   1. The speaker you chose last (lastBoxDeviceID, a deviceID, never the
//      address, which changes), whenever it is listed: also while it is not
//      reachable, the list keeps its record through the grace and the player
//      says it is not reachable instead of jumping to another speaker.
//   2. Else the first speaker with STR in the list's display order (state.boxes
//      is sorted by name) that is reachable. Picked for you, so it is not
//      remembered as your choice. Only on a list the search delivered: the
//      list cache painted at the start carries no reachability (state.js
//      strips it), so a guess there could select a speaker that is switched
//      off.
//   3. Else none: no speaker with STR is listed or none of them answers, and
//      the states of shell2/state.js say which.
//
// A choice made in this session is never overridden. The only switch away
// from a selected speaker: one picked by rule 2 gives way to the speaker you
// chose last once that one turns up reachable (a start without the list cache,
// where the search found another speaker first), as long as you did not
// choose one.

// controllable is a speaker this app can drive: listed with an address and
// running STR. A Bose original only leads into Setup.
export function controllable(b) {
  return !!(b && b.host && b.kind !== 'stock');
}

// autoPickSpeaker is the speaker of rules 1 to 3 (null for 3).
//   boxes   state.boxes, in display order
//   lastID  the deviceID of the speaker chosen last (loadLastBox)
//   live    the list came from the search (false: the start's cache, rule 1 only)
export function autoPickSpeaker(boxes, lastID, { live = true } = {}) {
  const list = (boxes || []).filter(controllable);
  const last = lastID ? list.find((b) => b.deviceID === lastID) : null;
  if (last) return last;
  if (!live) return null;
  return list.find((b) => !b.offline) || null;
}

// nextAutoPick says which speaker to select now, or null to leave the
// selection as it is.
//   current     state.currentBox
//   autoID      the deviceID of the speaker rule 2 picked (state.speakerAutoPickID)
//   userChose   a speaker was chosen by hand in this session
//   boxes       state.boxes
//   lastID      loadLastBox()
//   live        the list came from the search (state.boxesLive)
export function nextAutoPick({ current = null, autoID = '', userChose = false, boxes = [], lastID = '', live = true } = {}) {
  if (!current) return autoPickSpeaker(boxes, lastID, { live });
  if (userChose || !autoID || !lastID) return null;
  if (current.deviceID !== autoID || current.deviceID === lastID) return null;
  const last = (boxes || []).filter(controllable).find((b) => b.deviceID === lastID);
  return last && !last.offline ? last : null;
}
