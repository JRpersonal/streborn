// speakerlevels.js: what the app knows of each speaker's volume, and the one
// way a slider or a press on - and + moves it.
//
// The same speaker can be moved by the player's slider, a stereo pair's, the
// group's, its own row under Levels and the speaker settings, and by its remote
// and its keys. Each control used to keep a number of its own, so one of them
// could work out a step from a level the speaker had long left: turned down to 5
// at the speaker, one press on - sent 35. Here every speaker has one level, and
// the rules are the same for all controls:
//
//   - Down never makes a speaker louder. Every move down, by a press or by a
//     slider, starts from a level read from the speaker AFTER it, however fresh
//     the one known is: it may have been turned down by hand in between. The
//     read comes after the levels still on their way to it. Moves made meanwhile
//     go out together. Down waits for this as long as it takes.
//   - Up starts from a level read or sent within the last seconds (isFresh), an
//     older one is read first. It waits STEP_READ_MS and turns up by STEP_PILE_UP
//     at most, because music that gets louder long after the press, or by twelve
//     presses at once, is the jump nobody asked for.
//   - Every speaker waits for itself only: one that is slow does not hold up a
//     group, and its own steps are applied to it when it answers.
//   - While a level is still on its way and the speaker does not take it, up goes
//     no further than STEP_PILE_UP above it, and after a second not at all.
//   - A read that failed, or a level the speaker did not take, leaves its level
//     unknown. Nothing is worked out from it, and the user is told (say).
//
// No DOM here: the controls paint what onChange and onWait report.

// STEP_FRESH_MS is how long a level counts as the speaker's after it was read or
// sent. The status poll runs every 5 s while the Music tab plays and every 15 s
// otherwise, and a preset started out of standby is exactly the "otherwise": the
// speaker's level moves (the start volume, its own level coming back) while the
// slider waits up to 15 s for its next read (#2181).
export const STEP_FRESH_MS = 3000;

// STEP_READ_MS is how long a press on + waits for the level, or for the speaker
// to take the one before.
export const STEP_READ_MS = 1000;

// STEP_PILE_UP is how far the presses made meanwhile may turn it up, together.
export const STEP_PILE_UP = 3;

// A level on its way to the speaker, or just taken, is ahead of any read.
const JUST_SENT_MS = 1200;
// How often a waiting press looks whether it is still wanted.
const LOOK_MS = 50;

const clamp = (v) => Math.max(0, Math.min(100, Math.round(v)));

