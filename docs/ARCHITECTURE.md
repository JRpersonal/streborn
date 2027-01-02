# STR Architecture

Pre-flight reading for anyone who wants to contribute, audit, or
understand how the parts of STR fit together. This document does not
repeat the project pitch (see [`README.md`](../README.md)) or the
threat model (see [`THREAT-MODEL.md`](./THREAT-MODEL.md)). It focuses
on **components, tech stack, and data flow**.

## Data flow at a glance

An arrow starts at the side that opens the connection. Solid arrows stay in
your home. Dotted arrows go to the internet.

```mermaid
flowchart TB
  subgraph Home["Your home network"]
    direction TB
    App["ST Reborn app<br/>on a computer"]
    Phone["Phone<br/>opens the page the speaker serves"]
    Hub["Smart home hub<br/>optional"]
    NAS["Music server<br/>optional"]
    subgraph Speaker["Inside the SoundTouch speaker"]
      direction TB
      Agent["STR agent<br/>phone page, presets, groups,<br/>passes the radio stream on"]
      BoseFW["Bose firmware<br/>plays the sound, reads the keys"]
      Engine["go-librespot<br/>Spotify Connect"]
    end
    Other["Your other speakers<br/>with STR"]
  end

  subgraph Net["Internet"]
    direction TB
    Station["The radio station"]
    Directory["radio-browser.info<br/>station search"]
    Spotify["Spotify"]
    Updates["github.com and st-reborn.de<br/>updates of STR"]
    Cloud["Bose cloud<br/>switched off on 6 May 2026"]
  end

  App -->|"control, install, update"| Agent
  Phone -->|"control"| Agent
  Hub <-->|"commands in, key presses out"| Agent
  Agent <-->|"groups"| Other
  Agent -->|"your music"| NAS
  Agent -->|"play, volume"| BoseFW
  BoseFW -->|"questions for the cloud,<br/>fetches the sound"| Agent
  Engine -->|"Spotify sound"| Agent

  App -.-> Directory
  Phone -.-> Directory
  App -.-> Updates
  Agent -.-> Updates
  Agent -.->|"the stream"| Station
  Engine -.-> Spotify
  BoseFW -.-x|"no longer used"| Cloud

  style Home fill:transparent,stroke:#1f6feb,stroke-width:3px
  style Speaker fill:transparent,stroke:#1f6feb
  style Net fill:transparent,stroke:#d97706,stroke-width:3px,stroke-dasharray:8 5
  style Cloud fill:#eeeeee,stroke:#888888,stroke-dasharray:4 4,color:#555
```

**Inside the speaker.** The Bose firmware stays as it is and still does the
playing. Where it used to ask the Bose cloud, it now asks the STR agent, a
program on the same speaker. That is done with entries in the speaker's own
`/etc/hosts`: the cloud names point to `127.0.0.1`, the speaker itself.

**Inside the home network.** The app, the phone and a smart home hub talk to the
agent directly. No server outside takes part, and there is no login. Anyone in
the home network can use the speaker (see [`THREAT-MODEL.md`](./THREAT-MODEL.md)).

**To the internet.** The music itself, the station search, logos, the clock and
updates. The table below lists every connection.

**Example: you press key 2 and it holds a radio station.** The firmware sees
the key and asks the agent for the station. The agent connects to the station
on the internet and passes the stream on to the firmware, which plays it. No
computer and no phone is needed for that.

### Who reaches the internet, and who does not

