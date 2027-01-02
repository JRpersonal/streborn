// state.js — central application state plus localStorage helpers.
//
// Imported from practically every module; always import as `{ state }`
// so that mutations land on the single shared instance rather than a
// copy.

export const state = {
  view: 'box',
  boxes: [],
  currentBox: null,
  // How currentBox came to be (speakerautopick.js): the deviceID of a speaker
  // the app picked for you because the one chosen last was not listed, and
  // whether a speaker was chosen by hand in this session (never overridden).
  speakerAutoPickID: '',
  speakerUserChose: false,
  // state.boxes came from the search at least once (applyBoxList), not only
  // from the list cache painted at the start.
  boxesLive: false,
  // Identity of the stereo pair the balance display was last read for, so
  // forming or dissolving a pair re-reads it while an unchanged pair does not.
  lastBalancePair: null,
  // Recently-played view scope (#221): an explicit speaker pick instead of
  // implicitly following the Music-tab box. recentAllBoxes merges every STR
  // speaker; otherwise recentBoxKey (deviceID or host:port) selects one, falling
  // back to currentBox until the user picks from the dropdown.
  recentAllBoxes: false,
  recentTab: 'recent',   // the Recent view's tab: 'recent' or 'saved' (#2686)
  recentBoxKey: null,
  settingsBox: null,   // The box whose settings are currently being edited
  wifiCopy: {},        // host -> the last attempt to keep STR's copy of its Wi-Fi (wificopy.js)
  presets: [],
  boxPresets: [],      // the box's OWN presets (incl. foreign sources like Deezer)
  presetRow: 1,        // the row of keys the grid shows: 1 = pressed once, 2 = pressed twice (#1110)
  boxSnapshot: null,   // agent's pre-takeover snapshot (warns about lost cloud sources like Deezer)
  searchResults: [],
  drives: [],
  selectedDrive: null,
  // Set right after a successful prepare+eject. While set,
  // refreshDrives() hides that path from the list until it either
  // disappears (physical pull) or comes back with a valid FAT32
  // mount. Prevents the wizard re-rendering the ejected stick as
  // "unknown format". Cleared by the "search again" button.
  justEjectedPath: null,
  appInfo: null,
  nowLocation: '',     // current stream URL from now_playing
  nowName: '',         // current itemName from now_playing
  nowPlayState: '',    // current PlayState
  nowIcon: '',         // last known station logo (favicon)
  nowUUID: '',         // last radio-browser UUID
  // lastAppPlay is the ad-hoc radio station the APP itself last started
  // ({url, name, icon, bitrate, uuid, homepage, at}). A long-press save
  // prefers this fresh record over the box-reported now-playing, because an
  // agent-side wake resume racing the play can leave the box briefly
  // reporting the PREVIOUS preset (#252). Cleared by preset recalls and by
  // failed plays; null when the app has not started a station itself.
  lastAppPlay: null,
  // lastLibraryPlay is the single music-library track the app last started from
  // the Library ({url, name, art, source, artist, album, at}). A long-press
  // save while the speaker still plays that URL stores it with its media
  // server, the way the Library star button does (#1065); the now-playing bar
  // shows its artist and album while it plays (#1394). Cleared by preset
  // recalls, radio plays and folder plays.
  lastLibraryPlay: null,
  queue: null,         // current box play queue: {active, pos, shuffle, repeat, items[]} or null
  optimisticUntil: 0,  // timestamp until which refreshStatus trusts our optimistic state over the box
  optimisticBaseUntil: 0, // the click's own 6 s, the floor a returned press on a sleeping speaker keeps (#2722)
  optimisticQueueInFlight: 0, // play() generation of a library key press still waiting for PlaySlot (#1767)
  presetErrors: {},    // slot → last error message (rendered red)
  presetRetrying: {},  // slot → ms when the agent's retry grace of a stuck Spotify key ends (#2228)
  presetServerOff: {}, // slot → true when that error is the server-off refusal (serveralive.js)
  searchOrder: 'votes',
  // searchCountry is the user's pinned country filter on the Music
  // tab. We persist the last pick across app restarts so the choice
  // is preserved (issue #86) and we do NOT bias new installs to a
  // single country: empty means "all countries" until the stick
  // region pull (loadStickRegion) sets a sensible default OR the
  // user manually picks one.
  searchCountry: loadSearchCountry(),
  searchLang: '',
  searchTag: '',       // active genre chip
  searchOnlyOK: true,
  searchOnlyBose: true,
  searchOffset: 0,
  searchLastMode: 'top', // "top" or "search" — for "load more"
  // searchListOpen: a list was opened into the result panel (and not blanked
  // since), so the Top / Favorites / Pandora button of searchLastMode looks
  // pressed. The mode alone defaults to 'top' before anything is shown (#1521).
  searchListOpen: false,
  searchLastQuery: '',
  // searchRelaxed: the last fetch only found results after the backend
  // relaxed the quality filters (entries may be unverified). Drives the
  // dismissible hint above the results; both reset on every fresh search.
  searchRelaxed: false,
  searchRelaxedDismissed: false,
  // addStationGuideAuto: the "add a missing station" guide above the results
  // was unfolded by the renderer because a search found nothing, so the next
  // search that does return stations may fold it again. Stays false while the
  // user has it open by their own click.
  addStationGuideAuto: false,
  tags: [],            // cache of top tags for chips
  languages: [],       // cache of languages
  // Pending names: box ID -> { name, until } — after a local rename
  // we override every mDNS entry with this for up to 90 s. Long enough
  // until the stick re-announces its TXT record.
  pendingNames: {},
  // Music tab volume slider busy flag + grace period — prevents the
  // 2 s auto refresh in refreshStatus from yanking the slider thumb
  // out from under the user while they are dragging. Initialized
  // here so every module starts from a consistent value; UI code in
  // views/playback.js flips it at runtime.
  musicVolBusy: false,
  musicVolUntil: 0,
  // showMoreGenres: user clicked "more" on the genre chip row
  showMoreGenres: false,
  // otaInProgress is set true at the start of doBoxUpdate (in
  // main.js) and reset when the OTA verify poll exits. The SSH
  // recommendation banner reads it: while an OTA is in flight, the
  // box reboots through a window where SSH is open but the user
  // must NOT reboot manually (it would interrupt the agent restart
  // and may leave the box in a half-flashed state). Without this
  // flag the banner appears with its prominent "Reboot now" button
  // exactly during the OTA reboot window, tempting users into the
  // exactly wrong action.
  otaInProgress: false,
  // ui2Shell is true once the UI 2.0 preview shell is mounted (shell2/mount.js).
  // False with the preview off, and then nothing reads it differently.
  ui2Shell: false,
  // setupTarget is the speaker the USB-stick prep flow is currently
  // bound to. Set by the user via the target picker at the top of
  // the Setup view; cleared on view-switch only when discoverBoxes
  // confirms the previously selected box is no longer reachable
  // (otherwise a brief mDNS gap would keep yanking the choice from
  // the user). Shape:
  //   { kind: 'str' | 'stock' | 'factory-reset', box: BoxInfo | null }
  // box is null only for kind === 'factory-reset'. Without an
  // explicit target the wizard refuses to start so users do not
  // accidentally prepare a stick "into the void" and then have the
  // install step land on the wrong speaker.
  setupTarget: null,
  // Speakers an update from this app is still finishing on, as
  // { host: { host, sinceSec, remainingSec } } from the InstallHolds binding
  // (installhold.js). The setup picker refreshes it on every render; while a
  // speaker is in it, nothing offers that speaker an install.
  installHolds: {},

  // ---- Everything below was created by its first assignment until every
  // field was declared here (a write to a field this literal does not
  // name fails state.fields.test.js). A typed default is given
  // only where every reader treats it exactly like the missing field it
  // replaces. `undefined` is deliberate everywhere else: a reader tells
  // "never set" from the value the code resets the field to (a strict
  // comparison, a default parameter), or hands the value on, and a tidier
  // default would change behaviour.

  // -- Discovery and the speaker list
  discovery: null,            // { phase: 'searching' | 'done' | 'failed', error, at, last | found }; null before the first search
  boxPlaying: undefined,      // deviceID -> plays right now, replaced by every refreshBoxPlaying round
  boxNow: undefined,          // deviceID -> { name, source, location } of what it plays or paused, from the same refreshBoxPlaying round
  boxNowLine: undefined,      // deviceID -> { source, station } of what it plays, from the same round (UI 2.0 sidebar search)
  boxPlayingBusy: false,      // a refreshBoxPlaying round is in flight
  boxPaused: undefined,       // deviceID -> paused (not in standby), read in the same round; the UI 2.0 sidebar offers Play on it
  boxPlayAction: undefined,   // deviceID -> what the player's Play would do there ('pause' | 'wake' | 'resume', playbutton.js), same round; the UI 2.0 sidebar's Play follows it
  boxPlayReadAt: undefined,   // deviceID -> start (ms) of the last refreshBoxPlaying round that read it successfully
  speakerIssueParts: null,    // the parts speakerIssues is built from, merged per reporter
  speakerIssues: undefined,   // per-speaker attention items (shell2/attention.js speakerIssuesFrom)
  speakerIssuesSig: undefined, // JSON of speakerIssues at the last repaint

  // -- What the selected speaker plays (views/music)
  nowSource: undefined,       // now_playing source ("TUNEIN", "STANDBY", ...); '' once reset
  nowSourceAccount: undefined, // its sourceAccount; '' once reset
  nowTitle: undefined,        // live track title of a proxied radio stream; '' once reset
  nowTitleSwapped: false,     // the user swapped artist and title for this station
  nowBitrate: undefined,      // measured kbit/s of the running stream; 0 once reset
  lastStatusHTML: undefined,  // the status line as last painted; '' once reset
  activePresetSlot: undefined, // index of the lit key in the grid; null while none is lit
  presetRev: undefined,       // the agent's preset revision at the last read (a number once read)

  // -- Optimistic play of a music-library key (#1767)
  optimisticQueueSlot: undefined,    // the pressed slot; null once confirmed or dropped
  optimisticQueuePrevLoc: undefined, // what played before the press

  // -- Spotify
  spotifyNow: undefined,      // the engine's now-playing snapshot; null while Spotify is not playing
  spotifyNowGen: 0,           // bumped by every reset, so a late reply is recognised as stale
  spotifyRecall: undefined,   // the recall still settling ({ uri, ... }) or null
  lastSpotifyNowFetch: 0,     // Date.now() of the last SpotifyNowPlaying call
  spotifyPlayModes: null,     // { shuffle, repeat } of the playing Spotify playlist, null when unknown (#2058)
  spotifyPlayModeUnsupported: null, // host -> true when the agent cannot do the shuffle/repeat press
  spotifyPlayModePressAt: 0,  // Date.now() of the last shuffle/repeat press on a Spotify playlist
  nowBoxSpotify: undefined,   // the speaker's NATIVE Spotify track, or null
  nowBoxSong: null,           // the song the speaker's own Pandora client names ({ track, artist, album }), or null (#2374)
  nowServiceArt: [],          // the pictures the speaker's own service client names for the song, best first (nowcover.js serviceCovers)
  nowSpotifySlot: undefined,  // the key the playing Spotify context belongs to, or null
  spotifyAccountNames: undefined, // account id -> display name, merged from the replies
  spotifyKeyUsable: null,     // host -> can this speaker play Spotify keys (cache, created on first use)
  spotifyKeyUsablePending: undefined, // host a usability check is running for; '' once done
  spotifyPremiumRequired: false, // the last reply said the account is not Premium
  spotifyRefusal: null,       // { host, port, ...refusal } while the engine refuses to play
  musicServicesTab: '',       // the Music services tab the owner chose this session ('' = the default, views/mstabs.js)
  nativeSpotifyWarned: undefined, // the warn key the native-Spotify notice was last shown for
  stuckBuf: null,             // tracker of a speaker that hangs in buffering (stuckbuffering.js)
  keyNotes: null,             // { host, notes } what Spotify key presses ended with in the background (keyoutcome.js)
  keyFreeNote: null,          // { host, note } the last press of a free account's key that Spotify refused (views/music/keynote.js)
  keyNotesSeen: null,         // the "shown once" record of those notes, loaded on first use (views/music/keynote.js)

  // -- Volume
  desiredVolume: null,        // the level the user last set, re-applied after a wake
  desiredPairLevels: null,    // { key, levels } the pair slider last gave the two halves
  groupVolBusy: '',           // id of the group or per-speaker slider being dragged, '' without one
  muteUntil: 0,               // timestamp until which the mute button trusts the click over the speaker

  // -- Search
  searchMinBitrate: 0,        // minimum-bitrate filter of the result list (0 = off)

  // -- Groups and stereo pairs (views/multiroom.js, groups.js)
  zoneLive: undefined,        // deviceID -> the speaker's zone answer; created by the first poll or paint
  zoneSlaves: undefined,      // deviceID -> ticked as a member in the editor; created by the first paint
  zoneMaster: undefined,      // deviceID of the main speaker in the editor
  zoneMasterPicked: false,    // the star was set by hand and waits for the live group to follow
  zoneMasterHandPick: undefined, // the deviceID the user starred, to tell it from the automatic star
  zonePermanent: false,       // "fixed group" is ticked
  zoneMsg: '',                // the note under the group editor (HTML)
  stereoLeft: undefined,      // deviceID picked as the left half
  stereoRight: undefined,     // deviceID picked as the right half
  stereoName: undefined,      // the pair name being typed; deleted when the pick changes
  stereoMsg: '',              // the note under the pair editor (HTML)
  staleStereo: [],            // confirmed findings of a pair only one half still remembers (stalestereo.js)

  // -- Updates
  otaTargetHost: undefined,   // host being updated, '__batch__' for update-all; null once finished
  otaTargetName: undefined,   // its name for the "already running" toast; null once finished
  appUpdateVersion: '',       // version of the app update on offer
  wingetFailure: null,        // { text } after a failed winget update
  wingetFallbackStarted: false, // that update was continued from the download

  // -- Setup and settings
  sessionPrep: null,          // { ssid, pass } of the stick prepared in this session
  setupDoneOpen: false,       // the "already set up" group of the target picker is unfolded
  settingsReconnect: null,    // { attempts, max, timer } while Settings waits for a speaker to come back
  strRemovedHost: null,       // host STR was just removed from, until Settings showed the result
  strRemovedBose: null,       // { host, ok } when that removal was asked to put the Bose settings back
  strRemovedLeftover: null,   // { host, paths } when that removal left files behind on the speaker
};

