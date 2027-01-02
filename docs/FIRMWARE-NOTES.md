# Firmware notes: living with the stock SoundTouch firmware

STR runs on top of the unmodified Bose SoundTouch firmware. Reviving
the speakers after the cloud shutdown meant learning a lot about how
that firmware behaves once its cloud is gone. This page collects the
hard-won, reproducible findings so other people working on these
speakers do not have to rediscover them.

Everything here is observed runtime behaviour (service names, local
port numbers, process states). It contains **no** Bose code, no
firmware binaries, and no decompilation. All device identifiers, IPs,
and MACs are placeholders.

In August 2026 these notes were cross-checked against the official
Bose SoundTouch Web API reference (v1.1, dated 2026-04-01). Entries
from that pass carry one of two provenance markers. **Doc-confirmed**
means that reference states the same thing; only its identifiers are
reproduced here, never its text. **Field wins** means the doc says one
thing, the live FW 27.0.6 fleet demonstrably does another, and STR
follows the field observation, with the citation given. The field-wins
entries are the valuable ones: do not "fix" STR toward the doc on any
of them.

## The Portable ~27-minute reboot loop (and how STR fixes it)

**Symptom.** On the SoundTouch Portable, internet radio would stop and
the speaker would reboot itself roughly every 27 minutes. Other models
(ST10/20/30) were not affected.

**Root cause, pinned live with `strace` + `/proc`:**

1. The Portable's battery service, `BatteryMonitor` (the local Bose
   service registered at `127.0.0.1:17002` in
   `/opt/Bose/etc/services.json`), reads the battery's identity chip
   over I2C and looks up a matching "battery personality" module. The
   battery on the test unit reports type `BOSE_A`, which this firmware
   build has no personality for (it knows `BOSE_ICC`, `BOSE_SANYO`,
   `BOSE_SERVICES`). It logs `CRITICAL: No battery personality module
   for BOSE_A` and its main thread then parks on a futex forever. The
   `:17002` listener is never opened. This is deterministic: killing the
   process makes the supervisor respawn it, and it re-deadlocks at once.
2. `BoseApp` (the main firmware app) runs a battery UI client that wants
   `:17002`. With nothing listening it retries `connect()` in a tight
   loop (~137 failed attempts/second), and each failed attempt leaves a
   new client thread pair blocked in `poll`, each holding one eventfd +
   one timerfd that is never reaped.
3. That leaks ~30 file descriptors/minute. When `BoseApp`'s open-fd
   count reaches its internal ~1024 `select()`/`FD_SETSIZE` ceiling, its
   `:8090` HTTP API deadlocks and the Bose watchdog reboots the box.
   ~27 minutes per cycle.

**The fix (STR v0.6.18).** The retry storm is driven purely by
`connect()` *failing*. The instant anything accepts on `:17002`,
`BoseApp`'s client connects and blocks reading instead of spawning a
new leaking thread, the fd/thread count plateaus, and the box stays up.
So the STR agent itself listens on `127.0.0.1:17002` as a fallback when
the port is unserved, accepts the battery client, and drains the
connection. It waits a short grace period and only binds when the port
is free, so on a box whose `BatteryMonitor` is healthy the real service
keeps the port and the agent stays out of the way. On models with no
battery, nothing connects and the listener sits idle. See
`cmd/agent/boseapp_recovery.go`.

**Ruled out along the way** (so nobody re-derives them): it is **not**
STR's `/etc/hosts` cloud redirect (with the redirect off the leak rate
and reboot interval were identical), **not** the STR agent / gabbo
connection (killing the agent did not change the leak), and **not**
diagnostic probing. It is the stock firmware reacting to an
unrecognised battery, which STR papers over.

This also explains the "battery always shows 50%" cosmetic issue on the
same unit: with `BatteryMonitor` dead, `BoseApp` never receives real
battery data. Restoring the real percentage would require replaying the
proprietary `:17002` push protocol; the reboot fix does not attempt it.

## Hardware preset buttons: the gabbo bus

The speaker exposes an internal WebSocket IPC bus on
`ws://127.0.0.1:8080/` with subprotocol `gabbo`. Physical preset-button
presses and connection-state changes are published there. STR subscribes
(read-only) and, on a `nowSelectionUpdated` / preset event, drives
playback over UPnP. This is how hardware buttons 1 to 6 come back to life
without any cloud. See `internal/boxws/boxws.go`.

