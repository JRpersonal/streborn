// speakerfaults.js: faults of the speaker itself that its agent is certain of
// (internal/webui/speakerfaults.go), said in plain words where the owner
// looks: in the classic issue banner, and in UI 2.0 on the speaker's row, its
// card in Speakers and the top of its Overview (shell2/attention.js).
//
// The agent reports stable codes in /api/agent/version as speakerFaults,
// comma-separated, only while a fault holds, and raises one only when its
// rule is certain (no single glitch ever does). The first: a Portable whose
// battery no longer answers (2026-12-06, a Portable that played a station
// with the display working and stayed silent; the owner searched for days).
// The second: a speaker in a group that keeps losing the sound its group's
// main speaker sends it (#2300, a follower on another mesh access point than
// the main speaker). The group plays on, so that one is a notice, not an
// error.
//
// A code this app does not know (a newer agent) is ignored: it is never
// shown as raw text. No buttons: what the owner can do is in the sentence.

// FAULTS maps each known code to its words and to whether it keeps the
// speaker from playing (the danger colour of the attention chip).
export const FAULTS = Object.freeze({
  'battery-no-answer': Object.freeze({
    title: 'speaker.faultBatteryTitle',
    text: 'speaker.faultBatteryText',
    blocking: true,
  }),
  'group-audio-lost': Object.freeze({
    title: 'speaker.faultGroupAudioTitle',
    text: 'speaker.faultGroupAudioText',
    blocking: false,
  }),
});

const known = (code) => Object.prototype.hasOwnProperty.call(FAULTS, code);

// speakerFaultCodes: the known fault codes a box reports, in the agent's
// order. None for a speaker the app cannot reach right now (its reading is
// not fresh) or a stock box. A speaker that also needs a power cycle keeps
// its fault: the battery's silence is the agent's own reading, not a symptom
// of the stuck firmware, and the owner needs both sentences.
export function speakerFaultCodes(box) {
  if (!box || box.offline || box.kind === 'stock') return [];
  const raw = typeof box.speakerFaults === 'string' ? box.speakerFaults : '';
  const out = [];
  for (const c of raw.split(',')) {
    const code = c.trim();
    if (code && known(code) && !out.includes(code)) out.push(code);
  }
  return out;
}

// speakerFaultBoxes: the boxes with at least one known fault.
export function speakerFaultBoxes(boxes) {
  return (boxes || []).filter((b) => speakerFaultCodes(b).length > 0);
}

// faultBlocking: whether a code keeps the speaker from playing.
export function faultBlocking(code) {
  return !!(known(code) && FAULTS[code].blocking);
}

// faultText: the i18n keys of a code's title (with {{name}}) and text, or
// null for a code this app does not know.
export function faultText(code) {
  return known(code) ? FAULTS[code] : null;
}
