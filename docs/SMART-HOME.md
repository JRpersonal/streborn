# STR in a smart home

What a SoundTouch speaker running STR can do together with Home Assistant,
Homey or your own scripts. Everything works inside your home network. No Bose
cloud and no STR account is involved.

## What you can do

| You want to | How | Guide |
|---|---|---|
| Use every speaker as a media player in Home Assistant | The STR integration, set up without YAML | [streborn-homeassistant](https://github.com/JRpersonal/streborn-homeassistant) |
| Speak an announcement and get the music back afterwards | Home Assistant's text to speech, or STR's own `POST /api/announce` | [announce-tts.md](announce-tts.md) |
| Let a key on the remote switch something | The key calls a webhook, sends a UDP packet or wakes a computer | [AUTOMATION.md](AUTOMATION.md#remote-and-top-panel-keys-as-triggers-webhooks) |
| Start a Music Assistant playlist with a preset key | The integration takes the key over | [its README](https://github.com/JRpersonal/streborn-homeassistant#play-a-music-assistant-playlist-from-a-preset-key) |
| Form and dissolve groups | Join and Unjoin in Home Assistant | [streborn-homeassistant](https://github.com/JRpersonal/streborn-homeassistant) |
| Put the preset keys into Apple Home | Home Assistant's HomeKit bridge | [HOME-ASSISTANT-RECIPES.md](HOME-ASSISTANT-RECIPES.md#4-presets-in-apple-home) |
| Use Homey | [ST-Reborn Controller](https://homey.app/en-nl/app/nl.zlimm.streborn/), a community app by martijnhuiskens | [discussion #2650](https://github.com/JRpersonal/streborn/discussions/2650) |
| Control the speakers by voice | Through a hub such as Home Assistant | [ALEXA.md](ALEXA.md) |
| Write your own script | STR's local HTTP API | [CONTROL-API.md](CONTROL-API.md) |

## Home Assistant

The integration is in the HACS store since 28 December 2026. Search for
"ST Reborn" in HACS, download it, restart Home Assistant and add it with the
address of one speaker. It finds the others by itself.

It gives you one media player per speaker with all twelve presets, the playing
station or song with its picture, volume, inputs, groups and announcements. The
keys you pick on the remote arrive in Home Assistant as events.

Planned, without a date: STR updates, alarms, the display and the standby
clock, the start volume and the sleep timer as entities
([issue #1](https://github.com/JRpersonal/streborn-homeassistant/issues/1)).

```mermaid
flowchart LR
    P[Phone or computer] -->|controls| S[Speakers with STR]
    HA[Home Assistant or Homey] -->|play, volume, groups, announcements| S
    S -->|key pressed on the remote| HA
    HA --> L[Lights, sockets, other devices]
    D[Washing machine, doorbell, sensors] --> HA
```

## Scenarios

- **The washing machine is done.** A smart plug sees that the machine has
  stopped. Home Assistant says so on the kitchen speaker, then the radio plays on.
- **The doorbell rings.** Home Assistant plays a short spoken message on the
  speakers you choose.
- **Lights from the remote.** Thumbs up on the Bose remote switches the living
  room light. The key reaches Home Assistant as an event.
- **One key, one playlist.** Preset 3 starts a Music Assistant playlist instead
  of a radio station.
- **Good morning.** An automation raises the blinds, switches the speaker on with
  your station and turns the volume up step by step.
- **Everybody has left.** When the last phone leaves the house, Home Assistant
  switches all speakers off.
- **Music everywhere.** One button joins the speakers to a group and starts a
  preset, another one dissolves the group again.

## Security

STR's API has no login. Every device in your home network can use it, so keep
the speakers in a network you trust and never forward their ports to the
internet. From outside, use a VPN. To put the speakers in a network of their
own, see [VLAN-SETUP.md](VLAN-SETUP.md): Home Assistant has to reach the
speakers, and for the remote keys the speakers have to reach Home Assistant.
What is open and why is described in the [threat model](THREAT-MODEL.md).

STR is an unofficial community project and not affiliated with Bose.
