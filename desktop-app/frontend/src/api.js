// api.js — single entry point for talking to the backend.
//
// Re-exports the Wails-generated bindings (so view modules do not
// need to know the wailsjs path) and adds a couple of HTTP helpers
// for the agent endpoints that are not yet wrapped on the Go side
// (status XML, radio search, etc.).

export {
  DiscoverBoxes,
  RefreshKnownBoxes,
  AddBoxByIP,
  RemoveSpeakerFromList,
  GetPresets,
  SetPreset,
  RenamePreset,
  DeletePreset,
  PlaySlot,
  PlayURL,
  StartQueue,
  QueueNext,
  QueuePrev,
  QueueShuffle,
  QueueRepeat,
  GetQueue,
  PhoneQR,
  PhoneAddressFor,
  StickerImage,
  SaveStickerPDF,
  RebootBox,
  RepairSpeakerName,
  ClearUpdateIntent,
  PendingUpdateIntent,
  UpdateFailureReport,
  CheckSpeaker,
  TrackPosition,
  RemoveConflictingMod,
  WakeBox,
  SyncBoxPresets,
  PushStereoPairNameToBox,
  BoxPresets,
  BoxSnapshot,
  RestoreBoxSnapshot,
  RecallBoxPreset,
  CopyPresetsAcrossBoxes,
  CopyPresetKeysAcrossBoxes,
  GetBoxFirmware,
  GetFirmwareGuide,
  FlashBoseFirmware,
  BoxInstallReachable,
  InstallHolds,
  Pause,
  Resume,
  Stop,
  Next,
  Prev,
  Status,
  ListDrives,
  WriteStickFiles,
  FormatStick,
  StickVersion,
  CheckStick,
  StickConfigs,
  AppInfo,
  EjectDrive,
  BoxAgentVersion,
  BoxStoragePreflight,
  BoxRestartPlan,
  UpdateBoxAgent,
  RecordOTAOutcome,
  ClassifyOTAResult,
  WriteWLANConfig,
  WriteRegionConfig,
  WriteNameConfig,
  WriteLangConfig,
  SetAppLocale,
  SuggestBoxLanguage,
  ListWiFiProfiles,
  BoxWifiScan,
  TryWiFiPassword,
  ListBoxMediaServers,
  EnableBoxMediaServer,
  DisableBoxMediaServer,
  CurrentWiFi,
  CheckAppUpdate,
  NewerCopyNextToThisOne,
  ConsumeStableNameNotice,
  ExportBackup,
  ResolveStationLogo,
  BoxSettings,
  SetBoxName,
  SetBoxVolume,
  SetBoxBass,
  SelectBoxSource,
  GetClockDisplay,
  SetClockDisplay,
  GetClockFormat24,
  GetClockBrightness,
  SetClockBrightness,
  SetStandbyClock,
  GetBoxLanguage,
  SetBoxLanguage,
  GetAirplayOpt,
  SetAirplayOpt,
  BoxSSHStatus,
  SetBoxSSHPersistent,
  RestoreGroupAfterUpdate,
  GetResumeOnPowerOn,
  SetResumeOnPowerOn,
  GetDisplayTrack,
  SetDisplayTrack,
  GetDisplayClock,
  SetDisplayClock,
  GetDisplayMessages,
  SetDisplayMessages,
  GetDisplaySplash,
  SetDisplaySplash,
  GetArcade,
  OpenArcadeThread,
  SaveArcadeScreenshot,
  AnnounceExample,
  SendAnnounce,
  Translate,
  ResolveUpdateAsset,
  DownloadUpdate,
  ApplyUpdate,
  UpdateViaWinget,
  ConsumeWingetUpgradeFailure,
  RevealUpdateFile,
  GetAppFlag,
  SetAppFlag,
  GetStereoPairName,
  SetStereoPairName,
  RescuedSpeakerCount,
  FeatureWishes,
  GetWebhooks,
  SetWebhooks,
  SaveWebhookConfig,
  GetGroupKeys,
  SaveGroupKeys,
  RunSavedGroup,
  SetSavedGroupAutostart,
  GetKeyActions,
  SaveKeyActions,
  TestWebhook,
  TestWebhookAction,
  StreamBitrate,
  StreamTitle,
  StreamTitleInfo,
  SetStreamTitleSwap,
  SpotifyBitrate,
  SpotifyQuality,
  SetSpotifyQuality,
  SpotifyNowPlaying,
  SaveSpotifyPreset,
  SaveLibraryPreset,
  SaveFolderPreset,
  RecentPlayed,
  ClearRecent,
  DeleteRecentCard,
  SaveDiagnosticBundle,
  GetLogFilePath,
  CheckStereoBeforeInstall,
  DissolvePairBeforeInstall,
  RestorePairAfterInstall,
  RepairInstallViaSSH,
  RadioSearch,
  RadioTags,
  RadioLanguages,
  RadioVote,
  RadioClick,
  TrueFactoryReset,
  UninstallSTR,
  UninstallSTRRestoreBose,
  BoseBackupFor,
  ProbeSetupAP,
  PushWLANToBox,
  ListMediaServers,
  BrowseLibrary,
  AddMediaServerByURL,
  RemoveManualMediaServer,
  LogClientError,
  GetZoneState,
  FormZone,
  DissolveZone,
  ForgetPermanentGroup,
  DissolveStereoPair,
  SyncSpotifyLogin,
  SyncSpotifyLoginFrom,
  SyncAllSpotifyLogins,
  SpotifyStoredLogins,
} from '../wailsjs/go/main/App';

