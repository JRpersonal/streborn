// App update for a copy winget installed (JRpersonal.STReborn).
//
// winget goes first: the backend (UpdateViaWinget) asks winget whether it
// already offers the version, starts `winget upgrade` in a hidden helper and
// quits; the helper starts the app again once winget is done. winget-pkgs is
// days behind a release (and has missed some), so in every other case the
// answer is a fallback and the update continues from the normal download,
// exactly like a copy that was downloaded by hand (see winget.go). Nobody is
// told to wait for winget or to type a command into a terminal.
//
// These helpers only decide what happens next, so they run without a DOM.

// wingetOutcomeView turns UpdateViaWinget's answer into the next step:
//   { kind: 'started', text }   winget runs, the app is about to close
//   { kind: 'download' }        update from the download instead, right away
// Anything that is not a clear "started" is a download: a garbled answer must
// not leave the user with no update at all.
export function wingetOutcomeView(result, t) {
  const r = (result && typeof result === 'object') ? result : {};
  if (r.started === true && r.fallback !== true) return { kind: 'started', text: t('banner.wingetStarted') };
  return { kind: 'download' };
}

// wingetFailureView is the note after a winget upgrade the previous run started
// came back with an error: the update continues from the download, and this
// line says why it is running again. null when there is nothing to say.
export function wingetFailureView(failure, t) {
  if (!failure || typeof failure !== 'object' || !failure.failed) return null;
  return { kind: 'failed', text: t('banner.wingetFallback', { code: String(failure.exitCode || '?') }) };
}
