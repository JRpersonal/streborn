// consolehint.js: the hint for a CineMate in a multiroom group (#2755).
//
// Bose's own firmware on it can switch to its software update about a second
// after it joins a group. The group falls apart and the console shows DOWNLOAD
// until it is unplugged; an owner saw the same with the Bose app. STR cannot
// repair that from the adapter, so it says what helps wherever a group is
// picked, and blocks nothing.
//
// No DOM and no binding, so both layouts and the tests can use it.

// The home theater consoles, the same rule as consoleModelRE in
// internal/webui/consoleinput.go (consolehint.test.js compares the two).
const CONSOLE_MODEL = /cinemate|\bsoundtouch (120|130|220|520)\b/;

export function isConsoleModel(model) {
  return CONSOLE_MODEL.test(String(model || '').toLowerCase());
}

// hasConsoleGroup reports whether these speakers are a group (two or more)
// with such a console in it, as its main speaker or as a member.
export function hasConsoleGroup(boxes) {
  const list = (boxes || []).filter(Boolean);
  return list.length > 1 && list.some((b) => isConsoleModel(b.model || b.type));
}

// The hang ends the group within seconds, and the owner needs the hint after
// that. So it stays this long after the group was sent, even with the group gone.
const KEEP_MS = 5 * 60 * 1000;
const sentAt = new Map(); // main speaker's host -> when a group with a console was sent

// noteConsoleGroup is called with every group sent to a main speaker; one
// without a console, or none at all, ends the hint.
export function noteConsoleGroup(masterHost, boxes, now = Date.now()) {
  if (hasConsoleGroup(boxes)) sentAt.set(masterHost, now);
  else sentAt.delete(masterHost);
}

// consoleHintDue: the hint for the group boxes led by masterHost.
export function consoleHintDue(masterHost, boxes, now = Date.now()) {
  return hasConsoleGroup(boxes) || (sentAt.has(masterHost) && now - sentAt.get(masterHost) < KEEP_MS);
}