export { BrowserOpenURL, ClipboardSetText, EventsOn, EventsOff, WindowIsMinimised } from '../wailsjs/runtime/runtime';

// Optional bindings. The wailsjs bindings are regenerated only when the Go
// backend and the frontend are built together, so a frontend change that
// starts using a brand-new Go method must not name-import it above: the named
// re-export would fail to build against the older generated App module. The
// namespace import below always builds; the wrapper turns a missing binding
// into a rejected promise carrying MISSING_BINDING so callers can fall back
// to the older binding set instead of crashing.
import * as AppBindings from '../wailsjs/go/main/App';

const MISSING_BINDING = 'STR_MISSING_BINDING';

// isMissingBinding says whether a rejection came from calling an optional
// binding that this build's generated bindings do not have (as opposed to a
// real backend failure, which callers must surface, not silently fall back on).
export function isMissingBinding(err) {
  if (!err) return false;
  if (err.code === MISSING_BINDING) return true;
  return String(err.message || err).includes(MISSING_BINDING);
}

function callOptionalBinding(name, args) {
  const fn = AppBindings[name];
  if (typeof fn !== 'function') {
    const e = new Error(`${MISSING_BINDING}: ${name} is not available in this build`);
    e.code = MISSING_BINDING;
    return Promise.reject(e);
  }
  return fn(...args);
}

// RemoveGroupMember takes ONE speaker out of a saved permanent group, leaving
// the rest of the group standing. An optional binding, per the note above: it
// is brand new, so naming it in the re-export list at the top would break the
// frontend build against an older generated App module.
export function RemoveGroupMember(masterHost, masterPort, memberIP) {
  return callOptionalBinding('RemoveGroupMember', [masterHost, masterPort, memberIP]);
}

// MobileBeta reads the switch for the mobile app beta (mobileapp.js):
// { state, ios, androidGroup, androidOptIn, feedback, iosStore, androidStore }.
// Optional binding, per the note above; a build without it answers "off".
export function MobileBeta() {
  return callOptionalBinding('MobileBeta', []);
}

// ForgetSpotifyLogins removes every Spotify login one speaker holds (#2533) and
// resolves to { accounts } or { tooOld: true } for an agent without the
// removal. Optional binding, per the note above.
export function ForgetSpotifyLogins(host, port) {
  return callOptionalBinding('ForgetSpotifyLogins', [host, port]);
}

// ForgetSpotifyLogin removes one account's login from a speaker (#2584) and
// resolves to { removed } or { tooOld: true }. Optional binding, per the note
// above.
export function ForgetSpotifyLogin(host, port, account) {
  return callOptionalBinding('ForgetSpotifyLogin', [host, port, account]);
}

// SetDisplayTrackBrief sets how long the track stays on the speaker's panel:
// only a few seconds after each change, or always (#2230). Optional binding,
// per the note above.
export function SetDisplayTrackBrief(host, port, brief) {
  return callOptionalBinding('SetDisplayTrackBrief', [host, port, brief]);
}

// SeekTrack jumps to a second of the playing music-library track (discussion
// #1207). Optional binding, per the note above.
export function SeekTrack(host, port, positionSec) {
  return callOptionalBinding('SeekTrack', [host, port, positionSec]);
}

// GetDonateCard / SetDonateCard read and store the donate card's look ('card'
// or 'cup', donatecup.js) in the app's own settings, so it survives an
// update or a WebView storage reset. Optional bindings, per the note above.
export function GetDonateCard() {
  return callOptionalBinding('GetDonateCard', []);
}
export function SetDonateCard(look) {
  return callOptionalBinding('SetDonateCard', [look]);
}

// SpotifyPlayMode presses the player's shuffle ('shuffle') or repeat
// ('repeat') button for the Spotify playlist the speaker plays (#2058) and
// resolves to { shuffle, repeat } after the step. Optional binding, per the
// note above.
export function SpotifyPlayMode(host, port, action) {
  return callOptionalBinding('SpotifyPlayMode', [host, port, action]);
}