// Persistent box selection: deviceID in localStorage, reloaded after
// app restart so the previously controlled box stays focused.
export function loadLastBox() {
  try { return localStorage.getItem('lastBoxDeviceID') || null; } catch { return null; }
}
export function saveLastBox(id) {
  try { localStorage.setItem('lastBoxDeviceID', id || ''); } catch {}
}

// Persistent Music-tab country filter (issue #86). Stored as ISO-3166
// alpha-2; empty string means "all countries". Hoisted above `state`
// so the initial state literal can call loadSearchCountry().
export function loadSearchCountry() {
  try { return localStorage.getItem('searchCountry') || ''; } catch { return ''; }
}
export function saveSearchCountry(cc) {
  try { localStorage.setItem('searchCountry', cc || ''); } catch {}
}

// isRoutableHost returns true if a string looks like a host we could
// reasonably reach over the local network. Filters out:
//   - empty strings
//   - 203.0.113/24 (RFC 5737 TEST-NET-3, the Bose box's USB gadget
//     interface — announced by mDNS but never routable from the LAN)
//   - 0.0.0.0 / 255.255.255.255 and other obviously invalid values
//   - 127/8 loopback
// Hostnames (containing a dot but no all-digit segments, e.g.
// "rhino.local") are passed through.
function isRoutableHost(h) {
  if (!h || typeof h !== 'string') return false;
  if (h.startsWith('203.0.113.')) return false;
  if (h.startsWith('127.')) return false;
  if (h === '0.0.0.0' || h === '255.255.255.255') return false;
  return true;
}

