// testkit/desktop-mock.mjs: the in-page stand-in for the Go backend.
//
// The desktop UI talks to Go through window.go.main.App.* (the generated
// wailsjs/go/main/App.js calls window.go.main.App[name]) and to Wails through
// window.runtime. installDesktopMock replaces both before the app's own
// scripts run:
//
//   await page.addInitScript(installDesktopMock, { scenario: resolveScenario(sc), demo: DEMO });
//
// It runs INSIDE the page, so it is self-contained: it closes over nothing
// from this module, every fixture comes in through its one JSON argument, and
// it never evals (the app's CSP has no unsafe-eval).
//
// What a test reads back lives on window.__strMock:
//   calls       [{ name, args, t, seq }] every binding call, recorded when CALLED
//               (runtime calls are named 'runtime.BrowserOpenURL' and so on)
//   unmocked    binding names called with neither an override nor a model
//               (strict scenarios only)
//   pageErrors  window 'error' and 'unhandledrejection' messages
//   events      { eventName: number of registered listeners }
//   state       the models' state (play state, volume, presets, zones per host);
//               kept in sessionStorage over a location.reload(), not a new page
//   openCalls / maxOpen   { name: n } calls in flight now / at most at once
//   set(name, spec)  override a binding from now on (spec as in scenario.mjs)
//   emit(event, ...payload)  deliver a backend event to the app's listeners
//   resetCalls()     forget calls, unmocked and maxOpen (not the state)

// Every binding the model below answers on its own, without an override.
// src/testkit-bindings.test.js checks each name against
// wailsjs/go/main/App.d.ts and against the model itself, so a renamed Go
// method turns that test red instead of silently answering null.
export const MODELLED_BINDINGS = [
  'AppInfo', 'AppVersion', 'BoxAgentVersion', 'BoxInstallReachable', 'BoxSettings', 'BoxVolume', 'BrowseLibrary',
  'CheckAppUpdate', 'CheckFirewall', 'CheckStereoBeforeInstall', 'ConsumeStableNameNotice', 'ConsumeWingetUpgradeFailure',
  'CopyPresetKeysAcrossBoxes', 'CopyPresetsAcrossBoxes', 'DeletePreset',
  'CurrentWiFi', 'DeezerHousehold', 'DiscoverBoxes', 'DissolvePairBeforeInstall', 'DissolveZone', 'FavoriteRemovals', 'FormZone',
  'GetAirplayOpt', 'GetAppFlag', 'GetBoxFirmware', 'GetDonateCard', 'GetBoxLanguage', 'GetClockBrightness', 'GetClockDisplay', 'GetClockFormat24',
  'GetDisplayTrack', 'GetFolderKeysFromTop', 'GetGroupKeys', 'GetKeyActions', 'GetOSUpdateHint', 'GetPresets', 'GetQueue', 'GetWebhooks',
  'GetZoneState', 'InstallFirmwareGate', 'InstallHolds', 'InstallSpeaker', 'KeepSpeakerWiFiCopy', 'LastCrash', 'LibraryFolder', 'LibraryUSBNotices', 'ListDrives', 'ListMediaServers', 'ListWiFiProfiles',
  'LogClientError', 'MarkCrashSeen', 'MobileBeta', 'MovePreset', 'Next', 'Pause', 'PhoneQR', 'PlanUpdateAll', 'PlanUpdateResume', 'PlaySlot', 'PlayURL', 'Prev', 'PreviewKeyShare', 'PreviewPresetKeyCopy',
  'RadioClick', 'RadioLanguages', 'RadioSearch', 'RadioSearchDetailed', 'RadioTags', 'RadioVote',
  'RecentPlayed', 'RefreshKnownBoxes', 'SavedSongs', 'SaveSong', 'SaveCurrentSong', 'DeleteSavedSong', 'ClearSavedSongs', 'ExportSavedSongsFile', 'ResolveOSUpdateHint', 'ResolveStationLogo', 'Resume', 'ResumeUpdates', 'RunSpeakerUpdate',
  'SaveStickerPDF', 'StickerImage',
  'SaveFolderPreset', 'SaveLibraryPreset', 'SaveNativePreset', 'SavePandoraStationPreset', 'SaveQueuePreset', 'SaveSpotifyPreset', 'SaveWebhookConfig', 'SearchLibrary',
  'SetAppFlag', 'SetAppLocale', 'ShareKey', 'SetDonateCard', 'SetBoxPower', 'SetBoxVolume', 'SetClockBrightness', 'SetClockDisplay', 'SetDisplayClock', 'SetFolderKeysFromTop', 'SetGroupPermanent', 'SetPreset', 'SetStandbyClock',
  'SpotifyNowPlaying', 'StartQueue', 'Status', 'Stop', 'StickConfigs', 'StickVersion', 'StoreSpeakerWiFiCopy', 'StreamBitrate', 'StreamTitleInfo',
  'SuggestBoxLanguage', 'SwapPresets', 'TestWebhookAction', 'TrackPosition', 'TryWiFiPassword', 'VerifySpeakerInstall', 'WakeBox',
];