// QueueServerAlive tells a speaker that a music server announced itself again,
// so its "music server not responding" line clears (#1890). Optional binding,
// per the note above.
export function QueueServerAlive(host, port, location) {
  return callOptionalBinding('QueueServerAlive', [host, port, location]);
}

// PreviewPresetKeyCopy says, per chosen key, what copying those keys to one
// speaker would do there (copied, replacing a station, already the same, on
// another key there, not kept), without writing anything. UI 2.0 shows it
// before the copy. Optional binding, per the note above.
export function PreviewPresetKeyCopy(srcHost, srcPort, dstHost, dstPort, slots) {
  return callOptionalBinding('PreviewPresetKeyCopy', [srcHost, srcPort, dstHost, dstPort, slots]);
}

// PreviewKeyShare says, per chosen key on another speaker, what sharing one
// key there would do, without writing anything; ShareKey writes it onto one
// key of one other speaker (app_presets_keyshare.go). Optional bindings, per
// the note above.
export function PreviewKeyShare(srcHost, srcPort, srcSlot, targets) {
  return callOptionalBinding('PreviewKeyShare', [srcHost, srcPort, srcSlot, targets]);
}
export function ShareKey(srcHost, srcPort, srcSlot, dstHost, dstPort, dstSlot) {
  return callOptionalBinding('ShareKey', [srcHost, srcPort, srcSlot, dstHost, dstPort, dstSlot]);
}

// LibraryRefusedServers lists the media servers that refused to describe
// themselves to this PC in the recent scans (a SOAP fault where the device
// description belongs), so the Library can say why they are missing. Optional
// binding, per the note above.
export function LibraryRefusedServers() {
  return callOptionalBinding('LibraryRefusedServers', []);
}

// LibraryUSBNotices lists the USB sticks the last Library scan found in a
// speaker but could not offer (an install stick, not FAT32, ...), as
// {speaker, code}. Optional binding, per the note above.
export function LibraryUSBNotices() {
  return callOptionalBinding('LibraryUSBNotices', []);
}

// LibraryFolder is one folder of a media server as the server describes it:
// its title, class and cover, for a folder the UI 2.0 player leads to without
// a trail walked to it. Optional binding, per the note above.
export function LibraryFolder(udn, objectID) {
  return callOptionalBinding('LibraryFolder', [udn, objectID]);
}

// SearchLibrary searches the whole library of every media server the app
// knows, narrowed to any, album, artist or title (#1325). Optional binding,
// per the note above.
export function SearchLibrary(query, field) {
  return callOptionalBinding('SearchLibrary', [query, field]);
}

// CheckFirewall reports whether Windows Firewall blocks this app (cached on the
// backend; force asks for a fresh read), AllowThroughFirewall replaces the
// block with allow rules in one administrator step. Optional bindings, per the
// note above.
export function CheckFirewall(force) {
  return callOptionalBinding('CheckFirewall', [!!force]);
}

// GetOSUpdateHint says whether the system was updated since the app last
// reached a speaker; ResolveOSUpdateHint ends that hint once a speaker answers
// or the user closes the banner (osupdatehint.go, #2671). Optional bindings,
// per the note above.
export function GetOSUpdateHint() {
  return callOptionalBinding('GetOSUpdateHint', []);
}
export function ResolveOSUpdateHint(reason) {
  return callOptionalBinding('ResolveOSUpdateHint', [reason || '']);
}

// LastCrash says whether the last session ended in a crash the user has not
// been told about; MarkCrashSeen ends that note (crashdetect.go). Optional
// bindings, per the note above.
export function LastCrash() {
  return callOptionalBinding('LastCrash', []);
}
export function MarkCrashSeen(id) {
  return callOptionalBinding('MarkCrashSeen', [id || '']);
}