// createSpeakerLevels(read, write):
//   read(host, port)  the speaker's level and mute, as BoxVolume answers
//   write             the per-speaker throttle (pairVolume.js makePerHostThrottle)
export function createSpeakerLevels({ read, write }) {
  const speakers = new Map();
  const changed = [];
  const waiting = [];
  let say = () => {};
  // The speaker a move of ours is being sent to right now.
  let sending = null;

  // level  what the speaker is at, null while that is not known
  // shown  the last level known, for the sliders while it is not
  // at     when it was read or sent
  // want   the level without the ends of the scale: a speaker of a group that
  //        ran into 0 gets its distance back when the group is turned up again
  // sent   the last level sent to it, null when it was not taken
  // reads  how many times it was asked
  // refused  a level of the drag going on was not taken
  // held   a drag is moving it: a level it did not take is made up for by the
  //        next one
  // wait   the moves that wait for the read that is out
  const of = (host) => {
    if (!speakers.has(host)) speakers.set(host, { level: null, shown: null, at: 0, want: 0, held: false, missedAt: 0, port: 0, reading: null, askedAt: 0, reads: 0, sent: null, refused: false, wait: null });
    return speakers.get(host);
  };
  const tell = (host, cause) => { for (const fn of changed) fn(host, cause); };

  function setLevel(s, v, want = v) {
    s.level = v;
    s.shown = v;
    s.want = want;
    s.at = Date.now();
  }

  function endWait(host, s) {
    const w = s.wait;
    s.wait = null;
    if (!w) return;
    clearInterval(w.look);
    for (const fn of waiting) fn(host, false);
  }

  function isFresh(host, now = Date.now()) {
    const s = speakers.get(host);
    return !!s && s.level !== null && (write.touchedSince(now - JUST_SENT_MS, host) || now - s.at <= STEP_FRESH_MS);
  }

  // heard is told of every level any slider sends, and null for one the speaker
  // did not take.
  function heard(host, level, port) {
    const s = of(host);
    s.port = port;
    s.sent = level;
    s.refused = level === null;
    if (level !== null) {
      if (sending !== host) {
        setLevel(s, level);
        // Whoever set a level outright meant that one.
        endWait(host, s);
      }
      tell(host, 'sent');
      return;
    }
    s.missedAt = Date.now();
    if (s.held) return;
    s.level = null;
    say(host);
    // Asked in the same moment, the answer would count as older than the write.
    setTimeout(() => { readLevel({ host, port }); }, LOOK_MS);
  }

  function send(box, v, want) {
    const s = of(box.host);
    s.port = box.port;
    setLevel(s, v, want);
    sending = box.host;
    try { write(box.host, box.port, v); } finally { sending = null; }
  }

  // apply moves a speaker whose level is known by d.
  function apply(box, d, { drag = false, group = false, moved } = {}) {
    const s = of(box.host);
    // Out of a group, a speaker at the end of the scale has no way to go back.
    let want = (group ? s.want : s.level) + d;
    let v = clamp(want);
    // want can be ahead of the speaker, and down is never louder than it is.
    if (d < 0 && v > s.level) {
      v = s.level;
      if (!s.held) want = v;
    }
    if (d > 0 && !drag) {
      const open = write.open(box.host);
      if (open && v > s.level) {
        const most = Date.now() - open.at < STEP_READ_MS ? open.level + STEP_PILE_UP : s.level;
        if (v > most) {
          if (most <= s.level) { say(box.host); return; }
          v = most;
          want = most;
        }
      }
    }
    if (v === s.level && !group) return;
    // A level at the end of the scale is sent again: the speaker may have been
    // moved at itself.
    if (moved) moved(v);
    send(box, v, group ? want : v);
  }

  // serve takes the waiting moves of a speaker to it once its level is known.
  async function serve(box, s, w) {
    const over = () => s.wait !== w;
    for (;;) {
      if (w.down) await write.idle(box.host);
      if (over()) return;
      const r = await readLevel(box);
      if (over()) return;
      // A level was sent meanwhile: down asks where that brought it.
      if (w.down ? r.passed || r.no <= w.after : !r.passed && r.askedAt < w.from - STEP_READ_MS) continue;
      if (s.level === null) {
        endWait(box.host, s);
        if (w.steps) say(box.host);
        return;
      }
      // Just taken, the speaker may still report the level from before.
      if (w.down && s.sent !== null && s.sent < s.level && write.touchedSince(Date.now() - JUST_SENT_MS, box.host)) setLevel(s, s.sent);
      const by = w.opts.drag ? w.by : Math.min(w.by, STEP_PILE_UP);
      endWait(box.host, s);
      if (by && w.opts.still()) apply(box, by, w.opts);
      return;
    }
  }

  // readLevel asks a speaker for its level. A read that is still out is waited
  // for, not repeated. It answers { data, level, no, askedAt, passed }: level is
  // null when there is none, or when the speaker was sent another one since
  // (passed), no counts the reads of this speaker.
  function readLevel(box) {
    const s = of(box.host);
    s.port = box.port;
    if (s.reading) return s.reading;
    const askedAt = Date.now();
    s.askedAt = askedAt;
    const no = ++s.reads;
    const mark = write.mark(box.host);
    const busy = !!write.open(box.host);
    s.reading = (async () => {
      let data = null;
      try { data = await read(box.host, box.port); } catch {}
      s.reading = null;
      const v = data && data.value;
      if (busy || write.mark(box.host) !== mark) {
        // It did not take what it was sent meanwhile: where it is now is not known.
        if (s.level === null && !write.open(box.host)) return readLevel(box);
        return { data, level: null, no, askedAt, passed: true };
      }
      const known = typeof v === 'number' && v >= 0;
      if (known) {
        const keep = s.refused && s.held ? true : (s.held || isFresh(box.host)) && clamp(s.want) === v;
        setLevel(s, v, keep ? s.want : v);
        // An answer that took long may be as old as the question.
        if (Date.now() - askedAt > STEP_FRESH_MS) s.at = askedAt;
      } else {
        s.level = null;
        s.missedAt = Date.now();
      }
      tell(box.host, 'read');
      return { data, level: known ? v : null, no, askedAt, passed: false };
    })();
    return s.reading;
  }

  // shift moves a speaker by d, up or down.
  //   still()  whether the user still has it before them; when not, a waiting
  //            move is dropped for good
  //   drag     a slider is being moved, not pressed
  //   group    it moves together with others and keeps its distance to them
  //   moved(v) hears the level when it goes out
  function shift(box, d, opts) {
    if (!d) return;
    const s = of(box.host);
    if (opts.drag) s.held = true;
    if (d > 0 && !s.wait && isFresh(box.host)) {
      apply(box, d, opts);
      return;
    }
    const now = Date.now();
    // A slider asks a speaker that does not answer now and then, not at every
    // pixel. It stays where it is and comes along from there.
    if (opts.drag && !s.wait && !s.reading && s.level === null && now - s.missedAt <= STEP_FRESH_MS) return;
    const first = !s.wait;
    if (first) {
      const w = { by: 0, from: now, upAt: 0, steps: false, down: false, after: 0, opts };
      s.wait = w;
      w.look = setInterval(() => {
        if (!w.opts.still()) { endWait(box.host, s); return; }
        if (w.by > 0 && Date.now() - w.upAt >= STEP_READ_MS) {
          endWait(box.host, s);
          if (w.steps) say(box.host);
        }
      }, LOOK_MS);
    }
    const w = s.wait;
    w.opts = opts;
    if (d < 0 && !w.down) {
      w.down = true;
      w.after = s.reads;
    }
    if (w.by <= 0 && w.by + d > 0) w.upAt = now;
    w.by += d;
    if (!opts.drag && !w.steps) {
      w.steps = true;
      for (const fn of waiting) fn(box.host, true);
    }
    if (first) serve(box, s, w);
  }

  // slide is a slider that says a level outright, one speaker's own, moved from
  // one value to another. Under the pointer that level is what the user wants. A
  // key or a wheel notch down is a press on minus: the number on the slider may
  // be older than the speaker's.
  function slide(box, from, to, { pointer, ...opts }) {
    if (pointer || to >= from || to === 0) {
      if (opts.moved) opts.moved(to);
      setOutright(box, to);
    } else {
      shift(box, to - from, opts);
    }
  }

  function setOutright(box, v) {
    of(box.host).port = box.port;
    write(box.host, box.port, clamp(v));
  }

  const waits = (host) => {
    const s = speakers.get(host);
    return !!(s && s.wait && s.wait.steps);
  };

  // loudest is where the slider of several speakers stands, null when none of
  // their levels is known. One that a press waits for, or that has not answered
  // for a second, counts only when there is no other: its old number would
  // stand there while the others move.
  function loudest(hosts) {
    const max = (list) => {
      const levels = list.map((h) => of(h).level).filter((v) => v !== null);
      return levels.length ? Math.max(...levels) : null;
    };
    const late = (h) => (waits(h) && !isFresh(h)) || (!!of(h).reading && !isFresh(h) && Date.now() - of(h).askedAt > STEP_READ_MS);
    const here = max(hosts.filter((h) => !late(h)));
    return here === null ? max(hosts) : here;
  }

  return {
    heard,
    loudest,
    isFresh,
    read: readLevel,
    shift,
    // set sends a level outright.
    set: setOutright,
    slide,
    // zero is the bottom of a relative slider: every speaker goes there, also one
    // whose level is not known.
    zero: (box, d) => {
      const s = of(box.host);
      endWait(box.host, s);
      send(box, 0, s.level === null ? 0 : Math.min(0, s.want + d));
    },
    level: (host) => (speakers.has(host) ? speakers.get(host).level : null),
    shown: (host) => (speakers.has(host) ? speakers.get(host).shown : null),
    waits,
    // note is a level sent past the throttle.
    note: (host, v) => { setLevel(of(host), v); tell(host, 'sent'); },
    // release ends a drag. A level that did not arrive in it is not known.
    release: () => {
      for (const [host, s] of speakers) {
        if (!s.held) continue;
        s.held = false;
        s.refused = false;
        // What it did not take in the drag is over with it.
        if (s.level !== null && clamp(s.want) !== s.level) s.want = s.level;
        if (s.missedAt >= s.at && s.level !== null) {
          s.level = null;
          say(host);
          readLevel({ host, port: s.port });
        }
      }
    },
    onChange: (fn) => { changed.push(fn); },
    onWait: (fn) => { waiting.push(fn); },
    onSay: (fn) => { say = fn; },
  };
}