**Connection lifetime lore (corrected 2026-07-27):** the long-standing
belief that "the firmware drops an idle gabbo socket every ~10 minutes"
was wrong on two counts. The original ~10.5 min drops were real, but the
June 2026 keepalive "fix" only appeared to help: without a pong handler,
gorilla/websocket consumed the firmware's pong replies inside
`ReadMessage`, the read deadline was never refreshed, and the CLIENT tore
down its own healthy connection every ~11.2 min (machine-regular 674.5 s
cadence in field bundles, zero `connection lost` warnings because a
client-side timeout logs differently than a peer drop). Since v0.9.21 the
pong handler refreshes the deadline and the connection is genuinely
persistent; the firmware answers protocol pings indefinitely. Every gap
had been a 10-14 s window that lost a hardware press (#435 feeder) and a
log-churn source that rotated the 32 KB NAND log in ~3.5 h.

### The official notification names (doc-confirmed)

The official doc confirms the `gabbo` subprotocol on `:8080` and maps
its internal notification names onto the wire elements STR parses:

| Doc notification name   | Wire element                |
| ----------------------- | --------------------------- |
| VolumeChange            | `volumeUpdated`             |
| BassChange              | `bassUpdated`               |
| NetworkConnectionStatus | `connectionStateUpdated`    |
| NowSelectionChange      | `nowSelectionUpdated` (a `preset` child carrying a `ContentItem`) |
| SourcesChange           | `sourcesUpdated`            |
| InfoChange              | `infoUpdated`               |
| ZoneMapChange           | `zoneUpdated`               |
| PresetsChangedNotifyUI  | `presetsUpdated`            |
| NowPlayingChange        | `nowPlayingUpdated`         |
| AcctModeChangedNotifyUI | `acctModeUpdated`           |

The doc additionally lists `swUpdateStatusUpdated`,
`siteSurveyResultsUpdated`, and `recentsUpdated`.

### The doc's blind spots (field-only frames)

The doc's notification chapter is provably not exhaustive for
FW 27.0.6. All of these are field-observed and appear nowhere in the
doc: `presetSelectionUpdated`, `powerStateUpdated`, `groupUpdated`,
`languageUpdated`, `balanceUpdated`, `userInactivityUpdate`, the
bare-root forms of `userActivityUpdate` and `errorUpdate`, and the
`signal` attribute on `connectionStateUpdated`. The blind spot runs the
other way too: no field log has ever shown the doc's value-carrying
`<updates><volume>` frame, which would surface in the
unrecognized-frame log as shape `updates/volume` and never has.
Consequence: the unrecognized-frame capture stays; the doc's list can
never replace it.

### `setupAPUpdated`: the speaker announcing it is about to leave the LAN

Field-observed on a rhino SoundTouch 10, FW 27.0.6, 2026-09-06 (#873),
and in the doc nowhere:

```xml
<updates deviceID="..."><setupAPUpdated>true</setupAPUpdated></updates>
```

It is the firmware raising its OWN setup access point. While that AP is
up the speaker is not on the home Wi-Fi, so from a PC it is
indistinguishable from a dead speaker: no ping, no `:8090`, nothing.
On the reporter's box it arrived five seconds after the source flipped
to `SETUP`, in the middle of an install wait, and the desktop app
reported a successful install as a failure because it could not see
any of this.

The agent runs ON the speaker, so it is the only side that ever learns
it. STR types the frame, counts the episodes, and reports them on
`/api/agent/version` (`boxSetup`, `boxSetupEpisodes`, `boxSetupLastSec`)
so the app can explain a blackout afterwards.

### Frame shape traps

- **`zoneUpdated` carries a body (field wins).** The doc shows the
  frame bodyless in every sample. FW 27.0.6 sends a full `<zone>`
  body, and an empty `<zone/>` is the dissolution signal (#70, field
  capture 2026-06-12). Do not simplify the parse toward the doc.
- **`playStatus` is dual-shape (field wins).** The doc shows it as a
  child element only; live firmware builds also ship it as an
  attribute. The dual capture in `wsNowPlaying` stays.
- **`ContentItem` case trap (doc-confirmed shapes).** `presetsUpdated`
  nests `ContentItem`; `recentsUpdated` nests lowercase `contentItem`.
  Go's `encoding/xml` matches case-sensitively, so a future recents
  parser must not reuse `wsPreset`.
- **`updatedOn` vs `updateOn` (doc-internal typo).** The doc's presets
  endpoint chapter spells the timestamp attribute `updateOn` while its
  notification chapter spells it `updatedOn`. STR emits `updatedOn`,
  the spelling proven against the installed base; do not "correct" it
  to the other one.

## `SETUP_LEAVE` is not a one-time repair on every chassis

`POST /setup` with `SETUP_LEAVE` clears a stuck out-of-box `SETUP`
source, and on an ST300 and an scm ST30 that was measured as a
permanent repair: the box did not come back to it. **That does not
generalise.** On a rhino SoundTouch 10 (v0.9.74, 2026-09-06) the box
re-entered `SETUP` three times after three successful clears inside
fourteen minutes, and the episode ended on its own after roughly a
quarter of an hour, or immediately on a plug-pull.

So `SETUP_LEAVE` is a repair of the SOURCE, not of the state machine
behind it. STR clears the source, spends at most four clear attempts on
one episode and then watches without POSTing rather than arguing with
the firmware every fifteen seconds for a quarter of an hour. One
episode is deliberately not "one entry into `SETUP`": the source flips
between `SETUP` and `INVALID_SOURCE` while an episode lasts, and a
budget that refilled on every flip would not be a budget at all, so a
new episode needs the source to stay OUT of `SETUP` for five minutes
first. STR also logs
`setupState` / `systemState` with every clear so the next
bundle can tell a real `SETUP_AP_OOB` from #367's merely stuck source
(`SETUP_INACTIVE` with `now_playing source=SETUP`). Nothing in STR can
stop the firmware re-entering setup, and nothing should try.

## `SETUP_ENTER, RequestType =1` is a read, not a setup

Every `GET /setup` leaves this in the box syslog, in the same second:

```
WifiConfigTopState:INFO HandleMessage: EVT_SYSTEM_SETUP: SETUP_ENTER, RequestType =1
WifiConfigTopState:INFO HandleMessage: EVT_SYSTEM_SETUP: ROM_GET , so sending response
WifiConfigTopState:INFO WifiConfigTopState rsp(<setupStateResponse state="SETUP_INACTIVE" systemstate="SETUP_LANG_SET" />)
SYSCTRL-STD-OP-STATE:INFO EVT_SYSTEM_SETUP: GET(SETUP_ENTER)
```

The `SETUP_ENTER` is the request's default enum value, not a state
change: the answer is `SETUP_INACTIVE`, and nothing changes state. STR's
reconcile reads `/setup` before every `/presets` read, so this block
shows up every five minutes and right beside the boot-time preset check.
A real setup entry carries a `ChangeState(...)` clause (for example
`ChangeState(StdOp >> SetupMode)`), and the box-log forensics keep only
those in the agent log (#2479).

What the boot-time account re-assert (`setMargeAccount`) does cost is
the speaker's preset list: the firmware re-onboards with marge, reads
the account document again, and drops its preset list and hardware-key
registrations when it does. It does **not** rebuild them from the
account document. A field test on a Portable in standby (2026-12-12)
read the list empty 5.9 s after STR's POST went out and still empty
16 s after it, with a single account read in between; only STR's full
re-sync brought the six keys back, and a Portable and an ST30 showed
the same after that day's updates. So `/presets` stays empty after the
re-assert until STR writes the keys back.

STR treats that as the expected consequence of its own re-assert (keyed
to STR's POST, for two minutes after it): the reconcile writes every key
back as soon as it reads the empty list and logs one INFO line, "the
speaker dropped its keys when STR re-asserted its account; writing them
back". The `box reports an EMPTY preset list` WARN is kept for an empty
list no recent re-assert explains. For about 15 s after the POST's
answer the empty list also does not make a pressed key "dead", does not
count as keys missing at a playback hold ceiling, and the initial sync
does not write every slot a second time behind the reconcile's pass. A
second account read of the same boot can wipe the keys again; the
account-read recheck (`accountresync.go`) writes them back after it.

### A change on one speaker makes the others drop their keys

STR gives every speaker the same account id (`stick@local`). When the
account changes on one of them, the firmware of all the others reads its
own account document again, and drops its preset list with it. Seen on
three ST10 (firmware 27.0.6, field bundle 2026-12-30): a music server was
added or removed 21 times on one speaker, and each time both others sent
`GET .../account/stick@local/full` within 0.4 s of it. STR sends the other
speakers nothing; how the firmware tells them is not known. A preset write
does not trigger such a read.

So any account read, at any time, is followed by one key check. A speaker
that is awake gets its keys back within about 20 s (at most one check a
minute), one that plays a native station once that has settled (next
section), and a sleeping one once the account has been quiet for two
minutes (`asleepWriteQuiet`, see "Deep standby").

A sleeping speaker cannot simply wait for its wake, because on some models
a press on an empty key from standby is lost. Field logs, keys that did
hold a station, 2026-12-27 to 2026-12-30:

| Model | Key trace of a preset press |
|---|---|
| ST10 (rhino) | analytics line while awake (Bluetooth, AUX, radio); none for any of the 6 selections out of `STANDBY` on the same speaker |
| Wave SoundTouch, CineMate (lisa, scm and sm2) | none, awake or asleep, although the trace level was accepted |
| ST20 (spotty) | press and release, also out of `STANDBY` (not for every selection) |
| Portable (taigan) | press and release, also in `STANDBY` (measured 2026-09-06) |

An empty key sends no selection frame either, so on the first two rows STR
never learns of the press. On the other two the dead-key path plays it, 4 s
after the press plus the time of the wake.

The write itself does not wake the speaker. The bundles of the same days hold
41 key syncs into `STANDBY` after which `/now_playing` still said `STANDBY`
seconds later and no stream was fetched: ST10 (19), ST20 sm2 (7), Portable
(6), ST30 scm (3), Wave sm2 (3), CineMate (2), SoundTouch 300 (1). The source
frame out of standby that often follows is not a wake. The three syncs that
ended awake each had a play running at the same moment. Not logged: an ST20
or a Wave of the scm generation. The one documented case where the write does
start music is a speaker STR has just woken for a group (#900); there it
waits.

### What a preset write does to a speaker that plays

Read from the agent logs of field bundles (2026-09-08 to 2026-12-30): the
gabbo source frames and the stream proxy's connection in the 12 s after
each full key write.

| Speaker state at the write | Keys written | What happened | Seen on |
|---|---|---|---|
| native station (`LOCAL_INTERNET_RADIO`) playing for 34 s or more | all native | no source change, no stream drop, 6 of 6 | ST10 (rhino, 2; the keys were missing from its list), ST20 (spotty, 3), Wave SoundTouch III (scm lisa, 1) |
| native station playing | mostly UPnP form (Spotify keys) | source goes to `UPNP` 0.3 s later | ST30 (sm2 mojo) |
| `UPNP` | native | source goes to `LOCAL_INTERNET_RADIO` | ST10 |
| native station started 1 to 4 s before | either | the start breaks off, the source flips several times | ST10, ST20, Wave |
| `STANDBY` | either | a source frame out of standby within 0.1 to 1.2 s | ST10, ST20, ST30 |

So a write takes the speaker to the source it names. It is harmless only
when that is the source already playing and the start is over. Not seen
yet: taigan, an all-native write on mojo, and a speaker leading a group.
No row says what a listener hears; an open stream connection and an
unchanged source are what the logs can show.

STR uses the first row once (`cmd/agent/reassertdrop.go`, #2829): keys
dropped by its own re-assert or by a later account read are written back
about 30 s into the native station that plays, when every key is a radio station
and the speaker is in no group. Those writes use the native form or
nothing, each after a `now_playing` read that still shows the station.
Every other write into STR's own playback waits for
`forcedPlayHoldCeiling`.

## Reaching the agent on BCO speakers (chipset whitelist)

On the newer "BCO" chassis (the Portable, and every `scm`-module
chassis observed so far — the scm revisions of the ST20, ST30 and Wave,
plus the SA-4 — as well as `sm2` boxes carrying the SMSC bridge)
the network chipset only routes inbound external TCP to listeners owned
by a Bose binary. A normal listener like the STR agent on `:8888` is not
reachable from the LAN as-is. STR works around this two ways:

- An `iptables` PREROUTING `REDIRECT` maps an externally reachable,
  Bose-owned port to the agent (the path STR uses on BCO today).
- An `LD_PRELOAD` shim (`usb-stick/shim/shim.c`, built from source on
  every release) can hook `accept()` inside a Bose process to forward
  connections. It is **skipped on every catalogued chassis today**: on
  whitelisted chassis (Portable `taigan` AND ST20 `spotty`) it races the
  firmware's service-init and wedges boot, and on the SM2 chassis
  (`rhino`, `mojo`) it is unnecessary and cannot even load on `mojo`
  (live ST30, #123). The iptables REDIRECT is the production path
  everywhere it matters; the shim never runs on its own any more
  (`STR_FORCE_SHIM_TAIGAN=1` or `STR_SHIM_VARIANTS` switches it on for a
  hardware session).

The SM2 chassis (ST10 `rhino`, ST30 `mojo` — labelled "Series-II" in
`MODELS.md`, `IS_SERIES_ONE` unset in `run.sh`) does not need the REDIRECT;
its agent is reachable directly once `run.sh` opens `:8888` with an
`INPUT ACCEPT` rule. Note the label inversion: `run.sh`'s
`detect_series_one` returns 1 for the *whitelisted* chassis
(`taigan`/`spotty`/`scm`), not for `rhino`.

## An ST10 can lose the firewall rule that lets its own LAN in

On `rhino` (ST10) Bose's daemon `Firewall -4i wlan0
/etc/init.d/Firewalls/update_iptables` rebuilds the whole filter table and
takes the subnets from `ip addr show dev wlan0`. The INPUT chain it writes ends
in

```
-A INPUT -i wlan0 -p tcp -m tcp --dport 17008 -j DROP
-A INPUT -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT
-A INPUT -s <own subnet> -i wlan0 -j ACCEPT
-A INPUT -i wlan0 -j DROP
```

Measured on one ST10 on 2026-12-31: Wi-Fi dropped for a second during boot, and
the chain came out without the third line. The speaker kept playing and
answered on STR's own ports and ping, while `:8090`, `:8080`, `:8091`,
`:17000`, SSH, discovery and groups were dead from the LAN for as long as the
chain stood. That the daemon does not always run the script again when the
address returns is an inference from this one case.

`run.sh` repairs it in its 30 s firewall pass (`fw_heal_lan_accept`): a
`-i IFACE -j DROP` with no ACCEPT for the interface's current subnet above it
gets exactly the missing line, directly above the DROP. Chains without such a
DROP are left alone. The setup log says "accept rule put back above its DROP",
and `net_reachability.lan_accept_repair` in the diagnostic gives the last
repair and the last failed try of the current boot.

## Bose internal HTTP buffer cap

Bose's internal HTTP library (used by `BoseApp` on `:8090` and the
SoftwareUpdate service on `:17008`) caps a POST at ~1536 bytes including
the request line and headers. Any STR call routed through `:17008`
without an active shim must stay under that, which is why the agent OTA
has an SSH fallback for the binary upload. The official Web API doc
documents no request size limit anywhere; the measured cap is field
knowledge and stands.

## A speaker name with `&` takes the UPnP renderer down

The UPnP renderer on `:8091` pastes the speaker's name into its device
description (`/XD/BO5EBO5E-F00D-F00D-FEED-<deviceID>.xml`) without XML
escaping it. Measured on a Portable, FW 27.0.6, 2026-10-28 (#1582): after a
rename to `Test&B` (posted correctly escaped to `:8090/name`) the description
served `<friendlyName>Test&B</friendlyName>`, and after the next boot the
renderer did not come up at all. The description and every SOAP call answered
404, and the syslog said `gupnp_root_device_get_ssdp_resource_group: assertion
'GUPNP_IS_ROOT_DEVICE (root_device)' failed`. A name stored as invalid UTF-8
(a lone Latin-1 byte) did the same. Renaming back and rebooting cured it.

Spotify and the music library both play through that renderer, so neither
works while native radio does. `:8090` itself escapes the name correctly, so
nothing else looks wrong. STR writes names only through
`speakername.Sanitise` (`&` becomes `+`, `<` and `>` are dropped, invalid
UTF-8 is read as Latin-1), and the agent recognises a bad name the Bose app
or the stock web UI set (`internal/webui/speakername.go`): it reports
`speakerNameUnsafe` on `/api/agent/version`, probes the description once
after a renderer 404, and offers a rename-and-restart on
`POST /api/box/name/repair`. On a speaker whose restart plan
(`GET /api/box/restart`) is agent-only, the repair renames without the
restart and answers `{"status":"unplug","name":...,"battery":bool}`: a
software reboot can leave that chassis dark for hours, so the owner unplugs
it (a Portable: charger, hold AUX), and the app and the phone page say so.

## The `:8090` HTTP API vs the official doc

### The error envelope and the code table

An HTTP error is an `<errors deviceID="...">` envelope wrapping one or
more `<error value="..." name="..." severity="...">` elements; a
malformed request can instead get a bare `<error>` body with no
envelope (doc-confirmed). The gabbo `errorUpdate` frame shares only the
inner `<error>` element shape; the doc's own section on that frame is
empty in the text extraction we have.

The doc names exactly one error code: 1019 `CLIENT_XML_ERROR`. Every
other code STR handles is field-learned and appears nowhere in the
doc, which makes this table the authoritative list:

| Code | Name (field-learned) | Where it shows up |
| ---- | -------------------- | ----------------- |
| 1005 | `UNKNOWN_SOURCE_ERROR` | selecting a source the firmware has no live registration for |
| 1036 | `UNABLE_TO_PROCESS_NOT_LOGGED_IN` | recalling or selecting a source without a live marge login; often paired with an `UpnpRcvdContentItemInWrongState` marker |
| 3101 | `AUDIO_ERROR_BAD_URL` | stale or unplayable stream URL on recall |
| 3103 | `AUDIO_ERROR_TIMEOUT` | the stream did not start in time |
| 4502 | `BMX_JSON_PARSE_ERROR` | malformed body on the BMX JSON paths (#600) |
| 5510 | `GROUP_ALREADY_EXISTS` | `/addGroup` against a stale stereo pair |
| 5580 | `GROUP_CREATE_GROUP_ON_MARGE_ERROR` | `/addGroup` while the box's marge session is broken |

### Status enums: values doc-confirmed, one semantic field-corrected

- **`PLAY_STATUS` is a closed five-value enum** (doc-confirmed):
  `PLAY_STATE`, `PAUSE_STATE`, `STOP_STATE`, `BUFFERING_STATE`,
  `INVALID_PLAY_STATUS`. STR's busy/idle discriminators over it are
  therefore provably exhaustive, not best-effort.
- **`ART_STATUS`** (doc-confirmed): `INVALID`, `SHOW_DEFAULT_IMAGE`,
  `DOWNLOADING`, `IMAGE_PRESENT`. Field caveat: `IMAGE_PRESENT`
  promises nothing about rendering. The speaker reports it for SVG and
  ICO URLs its display cannot draw, and on native radio it reports it
  and then never fetches the image at all (see the display-logo
  section below). STR's raster preference at preset-save time stays.
- **`SOURCE_STATUS` is exactly `{UNAVAILABLE, READY}`**
  (doc-confirmed), **but its meaning is not what the doc says (field
  wins).** The doc reads the `/sources` status as availability; on
  27.0.6 it is a connection indicator. `UPNP` reports `UNAVAILABLE`
  while it is actively playing, and unpaired Bluetooth reports
  `UNAVAILABLE` too. This mismatch is the root of the native-vs-UPnP
  preset split and the whole 1036 story, so STR applies it per path:
  `READY` is required before writing native `LOCAL_INTERNET_RADIO`
  presets, and `UNAVAILABLE` is treated as dead only for
  account-linked cloud presets during write-back, because the firmware
  itself drops those. The doc also omits the `isLocal` and
  `multiroomallowed` attributes STR parses off `/sources`.

### Endpoint truths

- **`/setZone` takes a slaves-only member list (field wins).** The
  doc's zone samples put the master into the member list. FW 27.0.6 on
  `rhino` and `spotty` silently rejects that body: after commit
  df7764a shipped the doc shape, a live fleet check showed an empty
  liveMaster and zero live members everywhere, and 7e58171 reverted
  it. Do not "align" the zone body with the doc.
- **`/nowPlaying` vs `/now_playing`.** The doc spells the playback
  read `/nowPlaying` and offers `/trackInfo` as an identical-shape
  alias. The underscore `/now_playing` STR uses everywhere is a live
  firmware alias the doc omits; both spellings answer on live boxes,
  while `/trackInfo` rests on the doc's word alone, untested here.
  Renaming for conformance would be churn with zero gain.
- **`/presets` is officially GET-only** (doc-confirmed). The TAP CLI
  write path STR uses is the only preset write path there is, not a
  workaround for a missed HTTP call.
- **`/key` press-then-release with a `sender` attribute** is exactly
  what STR sends (doc-confirmed). The doc has no power endpoint beyond
  the POWER key and defines no power-state notification. The field is
  split by firmware build: some send the field-only
  `powerStateUpdated` (blind-spot list above) on a power press, while
  the Portable (taigan) on 27.0.6 sends no dedicated power frame at
  all (verified live 2026-06-13); a press then surfaces only through
  generic frames (a now-selection restore, a `userActivityUpdate`,
  varying per chassis), which is why `internal/boxws` listens for the
  dedicated frame and its stand-ins alike. The real
  power-off STR relies on is the undocumented GET `/standby`, where
  POST answers 400.
- **`/volume` POST accepts a `muteenabled` child**, applied before the
  volume value; per the doc the box unmutes only when the posted
  volume exceeds the current one. Unverified on 27.0.6: STR never
  writes mute, so nothing depends on it. Recorded so nobody trusts it
  untested.
- **A zone join raises a quiet member to a floor.** A SoundTouch 10
  (rhino, 27.0.6) that joins a zone below level 10 is set to 10 by its
  firmware at the moment of the join, whether it stood at 0 or at 3; at 12
  it stays at 12 (measured 2026-12-31, two rounds each). The same 10 is its
  power-on level. A mute set before the join is lifted together with that
  jump, so muting cannot hide it, and a level written before the join does
  not last. What is left is one write right after the `zoneUpdated` frame.
  That frame, and the volume frames, can reach STR seconds late while the
  speaker is still waking up (2.8 s seen), so a volume frame may tell of a
  level that is already gone.

### Endpoints the doc does not know exist

None of these appear in the doc at all; they are field knowledge:
`/standby`, `/balance`, the `/getGroup` family, `/networkInfo`,
`/clockDisplay`, `/language`, `/setup`, `/getActiveWirelessProfile`,
`/performWirelessSiteSurvey`, `/listMediaServers`,
`/setMusicServiceAccount`, `/navigate`, `/supportedURLs`,
`/setMargeAccount`.

## Discovery on the wire: mDNS and SSDP

- **mDNS `_soundtouch._tcp.local` is the sanctioned service type**
  (doc-confirmed), and STR browses it already. The
  `_bose-soundtouch._tcp` alias STR also browses appears nowhere in
  the doc: it rests on field observation alone, so keep it or drop it
  on field evidence only, never on the doc's authority.
- **SSDP identifiers** (doc-confirmed on paper, not yet
  Wireshark-verified on FW 27.0.6): speakers are providers under
  `urn:schemas-upnp-org:device:MediaRenderer:1`, send NOTIFY
  `ssdp:alive` / `ssdp:byebye`, and advertise a `CACHE-CONTROL`
  max-age of at least 1800 s. Until a packet capture on 27.0.6
  confirms this, treat it as the doc's word, not the fleet's.
- **Announce expiry (field wins, deliberately).** The doc mandates
  dropping a device when its max-age expires. STR retains expired
  announces for 24 hours on purpose, because one lost multicast
  datagram once cost a user their media library (#341). The deviation
  is intentional and stays.

## NAND override beats the SD card

The SD card the firmware boots from is unreliable for writes. STR
installs `/mnt/nv/streborn/run-override.sh` on the speaker's NAND, which
the boot path runs **in place of** the SD-based entry point. Treat the
SD card as read-only. Do not re-exec `run-override.sh` while it is
already running: it collides with the Bose service manager and leaves the
speaker in a bad state.

## The Wave SoundTouch keeps English whatever `/language` says

`POST /language` on a Wave SoundTouch answers 200 and broadcasts
`languageUpdated` with the new value, then a second `languageUpdated`
with 3 (English) 26 to 183 ms later. Two independent field bundles
(2026-07-25 and 2026-12-06, the latter seven German saves in four
minutes) show the same pattern, and the agent logs it as "sysLanguage
overwritten right after a change". The marge trail is silent in that
window and the Wave's own setup menu has no language item, so the
second write comes from the firmware itself. Retrying does not help.

What STR does about it: Speaker settings reads the language back once,
a second after the save, and says plainly when the speaker went back,
instead of a success toast over a value the speaker no longer holds
(`desktop-app/frontend/src/boxlanguage.js`).

## A Bose "factory reset" does not remove STR

The on-device factory reset (and the Bose app's reset) clears only what
Bose tracks: pairing, account, friendly name, Wi-Fi profile. It does
**not** touch `/mnt/nv/streborn/`. After a reset, STR is still installed
and boots automatically once the brief setup-AP window times out.
Removing STR is therefore a separate, explicit "Uninstall STR" step.

## A Portable whose battery does not answer can play in silence

The Portable's smart battery sits on I2C bus 0 at address `0x0b`
(`internal/battery`). On a healthy Portable the first read after a boot
succeeds (two test units, 2026-12-06: charge, voltage and temperature on the
first try after every boot, no failed read in the log). A field unit
(2026-12-06) answered every read since boot, in five boots in a row, with
`battery: read register 0x0d: remote I/O error`: the gauge does not
acknowledge its address at all (`EREMOTEIO`; some I2C drivers say `ENXIO`).
That speaker took a station, the firmware reported `PLAY_STATE`, `AudioIF`
said PLAYING and bytes flowed, the display worked, and nothing came out. A
worn-out or cut-off pack is the usual cause; Bluetooth from a phone staying
silent too confirms it is not the stream.

STR raises the speaker fault `battery-no-answer` (`internal/webui/
speakerfaults.go`, the rule in `battery.go`) when at least four reads in a row
went unanswered over at least six minutes and none has succeeded since the
agent started; a busy or garbled bus (`EIO`, a timeout) does not count. The
desktop app and the phone page then say what it means and what to try. A
successful read clears it. The rule reads nothing of its own: the battery
watch (every two minutes) and the status polls already read the gauge.

## A group member that keeps losing the group's sound

In a multiroom group the main speaker sends the audio to each member over
the home network. When that path keeps breaking, only the MEMBER's firmware
says so: `APServer` logs `ElementRequested - PlaybackFailure
ERROR_SLAVE_PLAYBACK_FAILURE : session N`, the member drops out, and the main
speaker plays on without an error of its own. Field case #2300 (2026-12-05/06):
a Wireless Link Adapter, and on another day an ST10 behind an ST30, logged it
every ~150 s (once every 46 s) while following; both sat on another mesh
access point than their main speaker. The only trace was the member's agent
log. Putting both on the same access point is the cure; a cable is not
always an option (the Wireless Link Adapter has no network socket).

The same words are logged by the MAIN speaker of a stereo pair or group whose
partner never decodes (#2228, `internal/webui/spotify_pair_wait.go`), so the
line alone does not tell which side is at fault.

STR raises the speaker fault `group-audio-lost` (`internal/webui/
groupaudiofault.go`) on the member only: at least two
`ERROR_SLAVE_PLAYBACK_FAILURE` lines within ten minutes, each logged while the
speaker's own `zoneUpdated` frame names a master that is none of this
speaker's ids (with no own id known the role is unknown and nothing counts).
A line `logread` replays from its ring at a restart does not count. It clears
when the zone dissolves, when the speaker leads the zone or follows another
main speaker, and after fifteen minutes without a new failure, which is
checked when the fault list is read. It is a notice, not an error: the group
plays on. Nothing of its own is read or written: the syslog reader and the
gabbo zone frame already deliver both halves.

## A CineMate 220 whose install access opens late, or not at all

On a CineMate 220 (`/info` type `Cinemate`, `sm2`, `lisa`, firmware 27.0.6)
the stick-free unlock over `:17000` failed on every attempt from 2026-12-27 to
12-31, with `:22` closed for 180 s and, on 12-31, for 240 s after the restart.
`:22` was seen open once: in the failure report gathered about two seconds
after the stock addresses had been written back and the next restart sent
(2026-12-29 12:03). So the injected command does run on this chassis. What
starts it is **not known**: a late run from the first start, the write of the
stock addresses, or the second restart all fit.

The write ORDER over `:17000` decides what survives the restart, the same rule
measured on a poisoned SoundTouch 20 (gesellix/Bose-SoundTouch#471, documented
in `telnet_bootstrap_marge.go`): **`envswitch boseurls set` commits the running
configuration layer as it stands when it runs, and a `sys configuration` write
issued AFTER it does not survive the next start.** `margeServerUrl` and
`swUpdateUrl` have an `envswitch` form; `statsServerUrl` and `bmxRegistryUrl`
have none, so they can only be written with `sys configuration` and only persist
if an `envswitch` is committed after them.

That rule explains the PARTIAL leftovers. The restore STR used to send
(`envswitch` first, then the four `sys configuration` lines) left exactly
`statsServerUrl` and `bmxRegistryUrl` on the unlock's `str-setup.invalid` after
the restart, and those are precisely the two that have no `envswitch` form and
so depend on a commit after them: measured that way at the start of the next
attempt five times. The unlock's OWN injection writes already end with
`envswitch`, so the injected `margeServerUrl` is committed and survives the
first start, which is why the injection fires at all; it is the restore, not the
unlock, whose order lost those two stock values.

One attempt (12-29 11:38) is **not** explained by the write order: it began with
the WHOLE injection back, all five values, not just the two orderless ones, and
`:22` was closed, eleven minutes after the restart. Other attempts (11:24 and
12:00) began fully stock. That does not show that the old restore worked: 11:24
fits a speaker that never restarted, 12:00 probably followed a factory reset.

STR now sends the restore's four `sys configuration` stock writes first and an
`envswitch` last (it still opens with one too, so a dropped session leaves the
persistent layer clean), so the stock addresses are committed. The restore is
only treated as done once all four addresses read back stock, not when the
write merely returned without an error (envswitch can answer without "OK":
gesellix/Bose-SoundTouch#515); a restore that cannot be confirmed is retried,
and if it still cannot the install says the cloud addresses may be wrong rather
than that they were put back.

A restart counts only once STR has seen the speaker go down: ten seconds
without an answer on `:8090` and `:17000`, since a real one is silent for 36 s
and more (table below) and a gap in the Wi-Fi is not. At least one logged attempt never
went down after `sys reboot`. If the speaker is still up 25 s after the command
it is sent again; a silence that is running at that moment is waited out first.
If it stays up after that too, the install asks the owner to
unplug it for ten seconds. This happens at the FIRST start, while the injection
is written, because only a start with the injection in place can run it. The
closing restart, after the restore, is sent again once but asks nobody: a power
cut would no longer open the access then. "Still restarting" and the read-backs
are reported only for a restart that was seen. `:22` is watched without a gap
(`unlockwatch.go`); look for "install access (port 22)" and "read the addresses
back" in a report.

Measured after one `sys reboot` over `:17000` from standby, looked at once per
second (2027-01-01), seconds after the command. Each port had one unbroken
silence:

| Model | `:8090` silent | `:17000` silent | both silent |
|---|---|---|---|
| Portable | 0.5 to 56 | 0.5 to 36.8 | about 36 s |
| SoundTouch 10 | 3.5 to 62 | 2.5 to 62 | about 58 s |

What first OPENS `:22` on this chassis is still **not proven**: a late run from
the first start, or the closing restart, both fit the one sighting. The new
read-back lines are there so the next bundle settles it.

**What got one owner past it** (January 2027, one speaker, confirmed by the
owner): reflashing the same firmware, 27.0.6, from a USB stick. After it the
ordinary STR install went through. The steps are the owner's report, port A
and the button included; nobody here has repeated them.

1. Put the firmware file, `Update.stu` for the sm2 CineMate
   ([`FIRMWARE-UPDATE.md`](FIRMWARE-UPDATE.md) has the download), in the root
   of the stick.
2. Unplug the speaker and put the stick in port A.
3. Hold the SoundTouch button while plugging the power back in, and let go
   when the light is solid yellow.
4. When the update is done, set up the Wi-Fi again, then install STR.

Why it helped is not known.

## A CineMate that joins a group can hang on DOWNLOAD

On a SoundTouch 120 / CineMate 120 (`/info` type `Cinemate`, `sm2`, `lisa`)
the firmware can start its own software update when it joins a multiroom group
(#2755): about 1.3 s after `zoneUpdated` the source goes to `UPDATE`,
`<SoftwareUpdateStatus>` reports the failure `authentication_error`, the group
falls apart after 3 to 4 s, and the console shows DOWNLOAD with an empty bar
until it is unplugged. The first owner saw the same with the original Bose app
and no STR on the speaker; both owners known to have tried a group ran into it.
Nothing on the adapter repairs it: unplug console and adapter for a minute.

The app and the phone page say so while such a console is in the group being
made and for five minutes after (`desktop-app/frontend/src/consolehint.js`,
`paintConsoleNote` in the phone page); grouping is never blocked. In a
diagnostic file, `software_update_events` carries `sinceZoneChangeMs`, the time
from the last zone update to the failure.

## A SoundTouch 300 the TV wakes can go back to the radio, and selecting TV then can cost the picture

Radio plays, the soundbar is switched off, the television wakes it (#3004,
three bundles of one owner, 27.0.6). In 9 of 24 such wakes the bus showed
`STANDBY -> PRODUCT` and 2.38 to 2.45 s later
`PRODUCT -> LOCAL_INTERNET_RADIO` with the station from before. STR had sent
nothing and no key was logged. How long the soundbar was off does not decide
it: 3.9 to 13.8 s in the nine, 3.7 to 30.4 s in the others. All five wakes that
followed a TV session instead of the radio stayed on the TV, too few to prove
that the last source decides.

**Selecting TV is not a safe repair.** The owner selected TV after such a
switch, with STR's page (`/select` `PRODUCT`, `sourceAccount="TV"`) and with the
Bose remote. The soundbar showed TV, and the television dropped its picture and
reported no signal on the HDMI port the soundbar hangs on. The same selection
was fine when the radio had been playing since before the television came on. So
the television seems to take the selection for a request to show the soundbar's
own port (HDMI-CEC). That is an inference: the speaker's log has no line about
HDMI or CEC. The selections after a switch came 10 to 43 s later; an earlier one
has not been tried. Since both ways in end the same, no other command is known
that gives the TV sound back without that risk.

STR therefore only logs such a switch (`tv wake:` lines,
`internal/webui/tvwake.go`). Stop, which otherwise puts a soundbar back on the
input STR's playback took it from, does not do so after a switch to the radio
1.5 to 3.5 s after the wake, whatever STR knows about the time before it. That
includes a station a person starts in that gap, because the two look the same
on the bus. Switches outside the gap are handed back as before. What works meanwhile: leave the radio on, switch
the television on, then select TV.

## No battery-backed clock: TLS breaks after a cold boot

SoundTouch speakers have no battery-backed RTC. On a cold boot the kernel
clock starts in the firmware's build epoch (observed as mid-2015) and only
jumps forward once NTP syncs, which can be delayed or, on locked-down
networks, never happens. While the clock is stuck in the past, Go's default
TLS verifier rejects every HTTPS upstream as "certificate is not yet valid":
the cert's `NotBefore` (a real 2026 date) is in the future relative to the
box's 2015 clock. The visible symptom is that plain-HTTP radio (e.g. some BBC
streams) plays but HTTPS radio (e.g. Virgin Radio) and the Spotify sidecar's
`apresolve.spotify.com` fetch do not (#296).

The stream proxy mitigates this for radio: when the local clock is
implausibly old it still verifies the certificate chain to the system roots
and the hostname, but relaxes the time-validity window (see
`clockTolerantTLSConfig` in `internal/streamproxy/tlsclock.go`). Verification
tightens again automatically once the clock is corrected. The agent
additionally corrects an implausibly old clock at start and keeps retrying
from an HTTP Date header until a sane time is set
(`internal/clocksync`, #296/#375), which also covers the Spotify sidecar.

**A plug-pull boot can stay poisoned even after the clock heals** (#419
Finding 4, on-site ST30 capture): the Bose firmware processes start on the
2015 clock, and on such boots every playback died within 2-13 s for the
whole boot even though the clock was corrected shortly after; only a soft
reboot (API-triggered, clock stays sane) cured it, reproduced twice. The
agent logs `clock forensics` markers (implausible-at-start, healed-after-
firmware-boot) and exposes `clock_status` in `/api/debug/state` so bundles
show exactly this sequence. Practical rule: after a wall power-cycle that
misbehaves, prefer a software reboot over another plug pull.

## The standby clock: STR keeps the owner's setting (#979, #1226)

The clock a speaker shows in standby is the firmware's own (`/clockDisplay`
on `:8090`), separate from the Linux clock above. Its configuration is one
element with six attributes on FW 27.0.6:

    <clockDisplay><clockConfig timezoneInfo="Europe/Berlin" userEnable="true"
      timeFormat="TIME_FORMAT_24HOUR_ID" userOffsetMinute="0"
      brightnessLevel="70" userUtcTime="0" /></clockDisplay>

A POST needs the `<clockDisplay>` wrapper (a bare `<clockConfig/>` is 400
`CLIENT_XML_ERROR`), and with a real zone `userOffsetMinute` must be 0 or the
clock is shifted twice. The firmware drops this setting now and then, and
until now STR only ever wrote it from the app switch or at install.

So the owner's choice lives on NAND (`/mnt/nv/streborn/standby-clock.json`,
`internal/standbyclock`) and the agent puts it back:

- once per agent start, as soon as `:8090` answers and the system clock is
  plausible (a forced write; six attempts over about 20 minutes, no loop);
- on a standby or a wake (syslog ring or gabbo bus), one read of
  `/clockDisplay` and a write only when it differs from the stored choice, at
  most one check every 3 minutes.

With nothing stored, a clock the speaker has switched on is adopted as the
choice (so speakers set before this version are kept); an off clock is left
alone. The app and the phone page write through `POST /api/box/standby-clock`
(`{enabled, timezone, offsetMinutes, format24, brightness?}`; brightness alone
changes only the brightness); an agent older than that gets the app's direct
firmware write. Logged at INFO as `standby clock: ...` (`comp=standbyclock`).

What re-applying cannot fix: a display clock that is frozen (the Portable on
2026-07-14 ignored every POST until a reboot). That stays a reboot.

**Brightness (#1226).** `brightnessLevel` is 0 to 100, 70 out of the box. STR
sends it with every clock write: the stored level, else the speaker's own (so
a switch never resets a dimmed clock in case an omitted attribute means "back
to 70", which is untested). A speaker that refuses the attribute with a 4xx is
written again without it. After each write the clock is read back once, and
`brightnessHonoured` says whether the speaker reports the written level; only
a level the speaker took counts when the keeper compares later, so a model
that ignores it is not written again and again. Which models really dim the
panel is untested (see the PR for the list to try). Where STR draws its own
playback screen (`internal/oled`), a level below 70 scales STR's grey levels
by level/70 (lit pixels stay at least grey 1); 70 and above draw unchanged.
If the firmware's level turns out to set the panel contrast for everything,
STR's screen would be dimmed twice on that model.

## Deep standby: what resets the countdown

SoundTouch speakers drop into a deep standby (network fully off, woken
only at the device) after a long idle period. Which activity resets that
countdown was pinned down via #119 (ST30 fleet bundles, 2026-07-26):

- **Box-API READS do not block deep standby.** v0.9.16 speakers deep
  slept fine under 5-minute read-only heartbeats and periodic
  `GET /presets` reconciles.
- **Box-API WRITES reset the countdown.** From v0.9.17 the (then
  ~11-minute) gabbo reconnect cycle scheduled a forced key re-sync with
  two blind `AddPreset` writes per cycle; fleet boxes stopped deep
  sleeping entirely (`/proc/uptime` spanning days). v0.9.21 removes the
  reconnect churn and skips the forced re-sync while a box demonstrably
  idles in standby.

- **The maintenance pass wrote into sleeping speakers too.** Until the
  account-read check above, a key list that had gone empty was refilled
  every five minutes whatever the speaker did: the write ledgers of two
  sleeping ST10 read `addpreset@STANDBY=20` for one hour (2026-12-30).
  Lost keys are now written into a sleep once per loss, and again only
  after another account read: at most three times, after 2 minutes, 30
  minutes and 2 hours without an account read, and after that at the wake. The first ten minutes after the agent start are exempt: a
  freshly booted speaker reads `STANDBY` as well.

Standing rule for all future work: any feature that would add periodic
box-API writes must be checked against this countdown first. Keep-awake
mechanisms are explicitly out of scope for STR; a deep-sleeping speaker
being unreachable over the network is correct behavior, surfaced in the
UIs as a dimmed sticky tile.

## The speaker display shows the source logo, never the station logo

On a native radio preset the speaker's own display shows the STR mark for
every station. This is not a bug in the artwork URL and it is not a
substitution: **the firmware never fetches per-station art on this path.**

What it does fetch, once, 0.2 s after it reads the BMX service registry
during pairing, is the two service icons
(`/media/bmx-icons/orion/monochrome_v2.png`,
`/media/bmx-icons/tunein/monochromePng.png`), and STR serves the STR mark
there (`internal/webui/bmxicons.go`). That icon is the picture on the
display: it belongs to the SOURCE, not to what is playing.

Meanwhile `now_playing` carries a correct per-station URL and the firmware
declares `artImageStatus="IMAGE_PRESENT"` for it, then never requests it.
Measured on a Portable (taigan) and an ST30 (mojo/scm); the same two icon
fetches appear on an ST10 (rhino). Before presets became native, playback
went through UPnP, where the artwork travels inside the DIDL metadata,
which the firmware does render. That is why the logos used to be there.

Three routes have been tried and all are closed:

1. **Fix the ContentItem art URL.** Nothing to fix: fetching the stored
   URLs through the box's own proxy returns the real images, and the
   stored preset slots carry correct URLs.
2. **Serve the current station's logo at the BMX icon path.** The asset
   is fetched once per source registration. A probe build with
   `askAgainAfter: 60` and a counter in the icon path proved the firmware
   re-reads the registry on the dot every 60 s and still fetches the icon
   only for the FIRST offer, not in standby and not during playback. Only
   an unpair/re-pair triggers another fetch, which cannot be done per
   station change.
3. **Deliver art in the marge recents answer.** The per-station recents
   POST is the only message the box sends marge on a station change, so
   its answer is the only per-station channel. A probe build answered it
   with the box's own record plus five artwork fields, each pointing at a
   different URL (`art`, `imageurl`, `imageUrl`, `logo`, and a
   `ContentItem/containerArt`, the spelling the preset documents use).
   The speaker fetched none of the five, on two station changes
   (ST30, 2026-08-12). The firmware's own recents record carries no
   artwork field either.

Do not re-open any of these without new firmware evidence. Deep RE of the
native path is blocked, see the native-preset notes.

## The track title on the display costs a re-buffer

The only channel that puts a live radio title on the speaker display is a
fresh `SetAVTransportURI` with the title in the DIDL metadata. The box
treats that as a new play: it drops the stream connection, throws away its
buffer and waits for 1.5 s of audio again, so every pushed title change is
an audible gap (`play_underrun ... minBufferDepth: 1.500000` in the box
syslog right after the push). This is why the display push is opt-in per
speaker and rate-limited (`minDisplayPushInterval`), and why a title change
that would put the same text on screen is not pushed at all.

Routes that would avoid the gap, all closed:

- **ICY inband.** The box never asks for ICY metadata, on the UPnP path or
  the native LOCAL_INTERNET_RADIO path (`boxWantsICY=false`, empty
  `Icy-MetaData` request header from the first fetch). It cannot read a
  title out of the stream itself.
- **`SetNextAVTransportURI`** (cut the stream into per-song pieces and queue
  the next one with a new title). The action is listed in the ST20's
  AVTransport SCPD but answers `UPnPError 401 Invalid Action`, with or
  without `NextURIMetaData`; after the first piece the box goes to STOPPED.
  Contributor test on an ST20, FW 27.0.6, 2026-10-03 (#500).
- **gabbo display frames.** A dead end, see the gabbo display spike.

Side notes from the same test: `GetMediaInfo` reports `CurrentURI` as
`qplay://` regardless of what plays (the real URI is only in
`GetPositionInfo` as `TrackURI`), and a box whose UPnP server vanished stays
in `PLAY_STATE` on the dead URL until a preset key is pressed.

The native radio descriptor (`internal/webui/lir.go`) has no metadata
field, and the box fetches it once per activation. Whether the retired
TuneIn client polled a now-playing endpoint on the partner host is open:
the client's path list contains a `nowPlaying` route, but on 27.0.6 the box
has never been seen contacting that host (see `internal/marge/tunein.go`).

## Writing text to the display: there is no command for it

Asked once and answered, so nobody has to probe for it again: the firmware
offers no way to put arbitrary text on the display. Checked on a Portable
(taigan, FW 27.0.6) on 2026-10-04, read-only, all console commands batched
into a handful of sessions (the console restarts BoseApp after a few dozen
short sessions in a row, see the clock-display notes).

The `:17000` service console has no help listing; `help`, `?`, `h`, `ls`,
`commands` and `tap` all answer `Command not found`. An unknown command says
`Command not found`, a known group with a missing or wrong option says
`Invalid Command Option`, which is enough to map what exists:

| Command | Answer | What it means |
| --- | --- | --- |
| `lcd`, `disp`, `osd`, `ui`, `message`, `msg`, `notify`, `text`, `vfd`, `screen` | `Command not found` | not there |
| `display` | `Invalid Command Option` | a real group, but none of ~40 tried options (`text`, `string`, `show`, `msg`, `message`, `print`, `write`, `line`, `osd`, `notify`, `popup`, `banner`, `title`, `artist`, `track`, `station`, `nowplaying`, `set`, `update`, `alert`, `error`, `toast`, `caption`, `label`, `status`, `info`, `get`, `list`, `help`, `?`, `mode`, `state`, `dump`, `version`, `brightness`) is accepted; on/off style options were deliberately not tried |
| `oled <name>` | `Could not copy /opt/Bose/oled_pattern_<name>.raw` | copies a canned factory test bitmap from the read-only rootfs to the panel; no text |
| `led`, `lightswitch` | `Invalid Command Option` | the LED / touch-panel controller, no text |

On `:8090`, `/supportedURLs` lists only `/clockDisplay` and `/clockTime` as
display endpoints. `/speaker` is the gated audio notification (403 on the
Portable). `/notification` answers 404 on GET. Do not GET `/playNotification`
to see what it is: it answered `200 <status>/playNotification</status>`,
which looks like an action rather than a read (the speaker was in standby and
nothing was heard). `/test` and `/criticalError` gave no HTTP answer on GET.

The display capability itself is reported cleanly: `/capabilities` carries
`<clockDisplay>true</clockDisplay>` on a speaker with a screen (Portable) and
`false` on one without (ST10). STR uses that flag to decide which speakers get
display messages.

What STR does instead: the only text the display renders is the now-playing
title, so a short message travels as the title of a few seconds of digital
silence the agent serves itself (`internal/webui/displaymsg.go`), stopped
again after about 10 s. It is used only when a hardware key cannot play
(Spotify login missing, station not answering, no internet), only on a
speaker that is awake and not playing, once per message per few minutes, and
it never touches the volume.

## Drawing on the Portable's OLED directly

There is no display command, but on the Portable the panel itself is
reachable (spike 2026-10-06, taigan, FW 27.0.6, public write-up in
discussion #1168). STR uses this for its own logo animation after an
install, after an update, on a box boot, and while an agent update is
received (`internal/oled`). It can be switched off per speaker
(`POST /api/box/display-splash {"enabled":false}`, flag file
`/mnt/nv/streborn/display-splash`).

**Display notices.** The same panel carries STR's short notices for things the
firmware never shows because STR does them behind its back
(`internal/oled/notice.go`): a 32x32 symbol and up to three lines in the track
screen's smooth faces (the first line in the large face, the others in the
small one, the key's number in a 14 px face of its own), 150 ms fade-in, then
the panel goes back to BoseApp.

| Notice | When | Text | Shown for |
| ------ | ---- | ---- | --------- |
| Key + busy dots | a physical preset key is still down 1.8 s after the press (before the firmware's own hold reaction at 2.0 s on the Portable); replaced in place by the outcome below | `KEY N`, `Saving…` | until the outcome, at most 6 s |
| Key + check | a held key stored what plays (`cmd/agent/holdsave.go` for STR's own stream, `holdstore.go` for the speaker's own store gesture) | `SAVED N`, the item's name | 2.5 s |
| Key + check | the app or the phone page put something new on a key (per-slot PUT, queue save, native save, preset move) | `SAVED N`, `From STR app` | 2 s |
| Key + check | a held key took over what sat on another key, which got what the held key had | `SAVED N`, `Old one now on M` or `Key M now empty` | 3 s |
| Key + equals | a save was refused because the item is on another key (#836) | `ON KEY M`, `Already saved` | 3 s |
| Key n, any of the above | the same about a second-row slot, key n pressed twice: named 11, 22 … 66, the symbol shows the key to press | `KEY 11`, `SAVED 11`, `ON 22`, `22 now empty`; while it starts `11: station name` | as above |
| Key + X | a held key could not be saved (STR has no preset form for what plays) | `NOT SAVED`, `Source not supported` | 3 s |
| Dotted key | a physical press on a key with nothing in STR's store or the box's own list, and no activation after it | `KEY N`, `Empty. Set in STR app` | 2.5 s |
| Key grid + arrow | the first reconcile pass after a box boot wrote keys back the box had lost | `N KEYS`, `Restored after reboot` | 2 s, once per boot |
| Rings + border | `POST /api/box/identify` ("find this speaker" in the app and on the phone page) | `HELLO`, the speaker's name | 5 s |

**Held key.** Holding a preset key while STR plays a UPnP push (Spotify, a
library file or folder) makes the firmware draw its own "action not
available" message 2.0 s after the press (and log `MargeClient: AddPreset -
failed due to invalid SourceID`); STR's save answers 0.5 to 3 s later. So
the agent (`cmd/agent/holdsave.go`, `heldScreenAfter`) starts the held-key
screen 1.8 s after a physical press whose key is still down, and the panel
is already held when the firmware draws. The outcome notice (saved, on
another key, not saved, empty) replaces that screen in the same panel hold
(`internal/oled/keyhold.go`): no release in between and no 3 s start gap. A
release before 1.8 s is a tap and never touches the panel; a tap verdict, a
save that fails or is vetoed, or no hold verdict at all ends the screen, and
without an outcome it ends after 6 s. BoseApp keeps running while its flip
thread is held, so the firmware's message is still drawn into BoseApp's own
frame and would be flipped back at the release while its timer runs. The
session therefore keeps the panel at least 4 s from its start (the message
lasts 2 to 3 s from 2.0 s after the press) and 3 s past the key's release
(the firmware also reacts at the release), capped at 12 s. Residual risk: a
firmware message that outlasts these margins, or a key held so long that the
release comes after the session ended, can still flash after the release.
Logged at INFO: `display held-key screen started` (sincePressMs), `display
held-key screen handed over` (heldMs, sincePressMs), `display held-key
screen ended` (reason, durationMs).

One notice at a time, at most one every 3 s; while one shows only the newest
waiting one is kept (a less important one never replaces a more important
one) and an identical request is dropped. The splash, the update screen and
the games always win the panel: a game or an update ends a notice at once, the
splash at start-up interrupts one and lets it show again afterwards, and no
notice starts during a game round. The marge keeper only notices a store when
a person pressed that key in the 15 s before it, so the boot-time preset sync
the firmware runs through the same door stays silent. Switch: `POST
/api/box/display-notices {"enabled":false}`, flag file
`/mnt/nv/streborn/display-notices`, absent = on; the identify notice ignores
it because it answers a button just pressed. Every shown notice is logged at
INFO as `display notice shown` (kind, key, durationMs), every dropped one at
DEBUG as `display notice skipped` with the reason, and a notice the panel
path gave up on at WARN as `display notice ended early` with the error.

**The playback screen.** "Show the current track on the speaker display"
used to re-send the stream with the new title as metadata, which makes the
speaker re-buffer (about a second of silence at every song change). On a
panel STR draws on, the setting takes a different path
(`internal/oled/track.go`, `internal/webui/displaytrack_panel.go`): STR draws
what plays itself and the stream is never touched. What plays is one model
fed by every source that knows the song: ICY titles for radio, the Spotify
engine's track changes (and its current song when the Spotify app points the
speaker at STR), the library queue's tracks. A new stream shows its name until
its first song is known; a radio title arriving while Spotify or the library
plays is a late one from the stream before and is dropped. It is a full screen
of STR's own (station on top, artist, title below, title at double size when
it fits on two lines of ten), not a band over BoseApp's picture, because what
BoseApp shows there is the stale title from the start of the stream.

A second setting, "Show clock during playback" (`/api/box/display-clock`, flag file
`display-clock-on-playback`, on by default where STR draws on the panel, as is
the track setting; a stored "0" keeps a user's off), adds the time: with the track it
sits at the right of the top line next to the station, without the track
(track setting off) it is drawn large under the station. Both off leaves the
panel to BoseApp. 12 or 24 hours follow the speaker's own clock setting
(`timeFormat` in `:8090/clockDisplay`, read once and kept). Only offered where
STR draws on the panel.

**Bluetooth and AUX.** The two settings also reach the speaker's own inputs
(`inputScreenFor` in `internal/webui/displaytrack_panel.go`). The firmware's
Bluetooth screen is not just a connection picture: when the phone sends the
song (AVRCP), BoseApp turns through artist, title and album by itself (photos
of a SoundTouch 20, discussion #1305), and the same fields arrive in the
speaker's now-playing documents (`source="BLUETOOTH"` with `<artist>`,
`<track>`, `<album>`, on `:8090/now_playing` and in the gabbo
`nowPlayingUpdated` frames). So on Bluetooth, with the track setting on and an
artist or a title in the last such frame, STR draws its track screen with
"Bluetooth" on top and the time in the corner when the clock is on. Without a
song (nothing connected, an app that sends no titles), or with the track
setting off, the clock setting alone decides: on is the input's name large
with the time small on top, off leaves the panel to BoseApp. AUX carries no song and only has
those last two. The input screen stands still (no playing symbol, no
scrolling), is redrawn on a song change and at the full minute, and ends on
any source change. The song is taken from the bus frames STR receives anyway;
nothing polls. Not verified on a speaker yet (no Bluetooth source on the
bench when it was written).

When STR lets go of the panel on an input (the clock switched off there),
BoseApp paints again only when it next has something to draw; nothing in STR
asks a playing speaker to repaint, and the one nudge it has (a standby
request, see the dark-panel watch below) is for a speaker in standby. A user's
v1.8.0 log shows the panel still black 2 s after each of three such releases
on Bluetooth (`fill=0x00`).

A playing symbol, three small bars at the left of the top line, moves while
the speaker plays and lies flat when it does not (the gabbo play status,
`OnPlayingChanged`; unknown counts as playing). It shows that music runs, not
its level: STR never sees the audio the speaker decodes. Long text is wrapped
and cut with `...`, never scrolled. While the bars move the screen is redrawn
every 400 ms; one draw takes about 0.7 ms on a Portable, so that is roughly
0.2 % of one CPU. Paused, it stands still and is redrawn only just past every
full minute when it shows the time. Every three minutes the layout moves by
one pixel against wear. The flip thread is
held for as long as the screen shows, which is longer than anything else holds
it (two hours of radio on 2026-10-13 without a reboot). Notices, the splash,
the update screen and the games always win the panel and the screen returns by
itself afterwards; a volume change hands the panel back to BoseApp for 4 s so
its volume bar shows. It leaves the panel when the proxy stops carrying a
radio stream for 5 s, on a source change to anything but `UPNP` or
`LOCAL_INTERNET_RADIO` (and comes back at once when the speaker returns to
one), when both settings are off and at agent exit. Logged at INFO as
`display track overlay on` / `off` (with the reason), every text change at
DEBUG. The app learns which path a speaker takes from `onPanel` in `GET
/api/box/display-track`, and only warns about audio gaps where it is false.

Station metadata sets the pace: 1LIVE, for one, updates its ICY title only
once a minute (every change in a two-hour log landed at second 02 to 03 of a
minute), so a new song can run up to a minute under the old name. STR draws
within milliseconds of the title arriving and cannot do better than the
station.

**The panel.** `/dev/fb0`, kernel driver `ssdspi`, 128 x 100 pixels, 8 bits
per pixel, 16 grey levels (0x00 to 0xFF in steps of 0x11), 12,800 bytes per
frame. The driver refreshes the panel from framebuffer memory on its own
(SPI DMA about 97 times a second, whether anything changed or not), so
whatever is in that memory is on the panel; no ioctl is needed and drawing
adds no SPI traffic. `cat /dev/fb0` reads back exactly what is shown.

**Keeping BoseApp out.** BoseApp renders with DirectFB, and one of its threads,
`DirectFBFlipTas`, copies the finished frame into the framebuffer about six
times a second, even in standby. Holding exactly that thread with
`PTRACE_SEIZE` + `PTRACE_INTERRUPT` (no signal, so the other threads keep
running and playback goes on) gives the panel to the caller; detaching, or
the tracer exiting, hands it back and BoseApp repaints within one frame.
Held for up to several minutes in tests without any side effect. The rest of
BoseApp is off limits: killing BoseApp reboots the speaker
(`recovery="reboot"` in the Shepherd config), the kernel has no cgroups
freezer, and holding the wrong thread is not harmless either: holding
`DevHelperThread` (key handling, it also serves internal eventfds and a
timer) rebooted the speaker after about 25 seconds.

**BoseApp's display can stop drawing for good (#841, #1784).** On SoundTouch
20 speakers the standby clock sometimes stays dark after a power-off, until
the speaker restarts. A stuck ST20 read out after a day in that state: the
flip thread free (`TracerPid` 0), asleep in `poll_schedule_timeout`, its CPU
time unchanged over a minute, and `/dev/fb0` uniformly `0x01`. STR's release
paints `0x00`, so BoseApp flipped one blank frame of its own after the
release and then nothing more, while the HSM kept logging
`EVT_DISPLAY_STANDBY_CLOCK ... Standby(START)` on every later power-off, a
`/clockDisplay` off/on and STR's standby nudge alike. The original report
(v0.9.7) is a clock that froze, before STR drew on the panel at all; with the
track screen it shows up right after STR let go of the panel at a power-off,
mostly after long holds that end with BoseApp's flip thread logging
`Dispatched N>=200 before pend - getting swamped?`. Only a restart clears it.
STR therefore samples the framebuffer a minute after every release and every
standby (`internal/oled/darkwatch.go`): a dark (uniform, at most `0x11`) or
unchanged picture while the clock should show gets the nudge, and if that
does not help either, one restart while the speaker sleeps, at most once a
day (`cmd/agent/stuckdisplay.go`, stamp `/mnt/nv/streborn/display-restart-at`).

The clock can also stop hours into a standby and keep its last time on the
panel: an ST20 switched off on 29 December still showed 03:41 on the evening
of 1 January, flip thread in the same dead sleep, STR's last drawing 62 hours
before the freeze. So the same look repeats every half hour of a standby
(`internal/oled/longstandby.go`), carried by the syslog lines the agent reads
anyway. Until v1.27.0 it waited for BoseApp's once-a-minute Wi-Fi quality line,
and **a speaker on a network cable never logs that line**, so no look ever ran
there. A bundle shows what the looks did under `standby_clock_watch`.

The steps after the look are measured on that same cabled ST20 (v1.26.2,
2027-01-01, #841). One `GET /standby` sent by hand did not free the flip
thread: it woke for 8 context switches, used no measurable CPU time and left the
panel uniformly `0x01` in place of the frozen 03:41. The request did set off STR's
watch. STR's own nudge a minute later did not help either, and ten minutes
after that STR restarted the sleeping speaker. About 12 minutes after the
request the speaker was back, still in standby with its presets, the clock
right, the framebuffer changing every minute and the flip thread counting
again. So on a stuck flip thread a standby is no cure, frozen or dark, and the
restart is. The nudge stays as the first step for a controller that merely
missed its redraw (the ST30 after an update). In the same readout
`ViewManagerTask`, `DisplayController` and `ClockTask` kept counting, so it is
not all of BoseApp's display code that stops. Why the flip thread does is
unknown.

**Every SoundTouch display is recognised.** `internal/oled` checks the driver
name and geometry in `/sys/class/graphics/fb0/` and does nothing on any other
panel. The SoundTouch 20 and 30 carry the same panel as the Portable and
pass the check (a live SoundTouch 30 reports the track screen as supported);
the SoundTouch 10 and 300 have no such display.

**The Wave reports a panel it does not have.** Its firmware exposes the same
`ssdspi` 128 x 100 framebuffer and answers `<clockDisplay>true</clockDisplay>`
in `/capabilities`, but the front of a Wave SoundTouch is a segment LED
display: fixed segments for the time and a few fixed words, no pixels and no
now-playing text (maintainer's own unit, user photo in discussion #1305).
Whatever goes into `/dev/fb0` is never seen. So `internal/oled` refuses the
panel on a Wave by model name (from `/info`), and before the agent knows the
model, on the `lisa` chassis (`/proc/variant`, shared with the SA-4 and the
CineMate consoles). The web UI treats the Wave as a speaker without a text
display as well: no display messages, no title re-push, and the app hides
the display settings. The firmware clock on the segments is Bose's own and
is left alone.

**Cost.** Measured on the Portable in standby (AM335x single core, no
temperature sensor exposed): the stock standby screen keeps the system about
13 % busy; a 20 fps animation from a separate process added 4 to 13 % CPU
(the starfield with line drawing was the most expensive) and 2 MB of memory.
The splash runs inside the agent for about 7 seconds per event.

**Panel wear.** OLED pixels age with brightness times time. The stock standby
clock averages 0.53 of 15 grey levels and sits on the same pixels every
night. The STR splash averages under 1 of 15 while assembled and moves, and
it is shown for seconds per boot or update, which is negligible next to the
clock.

**Buttons.** The top buttons do not arrive through `/dev/shelby-keypad`
(BoseApp holds it exclusively; holding its reader `GPIOInputListen` did not
stop presses from working). They reach BoseApp's `DevHelperThread` as
eventfd wake-ups, logged as `IrDevice` key events with Producer 2 (key numbers
as in the IR notes: 8 power, 10/11 volume, 12 to 17 presets). TAP's `key`
command is a different path and never shows up there.

## A blocked `api2.iheart.com` makes the speaker ask every 5 seconds

The firmware's own iHeartRadio module (in STSCertified, not STR) looks up
the country at `api2.iheart.com` after boot. When that fails it logs
`IHeartController::HandleCountryFailureCB(). Will retry GetCountry in 5
seconds.` and does exactly that, forever, with no back-off. A DNS filter
that blocks iHeartRadio (AdGuard's "blocked services", Pi-hole lists) is
therefore asked once every 5 seconds per speaker (#1084).

With the host reachable the lookup completes and the module goes quiet:
three ST10s on an unfiltered network showed no iHeart line at all in
repeated syslog samples, against two to four per 10 s window on each of
four ST10s behind the filter. STR never answers this lookup. It only
advertises iHeart as available on US speakers, and keeps the source the
firmware registers there (`docs/streaming/us-services.md`); the numeric
id in the source-provider catalogue is the firmware's own enum.
Redirecting the host in `/etc/hosts` would turn the same loop inward and
break the lookup on networks where it works today. The answer is an
exception for the speakers in the filter.

Answering the lookup locally from the agent was considered and dropped
(2026-10-04). No public project documents the GetCountry request or its
response, and soundcork's shutdown test (Bose cloud URLs pointed at nothing,
`docs/Shutdown_Emulation.md` in deborahgu/soundcork) lists iHeart Radio as
still working: the module talks to iHeart directly. A made-up country answer
could break native iHeart playback in the countries where it still plays, and
that cannot be tested from here.

## The statistics server is gone and the firmware keeps posting to it

BoseApp's `StatsDataCaptureTO` posts usage statistics (key presses, station
and preset changes) to `https://events.api.bosecm.com/v1/scmudc/<deviceID>`.
The name no longer resolves. The syslog shows curl error 6 with a few retries
about a second apart, then the next event does the same.

On one SoundTouch 20 (`sm2`) it did not stay at that: a Pi-hole counted over
1000 lookups of this name a minute and began to refuse the speaker everything,
so stations failed to start at random (#2781). Its bundles show 117 and 187
received UDP datagrams per second since boot; the other 142 captures at hand
stay at 83 or below. What starts the storm is not known, and those bundles
hold no line about it. With the name blocked in the Pi-hole nothing changed at
first; after a restart of the speaker the storm was gone.

A local answer works on `sm2`: on a SoundTouch 10, a SoundTouch 20 and a Wave
whose network answered this name with an address that led back to the speaker,
marge received the posts, answered `200`, and they came once per event
without a loop. Hence the redirect in `cmd/agent/statshost.go`. There is no
such observation for `scm`, which is left out (`docs/ARCHITECTURE.md`).

## The speaker stores presets itself: hold-to-store and the boot sync

Holding a preset key for about two seconds runs the firmware's OWN store
gesture (`MargeStateActive: HandleUpdatePresetRequest Updating Preset N`).
It does not ask STR; it talks to the cloud, which is marge:

1. When the slot held something: `DELETE
   /streaming/account/<acct>/device/<deviceid>/preset/N` (logged as
   `DeletePresetCB Preset N deleted successfully`; any 200 satisfies it).
2. Then `PUT .../preset/N` with the playing ContentItem as the body,
   `<ContentItem source="LOCAL_INTERNET_RADIO" type="stationurl"
   location="/station?data=..." sourceAccount="" isPresetable="true">`
   plus `itemName`/`containerArt` children. The same PUT arrives once per
   native slot a few seconds after every boot (the firmware syncs its own
   list up). A UPNP item is refused by the firmware itself before any
   request (`AddPreset - failed due to invalid SourceID`).

The same refusal follows every UPnP-form `ws AddPreset` STR writes (a Spotify
key, any slot without the native radio form): one `invalid SourceID` plus one
`UpdatePresetFailureCB` per such slot, while the key itself is stored and stays
listed. It is the account copy failing, not the key. The reconcile matches a
sweep's refusals to its UPnP-form writes by count and only treats the rest as
a real refusal (`cmd/agent/presetwriteverify.go`, field bundles 2026-10-26).

The same holds for a radio store STR refuses: the speaker's list has the playing
item on the held key all the same, with the address of the key it was started
from, and keeps it (Portable: still there 40 s later; SoundTouch 10 alike,
2027-01-02). It keeps an item on one key only: when the station was started from
its own key, that key is gone from the list. STR writes both keys back 5 s after
the refusal while the station still plays (`cmd/agent/heldkeyrestore.go`),
otherwise the reconcile does it.

The answer goes through the firmware's preset parser (`GetPresetsCB`), so
it must be ONE `<preset id="N">` element in the dialect of the preset list.
Anything else fails the gesture: the generic account document produced
`EXCEPTION in GetPresetsCB xml parsing: preset expected, but XML was
'account'` and `UpdatePresetFailureCB` (Portable, 2026-09-06). marge now
hands the item to the agent's store and echoes it as that element
(`internal/marge/presetstore.go`, `cmd/agent/holdstore.go`).

Every source change also POSTs a `<recent>` record to `.../device/<id>/recent`
(`HandleAddRecentRequest`). The firmware expects the record back, not the
list: the empty `<recents/>` STR used to answer made it log `AddRecentCB
Failed with status=N` on every change. The record is echoed with an id.

### Tap or hold: the firmware says which, at INFO

For a UPnP push (everything STR plays itself: Spotify, a library song, a
library folder) the gesture above never reaches marge, so STR spots the hold
on its own (#1217, `cmd/agent/holdsave.go`). The key line cannot tell a tap
from a hold on sm2 (the analytics line is press-only), but the system
controller logs its verdict at the default level:

- `SysCtlr: HandleMessage(EVT_KEY_PRESET_PRESS)`: a tap, logged at the
  release; the activation (`nowSelectionUpdated`) follows about 0.13 s after
  the release.
- `SysCtlr: HandleMessage(EVT_KEY_PRESET_PRESS_AND_HOLD)`: a hold, logged
  once the key has been down for between 1.5 s and 1.75 s, whether or not the
  key holds a preset; nothing follows at the release.

Neither names the key. Keys sent over `:8090/key` log their own line,
`WebClientTO: ProcessKey: key = N state = S`, which a physical key never
writes, so STR can tell its own keys from a person's. Measured on an ST10
(rhino, 27.0.6) on 2026-10-10 with keys sent over `/key`; a key sent that way
produces no analytics line at all.

On sm2 the analytics line of a HOLD does not mark the key going down. In an
ST10 field log (27.0.6, 2026-12-30) the firmware's own store of a held key
reached marge 0.7 s before the press line on an otherwise idle speaker, and
0.2 to 0.4 s before it in two of three holds while a Spotify key was loading.
A store needs the key down for 1.5 s, so the line trails the key-down of a hold
by more than that, while the line of a tap is there within about half a second.
STR therefore takes the store, when there is one, as the latest moment the key
can have gone down (`keyDownBy` in `cmd/agent/tapholdsave.go`). How far the line
can trail the store is not known, so STR remembers a store it refused and gives
it to the key's next line. Opening a Spotify stream does not delay the hold: on
an ST10, 6 of 6 holds on a Spotify key, sent over the network, were recognised
about 2 to 2.6 s after the key went down, while the press age STR logged
scattered between 0.7 and 2.4 s. Not measured: a physical key, and whether its
line is written at the release. After STR's own stream (Spotify, library) the
firmware sends no store, so there nothing dates the hold.

### A key pressed twice: one selection frame per press, except in a group

STR's second preset row (slots 7 to 12, #1110) is reached by pressing a key
twice quickly (`cmd/agent/doublepress.go`). The firmware has no notion of a
double press, so the detector works from what the gabbo bus already says.
Measured with a `:8080` watcher on 2026-10-27 on a Portable (taigan), an ST30
and an ST10 (sm2), all on 27.0.6:

- On a speaker that is not grouped, every physical press of a preset key
  emits exactly one `nowSelectionUpdated <preset id="N">`, about 0.13 s after
  the release, also when the key pressed is the one already playing. A single
  press never produced a second frame.
- Double presses on the top keys arrived 151 to 322 ms apart. STR pairs two
  frames of the same key within 700 ms; the hold-to-store gesture needs the key
  down for about 1.5 s, so the two cannot be confused.
- After each frame the speaker goes `BUFFERING` and reaches `PLAY` 2 to 3 s
  later, so switching to the second row on the second frame happens before any
  audio of the first row is heard.
- On one ST30 the IR remote's second press of a double press produced no
  second frame at all. Only the top keys were relied on.
- Inside a group the frame is not one per press. On an ST10 that was a member
  of a fixed group led by an ST30, every single press emitted
  `nowSelectionUpdated preset=N` twice, about 350 ms apart, while the master
  emitted `preset=0` frames. So inside a zone (master or member) two frames
  prove nothing, and STR counts a second press only when the key trace
  (`internal/boxlog`) shows two physical presses of that key. Without trace
  evidence the double press is off while the speaker is grouped.

Selections STR causes itself (its own `sys presetkey`, an item it hands to
`/select`) are never counted as a press.

An EMPTY key emits no frame at all: the firmware refuses it (orange blink)
before anything reaches the bus (#536). So a key whose single press is empty
can never be double-pressed into its second row either, which is what an
ST300 bundle showed (#1910). The reconcile therefore keeps a placeholder in
STR's own UPnP form (`/stream/N`, name `11` to `66`, `2x` from older agents) on every key that has no
first-row preset but a second-row station or a per-key webhook of either mode
(`placeholderKeys` in `cmd/agent/reconcile.go`). The placeholder is never
played. On such a key a single press plays the second row (there is nothing
else on the key), a double press plays the same and does not restart it, and
a "replace" webhook still withholds the single press. A real first-row preset
is never overwritten.

The placeholder is in the UPnP form, and writing that into a playing station
can take the speaker off it. So the write waits while something plays, up to
five minutes, and on a source the listener chose until that ends. Until then
the key is empty for the speaker and a press leaves only the key trace (#3016,
a SoundTouch 20; no log was sent, so that the write was still waiting there is
an assumption). STR therefore reads two quick presses in the key trace as the
double press and plays the second row about 2.5 s after them when the firmware
called the second one a tap, 4 s otherwise, unless the listener asked for
something else in between (`cmd/agent/deadkey.go`). That a double press of an empty key
reaches the trace was seen on an ST30 (2026-11-22). A Wave or CineMate reports
no preset keys there, so on those the key stays silent until the placeholder is
written.

On the sm2 chassis an empty key gets no tap verdict either: an ST10 bundle
(#1931, firmware list empty, STR store holding keys 1 to 5) showed each tap on
key 1 and 3 as one analytics press line and nothing else, which is also all a
hold leaves there. So when STR's store holds a key that the speaker's own
`/presets` list lacks, a press that produced nothing is read as a press on a
dead key: STR plays the key itself and asks for the key re-sync, which then
runs even on a source the listener chose, since the press asked to leave it
(`cmd/agent/deadkey.go`).
A key empty in both keeps the hold-to-save reading.

## Per-logical-stream retention in the Ogg/HTTP path

**Read this first.** The cause named below was disproved a day later: the
Spotify engine kept the audio of the current track, the speaker did not. The
engine lets go of it since then, and the seam described here is off by default
(`docs/streaming/spotify.md`, "Long tracks"). The measurements stay, and so
does the part about files the speaker fetches itself.

**Symptom.** Spotify through STR (go-librespot raw Ogg Vorbis passthrough,
served over HTTP to the box's UPnP renderer) plays ordinary playlists for
hours with flat memory, but a single very long track (an hour of rain
sounds, a DJ set) drains `MemAvailable` steadily until STR's memory guard
reboots the box after 20 to 30 minutes.

**Measured (2026-09-07, SoundTouch 20 sm2/spotty, FW 27.0.6, 122484 kB
RAM, STR v0.9.75, `agent.log` captured over SSH plus a diagnostic
bundle):**

- Normal playlist, tracks 3 to 9 minutes: `memAvailableKB` flat for 46 min
  and 45 MB of audio, including one uninterrupted HTTP attach of 15 min /
  17 MB. So the HTTP connection is not the unit of retention.
- One 60-minute track, a single Ogg logical stream (no BOS for the whole
  hour): `memAvailableKB` falls monotonically, ~1.25 bytes per byte of
  audio, 29.9 MB to 3.8 MB in 1092 s, until the guard reboots.
- Bluetooth playback does not leak.
- A pause, a standby or a re-fetch of the stream frees nothing; a reboot
  frees everything (earlier sweeps, 2026-06).

**Conclusion.** The firmware accumulates per Ogg *logical stream* and
releases the accumulation when the demuxer sees a BOS page with a new
serial, not at an HTTP boundary. The "~0.4 MB/min irreducible floor" seen
in the 2026-06 flush-size sweep was the same retention measured across
the frees at track boundaries. Whether the box's Ogg demuxer/decoder is
libvorbisfile, GStreamer oggdemux or an in-house component is not known;
the behaviour is consistent with a chain-aware demuxer that keeps
per-stream state until the stream ends.

**What STR does about it.** The Spotify drain splits a long track into a
chain of logical streams itself: EOS on the current page, the track's own
header pages re-emitted under a fresh serial, contiguous page sequence,
granules untouched (`internal/spotify/oggchain.go`, the design note in
`docs/streaming/spotify.md`). It fires no earlier than 2 MiB into a link
and at the latest at 12 MiB, sooner when `MemAvailable` is already under
12 MiB, so ordinary songs never see a seam and a long track seams a handful
of times an hour instead of rebooting at minute 20. Kill switch:
`/mnt/nv/streborn/spotify-chain-mb` = `0`. The memory guard stays as the
backstop.

**The same drain outside Spotify.** A single hour-long MP3 played directly
from a router's media server drained an ST20 the same way (2026-12-15,
FW 27.0.6: 33.5 MB to 13.9 MB in the first 32 minutes of the file, about
0.5 to 0.6 MB per minute, down to 3.9 MB later the same afternoon), and STR
cannot seam a file the speaker fetches itself. There the guard's restart is
the only way out, so it no longer ends the music: right before the reboot it
writes the update resume's NAND marker (`resume-after-update` with `"why":"memory"`,
`internal/webui/resume_restart.go`) with the file's position and length and
the level, and the agent after the reboot wakes the speaker, hands the file
over again and seeks 5 s before the saved position (a station simply starts
again). The marker is used once, only within 10 minutes, and not after a
stop or a power-off in the minute before the reboot reaches the firmware.
Field test without waiting for the leak: `touch /mnt/nv/streborn/memguard-test`
on a speaker that plays; the next guard check (within 60 s) removes the flag
and acts as if memory were critically low.

## Memory lost around source switches (#3016)

**Symptom.** A SoundTouch 20 (FW 27.0.6, 122484 kB) in use with Spotify keys,
skips and playlist changes lost its free memory in steps until the memory
guard restarted it, 24 minutes after a boot.

**Known, from that speaker's diagnostic files:**

- The loss is probably not in STR's processes. Between 10:34 and 10:47 `MemAvailable`
  fell from 24.2 to 11.5 MB while the agent and the engine together became
  smaller. (Resident sizes shrink under memory pressure as well, so this is a
  strong hint and not a proof.)
- It is not new: the same speaker did the same on STR 1.26.4 the day before,
  24.2 to 12.8 MB between 11:13 and 11:23.
- It does not follow the audio. Three songs of about 9 MB each, played through
  without a touch, left it where it was (19.5, 19.7 and 19.1 MB over ten
  minutes), and ten skips in two minutes from the Spotify app cost about what
  the engine grew by.
- It falls in steps, at source switches. 1.26.4 shows two: the one above, and
  one at 10:44 that cost the speaker's side about 12 MB, half of it hidden by
  an engine that became smaller. Both windows hold preset keys or skips that
  took the source through `INVALID_SOURCE`, after a long hold of the display. At the
  end of such a hold the flip thread works off what BoseApp queued meanwhile
  (`Dispatched 560>=200 before pend`). A 660 s hold on 1.27.0 that ended
  without that line lost nothing.
- The first play after a wake costs 6 to 15 MB on every speaker looked at, and
  that is not a loss: it stays there.

**Not known:** which process or RAM file system takes it, and whether the
source switches or STR's own display hold are behind it. The `memory use` log line
and the `memory_use` section of the diagnostic file (`cmd/agent/memuse.go`)
name the biggest processes and RAM file systems at every new low of the free
memory and right before the guard restarts the speaker.

**What the guard does meanwhile.** It waits while the speaker is in use: music, a
key or an app command in the last two minutes holds the restart, for five
minutes at most and never at or below 4 MB.

## Play after Pause freezes a directly played file

**Symptom.** A finite file handed to the UPnP renderer directly (a music
library track, a custom URL preset that is a file) pauses fine, but Play after
the pause leaves the transport in `PLAYING` with `RelTime` and the
`now_playing` `<time>` frozen at the pause position, silent, for at least a
minute. The speaker's own PLAY_PAUSE key does the same.

**Measured (2026-10-22, SoundTouch 10 rhino, FW 27.0.6, a 240 s MP3):** on
the Play the firmware logs `CAudioInterface::Select(url) ... Retry Attempt = 0`
and the HTTP server sees a new GET with `Range: bytes=<its buffer end>-`; then
`IsCurrentUrlId(urlId:12) - urlId mismatch. m_urlId:14` and `Audio Path state
'PLAYING error #0 for stale UrlID 12`. The re-opened file is discarded as
belonging to a stale URL id. Reproduced with three HTTP servers and with raw
UPnP pushes that bypassed STR, with and without a DIDL duration and
`DLNA.ORG_OP=01`, so it is the firmware, for any file larger than its buffer
(about 1 MB encoded). Seek to the paused position followed by Play stays
frozen too.

**What works:** Stop, Play, and about two seconds later
`Seek(REL_TIME, paused position)`. STR does this for the app's resume of a
paused lone file when the plain Play froze (see below), and the lone-file end
watch repairs a frozen resume
from the speaker's key the same way, once per resume
(`internal/webui/resumefile.go`). A library folder (the queue) is not covered
yet.

**The freeze is not every resume.** A field report on an ST10 (FW 27.0.6,
2026-10, a 192 kbit/s MP3 on nginx) had the speaker's own resume continue
correctly after a reboot: the same `Range: bytes=<buffer end>-` re-open, but
audio played on. The end watch still saw now_playing on the paused second for
two polls and restarted the file over it, a jump back of about ten seconds.
The reporter also found that pause and resume worked only after a reboot,
which fits the stale-URL-id state above being something the speaker gets into
rather than something every resume hits. So the watch now waits for three
reads on the paused second (7 s), ignores a position standing still anywhere
else, and before it restarts anything reads the renderer's own clock
(`GetPositionInfo` RelTime) twice: a position past the paused one, or one that
moves, means the speaker resumed by itself, and nothing is sent.

**A second healthy resume restarted anyway (2026-10-31, ST10, FW 27.0.6).**
Two field bundles from the same reporter show the end watch restarting a
directly played file over a resume the listener heard play on by itself (the
start of the file for about two seconds, then a seek back), on every pause,
although the RelTime veto above was in place. Why the veto let it through is
**not measured**. The working guess is that RelTime stood on the paused second
during the self-resume, like `now_playing`; an unreadable RelTime (the veto
then keeps the repair) is the other candidate. The bundles cannot tell: their
150-line syslog tails start two and three minutes after the last restart, and
where they show a running play, RelTime moves in lockstep with the syslog
clock below (`RelTime 0:09:44 -> 0:09:45 -> 0:09:46` beside
`Audio path offset 585 -> 586`, RelTime equal to the newest offset line, the same number as
`UpnpState ... PLAYING end 0 time 585`). If RelTime does freeze through the
self-resume, the offset may well freeze with it.

The syslog clock: once a second while a UPnP play runs, the UPnP account logs

    STSCertified: [(..):UpnpAccount:INFO]HandleAudioStatus: Audio path offset 586

and it follows a seek (seek to 106 s, offset 304 three minutes later; seek to
467 s, offset 585 two minutes later). The real freeze has its own lines
(`urlId mismatch`, `PLAYING error #0 for stale UrlID`). STR reads both from the
ring (`internal/boxlog`: `AudioPathOffset`, `StaleURLIDSince`, class
`play_stale_url` in `box_syslog_events`; lines `logread -f` replays from the
ring at a restart are skipped by their own stamp) and uses the offset as a
second clock beside RelTime: either one moving, with no stale-URL line since
the resume, means the speaker plays on, and nothing is restarted. That helps
in the unreadable-RelTime case and costs nothing otherwise. The app's resume
sends the plain Play first and falls back to Stop, Play, Seek only on a
stale-URL line or when, within four seconds of the speaker's answer, neither
an offset line past the paused offset nor a moving RelTime shows up. A fresh
offset is also the paused position a restart seeks to. Without the syslog
(another chassis, the reader not running) both fall back to RelTime alone.

Every verdict logs both clocks raw (`relTime1`/`relTime2` and
`offset1`/`offset2` with the line's age on the end watch's repair,
`relTimeBefore`/`relTimeAfter` and `offsetBase`/`offsetFirst`/`offsetLast` on
the app's resume), so the next bundle that covers a resume settles which
clock froze. Not yet measured either: whether the offset keeps counting during
the real freeze; until it is, a stale-URL line overrides a moving offset.

**Settled for one case (2026-11-03, ST10, FW 27.0.6, #830):** a bundle that
covers the whole window. A NAS MP3 paused and resumed with the speaker's own
PLAY_PAUSE key: the listener heard it play on from the pause at once, and
about thirteen seconds later STR restarted it at the paused position, so the
same stretch came twice. Both clocks froze: `relTime1=relTime2=14m27s`, the
newest offset line 14 s old, and the stale-URL lines were there. What the
syslog had instead of the offset line, once a second from the re-open until
the restart, was

    STSCertified: [(..):UpnpState:INFO]CommonHandleAudioStatus: Audio Path state 'PLAYING error #0 for stale UrlID 1

with no `ReadyToWrite Interrupted` line (the buffer writer's stall, which comes
twice a second while paused). That is the audio path still reporting its play
under the URL id the UPnP account has just retired, so the account counts
none of it. The restart is still needed (the account stays on the paused
second, the app shows the file paused), but the end watch now restarts such a
resume at the paused position plus the length of that run (`StalePlayRun` in
`internal/boxlog`, `stalePlayedOn` in `internal/webui/resumefile.go`): at
least three lines over two seconds, still going, no buffer stall in it. Any
other run keeps the paused position, and the log names which. Whether the
silent freeze of 2026-10-22 logged such a run is not measured; if it did, the
cost is skipping its silent seconds instead of hearing seconds twice.

The end watch also no longer counts a pause on its wall clock. Before, every
pause on these speakers ended in a restart that re-anchored it; a resume that
needs none would otherwise have cut the file short by the pause's length once
`now_playing` stopped climbing.

## A file served without a length fills APServer (#2563)

**Symptom.** A long library file (a one-hour MP3 from a router's media
server) played on its own; `MemAvailable` fell steadily until STR's memory
guard restarted the speaker after about 40 minutes.

**Measured (2026-12-14, SoundTouch Portable taigan, FW 27.0.6, the same
60-minute 192 kbps MP3, 20 minutes per serving style):** the speaker fetches
a file it is handed with one plain GET (no Range, no HEAD, User-Agent
`Bose/7.22.0`). Answered with `Transfer-Encoding: chunked` and no
Content-Length, APServer read ahead without bound (36.8 MB fetched against
29.3 MB played) and kept it: RSS 15.2 to 23.2 MB, not freed after Stop,
about 270 KB per MB of audio. The same file WITH a Content-Length (with
byte ranges, or with `Accept-Ranges: none` and DLNA OP=00) stayed flat.

**What STR does.** Before a library file goes to the speaker directly, the
agent asks the server once per URL how it serves it (`speakerFileURL` in
`internal/webui/filerelay.go`, log line "library file: how its media server
serves it" with Content-Length, Transfer-Encoding, Accept-Ranges,
Content-Range and the DLNA headers). A file without a length is played
through the agent's `/libfile/` relay, which answers WITH a Content-Length
(the server's Content-Range total, else the DIDL `res@size`) and follows the
speaker's byte ranges. A server that names no size anywhere stays direct,
with the memory guard's resume as the backstop.

A jump through the relay makes the speaker ask for `Range: bytes=<n>-`. A
server with ranges answers it at once (measured: 1:00 to 40:00 played on
within 5 s). A server without them makes the relay read up to byte n, which
ran at ~600 KB/s to the Portable, and the speaker abandons a ranged request
after 10 s, headers sent or not. So the relay marks such a server as one
that cannot jump (the state a failed jump leaves, `seekfail.go`).

## A 22050 Hz mono WAV hangs APServer

**Symptom.** A WAV announcement from a home speech engine, and the speaker
stops answering: STR's agent, DNS, `:8090` and Spotify starve. Only a restart
helps.

**Measured (2027-01-01, SoundTouch Portable taigan, FW 27.0.6, uncompressed
16 bit WAV over UPnP):** APServer loops at 95 % CPU and logs
`APServer Decoder: Could not obtain first-frame 1` and `ERROR_NO_DECODED_DATA`.

| Rate and channels | Length | Result |
|---|---|---|
| 22050 Hz mono | 2 s, 10 s | hangs |
| 22050 Hz stereo | 2 s | plays |
| 44100 Hz mono | 2 s | plays |
| 44100 Hz stereo | 0.4 s, 1 s, 2 s | plays |

Not measured: 16000, 24000 and 48000 Hz, 8 and 24 bit, float. 16000, 22050 and
24000 Hz mono are what speech engines such as Piper write.

**What STR does.** An announcement reaches the speaker only as 16 bit PCM at
44100 Hz, mono or stereo, behind a plain 44 byte header. Any other uncompressed
WAV is converted to that, and a compressed or damaged one is refused
(`internal/webui/announce_wav.go`, log line "announce: WAV ready for the
speaker"). This covers announcements only: a WAV played from a media server, a
music stick or by address still goes to the speaker as it is.

## NetManager owns wpa_supplicant, and the conf file holds no credential

Measured on a SoundTouch 10 (rhino/sm2, FW 27.0.6) on 2026-09-30.

The stock `/etc/wpa_supplicant.conf` is a vendor template carrying thirteen
global directives and **not one `network={}` block**:

```
ap_scan  config_methods  ctrl_interface  device_name  disassoc_low_ack
driver_param  eapol_version  fast_reauth  manufacturer  model_name
model_number  serial_number  update_config
```

Yet the speaker is associated, and `wpa_cli list_networks` reports a network as
`[CURRENT]`. Both are true at once because **NetManager is wpa_supplicant's
parent process**: it spawns it with `-c /etc/wpa_supplicant.conf`, then injects
its own stored profile into the running daemon over the control socket. The
credential lives in NetManager's store
(`/mnt/nv/BoseApp-Persistence/*/NetworkProfiles.xml`, passphrase AES-encrypted),
never in the conf file.

```
1868  NetManager --autoswitching=true
2381  wpa_supplicant -i wlan0 -s -c /etc/wpa_supplicant.conf -D nl80211
      PPid: 1868
/var/run/wpa_supplicant/   wlan0, p2p-dev-wlan0
```

### What follows for anything that writes that file

- **It is a template, not a store.** Rewriting it from scratch drops whatever
  the speaker had. Six of those globals are the box's WPS/P2P identity
  (`device_name`, `manufacturer`, `model_name`, `model_number`,
  `serial_number`, `config_methods`) and five are radio behaviour (`ap_scan`,
  `driver_param`, `disassoc_low_ack`, `eapol_version`, `fast_reauth`).
  `buildWPAConfigFrom` in `internal/webui/wlan.go` preserves them and replaces
  only the network blocks.
- **The write does not win on its own.** NetManager's injected profiles carry
  the firmware's ranking, and an added block at the implicit priority 0 loses
  the selection (#697). Hence the explicit `priority=10`, plus
  `assert_profile_priority` in `run.sh` and `raiseFirmwareProfilePriority` in
  the agent, which reorder the XML store itself.
- **`ctrl_interface` accepts both spellings.** Bose writes the bare path
  `/var/run/wpa_supplicant`; the `DIR=... GROUP=root` form is the explicit
  equivalent. `GROUP=` cannot lock the firmware out of the socket, because
  NetManager runs as root.
- **`/etc` is read-only on rhino/scm**, so a write lands as a bind mount over
  the path and does not survive a reboot. `writeWPAConfAt` tries the direct
  write first and falls back to the mount.
- **Restarting wpa_supplicant replaces NetManager's child** with one parented
  elsewhere. That is deliberate in the M3 escalation stage, which exists
  because a bare `reconfigure` does not dislodge a config NetManager reverted
  (#288). It should not happen anywhere else by accident.

### Why a connection was lost is in the syslog ring

NetManager starts the supplicant with `-s`, so its messages land in the ring
`logread -f` already delivers. Seen in SoundTouch 20, Wave and CineMate 120
bundles of 2026-12-29/30 (agent v1.26.2):

| Line | Meaning |
| --- | --- |
| `CTRL-EVENT-DISCONNECTED ... reason=3` | the access point ended the connection; the speaker was on another channel three seconds later |
| `... reason=4 locally_generated=1` | the speaker no longer heard the access point |
| `... reason=3 locally_generated=1` | the speaker ended it itself, here NetManager moving to the network cable |

The reader turns them into `wifi: connection lost`, `wifi: not connected again
yet` (or `wifi: no connection since STR started`) and `wifi: connected again` in the agent log and the `wifi_drops` debug
section (`internal/boxlog/wifidrop.go`, #2879). Scans do not reach the ring, so
`attempts=0` means that no access point was tried, not that nobody looked. The
coprocessor chassis (Wi-Fi shown as `eth0`) has no supplicant, and no bundle has
shown a line there that names a cause.

### Probing this yourself

`wpa_cli` lives in `/usr/local/sbin`, which a non-interactive SSH session's
PATH does not include: `ssh root@box "wpa_cli status"` answers `command not
found` on a box where the tool is present and working. Use absolute paths. The
agent's own PATH differs again, so a probe shell can never tell you what
`exec.LookPath` finds.

## See also

- [`ARCHITECTURE.md`](./ARCHITECTURE.md) for the component map, ports,
  and data flows.
- [`THREAT-MODEL.md`](./THREAT-MODEL.md) for the security caveats of the
  firmware STR runs on top of.
- [`MODEL-VARIANTS.md`](./MODEL-VARIANTS.md) for the per-variant
  fingerprint table.
- [`FIRMWARE-UPDATE.md`](./FIRMWARE-UPDATE.md) for bringing a speaker
  to firmware 27.0.6, including the step-by-step route for very old
  firmware.