// The firmware ladder (fwladder.js): the step-by-step update for very old
// speaker firmware. Optional bindings, per the note above.
export function GetFirmwareLadder(host) {
  return callOptionalBinding('GetFirmwareLadder', [host || '']);
}
export function GetFirmwareLadderManual(model, moduleType, version, bluetooth) {
  return callOptionalBinding('GetFirmwareLadderManual', [model || '', moduleType || '', version || '', bluetooth || '']);
}
export function PrepareFirmwareStick(stepId, drivePath) {
  return callOptionalBinding('PrepareFirmwareStick', [stepId, drivePath]);
}
export function PrepareFirmwareStickFromFile(stepId, drivePath, localPath) {
  return callOptionalBinding('PrepareFirmwareStickFromFile', [stepId, drivePath, localPath]);
}
export function PickFirmwareFile() {
  return callOptionalBinding('PickFirmwareFile', []);
}
export function CancelFirmwareStick() {
  return callOptionalBinding('CancelFirmwareStick', []);
}
export function RecheckFirmware(host) {
  return callOptionalBinding('RecheckFirmware', [host || '']);
}
// FlashFirmwareStep sends one ladder step over the network through the
// speaker's own update page. Optional, per the note above: an older backend
// rejects it as missing, and the ladder then takes the stick.
export function FlashFirmwareStep(host, stepId) {
  return callOptionalBinding('FlashFirmwareStep', [host || '', stepId || '']);
}
// StickInstallFirmwareGate says whether the setup wizard may write STR's
// install stick for the speaker at host: { blocked, firmware, model,
// moduleType, variant, source }. Blocked when the speaker needs the firmware
// update first. Optional binding, per the note above.
export function StickInstallFirmwareGate(host) {
  return callOptionalBinding('StickInstallFirmwareGate', [host || '']);
}
// InstallFirmwareGate is the network-install card's question before Install
// STR: the same answer, blocked when the speaker needs the firmware update
// first (an open SSH port lets the install through, as its preflight does).
// Optional binding, per the note above.
export function InstallFirmwareGate(host) {
  return callOptionalBinding('InstallFirmwareGate', [host || '']);
}
export function AllowThroughFirewall(includePublic) {
  return callOptionalBinding('AllowThroughFirewall', [!!includePublic]);
}

// RunSpeakerUpdate runs one speaker's update end to end in Go (push, verify,
// stability window, classify, the one retry, the Spotify engine), reporting
// its phases on the box:update:phase event; RunFleetUpdate is the whole-house
// loop over it with the upload gate. Optional bindings, per the note above.
export function RunSpeakerUpdate(host, port, deviceID, name) {
  return callOptionalBinding('RunSpeakerUpdate', [host, port, deviceID || '', name || '']);
}
export function RunFleetUpdate(targets) {
  return callOptionalBinding('RunFleetUpdate', [targets]);
}

// PlanUpdateResume and ResumeUpdates finish an update the app was stopped in
// the middle of (updateresume.go, #2694): which speakers an interrupted run
// left behind, and the Spotify engine for the ones that only miss that.
// Optional bindings, per the note above.
export function PlanUpdateResume() {
  return callOptionalBinding('PlanUpdateResume', []);
}
export function ResumeUpdates(targets) {
  return callOptionalBinding('ResumeUpdates', [targets]);
}

// PlanUpdateAll is the "Update all" pre-flight in Go (fleetops.go): which of the
// given speakers get the update, which only get their Spotify engine back, and
// the storage reading of the tight ones. InstallSpeaker is the install button's
// whole run (intent, busy flag, install, verify with the engine), reporting its
// phases on install:phase; VerifySpeakerInstall is the verify half alone, for a
// speaker that answered after the install had stopped waiting. strctl runs the
// same functions. Optional bindings, per the note above.
export function PlanUpdateAll(boxes) {
  return callOptionalBinding('PlanUpdateAll', [boxes]);
}
export function InstallSpeaker(host, port, model, deviceID, name) {
  return callOptionalBinding('InstallSpeaker', [host, port || 0, model || '', deviceID || '', name || '']);
}
export function VerifySpeakerInstall(host, port, name) {
  return callOptionalBinding('VerifySpeakerInstall', [host, port || 0, name || '']);
}

// GetBattery / SetBatteryWarnTone read a Portable's battery and switch its
// low-battery chime. Optional bindings, per the note above.
export function GetBattery(host, port) {
  return callOptionalBinding('GetBattery', [host, port]);
}
export function SetBatteryWarnTone(host, port, enabled) {
  return callOptionalBinding('SetBatteryWarnTone', [host, port, !!enabled]);
}

// GetFolderKeysFromTop / SetFolderKeysFromTop read and switch whether every
// music folder or playlist key starts at track 1 instead of the track it
// stopped on (#2488). Optional bindings, per the note above.
export function GetFolderKeysFromTop(host, port) {
  return callOptionalBinding('GetFolderKeysFromTop', [host, port]);
}
export function SetFolderKeysFromTop(host, port, enabled) {
  return callOptionalBinding('SetFolderKeysFromTop', [host, port, !!enabled]);
}

// GetDisplayNotices / SetDisplayNotices read and switch STR's short notices on
// the speaker display (a saved key, an empty key, ...); IdentifyBox shows
// HELLO and the speaker's name there. Optional bindings, per the note above.
export function GetDisplayNotices(host, port) {
  return callOptionalBinding('GetDisplayNotices', [host, port]);
}
export function SetDisplayNotices(host, port, enabled) {
  return callOptionalBinding('SetDisplayNotices', [host, port, !!enabled]);
}
export function IdentifyBox(host, port) {
  return callOptionalBinding('IdentifyBox', [host, port]);
}

