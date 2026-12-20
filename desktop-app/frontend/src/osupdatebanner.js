// The "your system was updated, and now no speaker answers" banner (#2671).
//
// After the update to macOS 27.3 the app found none of the speakers it had
// found the day before: the update had reset the Local Network permission, and
// nothing on screen said so. The backend (osupdatehint.go) remembers the system
// version the app last reached a speaker on and reports a pending hint when
// that version changed and speakers were known. This decides whether the
// banner shows and what it says, so that can be tested without a DOM.

// OS_UPDATE_WAIT_MS is how long after the start the app keeps looking before
// it calls the speakers lost. The first sweep alone takes about 16 s, and a
// Wi-Fi that is still coming up after the update's restart needs a moment more.
export const OS_UPDATE_WAIT_MS = 40000;

// osUpdatePlatformKey maps runtime.GOOS onto the advice it gets.
export function osUpdatePlatformKey(platform) {
  if (platform === 'darwin') return 'mac';
  if (platform === 'windows') return 'windows';
  return 'linux';
}

// osUpdateBannerView returns null when no banner belongs on screen, otherwise
// its title and text. It shows only when the backend has a pending hint, the
// user did not close it, no speaker answered, the first sweep is back, and the
// wait above has passed.
export function osUpdateBannerView(hint, t, { speakersFound = false, firstSweepDone = false, sinceStartMs = 0, dismissed = false } = {}) {
  if (dismissed || !hint || !hint.pending) return null;
  if (speakersFound) return null;
  if (!firstSweepDone || sinceStartMs < OS_UPDATE_WAIT_MS) return null;
  const key = osUpdatePlatformKey(hint.platform);
  return { title: t(`osUpdate.title.${key}`), text: t(`osUpdate.text.${key}`) };
}

// osUpdateShouldResolve: a speaker answered while the hint was pending, so the
// backend stores the new system version and the hint is over for good.
export function osUpdateShouldResolve(hint, speakersFound) {
  return !!(hint && hint.pending && speakersFound);
}
