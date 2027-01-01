# Home Assistant and STR

Everything STR offers for a smart home, with scenarios, is in
[`SMART-HOME.md`](./SMART-HOME.md). This page is about Home Assistant.

## The STR integration

STR has its own Home Assistant integration:
[`JRpersonal/streborn-homeassistant`](https://github.com/JRpersonal/streborn-homeassistant).
It is in the HACS store since 28 December 2026.

1. Open HACS, search for "ST Reborn" and download it. If you once added the
   repository by hand, nothing changes for you.
2. Restart Home Assistant.
3. Open Settings, Devices and services, add "ST Reborn" and enter the address of
   one speaker. The other STR speakers are found from there.

Each speaker becomes a media player, without YAML:

- the twelve preset keys in the source list and the media browser, with their logos,
- the station, the song it sends, the cover, and for music the track and position,
- on and off, volume, mute, transport, and the speaker's own inputs,
- Home Assistant's Radio Browser, local media and any stream address, plus an
  action that adds a stream of your own to the STR favourites,
- text to speech announcements that give back what was playing,
- SoundTouch groups through Home Assistant's Join and Unjoin,
- the remote keys you pick as an event entity, for automations. A preset key can
  be handed over to Home Assistant completely, for example to start a Music
  Assistant playlist.

For the remote keys and for announcements the speakers have to reach Home
Assistant on its local address.

A playing speaker is read every five seconds. A speaker in standby is read once a
minute and nothing more, so the integration does not keep it awake.

Planned, without a date: STR updates, alarms, display and standby clock, start
volume and sleep timer as entities
([issue #1](https://github.com/JRpersonal/streborn-homeassistant/issues/1)).

## Without the integration

Everything below also works without it. The speaker keeps the two local
interfaces a home hub already speaks:

- the native Bose SoundTouch HTTP API on port **8090** (control), and
- the UPnP AV media renderer on port **8091** (audio in).

Both stay reachable in your home network on every model (SoundTouch 10, 20, 30
and Portable). A SoundTouch 10 accepts them only from its own network, so they do
not work from another VLAN ([`VLAN-SETUP.md`](./VLAN-SETUP.md)). STR's own API
does. What the Bose cloud shutdown broke for HA-side integrations was the
account and discovery layer, not this local control, and the local control is
exactly what STR restores.

### Control the speaker

Two more ways:

- **A local-API SoundTouch integration.** Home Assistant ships a Bose SoundTouch
  integration, and the community `soundtouchplus` component
  (`thlucas1/homeassistantcomponent_soundtouchplus`) extends it. Both talk to the
  speaker's own `:8090` API, which STR keeps alive, so they control an STR box
  for source, transport, volume and presets.
- **STR's own local REST API.** STR exposes a small HTTP API (`rest_command` in
  HA, or any script) for playback, volume, power, source and presets. The full
  endpoint list is in [`CONTROL-API.md`](./CONTROL-API.md).

The addresses a hub needs, and an Alexa or Google voice path on top, are in
[`ALEXA.md`](./ALEXA.md) (its "Home Assistant" section covers plain control too,
not only voice).

### Send audio, music or TTS to the speaker

The speaker's UPnP renderer on `:8091/AVTransport/Control` is the path STR itself
plays through. Home Assistant's **DLNA Digital Media Renderer** integration
points straight at it and can push an audio URL or a TTS announcement to the
speaker. The exact SOAP calls, the required DIDL-Lite metadata, STR's one-line
API for the same, and the caveats (HTTP only, no seek) are in
[`AUTOMATION.md`](./AUTOMATION.md).

The old Bose notification endpoint (`POST :8090/speaker`) is dead since the
shutdown; use the UPnP path above, or STR's announcement below, instead.

### Recipes for STR's own API

[`HOME-ASSISTANT-RECIPES.md`](./HOME-ASSISTANT-RECIPES.md) is a worked setup in
plain YAML: a sensor with every speaker's presets and what plays (from
`GET /api/nowplaying`), a preset dropdown per speaker, the presets as switches
in Apple Home, and spoken announcements with a local Piper voice that play one
speaker after the other. With the integration you need only some of it, the page
says which.

STR's API answers on `:17008` on some speakers and on `:8888` on others,
depending on the chassis. Try `:17008` first, then `:8888`, and keep the one
where `GET /api/agent/version` answers with a `version` in its body. Details in
[`CONTROL-API.md`](./CONTROL-API.md#which-port).

## The other direction: a speaker press driving Home Assistant

A remote-control key (Back, Forward, Thumbs up, Thumbs down, Play/Pause, each
its own trigger), the power button, a preset or an AUX change can fire an
outgoing HTTP webhook, a UDP packet, or Wake-on-LAN, so a button on the speaker
can trigger a Home Assistant scene. With the integration you pick the keys in its
settings (Configure) and get them as events. Without it, see the smart-home triggers in
[`AUTOMATION.md`](./AUTOMATION.md) and the app's automation settings.

## A note on certainty

These are the local surfaces and the integrations that target them; STR keeps
them working, and the recipes above are what STR uses internally. The STR
integration is tested on my own Home Assistant against my speakers. I have not
certified every Home Assistant integration version end to end, so if you wire up
`soundtouchplus`, the core SoundTouch integration or the DLNA renderer against an
STR box, please report what worked in a GitHub discussion. The same goes for the
YAML recipes: the STR endpoints behind them are tested, the Home Assistant side
may need a tweak for your version. Others are asking the
same thing, and confirmed setups make this page better for the next person.
