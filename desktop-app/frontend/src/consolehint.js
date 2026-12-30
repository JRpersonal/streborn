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

export const isConsoleBox = (b) => !!b && isConsoleModel(b.model || b.type);

// A group (two speakers or more) with such a console in it, as its main
// speaker or as a member.
const hasConsole = (boxes) => boxes.filter(Boolean).length > 1 && boxes.some(isConsoleBox);

// The hang ends the group within seconds, and the owner needs the hint after
// that, whichever speaker they look at. So it stays this long after a group
// with a console was formed, unless the group is taken apart on purpose.
const KEEP_MS = 5 * 60 * 1000;
let formedAt = 0;

// noteConsoleGroup: these speakers were just formed into a group.
export function noteConsoleGroup(boxes) {
  if (hasConsole(boxes)) formedAt = Date.now();
}

export function clearConsoleHint() { formedAt = 0; }

// consoleHintDue: the hint beside this group, live or being picked.
export function consoleHintDue(boxes) {
  return hasConsole(boxes) || Date.now() - formedAt < KEEP_MS;
}
