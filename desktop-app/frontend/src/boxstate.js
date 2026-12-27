// Pure readers of a discovered speaker record's STR state, shared by the views
// and unit-tested without a DOM. The record shape is BoxInfo from the Go side
// (desktop-app/app_discovery.go).

// answersWithoutSTR reports whether the speaker's Bose firmware answered while
// the STR agent on it did not: a record discovery already degraded to "STR not
// running", a plain stock record, or this refresh's transient strSilent marker
// (stock :8090 answered, agent port silent, box still counted as STR). False
// for a record that is missing or offline, which is the genuine "nothing
// answers, unplug it" case. Speaker Settings uses this to pick the honest
// ending for its reconnect loop (2026-09-06 report: a stock speaker that was
// answering fine got the "agent died, unplug the speaker" panel).
export function answersWithoutSTR(rec) {
  if (!rec || rec.offline) return false;
  return !!(rec.strSilent || rec.strNotRunning || rec.kind === 'stock');
}

// modelWithoutDisplay names the models that have no front display at all, so
// nothing can ever show there, whatever the firmware answers: the SoundTouch
// 10 (#299), the Wireless Link Adapter (#635, its firmware answers
// /clockDisplay like any speaker's) and the SA-4 / SA-5 amplifiers. The Wave
// is NOT on the list: its segment display shows the time. The clock section
// (views/settings/sound.js) and the Display tab of a speaker's page in UI 2.0
// (shell2/speakers/routes.js speakerTabs) both go by it.
export function modelWithoutDisplay(model) {
  const m = String(model || '');
  return /\b10\b/.test(m) || /wireless\s*link/i.test(m) || /\bSA-?[45]\b/i.test(m);
}

// boxIsPi reports whether the speaker is the STR Raspberry Pi speaker
// (internal/pispeaker): its agent answers piSpeaker "true" in
// /api/agent/version. A Pi has no hardware keys, so the app hides every key
// control and the Keys and alarms tab for it (pimode.js, shell2/speakers/
// routes.js, views/settings.js).
export function boxIsPi(box) {
  return !!box && (box.piSpeaker === true || box.piSpeaker === 'true');
}

// displayTrackState reads the agent's /api/box/display-track answer: true or
// false when the speaker said, null when it did not. A failed read used to come
// out as false, so a speaker that was restarting showed "Off" while it was on
// and pushing titles to its display (#1083).
export function displayTrackState(r) {
  if (!r || typeof r.enabled !== 'boolean') return null;
  return r.enabled;
}

// displayTrackOnPanel says whether the speaker draws the track on its panel
// itself (no re-buffering, so no warning about audio gaps). Only an explicit
// true counts: an older agent or a failed read keeps the warning, which is the
// safe side.
export function displayTrackOnPanel(r) {
  return !!r && r.onPanel === true;
}

// displayTrackOffered says whether the display-track setting belongs on this
// speaker at all. Only an explicit supported:false hides it: the agent says so
// on a Wave, whose segment display shows neither STR's panel nor a title
// (#1305). Older agents always said true, and a failed read keeps the section.
export function displayTrackOffered(r) {
  return !(r && r.supported === false);
}

// displayMessagesState reads the agent's /api/box/display-messages answer for
// the "short message on the speaker display" setting. show is true only when
// the speaker said it has a display (the setting does nothing elsewhere);
// enabled is true/false, or null when unreadable (same rule as the display
// track, #1083); last is the text of the last message shown, or ''.
export function displayMessagesState(r) {
  if (!r || typeof r !== 'object') return { show: false, enabled: null, last: '' };
  const last = r.lastShown && typeof r.lastShown.text === 'string' ? r.lastShown.text : '';
  return {
    show: r.hasDisplay === true,
    enabled: typeof r.enabled === 'boolean' ? r.enabled : null,
    last,
  };
}

// displaySplashState reads the agent's /api/box/display-splash answer for the
// STR logo animation on the speaker display. show is true only when the agent
// said it can draw on this speaker's panel; enabled is true/false, or null
// when unreadable (same rule as the display track, #1083).
export function displaySplashState(r) {
  if (!r || typeof r !== 'object') return { show: false, enabled: null };
  return {
    show: r.supported === true,
    enabled: typeof r.enabled === 'boolean' ? r.enabled : null,
  };
}

