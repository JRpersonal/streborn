# Automating STR from scripts and AI agents

Looking for what STR can do in a smart home? Start with
[SMART-HOME.md](SMART-HOME.md).

This page comes in two parts. First, installing and updating STR itself
without the app's window, with `strctl`, starting from a computer that has
nothing installed yet:
[From zero: one block per system](#from-zero-one-block-per-system).
Second, making a speaker play an audio URL from a script (for example an MP3
a home-automation script serves on the LAN) and using the remote's keys as
triggers, without the Bose cloud. That second part is the reference behind
questions like "how do I trigger a sound on the speaker from my raspberrymatic
/ Home Assistant / shell script":
[Triggering audio playback from a script](#triggering-audio-playback-from-a-script).

## Install and update STR from a script or an AI agent (strctl)

`strctl` is the desktop app's install, update and firmware buttons as a
command-line tool. It is the app's own Go package built with `-tags strctl`,
so it does exactly what the buttons do, without a window. It is meant for AI
agents (Claude, Codex and others, see [`AGENTS.md`](../AGENTS.md)) and for
scripts.

### Where it comes from

| System | How | Where `strctl` ends up |
|---|---|---|
| Windows | `winget install JRpersonal.strctl`, or `strctl-windows-amd64.exe` from the [latest release](https://github.com/JRpersonal/streborn/releases/latest), signed like the app | winget: on the PATH, in winget's package folder; the download: wherever you save it |
| macOS | `brew install --cask jrpersonal/tap/st-reborn` | on the PATH; the binary is `ST Reborn.app/Contents/MacOS/strctl`, signed and notarized with the app |
| Linux | `STR-Linux-x64.deb` / `.rpm` (or arm64) from the latest release | `/usr/bin/strctl` |
| Linux, tool only | `strctl-linux-amd64`, `strctl-linux-arm64` or, for a 32-bit Raspberry Pi, `strctl-linux-armv6` from the latest release ([which one](#linux-the-tool-on-its-own)) | wherever you save it; no WebKitGTK needed |

Every file is in `SHA256SUMS` and the release's Sigstore provenance (see the
Verify section on [st-reborn.de](https://st-reborn.de)).

**First start.** strctl finds speakers by mDNS and a sweep of the local
network. On Windows the firewall may ask once whether `strctl` may use private
networks: allow it (Windows Security > Firewall & network protection > Allow an
app through firewall > strctl, tick "Private"). On macOS the Local Network
permission belongs to the program that starts strctl (Terminal, iTerm, your
agent's app): if `strctl discover` finds nothing, open System Settings >
Privacy & Security > Local Network and switch that program on.

### From zero: one block per system

strctl ships with ST Reborn v1.21.0 and later. Should a package source
still offer an older version, the block installs the app, says that strctl
was not found, and opens the app.

Each block sets up one computer and the speakers in its network from
nothing: it installs the app (and strctl), lists the speakers, shows the
install plan, asks for your yes, installs STR, and opens the app, where you
manage the speakers from then on. Paste the whole block at once; nothing in
it needs editing.

**Read the plan before you answer `y`.** The plan step lists every speaker
the install will touch (`install`), the ones that already run STR (`ok`), and
the ones that need you first (`person`). Answer `y` only when every speaker
under `install` is yours: in a shared network (flat share, office) the plan
can list other people's speakers. Then answer `n` and install yours one by
one with `strctl install --only <name or IP>` (see [The order](#the-order)).
When there is nothing to install, the block asks nothing and goes on to
the app.

**Windows** (PowerShell; winget comes with Windows 10 and 11). winget installs
the app (`JRpersonal.STReborn`) and strctl (`JRpersonal.strctl`) as two
packages. winget publishes a new version hours to days after the release, so
when `strctl` is not on the PATH after the install, the block downloads
`strctl-windows-amd64.exe` into
`%LOCALAPPDATA%\Programs\strctl` and checks it against the release's
`SHA256SUMS` before it runs:

```powershell
& {
  $ErrorActionPreference = 'Stop'
  $ProgressPreference = 'SilentlyContinue'
  winget install --id JRpersonal.STReborn --exact --silent --accept-source-agreements --accept-package-agreements
  winget install --id JRpersonal.strctl --exact --silent --accept-source-agreements --accept-package-agreements | Out-Null
  $env:Path = [Environment]::GetEnvironmentVariable('Path', 'User') + ';' + [Environment]::GetEnvironmentVariable('Path', 'Machine')
  $found = Get-Command strctl -ErrorAction SilentlyContinue
  if ($found) { $strctl = $found.Source }
  else {
    $base = 'https://github.com/JRpersonal/streborn/releases/latest/download'
    $dir = Join-Path $env:LOCALAPPDATA 'Programs\strctl'
    $strctl = Join-Path $dir 'strctl.exe'
    New-Item -ItemType Directory -Force $dir | Out-Null
    try { Invoke-WebRequest "$base/strctl-windows-amd64.exe" -OutFile $strctl -UseBasicParsing }
    catch {
      Write-Host 'strctl was not found, so the block stops here. The app is installed; set up your speakers there.'
      Start-Process streborn
      return
    }
    Invoke-WebRequest "$base/SHA256SUMS" -OutFile "$dir\SHA256SUMS" -UseBasicParsing
    $want = ((Get-Content "$dir\SHA256SUMS") -match '\sstrctl-windows-amd64\.exe$' -split '\s+')[0]
    if (-not $want -or (Get-FileHash $strctl -Algorithm SHA256).Hash -ne $want) {
      Remove-Item $strctl
      Write-Host 'Stopped: strctl does not match SHA256SUMS. Nothing was changed on any speaker.'
      return
    }
  }
  & $strctl discover
  $id = & $strctl plan install --print-plan-id
  if ($id -and (Read-Host 'Install STR on the speakers listed above? (y/n)') -eq 'y') {
    & $strctl install --yes --plan-id $id
  }
  & $strctl status
  Start-Process streborn
}
```

winget installs the commands `streborn` and `strctl`, which a PowerShell
window opened before the install does not know yet, so the block reloads the
PATH right after winget. Later, start the app from the Start menu
(ST Reborn) or with `streborn`. When the firewall asks whether `strctl` may
use private networks, allow it.

**macOS** (Terminal; needs [Homebrew](https://brew.sh)). The cask puts
`strctl` on the PATH:

```sh
(
  brew install --cask jrpersonal/tap/st-reborn ||
    { echo "Stopped: the app could not be installed. Nothing was changed on any speaker."; exit 1; }
  command -v strctl >/dev/null 2>&1 ||
    { echo "strctl was not found, so the block stops here. The app is installed; set up your speakers there."; open -a "ST Reborn"; exit 0; }
  strctl discover
  id=$(strctl plan install --print-plan-id)
  if [ -n "$id" ]; then
    printf 'Install STR on the speakers listed above? (y/n) '
    read -r ok
    case "$ok" in y|Y) strctl install --yes --plan-id "$id" ;; esac
  fi
  strctl status
  open -a "ST Reborn"
)
```

When macOS asks whether Terminal may find devices on the local network,
allow it. If `strctl discover` listed nothing, switch Terminal on under
System Settings > Privacy & Security > Local Network and paste the block
again.

**Linux, Debian, Ubuntu, Mint, Raspberry Pi OS (64-bit)** (bash). The `.deb`
is checked against `SHA256SUMS` before apt installs it; `strctl` lands in
`/usr/bin`:

```sh
(
  cd "$(mktemp -d)" || exit 1
  arch=$(dpkg --print-architecture); [ "$arch" = arm64 ] || arch=x64
  pkg=STR-Linux-$arch.deb
  base=https://github.com/JRpersonal/streborn/releases/latest/download
  curl -fsSLO "$base/$pkg" && curl -fsSLO "$base/SHA256SUMS" &&
    sha256sum --check --ignore-missing SHA256SUMS &&
    sudo apt install -y "./$pkg" ||
    { echo "Stopped: download, checksum or install failed. Nothing was changed on any speaker."; exit 1; }
  command -v strctl >/dev/null 2>&1 ||
    { echo "strctl was not found, so the block stops here. The app is installed; set up your speakers there."; nohup st-reborn >/dev/null 2>&1 & exit 0; }
  strctl discover
  id=$(strctl plan install --print-plan-id)
  if [ -n "$id" ]; then
    printf 'Install STR on the speakers listed above? (y/n) '
    read -r ok
    case "$ok" in y|Y) strctl install --yes --plan-id "$id" ;; esac
  fi
  strctl status
  nohup st-reborn >/dev/null 2>&1 &
)
```

**Linux, Fedora, openSUSE** (bash). The same with the `.rpm`, through dnf
or, where there is no dnf, zypper (the package carries no GPG signature;
the SHA256 check covers it):

```sh
(
  cd "$(mktemp -d)" || exit 1
  arch=$(uname -m); [ "$arch" = aarch64 ] && arch=arm64 || arch=x64
  pkg=STR-Linux-$arch.rpm
  if command -v dnf >/dev/null 2>&1; then inst="dnf install -y"; else inst="zypper --non-interactive install --allow-unsigned-rpm"; fi
  base=https://github.com/JRpersonal/streborn/releases/latest/download
  curl -fsSLO "$base/$pkg" && curl -fsSLO "$base/SHA256SUMS" &&
    sha256sum --check --ignore-missing SHA256SUMS &&
    sudo $inst "./$pkg" ||
    { echo "Stopped: download, checksum or install failed. Nothing was changed on any speaker."; exit 1; }
  command -v strctl >/dev/null 2>&1 ||
    { echo "strctl was not found, so the block stops here. The app is installed; set up your speakers there."; nohup st-reborn >/dev/null 2>&1 & exit 0; }
  strctl discover
  id=$(strctl plan install --print-plan-id)
  if [ -n "$id" ]; then
    printf 'Install STR on the speakers listed above? (y/n) '
    read -r ok
    case "$ok" in y|Y) strctl install --yes --plan-id "$id" ;; esac
  fi
  strctl status
  nohup st-reborn >/dev/null 2>&1 &
)
```

On Linux the app later starts from the applications menu (ST Reborn) or
with `st-reborn`.

#### Linux, the tool on its own

For a computer without a desktop, and for every Raspberry Pi with a 32-bit
system (there is no app for those, only `strctl`). The file goes by what
`uname -m` prints:

| `uname -m` | File |
|---|---|
| `x86_64` | `strctl-linux-amd64` |
| `aarch64` | `strctl-linux-arm64` |
| `armv7l` (Pi 2 and newer, 32-bit system) | `strctl-linux-armv6` |
| `armv6l` (Pi 1, Zero, Zero W) | `strctl-linux-armv6` |

A 32-bit Raspberry Pi OS can run on a 64-bit kernel and then reports `aarch64`
as well. `getconf LONG_BIT` prints `32` there (and `dpkg --print-architecture`
prints `armhf`): take `strctl-linux-armv6`. That file is part of every release
after v1.26.3.

This block picks the file, checks it against `SHA256SUMS`, saves it as
`strctl` in the current folder and lists the speakers. It installs nothing:

```sh
(
  case "$(uname -m)" in
    x86_64) arch=amd64 ;;
    aarch64) arch=arm64; [ "$(getconf LONG_BIT)" = 32 ] && arch=armv6 ;;
    armv6l|armv7l|armv8l) arch=armv6 ;;
    *) echo "Stopped: there is no strctl for $(uname -m)."; exit 1 ;;
  esac
  file=strctl-linux-$arch
  base=https://github.com/JRpersonal/streborn/releases/latest/download
  tmp=$(mktemp -d) || exit 1
  curl -fsSL -o "$tmp/$file" "$base/$file" && curl -fsSL -o "$tmp/SHA256SUMS" "$base/SHA256SUMS" &&
    (cd "$tmp" && sha256sum --check --ignore-missing SHA256SUMS) &&
    install -m 755 "$tmp/$file" ./strctl ||
    { echo "Stopped: download or checksum failed. Nothing was changed on any speaker."; exit 1; }
  ./strctl discover
)
```

Go on with [The order](#the-order), with `./strctl` in place of `strctl`.

**What you see.** `discover` lists each speaker with its address, name,
model and `stock` or `STR <version>`. The plan follows, then the question.
After your `y` every speaker gets a few progress lines and needs a few
minutes; the run ends with one line per speaker (`done`, `failed`,
`needsPerson`, `waiting`). `status` shows each speaker on STR with its
Spotify engine, and the app window opens with your speakers in it.

If a speaker ignores the restart, strctl asks on stderr, with `--json` too,
to unplug it for about 10 seconds and waits two to three minutes for that. Do
it while strctl keeps running; the install then goes on. `strctl mcp` cannot
ask in the middle of a run.

**When strctl stops for you.** A `person` line in the plan or a
`needsPerson` / `waiting` line after the install carries one sentence that
says exactly what to do (unplug a speaker for ten seconds, update its Bose
firmware first, set it up with the Bose SoundTouch app). Do that, then paste
the same block again: speakers that already run STR show as `ok` and are left
alone. What each exit code means: [Exit codes](#exit-codes); the steps you
may meet: [Steps only a person can do](#steps-only-a-person-can-do).

### The order

```sh
strctl discover                     # which speakers are there
strctl plan install                 # what an install would do; changes nothing
# show the plan to the speakers' owner, wait for their yes
strctl install --yes --plan-id 3f9c2a7b1d0e4c55
strctl status                       # every speaker on STR, Spotify present
```

A script keeps the id with `id=$(strctl plan install --print-plan-id)`
(the plan itself still shows on the terminal) and passes `--plan-id "$id"`.

Later: `strctl plan update`, then `strctl update --yes --plan-id ...`.

### Commands

| Command | Does |
|---|---|
| `discover` | Lists the SoundTouch speakers in this computer's networks: stock or STR, model, version. |
| `status` | `discover` plus what each speaker runs: STR version, Spotify engine, health, free storage; Bose firmware for a stock speaker. |
| `plan install\|update\|firmware` | What the command would do. Never changes anything. |
| `install` | Installs STR on every stock speaker of the plan, one after the other, and waits until each answers on the new agent with its Spotify engine. |
| `update` | Updates every STR speaker that is behind, and puts the Spotify engine back on a current one that lost it. The same batch as "Update all speakers" in the app: all speakers restart together, music stops. |
| `firmware` | Updates the Bose firmware, one speaker at a time, stopping at the first failure. Needs `--yes --firmware`. |
| `diag` | Saves the same diagnostic file as "Save diagnostic logs" in the app (`--out <file>`). |
| `version` | strctl's version and build stamp. |
| `mcp` | Runs as an MCP server on stdio, see below. |

`install`, `update` and `firmware` only show their plan unless `--yes` is
given.

| Flag | Meaning |
|---|---|
| `--json` | JSON output. The default when stdout is not a terminal, so agents and pipes always get JSON. |
| `--only <name or IP>` | Act on this speaker only. Repeatable. |
| `--yes` | Carry the plan out. |
| `--plan-id <id>` | With `--yes`: refuse unless the plan is still exactly the one with this id (the speakers or their state changed). |
| `--print-plan-id` | With a plan (`plan ...`, or `install` / `update` / `firmware` without `--yes`): the plan goes to stderr for the person to read, and stdout carries only its id, or nothing when there is nothing to carry out. For `id=$(strctl plan install --print-plan-id)` in any shell, no JSON parser needed. |
| `--firmware` | Confirms a firmware update, together with `--yes`. |
| `--timeout <duration>` | Discovery time, default `8s`. |
| `--out <file>` | Where `diag` writes the zip. |
| `-v` | Log to stderr as well. strctl always logs to `strctl.log` beside the app's log. |

### What a plan looks like

```json
{
  "action": "install",
  "version": "v1.21.0",
  "planId": "3f9c2a7b1d0e4c55",
  "targets": [
    { "host": "192.0.2.10", "name": "Kitchen", "model": "SoundTouch 10", "str": false,
      "do": "install", "firmware": "27.0.6" }
  ],
  "current": [
    { "host": "192.0.2.11", "name": "Living room", "model": "SoundTouch 30", "str": true, "version": "v1.21.0" }
  ],
  "excluded": [
    { "host": "198.51.100.5", "name": "Office", "str": false, "reason": "not in this computer's network" }
  ],
  "needsPerson": [
    { "host": "192.0.2.12", "name": "Bedroom", "str": false, "needsPerson": true,
      "say": "Bedroom has Bose firmware 9.0.41, too old to install STR over the network. Run \"strctl plan firmware --only 192.0.2.12\" to update it first, or follow https://github.com/JRpersonal/streborn/blob/main/docs/FIRMWARE-UPDATE.md." }
  ],
  "applied": false,
  "hint": "Show this plan to the speakers' owner. To carry it out: strctl install --yes"
}
```

`do` is `install`, `update`, `engine` (already current, only the Spotify
engine is missing and gets put back) or `firmware` (then `steps` lists the
firmware files, oldest first).

### What a run answers

```json
{
  "action": "install",
  "version": "v1.21.0",
  "planId": "3f9c2a7b1d0e4c55",
  "applied": true,
  "results": [
    { "host": "192.0.2.10", "name": "Kitchen", "str": false, "do": "install",
      "status": "done", "spotify": "present", "after": "v1.21.0" },
    { "host": "192.0.2.12", "name": "Bedroom", "str": false, "do": "install",
      "status": "needsPerson", "needsPerson": true,
      "say": "Bedroom has Bose firmware 9.0.41, too old to install STR over the network. ..." }
  ],
  "exitCode": 3
}
```

`status` per speaker is `done`, `failed` (with `detail`), `busy` (the app or
another strctl is writing to that speaker right now), `needsPerson` or
`waiting` (installed, the speaker has not come back yet).

### Exit codes

| Code | Meaning |
|---|---|
| 0 | Everything planned, or everything done. |
| 1 | A failure that is none of the below (see `detail`). |
| 2 | Wrong command or flags. |
| 3 | Partial: some speakers done, others not. |
| 4 | Busy: the app or another strctl is writing to the speaker. Wait and run again. |
| 5 | A person has to do something first (see `say`). |
| 6 | Refused or nothing allowed: every selected speaker was excluded, `--plan-id` no longer matches, or `firmware --yes` without `--firmware`. |

### Steps only a person can do

strctl stops for that speaker, gives the exact sentence in `say`, and goes on
with the next one. The ones you will meet:

- a speaker that hung in its restart: unplug it for ten seconds, plug it back
  in, wait two or three minutes, then check with `strctl status --only <ip>`;
- Bose firmware too old for the network install: `strctl plan firmware`, or
  the [firmware guide](FIRMWARE-UPDATE.md);
- a speaker not set up on the home Wi-Fi: the Bose SoundTouch app first;
- a firmware step that needs a USB stick, or a model whose network firmware
  update is untested (SoundTouch 300, SA-5, Wireless Link Adapter): the
  firmware guide.

### Rules for agents

- Only the person's own speakers. In a shared network the plan can list other
  people's speakers; narrow with `--only`.
- Show the plan before every `--yes`, and pass `--plan-id`.
- Firmware only on the person's explicit request. Never tell anyone to unplug
  a speaker while its firmware updates.
- Pass `say` sentences on word for word.
- No Wi-Fi setup and no SSH: strctl has neither, on purpose.

### MCP

`strctl mcp` serves the Model Context Protocol on stdio. Add it to your client
as a local (stdio) server with the command `strctl` and the argument `mcp`.

| Tool | Arguments | Notes |
|---|---|---|
| `discover` | `only` | read-only |
| `status` | `only` | read-only |
| `plan` | `action` (`install`, `update`, `firmware`), `only` | returns the plan and a `plan_token`, valid ten minutes |
| `install` | `plan_token` | |
| `update` | `plan_token` | |
| `firmware` | `plan_token`, `confirm_firmware: true` | |
| `diag` | `only`, `out` | |

A write tool refuses a token that is unknown, used, expired, made for another
action, or whose plan no longer matches the speakers. Results carry the same
JSON as the command line, with `exitCode`.

### What strctl installs

strctl carries no speaker software. It downloads the agent and the Spotify
engine of **its own release** and installs them only when they match the
release's `update.json`, whose Ed25519 signature the speakers' own
self-update trusts, and its `SHA256SUMS`. An strctl of v1.21.0 installs the
v1.21.0 agent; to get a newer one, update strctl (the app) first.

## Triggering audio playback from a script

Replace `192.0.2.66` with your speaker's IP in every example.

## TL;DR

- The native Bose notification endpoint (`POST :8090/speaker`) is **dead** since
  the cloud shutdown: it needs a Bose-issued `app_key` validated against the
  offline cloud and now answers `Error value="403" ... unsupported device` on
  every model. Do not use it.
- The cloud-free way to play a URL is **UPnP AVTransport** on
  `POST :8091/AVTransport/Control`. This is the path STR uses internally, and it
  works the same on SoundTouch 10, 20, 30 and Portable.
- If STR is installed, the simplest trigger is STR's own HTTP API, which wraps
  that UPnP path with the metadata and HTTP handling the speaker needs.

## Option A: via STR's API (simplest, if STR is installed)

STR's API answers on `:17008` on some speakers and on `:8888` on others,
depending on the chassis. Try `:17008` first, then `:8888`, and keep the one
where `GET /api/agent/version` answers with a `version` in its body (see
"Which port" in [`CONTROL-API.md`](CONTROL-API.md#which-port)). The examples use
`:17008`.

Play any URL directly (one request):

```sh
curl -s -X POST http://192.0.2.66:17008/api/play \
  -H 'Content-Type: application/json' \
  -d '{"url":"http://192.0.2.10/sound.mp3","title":"Sound"}'
```

Or, in the desktop app, use **Speaker settings -> Play a custom URL from a
preset** (one of the advanced options under the "Playground" badge) to put the
URL on a preset key. Pressing that key (on the
speaker or in the app) plays it, and a script can trigger the same preset with:

```sh
curl -s -X POST http://192.0.2.66:17008/api/play/3   # preset slot 3
```

STR adds the DIDL metadata and passes HTTPS streams on as HTTP (see the
caveats below), so this is the most robust trigger.

## Option B: directly via UPnP (no STR)

Two SOAP requests to `:8091/AVTransport/Control`: set the URI, then play. The
`CurrentURIMetaData` DIDL-Lite block is **required** — the SoundTouch returns
HTTP 500 if it is empty (verified live on a Portable). Title and class can be
generic; the `<res>` URL must match `CurrentURI`.

```sh
SPEAKER=192.0.2.66
URL=http://192.0.2.10/sound.mp3

# 1) Set the URI (with DIDL-Lite metadata)
curl -s "http://$SPEAKER:8091/AVTransport/Control" \
  -H 'Content-Type: text/xml; charset="utf-8"' \
  -H 'SOAPACTION: "urn:schemas-upnp-org:service:AVTransport:1#SetAVTransportURI"' \
  -d '<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><u:SetAVTransportURI xmlns:u="urn:schemas-upnp-org:service:AVTransport:1"><InstanceID>0</InstanceID><CurrentURI>'"$URL"'</CurrentURI><CurrentURIMetaData>&lt;DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/"&gt;&lt;item id="0" parentID="-1" restricted="1"&gt;&lt;dc:title&gt;Sound&lt;/dc:title&gt;&lt;upnp:class&gt;object.item.audioItem.musicTrack&lt;/upnp:class&gt;&lt;res protocolInfo="http-get:*:audio/mpeg:*"&gt;'"$URL"'&lt;/res&gt;&lt;/item&gt;&lt;/DIDL-Lite&gt;</CurrentURIMetaData></u:SetAVTransportURI></s:Body></s:Envelope>'

# 2) Play
curl -s "http://$SPEAKER:8091/AVTransport/Control" \
  -H 'Content-Type: text/xml; charset="utf-8"' \
  -H 'SOAPACTION: "urn:schemas-upnp-org:service:AVTransport:1#Play"' \
  -d '<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><u:Play xmlns:u="urn:schemas-upnp-org:service:AVTransport:1"><InstanceID>0</InstanceID><Speed>1</Speed></u:Play></s:Body></s:Envelope>'
```

`Stop`, `Pause` are the same shape with the matching SOAPACTION.

### Caveats (apply to both options)

- **HTTP only.** The SoundTouch UPnP renderer rejects HTTPS streams (TLS / cert
  issues, often SOAP 402). For a raw UPnP push, serve the file over plain `http://`.
  STR's `/api/play` takes `https` too: the agent fetches the stream and hands it to
  the speaker as `http`.
- **DIDL metadata required** for the raw UPnP push (empty -> HTTP 500).
- **Replaces the current source, no auto-resume.** UPnP playback takes over the
  speaker and does not return to the previous station afterwards. The old
  interrupt-and-resume behaviour belonged to the `:8090/speaker` notification
  endpoint, which is dead. For a resume-aware alternative, STR ships a separate
  announcement path (`POST /api/announce`) that remembers what plays and the
  volume, plays the clip and then restores both. With `"group":true` it plays on
  the whole group. See [`docs/announce-tts.md`](announce-tts.md).
- **State.** A raw UPnP push is most reliable when the speaker is idle /
  `INVALID_SOURCE`; from some active sources the firmware can ignore it. STR
  handles the wake/state itself.

## Remote and top-panel keys as triggers (webhooks)

A key on the remote or on top of the speaker can fire an outgoing trigger:
an HTTP webhook, a UDP packet, or a Wake-on-LAN magic packet. With the
[Home Assistant integration](HOME-ASSISTANT.md) you do not set these up by hand: it
links the keys you pick and never overwrites a webhook of your own. The app's
settings view configures them per key; the agent keeps the config on the
speaker (`/mnt/nv/streborn/webhooks.json`), so it keeps working without the
app. Each trigger fires at most once per 2 s.

Trigger ids, as stored in that file under `buttons`:

| Id | Key | Fires on |
|---|---|---|
| `thumbsUp`, `thumbsDown` | Thumbs up / Thumbs down on the remote | the press, additional only |
| `prev`, `next` | Back / Forward on the remote | the press, additional only (also during playback, next to the skip) |
| `playPause` | Play/Pause on the remote | the press, additional only |
| `preset1` .. `preset6` | Preset keys (remote and top panel) | the speaker's preset selection; "replace" mode withholds STR's playback. In that mode the trigger waits until the speaker has given up its own start of the key (about a second when it is on, up to 5 s out of standby), so what it starts on the speaker is not stopped again. A double press that plays the key's second-row preset (slot `6+n`) fires the trigger once, for the first press; the second row has no triggers of its own. A key with no station on its single press still fires (STR keeps a placeholder on it so the speaker reports the press) |
| `aux` | AUX (top panel) | the source change to AUX; not when AUX carries snooze (see "Snooze key") |
| `power` | Power | the standby transition |
| `thumb` (top-level field) | either thumbs key | fallback when the thumbs key has no trigger of its own |

Every entry can carry a `note`: the user's own words for what it does
("Turns the living-room lamp on"), at most 120 characters of plain text
(the agent turns line breaks into spaces and drops angle brackets). The
app lists every key with its note under the remote key map; without one it
names the Home Assistant integration's binding as such and otherwise shows
the target's host. A `PUT /api/webhooks` whose entry has no `note` field
keeps the note stored for that entry, so a client from before notes existed
does not wipe them; send `"note": ""` to clear one. Agents before notes
existed ignore the field.

### How the lower remote keys are told apart

The speaker's WebSocket bus (gabbo, `:8080`) reports Back, Forward, Thumbs up
and Thumbs down as one identical bare `<userActivityUpdate/>` frame, so that
bus cannot distinguish them. The firmware (BoseApp) does decode the key, and
it logs the result into the speaker's syslog, a RAM-only ring buffer
(`syslogd -C512`, nothing reaches NAND). The agent raises the two key
facilities over the TAP port (`loglevel IrDevice on 4`,
`loglevel ConsoleButtons on 4`, forgotten at reboot and re-sent on every
agent start, and again whenever a new `BoseApp[pid]` shows up in the ring
because the Bose software restarted under the running agent) and follows the ring with one `logread -f` child. Every press
and release then arrives as

```
[(tid):IrDevice:DEBUG]IR Key event: Key()=5, State()=0, Producer()=2
[(tid):ConsoleButtons:DEBUG]CONSOLE Key event: Key()=12, State()=1, Producer()=1
```

with `State` 0 = press, 1 = release and `Producer` 1 = top panel, 2 = IR
remote, 0 = a network client. The key numbers follow the firmware's
`KEY_VAL_*` enum: 0 PLAY, 1 PAUSE, 2 STOP, 3 PREV_TRACK, 4 NEXT_TRACK,
5 THUMBS_UP, 6 THUMBS_DOWN, 7 BOOKMARK, 8 POWER, 9 MUTE, 10 VOLUME_UP,
11 VOLUME_DOWN, 12 to 17 PRESET_1 to PRESET_6, 18 AUX_INPUT, 24 PLAY_PAUSE.
Measured on a Portable (taigan); an ST30 (mojo) lists the same facilities;
the sm2 chassis
(SoundTouch 10, rhino) stays silent on those two facilities but logs the
firmware's analytics line at its default level instead,
`buildJson(), like-pressed, THUMBS_UP, ir-remote`, once per press, which the
agent reads the same way (no release event there, so no hold timing).

The old bare-frame heuristic stays as the fallback for a speaker whose trace
is silent. The diagnostic bundle's `box_keys` section shows whether the trace
is live and the last presses the speaker decoded.

## Group keys (a saved group on a thumbs key)

A multiroom group can be saved as a template and put on the Thumbs up or
Thumbs down key of one speaker's remote (issue #863). One press forms the
group, the next press dissolves it. **Speakers > Groups** in the app is where
templates are saved and bound (the Multi-Room tab in the classic layout); the
remote key map under **Speakers > Keys and alarms** (Speaker settings in the
classic layout) marks a bound thumbs key with a "G".

**What is stored, and where.** A template is a name, the main speaker, the
members (deviceID + last known address) and the permanent flag. Templates and
the key bindings (`thumbsUp` / `thumbsDown` -> template name) live in
`/mnt/nv/streborn/group-keys.json` on the speaker whose remote is pressed,
because a remote press is only seen by the speaker it points at. The file is
written only when the app saves it (`PUT /api/groupkeys`, LAN only;
`GET /api/groupkeys` reads it back). A press writes nothing to NAND.

**Starting a saved group without the remote.** The Multi-room page and the
phone page start and stop each saved group with a tap, and so can your own
automation (LAN only):

- `GET /api/groupkeys?live=1` adds `live`, the names of the saved groups that
  play together right now. It asks every main speaker, so do not poll it.
- `POST /api/groupkeys/run` with `{"name":"Evening","action":"start"}` (or
  `"stop"`) answers `{"ok":true,"outcome":"formed"}`, or
  `{"ok":false,"error":"...","kind":"..."}`. Starting a group that already
  plays, or stopping one that does not, answers `unchanged`.
- `POST /api/groupkeys/autostart` with `{"name":"Evening","on":true}` makes the
  group its main speaker's permanent group: it forms whenever that speaker
  starts to play. A main speaker keeps one such group.

**What a press does.** The agent reads the main speaker's live zone from that
speaker's agent (`GET /api/box/zone`) and decides:

| Live state on the main speaker | Press |
|---|---|
| The template's group is live (same main speaker, every template member in the zone; extra members allowed) | dissolve it (`DELETE /api/box/zone`) |
| The other key's template is live on a different main speaker | dissolve that one there, then form this one |
| Anything else (standalone, or a different membership on the same main speaker) | form the template (`POST /api/box/zone`, same body the app sends) |

When the main speaker was idle before the form, the press also brings its
last station back (`POST /api/box/power {"on":true}`, the same power-on
resume the phone remote uses), so the press ends in music. A permanent
template's form is only stored while the main speaker is idle; that resume is
the play that makes the existing play-triggered re-form wire the zone and wake
the stored members.

The calls go to the main speaker's agent over the LAN (`:17008`, then
`:8888`, the roster's last known port first), or over loopback when the
speaker that saw the press is the main speaker itself. So a press on a member
speaker's remote works too: the member forwards the form or dissolve to the
main speaker's agent, the same call the app makes. The speakers are addressed
at the address the peer roster holds for their id, so a template survives a
DHCP renumbering; the stored address is only used when the roster has no entry
for the id, and never when the roster says another speaker sits there now
(then the press fails with "save the group again", and saving the template in
the app refreshes the addresses).

Dissolving goes through the same path as the app's Ungroup, so it also clears
the main speaker's stored permanent group; the template itself stays on the
remote's speaker, and the next press forms it again with its permanent flag.

**Rules.** A key carries one action: a thumbs key bound to a group does not
fire its webhook, and cannot carry the sleep timer or snooze (next sections). Presses that land while a form or dissolve for that key is
still running are ignored, and so is a second press within 3 s. The 2 s
webhook rule for the other keys stays as it is.

**Limits of the first cut.** No feedback layer: nothing is shown on the
display and nothing is spoken; the members joining or going quiet is the
confirmation. Members in standby are not woken by the form itself; the
existing play-triggered re-form wakes them once music starts on the main
speaker. A template names speakers by their id and last address; when the
main speaker cannot be reached, the press is logged (`group key: press
failed`, at most one WARN per minute per key) and nothing changes. The
diagnostic bundle's `group_keys` section shows the templates, the bindings,
the last action and the last error.

## Sleep timer key (a thumbs key steps the sleep timer)

Instead of a group, a thumbs key can carry the sleep timer. Set it in the
remote key map under **Speakers > Keys and alarms** (pick the key, then "Built-in action": "Sleep
timer on this key"); the key is then drawn with a small moon. Each press steps
the timer:

    not running -> 15 min -> 30 min -> 60 min -> off -> 15 min ...

The next step comes from what the running timer was ARMED with, not from the
time left: the smallest of 15, 30 and 60 that is longer, and past 60, off. A
timer the phone set to 45 minutes goes to 60, one set to 90 (or an alarm's
auto-off) goes off, and tapping through never repeats a step because a minute
passed.

**Fixed lengths (#1242).** For whoever always wants the same length, the
"Built-in action" also offers "Sleep timer 15 / 30 / 60 / 90 min" (`sleep15`,
`sleep30`, `sleep60`, `sleep90`). A press starts the timer for exactly that length; a
press while a timer started with that same length runs switches it off. A
timer of another length (the phone's, the stepping key's) is replaced. Same
group behaviour, notice and moon as the stepping key.

**What is stored, and where.** `/mnt/nv/streborn/key-actions.json` on the
speaker whose remote is pressed, `{"keys":{"thumbsUp":"sleep"}}`, written only
when the app saves it (`PUT /api/keyactions`, LAN only; `GET` reads it back).
The timer itself stays RAM-only, as before. A press writes nothing.

**Rules.** A thumbs key carries ONE of: a group, a key action (the sleep timer
or snooze), a webhook. Group and key action exclude each other:
`PUT /api/keyactions` refuses a key that carries a group, and
`PUT /api/groupkeys` refuses a key that carries a key action (both with 409
and the reason). Either wins over a webhook on the same key. Only the thumbs
keys can carry the sleep timer: back, forward and play/pause always run the
firmware's own reaction too, and so does AUX, which can therefore carry only
snooze (next section).

**What the speaker shows.** On a speaker with a panel STR draws on (ST20, ST30,
Portable; not the Wave, whose front is a segment display), a press shows SLEEP 15 / 30 / 60 MINUTES or SLEEP OFF; a newer
step replaces the one on screen at once. While a timer runs (set from the key,
the phone or an alarm), STR's own playback screen shows a moon and the minutes
left in its top line. That countdown costs no timer: the deadline is handed to
the display once and it redraws at each minute boundary. On other models the
key still steps the timer, without the picture.

**Groups.** The key always arms a group timer: in a group, the whole group goes
off. The speaker that armed it hands the countdown (and the notice of a press)
to every live member's agent (`POST /api/display/sleep
{"remainingSec":N,"notice":bool}`, LAN only, `0` clears it), so every member
with a display shows it too. That call only draws; the arming speaker still
switches the members off at the end. A member without STR, without a panel or
that missed the call still goes off with the group.

## Snooze key (a thumbs key or AUX snoozes a ringing alarm)

A thumbs key or the AUX key can snooze a ringing alarm (discussion #1415). Set
it in the same place as the sleep timer: the remote key map under
**Speakers > Keys and alarms**, pick the key, then "Built-in action": "Snooze a ringing alarm". The key is
then drawn with a small "Z". It is stored in the same
`/mnt/nv/streborn/key-actions.json`, as `"snooze"`
(`{"keys":{"aux":"snooze"}}`), and follows the same one-thing-per-key rules.
Whether an alarm can be snoozed at all is decided by this binding; how long it
stays quiet is set per alarm (see "Alarm clock").

**When does an alarm count as ringing.** From the moment its fire's preset
recall returned until the first of: Stop or Pause in the app or on the phone
page; the speaker going to standby (power key, standby, the alarm's own
switch-off); something else played through STR; its switch-off time passing
(two hours for an alarm without one); another alarm firing. While the speaker
is still waking up for the alarm, a press is ignored, so it cannot snooze a
preset that is still on its way.

**What a press does.** While an alarm rings: STR stops playback, the speaker
stays on and silent, and a speaker with a panel STR draws on shows SNOOZE and
the wake time. After the alarm's snooze time the same
preset plays again at the alarm's volume, through exactly the same path as a
normal fire (wake, level, recall, the 45 s retry). Snoozes are unlimited.
Some firmware drops STR's stream source to standby when it is stopped; a drop
to standby in the first ten seconds after the snooze's own stop therefore
does not count as the power key, and the alarm wakes the speaker at the end
of the snooze.
Power, Stop in the app or on the phone, playing something else (STR, a Bose
preset, Bluetooth) or deleting or disabling the alarm during the snooze ends
the alarm, and it does not ring again. A press on an alarm that is already
snoozed only shows the wake time again. Outside a ringing alarm a thumbs key
bound to snooze does nothing (it only logs the press).

**AUX.** STR sees an AUX press only as the speaker's switch to the AUX input,
so the firmware's own reaction always runs. During a ringing alarm that switch
is the silence a snooze needs, so STR sends no stop on top, and at the end of
the snooze the alarm comes back from AUX. Outside a ringing alarm a
snooze-bound AUX does nothing extra: it is the normal AUX input, and the `aux`
webhook does not fire (the key action wins). Any switch to AUX while an alarm
rings counts, including choosing AUX in an app. With nothing plugged into AUX
the firmware skips the empty input and lands on Bluetooth instead (measured on
a SoundTouch 10, 27.0.6), so a switch to Bluetooth counts as the AUX press too,
but only when the speaker reports a key press (the bare `userActivityUpdate`
frame, or the key trace) within two seconds of it; a phone connecting by
itself never snoozes. Where the key trace names `AUX_INPUT`, that counts as
well. The alarm comes back from AUX or Bluetooth at the end of the snooze,
unless a phone is actually streaming over Bluetooth by then.

**Switch-off.** An alarm's switch-off counts from its latest ring: the snooze
cancels the sleep timer that alarm armed (never one you set yourself since),
and the next ring arms it afresh. A 15-minute switch-off with a 15-minute
snooze would otherwise switch the speaker off in the middle of the snooze.

**Memory, groups, logs.** The snooze deadline is one timer in RAM; a press
writes nothing to NAND and `alarms.json` only changes when an editor saves.
An agent restart during a snooze loses it (the snooze log line says so). An
alarm wakes only its own speaker, and a snooze acts only on that speaker. The
agent logs every step (`snooze key pressed`, `alarm snoozed ... until`,
`alarm: snooze over, ringing again`, `alarm: snooze cancelled ... why`), and
`GET /api/alarms` reports a ringing or snoozed alarm in its status block
(`ring`).

## Shuffle and repeat keys (a thumbs key switches a Spotify playlist's mode)

A thumbs key can carry `shuffle` or `repeat` (#1679), set in the same place
("Spotify: shuffle on or off", "Spotify: repeat (off, playlist, song)") and
marked with a small "S" or "R". While a Spotify playlist plays (also paused),
`shuffle` flips go-librespot's shuffle and `repeat` steps it the Spotify app's
way: off -> the whole playlist (`repeat_context`) -> the one song
(`repeat_track`) -> off. Each press reads the state fresh from the engine, so
a change made in the Spotify app meanwhile is what the press moves on from. A
speaker with a panel shows SHUFFLE ON / OFF or REPEAT ALL / ONE / OFF. On any
other source the key does nothing (`shuffle key pressed, but no Spotify
playlist plays`). Nothing is stored: a Spotify preset's own shuffle and repeat
flags still apply on its next recall. Thumbs keys only, same one-thing-per-key
rules as the sleep timer.

The desktop app's player does the same step with the music folder's own
shuffle and repeat buttons while STR's Spotify plays (#2058), through
`POST /api/spotify/playmode` (CONTROL-API.md), without the panel notice. The
buttons show the engine's state from `/spotify/info` (`playModes`), read on
the now-playing refresh the app already makes; an agent without that field
gets no buttons.

## Thumbs up and thumbs down on a Spotify song (no setting)

A thumbs key that carries nothing (no group, no key action, no webhook of its
own and no shared thumbs webhook) has a default while STR's own Spotify is
what the speaker plays, also paused (discussion #1165):

- **Thumbs up** saves the current song to the Liked Songs of the account the
  engine is logged in with.
- **Thumbs down** removes the current song from that list. It only removes:
  it does not skip, Forward does that. A song that was not in the list is
  not an error.

Each key is judged on its own: a webhook on thumbs up leaves thumbs down its
default, and the other way round. A speaker with a panel shows LIKED or
REMOVED and the song's name; one without stays silent.

The last press wins. A second press of the same key on the same song inside
30 seconds writes nothing again, but the other key is never held back: up and
then down removes the song, down and then up saves it.

On top of the like, the song also lands in the saved songs (see "Saved
songs" below), as it does on every other source that names its song. STR
never consumes the keys: it reads the press from the key trace, so whatever
the firmware does with them on a source of its own still happens (Pandora's
own thumbs rating, for one).

Only a press the key trace named counts (see "How the lower remote keys are
told apart": `THUMBS_UP` is key 5, `THUMBS_DOWN` key 6). A speaker whose trace
is silent reports both thumbs keys as the same bare frame, and STR does not
guess there: a guess could remove a song on a thumbs up.

Field state (2026-11-18): thumbs up is confirmed on a Portable (taigan), from
the key to the song appearing in Liked Songs. Thumbs down follows the same
path with the documented key number and has not been pressed on a speaker
yet. For the SoundTouch 10 (sm2) only the thumbs up analytics line
(`like-pressed, THUMBS_UP`) was ever captured; the thumbs down line is
assumed to have the same shape (`<word>-pressed, THUMBS_DOWN, ir-remote`),
which is what the parser matches.

The agent log has one line per press: `thumbs up: saved the playing song to
Liked Songs` or `thumbs down: removed the playing song from Liked Songs` with
the track URI and name, or a WARN (`... the song was not saved to Liked
Songs`, `... was not removed from Liked Songs`) with a `reason`:
`engine-too-old` (the speaker's Spotify engine predates the library
functions, update it from the desktop app), `no-session`, `no-track`,
`not-a-song` (a podcast episode), `unauthorized-401`, `forbidden-403`,
`rate-limited-429`, `rejected-400`, `timeout` or `failed`. How the write
works is in [`docs/streaming/spotify.md`](streaming/spotify.md).

## Saved songs: thumbs up on every song (no setting)

Whatever plays, as long as the song is named, the thumbs keys keep it in the
household's list of saved songs (#2686): internet radio, the music library,
STR's Spotify, the speaker's own Spotify Connect entry, Pandora, iHeartRadio
and every other source that reports a title (Deezer, Amazon Music, SiriusXM,
Bluetooth or AirPlay with metadata). AUX and the TV input name no songs and
save nothing:

- **Thumbs up** saves the playing song: artist and title (split from the
  station's StreamTitle the same way the display does, with the per-station
  swap applied), the station or the folder, the speaker and the time. A
  library song also keeps its address, so the list can play it again. On
  STR's Spotify the song comes from the engine (the speaker's own
  now_playing names none there) and the playlist stands in for the station;
  on a service of the speaker's own, from its now_playing, with the station
  or playlist it names, else the service's name. A `<track>` that only
  repeats the station is no song.
- **Thumbs down** within 30 seconds takes the last save back, for a press
  that hit the wrong key. Later it does nothing outside Spotify.

Unlike the Spotify like, the save also runs on a key that carries a group, a
key action or a webhook: the binding runs as well, the way a preset key plays
and fires its webhook. On STR's Spotify a free key likes AND saves; the
panel then keeps the like's `LIKED` or `REMOVED`. A station that sends no
song (or only its own name or a placeholder) saves nothing; a speaker with a panel then shows `NO SONG
INFO`, and after a save `SAVED` with "Artist, Title", after an undo
`REMOVED`.

The list lives on every speaker (`/mnt/nv/streborn/saved-songs.json`, at most
1000 songs, written only when it changes) and is handed on to the other STR
speakers on every save; the desktop app merges the copies. The same song
saved twice on one day is one entry that moves to the top.

| Call | Does |
|---|---|
| `GET /api/saved-songs` | `{songs (newest first), removed, clearedAt, max, warnAt}` |
| `POST /api/saved-songs` with `{artist, title, station, source}` | saves one song (`source` is `radio`, `library` or the service as one lowercase word: `spotify`, `pandora`, `iheart`, ...) |
| `POST /api/saved-songs?current=1` | saves what plays now, from any source that names its song; `422 {"error":"no-song-info"}` when there is nothing to keep, `unsupported-source` on AUX or the TV input |
| `DELETE /api/saved-songs?id=<id>` | deletes one song |
| `DELETE /api/saved-songs?all=1` | deletes all |
| `PUT /api/saved-songs` with a whole list | merges it in (what the desktop app does) |

Changes are LAN-only. An agent that has this says `"savedSongs":"true"` in
`/api/agent/version`. The diagnostic file's `saved_songs` section lists the
recent thumbs presses with how they arrived (`trace` or `stats`) and what
became of them, and counts the bare gabbo frames the trace did not name.

## Back and Forward on the remote

The firmware cannot skip STR's stream itself; it reports the press
(`QPLAY_SKIP_*_FAILED` on gabbo, and `PREV_TRACK` / `NEXT_TRACK` in the key
trace) and STR answers it, depending on what plays:

- **A radio key (#1619):** Forward plays the next preset key that holds a
  radio station, Back the one before, over all twelve keys in slot order
  (1..6, then the second row, the same keys pressed twice), stepping over empty keys and keys
  with anything else, wrapping at the ends. The step is the app's own recall
  of that key. A press reported on both signals steps once (the two reports
  of one press are paired within 0.7 s). Only when the speaker is still on
  that key: on AUX, Bluetooth or another app's stream nothing happens.
- **A Spotify playlist (#1678):** Forward is the next song. Back goes to the
  song before while the room has heard less than ten seconds of the current
  one, and restarts it later. go-librespot's own rule (back only within 3 s)
  reads its own position, which runs about ten seconds of buffer ahead of
  the speaker, so on the remote it could only ever restart. STR subtracts
  the measured buffer lag (the newest `buffer lag measured` reading, else the
  10 s lead cap) and, to go back, seeks the engine to 0 before its prev. The
  Previous button in the desktop app and on the phone page does the same
  (#1797): read off the engine's position, Spotify's rule restarted the song
  there too.
- **The music library:** the next or previous song of the folder, as before.

## Alarm clock (a preset, but timed)

An alarm wakes the speaker at a set time on set weekdays and plays one of the
twelve STR presets (keys 1 to 6, pressed once or twice, slots 1-12). Set it in the desktop
app under **Speakers > Keys and alarms**, or from a phone in the speaker's own web
page (`http://<speaker>:17008/`, or `:8888`).

**Why it stores a preset and not a station.** The preset store already knows how
to play radio, Spotify and saved folders, and it heals its own records, so an
alarm that stored a URL would rot the moment you re-saved that preset. "Change
what wakes me up" is therefore "save a new preset 3", with nothing to edit on
the alarm itself.

**What is stored, and where.** An alarm is an id, an on/off flag, an hour and
minute, the weekdays it repeats on, the preset slot, and optionally a volume
(leave it empty to keep whatever level the speaker remembers). The document also
carries one IANA time zone for the speaker. It lives in
`/mnt/nv/streborn/alarms.json`, written only when an editor saves it
(`PUT /api/alarms`, LAN only; `GET /api/alarms` reads it back, with a status
block). The scheduler keeps what it has already fired in a **separate** file,
`/mnt/nv/streborn/alarms-state.json`, so a fire at 06:30 can never clobber an
edit made at 06:29:59.

**What a fire does.** Wake the speaker (`sys power` over the TAP CLI, with the
same self-wake grace the app's wake uses), set the alarm's level once the box
shows life, stop whatever station the firmware resumed on power-on, then recall
the preset through exactly the same path as the app's `POST /api/play/<slot>`.
If nothing is playing 45 seconds later it tries once more, and then stops: a
dead station at 06:30 leaves a log line, not a speaker re-pushing a dead URL
until somebody unplugs it.

**Stopping it.** The alarm is ordinary playback, so the Stop button in the app
or on the phone page, and the speaker's own power key, end it the way they end
anything else; the retry stands down when it sees one of those.

**Snoozing it.** Bind snooze to a thumbs key or to AUX in the app (see "Snooze
key" above) and a press while the alarm rings silences it for the alarm's
snooze time: 5, 9, 10 or 15 minutes, set per alarm in the phone page's alarm
editor. An alarm saved before snooze existed snoozes for 9. Unlimited snoozes;
Stop, power or playing something else ends the alarm. An alarm can also switch its speaker off by itself a set number of
minutes after it starts, so one nobody is home for does not play all day. That
arms the ordinary sleep timer, so it shows on the phone's sleep card as "Off in
45 min" and can be cancelled there. Leave it at "Never" and the alarm plays until
something stops it. The setting is per alarm, capped at twelve hours, and a new
alarm starts at an hour.

**One speaker, not the house.** An alarm wakes only the speaker it is set on,
even when that speaker belongs to a permanent group. Starting playback is
normally what tells STR to re-form a stored group, so the alarm suppresses that
for about ninety seconds around its own fire. The group itself is untouched: the
stored document is not read, written or dissolved, and the group forms as usual
on the next play. Two consequences worth knowing: a play *you* start inside the
same ninety seconds is not auto-formed either (it comes back on your next play,
or on the five-minute reconcile), and a group that is still live at 06:30 rather
than asleep will still hear the alarm, because STR is not the thing forming it.

**The clock is the part that can bite.** These speakers have no
battery-backed RTC, so after a power cut they boot reading the firmware's 2015
build epoch until something corrects them. The scheduler therefore refuses to
fire at all on a clock it does not trust. Once the clock IS repaired it is the
true time, so the only other rule is staleness: an alarm more than five minutes
late is skipped. A restart at 06:31 still wakes you, and so does a power cut
whose clock repair lands just after the alarm, which is the morning somebody
most wants waking. A box first plugged in at 09:00 stays quiet.
The phone card says so in as many words when the clock is not yet known.

An alarm you add, re-enable or move inside those five minutes after its own
time does not go off at once: the save counts as your answer to that one, and
its first fire is the next one.

The diagnostic bundle's `alarms` section shows the document, the resolved zone,
whether the clock is trusted, the next fire and the last one.

## The dead endpoint (for reference)

`POST :8090/speaker` was the documented notification API:

```xml
<play_info><app_key>...</app_key><url>...</url><service>NOTIFICATION</service>
<message>...</message><reason>...</reason><volume>30</volume></play_info>
```

It required a Bose-issued `app_key` validated server-side and now returns
`unsupported device` on all models. There is no cloud-free workaround for this
specific endpoint; use UPnP instead.

## Per-model notes

All four models (SoundTouch 10, 20, 30, Portable) expose the same `:8090` REST
API and `:8091` UPnP AVTransport renderer, so the recipes above are identical
across them. `:8090` and `:8091` are reachable in the home network on every
variant. A SoundTouch 10 accepts them only from its own subnet, so from another
VLAN use STR's API ([VLAN-SETUP.md](VLAN-SETUP.md)). STR's API answers on
`:17008` or on `:8888`, depending on the speaker
([which port](CONTROL-API.md#which-port)). The
`/speaker` notification endpoint is dead on all of them.

## Related community projects

These independent projects use the same `:8091` UPnP path cloud-free and are
useful references:

- gesellix/Bose-SoundTouch (Go, full local API + survival guide)
- thlucas1/bosesoundtouchapi (Python, REST + UPnP)
- fredgaiotti/bose-soundtouch (UPnP + a local HTTP proxy for HTTPS/token streams)
- thbaja/soundtouch-preset-bridge, sandervg/homeassistant-bose-soundtouch-bridge