export function installDesktopMock({ scenario, demo }) {
  const sc = scenario;
  const clone = (v) => {
    if (v === undefined) return undefined;
    try { return JSON.parse(JSON.stringify(v)); } catch (e) { return String(v); }
  };

  // ---- storage seed --------------------------------------------------------
  // Written once per tab: a location.reload() keeps what the app (or the test)
  // changed since. Every access is guarded, so a test that makes storage throw
  // still gets a working mock.
  let ss = null;
  try { ss = window.sessionStorage; } catch (e) { ss = null; }
  let reloaded = false;
  try { reloaded = !!ss && ss.getItem('e2e.seeded') === '1'; } catch (e) { reloaded = false; }
  const put = (k, v) => { try { localStorage.setItem(k, v); } catch (e) {} };
  const drop = (k) => { try { localStorage.removeItem(k); } catch (e) {} };
  if (!reloaded) {
    const seed = sc.seed || {};
    if (seed.locale != null) put('locale', seed.locale);
    if (seed.cachedBoxes) {
      put('cachedBoxes', JSON.stringify(seed.cachedBoxes));
      if (sc.current) put('lastBoxDeviceID', sc.current.deviceID);
    } else {
      drop('cachedBoxes');
      drop('lastBoxDeviceID');
    }
    // The one-time celebration popups (world-map invite after the first radio
    // play or install) would cover the lower part of the window.
    put('str.worldMapInvited', '1');
    put('str.worldMapInvitedAll', '1');
    // A stored choice, so the one-time note about the new look (ui2look.js)
    // stays away. ui2: null stores none and leaves the app its own default.
    if (seed.ui2 === null) drop('str.ui2Preview');
    else put('str.ui2Preview', seed.ui2 ? '1' : '0');
    if (seed.theme != null) put('a11yTheme', seed.theme); else drop('a11yTheme');
    if (seed.scale != null) put('a11yScale', String(seed.scale)); else drop('a11yScale');
    for (const [k, v] of Object.entries(seed.extraStorage || {})) put(k, String(v));
    try { if (ss) ss.setItem('e2e.seeded', '1'); } catch (e) {}
  }

  // ---- model state ---------------------------------------------------------
  const fresh = () => ({
    playing: clone(sc.playing) || {},   // host -> PLAY_STATE | STANDBY | PAUSE_STATE | STOP_STATE
    item: {},                           // host -> { name, location, art } of what plays
    volume: clone(sc.volume) || {},     // host -> 0..100
    presets: {},                        // host -> preset list (copied on first read)
    zones: clone(sc.zones) || {},       // host -> GetZoneState document
    keyNotes: clone(sc.keyNotes) || {}, // host -> [{ slot, code, ageSec, id?, account? }] (keyoutcome.go)
    webhooks: {},                       // host -> webhook document (copied on first read)
    folderKeysFromTop: {},              // host -> library keys from track 1 (#2488)
    donateCard: '',                     // the donate card's look in the app's settings (app_donatecard.go)
    savedSongs: clone(sc.savedSongs) || [], // the household's saved songs (#2686), newest first
  });
  let state = fresh();
  if (reloaded) {
    try {
      const saved = ss && ss.getItem('e2e.mockState');
      if (saved) state = Object.assign(fresh(), JSON.parse(saved));
    } catch (e) {}
  }
  window.addEventListener('pagehide', () => {
    try { if (ss) ss.setItem('e2e.mockState', JSON.stringify(state)); } catch (e) {}
  });

  const appInfo = Object.assign({}, demo.appInfo, sc.appInfo || {});
  const boxes = sc.boxes || [];
  const boxByHost = (h) => boxes.find((b) => b.host === h) || (sc.current && sc.current.host === h ? sc.current : null);
  // A speaker whose agent keeps the second row of keys (presetRows "2",
  // #1110) starts with the demo's row-2 keys too; scenario.presets replaces
  // the starting store of a speaker whole.
  const rowsOf = (h) => {
    const b = boxByHost(h);
    return b && b.presetRows === '2' ? 2 : 1;
  };
  const presetsFor = (h) => {
    if (!state.presets[h]) {
      const own = sc.presets && sc.presets[h];
      state.presets[h] = own ? clone(own) : clone(rowsOf(h) === 2 ? [...demo.presets, ...(demo.presetsRow2 || [])] : demo.presets);
    }
    return state.presets[h];
  };
  const webhooksFor = (h) => {
    if (!state.webhooks[h]) state.webhooks[h] = clone(sc.webhooks && sc.webhooks[h]) || { thumb: {}, buttons: {} };
    return state.webhooks[h];
  };
  const esc = (s) => String(s == null ? '' : s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
  const fill = (tpl, vals) => tpl.replace(/%%(\w+)%%/g, (_, k) => (k === 'art' ? vals.art : esc(vals[k])));
  // What Spotify key presses ended with in the background, inside /api/status
  // the way the agent adds them (keyoutcome.go; demo-data.mjs keyNoteXml).
  const keyNotesXml = (h) => (state.keyNotes[h] || []).map((n) => `<strKeyNote slot="${n.slot}" code="${esc(n.code)}"`
    + ` id="${esc(n.id || `1765000000${n.slot}`)}" ageSec="${n.ageSec == null ? 10 : n.ageSec}"`
    + (n.account ? ` account="${esc(n.account)}"` : '') + (n.keyFree ? ' keyFree="1"' : '') + '/>').join('');
  const statusFor = (h) => {
    const body = statusBodyFor(h);
    const notes = keyNotesXml(h);
    return notes ? body.replace('</nowPlaying>', notes + '</nowPlaying>') : body;
  };
  const statusBodyFor = (h) => {
    const b = boxByHost(h);
    const deviceID = (b && b.deviceID) || demo.box.deviceID;
    const ps = state.playing[h] || 'STANDBY';
    if (ps === 'STANDBY') return fill(demo.statusTemplate.standby, { deviceID });
    const it = state.item[h] || {};
    const art = it.art === undefined ? demo.defaultArt : it.art;
    return fill(demo.statusTemplate.playing, {
      deviceID,
      source: it.source || 'INTERNET_RADIO',
      location: it.location || 'http://demobox.local:8888/stream/2',
      itemName: it.name || 'Best Of Rock.FM',
      art: art ? `<art artImageStatus="IMAGE_PRESENT">${art}</art>` : '',
      playState: ps,
    });
  };
  const settingsFor = (h) => {
    const s = clone(demo.settings);
    const b = boxByHost(h);
    if (b) {
      s.info.deviceID = b.deviceID;
      s.info.name = b.name;
      s.info.type = b.model;
    }
    if (typeof state.volume[h] === 'number') s.volume.actual = state.volume[h];
    return s;
  };
  // putPreset stores one slot the way the agent's PUT /api/presets/<slot>
  // does: the new preset replaces the old one whole, it is not merged.
  const putPreset = (h, slot, next) => {
    const list = presetsFor(h);
    const i = list.findIndex((x) => x.slot === slot);
    const p = { ...next, slot };
    if (i >= 0) list[i] = p; else { list.push(p); list.sort((x, y) => x.slot - y.slot); }
  };
  // keyCopyPlan is the Go planKeyCopy (app_presets_keycopy.go) in small: per
  // chosen key of src, what a copy onto dst does. A key dst already holds
  // exactly like this is 'same'; a station on a key the copy does not rewrite
  // is 'onOtherKey', repeated until nothing new collides; a key pressed twice
  // on a one-row dst is 'notKept'; else 'replace' over another station, or
  // 'copy'. Each step carries the source preset as `preset`.
  // source: the presets the plan copies from (a host's store, or the one
  // renumbered key of a share, ShareKey below).
  const keyCopyPlan = (src, dst, slots, source = null) => {
    const max = rowsOf(dst) * 6;
    const want = new Set(slots || []);
    const target = presetsFor(dst).filter((p) => p.slot >= 1 && p.name).slice().sort((a, b) => a.slot - b.slot);
    const station = (p, o) => (p.type === 'spotify' ? !!p.uri && o.uri === p.uri : !!p.stream_url && o.stream_url === p.stream_url);
    const steps = new Map();
    let pending = [];
    for (const p of (source || presetsFor(src)).filter((x) => want.has(x.slot) && x.name)) {
      const cur = target.find((o) => o.slot === p.slot);
      if (p.slot > max) steps.set(p.slot, { slot: p.slot, name: p.name, action: 'notKept' });
      else if (cur && JSON.stringify({ ...cur, slot: 0 }) === JSON.stringify({ ...p, slot: 0 })) steps.set(p.slot, { slot: p.slot, name: p.name, action: 'same' });
      else pending.push(p);
    }
    for (;;) {
      const rewritten = new Set(pending.map((p) => p.slot));
      const kept = pending.filter((p) => {
        const other = target.find((o) => o.slot !== p.slot && !rewritten.has(o.slot) && station(p, o));
        if (other) steps.set(p.slot, { slot: p.slot, name: p.name, action: 'onOtherKey', onSlot: other.slot });
        return !other;
      });
      if (kept.length === pending.length) break;
      pending = kept;
    }
    for (const p of pending) {
      const cur = target.find((o) => o.slot === p.slot);
      const replace = cur && !station(p, cur);
      steps.set(p.slot, { slot: p.slot, name: p.name, action: replace ? 'replace' : 'copy', ...(replace ? { replaces: cur.name } : {}), preset: p });
    }
    return [...steps.values()].sort((a, b) => a.slot - b.slot);
  };
  // installedOutcome is InstallSpeaker's answer for a speaker that installed
  // and verified with its Spotify engine (fleetops.go InstallSpeakerOutcome).
  const installedOutcome = (h, name, model) => ({
    host: h, name: name || '', installed: true, waiting: false, engineMissing: false,
    result: { step: 'done', code: '', ok: true, message: '', log: '', firmware: '27.0.6', model: model || '', moduleType: '', variant: '' },
    version: { version: appInfo.version, build: appInfo.build, goLibrespot: 'present' },
  });
  // planUpdateAll is fleetops.go planUpdateAll in small: compareVerBuild,
  // boxNeedsUpdate and splitUpdateTargets on this app's version, build and
  // agent hash, with BoxAgentVersion's model as the engine read.
  const verParts = (v) => String(v || '').trim().replace(/^v/, '').split('-')[0].split('.').map((p) => parseInt(p, 10) || 0);
  const compareVerBuild = (av, ab, bv, bb) => {
    const pa = verParts(av), pb = verParts(bv);
    for (let i = 0; i < Math.max(pa.length, pb.length); i++) {
      const d = (pa[i] || 0) - (pb[i] || 0);
      if (d) return d < 0 ? -1 : 1;
    }
    const x = ab || '', y = bb || '';
    return x === y ? 0 : (x < y ? -1 : 1);
  };
  const needsUpdate = (b) => {
    if (b.kind === 'stock' || !b.version || b.otaPending || !appInfo.version) return false;
    const sha = appInfo.agentSha256 || '';
    if (sha && b.agentRunningSha256) {
      if (b.agentRunningSha256 === sha) return false;
    } else if (sha && b.agentBinarySha256 && b.agentBinarySha256 === sha) return false;
    return compareVerBuild(appInfo.version, appInfo.build, b.version, b.build) > 0;
  };
  const planUpdateAll = (list) => {
    const plan = { updates: [], engines: [], current: [], skipped: [] };
    for (const b of list || []) {
      const why = !b || !b.host ? 'no address'
        : b.kind === 'stock' ? 'STR is not installed on this speaker'
          : b.offline ? 'not answering'
            : b.otaPending ? 'an update is still finishing on this speaker' : '';
      if (why) { plan.skipped.push({ box: b, reason: why }); continue; }
      if (needsUpdate(b)) { plan.updates.push(b); continue; }
      let v = null;
      try { v = models.BoxAgentVersion([b.host, b.port]); } catch (e) { v = null; }
      if (v && v.goLibrespot === 'missing') plan.engines.push(b); else plan.current.push(b);
    }
    return plan;
  };

  // ---- the model: one answer per binding (names in MODELLED_BINDINGS) ------
  const models = {
    AppInfo: () => clone(appInfo),
    AppVersion: () => appInfo.version,
    CheckAppUpdate: () => ({}), // nothing newer
    // The mobile app beta switch (mobileapp.js): off, so the tab and its card
    // stay hidden until a test opens the beta with a binding override.
    MobileBeta: () => ({ state: 'off' }),
    CheckFirewall: () => ({ supported: false, checked: false, blocked: false, publicNetwork: false }),
    // No system update since a speaker last answered (osupdatehint.go).
    GetOSUpdateHint: () => ({ pending: false, platform: 'windows' }),
    ResolveOSUpdateHint: () => null,
    // The last session ended normally (crashdetect.go).
    LastCrash: () => ({ crashed: false, id: '', when: '', system: '' }),
    MarkCrashSeen: () => null,
    // Offline speakers come back flagged, like the backend's roster.
    DiscoverBoxes: () => clone(boxes),
    RefreshKnownBoxes: () => clone(boxes),
    GetZoneState: ([h]) => clone(state.zones[h] || {}),
    // Group edits answer ok and change nothing: the UI 2.0 check reads the
    // call itself, and a moving zone document would race its assertions.
    FormZone: () => ({ ok: true }),
    DissolveZone: () => ({ ok: true }),
    // The saved record of the group a speaker leads: fixed or for now.
    SetGroupPermanent: ([h, , permanent]) => {
      const z = state.zones[h];
      if (!z || !(z.members || []).length) return { ok: false, code: 'no-group' };
      const { permanentWithGuests: _guests, ...rest } = z;
      state.zones[h] = { ...rest, permanent };
      return { ok: true, permanent, members: clone(z.members.filter((m) => m.ip !== h)) };
    },
    WakeBox: () => ({}),
    // No favourite removed or starred on a phone (#1389, #1621): the app's
    // own list stays as it is.
    FavoriteRemovals: () => JSON.stringify({ removed: [], added: [] }),
    // Durable "already seen" flags: true keeps the one-time invites away.
    GetAppFlag: () => true,
    SetAppFlag: () => undefined,
    // The donate card's look as the Go side keeps it: '' until one is stored.
    GetDonateCard: () => state.donateCard || '',
    SetDonateCard: ([look]) => { state.donateCard = look; },
    BoxSettings: ([h]) => settingsFor(h),
    BoxVolume: ([h]) => { const v = settingsFor(h).volume; return { value: v.actual, target: v.actual, muted: v.muted }; },
    BoxAgentVersion: ([h]) => {
      const b = boxByHost(h);
      const v = { version: (b && b.version) || appInfo.version, build: (b && b.build) || appInfo.build };
      if (b && b.presetRows) v.presetRows = b.presetRows;
      return v;
    },
    PhoneQR: () => demo.phoneQR,
    // The sticker sheet (stickers/): no logo is fetched in a mocked run, and
    // the save answers with the path the dialog then shows.
    StickerImage: () => '',
    SaveStickerPDF: () => '/home/demo/Downloads/st-reborn-stickers.pdf',
    GetPresets: ([h]) => clone(presetsFor(h)),
    // The argument orders are those of app_presets.go.
    SetPreset: ([h, , slot, name, url, art, bitrate, homepage, codec]) => {
      putPreset(h, slot, { name, stream_url: url, type: 'radio', art, bitrate, homepage, codec });
      return undefined;
    },
    DeletePreset: ([h, , slot]) => {
      const list = presetsFor(h);
      const i = list.findIndex((x) => x.slot === slot);
      if (i >= 0) list.splice(i, 1);
      return undefined;
    },
    // Copies what the agent's bulk PUT would: every named source key the
    // target keeps (row 2 only where the target reports presetRows "2").
    CopyPresetsAcrossBoxes: ([src, , dst]) => {
      const max = rowsOf(dst) * 6;
      const set = presetsFor(src).filter((p) => p.slot >= 1 && p.slot <= max && p.name);
      for (const p of set) putPreset(dst, p.slot, clone(p));
      return set.length;
    },
    // The chosen keys only (#1551), with the agent's duplicate guard: a
    // station already on ANOTHER key of the target (one the copy does not
    // rewrite) is left out and named; nothing there is deleted.
    // Both run keyCopyPlan below, as the Go side runs planKeyCopy for both.
    CopyPresetKeysAcrossBoxes: ([src, , dst, , slots]) => {
      const res = { copied: [], skipped: [], notKept: [], same: [] };
      for (const st of keyCopyPlan(src, dst, slots)) {
        if (st.action === 'notKept') res.notKept.push(st.slot);
        else if (st.action === 'same') res.same.push(st.slot);
        else if (st.action === 'onOtherKey') res.skipped.push({ slot: st.slot, name: st.name, onSlot: st.onSlot });
        else {
          putPreset(dst, st.slot, clone(st.preset));
          res.copied.push(st.slot);
        }
      }
      return res;
    },
    // One key onto one chosen key of each target (app_presets_keyshare.go),
    // the same plan as the copy with the key renumbered.
    PreviewKeyShare: ([src, , srcSlot, targets]) => (targets || []).map((tg) => {
      const p = presetsFor(src).find((x) => x.slot === srcSlot && x.name);
      const [st] = p ? keyCopyPlan(src, tg.host, [tg.slot], [{ ...clone(p), slot: tg.slot }]) : [];
      const { preset: _preset, ...step } = st || { slot: tg.slot, action: 'copy' };
      return { host: tg.host, port: tg.port, ...step };
    }),
    ShareKey: ([src, , srcSlot, dst, , dstSlot]) => {
      const res = { copied: [], skipped: [], notKept: [], same: [] };
      const p = presetsFor(src).find((x) => x.slot === srcSlot && x.name);
      if (!p) throw new Error(`key ${srcSlot} on the source is empty`);
      for (const st of keyCopyPlan(src, dst, [dstSlot], [{ ...clone(p), slot: dstSlot }])) {
        if (st.action === 'notKept') res.notKept.push(st.slot);
        else if (st.action === 'same') res.same.push(st.slot);
        else if (st.action === 'onOtherKey') res.skipped.push({ slot: st.slot, name: st.name, onSlot: st.onSlot });
        else {
          putPreset(dst, st.slot, clone(st.preset));
          res.copied.push(st.slot);
        }
      }
      return res;
    },
    // Read-only: what the copy above would do, per chosen key.
    PreviewPresetKeyCopy: ([src, , dst, , slots]) => ({
      steps: keyCopyPlan(src, dst, slots).map(({ preset: _preset, ...st }) => st),
    }),
    MovePreset: ([h, , from, to]) => {
      const list = presetsFor(h);
      const a = list.find((x) => x.slot === from);
      const b = list.find((x) => x.slot === to);
      if (a) a.slot = to;
      if (b) b.slot = from;
      list.sort((x, y) => x.slot - y.slot);
      return undefined;
    },
    SwapPresets: ([h, , from, to]) => {
      const list = presetsFor(h);
      const a = list.find((x) => x.slot === from);
      const b = list.find((x) => x.slot === to);
      a.slot = to;
      b.slot = from;
      list.sort((x, y) => x.slot - y.slot);
      return undefined;
    },
    SaveLibraryPreset: ([h, , slot, name, url, art, bitrate, source, durationSec]) => {
      putPreset(h, slot, { name, stream_url: url, type: 'radio', art, bitrate, source, duration_sec: Math.max(0, durationSec || 0) });
      return undefined;
    },
    // The agent takes the station from the speaker's own now-playing.
    SaveNativePreset: ([h, , slot, name]) => {
      const it = state.item[h] || {};
      putPreset(h, slot, { name: name || it.name || '', stream_url: '', type: 'native', art: it.art });
      return undefined;
    },
    // A station from the Pandora list: the item comes with the call.
    SavePandoraStationPreset: ([h, , slot, name, , , art]) => {
      putPreset(h, slot, { name, stream_url: '', type: 'native', art });
      return undefined;
    },
    SaveSpotifyPreset: ([h, , slot, name, uri, account]) => {
      putPreset(h, slot, { name, stream_url: '', type: 'spotify', uri, account });
      return undefined;
    },
    // payloadJSON is the preset object the Library tab built, stored verbatim.
    SaveFolderPreset: ([h, , slot, payloadJSON]) => {
      let p = {};
      try { p = JSON.parse(payloadJSON) || {}; } catch (e) { p = {}; }
      putPreset(h, slot, { stream_url: '', ...p, type: p.type || 'queue' });
      return undefined;
    },
    SaveQueuePreset: () => '',
    RecentPlayed: () => clone(demo.recent),
    // The saved songs (#2686): one household list, newest first. The scenario
    // seeds it (savedSongs); a save puts the song on top, a deletion drops it.
    SavedSongs: () => ({ songs: clone(state.savedSongs), max: 1000, warnAt: 900, supported: 1, unanswered: [] }),
    SaveSong: ([, , json]) => {
      let p = {};
      try { p = JSON.parse(json) || {}; } catch (e) { p = {}; }
      const song = { ...p, id: 'mock-' + Date.now() + '-' + Math.random().toString(36).slice(2, 7), ts: Date.now(), speaker: 'Living Room' };
      state.savedSongs = [song, ...state.savedSongs];
      return clone(song);
    },
    SaveCurrentSong: () => {
      const song = { id: 'mock-now-' + Date.now(), artist: 'Dire Straits', title: 'Sultans of Swing', station: 'Radio Mock', source: 'radio', ts: Date.now(), speaker: 'Living Room' };
      state.savedSongs = [song, ...state.savedSongs];
      return clone(song);
    },
    DeleteSavedSong: ([, , id]) => { state.savedSongs = state.savedSongs.filter((s) => s.id !== id); return undefined; },
    ClearSavedSongs: () => { state.savedSongs = []; return undefined; },
    ExportSavedSongsFile: ([name]) => 'C:/Users/demo/Downloads/' + name,
    Status: ([h]) => statusFor(h),
    // Asked once, 2.5 s after boot (main.js), so a short test may or may not
    // meet it. Modelled as "no notice due", what an unmocked null meant.
    ConsumeStableNameNotice: () => false,
    StreamBitrate: () => 256,
    // The live ICY title poll (views/music/live.js) first reads 1.2 s after a
    // proxied station starts, so whether a test meets it depends on how long
    // it runs. Modelled as "no title yet", which is what the null of an
    // unmocked call meant before, so the strict drift guard no longer flips
    // with the machine's speed.
    StreamTitleInfo: () => ({ title: '', swapped: false }),
    PlaySlot: ([h, , slot]) => {
      // A new press of the key: the agent forgets its last outcome.
      if (state.keyNotes[h]) state.keyNotes[h] = state.keyNotes[h].filter((n) => n.slot !== slot);
      const p = presetsFor(h).find((x) => x.slot === slot);
      state.playing[h] = 'PLAY_STATE';
      if (p) state.item[h] = { name: p.name, location: p.stream_url, art: p.art };
      return undefined;
    },
    PlayURL: ([h, , url, title, icon]) => {
      state.playing[h] = 'PLAY_STATE';
      state.item[h] = { name: title || url, location: url, art: icon || '' };
      return undefined;
    },
    Pause: ([h]) => { state.playing[h] = 'PAUSE_STATE'; return undefined; },
    Resume: ([h]) => { state.playing[h] = 'PLAY_STATE'; return undefined; },
    Stop: ([h]) => { state.playing[h] = 'STOP_STATE'; return undefined; },
    Next: () => undefined,
    Prev: () => undefined,
    SetBoxVolume: ([h, , pct]) => { state.volume[h] = pct; return undefined; },
    // The agent's /api/box/power: on wakes the speaker and resumes its last
    // station, off sends it to standby.
    SetBoxPower: ([h, , on]) => { state.playing[h] = on ? 'PLAY_STATE' : 'STANDBY'; return undefined; },
    GetQueue: () => ({}), // no queue active
    // The Deezer area's list of the home's logins: none to show.
    DeezerHousehold: () => ({ speakers: [], canCopy: 0 }),
    TrackPosition: () => ({ positionSec: 0, durationSec: 0 }),
    SpotifyNowPlaying: () => ({ bitrate: 0, track: '', artist: '', cover: '', context: '', account: '', premiumRequired: false, audioKeyRefused: false, product: '', trackUri: '', albumUri: '' }),
    ConsumeWingetUpgradeFailure: () => ({ failed: false, exitCode: '', command: '' }),
    // The remote key map in Speaker settings: AUX snoozes a ringing alarm
    // (#1415), so the app-snooze shot shows the Z marker, and the thumbs keys
    // move the bass up and down (#1494), so app-basskey shows the B markers.
    GetKeyActions: () => ({ keys: { aux: 'snooze', thumbsUp: 'bassUp', thumbsDown: 'bassDown' } }),
    GetClockDisplay: () => 'true',
    SetClockDisplay: () => undefined,
    // The clock goes through the agent, which keeps it on the speaker (#979);
    // the brightness row shows where the speaker reports a level (#1226).
    SetStandbyClock: () => ({ ok: true, result: { brightnessHonoured: true } }),
    GetClockBrightness: () => 40,
    SetClockBrightness: () => ({ ok: true, result: { brightnessHonoured: true } }),
    SetDisplayClock: () => undefined,
    // Library keys always start at track 1 (#2488): every speaker's agent
    // knows the switch, off by default; a write reads back per host.
    GetFolderKeysFromTop: ([h]) => ({ supported: true, enabled: state.folderKeysFromTop[h] === true }),
    SetFolderKeysFromTop: ([h, , on]) => {
      state.folderKeysFromTop[h] = !!on;
      return undefined;
    },
    GetClockFormat24: () => true,
    BoxInstallReachable: () => true,
    // The Bose firmware (app_firmware.go FirmwareInfo), which the setup
    // wizard's check step reads first: every speaker that answers is on
    // 27.0.6, so the check passes on its own. The other firmware cases are
    // binding overrides (demo-data.mjs SETUP_CHECK).
    GetBoxFirmware: ([h]) => {
      const b = boxByHost(h);
      if (!b || b.offline) return { reachable: false, latest: '27.0.6' };
      return {
        reachable: true, model: b.model || '', firmware: '27.0.6.46330.5043500', short: '27.0.6',
        moduleType: '', variant: '', latest: '27.0.6', outdated: false, deviceId: 'device-id-here',
      };
    },
    CheckStereoBeforeInstall: () => ({ known: false, paired: false, status: '', partnerIP: '', partnerOnline: false, partnerHasSTR: false }),
    DissolvePairBeforeInstall: () => ({ allClear: true, results: {} }),
    // No speaker is finishing an update in the demo; an empty list, never null.
    // The network-install card's firmware gate (install_fwgate.go): every
    // speaker is on 27.0.6 (GetBoxFirmware above), so nothing is blocked.
    // The too-old case is a binding override (desktop-setup-fw-first).
    InstallFirmwareGate: () => ({ blocked: false }),
    InstallHolds: () => [],
    // The install button's whole run in Go (InstallSpeaker, fleetops.go): the
    // install answered ok and the verify found the agent with its Spotify
    // engine. VerifySpeakerInstall is the verify alone (the late path).
    // Failure codes, a wait or a hung install are binding overrides, built
    // with installOutcome (scenario.mjs).
    InstallSpeaker: ([h, , model, , name]) => installedOutcome(h, name, model),
    VerifySpeakerInstall: ([h, , name]) => installedOutcome(h, name, ''),
    // The "Update all" pre-flight (PlanUpdateAll, fleetops.go) over the
    // speakers the window hands in: behind this app's build means an update,
    // a current agent that reports its engine missing an engine-only target.
    // No storage note; a spec that needs one overrides the binding.
    PlanUpdateAll: ([list]) => planUpdateAll(list),
    // The start-up look at updates the app was stopped in the middle of
    // (PlanUpdateResume, updateresume.go): none in the demo house. A spec
    // that needs one overrides both bindings.
    PlanUpdateResume: () => ({ engines: [], unfinished: [] }),
    ResumeUpdates: ([targets]) => ({ rows: (targets || []).map((g) => ({ host: g.host, name: g.name || '', engineOnly: true, outcome: 'done', engineDelivered: true })) }),
    RunSpeakerUpdate: ([h, , , name]) => ({ host: h, name: name || '', engineOnly: false, outcome: 'done', version: {}, confirmed: true, verdict: '', engineDelivered: true, engineTooFull: false, quiet: false, unmet: '', attempts: 1, err: '' }),
    ListDrives: () => clone(demo.drives),
    StickVersion: () => '',
    StickConfigs: () => ({ wlanSSID: '', wlanPass: '', region: '', name: '', locale: '' }),
    ListWiFiProfiles: () => clone(demo.wifi),
    TryWiFiPassword: () => '',
    CurrentWiFi: () => 'HomeWiFi',
    // STR's copy of a speaker's Wi-Fi (wificopy.js): kept, store-only. A spec
    // that needs the quiet note overrides it with { stored: false, note: true }.
    KeepSpeakerWiFiCopy: () => ({ stored: true, reason: 'stored', note: false }),
    StoreSpeakerWiFiCopy: () => ({ stored: true, reason: 'stored', note: false }),
    SuggestBoxLanguage: () => 3,
    GetBoxLanguage: () => '3',
    GetAirplayOpt: () => ({ enabled: true }),
    // A speaker's webhook document (internal/webhooks): scenario.webhooks
    // [host] to start with, kept per host so a save reads back. The agent
    // takes the whole document on a save, as the PUT does.
    GetWebhooks: ([h]) => clone(webhooksFor(h)),
    SaveWebhookConfig: ([h, , cfg]) => {
      state.webhooks[h] = clone(cfg) || { thumb: {}, buttons: {} };
      return undefined;
    },
    // The speaker sends the request once; the demo address answers 200.
    TestWebhookAction: () => ({ ok: true, status: 200 }),
    GetGroupKeys: () => ({ bindings: {} }),
    // Readable display-track setting; onPanel hides the re-buffer warning.
    GetDisplayTrack: () => ({ enabled: false, mode: 'both', onPanel: true, supported: true }),
    ListMediaServers: () => clone(demo.mediaServers),
    // A known container id answers its folder (demo-data LIBRARY_TREE), any
    // other the root page.
    BrowseLibrary: ([, id]) => clone((demo.libraryTree && demo.libraryTree[id]) || demo.libraryPage),
    // A folder as its server describes it: the entry it has in the page that
    // lists it (the root page or a LIBRARY_TREE folder).
    LibraryFolder: ([, id]) => {
      const pages = [demo.libraryPage, ...Object.values(demo.libraryTree || {})];
      for (const pg of pages) {
        const hit = ((pg && pg.containers) || []).find((c) => c.id === id);
        if (hit) return clone(hit);
      }
      throw new Error(`browse metadata: no container ${id}`);
    },
    // With a server's udn only that server's hits, as the backend does.
    SearchLibrary: ([, , udn]) => {
      const out = clone(demo.librarySearch);
      const srv = udn && demo.mediaServers.find((m) => m.udn === udn);
      if (srv) out.items = out.items.filter((it) => it.server === srv.friendlyName);
      return out;
    },
    // No speaker in the demo fleet has a USB stick in it.
    LibraryUSBNotices: () => [],
    // A folder play: the speaker plays its first track.
    StartQueue: ([h, , payloadJSON]) => {
      let p = {};
      try { p = JSON.parse(payloadJSON) || {}; } catch (e) { p = {}; }
      const first = (p.items || [])[0] || {};
      state.playing[h] = 'PLAY_STATE';
      state.item[h] = { name: first.title || '', location: first.url || '', art: first.art || '', source: 'UPNP' };
      return undefined;
    },
    // Radio search runs app-side (Wails bindings, not /api/radio).
    RadioSearch: () => clone(demo.stations),
    RadioSearchDetailed: () => ({ stations: clone(demo.stations), relaxed: false }),
    RadioLanguages: () => clone(demo.languages),
    RadioTags: () => [],
    RadioClick: () => undefined,
    RadioVote: () => undefined,
    ResolveStationLogo: () => '',
    SetAppLocale: () => undefined,
    LogClientError: () => undefined,
  };

  // ---- UI 2.0 setup wizard (phase 4): a Bose original that becomes STR ------
  // With scenario.installFlow a stock speaker behaves like the real one: its
  // Bose firmware has no /api/agent/version, so BoxAgentVersion fails for it,
  // and once InstallSpeaker installed it, discovery lists it as an STR
  // speaker on :8888 and its agent answers with the app's build and the
  // Spotify engine present (so the classic install's verify ends at once).
  // Without the flag nothing here changes the models above.
  if (sc.installFlow) {
    state.installed = state.installed || {};
    const stockAt = (h) => { const b = boxByHost(h); return !!(b && b.kind === 'stock'); };
    const asInstalled = (list) => list.map((b) => (b && state.installed[b.host]
      ? Object.assign({}, b, { kind: 'str', port: 8888, version: appInfo.version, build: appInfo.build, offline: false })
      : b));
    const install = models.InstallSpeaker;
    const agent = models.BoxAgentVersion;
    const discover = models.DiscoverBoxes;
    const known = models.RefreshKnownBoxes;
    models.InstallSpeaker = (args) => {
      const r = install(args);
      if (r && r.installed) state.installed[args[0]] = true;
      return r;
    };
    models.BoxAgentVersion = (args) => {
      const h = args[0];
      if (stockAt(h) && !state.installed[h]) throw new Error(`agent not reachable on ${h}`);
      return Object.assign({}, agent(args), { goLibrespot: 'present' });
    };
    models.DiscoverBoxes = (args) => asInstalled(discover(args));
    models.RefreshKnownBoxes = (args) => asInstalled(known(args));
  }

  // ---- recording and overrides ---------------------------------------------
  const overrides = Object.assign({}, sc.bindings || {});
  const counts = {};
  const mock = {
    calls: [], unmocked: [], pageErrors: [], events: {}, scenario: sc, state,
    openCalls: {}, maxOpen: {},
    models: Object.keys(models),
    set(name, spec) { overrides[name] = spec; counts[name] = 0; },
    emit(event, ...payload) { return dispatch(event, payload); },
    resetCalls() {
      mock.calls.length = 0;
      mock.unmocked.length = 0;
      for (const k of Object.keys(mock.maxOpen)) mock.maxOpen[k] = mock.openCalls[k] || 0;
    },
  };
  Object.defineProperty(mock, 'state', { get: () => state, enumerable: true });
  window.__strMock = mock;

  let seq = 0;
  const record = (name, args) => mock.calls.push({ name, args: clone(args), t: Date.now(), seq: seq++ });

  // pick resolves an override spec for the n-th call (0-based) of a binding;
  // null means "no override applies, use the model".
  const pick = (spec, args, n) => {
    if (!spec) return null;
    if (typeof spec.times === 'number' && n >= spec.times) return null;
    if (spec.byHost) {
      const sub = spec.byHost[args[0]];
      if (!sub) return ('value' in spec || 'error' in spec || spec.never || spec.sequence) ? spec : null;
      const s = pick(sub, args, n);
      return s && s.delayMs == null && spec.delayMs != null ? Object.assign({}, s, { delayMs: spec.delayMs }) : s;
    }
    if (Array.isArray(spec.sequence) && spec.sequence.length) {
      const s = spec.sequence[Math.min(n, spec.sequence.length - 1)];
      return s && s.delayMs == null && spec.delayMs != null ? Object.assign({}, s, { delayMs: spec.delayMs }) : s;
    }
    return spec;
  };

  const call = (name, args) => {
    record(name, args);
    const n = counts[name] || 0;
    counts[name] = n + 1;
    const spec = pick(overrides[name], args, n);
    const model = models[name];
    if (!spec && !model && sc.strict && !mock.unmocked.includes(name)) mock.unmocked.push(name);
    mock.openCalls[name] = (mock.openCalls[name] || 0) + 1;
    mock.maxOpen[name] = Math.max(mock.maxOpen[name] || 0, mock.openCalls[name]);
    const done = () => { mock.openCalls[name] -= 1; };
    if (spec && spec.never) return new Promise(() => {}); // stays open for good
    const p = new Promise((resolve, reject) => {
      const answer = () => {
        try {
          // Wails rejects with the Go error's text, a plain string.
          if (spec && 'error' in spec) reject(spec.error);
          else if (spec && 'value' in spec) resolve(clone(spec.value));
          else resolve(model ? model(args) : null);
        } catch (e) {
          reject(String(e && e.message ? e.message : e));
        }
      };
      if (spec && spec.delayMs) setTimeout(answer, spec.delayMs); else answer();
    });
    p.then(done, done);
    return p;
  };

  const IGNORED = new Set(['then', 'toJSON', 'constructor']);
  const App = new Proxy({}, {
    get(_t, p) {
      if (typeof p === 'symbol' || IGNORED.has(p)) return undefined;
      return (...args) => call(p, args);
    },
    has() { return true; },
  });
  window.go = { main: { App } };

  // ---- runtime: a working event registry -----------------------------------
  const listeners = {};
  const count = (name) => { mock.events[name] = (listeners[name] || []).length; };
  const off = (name, entry) => {
    listeners[name] = (listeners[name] || []).filter((e) => e !== entry);
    count(name);
  };
  function dispatch(name, payload) {
    let n = 0;
    for (const entry of (listeners[name] || []).slice()) {
      n++;
      try { entry.cb(...payload); } catch (e) { mock.pageErrors.push(`listener ${name}: ${e && e.message ? e.message : e}`); }
      if (entry.left > 0) {
        entry.left -= 1;
        if (entry.left === 0) off(name, entry);
      }
    }
    return n;
  }
  const noop = () => {};
  const rt = {
    EventsOnMultiple(name, cb, max) {
      const entry = { cb, left: typeof max === 'number' ? max : -1 };
      (listeners[name] = listeners[name] || []).push(entry);
      count(name);
      return () => off(name, entry);
    },
    EventsOn(name, cb) { return rt.EventsOnMultiple(name, cb, -1); },
    EventsOnce(name, cb) { return rt.EventsOnMultiple(name, cb, 1); },
    EventsOff(name, ...more) {
      for (const n of [name, ...more]) { delete listeners[n]; count(n); }
    },
    EventsOffAll() { for (const n of Object.keys(listeners)) { delete listeners[n]; count(n); } },
    EventsEmit(name, ...data) { record('runtime.EventsEmit', [name, ...data]); dispatch(name, data); },
    LogPrint: noop, LogTrace: noop, LogDebug: noop, LogInfo: noop, LogWarning: noop, LogError: noop, LogFatal: noop,
    BrowserOpenURL(url) { record('runtime.BrowserOpenURL', [url]); },
    WindowReload() { record('runtime.WindowReload', []); location.reload(); },
    WindowReloadApp() { record('runtime.WindowReloadApp', []); location.reload(); },
    Quit: noop, WindowSetTitle: noop, WindowShow: noop, WindowHide: noop,
    ClipboardSetText(text) { record('runtime.ClipboardSetText', [text]); return Promise.resolve(true); },
    ClipboardGetText: () => Promise.resolve(''),
    Environment: () => Promise.resolve({ buildType: 'production', platform: 'windows', arch: 'amd64' }),
  };
  window.runtime = new Proxy(rt, {
    get(t, p) {
      if (typeof p === 'symbol' || IGNORED.has(p)) return undefined;
      return p in t ? t[p] : noop;
    },
  });

  // ---- page errors ---------------------------------------------------------
  window.addEventListener('error', (e) => { mock.pageErrors.push(String((e && e.message) || e)); });
  window.addEventListener('unhandledrejection', (e) => {
    const r = e && e.reason;
    mock.pageErrors.push('unhandledrejection: ' + String(r && r.message ? r.message : r));
  });
}