// ReplayFolderCard replays a Recently-played FOLDER card as the whole folder
// again instead of as its first track. Optional binding, per the note above; a
// speaker whose agent predates the endpoint rejects it with
// folder_replay_unsupported and the caller falls back to the old single play.
export function ReplayFolderCard(host, port, key, name, art) {
  return callOptionalBinding('ReplayFolderCard', [host, port, key, name, art]);
}

// LogSpotifySaveGate records what the app knew about the speaker's Spotify state
// when it saved a key, so a report about the warning that appeared can be read out
// of a diagnostic bundle. Optional binding, per the note above; logging must never
// be the reason a save fails, so callers ignore the rejection.
export function LogSpotifySaveGate(host, slot, canRecall, premiumRequired, notice) {
  return callOptionalBinding('LogSpotifySaveGate', [host, slot, canRecall, premiumRequired, notice]);
}

// KeepSpeakerWiFiCopy lets STR keep its own copy of the speaker's Wi-Fi from
// this computer's current network, store-only (wificopy.js, desktop-app
// wificopy.go); StoreSpeakerWiFiCopy writes the one the owner typed. Both
// resolve to { stored, reason, note }. Optional bindings, per the note above.
export function KeepSpeakerWiFiCopy(host, port, trigger) {
  return callOptionalBinding('KeepSpeakerWiFiCopy', [host, port || 0, trigger || '']);
}
export function StoreSpeakerWiFiCopy(host, port, ssid, password) {
  return callOptionalBinding('StoreSpeakerWiFiCopy', [host, port || 0, ssid, password]);
}

// LogSetupWifiStep records that the setup's Wi-Fi step ran and how it ended
// ('changed', 'unchanged', 'stored' or 'failed'). The network name is passed so
// the app can log its tag; the app never writes the name itself, and the
// password is not an argument at all. Optional binding, per the note above;
// callers ignore the rejection.
export function LogSetupWifiStep(host, ssid, outcome, detail) {
  return callOptionalBinding('LogSetupWifiStep', [host, ssid, outcome, detail]);
}

// SaveNativePreset stores the Pandora or iHeartRadio station the speaker is
// playing on a key; the speaker agent reads the exact item from the speaker.
// Optional binding, per the note above.
export function SaveNativePreset(host, port, slot, name) {
  return callOptionalBinding('SaveNativePreset', [host, port, slot, name]);
}

// SavePandoraStationPreset stores a Pandora station from the station list on a
// key without starting it (#1595). Optional binding, per the note above.
export function SavePandoraStationPreset(host, port, slot, name, location, type, art) {
  return callOptionalBinding('SavePandoraStationPreset', [host, port, slot, name, location, type, art]);
}

// Pandora and iHeartRadio, the services the speaker plays by itself
// (usservices.js). Optional bindings, per the note above: all brand new.
// service is 'pandora' or 'iheart'. The password goes to the speaker and is
// never kept by the app.
export function USServicesStatus(host, port) {
  return callOptionalBinding('USServicesStatus', [host, port]);
}
export function SetUSServicesOptIn(host, port, enabled) {
  return callOptionalBinding('SetUSServicesOptIn', [host, port, !!enabled]);
}
export function LinkMusicService(host, port, service, user, password) {
  return callOptionalBinding('LinkMusicService', [host, port, service, user, password]);
}
export function UnlinkMusicService(host, port, service) {
  return callOptionalBinding('UnlinkMusicService', [host, port, service]);
}
// Deezer on the speaker's own client (deezer.js). Sign-out goes through
// UnlinkMusicService with service 'deezer'; a new sign-in is not possible
// without Bose. Optional bindings, per the note above: brand new.
export function DeezerStatus(host, port) {
  return callOptionalBinding('DeezerStatus', [host, port]);
}
// DeezerRecheck is the card's Check again: the agent hands a kept login back
// to a speaker that lost it, then answers like DeezerStatus.
export function DeezerRecheck(host, port) {
  return callOptionalBinding('DeezerRecheck', [host, port]);
}
// The Deezer logins of the home (deezer.js): the overview, the owner's Copy
// (target '' copies to every speaker that needs it) and "Use the older login".
export function DeezerHousehold(host, port) {
  return callOptionalBinding('DeezerHousehold', [host, port]);
}
export function DeezerCopyLogin(host, port, target) {
  return callOptionalBinding('DeezerCopyLogin', [host, port, target || '']);
}
export function DeezerUseOlderLogin(host, port) {
  return callOptionalBinding('DeezerUseOlderLogin', [host, port]);
}
// DeezerRestoreBackup lets the owner pick a saved Deezer login (the app's own
// copy or a Sources.xml copied off a speaker) and puts it onto this speaker.
export function DeezerRestoreBackup(host, port) {
  return callOptionalBinding('DeezerRestoreBackup', [host, port]);
}
export function PlayDeezerLink(host, port, link, name) {
  return callOptionalBinding('PlayDeezerLink', [host, port, link, name || '']);
}
export function PandoraStations(host, port) {
  return callOptionalBinding('PandoraStations', [host, port]);
}
export function PlayPandoraStation(host, port, location, name, type) {
  return callOptionalBinding('PlayPandoraStation', [host, port, location, name, type]);
}

