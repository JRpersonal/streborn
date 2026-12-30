// Did the wake of a speaker stop because the user switched it off meanwhile?
//
// The agent answers 409 then, and WakeBox passes it on as "status 409: ...".
// That is final: asking again would be a new wake and switch the speaker on.
export function isSwitchedOffError(e) {
  return /\bstatus 409\b/.test(String((e && e.message) || e || ''));
}
