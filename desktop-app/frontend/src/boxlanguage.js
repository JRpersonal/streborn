// boxlanguage.js: saving a speaker's own language (Speaker settings > Language)
// and checking that the speaker kept it.
//
// The Wave SoundTouch takes a language write and sets itself back to English
// within 26 to 183 ms, every time: a user bundle from 2026-07-25 and a mail on
// 2026-12-06 showed seven German saves in four minutes, each followed by the
// speaker's own "languageUpdated 3" (the agent logs it as "sysLanguage
// overwritten right after a change"). The app answered every one of them with
// "Language set to Deutsch" and wrote Deutsch into the "Currently set" line, so
// the speaker looked German until the next visit showed English again.
//
// So a save is not a success until the speaker says so: after the write the
// app waits a moment, reads the language back once, and reports what the
// speaker actually holds. One read per save, nothing on a timer.
//
// Everything here takes its I/O as arguments, so the decision can be tested
// without a speaker.
import { sleep as realSleep } from './utils.js';

// LANG_SETTLE_MS is how long the speaker gets before the read-back. The Wave's
// revert lands within 200 ms; five times that leaves room for a slow speaker
// without keeping the Save button busy for long.
export const LANG_SETTLE_MS = 1000;

// boxLanguageVerdict compares what was asked for with what the speaker reports
// afterwards. 'kept': the speaker holds the new value. 'reverted': it answered
// with a different language. 'unknown': no usable answer, so nothing can be
// said beyond the write itself having gone through.
export function boxLanguageVerdict(requested, reported) {
  const want = parseInt(requested, 10);
  const got = parseInt(reported, 10);
  if (!Number.isFinite(got) || got <= 0) return 'unknown';
  return got === want ? 'kept' : 'reverted';
}

// saveBoxLanguage writes value to the speaker and reads it back once after
// settleMs. A failed write throws, as before. A failed read-back is not an
// error: the write was accepted, the speaker just did not answer the check.
// Returns { verdict, reported } with reported as the string the speaker gave.
export async function saveBoxLanguage({ host, value, set, get, sleep = realSleep, settleMs = LANG_SETTLE_MS }) {
  await set(host, value);
  await sleep(settleMs);
  let reported = '';
  try {
    reported = String((await get(host)) || '');
  } catch (_) {
    return { verdict: 'unknown', reported: '' };
  }
  return { verdict: boxLanguageVerdict(value, reported), reported };
}