| Reaches the internet | For what | When |
|---|---|---|
| **Desktop app** | radio-browser.info | only while you search for a station |
| **Desktop app** | st-reborn.de | update check at startup, the Wishes list |
| **Desktop app** | github.com | downloading a new version |
| **Desktop app** | station websites, icons.duckduckgo.com | station logos |
| **Desktop app** | translate.googleapis.com | only when you have an announcement text translated |
| **Desktop app** | downloads.bose.com, archive.org | only when you start a speaker firmware update: the app fetches the image and hands it to the speaker (see [`FIRMWARE-UPDATE.md`](./FIRMWARE-UPDATE.md)) |
| **Phone remote** | radio-browser.info | only while you search for a station, **from the phone itself**, not through the speaker |
| **Speaker (agent)** | the radio station's server | while a station plays |
| **Speaker (agent)** | station websites, icons.duckduckgo.com | logos for the display and the phone page |
| **Speaker (agent)** | translate.google.com | only for an announcement given as text: Google turns it into speech. A clip of your own, given as an address, does not go there |
| **Speaker (agent)** | www.google.com, www.cloudflare.com, www.bose.com, 1.1.1.1, 8.8.8.8 | asked for the time when the clock is wrong after a power cut, until one of them answers: the speaker has no clock battery, and a wrong clock breaks HTTPS and Spotify |
| **Speaker (agent)** | st-reborn.de | while somebody has the phone page open: whether the mobile app is open to testers, asked again after 6 hours at the earliest |
| **Speaker (agent)** | github.com | while somebody has the phone page open: to look for a newer STR, at most once a day per phone by itself and whenever More is opened or a check or update is tapped there; and for a speaker self-update you start from it (see [`SELF-UPDATE.md`](./SELF-UPDATE.md)) |
| **Speaker (agent)** | api.deezer.com, opml.radiotime.com | resolving a Deezer link or a TuneIn station you play |
| **Speaker (agent)** | the address you enter | webhooks on a key, and a stream or announcement address of your own |
| **Speaker (go-librespot)** | Spotify | once an account has been used on the speaker |
| **Speaker (Bose firmware)** | Spotify, Pandora, iHeartRadio, Deezer, TuneIn | the firmware's own players, when you use them |
| **Speaker (Bose firmware)** | a time server, worldwide.bose.com and, on `scm` speakers, events.api.bosecm.com | what the firmware asks by itself. STR leaves these names alone, see [Telemetry](#telemetry-analytics-and-privacy) |

The names of the Bose cloud the speaker depended on (`streaming.bose.com`,
`content.api.bose.io` and Bose's TuneIn address) resolve to `127.0.0.1` on the
speaker and are answered there. The names of the firmware's old Alexa client
point there too, so they do not leave the house. With the internet unplugged,
the speaker still works with music from your own network.

**No STR component uses a server that holds an account for you**, and there is
no STR account and no telemetry. STR itself contacts a Bose host in two cases:
the desktop app downloads a firmware image from Bose when you start a firmware
update, and the clock check can ask `www.bose.com` for the time. Releases come
from GitHub, and the station directory is a public community service.

### Which port, and why two of them

The agent always listens on `:8888`. Most sm2 speakers (SoundTouch 10 and 300,
and the sm2 versions of the 20 and 30) let that port through. On other chassis
(Portable, the scm versions of the SoundTouch 20, 30 and Wave, the SA-4) the
agent is reached on **`:17008`**, where an iptables
PREROUTING REDIRECT forwards `:17008` to `:8888` because the chipset firewall
drops the direct port. Some sm2 speakers need `:17008` as well, so the model
name alone does not settle it. Both apps try one and fall back to the other, so this
is invisible in normal use. It matters when reading a log: an address with
`:17008` in it is the same agent, reached the long way round. See
[`MODEL-VARIANTS.md`](./MODEL-VARIANTS.md).

## Three engineering views

The sketch at the top answers "what leaves my network". The three views
below are engineering drawings, and each one answers a different question:

| View | Question it answers | Source of truth below |
|---|---|---|
| [1. Network](#view-1-the-network) | Who opens a connection to whom, on which port, and does it leave the house? | [Network ports](#network-ports), [Communication flows](#communication-flows) |
| [2. Operating system](#view-2-the-operating-system-on-the-speaker) | Which files are read, written and created on the speaker, on which filesystem, and what survives a reboot or a factory reset? | [Storage layout on the speaker](#storage-layout-on-the-speaker) |
| [3. Components](#view-3-components-and-libraries) | Which Go packages exist, which of them talk to each other, and where the deliberate seams are | [Components](#components), [Tech stack](#tech-stack) |

If a diagram and the section it points at disagree, the section wins: the
diagrams are drawn from the code, but they are drawings.

---

### View 1: the network

Every arrow is an **initiator reaching a listener**. Solid arrows stay
inside the house, dotted arrows leave it. Loopback traffic never touches
the network at all: the agent and the Bose firmware are two processes on
the same speaker, and almost all of the interesting traffic between them
is `127.0.0.1`.

```mermaid
flowchart TB
  subgraph WAN["Public internet"]
    direction LR
    RB["radio-browser.info"]
    CDN["Radio CDNs<br/>audio and station logos"]
    SPOT["Spotify access points"]
    GH["github.com and st-reborn.de<br/>update check and download"]
    SVC["Pandora, iHeartRadio, Deezer<br/>and Spotify, the firmware's own players"]
    TIME["Clock check<br/>HEAD, Date header only"]
    TTS["Google Translate<br/>announcements only"]
  end

  subgraph HOME["Home network"]
    direction TB
    APP["ST Reborn app on the PC<br/>takes no TCP connection, except<br/>during a factory reset unlock"]
    PHONE["Phone remote<br/>a page the speaker serves"]
    HUB["Smart home hub"]
    NAS["DLNA media server"]
    PEER["Another speaker<br/>running the STR agent"]

    subgraph BOX["One SoundTouch speaker"]
      direction TB
      subgraph AGENT["STR agent, one Go process"]
        W["8888: webui, phone page,<br/>stream proxy, Spotify stream"]
        M["443 and 9080: marge, 8081: BMX<br/>the local cloud stand-in"]
      end
      GLR["go-librespot<br/>local API on 3678, Spotify Connect<br/>on a port picked at each start"]
      subgraph FW["Bose firmware, stock"]
        F90["8090 BoseApp REST"]
        F91["8091 UPnP AVTransport"]
        F80["8080 gabbo WebSocket"]
        F17["17000 TAP shell"]
      end
    end
  end

  APP -->|"HTTP /api on 17008 or 8888"| W
  PHONE -->|"HTTP /api on 17008 or 8888, no WebSocket"| W
  HUB -->|"HTTP /api on 17008 or 8888"| W
  W -->|"webhook, UDP or Wake-on-LAN, on a key press"| HUB
  PHONE -->|"Spotify Connect, log in and control"| GLR
  APP -->|"HTTP 8090, install and settings"| F90
  APP -->|"TCP 17000, stick-free SSH unlock"| F17
  APP -->|"SSH 22, install, uninstall, log export"| BOX
  PEER -->|"HTTP 17008 or 8888, pulls the master audio"| W
  W -->|"HTTP 17008 or 8888, groups, volume"| PEER
  W -->|"SOAP 8091, a follower in a mirror group"| PEER
  APP <-.->|"mDNS 5353"| W
  W -->|"SSDP 1900 and SOAP, library browse"| NAS

  W -->|"SOAP 8091, SetURI, Play, Stop"| F91
  W -->|"HTTP 8090, presets, volume, zones"| F90
  W <-->|"WebSocket 8080, events in, balance out"| F80
  W -->|"TCP 17000, wake, log facilities"| F17
  F90 -->|"HTTPS 443 to streaming.bose.com,<br/>pinned to 127.0.0.1 by /etc/hosts"| M
  F91 -->|"HTTP 8888, pulls the audio"| W
  W <-->|"HTTP 3678, play, volume, events"| GLR

  W -.->|"the audio bytes, station logos"| CDN
  W -.->|"clock, after a power cut"| TIME
  W -.->|"announcement text to speech"| TTS
  GLR -.->|"Spotify audio"| SPOT
  FW -.->|"only while one of them plays"| SVC
  W -.->|"update, looked for from the phone page"| GH
  APP -.->|"station search"| RB
  PHONE -.->|"station search, from the phone itself"| RB
  APP -.->|"update check and download"| GH

  style HOME fill:transparent,stroke:#1f6feb,stroke-width:3px
  style BOX fill:transparent,stroke:#1f6feb
  style AGENT fill:transparent,stroke:#2f855a
  style FW fill:transparent,stroke:#666
  style WAN fill:transparent,stroke:#d97706,stroke-width:3px,stroke-dasharray:8 5
```

Five things this drawing is meant to make obvious, because each of them
has cost real debugging time:

1. **The cloud questions of the Bose firmware end on the same speaker**, in
   the agent. That is the whole project in one arrow. Its own music players
   (Pandora, iHeartRadio, Deezer, its Spotify entry) still talk to their
   services.
2. **The agent's port is also an audio path between speakers.** While a mirror
   group plays, the follower is given `<main speaker>:<port>/stream/<slot>` as
   its stream address, and a group or stereo pair formed from a silent main
   speaker takes over what a member plays the same way. The port is the other
   speaker's: `:17008` where the REDIRECT exists, `:8888` elsewhere, because a
   SoundTouch 10 drops `:17008` (`internal/webui/agentport.go`).
3. **mDNS always advertises port 8888**, even on chassis where 8888 is
   not reachable from the LAN. That is why both the app and the agent
   probe and fall back rather than trusting the SRV record.
4. **The gabbo bus is for listening.** STR subscribes to nothing. Besides
   protocol pings it sends one thing there, the balance of a stereo pair,
   which the firmware takes nowhere else (`internal/boxws/send.go`). It
   connects to `ws://127.0.0.1:8080/` and names `gabbo` as the WebSocket
   **subprotocol**, not as a path.
5. **The PC accepts TCP connections in one case only**: during the install unlock of a
   speaker that holds no Bose account (factory reset) the app binds
   `:19080` and the *speaker* calls back into it every 60
   seconds. Besides that it only hears multicast: mDNS, and SSDP on UDP 1900
   for music servers and speakers that announce themselves.

---

### View 2: the operating system on the speaker

Four storage areas, and which one a file lands in is a decision every
time. The rule behind all of them: **NAND is small, shared with the
firmware, and wears out.** Around 31 MB is all there is, and the Bose
logs live in the same space.

```mermaid
flowchart TB
  subgraph RO["rootfs, UBIFS, read-only, never remounted"]
    R1["/etc/hosts and /etc/resolv.conf<br/>untouched on disk,<br/>shadowed by a bind mount"]
    R2["/opt/Bose, the firmware itself"]
  end

  subgraph NV["/mnt/nv, NAND, UBIFS read-write<br/>survives a reboot AND a Bose factory reset<br/>about 31 MB, shared with the firmware"]
    direction TB
    BOOT["rc.local, the single entry point<br/>streborn/run-override.sh, the boot script<br/>written by the installer, by the stick,<br/>and by the agent itself when stale"]
    BIN["streborn/bin/streborn-armv7l, the agent<br/>streborn/bin/go-librespot, the engine<br/>replaced by an OTA, verified on flash"]
    STORE["presets.json, zones.json, webhooks.json<br/>group-keys.json, recent.json, last-play.json<br/>every write goes through atomicfile:<br/>fsync, rename, fsync the directory"]
    SEC["ca/, the per-box CA for marge TLS<br/>wlan-creds and wlan-target,<br/>the Wi-Fi passphrase in the clear, mode 0600"]
    LOGS["agent.log, boot.log, setup.log, run.out<br/>bounded: trimmed to a 64 KB tail at each boot"]
    BOSE["BoseApp-Persistence and BoseLog<br/>owned by the firmware,<br/>STR only heals and trims them"]
  end

  subgraph TMP["tmpfs, /tmp and /dev/shm, RAM<br/>survives nothing, costs no flash"]
    T1["/tmp/streborn-agent.log, the live log"]
    T2["/tmp/hosts.live, bind-mounted over /etc/hosts<br/>/tmp/streborn-resolv.conf, over /etc/resolv.conf"]
    T3["heartbeat, per-boot guards, trust overlays,<br/>OTA staging when NAND is too full"]
  end

  subgraph USB["USB stick, FAT32, optional after the install"]
    U1["run.sh, rc.local, install.sh, the binaries"]
    U2["wlan.conf, name.conf, region.conf<br/>read once, then persisted to NAND"]
  end

  USB -->|"at boot: copy, only if the bytes differ"| NV
  BOOT -->|"rc.local execs run-override.sh"| BIN
  BIN -->|"writes"| STORE
  BIN -->|"writes"| LOGS
  BIN -->|"bind mounts"| T2
  T2 -.->|"shadows, never edits"| RO
  BIN -->|"heals and trims, never deletes"| BOSE

  style NV fill:transparent,stroke:#2f855a,stroke-width:3px
  style TMP fill:transparent,stroke:#d97706
  style RO fill:transparent,stroke:#666
  style USB fill:transparent,stroke:#1f6feb
```

**Power on to "the agent is listening"**, in the order it actually
happens:

```mermaid
flowchart LR
  A["Bose init execs<br/>/mnt/nv/rc.local"] --> B["wait up to 30 s<br/>for a stick"]
  B --> C["copy rc.local and run-override.sh<br/>from the stick, unconditionally:<br/>the box clock reads 2015, so FAT32<br/>timestamps cannot be trusted"]
  C --> D["run-override.sh from NAND;<br/>NAND beats the SD card"]
  D --> E["rotate the logs, sync the binaries,<br/>verify them on flash after<br/>sync and drop_caches"]
  E --> F["Wi-Fi, region, name,<br/>bind /etc/hosts, iptables"]
  F --> G["start the agent"]
  G --> H["repair the boot files if stale,<br/>at most one guarded self-reboot"]
  H --> I["load the stores,<br/>bind 9080, 8081, then 8888"]
  I --> J["listening"]
  style J fill:#dff0d8,stroke:#2f855a,color:#000
```

**Why so few writes.** The steady state costs almost no flash, and that
is deliberate:

- The live log is on tmpfs. NAND only holds a bounded 256 KB mirror.
- The recently-played list is debounced by 90 seconds, so a station that
  changes its ICY title every few minutes is one write, not twenty.
- The peer roster is written only when its fingerprint changes, and at
  most every six hours.
- Boot files, the engine, the priority attributes in the firmware's own
  Wi-Fi profile: each compares first and skips the write when the bytes
  already match. A healthy boot writes nothing.
- The crash log is written only **when the agent exits**, so a box that
  runs for months never touches it.
- The 30-second heartbeat lives in RAM. On NAND it would be 2880 writes
  a day for nothing.

Two files carry a warning label: `wlan-creds` and `wlan-target` hold the
Wi-Fi passphrase in cleartext on NAND, mode 0600. They are what lets a
speaker rejoin a network without the app present, and they are covered in
[`THREAT-MODEL.md`](./THREAT-MODEL.md).

**An uninstall is the same map read backwards**: the agent process, all
of `/mnt/nv/streborn`, `/mnt/nv/rc.local`, and the `/etc/hosts` bind
mount. What it deliberately leaves behind is the box's own network and
account state, because wiping the Wi-Fi profile drops the speaker into
its setup access point and it disappears from the LAN. A full wipe is
what the separate factory-reset path is for.

---

### View 3: components and libraries

The Go packages of both modules, drawn in layers: nothing in a lower layer
imports anything above it.

```mermaid
flowchart TB
  subgraph M2["Module streborn-app, the desktop application"]
    UI["frontend: Vite 8, vanilla JS, no framework,<br/>Vitest, ESLint, Stylelint, 21 locales"]
    WAILS["Wails v2, generated Go bindings"]
    APPGO["package main: install, OTA, discovery,<br/>diagnostic bundle, SSH, TAP unlock"]
    EMB["agentbin: go:embed of<br/>the ARM agent and the ARM engine"]
  end

  subgraph SHARED["Top level, outside internal/, so the app can import them"]
    DISC["discovery: mDNS"]
    DLNA["dlna: SSDP and ContentDirectory"]
    RADIO["radiobrowser"]
    STICK["sticksetup and cmd/winformat"]
    WIFI["wifiprofiles"]
  end

  subgraph M1["Module streborn, the speaker agent"]
    ROOT["cmd/agent, the composition root:<br/>wiring, the gabbo handler,<br/>reconcile, the peer roster"]
    WEBUI["internal/webui: the HTTP surface on 8888,<br/>and most of the behaviour: zones, resume,<br/>queue, playback policy, WLAN, OTA receive"]
    AUDIO["internal/spotify and internal/streamproxy<br/>the two audio planes"]
    CLOUD["internal/marge, tlsgen, hosts,<br/>mdnshost, bmx<br/>the local cloud stand-in"]
    WIRE["internal/boxapi, boxws, upnp, boxcli, boxlog<br/>the only code that touches firmware ports"]
    STORES["internal/presets, zones, groupkeys, keyactions,<br/>recent, webhooks, mediaservers, boxsnapshot"]
    ATOMIC["internal/atomicfile<br/>every NAND write goes through here"]
  end

  EXT["External at runtime:<br/>gorilla/websocket, grandcat/zeroconf,<br/>miekg/dns, x/net/ipv4, x/sys.<br/>Everything else is the standard library."]
  GLRP["go-librespot, a separate process:<br/>the fork with the Ogg passthrough patch,<br/>GPL kept at arm's length from the Apache-2.0 agent"]

  UI --> WAILS
  WAILS --> APPGO
  APPGO --> SHARED
  APPGO -->|"HTTP /api over the LAN"| WEBUI
  EMB -->|"pushed over HTTP"| WEBUI
  ROOT --> WEBUI
  ROOT --> AUDIO
  ROOT --> CLOUD
  ROOT --> WIRE
  ROOT --> STORES
  ROOT --> DISC
  WEBUI --> STORES
  WEBUI --> WIRE
  WEBUI --> DLNA
  WEBUI -->|"stereo pairs, music logins"| CLOUD
  AUDIO --> WIRE
  AUDIO -->|"supervises, local API"| GLRP
  CLOUD --> WIRE
  STORES --> ATOMIC
  WIRE --> EXT

  style M1 fill:transparent,stroke:#2f855a
  style M2 fill:transparent,stroke:#1f6feb
  style SHARED fill:transparent,stroke:#1f6feb
```

**The seams are the interesting part.** Several edges you would expect to
find do not exist, on purpose. They are wired up at the composition root
instead, which is what lets the packages be tested without a speaker:

- `internal/webui` does **not** import `internal/spotify`. Function values are
  passed in instead, so the HTTP surface can be tested with no Spotify engine
  anywhere near it.
- `internal/webui` uses `internal/marge` only for the types of the stereo pair
  record and of the kept music service logins. The stores themselves are handed
  in (`internal/webui/options.go`).
- `internal/boxws` knows nothing about presets, zones or webhooks. It
  emits typed events through a `Handler` interface, and the
  implementation that decides what to do with them lives in `cmd/agent`.
- `internal/boxlog` reads the speaker's syslog ring without importing
  anything box-specific: it is handed `boxcli.Send` as a closure. Its
  own import list is standard library only.
- `/api/debug/state` carries the state of TLS, DNS, marge, the box
  syslog and Spotify without `webui` importing any of them, through a
  package-level registry the agent fills at start
  (`webui.RegisterDebugSection`).

**Two browser stacks, not one.** The desktop frontend is Vite plus
vanilla ES modules with a test runner and a lint chain. The phone remote
is a single hand-written HTML file the agent serves, with no framework,
no build step and no external script tag at all. They call the same
`/api/*` routes and share nothing else.

**One process boundary that is not an accident.** go-librespot runs as a
separate process, controlled over a localhost API. It is GPL-3.0 and the
agent is Apache-2.0, so two binaries keep that clean, and an engine crash does
not take the speaker's radio down with it.

---
## Components

| Component | Lives in | Runtime | Job |
|---|---|---|---|
| **Stick agent** | `cmd/agent/`, `internal/` | Go binary on the speaker NAND, started by `/mnt/nv/streborn/run-override.sh` from Bose `rc.local` | Emulates the Bose cloud (marge, BMX), proxies radio streams (incl. HLS conversion), owns the preset store, announces over mDNS, hooks the speaker's WebSocket bus to re-enable hardware preset buttons, manages multiroom zones (NAND `zones.json`, auto-reform), and fires user-configured webhooks on box events (NAND `webhooks.json`). On whitelisted chassis it also installs the iptables PREROUTING REDIRECTs that make it LAN-reachable, and serves the `:17002` BatteryMonitor fallback on the Portable. |
| **Spotify plane** | `internal/spotify/`, `go-librespot` binary on NAND | go-librespot runs as a Spotify Connect receiver, supervised by the agent's `spotify.Manager` | Spotify Connect on the speaker without the Bose cloud. go-librespot decodes nothing: with the fork's `audio_output_pipe_passthrough` it writes the raw Ogg/Vorbis bitstream to a pipe; the agent serves it at `/spotify/stream.ogg` on :8888 and points the box's UPnP renderer there. Preset recall drives go-librespot's local play API (no token plane). Multi-account is done by swapping credentials + restarting go-librespot (fragile, see fork issue #1). |
| **Desktop app** | `desktop-app/` | Wails app (Go backend + Vite frontend), built for Windows, macOS, Linux | Discovers agents over mDNS, talks to them by REST, ships a UI for radio search (app-side, direct to radio-browser.info), presets, playback (with the live now-playing track + bitrate), a DLNA media library, Spotify Connect, multiroom, settings, webhooks (smart-home triggers), diagnostics export, OTA agent updates, network first-install (stick-free `:17000` unlock, USB stick as fallback), and box maintenance (true factory reset, uninstall STR, setup-AP Wi-Fi push). |
| **strctl** | `desktop-app/strctl*.go`, built with `-tags strctl` (`make strctl`), shared steps in `desktop-app/fleetops.go` | A separate binary for Windows, macOS (inside the app bundle) and Linux, no cgo, same version stamp as the app | The desktop app's install, update, firmware and diagnostic buttons as a command-line tool and a stdio MCP server, for scripts and AI agents (`AGENTS.md`, `docs/AUTOMATION.md`). Plans by default and writes only with `--yes` (MCP: a plan token); only speakers in the computer's own networks; no Wi-Fi setup, no SSH. Embeds no speaker software: it downloads its own release's agent and engine and installs them only when they match the signed `update.json` and `SHA256SUMS`. A per-speaker OS file lock (`speakerlock.go`) keeps it and the app from writing to the same speaker at once. |
| **Local library (DLNA)** | `dlna/` (top level so Wails can import it) | Imported by the desktop app **and by the agent** (`internal/webui/librarybrowse.go`, `librarysearch.go`), so the speaker itself does SSDP for the phone page | SSDP discovery + ContentDirectory browse of LAN media servers (FRITZ!Box, Synology, Plex, miniDLNA). For a computer whose multicast is blocked (VPN, firewall), the app also asks a few speakers for the servers they see and reads those descriptions directly (`desktop-app/library_speakers.go`). The app saves a track's stream URL as a normal preset; the box pulls it via the streamproxy. |
| **Multiroom** | the logic is `internal/webui` (`zones_stereo.go`, `zones_default_group.go`, `zonevolume.go`, `zonemirror.go`, `dissolve*.go`, ~4900 lines); `internal/zones` is persistence only (~160 lines), `internal/boxapi` has the zone primitives | Agent endpoints `/api/box/zone` + `/api/box/group` | Groups speakers via the box's native `/setZone` (firmware-synced) or a per-agent mirror fallback, plus stereo pairs. Membership persists in `/mnt/nv/streborn/zones.json` and auto-reforms after reboot/standby/Wi-Fi outage. Group keys (`internal/groupkeys`, `/api/groupkeys`, NAND `group-keys.json`) put a saved group on a remote's thumbs key: a press forms it through the main speaker's agent, the next press dissolves it (see `docs/AUTOMATION.md`). |
| **Alarm clock** | `internal/alarm/`, scheduler in `internal/webui/alarms.go` | Agent endpoint `/api/alarms`, edited from the phone web UI | A preset, but timed: at a set time on set weekdays the agent wakes the speaker and recalls one of the twelve presets through the same path as `POST /api/play/<slot>`. The schedule runs on the box, because nothing else is awake at 06:30. The document lives in `/mnt/nv/streborn/alarms.json` (written only on a save) with an IANA zone from the embedded `time/tzdata`; what has already fired is kept in a separate `alarms-state.json` so a fire cannot clobber an edit. Nothing fires on a clock `clocksync` calls implausible, and nothing more than five minutes stale fires at all (see `docs/AUTOMATION.md`). |
| **Setup wizard** | `sticksetup/`, `cmd/winformat/` (in-app); `setup/` (legacy PowerShell) | Embedded in the desktop app; `winformat.exe` handles FAT32 formatting | Prepares a FAT32 USB stick with Wi-Fi credentials, region, friendly name, language, and the bootstrap shell scripts, then drives the install over SSH. The standalone PowerShell wizard in `setup/` is legacy. |
| **USB stick filesystem** | `usb-stick/` | Files written to a FAT32 stick by the wizard | Boot-time bootstrap (`rc.local`, `run.sh`, `install.sh`), one-shot config (`wlan.conf`, `name.conf`, `region.conf`, `lang.conf`, `presets.json`), `str-shim.so`, `version.txt`, and the agent binary itself. `run.sh` persists name/region to NAND as `name.txt`/`region.txt`. |
| **Wi-Fi signal** | `wifilink/` (top level so Wails can import it) | Imported by the desktop app **and by the agent** | Reads the firmware's `/networkInfo` and `/netStats` into signal class and link kind for the symbol in the speaker lists |
| **mDNS discovery** | `discovery/` (top level on purpose, see `CLAUDE.md`) | Imported by both the agent and the desktop app | Service types `_streborn._tcp.local` **and** the legacy `_soundtouchstick._tcp.local`. TXT keys: `version`, `build`, `deviceID`, `boxDeviceID`, `model`, `friendlyName`, `path=/api`. The announced port is always **8888**, even on chassis where 8888 is not LAN-reachable, which is why every client probes and falls back to `:17008` instead of trusting the record. |
| **Raspberry Pi speaker (experimental)** | `cmd/pi/`, `internal/pispeaker/` | Standalone Go daemon `streborn-pi`, run as a normal user (systemd user unit `pi/streborn-pi.service`); no root, no Bose firmware, no stick agent | Announces `_streborn._tcp` with `piSpeaker=true`, serves the app API subset on `:8888` and the emulated Bose `:8090` API, and plays internet radio and direct stream URLs through `mpv` (preferred) or `ffplay` on the Pi's audio output. Stores `settings.json`, `presets.json` and `recent.json` in `~/.config/streborn-pi`. No Spotify engine, groups, agent OTA or Bose firmware. Both listeners pass `webui.GuardHandler` (LAN-only, no proxy headers, cross-origin guard); stream URLs pass `SafeHTTPURL`, a guarded preflight and a tokenized loopback-only SSRF-guarded proxy. See [`PI-SPEAKER.md`](PI-SPEAKER.md). |
| **Mobile app (beta)** | separate repo `JRpersonal/streborn-mobile` | Flutter app for iPhone and Android (`de.streborn.app`), in a public beta through TestFlight and a Google Play closed test | Finds STR speakers on its own (mDNS `_streborn._tcp`, the agent's `/api/peers`, a /24 sweep on `:8888` and `:17008`, remembered and typed addresses) and opens the speaker's phone page (`internal/webui/assets/index.html`) in a web view. The page notices it (`STRebornApp/` in the user agent, `html.inapp`) and hides what an app must not show. Installs and updates stay with the desktop app. The desktop app and the phone page invite to the beta only once the website switch says it is open (`mobilebeta/`, see the runtime dependencies below); tester guide [`MOBILE-BETA.md`](MOBILE-BETA.md). |
| **Website** | separate repo `JRpersonal/streborn-website` | Astro static site, EN and DE | Downloads, FAQ, Verify page with SHA256 and Sigstore click-paths, legal pages. Built on `repository_dispatch` from this repo's release workflow. |

**Sources are presets.** A preset slot (1 to 12: the six keys, each with a
second row reached by pressing the key twice) can hold an internet radio station, a Spotify playlist/album/track, or a
track from a LAN media server. They all converge on the same playback
path: the box's UPnP renderer pulls from the agent's stream proxy
(`/stream/...`, `/spotify/stream.ogg`) or directly from a radio CDN. No
source ever depends on the dead Bose cloud.

**Wishes.** More sources would reuse this pattern: podcasts (#1167),
SoundCloud (#1122) and SiriusXM (#997) are in the Ideas list, ordered by
votes. Each would run through a bridge STR controls and hand the box a stream
URL, never a cloud credential.

**The speaker's own services.** Pandora and iHeartRadio play through the
speaker's own clients (`internal/webui/nativeservice.go`, see
[`streaming/us-services.md`](streaming/us-services.md)). Deezer does too,
with the login the speaker already held: STR keeps that login and hands it
back (`internal/marge/deezerlogin.go`, `internal/webui/deezer.go`, see
[`streaming/deezer.md`](streaming/deezer.md)). A new e-mail and password
sign-in is not possible without Bose. These are stored as presets of their
own kind (`presets.TypeNative`).

**More that lives in the agent.** A music stick in the speaker is served as
one more media server, read-only (`internal/usbmedia`,
`internal/webui/usbmusic.go`, `/usb/` on `:8888`). The pixel display shows
track, clock and notices on models that have one (`internal/oled`,
`cmd/agent/displaytrack.go`, `internal/standbyclock`). The speaker can update
itself from the phone page: the agent fetches the latest release from GitHub
and installs it through the same receive path as the desktop push, and
nothing installs unless the signed `update.json` verifies
(`internal/webui/selfupdate.go`, `updatesig`, see
[`SELF-UPDATE.md`](./SELF-UPDATE.md)). A Bose firmware update runs over the
network: the app downloads Bose's image and posts it to the speaker's own
update page on `:17008`; on a speaker with STR the agent streams it on to
`127.0.0.1:17008`, because the REDIRECT hides that page from the LAN
(`desktop-app/app_fwflash.go`, `internal/webui/bosefirmware.go`, see
[`FIRMWARE-UPDATE.md`](./FIRMWARE-UPDATE.md)). The HTTP interface for
automation is described in [`CONTROL-API.md`](./CONTROL-API.md) and
[`HOME-ASSISTANT.md`](./HOME-ASSISTANT.md).

The agent also watches the speaker's memory. When free memory falls below
6 MB, it restarts the speaker before the firmware runs out of it. It does not
do that while music plays, and after a key press or a command it waits for a
quiet moment, at most five minutes. Below 4 MB it restarts also during
playback, and the station or file that was playing goes on afterwards
(`memoryGuardCheck` in `cmd/agent/sysmon.go`).

**Smart home.** Box events (a remote-control key, the power button, an
AUX change) can fire user-configured HTTP webhooks, UDP packets or
Wake-on-LAN (NAND `webhooks.json`), so a key press can drive Home
Assistant, ioBroker, Node-RED, or any endpoint on the LAN. The overview of
everything for a smart home is [`SMART-HOME.md`](./SMART-HOME.md). Preset, AUX
and power come off the gabbo bus; Back, Forward, Thumbs up/down and
Play/Pause come from the speaker's own key trace, which the agent reads
out of the firmware's RAM-only syslog ring (`internal/boxlog`, see
[`AUTOMATION.md`](./AUTOMATION.md)).

**Box forensics in the diagnostic bundle.** The same `logread -f`
reader keeps two bounded, RAM-only copies of what the firmware logs
about itself and exposes them on `/api/debug/state`, so the desktop
app's diagnostic bundle (`box-<n>.json`, `debugState`) carries them:
`box_syslog_events` (up to 200 classified events: the playback failure
reasons APServer and BoseApp log when a stream does not start, such as
`BAD_URL`, no first frame, a terminal server error or a buffer
underrun, plus the URL the firmware tried; standby and wake
transitions of the system controller and scmmond's low-power
notifications; the Wi-Fi status and signal quality the sm2 chassis
logs once a minute; MargeClient errors about STR's own answers; and
the "getting swamped?" overload warning; the standby and wake lines are
also the agent's wake signal: one deduplicated `PowerEvent` per
transition reaches the same `OnEnterStandby` / `OnStandbyExit` handlers
the gabbo bus feeds, so a speaker switched on at the box or by its
remote is noticed even on a chassis that never sends the power frame or
while the WebSocket is between recycles, with whichever origin reports
first delivering and the other suppressed within 5 s, visible under
`powerSignal`; a scmmond wake inside 10 s of a standby counts only once
the system controller logs the wake too, because the CineMate's adapter
logs a down-up-down bounce on every power-off, counted as
`unconfirmedWakes`; and a wake with no standby logged since the last
wake is ignored while the bus has had the speaker on, because the same
adapter logs its display leaving StandbyNoClock when STR's radio takes
over from the television) and `box_syslog_tail` (the
last 150 ring lines with the TPDA/STSCertified localhost-retry spam and
the clock-sync chatter dropped). The agent hashes SSIDs in both before
they leave the speaker; the app's bundle anonymizer masks IPs and
device ids as it does for every other section. A playback failure
reason that arrived within the last 30 s is also appended to the
agent's own "recall still not playing after retries" warning, and a
few classes (playback failures, standby/wake, overload, marge errors)
are mirrored into the agent log at INFO with a per-class rate limit.
Nothing is written to NAND.

## Tech stack

| Layer | Choice | Why |
|---|---|---|
| Stick agent language | Go 1.26 (both modules: `github.com/JRpersonal/streborn` and the desktop module `streborn-app`) | Static single binary cross-compiles to `linux/arm/v7` from any host. No runtime on the speaker beyond BusyBox. |
| Desktop backend | Go via Wails v2 (`github.com/wailsapp/wails/v2`); own module, imports the shared top-level packages `discovery/`, `dlna/`, `radiobrowser/`, `sticksetup/`, `wifiprofiles/` | Same language as the agent. Go forbids importing the agent module's `internal/`, which is why the shared packages are top-level. |
| Desktop frontend | Vite 8 + vanilla JS (no framework), i18n layer with 21 locales (one JSON bundle each), including right-to-left layout for Arabic | Keeps the binary small and the build chain dependency-light. No React/Vue tax for the UI. |
| mDNS | `github.com/grandcat/zeroconf` | Pure Go, dual stack, works on all three desktop OSes and on the speaker. |
| WebSocket | `github.com/gorilla/websocket` | Reuses the gabbo subprotocol the Bose firmware expects on `:8080`. |
| Radio source | `radio-browser.info` HTTP API | Free, no key, community-maintained. Replaces the dead Bose TuneIn integration. The stream proxy also reads the live ICY `StreamTitle` so the app can show the current track. |
| Spotify | `go-librespot` (fork `JRpersonal/go-librespot`, Ogg passthrough patch) | Open-source Spotify Connect client in Go. Passthrough avoids decoding on the weak ARM CPU: the raw Ogg/Vorbis is handed straight to the box, which decodes it. The passthrough patch is offered upstream as `devgianlu/go-librespot` PR #316. |
| Setup wizard host script | PowerShell 5.1 on Windows | Ships with every Windows; no Python install required for the user. |
| FAT32 helper | Custom Go tool (`cmd/winformat`) | Avoids elevation prompts and shell quoting around `diskutil` / `format`. |
| Distribution | Portable `.exe` + `.zip` (Windows), `.dmg` via `hdiutil` (macOS), `.tar.gz` with a per-user `install.sh` (Linux) | No installer framework. The Windows build is code-signed with a Certum "Open Source" certificate in a dedicated `sign-windows` release job; the macOS app and the DMG are Developer ID signed and notarized by Apple in the macOS build job, each with its own stapled ticket. |
| CI | GitHub Actions, all actions SHA-pinned | Build provenance via Sigstore (`actions/attest-build-provenance`). |
| Verification | SHA256 + Sigstore attestations, plus a Certum code signature on Windows and Apple notarization on macOS | Signed Windows builds show a verified publisher, notarized macOS builds open without a Gatekeeper warning. The release page still says what to click when a warning appears, because SmartScreen keeps warning until the signature accrues reputation, and a build can ship without an Apple ticket when the notary service stalls. |

## Network ports

### On the speaker (when STR is running)

STR's own ports are bound on loopback and the LAN interface; the Bose
firmware ports are stock. External reachability splits by chassis:

- **sm2 chassis (ST10 `rhino`, ST30 `mojo`)**: STR's ports are reachable
  directly, but only because `run.sh` punches `INPUT ACCEPT` rules for
  them past the Bose stock firewall (`INPUT_ACCEPT_PORTS`, re-asserted
  while the agent runs).
- **Whitelisted chassis (Portable `taigan`, ST20 `spotty` and `scm`,
  scm ST30, scm Wave `lisa`, and some sm2 boxes that carry the SMSC bridge)**:
  the network chipset accepts inbound external TCP only to listeners
  owned by a Bose binary, so STR's own ports are **not** reachable from
  the LAN directly. STR installs an iptables PREROUTING `REDIRECT` that
  maps the Bose-owned external port `:17008` onto the loopback STR
  listener `:8888`. Where NAT is unavailable, an LD_PRELOAD shim on
  `/opt/Bose/SoftwareUpdate` (`usb-stick/shim/shim.c`) is the fallback
  entry path; today the shim is skipped on every catalogued chassis and
  remains only for uncatalogued variants.

| Port | Listener | Role | LAN reachable |
|---|---|---|---|
| 22 | sshd (Bose, started by STR) | **Opt-in.** `run.sh` (`ensure_sshd_running`) force-starts sshd only when the NAND marker `/mnt/nv/streborn/enable-ssh` is present. Otherwise SSH follows Bose's own gate: open while an STR stick with `remote_services` is inserted, closed on a stickless steady-state boot. The app reopens it for one session through the agent (`/api/agent/enable-ssh`, gone after the next reboot) or through the `:17000` unlock; the Settings switch (`/api/agent/ssh`) sets the NAND marker (see `THREAT-MODEL.md`). | LAN (only while enabled) |
| 443 | STR marge HTTPS | TLS cloud stand-in for `streaming.bose.com` after the hosts redirect. Bound directly by the agent (`--listen-marge-tls :443` in `run.sh`). | Only the firmware needs it, over loopback. It listens on all interfaces, so on sm2 the speaker's own subnet reaches it too |
| 3678 | go-librespot local API (started by STR) | The agent's `spotify.Manager` drives playback here (`/player/play`, shuffle, next, volume) and reads track events. | loopback |
| 7000 | AirPlay (Bose) | On speakers with AirPlay, announced as `_airplay._tcp` and `_raop._tcp`. Untouched. | LAN |
| 8200 | Spotify Connect (Bose) | The speaker's own Spotify entry, without (STR) in its name. The port number was seen on one SoundTouch 300 ([#2549](https://github.com/JRpersonal/streborn/discussions/2549)). | LAN |
| picked at each start | Spotify Connect (go-librespot) | The Spotify entry with (STR) in its name. The number is announced over mDNS (`_spotify-connect._tcp`). | LAN |
| 8080 | WebServer / gabbo (Bose) | The WebSocket bus, at `ws://127.0.0.1:8080/`: `gabbo` is the WebSocket **subprotocol**, not a path. STR connects as a client and receives events. It sends only protocol pings and the balance of a stereo pair. The connection is kept genuinely persistent via ping/pong keepalive (a silent ~11 min client-side self-timeout was fixed in v0.9.21; see `FIRMWARE-NOTES.md`). | LAN, no login |
| 8081 | STR BMX stub | Healthz-only placeholder for `content.api.bose.io`; the `/bmx/registry/v1/services` route is answered by marge via the hosts rewrite. | sm2: direct (INPUT ACCEPT) / whitelisted chassis: loopback |
| 8090 | BoseApp (Bose) | REST: `/info`, `/now_playing`, `/presets`, `/select`, `/volume`, zones, ... STR reads and writes here. | LAN, no login |
| 8091 | UPnP AVTransport (Bose) | STR sets the stream URL via SetURI; the speaker fetches and decodes. | LAN, no login |
| 5353/udp | STR mDNS | Announces `_streborn._tcp` (`discovery/`) and answers address queries for the speaker's own host label, which the Spotify advert needs (`internal/mdnshost`). | LAN multicast |
| 8443 | _(nobody)_ | Flag default of `--listen-marge-tls` for a run off the speaker. `run.sh` passes `:443`, so nothing binds 8443 on a speaker; the number only remains in the ACCEPT/REDIRECT port lists. | none |
| 8888 | STR webui + streamproxy | `/api/*` for the desktop app, the `/stream/<slot>` radio reverse proxy that survives CDN token expiry, and `/spotify/stream.ogg` (the raw Ogg the box pulls for Spotify). HLS playlists are converted to one continuous ADTS/MP3 stream; `/api/stream-status` reports upstream failures. | sm2: direct (INPUT ACCEPT) / whitelisted chassis: via :17008 REDIRECT |
| 9080 | STR marge HTTP | Plain-HTTP marge listener and the spy log (`/__spy/log`). No rule in the boot path redirects the firmware's outbound :80 here any more; the firmware reaches marge over TLS on :443. | sm2: direct (INPUT ACCEPT) / whitelisted chassis: loopback |
| 17000 | TAP command shell (Bose) | Stock telnet-style diagnostic shell (`envswitch`, `sys configuration`, `sys reboot`). The desktop app drives it for the stick-free SSH unlock during a network install and for uninstall/repair (`desktop-app/telnet_enable_ssh.go`, `internal/boxcli`). STR does not bind it. | LAN, no login |
| 17002 | STR BatteryMonitor fallback | **Portable only.** Bound when the Bose `BatteryMonitor` service is wedged, so BoseApp's battery client connects instead of connect-storming a dead port. This is the ~27 min reboot fix (v0.6.18); see [`FIRMWARE-NOTES.md`](./FIRMWARE-NOTES.md). | loopback (firmware) |
| 17008 | SoftwareUpdate (Bose) | On whitelisted chassis (taigan, spotty, scm) this is STR's external entry point: the PREROUTING REDIRECT sends external :17008 to loopback :8888, which is how the desktop app reaches the agent. | external entry (whitelisted chassis) |
| 40020 | scmmond (Bose) | System-control / battery-MCU manager that feeds `BatteryMonitor`. STR does not bind it. | internal |

> **Reading the table:** every row is a port some process *listens on*.
> The Bose ports 8080, 8090, 8091 and 17000 can be reached from the home
> network on every chassis, with or without STR. On the SoundTouch 10 the
> firmware's own firewall limits them to the speaker's own subnet.
> `usb-stick/iptables-setup.sh`, which once redirected the firmware's outbound
> :80 and :443, is still copied to the stick but no boot script calls it.

**How the desktop app reaches the agent:** mDNS advertises the agent on
`:8888`, but on BCO boxes that port is not externally reachable, so the app
probes and uses the **verified-reachable** port (`:17008` on BCO, `:8888`
on ST10). `:9080` is the production marge HTTP port; `--listen-marge :80`
in `cmd/agent` is a test default only.

### On the Raspberry Pi speaker (experimental)

The optional `streborn-pi` daemon serves only the home network, directly:
both listeners pass `webui.GuardHandler`, which refuses callers outside the
LAN, requests carrying reverse-proxy headers (`X-Forwarded-For` and similar),
and cross-origin browser writes. The stream proxy binds an ephemeral
`127.0.0.1` port only; the audio player gets a tokenized URL there and the
proxy dials the station through `netutil.DialGuardSSRF`.

| Port | Listener | Role | LAN reachable |
|---|---|---|---|
| 8888 | `streborn-pi` agent API + phone remote | Subset of `/api/*` the app uses and the ordinary phone page; guarded by `webui.GuardHandler`. | LAN, direct only (no proxy headers) |
| 8090 | `streborn-pi` emulated Bose API | `/info`, `/now_playing`, `/sources`, `/volume`, `/api/nowplaying` and the status page at `/`; same guard. Disable with `-box-listen=""`. | LAN, direct only (no proxy headers) |

### On the desktop app host

The desktop app opens one TCP port, and only during one flow: while it
unlocks a speaker that holds no Bose account (factory reset), it binds
`:19080` (the next free port up to `:19085`) and the speaker calls back into
it (`desktop-app/telnet_bootstrap_marge.go`). The Windows firewall prompt
belongs to this. It also joins two multicast groups to hear announcements:
mDNS (UDP 5353) and SSDP (UDP 1900, `dlna/announce.go`). Everything else is
outbound.

## Communication flows

### 1. LAN discovery

```mermaid
sequenceDiagram
  participant App as Desktop app
  participant Net as mDNS multicast group
  participant Agent as Stick agent
  Agent->>Net: Announce _streborn._tcp.local<br/>TXT: deviceID, model, version, name
  App->>Net: Browse _streborn._tcp.local
  Net-->>App: Service records
  App->>App: Deduplicate + classify str/stock<br/>(desktop-app/discovery_merge.go)
  App->>Agent: GET /api/status (over LAN)
  Agent-->>App: XML now_playing (proxied from the box :8090, cached)
  Note over App,Agent: presets and agent version are separate calls<br/>(/api/presets, /api/agent/version)
```

Agents are also picked up as legacy `_soundtouchstick._tcp` so old
sticks built before the rename keep working. The app additionally
browses the stock Bose service types (`_soundtouch._tcp` and the
`_bose-soundtouch._tcp` alias) so speakers that do NOT yet run STR
appear as "stock, needs install" next to STR boxes; an STR record
always wins over a stock record for the same box.

### 2. Radio search and playback

```mermaid
sequenceDiagram
  participant User
  participant App as Desktop app
  participant Agent as Stick agent
  participant RB as radio-browser.info
  participant SP as STR streamproxy
  participant Spk as Bose firmware
  participant CDN as Radio station
  User->>App: Type query "1live"
  App->>RB: HTTPS GET /stations/search (app-side, direct)
  RB-->>App: JSON, ranked by votes
  User->>App: Click play
  App->>Agent: POST /api/play {url, title, icon, codec}
  Agent->>Spk: POST :8090/select, the station as the speaker's own<br/>LOCAL_INTERNET_RADIO item
  Spk->>Agent: asks for the station document
  Agent-->>Spk: stream address on 127.0.0.1:8888
  Spk->>SP: GET /stream/raw?u=<b64>
  SP->>CDN: follow redirects, open the stream
  CDN-->>SP: audio
  SP-->>Spk: audio<br/>(a dropped connection is opened again, the speaker does not notice)
  Spk-->>User: Sound
  opt the speaker refuses the item
    Agent->>Spk: SetURI and Play on :8091 with the same stream address
  end
```

**Stop and Pause while a station loads.** The firmware accepts a stop key
during that time and ignores it. So the agent watches the speaker for up to
20 seconds after a stop or pause and sends the key again once the station
plays. Anything newer ends the watch, such as another play, another source or
switching off (`internal/webui/stopfollow.go`).

The streamproxy on `:8888` is the load-bearing mechanism: the speaker
sees a stable `http://127.0.0.1:8888/stream/<slot>` URL forever, while
the agent internally handles CDN token expiry and reconnects without
the speaker noticing. It also requests ICY metadata from the upstream,
de-interleaves it so the box still gets clean audio, and exposes the live
`StreamTitle` at `/api/stream/title`, which the desktop app shows as the
now-playing track next to the station name (with a marquee when too long).

HLS-only stations (the BBC nationals, Radio France, ...) are converted
on the fly: the proxy follows the live media playlist, demuxes the
MPEG-TS segments, and serves one continuous ADTS/MP3 stream, because
the box can neither follow playlists nor read TS containers (#124).
Failures are asynchronous (the box accepts the URI; a 403/503 only
surfaces when bytes are pulled), so the agent records the last terminal
upstream failure at `/api/stream-status`; the app polls it for a few
seconds after each play and silently retries with an alternative
radio-browser entry of the same station before showing a reason-classed
error.

### 3. Hardware preset button (short press)

```mermaid
sequenceDiagram
  participant User
  participant Spk as Bose firmware
  participant WS as gabbo bus, ws://127.0.0.1:8080/
  participant Agent as STR agent
  participant SP as STR streamproxy
  User->>Spk: Press key 2
  Spk->>Agent: asks for the station stored on the key
  Agent-->>Spk: stream address on 127.0.0.1:8888/stream/2
  Spk->>SP: GET /stream/2
  SP-->>Spk: audio
  Spk-->>User: Plays key 2
  Spk->>WS: nowSelectionUpdated, preset id 2
  WS-->>Agent: the event, slot 2
  opt the key could not be stored as a station
    Agent->>Spk: SetURI and Play on :8091 with /stream/2
  end
```

STR keeps twelve presets. Slots 1 to 6 are the speaker's own keys, stored on
the speaker as `LOCAL_INTERNET_RADIO` items whose station document the agent
serves (`/core02/.../orion/station` on `:8888`), so the firmware starts its own
key. When the speaker does not register that source, the agent starts the key
itself over UPnP (`cmd/agent/nativepresets.go`).
Slots 7 to 12 live only in STR's store. What a person reads calls them 11, 22,
33, 44, 55 and 66 (`presets.KeyName`, `keyNum` in `presetrows.js`, `keyName` on
the phone page): a double press of key n plays slot
6+n (`cmd/agent/doublepress.go`), and tap-then-hold saves what played onto it
(`cmd/agent/tapholdsave.go`). Holding a key is read from the firmware's key
trace and saved by the agent (`cmd/agent/holdsave.go`). An item that already
sits on another key comes over and the two keys swap; nothing is deleted. A
station the speaker plays by itself is stored by the firmware, which asks the
agent first: a station on another key is refused there, and the confirmed hold
then swaps the keys (`cmd/agent/holdswap.go`).

### 3b. Spotify Connect preset recall

A Spotify preset stores a context URI (playlist/album) and the
account that saved it, not a stream URL. Recall drives go-librespot
locally and points the box at its Ogg output.

```mermaid
sequenceDiagram
  participant User
  participant Agent as STR agent
  participant GLR as go-librespot :3678
  participant SP as STR /spotify/stream.ogg
  participant Spk as Bose UPnP :8091
  User->>Agent: Press Spotify preset 6 (gabbo)
  Agent->>GLR: switch account if needed, play(uri), shuffle, skip to random
  Agent->>Spk: AVTransport SetURI<br/>http://127.0.0.1:8888/spotify/stream-6.ogg
  Spk->>SP: GET /spotify/stream-6.ogg
  GLR-->>SP: raw Ogg/Vorbis (passthrough pipe)
  SP-->>Spk: cached headers, then live Ogg
  Spk-->>User: Plays the playlist (box decodes Vorbis)
  Note over Agent,Spk: verify loop re-points until the box truly streams<br/>(keyed on the now-playing location, not a bare play state)
```

Key points and their rationale:
- **Passthrough, not PCM.** go-librespot writes the original Ogg/Vorbis
  to a pipe (`audio_output_pipe_passthrough`); the agent serves those
  bytes unchanged and the box decodes them. Decoding to PCM on the ARM
  CPU was too heavy. The proxy batches the pipe at 256 KB to bound a
  Bose firmware RAM leak (per-page flush leaked ~0.4 MB/min).
- **Paced drain, queue in front of it.** The drain feeds the box at real
  time plus a ~10 s lead, so the engine's pipe (its pending write, the
  kernel pipe, the drain's read buffer, ~144 KiB) is read at the music's
  pace. A skip or seek therefore never waits for that queue: STR's own arm
  the skip cut before the engine moves, and one made in the Spotify app
  starts a look-ahead on the engine's load line or seek event that drops
  the queued old audio once the new song's BOS or the jump shows up
  (`lookahead.go`, see `docs/streaming/spotify.md`).
- **Header replay for late join.** The box self-activates the preset and
  fetches the stream before go-librespot has audio; the proxy replays
  the current track's cached Ogg headers (and a NAND-persisted set on a
  cold boot) so the box buffers instead of flashing "service unavailable".
- **Shuffle + first-press.** Recall loads the context, then shuffles it,
  then skips once, so it starts on a random track (warm and cold). The
  verify loop re-points the box until it really pulls the stream, fixing
  the old "first press does nothing / second press plays" and a track
  restart caused by re-pointing an already-playing stream.
- **Multi-account is the weak spot.** Switching accounts swaps
  `credentials.json` and restarts go-librespot, which leaks the old
  account's audio during the gap and can wedge. The clean fix is native
  multi-account in go-librespot (fork issue #1); tracked separately.

### 3c. Groups

```mermaid
sequenceDiagram
  participant App as App, phone page or hub
  participant Agent as Agent of the main speaker
  participant Main as Bose firmware, main speaker
  participant Member as Another speaker
  App->>Agent: POST /api/box/zone with all members
  alt native group, the normal way
    Agent->>Main: POST :8090/setZone
    Main->>Member: the firmware joins the speakers and keeps them in sync
  else mirror group, only when the request asks for it
    Agent->>Member: SetURI and Play on :8091 with the main speaker's stream
    Member->>Agent: fetches the stream on :17008
  end
```

The firmware joins speakers only inside one network, so all speakers of a group
belong in the same subnet (see [`VLAN-SETUP.md`](./VLAN-SETUP.md)).

### 4. Marge: local cloud stand-in

```mermaid
sequenceDiagram
  participant Spk as Bose firmware
  participant Hosts as /etc/hosts (bind mount)
  participant Marge as STR marge stub
  Note over Hosts: streaming.bose.com -> 127.0.0.1<br/>content.api.bose.io -> 127.0.0.1<br/>TuneIn partner -> 127.0.0.1
  Spk->>Hosts: resolve streaming.bose.com
  Hosts-->>Spk: 127.0.0.1
  Spk->>Marge: TLS connect :443<br/>(STR CA installed in box trust store)
  Marge-->>Spk: HTTP 200 + spy log entry
  Marge->>Marge: log to /__spy/log<br/>respond with minimal stub<br/>(power_on, sourceProviders, addDevice, ...)
```

Marge's strategy is not "implement the full Bose cloud" but "respond
with the minimum the firmware accepts as 'cloud reachable, nothing
to do'". The spy log is the development tool that drives which
endpoints get real responses next; everything else gets a generic
`<ack/>` so the firmware does not retry.

### 5. First install (network install, the normal path)

```mermaid
sequenceDiagram
  participant User
  participant App as Desktop app
  participant TAP as Bose TAP shell :17000
  participant Spk as Speaker (stock, on Wi-Fi)
  participant NAND as /mnt/nv/streborn/
  User->>App: Pick the speaker from the list<br/>("ready for STR"), start install
  App->>TAP: envswitch boseurls / accountid injection<br/>(desktop-app/telnet_enable_ssh.go)
  TAP->>Spk: sys reboot
  Spk->>Spk: comes up with sshd open<br/>(no stick involved)
  App->>Spk: SSH: stage the embedded file set<br/>(install.sh, run.sh, rc.local, agent) into a NAND directory
  App->>Spk: SSH: STR_STICK=that directory, sh install.sh install
  Spk->>NAND: write agent, rc.local chain, presets
  App->>Spk: SSH: reboot
  Spk->>NAND: Bose init runs /mnt/nv/rc.local<br/>-> run-override.sh
  Spk->>Spk: region, name, agent start, mDNS :8888
  App->>Spk: poll :8888 / :17008 until the agent answers
  App->>Spk: POST /api/agent/sidecar<br/>(Spotify engine, once the agent answers)
  Note over Spk: SSH closes again on the next stickless boot<br/>(opt-in marker only, see THREAT-MODEL.md)
```

This is what the "install" button does on a speaker that has never seen
STR: no stick, no second device, no physical access. It is also the only
path for the models that never read a USB stick at boot (ST300, Wave,
SA-4/SA-5, CineMate).

### 5b. First install (USB stick, fallback and recovery)

```mermaid
sequenceDiagram
  participant User
  participant App as Desktop app
  participant Stick as USB stick (FAT32)
  participant Spk as Speaker (cold boot)
  participant NAND as /mnt/nv/streborn/
  User->>App: Prepare stick<br/>pick speaker, Wi-Fi, name
  App->>Stick: winformat.exe (FAT32)<br/>write run.sh, install.sh, rc.local,<br/>streborn-armv7l, str-shim.so, wlan.conf,<br/>name.conf, region.conf, lang.conf, remote_services
  User->>Spk: Insert stick, power on
  Spk->>Spk: Bose init sees remote_services<br/>opens sshd, mounts /media/sda1
  App->>Spk: SSH (passwordless root):<br/>sh /media/sda1/install.sh install
  Spk->>NAND: install.sh copies rc.local +<br/>run-override.sh + presets to NAND
  App->>Spk: SSH: reboot
  Spk->>NAND: Bose init runs /mnt/nv/rc.local<br/>-> run-override.sh
  Spk->>NAND: sync agent binary stick -> NAND
  Spk->>Spk: WLAN provisioning, region, name
  Spk->>Spk: Start agent, announce mDNS :8888
  App->>Spk: discover on :8888, poll until up
  User->>Spk: Remove stick after first boot
  Note over Spk: From now on /mnt/nv/rc.local -> run-override.sh<br/>starts the agent on every boot. No stick needed.
```

The first install needs a shell on the box. The app opens one
stick-free over the Bose `:17000` TAP shell (`envswitch boseurls` /
`accountid` injection, see `desktop-app/telnet_enable_ssh.go`) and then
runs the install over SSH. Where that unlock does not take, the
fallback is the SSH channel Bose opens while the box boots with a
`remote_services` stick inserted, which runs `install.sh` and seeds
`/mnt/nv/rc.local`. From the second boot on, Bose's own init runs the
NAND `rc.local` and no SSH is involved. Moving the first install off SSH
is evaluated in
[`docs/STICK-INSTALL-WITHOUT-SSH.md`](./STICK-INSTALL-WITHOUT-SSH.md).

The stick is **recovery media**, not a runtime requirement. See
[`docs/THREAT-MODEL.md`](./THREAT-MODEL.md) for the SSH-while-stick-
inserted window and how it is closed.

### 6. OTA agent update

```mermaid
sequenceDiagram
  participant User
  participant App as Desktop app
  participant Embed as agentbin (go:embed)
  participant Stick as USB stick (if inserted)
  participant Agent as Running stick agent
  participant NAND as /mnt/nv/streborn/
  Note over App,Embed: The desktop app ships<br/>the matching ARM agent inside its binary.
  App->>Agent: GET /api/agent/version
  Agent-->>App: {version, build}
  App->>App: compare to embedded version
  alt newer embedded
    User->>App: Click "Update agent"
    App->>Stick: refresh stick over SSH FIRST<br/>(mount + fsck, rewrite program files, durable flush)
    Note over App,Stick: otherwise the next boot's stick->NAND sync<br/>would revert the freshly updated binary
    App->>Agent: POST /api/agent/sidecar<br/>(Spotify engine staged before the push, where it fits)
    App->>Agent: HTTP preflight, then POST /api/agent/update<br/>(raw ARM binary, ELF-checked, with an SSH-OTA fallback<br/>on preflight rejection or mid-upload failure)
    Note over Agent,NAND: tight NAND: the body is received into RAM first,<br/>the engine is dropped only once it is complete,<br/>then the agent is written and verified
    Agent->>NAND: write new binary, chmod +x
    Agent->>Agent: respond {action: reboot},<br/>reboot the whole box ~1.5 s later<br/>(self-restart only if reboot fails)
    App->>Agent: poll /api/agent/version<br/>until the new build answers
    App->>Agent: after the new build is confirmed:<br/>re-deliver the engine if it was dropped, restore the group
    Note over App: discovery pins the host as STR through the reboot<br/>so the stock announcement answering first cannot<br/>relabel it "needs install" (#108)
  end
```

The sequence after the push (the version poll, the 50 s stability
window, the classification of a miss and its one retry, the Spotify
engine step, and in a whole-house run the gate that serialises only
the byte pushes) runs in Go: `desktop-app/otaorchestrate.go`,
bound as `RunSpeakerUpdate` and `RunFleetUpdate`. The frontend keeps
the pre-checks and dialogs, maps the `box:update:phase` events to
text, and renders them. The live harnesses
(`ota_live_contract_test.go`, `ota_live_fleet_test.go`) drive the
same two methods headless.

Every run writes down what each speaker should end up running
(`update-intent.json`, `desktop-app/updateintent.go`) before the
first byte goes out, and clears it only once the speaker reports the
target with its Spotify engine. A run that comes to its end marks a
record still standing as ended, so a record that is still open at
the next app start belongs to a run that was cut short (the app was
quit, crashed or restarted in the middle of it, #2694). That run is
the owner's, so the next start finishes it after discovery
(`desktop-app/updateresume.go`, bound as `PlanUpdateResume` and
`ResumeUpdates`): a speaker that reached the target and only misses
its engine gets the engine through the same settle-gated step a run
ends with, shown in the window and written to the OTA journal; a
speaker the agent never reached is pointed out and nothing is sent.
Only runs of the same app version, and only for a day.

Build-stamp coupling is critical: the desktop app and the embedded
ARM agent must come from the same release pipeline run, or the
version check loops. See the
`Makefile` `wails-build`, which produces both from one checkout.

### 6b. A speaker updates itself from the phone page

```mermaid
sequenceDiagram
  participant Phone as Phone page
  participant Agent as Agent on the speaker
  participant GH as GitHub Releases
  Phone->>Agent: check, by itself at most once a day per phone
  Agent->>GH: GET update.json and its signature
  Agent->>Agent: signature valid and version newer?
  Agent-->>Phone: a newer STR is out
  Note over Phone: one line on the Listen tab, nothing is installed yet
  Phone->>Agent: install, after a tap and a confirmation
  Agent->>GH: download the agent
  Agent->>Agent: size and SHA-256 as signed? then install and restart
  Agent->>GH: after the restart, the Spotify engine where it has to come back
```

The page speaks only for the speaker it is open on. "Update all speakers" does
the same on one speaker after the other. Only a release signed with STR's key
installs, and only a newer one. Details: [`SELF-UPDATE.md`](./SELF-UPDATE.md).

### 7. Desktop app auto-update check

This is separate from the speaker-agent OTA above: it is the desktop
app checking whether a newer **app** release exists.

```mermaid
sequenceDiagram
  participant App as Desktop app
  participant Web as st-reborn.de/api/update-check.php
  participant GH as GitHub Releases
  Note over App: ~8 s after startup, once (opt-out: STR_NO_UPDATE_CHECK)
  App->>Web: GET update-check?v&b&os&arch&lang
  Web-->>App: {version, assetUrl, sha256, ...}
  App->>App: compare remote version to running
  alt remote is newer
    App->>App: show "update available" banner
    Note over App,GH: the app downloads the asset, checks its sha256<br/>and replaces itself (Windows, Linux, and the .app bundle on macOS)
  end
```

The check sends only the running version, build stamp, OS, CPU
architecture, and UI locale, so the server can return the right asset
and keep a rough version count. No account, no device ID, no personal
data. It is fully disablable with `STR_NO_UPDATE_CHECK=1`.

The request runs through a dedicated **pure-Go** HTTP client: DNS uses
Go's own resolver and TLS verification uses an embedded CA-root bundle
instead of the platform trust store. On macOS the platform path goes
through cgo (Security.framework) and crashed an old Mac on this very
call; the pure-Go path removes the last cgo dependency from the check.
See `desktop-app/update_tls.go`.

### 8. Sticky speaker roster (the on-box picker)

Every agent maintains a durable roster of the other STR speakers so the
phone page's picker is complete even where mDNS is lossy, and stays
complete across reboots ("better one speaker too many than one missing").
Four independent feeds merge into one per-IP map:

1. **mDNS browse** on demand plus a 60 s background tick.
2. **TCP fallback probes**: each sweep re-dials the longest-unseen listed
   peers on their web ports, so a speaker whose announcements get lost is
   still confirmed alive. Confirmation is read-only by design (see the
   deep-standby note in `FIRMWARE-NOTES.md`).
3. **NAND persistence** (`/mnt/nv/streborn/peers.json`): the roster
   survives reboots; entries return dimmed until re-confirmed. Writes are
   membership-change-only and rate-limited to spare the NAND.
4. **App seeding**: whenever the desktop app's discovered speaker set
   changes, it POSTs the full STR set to every agent
   (`POST /api/peers/seed`, delivered via the same cached-port failover as
   all agent calls). Agents predating the endpoint answer 404 and are
   unaffected. `POST /api/peers/forget` removes a stray entry.

Entries dim (listed, not clickable) after ~3 minutes without confirmation
and are dropped only after 12 hours of silence. A speaker in deep standby
therefore stays visible as a dimmed tile until it is woken at the device;
nothing in this subsystem ever wakes or writes to a speaker.

`GET /api/wifi` adds the Wi-Fi signal of this speaker and of the reachable
ones in the roster (`internal/webui/wifipeers.go`):
`{"self":{"signal","link"},"peers":{"<ip>":{"signal","link"}}}`, unknown left
out. It is separate from `/api/peers`, which stays as fast as it was. The agent
asks the others only when a phone page asks: `:8090/networkInfo`, `/netStats` on
a coprocessor chassis (`wifilink/`, shared with the desktop app) and the peer
agent's own `wifiSignal`, kept about five minutes per speaker, one round at a
time and never an address from the request.

## External dependencies at runtime

| Service | Used by | Required? |
|---|---|---|
| radio-browser.info | Desktop app (radio search/browse runs app-side, directly) | Yes for radio search/browse. No API key, no account. The speaker agent no longer calls it (the box only receives the final stream URL to play). |
| Upstream radio CDNs | Speaker (proxied through the streamproxy) | Yes for actual audio. STR does not host or buffer the stream beyond the in-flight bytes. |
| Spotify access points | go-librespot on the speaker | Only for Spotify Connect playback. Needs a Spotify account that has tapped the device once (Premium, per Spotify Connect). No STR account or token plane; credentials stay on the speaker. |
| `st-reborn.de` update-check | Desktop app, once ~8 s after startup | Optional. Sends only version, build, OS, arch, UI locale, and one more call with the new version after an app update was downloaded; opt-out with `STR_NO_UPDATE_CHECK`. See flow 7 above and the privacy section below. |
| `st-reborn.de/api/update.json` (the `mobileBeta` switch, `mobilebeta/`) | Desktop app, at start and then at most every 6 h; the speaker agent only when a phone page asks `/api/mobile-beta`, kept 6 h (30 min after a failure) | Optional. A plain GET with the app or agent version in the user agent. Answers whether the mobile app beta is open and its store links; anything unusable means "off" and nothing shows. The desktop side follows `STR_NO_UPDATE_CHECK`. |
| Station homepages (the homepage host radio-browser lists for a station), only for stations you play or keep on a key | Desktop app (Go, `ResolveStationLogo` with `allowHomepage`: preset key tiles, key stickers, Recently played), and the speaker agent when a radio key is saved and for the phone remote's keys (`/art?home=`) | Optional, cosmetic. Never for a search result, a browse list or a favorites list: a station you have not played is not asked (the station sees your address anyway once its stream plays); those tiles use the radio-browser favicon, the homepage `/favicon.ico`, DuckDuckGo and the monogram. For a station you play or keep, STR tries the station's own logos first: it reads the head of the station's homepage (`https://<homepage host>/`, at most 256 KB, stopping at `</head>`) for the large icon it declares (`apple-touch-icon`, a `rel="icon"` of 120 px or more, or the web app manifest's icon) and fetches that icon to check it is an image of at least 120 px. Only the homepage host is asked, never a stream host, never a shared or dynamic-DNS host, an IP address or a LAN name; HTTPS only. Answers are cached per host (desktop: for the app run; agent: a day). The agent fetches through its public-only dialer (no address inside the user's network). Nothing but a plain page request is sent. `stationicon/`. |
| Favicon service (`icons.duckduckgo.com`) | Desktop app webview, and the phone remote through the speaker agent's `/art` proxy, only when a station tile has no usable logo of its own (after the homepage's declared icon, the radio-browser favicon and the homepage `/favicon.ico`) | Optional, cosmetic. The browser requests a `<domain>.ico` URL to fetch a station's logo. Only the radio station's own public domain is sent, never user data. When DuckDuckGo also has nothing, the fallback is a locally generated letter monogram (a `data:` URI, no network). Google's favicon service is deliberately not used (data mining). The phone remote (the page the speaker serves) asks the same hosts in the same order as the desktop app (#1467), but its DuckDuckGo lookups go through the agent's `/art` proxy, so the request leaves from the SPEAKER: still only the station's public domain, and never a LAN host (IP addresses, single-label and `.local` names are never looked up; `internal/webui/stationart.go`, `presetLogoHosts` in `internal/webui/assets/index.html`). The station's own logo and its homepage `/favicon.ico` are fetched by the phone's browser directly. See the logo cascade in `desktop-app/frontend/src/logos.js`; the order everywhere is: homepage's declared icon, radio-browser favicon, homepage `/favicon.ico`, DuckDuckGo, local monogram. |

Bose's own cloud endpoints (`streaming.bose.com`, `content.api.bose.io`,
TuneIn partner URL) are **redirected to localhost** by `/etc/hosts`
and answered by marge. No outbound traffic is needed there.

## Telemetry, analytics, and privacy

STR has no user accounts, no advertising, and no third-party trackers in
the app. The complete picture of what talks to what:

| Component | Talks to | What is sent |
|---|---|---|
| Speaker (agent + firmware) | Not the Bose cloud it depended on | STR redirects those Bose hostnames to localhost and answers them itself (marge). Two names stay at real DNS, see below the table. The speaker reaches the LAN, the upstream radio CDN (audio, proxied), station logo hosts, station homepages (the page head, for the icon the station declares, for stations you keep on a key) and `icons.duckduckgo.com` through its `/art` proxy and preset save (the logo on its own display and the phone remote's key logos; a station's public domain only, never a LAN host), Google's speech service for an announcement given as text (only the text is sent), and, only when the user enables them, Spotify access points (go-librespot) and the user's own configured webhook URLs. Radio search/metadata is no longer fetched by the speaker; the desktop app queries radio-browser.info directly (app-first). |
| Desktop app | `st-reborn.de` update-check, once at startup and once after downloading an app update (`ev=update-download`, `to=<new version>`, `via=app` or `winget`), so updates and first installs can be counted apart | Running version, build stamp, OS, CPU arch, UI locale, for the update also the new version. No account, no device ID, no personal data. Opt-out: `STR_NO_UPDATE_CHECK=1`. The Wishes tab downloads `st-reborn.de/ideas.json` (titles already translated at the website build); nothing is sent with it. Radio search runs in the app (direct to radio-browser.info); only the audio CDN stream flows through the speaker agent. |
| Desktop app | Station homepages, for stations you play or keep on a key | The head of a station's homepage, to find the large icon the station declares (tried before any other logo on a key or a Recently-played entry, never for search or browse results). A plain page request to the station's own public homepage host; nothing else is sent. |
| Desktop app webview | `icons.duckduckgo.com` | Only a radio station's own domain, to fetch its logo when the station ships no usable artwork. No user data, no account, no identifier. When DuckDuckGo also has nothing, a local letter monogram is drawn with no network call. Google's favicon service was deliberately not used. |
| Phone remote, via the speaker agent | The station homepage's declared icon (for the stations on your keys only) and `icons.duckduckgo.com` (through the speaker's `/art` proxy); the station's own logo host and homepage `/favicon.ico` (from the phone's browser) | Only a radio station's own public domain, to show the same key logo the desktop app shows. The DuckDuckGo request is made by the speaker, which turns DuckDuckGo's grey "no icon" answer into a miss. LAN hosts are never looked up: IP addresses, single-label names and `.local`/home-network names stay off the request. No user data, no account, no identifier. |
| Speaker (agent) | `github.com` (STR's releases, and the file host GitHub redirects to) | The phone page open on a speaker asks that speaker to look for a newer STR: by itself at most once a day per phone, and when More is opened or a check is tapped. "Update all speakers" has each speaker look for itself. The speaker reads two small public files (`update.json` and its signature); an update you start also downloads the agent and the Spotify engine. Plain file requests: no account, no device ID; GitHub sees your home's public IP address, as with any download. A speaker whose page nobody opens does not ask. The page shows a newer version only for the speaker it is open on. Details: [`SELF-UPDATE.md`](./SELF-UPDATE.md). |
| Website (`st-reborn.de`) | GoatCounter | Privacy-friendly, cookieless page analytics: no cookies, no cross-site tracking, the visitor IP is not stored. |

Bose's software update endpoint (`worldwide.bose.com`) is **not**
redirected. It is left at real DNS, where it still resolves and its server
answers `404` (recorded from a Lifestyle 650 console in December 2026,
#2091), so a request to it gets nothing usable, the same benign failure the
post-cloud box already tolerates.

Bose's statistics server (`events.api.bosecm.com`) is redirected to loopback
**on `sm2` speakers only** (`cmd/agent/statshost.go`), where marge answers
its posts with a `200` and throws them away. The name no longer resolves, and
on one SoundTouch 20 the firmware's lookups for it grew to over a thousand a
minute, until the household's DNS server refused the speaker's radio stations
as well (#2781). On `scm` speakers, and on a module type STR does not know,
the name stays at real DNS: STR used to send both names to `0.0.0.0`
everywhere, and an `scm` SoundTouch 20 then lost its Wi-Fi. The explanation at
the time was that the refused connection made NetManager's connectivity probe
re-associate, which is fatal on the ethernet-only path that persists no Wi-Fi
profile (#302). The module type is kept in
`/mnt/nv/streborn/module-type.txt`, so from the second boot on the entry is
set as soon as marge's TLS listener answers. The `stats_server` diagnostic
section shows the module type, whether the redirect is on and how many posts
came in.

**Lifestyle console experiment (#2091, ended).** A Lifestyle console draws
its TV page with a second computer behind the SoundTouch module, joined to it
by a USB network (`usb0`) on which the module's own dnsmasq answers the
console's name lookups, and has shown "Loading" since the Bose cloud went
dark. STR tried to stand in for the cloud on that side. A passive recorder on
`usb0` showed the console asking for `streaming.bose.com`,
`content.api.bose.io`, `streamingoauth.bose.com`, `worldwide.bose.com` and
`downloads.bose.com` and reaching the real cloud (`401` / `404`). With the
first three names pointed at STR on that link (v1.20.3, v1.20.4) the console
completed the TLS handshake and hung up within a third of a second, without a
request, every time; against the real cloud (the v1.20.5 measurement round)
it sends its requests. The console only accepts Bose's own certificate, so
STR cannot answer in the cloud's place there.

The agent therefore leaves the console's connections alone: none of its
names is redirected, dnsmasq is never signalled, and nothing records the
link's packets. The `console_tls` diagnostic section reports the experiment
as ended (`cmd/agent/consolecloud.go`), and `internal_link.console_traffic`
says the recorder is off, so a bundle from a console speaker tells why. The
`internal_link` section itself (links, connections, listeners, read from
`/proc` when a diagnostic is taken) stays.

The firmware's Alexa client (`/opt/Bose/IoT`) is redirected to loopback:
`voice.api.bose.io` (Bose's gateway still answers its registration with a
404) and the AWS IoT broker it connects to about once a minute when it holds
a certificate from before the shutdown. Alexa on SoundTouch is gone, so this
only stops the speaker's identity from leaving the house; the client fails
locally and backs off. NetManager's connectivity probe does not use these
hosts.

## Storage layout on the speaker

Four areas, and the difference between them matters: **rootfs is UBIFS
mounted read-only and is never remounted writable**, `/mnt/nv` is the
read-write NAND that survives both a reboot and a Bose factory reset,
`/tmp` and `/dev/shm` are RAM, and the stick is FAT32 and optional after
the install. NAND is roughly **31 MB in total and shared with the Bose
firmware**, which is why so much of the agent goes out of its way not to
write. See [View 2](#view-2-the-operating-system-on-the-speaker) for the
picture.

### NAND, outside STR's own folder

```
/mnt/nv/rc.local                    THE entry point: Bose init execs it.
                                    Written by the installer, refreshed from
                                    the stick at boot, and repaired by the
                                    agent itself when it differs from the
                                    copy embedded in the binary.
/mnt/nv/OverrideSdkPrivateCfg.xml   firmware-owned; STR heals the cloud host
                                    in it at install and at every boot. It
                                    OVERRIDES the read-only rootfs copy at
                                    /opt/Bose/etc/SoundTouchSdkPrivateCfg.xml,
                                    which is why the cloud host can be repaired
                                    without ever remounting the rootfs. On a box
                                    that has no override file, the repair builds
                                    one from the box's own config (see below).
/mnt/nv/*SdkPrivateCfg.xml*.oct-backup
                                    OpenCloudTouch's backup of the SDK config it
                                    replaced, i.e. the box's PRE-MOD config. The
                                    filename varies (a measured ST30 carries
                                    SoundTouchSdkPrivateCfg.xml.oct-backup), so
                                    it is matched by pattern; it is also the best
                                    template for the repair, so it is deleted
                                    only AFTER the cloud host is stock again.
/mnt/nv/hosts_backup                OpenCloudTouch's copy of the pristine
                                    /etc/hosts. Corroborating marker only: it
                                    never raises the warning on its own, because
                                    a marker that turns out to be Bose-native
                                    pins a banner nobody can clear (v0.9.6).
/mnt/nv/BoseApp-Persistence/        firmware-owned. STR rewrites only the
                                    priority attributes in NetworkProfiles.xml
                                    (and AirplayConfiguration.xml on BCO)
/mnt/nv/BoseLog/                    firmware-owned; STR trims files over 1 MiB
                                    to a 256 KiB tail, never deletes them
```

### NAND, STR's own folder

```
/mnt/nv/streborn/             persistent across reboots and Bose factory reset
  run-override.sh             NAND copy that takes priority over the stick's run.sh
  bin/streborn-armv7l         agent binary; replaced by an OTA and then verified
                              on flash (sync + drop_caches + re-read)
  bin/go-librespot            Spotify Connect engine; from the stick or pushed
                              over HTTP by the desktop app, and re-pushed after
                              the agent drops it to make room for an update
  lib/                        str-shim.so + SoftwareUpdate-real backup + SU-wrapper.sh
                              (chipset-whitelist shim; skipped on all catalogued chassis)
  ca/                         STR's local TLS CA + server cert. Generated once, with a
                              fixed validity window, because the box has no clock battery
                              and reads 2015 at boot; reused from then on.
  presets.json (+ .bak)       preset store; same schema as /media/sda1/presets.json
  zones.json                  multiroom group membership (auto-reformed after reboot)
  webhooks.json               webhook trigger config
  group-keys.json             saved groups bound to a remote's thumbs keys
  recent.json                 recently played, capped at 30, written at most every 90 s
  last-play.json              what to resume, and the resume guard
  peers.json                  sticky speaker roster for the on-box picker (see flow 8)
  foreign-presets.json        presets the box holds that STR did not write
  marge-group.json, deviceid  the group document marge serves, and the confirmed box id
  box-snapshot.json           one-shot capture of the box's pre-takeover presets
  preinstall-presets.xml,     the box's /presets and /sources as the install read
  preinstall-sources.xml      them before STR, written once by the desktop app;
                              the agent seeds the snapshot, reflect-sources and
                              foreign-presets.json from them at start (#2124)
  deezer-login.json           the speaker's own Deezer login from Sources.xml,
                              mode 0600, handed back to the speaker only
  mediaservers.json           DLNA servers turned into native box sources
  wlan-creds, wlan-target     SSID and passphrase, IN THE CLEAR, mode 0600
  wpa_supplicant.conf.bak     rollback copy, on NAND because /etc is read-only
  region.txt                  ISO country code from the setup wizard
  module-type.txt             the firmware's moduleType (sm2, scm), read once from /info;
                              decides about the statistics server redirect (#2781)
  name.txt                    pending box name; deleted by the agent after it applies
  version.txt                 installed agent version
  agent.log (+ .1)            NAND mirror of the log, capped at 256 KiB
  boot.log, setup.log, run.out, previous.log
                              boot timeline and script output; each trimmed to a
                              64 KiB tail at every boot
  logs/                       agent-crash.log (written ONLY when the agent exits),
                              agent-unstable.txt, selfheal-count
  state/                      only the manual kill switch state/shim-disable
  sp-cache/                   go-librespot config.yml + zeroconf credentials.json,
                              plus stream-headers.ogg (one cached Ogg header set so a
                              cold Spotify recall does not flash "service unavailable").
                              No audio is cached here.
  sp-accounts/                per-account Spotify credential copies for multi-account recall
  <flag files>                one-line markers: ota-reboot, play-mode,
                              resume-on-power-on, enable-ssh, devtools, and about
                              fifteen more. Some the agent writes, some are support knobs.
  resume-after-update         written by an agent update that restarts a PLAYING speaker
                              (which play, at which volume, when); the restarted agent
                              plays it again once and removes the file. Ignored when
                              older than 15 minutes.
```

Every one of those JSON files is written through `internal/atomicfile`:
data fsync, rename, directory fsync. That exists because presets and
`last-play.json` came back **zero bytes** after an overnight standby power
cut.

### RAM, and the two bind mounts

```
/tmp/streborn-agent.log       the LIVE log. On tmpfs on purpose, so continuous
                              operation does not wear the flash.
/tmp/hosts.live               bind-mounted over /etc/hosts: this is how
                              streaming.bose.com becomes 127.0.0.1 without
                              ever editing the read-only rootfs
/tmp/streborn-resolv.conf     bind-mounted over /etc/resolv.conf when the box
                              came up with no usable nameserver
/tmp/streborn-agent-heartbeat.json, per-boot guard flags, trust-store overlays
/dev/shm/streborn-ota.stage   OTA staging when NAND cannot hold two agent copies
/dev/shm/streborn-rescue/streborn-armv7l
                              the staged agent, moved here and run from RAM when
                              that swap could not write it to NAND; it retries
                              the write once and blocks its own reboots until
                              the NAND copy verifies (internal/webui/ota_rescue.go)
```

Held in memory only, never on disk: the marge stub responses, the box
write ledger, the box key trace, the stream proxy buffers, and the clock.

### The stick

`/media/sda1/` is the stick mount. The stick is not required after the
first boot, and its contents are the install-time configuration plus the
binaries. It is **not** strictly read-only afterwards: the box appends to
`setup.log` on it, stamps `version.txt`, and refreshes the agent binary
there after an OTA so a later stick boot does not roll the box back. The
preset store is deliberately never written to the stick, because FAT32
writes on these boxes throw I/O errors; `presets.json` is migrated off it
once and lives on NAND from then on.

## Storage on the PC (desktop app)

The desktop app keeps its own per-speaker records under the OS
user-config dir (`%AppData%\ST Reborn`, `~/Library/Application
Support/ST Reborn`, `~/.config/ST Reborn`): `known-speakers.json`
(last-seen hosts for the cold-start direct probe, with name and model so
a speaker that does not answer after a start is listed as offline:
`desktop-app/discovery_remembered.go`), `update-intent.json`
(what each speaker should be running, so an interrupted update is
finished), `stereo-pair-names.json` (display names keyed on the pair's
member deviceIDs), `app-state.json` (one-way flags, including the
per-box `str.worldMapProvisioned.<deviceID|host>`), plus the webview's
`localStorage` (`cachedBoxes`, `lastBoxDeviceID`, `warnDismiss:*`,
`otaStuck:*`, the same world-map flags). Removing STR from a speaker
(Settings > Remove STR) purges every one of those records for that
speaker, in memory and on disk, so it comes back as a plain installable
speaker with nothing cached against it: `desktop-app/uninstall_purge.go`
(`purgeSpeakerState`) on the Go side, `frontend/src/speakerPurge.js`
(`purgeSpeakerLocalState`) in the webview. Kept on purpose: the history
files `ota-history.log` and `str.log`, the DLNA server lists, user
backups, the copies of a speaker's Bose settings from before its first
install (`bose-backups/`, `desktop-app/bose_backup.go`), favourites and preferences. Known gap: records that live off
this PC are not touched. The removed speaker stays in its former peers'
sticky roster (`/api/peers/seed` is additive; each agent ages it out on
its own) and remains a remembered member of a permanent group on its
master until that group is edited.

## Where to look in the code

| You want to... | Read this |
|---|---|
| ...trace a hardware button press end to end | `internal/boxws/boxws.go`, then `internal/upnp/upnp.go` |
| ...understand the marge cloud emulation | `internal/marge/` (`routes.go` for the route table, `responses.go` + `templates.go` for the stub bodies, `group.go` for multiroom, `spy.go` for the spy log); check the spy log on `:9080/__spy/log` (same handler on the marge TLS port; the BMX stub on `:8081` serves `/healthz` only) |
| ...see how presets are stored | `internal/presets/presets.go` |
| ...follow a Spotify recall (play, shuffle, multi-account, Ogg serve) | `internal/spotify/` (`manager.go` supervision, `recall.go` play/shuffle, `accounts.go` multi-account, `serve.go` + `ogg.go` the stream); the recall hook is in `cmd/agent/wshandler.go` (`playSpotifyPreset`, `verifySpotifyPlaying`), the app-side recall in `internal/webui/playback.go` and `recall_verify.go` |
| ...trace the radio stream proxy + ICY title | `internal/streamproxy/streamproxy.go` (HLS conversion: `hls.go` + `mpegts.go`) |
| ...follow the desktop-app boot | `desktop-app/main.go`, then `desktop-app/frontend/src/main.js` |
| ...inspect the stick boot sequence | `usb-stick/rc.local`, `usb-stick/run.sh`, `usb-stick/install.sh` |
| ...understand discovery semantics | `discovery/` (top level so Wails can import it) |
| ...follow the app-side radio search | `desktop-app/radio.go` -> `radiobrowser/` |
| ...browse the DLNA library | `dlna/dlna.go`, App methods in `desktop-app/app_library.go` |
| ...trace multiroom zones | `internal/zones/zones.go`, `/api/box/zone` in `internal/webui` |
| ...check the release pipeline | `.github/workflows/release.yml`, `Makefile` (`wails-build`, `agent-embed`) |

## What this document is not

- Not a replacement for `CLAUDE.md`, which is the operating manual
  for working on the repo.
- Not the threat model. That lives in
  [`THREAT-MODEL.md`](./THREAT-MODEL.md).
- Not the user-facing pitch. That lives on
  [st-reborn.de](https://st-reborn.de) and in
  [`README.md`](../README.md).

## Trademark and scope notice

STR is an independent open source project. **Bose** and **SoundTouch**
are registered trademarks of Bose Corporation. STR is **not affiliated
with, endorsed by, sponsored by, or otherwise connected to** Bose
Corporation. References to Bose, SoundTouch, the speaker firmware, or
specific Bose internal endpoints in this document are made nominally
to describe interoperability between STR and the user's already
owned hardware after Bose discontinued its SoundTouch cloud service
in February 2026. No Bose firmware code, binaries, or other Bose
copyrighted material is included or distributed by this project.
Reverse engineering for interoperability is permitted under EU
Directive 2009/24/EC, Article 6, and comparable provisions in other
jurisdictions. See [`README.md`](../README.md) for the full
disclaimer.