// SaveQueuePreset stores the music-library folder the speaker plays as a queue
// on a key; the speaker agent builds the folder preset from its live queue and
// the promise resolves with the folder's name (#1030). Optional binding, per
// the note above.
export function SaveQueuePreset(host, port, slot) {
  return callOptionalBinding('SaveQueuePreset', [host, port, slot]);
}

// SavePlayingPreset stores the station the speaker plays right now on a key;
// the speaker agent decides it from its own record of the play, the same call
// as the phone page's hold, and the promise resolves with {kind, name} of the
// save (#1467). Optional binding, per the note above.
export function SavePlayingPreset(host, port, slot) {
  return callOptionalBinding('SavePlayingPreset', [host, port, slot]);
}

// PushFavorites stores the starred stations on one speaker, so the phone page
// shows the same list. Optional binding, per the note above.
export function PushFavorites(host, port, favoritesJSON) {
  return callOptionalBinding('PushFavorites', [host, port, favoritesJSON]);
}

// PushFavoritesAt is PushFavorites with the time this app's own order of the
// favourites was last set (#1519). Optional binding, per the note above.
export function PushFavoritesAt(host, port, favoritesJSON, orderAt) {
  return callOptionalBinding('PushFavoritesAt', [host, port, favoritesJSON, orderAt]);
}

// The household's saved songs (#2686), desktop-app/savedsongs.go. Optional
// bindings, per the note above.
//
// SavedSongs reads every speaker's copy, merges them with the app's own and
// pushes the merged list back; boxes is [{host, port, name}].
export function SavedSongs(boxes) {
  return callOptionalBinding('SavedSongs', [boxes]);
}

// SaveSong saves one song (a thumbs up button on a Recently played row) on a
// speaker, which hands it on to the others.
export function SaveSong(host, port, songJSON) {
  return callOptionalBinding('SaveSong', [host, port, songJSON]);
}

// SaveCurrentSong saves what the speaker plays now (the player's thumbs up).
export function SaveCurrentSong(host, port) {
  return callOptionalBinding('SaveCurrentSong', [host, port]);
}

// DeleteSavedSong deletes one saved song, handed on to every speaker.
export function DeleteSavedSong(host, port, id) {
  return callOptionalBinding('DeleteSavedSong', [host, port, id]);
}

// ClearSavedSongs deletes every saved song, handed on to every speaker.
export function ClearSavedSongs(host, port) {
  return callOptionalBinding('ClearSavedSongs', [host, port]);
}

// ExportSavedSongsFile asks where to save the exported list and writes it.
export function ExportSavedSongsFile(defaultName, content) {
  return callOptionalBinding('ExportSavedSongsFile', [defaultName, content]);
}

// FavoriteRemovals reads which favourites were removed on one speaker's phone
// page (#1389), as raw JSON. Optional binding, per the note above.
export function FavoriteRemovals(host, port) {
  return callOptionalBinding('FavoriteRemovals', [host, port]);
}

// GetStartVolume / SetStartVolume drive the per-box level the speaker returns
// to when it wakes and plays again. Optional bindings, per the note above.
export function GetStartVolume(host, port) {
  return callOptionalBinding('GetStartVolume', [host, port]);
}

export function SetStartVolume(host, port, volume) {
  return callOptionalBinding('SetStartVolume', [host, port, volume]);
}

// GetMaxVolume / SetMaxVolume drive the per-box ceiling the speaker's volume
// never stays above. 0 means off.
export function GetMaxVolume(host, port) {
  return callOptionalBinding('GetMaxVolume', [host, port]);
}

export function SetMaxVolume(host, port, volume) {
  return callOptionalBinding('SetMaxVolume', [host, port, volume]);
}

// BoxForeignInfluence / UndoForeignFinding are the safe-haven view: what other
// tools have done to this speaker, and taking one of those things back.
// Optional bindings, per the note above.
export function BoxForeignInfluence(host, port) {
  return callOptionalBinding('BoxForeignInfluence', [host, port]);
}

export function UndoForeignFinding(host, port, id) {
  return callOptionalBinding('UndoForeignFinding', [host, port, id]);
}

