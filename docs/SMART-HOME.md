# STR in a smart home

What a SoundTouch speaker running STR can do together with Home Assistant,
Homey or your own scripts. The control stays inside your home network. No Bose
cloud and no STR account is involved.

## What you can do

| You want to | How | Guide |
|---|---|---|
| Use every speaker as a media player in Home Assistant | The STR integration, set up without YAML | [streborn-homeassistant](https://github.com/JRpersonal/streborn-homeassistant) |
| Speak an announcement and get the music back afterwards | Home Assistant's text to speech, or STR's own `POST /api/announce` | [announce-tts.md](announce-tts.md) |
| Speak on a whole group with one call | `POST /api/announce` with `"group":true` | [CONTROL-API.md](CONTROL-API.md#an-announcement-on-a-whole-group) |
| Let a key on the remote switch something | The key calls a webhook, sends a UDP packet or wakes a computer (Wake-on-LAN) | [AUTOMATION.md](AUTOMATION.md#remote-and-top-panel-keys-as-triggers-webhooks) |
| Start a Music Assistant playlist with a preset key | The integration takes the key over | [its README](https://github.com/JRpersonal/streborn-homeassistant#play-a-music-assistant-playlist-from-a-preset-key) |
| Form and dissolve groups | Join and Unjoin in Home Assistant, a thumbs key on the remote, or the API | [AUTOMATION.md](AUTOMATION.md#group-keys-a-saved-group-on-a-thumbs-key) |
| Wake up with a station, fall asleep with a timer | Alarms and sleep timer run on the speaker itself, without a hub | [alarms](CONTROL-API.md#alarm-clock), [sleep timer](CONTROL-API.md#sleep-timer) |
| Play music from your own server (NAS) | STR browses DLNA music servers | [CONTROL-API.md](CONTROL-API.md#music-library-and-a-usb-stick-in-the-speaker) |
| Put the preset keys into Apple Home | Home Assistant's HomeKit bridge | [HOME-ASSISTANT-RECIPES.md](HOME-ASSISTANT-RECIPES.md#4-presets-in-apple-home) |
| Control a speaker from an iPhone or Apple Watch | Apple Shortcuts calls STR's API | [CONTROL-API.md](CONTROL-API.md#apple-shortcuts-and-apple-watch) |
| Use Homey | [ST-Reborn Controller](https://homey.app/en-nl/app/nl.zlimm.streborn/), a community app by martijnhuiskens | [discussion #2650](https://github.com/JRpersonal/streborn/discussions/2650) |
| Show the preset keys on a wall display | [tessera-str-presets](https://github.com/andyrichter/tessera-str-presets), a community plugin by andyrichter for Tessera and Home Assistant | [discussion #2787](https://github.com/JRpersonal/streborn/discussions/2787) |
| Control the speakers by voice | Through a hub such as Home Assistant | [ALEXA.md](ALEXA.md) |
| Write your own script | STR's local HTTP API | [CONTROL-API.md](CONTROL-API.md) |
| Let a script or an AI agent install and update STR | `strctl` and its MCP server. They do not play music | [AUTOMATION.md](AUTOMATION.md#install-and-update-str-from-a-script-or-an-ai-agent-strctl) |

## Who calls whom

An arrow starts at the side that opens the connection.

```mermaid
flowchart LR
    P["Phone or computer"] -->|"controls"| S["Speakers with STR"]
    D["Washing machine, doorbell, sensors"] --> HA["Home Assistant,<br/>Homey or a script"]
    HA -->|"play, volume, groups,<br/>announcements"| S
    S -->|"key pressed on the remote,<br/>fetches the announcement"| HA
    HA --> L["Lights, sockets, other devices"]
```

Homey controls the speakers. Key presses go to any address you enter as a
webhook.

## Home Assistant

The integration is in the HACS store since 28 December 2026. Search for
"ST Reborn" in HACS, download it, restart Home Assistant and add it with the
address of one speaker. It finds the others by itself.

It gives you one media player per speaker with all twelve presets, the playing
station or song with its picture, volume, inputs, groups and announcements. The
keys you pick on the remote arrive in Home Assistant as events. Details are in
[HOME-ASSISTANT.md](HOME-ASSISTANT.md).

Planned, without a date: STR updates, alarms, the display and the standby
clock, the start volume and the sleep timer as entities
([issue #1](https://github.com/JRpersonal/streborn-homeassistant/issues/1)).

## Scenarios

All of these work today.

- **The washing machine is done.** A smart plug sees that the machine has
  stopped. Home Assistant says so on the kitchen speaker with its text to
  speech. Then the radio plays on.
- **The doorbell rings.** Home Assistant plays a short message on the speakers
  you choose. A speaker in standby wakes up for it and goes back to standby.
- **A weather warning in every room.** Home Assistant sees the warning and sends
  the announcement to all speakers. There is a
  [finished example](HOME-ASSISTANT-RECIPES.md#6-example-automation).
- **Lights from the remote.** Thumbs up on the Bose remote switches the living
  room light. The key reaches Home Assistant as an event of the integration.
- **One key, one playlist.** Preset 3 starts a Music Assistant playlist instead
  of a radio station. Music Assistant needs the speaker as one of its players.
- **Good morning.** An alarm on the speaker starts your station at half past six,
  quietly at first if you like. Home Assistant raises the blinds at the same
  time.
- **Everybody has left.** When the last phone leaves the house, Home Assistant
  switches all speakers off.
- **Music everywhere.** Thumbs up joins the speakers to a saved group, the next
  press dissolves it. This needs no hub. In Home Assistant, a button with Join
  and a preset does the same.

## Security

STR's API has no login. Every device in your home network can use it, so keep
the speakers in a network you trust and never forward their ports to the
internet. From outside, use a VPN.

For speakers in a network of their own, [VLAN-SETUP.md](VLAN-SETUP.md) shows the
rules. Two directions matter here:

- The hub has to reach the speakers on port 8888 or 17008, depending on the
  model.
- The speakers have to reach the hub for remote keys and for announcements whose
  sound file lies on the hub. For Home Assistant that is port 8123 unless you
  changed it.

An announcement given to STR as `text` is turned into speech by Google, so the
text leaves your home. With a voice that runs at home, such as Piper in Home
Assistant, it stays there. What is open and why is described in the
[threat model](THREAT-MODEL.md).

## What does not work

- The old Bose skill for Alexa. It needed the Bose cloud.
- Amazon Music and Apple Music directly on the speaker. Both work over Bluetooth
  from the phone.
- An announcement does not bring back AirPlay or music from the speaker's own
  Spotify entry. Radio, Spotify through STR, your own music, Bluetooth and AUX
  come back.
- An STR alarm rings on one speaker, not on a whole group.

The reasons are in [NOT-POSSIBLE.md](NOT-POSSIBLE.md) and
[announce-tts.md](announce-tts.md).

STR is an unofficial community project and not affiliated with Bose.
"SoundTouch" and "Bose" are registered trademarks of Bose Corporation.