// displayNoticesState reads the agent's /api/box/display-notices answer for
// STR's short notices on the speaker display (a saved key, an empty key, ...).
// Same rule as the splash: show only where the agent can draw on the panel,
// enabled true/false or null when unreadable.
export function displayNoticesState(r) {
  return displaySplashState(r);
}

// folderKeysFromTopState reads the agent's /api/box/folder-keys-from-top
// answer: whether every music folder or playlist key starts at track 1
// (#2488). Every agent that knows the setting says supported; an older one
// answers 404 and the section stays hidden. enabled is true/false, or null
// when unreadable.
export function folderKeysFromTopState(r) {
  return displaySplashState(r);
}

// batteryState reads the agent's /api/box/battery answer. show only on a
// speaker with a battery (the Portable); enabled is the low-battery chime,
// true/false or null when unreadable. percent is null until the agent has a
// reading, and state is 'battery', 'charging' or 'mains'.
export function batteryState(r) {
  if (!r || typeof r !== 'object') return { show: false, enabled: null, percent: null, state: '' };
  const known = r.known === true && typeof r.percent === 'number';
  return {
    show: r.supported === true,
    enabled: typeof r.warnTone === 'boolean' ? r.warnTone : null,
    percent: known ? r.percent : null,
    state: known && typeof r.state === 'string' ? r.state : '',
  };
}

// identifyOutcome turns the IdentifyBox answer into what the app says:
// 'shown' (look at the speaker), 'no-display' (this model has no display STR
// can draw on), 'old-agent' (update STR on the speaker first), 'busy' (a game
// holds the display), or 'failed' for anything unreadable.
export function identifyOutcome(r) {
  if (!r || typeof r !== 'object') return 'failed';
  if (r.shown === true) return 'shown';
  switch (r.reason) {
    case 'no display': return 'no-display';
    case 'old agent': return 'old-agent';
    case 'busy': return 'busy';
    default: return 'failed';
  }
}

// arcadeState reads the app's GetArcade answer for the hidden games on the
// speaker display. The Go side already lists only games that were played, so
// the app never names a game before somebody found it; this checks that again
// and cleans every field. The screenshot is used only when it is a PNG data
// URL (it ends up in an img src).
export function arcadeState(list) {
  const num = (v) => (Number.isFinite(Number(v)) && Number(v) >= 0 ? Math.floor(Number(v)) : 0);
  const games = (Array.isArray(list) ? list : [])
    .filter((g) => g && typeof g === 'object' && /^[a-z0-9-]+$/.test(g.id || '') && Number(g.rounds) > 0)
    .map((g) => ({
      id: g.id,
      title: titleCase(typeof g.title === 'string' && g.title ? g.title : g.id),
      best: num(g.best),
      last: num(g.last),
      rows: num(g.lastRows),
      screenshot: typeof g.screenshot === 'string' && /^data:image\/png;base64,[A-Za-z0-9+/=]+$/.test(g.screenshot)
        ? g.screenshot : '',
    }));
  return { show: games.length > 0, games };
}

// boxRecordChange compares the selected speaker's record with this refresh's
// record for the same speaker (matched by deviceID) and says what changed:
// 'none', 'port' when only the agent port moved (same host, version and name),
// or 'changed' for anything else that matters (IP, version after an OTA,
// rename). A speaker that answers on both :8888 and :17008 could come back on
// the other port every minute; treating that as a changed speaker reset the
// now-playing state, cleared the search results and hid the track progress
// bar once a minute (#1190). A port-only change just re-points the record.
export function boxRecordChange(prev, fresh) {
  if (!prev || !fresh) return 'changed';
  if (fresh.host !== prev.host
      || fresh.version !== prev.version
      || fresh.friendlyName !== prev.friendlyName) return 'changed';
  return fresh.port !== prev.port ? 'port' : 'none';
}

function titleCase(s) {
  return s.charAt(0).toUpperCase() + s.slice(1).toLowerCase();
}
