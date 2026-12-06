// views/settings/sleeptimermodel.js: the speaker's sleep timer, as the app
// sees it. The timer itself runs on the speaker (internal/webui/sleeptimer.go,
// GET/POST /api/box/sleep): it switches the speaker, or its whole group, off
// after a while, fading the music out over the last two minutes. The app only
// sets it, cancels it and says how long it still runs.
//
// The speaker is asked when the timer's card is drawn, when the player's More
// menu opens and after a change, never on a timer: the answer is a deadline,
// and the minutes left are counted down here from that, the way the phone
// page does. A GET only reads the agent's memory and never touches the
// speaker, but a page left open overnight must still not be the reason a
// speaker never reaches deep standby.
//
// Both places that show the timer (Keys and alarms, and More in the player)
// read the one record per speaker kept here, so a timer started in one shows
// in the other at once.

// SLEEP_CHOICES: the minutes on offer. The phone page offers 15, 30 and 60,
// the remote key steps through the same three; the app adds 45 and 90.
export const SLEEP_CHOICES = Object.freeze([15, 30, 45, 60, 90]);
export const SLEEP_DEFAULT = 30;

// readSleep turns the agent's answer into { active, remainingSec, minutes,
// group }, or null when it is no timer state at all: an agent without the
// endpoint answers its web UI as a string, or nothing.
export function readSleep(ans) {
  if (!ans || typeof ans !== 'object' || typeof ans.active !== 'boolean') return null;
  const sec = Math.max(0, Math.floor(Number(ans.remainingSec) || 0));
  return {
    active: ans.active && sec > 0,
    remainingSec: ans.active ? sec : 0,
    minutes: Math.max(0, Math.floor(Number(ans.minutes) || 0)),
    group: !!ans.group,
  };
}

// entryFrom is the record kept per speaker: the deadline as a point in time
// (epoch ms, 0 = not armed), which choice it was armed with, and whether it
// switches the group off.
export function entryFrom(st, now = Date.now()) {
  if (!st || !st.active) return { endsAt: 0, minutes: 0, group: false };
  return { endsAt: now + st.remainingSec * 1000, minutes: st.minutes, group: st.group };
}

// isArmed: a deadline that has passed means the timer fired (or the speaker
// stood down because it was already off), so it is not shown as running.
export function isArmed(entry, now = Date.now()) {
  return !!entry && entry.endsAt > now;
}

// minutesLeft in whole minutes, rounded up: "in 23 min" until the last
// minute. The exact second is worth nothing on a control whose whole point is
// "in a while", and counting it would need a timer every second.
export function minutesLeft(entry, now = Date.now()) {
  if (!isArmed(entry, now)) return 0;
  return Math.ceil((entry.endsAt - now) / 60000);
}

// leftText is the line under the choices while the timer runs, '' when it
// does not.
export function leftText(entry, t, now = Date.now()) {
  if (!isArmed(entry, now)) return '';
  const ms = entry.endsAt - now;
  if (ms < 60000) return t(entry.group ? 'sleepTimer.leftGroupSoon' : 'sleepTimer.leftSoon');
  return t(entry.group ? 'sleepTimer.leftGroup' : 'sleepTimer.left', { n: minutesLeft(entry, now) });
}

export function choiceLabel(n, t) {
  return t('sleepTimer.min', { n });
}

// sleepBody is what POST /api/box/sleep takes. minutes 0 cancels; the phone
// page cancels the same way, which every agent with the timer understands.
export function sleepBody(minutes, group) {
  const n = Math.max(0, Math.floor(Number(minutes) || 0));
  return { minutes: n, group: n > 0 && !!group };
}

// ---------------------------------------------------------------------------
// The shared record and the calls. fetchFn is boxFetch(box, path, opts) from
// api.js, handed in so the tests need no network.

const entries = new Map(); // host -> entry
const listeners = new Set();

export function sleepEntry(host) {
  return entries.get(host) || { endsAt: 0, minutes: 0, group: false };
}

// onSleepChange registers a repaint; it returns the function that removes it.
export function onSleepChange(fn) {
  listeners.add(fn);
  ensureSleepTick();
  return () => listeners.delete(fn);
}

function notify(host) {
  for (const fn of [...listeners]) {
    try { fn(host); } catch (_) { /* one view's repaint never stops another's */ }
  }
}

function store(host, st) {
  entries.set(host, entryFrom(st));
  notify(host);
  ensureSleepTick();
}

async function body(r) {
  const text = await r.text();
  try { return JSON.parse(text); } catch { return text; }
}

// loadSleep reads the timer. It answers 'ok', 'unsupported' (the agent has no
// timer) or 'unreachable'.
export async function loadSleep(box, fetchFn) {
  if (!box || !box.host) return 'unreachable';
  let st;
  try {
    const r = await fetchFn(box, '/api/box/sleep');
    st = r && r.ok ? readSleep(await body(r)) : null;
  } catch {
    return 'unreachable';
  }
  if (!st) return 'unsupported';
  store(box.host, st);
  return 'ok';
}

// setSleep arms the timer (minutes > 0) or cancels it (0). It answers true
// when the speaker took it, judged by the state it answers with: an armed
// timer for a start, any timer state for a cancel.
export async function setSleep(box, minutes, group, fetchFn) {
  if (!box || !box.host) return false;
  const req = sleepBody(minutes, group);
  let st;
  try {
    const r = await fetchFn(box, '/api/box/sleep', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(req),
    });
    st = r && r.ok ? readSleep(await body(r)) : null;
  } catch {
    return false;
  }
  if (!st || (req.minutes > 0 && !st.active)) return false;
  store(box.host, st);
  return true;
}

// The ticker: once a minute, while a timer runs and something shows it, the
// views repaint their line from the deadline (notify with host ''). No request
// goes out, and with no timer left running it stops itself.
const TICK_MS = 60 * 1000;
let tick = null;
function ensureSleepTick() {
  if (tick || !listeners.size || ![...entries.values()].some((e) => isArmed(e))) return;
  tick = setInterval(() => {
    notify('');
    if (!listeners.size || ![...entries.values()].some((e) => isArmed(e))) {
      clearInterval(tick);
      tick = null;
    }
  }, TICK_MS);
}

// For the tests.
export function resetSleepState() {
  entries.clear();
  listeners.clear();
  if (tick) clearInterval(tick);
  tick = null;
}