// RestoreSTRCloud puts STR's cloud address back on the given speakers, one at
// a time, restarting each and verifying it afterwards. Optional binding, per
// the note above: brand new, so a named re-export would break the frontend
// build against an older generated App module.
export function RestoreSTRCloud(targets) {
  return callOptionalBinding('RestoreSTRCloud', [targets]);
}

// BoxSpeakerLevels / SetBoxSpeakerLevel drive the front-centre and
// rear-surround levels of a home theater system. Optional bindings, per the
// note above: both are brand new, so naming them in the re-export list at the
// top would break the frontend build against an older generated App module.
//
// The rejection is also the right behaviour at runtime. An app whose bindings
// predate these methods simply shows no surround section, which is the same
// thing every speaker without surrounds shows.
// OpenBackup reads a backup file the user picks and describes it for the
// restore dialog; RestoreBackup writes what the user chose there (a JSON list
// of {index, host, presets, settings, name}). Optional bindings: both are new.
export function OpenBackup() {
  return callOptionalBinding('OpenBackup', []);
}

export function RestoreBackup(rowsJSON) {
  return callOptionalBinding('RestoreBackup', [rowsJSON]);
}

export function BoxSpeakerLevels(host, port) {
  return callOptionalBinding('BoxSpeakerLevels', [host, port]);
}

export function SetBoxSpeakerLevel(host, port, level, value) {
  return callOptionalBinding('SetBoxSpeakerLevel', [host, port, level, value]);
}

// SpeakerRestartPlan / RestartSpeaker are the chassis-aware "Restart speaker"
// (app_restart.go): a full reboot, or on a speaker a software reboot can leave
// dark, a restart of ST Reborn alone. Optional bindings, per the note above;
// restartspeaker.js falls back to RebootBox when they are missing.
export function SpeakerRestartPlan(host, port) {
  return callOptionalBinding('SpeakerRestartPlan', [host, port]);
}

export function RestartSpeaker(host, port) {
  return callOptionalBinding('RestartSpeaker', [host, port]);
}

// SetBoxPower drives the music tab's power toggle: off sends the speaker to
// standby, on wakes it and resumes the last station (#1644). Optional binding,
// per the note above: brand new, so a named re-export would break the frontend
// build against an older generated App module.
export function SetBoxPower(host, port, on) {
  return callOptionalBinding('SetBoxPower', [host, port, on]);
}

// RadioSearchDetailed is RadioSearch plus a relaxed flag: same opts object,
// returns {stations, relaxed} where relaxed=true means the backend had to
// drop the quality filters to find anything.
export function RadioSearchDetailed(opts) {
  return callOptionalBinding('RadioSearchDetailed', [opts]);
}

// RadioStationsByURL looks a pasted stream URL up in the radio-browser
// directory and returns the matching stations (possibly none).
export function RadioStationsByURL(streamURL) {
  return callOptionalBinding('RadioStationsByURL', [streamURL]);
}

// ClassifyStreamURL reports what a pasted URL actually serves:
// {kind: "stream"|"playlist"|"website"|"unknown", contentType, status}.
// Optional binding, so an older backend simply yields null and the caller
// falls back to its previous behaviour.
export function ClassifyStreamURL(streamURL) {
  return callOptionalBinding('ClassifyStreamURL', [streamURL]);
}

// Stream-source methods are optional so the current frontend remains usable
// with an older backend build that has not regenerated its Wails bindings.
export function StreamSourceStations(baseURL) {
  return callOptionalBinding('StreamSourceStations', [baseURL]);
}

export function GetStreamSourcePlayback(baseURL, stationID, streamType) {
  return callOptionalBinding('StreamSourcePlayback', [baseURL, stationID, streamType]);
}

// MovePreset takes the station on key `from` over to key `to`. Offered when a
// save is refused because the station already sits on another key, so the user
// can say "then move it" (discussions #709 and #925). Optional binding: an app
// built before the method exists rejects with MISSING_BINDING and the caller
// shows the plain refusal it always did.
export function MovePreset(host, port, from, to) {
  return callOptionalBinding('MovePreset', [host, port, from, to]);
}

// SwapPresets lets two taken keys of one speaker trade places.
export function SwapPresets(host, port, a, b) {
  return callOptionalBinding('SwapPresets', [host, port, a, b]);
}

// boxURL builds an absolute URL for an agent endpoint on a given box.
// Centralised so the host/port pattern is in one place and switching
// to HTTPS later only takes touching this helper.
export function boxURL(box, path) {
  if (!box) return '';
  return `http://${box.host}:${box.port}${path}`;
}