// Persistent cache of the last seen box list. Lets the app render
// the box selector immediately on launch or tab switch without
// waiting 4 seconds for mDNS. discoverBoxes() refreshes in the
// background and overwrites.
//
// Filters poisoned cache entries on read. An older build of the app
// could have written a box with host=203.0.113.x (USB gadget IP)
// before the pickReachableIP filter existed; without filtering here
// the bad entry survives every relaunch and breaks the volume slider
// and preset playback until the next successful discovery overwrite.
// A speaker's momentary CONDITION is not part of its identity and must not
// survive in the cache. Reported by a user whose speaker had refused every
// station days earlier: the warning was still on screen after the fault was
// fixed, after the speaker was restarted, and after the app was restarted,
// because it was being read back out of this cache on every launch. His
// speaker reported boxHealth ok and no refusal at all; the state lived on his
// PC, which is why restarting the speaker could never help.
//
// The cache exists so the speaker list appears instantly instead of after four
// seconds of mDNS. Names, addresses and models are worth keeping for that.
// Anything that says how a speaker is doing RIGHT NOW is not, and discovery
// fills it in a moment later anyway.
const TRANSIENT_BOX_FIELDS = ['storm1036', 'storm1036SinceSec', 'recallRefusal',
  'recallRefusalSinceSec', 'boxHealth', 'conflictingMod', 'foreignCloudURL', 'updateAvailable',
  'noWifi', 'wedged', 'offline', 'offlineSinceSec', 'unreachable', 'otaPending', 'internet', 'internetReason',
  'speakerNameUnsafe', 'weakWifiDropout', 'weakWifiDropoutAgeSec',
  // A fault of the speaker itself (speakerfaults.js): the agent's live reading.
  'speakerFaults',
  // A refused key press: the speaker reports it for an hour, this cache would
  // show it again at every start until the first refresh.
  'holdRefusedSource', 'holdRefusedSlot', 'holdRefusedOnKey', 'groupKeyError', 'groupKeyErrorKind',
  // The Wi-Fi symbol's reading (wifisignal.js): a moment, re-read by the app.
  'wifiSignal', 'wifiLink'];

function withoutTransientState(b) {
  const out = { ...b };
  for (const k of TRANSIENT_BOX_FIELDS) delete out[k];
  return out;
}

export function loadCachedBoxes() {
  try {
    const raw = localStorage.getItem('cachedBoxes');
    if (!raw) return [];
    const arr = JSON.parse(raw);
    if (!Array.isArray(arr)) return [];
    return arr.filter(b => b && isRoutableHost(b.host)).map(withoutTransientState);
  } catch { return []; }
}
export function saveCachedBoxes(list) {
  try {
    // Stripped on the way in as well, so a cache written by this version
    // cannot carry a condition forward even if the reader ever changes.
    const clean = (list || [])
      .filter(b => b && isRoutableHost(b.host))
      .map(withoutTransientState);
    localStorage.setItem('cachedBoxes', JSON.stringify(clean));
  } catch {}
}
