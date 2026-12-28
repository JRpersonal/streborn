# Raspberry Pi as a speaker

**Experimental.** Tested on a Raspberry Pi 5 so far. Internet radio works; Spotify and groups do not.

A Raspberry Pi can be an STR speaker of its own (discussion #1670). It shows up in the ST Reborn desktop app like any other STR speaker, and it plays through its own audio output. Connect the Pi's headphone jack or a USB sound card to the AUX input of a speaker, a soundbar or a home theater, and it works like a Bose Wireless Link Adapter: the app sends the station, the Pi plays it into the AUX input.

No Bose firmware and no stick agent are involved. The Pi runs one small daemon, `streborn-pi`, that answers the part of the agent HTTP API the app uses.

## What works

- The Pi appears in the ST Reborn app's speaker list on the same network (mDNS; the app can also add it by IP).
- Internet radio from the app's radio search, and direct stream URLs from the Library tab (single tracks).
- Presets 1-12 through the API. The app reads `piSpeaker` from `/api/agent/version` and hides the key controls for a Pi speaker (the Radio keys, the Save to key buttons and the Keys and alarms tab), because a Pi has no keys on its case.
- Pause, resume, stop, volume (0-100), mute, power (standby) and rename in the app.
- Recently played.
- The phone remote at `http://<pi-ip>:8888/`: the same page a SoundTouch speaker serves, with this Pi's name, now playing, volume, playback, radio search, the **SiriusXM** server folds (a stream server in the home network: the fold on Find and its address field under More, see [`STREAM-SOURCE.md`](STREAM-SOURCE.md)) and recently played. The Keys section, the Save to key buttons and the saved songs controls are hidden, because a Pi has no keys and keeps no saved songs. The software-update card (Spotify engine, app update) and the join/group controls are hidden too, because a Pi has no Spotify engine and takes no groups.
- The Pi's audio output: HDMI, the 3.5 mm headphone/AUX jack, a USB sound card, a Bluetooth speaker configured on the Pi's desktop, or a HiFiBerry and similar HATs (through ALSA).

## What does not work

- **Spotify.** It needs the go-librespot engine of the stick agent, and a Pi has no Spotify engine. The app offers no update or Spotify engine install for a Pi, the phone remote hides the software-update card and the engine button, and a Spotify preset or recall is refused with a clear message in the app.
- **Folder presets (Type "queue")** and native services (Pandora, iHeartRadio, Deezer).
- **Multiroom groups and stereo pairs.** A Pi is never grouped or paired with a SoundTouch: the app leaves it out of the group and stereo-pair lists, and the phone remote offers no join control for a Pi. The Pi announces `piSpeaker=true` over mDNS so peers can leave it out.
- **Alarms, sleep timer, webhooks and text-to-speech.**
- **Saved songs.** A Pi keeps no list of saved songs, and its phone remote hides the saved songs card and its Save song buttons.
- **Parts of the phone remote that need the stick agent:** favourites, alarms, the sleep timer, the diagnostic file and the library search answer with a refusal. The stream source folds (Find and More) work on a Pi too, because `streborn-pi` serves the same `/api/streamsource/` calls. The software-update card itself is hidden. The rest of the phone remote works.
- **Updating STR from the app.** The app shows no update button for a Pi and leaves it out of "Update all"; update on the Pi itself (see below).
- **Bose bass, balance and source switching.** The Pi has no AUX or Bluetooth input of its own; the audio goes *out* of the Pi. The app hides these controls or shows a short message.

Playback controls the Pi does not have (pause position with ffplay, seeking) are limited; see "Audio players" below.

## Requirements

- A Raspberry Pi with Raspberry Pi OS (64-bit recommended; 32-bit works with the `armv7l` build).
- A network connection (Ethernet or Wi-Fi) on the same network as the computer that runs the ST Reborn app.
- An audio output: HDMI, headphones/AUX cable to a speaker or amplifier, or a USB sound card.
- An audio player on the Pi. `mpv` is recommended:
  ```sh
  sudo apt install mpv
  ```
  `ffmpeg` (`ffplay`) also works as a fallback: `sudo apt install ffmpeg`.

## Build and copy to the Pi

On the computer that has this repository checked out:

```sh
make build-pi       # 64-bit Raspberry Pi OS (Pi 3, 4, 5, Zero 2 W) -> bin/streborn-pi-arm64
make build-pi-arm   # 32-bit Raspberry Pi OS                          -> bin/streborn-pi-armv7l
```

Every GitHub release also attaches both binaries as `streborn-pi-arm64` and `streborn-pi-armv7l`, with their hashes in `SHA256SUMS`.

Copy the binary to the Pi (replace `pi@raspberrypi` with your user and host name):

```sh
scp bin/streborn-pi-arm64 pi@raspberrypi:~/streborn-pi/
ssh pi@raspberrypi 'chmod +x ~/streborn-pi/streborn-pi-arm64'
```

## Try it first

On the Pi:

```sh
~/streborn-pi/streborn-pi-arm64 -name "Living Room Pi"
```

Open the ST Reborn app. The Pi appears in the speaker list as "Living Room Pi" with model "Raspberry Pi". Pick it, search for a radio station and press play. The log on the Pi shows each step.

Useful flags:

| Flag | Default | Meaning |
| --- | --- | --- |
| `-name` | the Pi's host name | Speaker name in the app. A rename in the app is saved and wins on the next start. |
| `-model` | `Raspberry Pi` | Model text shown in the app. |
| `-data-dir` | `~/.config/streborn-pi` | Holds `settings.json`, `presets.json` and `recent.json`. |
| `-listen` | `:8888` | Agent API address. Port 8888 is what the app expects. |
| `-box-listen` | `:8090` | Emulated Bose `/info` API the app reads. Set to `""` to disable. |
| `-mdns` | `true` | Announce the speaker on the LAN. `-mdns=false` for a dry run. |
| `-player` | `auto` | `auto`, `mpv`, `ffplay` or `none` (no sound, for a dry run). |
| `-audio-device` | system default | mpv audio output device, for example `alsa/hdmi` or `alsa/headphones`. |
| `-region` | unset | Two-letter country code for the app's radio search default, for example `DE`. |
| `-device-id` | from the first network adapter MAC | 12 hex characters. Stays the same for the life of the network adapter. |
| `-log-level` | `info` | `debug`, `info`, `warn` or `error`. |

## Audio output and AUX

The app's volume slider sets mpv's software volume. Set the Pi's own mixer once so the level is right at the cable:

```sh
alsamixer            # headphone jack: "Headphone"; HDMI: "HDMI"; USB card: its own card
```

or, for the headphone jack with ALSA:

```sh
amixer sset Headphone 80% unmute
```

On a Pi running the desktop audio stack (PipeWire/PulseAudio), list the outputs and pick the default:

```sh
pactl list short sinks
pactl set-default-sink alsa_output.platform-bcm2835_audio.analog-stereo
```

To pick a device for mpv only, list them and pass the name with `-audio-device`:

```sh
mpv --audio-device=help
~/streborn-pi/streborn-pi-arm64 -audio-device alsa/hdmi
```

For a speaker, soundbar or home theater: connect a 3.5 mm stereo cable from the Pi's headphone jack (or the line output of a USB sound card / HiFiBerry HAT) to the device's AUX input, select AUX on that device, and set its volume to a fixed level around 60-70 %. Then use the app's volume slider.

With `ffplay` instead of `mpv`, a volume or mute change restarts the stream with the new level. Pause stops the stream and Resume starts the station again from the beginning.

## Run it as a service (starts at boot)

A user service is enough; no root is needed and it can use the Pi's audio session. From the repository checkout, copy the unit to the Pi (or create the file by hand from `pi/streborn-pi.service`):

```sh
scp pi/streborn-pi.service pi@raspberrypi:~/.config/systemd/user/streborn-pi.service
```

Edit `ExecStart` in that file to match the binary path, name and flags you want. Then on the Pi:

```sh
loginctl enable-linger "$USER"
systemctl --user daemon-reload
systemctl --user enable --now streborn-pi
journalctl --user -u streborn-pi -f
```

`enable-linger` makes the user service start at boot without a login.

## Update STR on the Pi

There is no push update from the app. On the Pi:

```sh
cd ~/streborn-pi-src && git pull && make build-pi
cp bin/streborn-pi-arm64 ~/streborn-pi/
systemctl --user restart streborn-pi
```

(Or copy a newly built binary from your computer, as in "Build and copy to the Pi" above.)

## What the app sees

The daemon announces `_streborn._tcp` over mDNS (the same service the stick agent uses) and serves:

- The agent API the app needs on `:8888`:
  `/api/agent/version`, `/api/status` (now_playing XML), `/api/nowplaying` (JSON), `/api/position`,
  `POST /api/play`, `POST /api/play/{slot}`, `POST /api/pause|resume|stop`,
  `/api/presets` and `/api/presets/{slot}`, `POST /api/box/preset-move`,
  `/api/box/settings`, `/api/box/volume`, `/api/box/mute`, `/api/box/name`, `/api/box/source`, `/api/box/power`, `/api/box/wake`,
  `/api/box/levels`, `/api/box/balance`, `/api/box/zone`, `/api/box/bass`,
  `/api/region`, `/api/recent`, `/api/stream/*`, `/api/queue`, `/api/debug/state`.
- Unknown `/api/` paths answer JSON 501 (not 404), because the app takes a 404 under `/api/` as "this is not an STR agent". `/api/agent/*` update endpoints answer 409 with the instruction to update on the Pi.
- A small emulation of the Bose `:8090` API (`/info`, `/now_playing`, `/sources`, `/volume`), which the app uses to read the speaker's name and device ID.
- The phone remote at `http://<pi-ip>:8888/` (the ordinary ST Reborn phone page, with no keys), its PWA manifest, icons and share buttons. The emulated `:8090` API serves a small status page at its root.

Both ports are LAN-only and direct-only: requests from outside the home network, requests carrying reverse-proxy headers (`X-Forwarded-For`, `Forwarded` and similar), and state-changing browser requests from another website are refused. Stream URLs go through an SSRF-guarded loopback proxy, so loopback, link-local and cloud-metadata targets are refused while internet and private LAN radio sources work. The API has no password; keep these ports on a trusted home network and do not forward them to the internet.

## Troubleshooting

- **The Pi does not appear in the app.** Check that the Pi and the computer are on the same network (not a guest Wi-Fi or a VLAN that isolates clients), that port 8888/tcp is not blocked (`sudo ufw allow 8888/tcp` if a firewall is on), and that UDP 5353 (mDNS) is allowed. As a fallback, add the Pi by its IP address in the app. `-mdns=true` is the default.
- **The app shows the Pi, but nothing is heard.** Check the log on the Pi (`journalctl --user -u streborn-pi -f`). Test mpv directly: `mpv https://<station-url>`. Set the ALSA mixer level (`alsamixer`, press `M` to unmute, arrow keys, `Esc`). With `-audio-device alsa/hdmi` the sound goes to HDMI; without it mpv picks the system default.
- **The speaker was found, then vanished.** A 404 under `/api/` makes the app think the speaker is not an STR agent; this daemon never answers 404 for `/api/` paths. Check for a second web server on port 8888 on the Pi.
- **"no audio player found"** at start: install `mpv` (`sudo apt install mpv`) or use `-player none` for a dry run.
- **The name changed in the app, then came back.** The name is stored in `settings.json` in the data directory. A `-name` flag is used only on the very first start, before any rename is saved.

## Development

- `internal/pispeaker`: speaker state, the mpv/ffplay/silent players, the agent HTTP API, the emulated `:8090` API and the XML builders. The phone remote is the agent's own page (`internal/webui`), served through `webui.NewPhoneSite`; the page reads `piSpeaker` from `/api/agent/version` and hides the keys and saved songs controls (`html.pi-no-keys`). Tests run on any OS with `go test ./internal/pispeaker`.
- `cmd/pi`: flags, player selection, device ID, mDNS announcement and the two HTTP servers.
- Dry run without sound: `go run ./cmd/pi -player none -mdns=false -listen 127.0.0.1:18888 -box-listen 127.0.0.1:18090 -data-dir /tmp/streborn-pi-test`