// boxFetch is a self-healing fetch for the agent's plain-HTTP endpoints
// (region, radio search/tags/languages, stick status, WLAN). Unlike the Go
// bindings it cannot reuse boxDo, so it replicates the same resilience in
// JS: a hard timeout, so a flaky port can never hang the UI forever (the
// "region keeps loading" bug on BCO boxes), plus a :8888 <-> :17008
// failover for BCO speakers where only one of the two answers. The first
// reachable port is remembered on the box so later calls go straight to it.
export async function boxFetch(box, path, opts = {}, timeoutMs = 8000) {
  if (!box) throw new Error('no box');
  const ports = [...new Set([box.port, 17008, 8888].filter(Boolean))];
  let lastErr;
  for (const p of ports) {
    const ctrl = new AbortController();
    const timer = setTimeout(() => ctrl.abort(), timeoutMs);
    try {
      const r = await fetch(`http://${box.host}:${p}${path}`, { ...opts, signal: ctrl.signal });
      clearTimeout(timer);
      if (p !== box.port) box.port = p; // remember the reachable port
      return r;
    } catch (e) {
      clearTimeout(timer);
      lastErr = e;
    }
  }
  throw lastErr || new Error('box unreachable');
}

// ProbeTrackDelivery asks the media server, from the Go side, whether it hands
// over the start of a track. It cannot be done with fetch() from here: the page
// has its own origin and a DLNA server sends no Access-Control-Allow-Origin, so
// the browser refuses the answer no matter how healthy the server is.
// Optional binding, so an older build simply reports "not known".
export function ProbeTrackDelivery(url) {
  return callOptionalBinding('ProbeTrackDelivery', [url]);
}

// readBoxBalanceInfo reads a speaker's whole stereo-balance answer, or null when
// the speaker does not report one or cannot be asked right now.
//
// The bounds matter to the caller and must come from the SPEAKER: a
// widely-copied community implementation assumes -50..+50 and the firmware
// answers -7..+7, so a slider built on a constant would be wrong by a factor of
// seven. `settable` says whether the agent on the other end has a socket to
// write the value on; an older agent simply omits it, which reads as false and
// leaves the caller with the read-out it has always had.
export async function readBoxBalanceInfo(box) {
  try {
    const r = await boxFetch(box, '/api/box/balance');
    const b = await r.json();
    if (!b || !b.available) return null;
    return {
      actual: Number(b.actual) || 0,
      target: Number(b.target) || 0,
      min: Number.isFinite(Number(b.min)) ? Number(b.min) : -7,
      max: Number.isFinite(Number(b.max)) ? Number(b.max) : 7,
      default: Number(b.default) || 0,
      settable: !!b.settable,
    };
  } catch { return null; /* asleep or unreachable: show nothing rather than an error */ }
}

// readBoxBalance reads just the current position, for the two places that only
// print it.
export async function readBoxBalance(box) {
  const b = await readBoxBalanceInfo(box);
  return b ? b.actual : null;
}

// setBoxMute silences the speaker, or brings it back.
//
// Muting is the speaker's own function, pressed through the agent, not a
// volume we pull to zero and remember: the speaker's remote and its physical
// buttons agree with the real thing, and nothing is lost if the app is closed
// while the speaker is muted.
//
// muted may be true, false, or undefined to toggle. The answer carries the
// state the speaker ended up in, so the caller never has to guess; null means
// the speaker could not be reached.
export async function setBoxMute(box, muted) {
  try {
    const r = await boxFetch(box, '/api/box/mute', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: muted === undefined ? '' : JSON.stringify({ muted: !!muted }),
    });
    if (!r.ok) return null;
    return await r.json();
  } catch { return null; }
}

// setZoneMute mutes or unmutes every speaker of the group box leads, through
// box's agent (#2113). The answer carries each speaker's flag afterwards
// ({ok, muted, members:[{ip, isSelf, muted, answered}]}); null when the agent
// could not be reached or is too old to have the endpoint.
export async function setZoneMute(box, muted) {
  try {
    const r = await boxFetch(box, '/api/box/zone/mute', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ muted: !!muted }),
    });
    if (!r.ok) return null;
    return await r.json();
  } catch { return null; }
}

// writeBoxBalance moves the balance of the pair this speaker masters.
//
// Always addressed to the MASTER: only the master reports a balance and only the
// master can be written to (see groups.balanceSourceBox). The answer says
// whether the value was accepted AND whether the speaker has confirmed it, and
// those are two different things: the agent sends the value on the speaker's own
// WebSocket, which acknowledges nothing, so it reads the balance back and
// reports verified:false when the read-back has not caught up yet. Resolves to
// the answer object, or null when the speaker could not be reached at all.
export async function writeBoxBalance(box, target) {
  try {
    const r = await boxFetch(box, '/api/box/balance', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ target: Math.round(Number(target) || 0) }),
    });
    if (!r.ok) return null;
    return await r.json();
  } catch { return null; }
}
