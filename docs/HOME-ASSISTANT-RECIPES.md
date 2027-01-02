# Home Assistant recipes for STR speakers

Copy-and-paste configuration for a Home Assistant (HA) instance that drives STR
speakers through STR's local REST API ([`CONTROL-API.md`](./CONTROL-API.md)).
Everything below is plain YAML plus two small Python scripts.

**Look at the STR integration first.** It is in the HACS store
([`HOME-ASSISTANT.md`](./HOME-ASSISTANT.md)) and replaces part of this page:

| Recipe | With the integration |
|---|---|
| 1. Speaker sensor, 2. Commands, 3. Preset dropdown | not needed: each speaker is a media player with its presets in the source list |
| 4. Presets in Apple Home | still useful for one switch per preset. It builds on 1 to 3 |
| 5. Announcements | Home Assistant's text to speech on the media player is enough for a simple message. The recipe adds quiet hours, a chime, clips rendered in advance and a whole group at once |
| 6. Example automation | works with the recipe from 5 |

The overview of everything for a smart home is [`SMART-HOME.md`](./SMART-HOME.md).

[`HOME-ASSISTANT.md`](./HOME-ASSISTANT.md) explains which local surfaces exist.
This page is the worked setup on top of it:

1. a sensor that knows every speaker, its presets and what is playing,
2. one dropdown per speaker to start a preset or switch the speaker off,
3. the same presets as switches in Apple Home (through HA's HomeKit Bridge),
4. spoken announcements that interrupt the music and resume it, with a voice
   that is generated locally, so no text leaves your network.

Tested with Home Assistant 2026.11 in Docker and STR 1.9.x on six speakers
(SoundTouch 10, 30 and Portable). Announcements were verified on a SoundTouch
Portable. Use STR 1.10.0 or newer on the speakers. The recipes still fall back to
a simpler behaviour on an older version.
Replace the example addresses `192.0.2.x` with your own.

## Before you start

- **Give every speaker a fixed IP address** in your router. The recipes address
  speakers by IP.
- **The API port differs per model.** On many speakers the firmware keeps
  `:8888` closed to the network, and STR makes the same API reachable on
  `:17008` instead (seen on SoundTouch 20, 30 and Portable); other speakers
  answer on `:8888` directly. Try `:17008` first, then `:8888`. The sensor
  script below does exactly that and remembers the port that answered, so
  nothing else has to care. Details in
  [`CONTROL-API.md`](./CONTROL-API.md#which-port).
- **Traffic flows both ways.** HA calls the speaker, and for an announcement the
  speaker's agent fetches the audio clip from HA. HA must therefore be reachable
  from the speaker's network over plain `http://` on its LAN address.
- **`command_line` and `rest_command` need one HA restart** the first time you
  add them. A YAML reload is not enough for a platform that was never loaded.

## 1. The speaker sensor

Save this as `/config/str_speakers.py` and enter your speakers. The keys
(`living_room`, ...) become the names used everywhere else, so keep them
lowercase without spaces.

```python
#!/usr/bin/env python3
"""State and presets of STR speakers for a Home Assistant command_line sensor.

Output: {"reachable": 2, "speakers": {"living_room": {"address": "ip:port",
         "playing": "Radio One", "presets": {"1": "Radio One", ...}}, ...}}
"playing" is "Off" (standby), the name of the playing preset, or "" (something else).
"""
import json
import re
import urllib.request

SPEAKERS = {
    "living_room": "192.0.2.21",
    "kitchen": "192.0.2.22",
}
PORTS = (17008, 8888)


def get(address, path):
    with urllib.request.urlopen("http://%s%s" % (address, path), timeout=3) as response:
        return response.read().decode("utf-8", "replace")


def speaker(ip):
    for port in PORTS:
        address = "%s:%d" % (ip, port)
        try:
            raw = json.loads(get(address, "/api/presets"))
        except Exception:
            continue
        if not isinstance(raw, list):
            continue
        presets = {str(p["slot"]): str(p.get("name") or "Preset %s" % p["slot"]).strip()
                   for p in sorted(raw, key=lambda p: p.get("slot", 0)) if p.get("slot")}
        playing = ""
        try:
            # JSON with the key that plays (agents newer than 1.9.2).
            now = json.loads(get(address, "/api/nowplaying"))
            if now.get("source") == "STANDBY":
                playing = "Off"
            elif str(now.get("presetSlot", "")) in presets:
                playing = presets[str(now["presetSlot"])]
        except Exception:
            # An older agent: read the speaker's XML and match the preset by name.
            try:
                status = get(address, "/api/status")
                source = re.search(r'<nowPlaying[^>]*source="([^"]*)"', status)
                name = re.search(r"<itemName>([^<]*)</itemName>", status)
                if source and source.group(1) == "STANDBY":
                    playing = "Off"
                elif name and name.group(1).strip() in presets.values():
                    playing = name.group(1).strip()
            except Exception:
                pass
        return {"address": address, "playing": playing, "presets": presets}
    return None


speakers = {}
for key, ip in SPEAKERS.items():
    data = speaker(ip)
    if data:
        speakers[key] = data
print(json.dumps({"reachable": len(speakers), "speakers": speakers}))
```

Notes on what it relies on:

- `GET /api/presets` returns a JSON list; each entry has `slot` (1-12; 7-12 are the keys
  1 to 6 pressed twice) and
  `name`. Empty slots are simply missing.
- `GET /api/nowplaying` returns what plays as JSON, among others `source`
  (`STANDBY` when the speaker is off), `title`, `artist` and `presetSlot`, the
  STR key that holds what plays. A field the speaker does not report is left
  out. An agent that has it reports `"nowPlayingJSON":"true"` in
  `GET /api/agent/version`.
- An older agent answers that call with the phone remote's HTML page, which is not JSON, and the script falls back to
  `GET /api/status`, the speaker's now-playing **XML**. It has no preset slot,
  so the playing preset is found by comparing `itemName` with the preset names,
  and two presets with the same name cannot be told apart.
- A speaker that does not answer is left out. The sensor state is the number of
  speakers that answered.

`configuration.yaml`:

```yaml
command_line:
  - sensor:
      name: STR speakers
      unique_id: str_speakers
      command: "python3 /config/str_speakers.py"
      scan_interval: 60
      command_timeout: 50
      value_template: "{{ value_json.reachable }}"
      json_attributes:
        - speakers
```

After the restart, `sensor.str_speakers` carries everything in its `speakers`
attribute.

## 2. Commands

`configuration.yaml`. `address` is the `ip:port` the sensor found.

```yaml
rest_command:
  str_play_preset:
    url: "http://{{ address }}/api/play/{{ slot }}"
    method: post
    timeout: 20
  str_power_off:
    url: "http://{{ address }}/api/box/power"
    method: post
    content_type: "application/json"
    payload: '{"on": false}'
    timeout: 20
  # The speaker fetches the clip itself, interrupts the music and resumes it.
  str_announce:
    url: "http://{{ address }}/api/announce"
    method: post
    content_type: "application/json"
    payload: >-
      {"url": {{ url | tojson }}, "volume": {{ volume | int }}}
    timeout: 30
```

Use `/api/play/<slot>` for presets, not `/api/box/presets/recall`: the latter
presses the hardware key and only reaches slots 1-6.

## 3. A preset dropdown per speaker

`scripts.yaml`:

```yaml
str_preset:
  alias: STR play preset
  description: Plays the preset with this name on a speaker; "Off" sends it to standby.
  mode: parallel
  fields:
    speaker:
      description: Key of the speaker, as in str_speakers.py
    name:
      description: Preset name as stored on the speaker, or Off
  sequence:
    - variables:
        data: "{{ (state_attr('sensor.str_speakers', 'speakers') or {}).get(speaker) or {} }}"
        slot: "{{ (data.get('presets') or {}).items() | selectattr(1, 'eq', name) | map(attribute=0) | first | default('') }}"
    - choose:
        - conditions: "{{ name == 'Off' and data.get('address') is not none }}"
          sequence:
            - action: rest_command.str_power_off
              data:
                address: "{{ data.address }}"
        - conditions: "{{ slot != '' }}"
          sequence:
            - action: rest_command.str_play_preset
              data:
                address: "{{ data.address }}"
                slot: "{{ slot }}"
    - delay: "00:00:04"
    - action: homeassistant.update_entity
      target:
        entity_id: sensor.str_speakers
```

`configuration.yaml`, one block per speaker (replace `living_room` four times):

```yaml
template:
  - select:
      - name: Music living room
        unique_id: music_living_room
        icon: mdi:radio
        state: >-
          {{ ((state_attr('sensor.str_speakers', 'speakers') or {}).get('living_room') or {}).get('playing') or 'Other' }}
        options: >-
          {{ ['Off'] + (((state_attr('sensor.str_speakers', 'speakers') or {}).get('living_room') or {}).get('presets') or {}).values() | list + ['Other'] }}
        availability: "{{ 'living_room' in (state_attr('sensor.str_speakers', 'speakers') or {}) }}"
        select_option:
          - action: script.str_preset
            data:
              speaker: living_room
              name: "{{ option }}"
```

The dropdown lists `Off`, the speaker's presets by name, and `Other` (shown
while Bluetooth, AUX, Spotify or anything that is not a preset plays; choosing
it does nothing). Renaming or moving a preset in STR shows up in HA within a
minute, without touching the configuration.

## 4. Presets in Apple Home

HA's **HomeKit Bridge** integration exposes a `select` entity as one accessory
with a switch per option. Add the `select.music_*` entities to the bridge
(Settings, Devices & services, HomeKit Bridge, Configure, include the entities)
and each speaker appears in Apple Home as a group of switches: one per preset,
plus `Off`. They work in scenes, automations and with Siri.

The bridge reads the option list only when it loads. Reload it when presets
change or a speaker comes back, otherwise Apple Home keeps the old switches:

```yaml
- id: str_homekit_refresh
  alias: "STR: refresh presets in Apple Home"
  mode: single
  max_exceeded: silent
  triggers:
    - trigger: state
      entity_id:
        - select.music_living_room
        - select.music_kitchen
      attribute: options
      for: "00:02:00"
    - trigger: state
      entity_id:
        - select.music_living_room
        - select.music_kitchen
      from: unavailable
      for: "00:02:00"
  actions:
    - action: homekit.reload
```

A speaker that was unreachable when the bridge loaded has no accessory until
this reload ran.

## 5. Announcements

`POST /api/announce` takes either `text` or `url`, plus an optional `volume`
(1-100):

| Field | Meaning |
|---|---|
| `text` + `lang` | STR turns the text into speech with Google Translate TTS. Needs no setup, but the text goes to Google and the voice is robotic. Practical limit about 200 characters. |
| `url` | Any audio file the speaker's agent can fetch (`http` or `https`, at most 8 MB). MP3 is best: STR then adds the silent lead-in that keeps the first word from being cut off. |
| `volume` | Volume for the clip. The previous volume is restored afterwards. |

The call answers as soon as the speaker's agent has fetched the clip, with
`{"ok":true,"queued":true,"bytes":N,"durationMs":N}`; it does not wait for the
clip to finish. `durationMs` is how long the clip plays, its short silent
lead-in included. It is missing when the length cannot be told (a clip that is
neither MP3 nor WAV, or STR older than 1.10.0). What was playing resumes afterwards,
and a speaker in standby is woken for the clip and sent back to standby.

The recipes here only use `url`, with speech generated inside your network.

### 5.1 A local voice: Piper

[Piper](https://github.com/rhasspy/piper) is a local neural text-to-speech
engine. On Home Assistant OS install the **Piper** add-on. With Docker, add the
container:

```yaml
services:
  piper:
    image: rhasspy/wyoming-piper:latest
    container_name: piper
    restart: unless-stopped
    command: --voice en_US-lessac-medium
    ports:
      - "127.0.0.1:10200:10200"   # use "10200:10200" if HA runs on another host
    volumes:
      - ./piper:/data
```

The voice model is downloaded on first start. Voices and samples:
<https://rhasspy.github.io/piper-samples/>. Then in HA add the **Wyoming
Protocol** integration with the host and port `10200`. It creates `tts.piper`.

Choosing the quality level matters on small hardware. Measured on an Intel
Celeron N3150 (a 2015 NAS CPU) with the German `thorsten` voice:

| Voice | Time to generate | For speech of |
|---|---|---|
| `medium` | 2.4 s | 3.7 s |
| `high` | 20 s | 4.2 s |

So run `medium` as the live voice and use `high` only for clips rendered in
advance (5.3).

### 5.2 Speak any text

HA can render a text to an MP3 and hand back its address. Create a long-lived
access token (your HA profile, Security) and store it in `secrets.yaml`:

```yaml
ha_api_bearer: "Bearer <your long-lived token>"
```

`configuration.yaml`, in the `rest_command:` block from step 2:

```yaml
  ha_tts_url:
    url: "http://localhost:8123/api/tts_get_url"
    method: post
    content_type: "application/json"
    headers:
      authorization: !secret ha_api_bearer
    payload: >-
      {"engine_id": "tts.piper", "message": {{ text | tojson }}, "options": {"preferred_format": "mp3"}}
    timeout: 60
```

The answer contains `path` (`/api/tts_proxy/<random>.mp3`) and `url`. The
script below builds the address from `path` and HA's LAN address, which works
even when HA's internal URL setting is empty or points at a name the speaker
cannot resolve.

`scripts.yaml` (replace `192.0.2.10:8123` with your HA's LAN address):

```yaml
announce:
  alias: Announce
  description: >-
    Speaks on STR speakers. Either a clip rendered in advance (field clip) or
    any text (field text, generated locally). Only between 7:00 and 22:00
    unless at_night is true.
  icon: mdi:bullhorn
  mode: queued
  max: 10
  fields:
    clip:
      description: Name of a prepared clip, e.g. dishwasher_done
    text:
      description: Free text, when there is no prepared clip
    parts:
      description: List of prepared clip names and free text, joined into one announcement (5.4)
    speakers:
      description: List of speaker keys
    volume:
      description: 1-100, default 30
    at_night:
      description: true = also between 22:00 and 7:00
  sequence:
    - condition: template
      value_template: "{{ at_night | default(false) or 7 <= now().hour < 22 }}"
    - choose:
        - conditions: "{{ (parts | default([]) | length) > 0 }}"
          sequence:
            - action: shell_command.announce_build
              data:
                parts: "{{ parts }}"
              response_variable: built
            - condition: template
              value_template: "{{ built.returncode == 0 and built.stdout.startswith('/local/') }}"
            - action: script.announce_play
              data:
                url: "http://192.0.2.10:8123{{ built.stdout | trim }}"
                speakers: "{{ speakers | default(['living_room']) }}"
                volume: "{{ volume | default(30) }}"
        - conditions: "{{ (clip | default('') | string | length) > 0 }}"
          sequence:
            - action: script.announce_play
              data:
                url: "http://192.0.2.10:8123/local/announcements/{{ clip }}.mp3"
                speakers: "{{ speakers | default(['living_room']) }}"
                volume: "{{ volume | default(30) }}"
        - conditions: "{{ (text | default('') | string | length) > 0 }}"
          sequence:
            - action: rest_command.ha_tts_url
              data:
                text: "{{ text }}"
              response_variable: answer
            - condition: template
              value_template: "{{ answer.status == 200 and answer.content.path is defined }}"
            - action: script.announce_play
              data:
                url: "http://192.0.2.10:8123{{ answer.content.path }}"
                speakers: "{{ speakers | default(['living_room']) }}"
                volume: "{{ volume | default(30) }}"

announce_play:
  alias: Announce (play clip)
  mode: queued
  max: 10
  fields:
    url:
      description: Address of the MP3, reachable from the speaker
    speakers:
      description: List of speaker keys
    volume:
      description: 1-100
  sequence:
    - repeat:
        for_each: "{{ speakers }}"
        sequence:
          - variables:
              address: "{{ ((state_attr('sensor.str_speakers', 'speakers') or {}).get(repeat.item) or {}).get('address') }}"
          - if:
              - condition: template
                value_template: "{{ address not in (none, '', 'None') }}"
            then:
              - action: rest_command.str_announce
                continue_on_error: true
                response_variable: answer
                data:
                  address: "{{ address }}"
                  url: "{{ url }}"
                  volume: "{{ volume }}"
              # Wait until this speaker is done before the next one starts:
              # the clip's length plus 2 s for the resume, 8 s when the answer
              # carries no durationMs, nothing when the call failed.
              - delay:
                  milliseconds: >-
                    {% if answer is defined and answer.status == 200 %}{{ ((answer.content.durationMs | default(8000)) | int) + 2000 }}{% else %}0{% endif %}
```

The speakers speak one after the other, each once the previous one is done, so
the same sentence does not overlap from two rooms. A speaker that is offline is
skipped without failing the script. Add your own
presence check to the first condition if announcements should stay silent while
nobody is home.

The `parts` branch needs the `shell_command` from 5.4; leave it out if you do
not use building blocks. Write the `choose` conditions as real comparisons as
shown: a template that merely returns the text (`{{ clip }}`) does not count as
true and the branch is silently skipped.

Use it anywhere:

```yaml
- action: script.announce
  data:
    text: "The washing machine is done."
    speakers: [kitchen, living_room]
```

### 5.3 Clips rendered in advance

For sentences that never change, render them once with the best voice and let
the speaker fetch the finished file. That is instant, sounds better than the
live voice on slow hardware, and keeps working while Piper is down. Files in
`/config/www/` are served by HA at `/local/` without a login.

`/config/announcements.json`, name and sentence:

```json
{
  "dishwasher_done": "The dishwasher is done.",
  "washer_done": "The washing machine is done.",
  "window_open_rain": "It is starting to rain. Please close the windows.",
  "bathroom_air": "Someone took a shower. Please open the bathroom window.",
  "weather_warning": "Attention, there is a weather warning for today.",
  "doorbell": "Someone is at the door.",
  "good_night": "Good night. I am switching everything off."
}
```

`/config/announcements_render.py` talks to a Piper instance directly (Wyoming
protocol) and converts the result to MP3 with `ffmpeg`. It only renders what is
new or changed and removes clips whose entry is gone.

```python
#!/usr/bin/env python3
"""Render announcements.json to MP3 clips in www/announcements/ with Piper.

  python3 announcements_render.py [port]     # Wyoming port of Piper, default 10200

FFMPEG may name another ffmpeg command. When the script runs on a Docker host
without ffmpeg, use the one inside the HA container:
  FFMPEG="docker exec homeassistant ffmpeg" CONFIG_IN_CONTAINER=/config python3 ...
"""
import hashlib
import json
import os
import shlex
import socket
import subprocess
import sys
import wave

HERE = os.path.dirname(os.path.abspath(__file__))
TARGET = os.path.join(HERE, "www", "announcements")
PORT = int(sys.argv[1]) if len(sys.argv) > 1 else 10200
FFMPEG = shlex.split(os.environ.get("FFMPEG", "ffmpeg"))
INSIDE = os.environ.get("CONFIG_IN_CONTAINER")  # path of HERE as ffmpeg sees it


def speak(text, mp3):
    s = socket.create_connection(("127.0.0.1", PORT), timeout=600)
    f = s.makefile("rwb")
    f.write((json.dumps({"type": "synthesize", "data": {"text": text}}) + "\n").encode())
    f.flush()
    pcm, fmt = b"", None
    while True:
        line = f.readline()
        if not line:
            break
        head = json.loads(line)
        data = head.get("data") or {}
        if head.get("data_length"):
            data = json.loads(f.read(head["data_length"]))
        payload = f.read(head["payload_length"]) if head.get("payload_length") else b""
        if head["type"] == "audio-start":
            fmt = data
        elif head["type"] == "audio-chunk":
            pcm += payload
            fmt = fmt or data
        elif head["type"] == "audio-stop":
            break
    s.close()
    wav = mp3[:-4] + ".wav"
    with wave.open(wav, "wb") as w:
        w.setnchannels(fmt["channels"])
        w.setsampwidth(fmt["width"])
        w.setframerate(fmt["rate"])
        w.writeframes(pcm)
    seen = INSIDE + wav[len(HERE):] if INSIDE else wav
    subprocess.run(FFMPEG + ["-y", "-loglevel", "error", "-i", seen, "-ar", "44100",
                             "-ac", "1", "-b:a", "128k", seen[:-4] + ".mp3"], check=True)
    os.remove(wav)


os.makedirs(TARGET, exist_ok=True)
texts = json.load(open(os.path.join(HERE, "announcements.json"), encoding="utf-8"))
memo = os.path.join(TARGET, "index.json")
try:
    index = json.load(open(memo, encoding="utf-8"))
except (IOError, ValueError):
    index = {}
for name, text in texts.items():
    mark = hashlib.sha1(("%s|%s" % (PORT, text)).encode()).hexdigest()[:12]
    mp3 = os.path.join(TARGET, name + ".mp3")
    if index.get(name, {}).get("mark") == mark and os.path.exists(mp3):
        continue
    speak(text, mp3)
    index[name] = {"text": text, "mark": mark}
    json.dump(index, open(memo, "w", encoding="utf-8"), ensure_ascii=False, indent=1)
    print(name, flush=True)
for name in [n for n in index if n not in texts]:
    try:
        os.remove(os.path.join(TARGET, name + ".mp3"))
    except OSError:
        pass
    del index[name]
json.dump(index, open(memo, "w", encoding="utf-8"), ensure_ascii=False, indent=1)
```

To render with the `high` voice without slowing the live one, start a second,
temporary Piper on another port, render, and remove it:

```sh
docker run -d --name piper-high -p 127.0.0.1:10201:10200 \
    -v "$PWD/piper-high:/data" rhasspy/wyoming-piper:latest --voice en_US-lessac-high
python3 announcements_render.py 10201
docker rm -f piper-high
```

Then:

```yaml
- action: script.announce
  data:
    clip: dishwasher_done
    speakers: [kitchen]
```

Writing tips for the sentences: spell out numbers and times ("ten p.m."), keep
one thought per sentence, and start warnings with a short word such as
"Attention," so the listener is tuned in before the content comes.

### 5.4 Building blocks: prepared parts plus live text

Many announcements are a fixed phrase around one value that changes: "Outside
it is" + "minus two" + "degrees". Render the fixed parts in advance (5.3) and
let only the changing part be spoken live. The parts are joined into one MP3,
so the speaker plays a single clip and interrupts the music only once.

Add the fixed parts to `announcements.json` and render them, for example:

```json
  "part_outside_it_is": "Outside it is",
  "part_degrees": "degrees.",
  "part_next_appointment": "The next appointment is at"
```

`/config/announce_build.py` runs inside Home Assistant (its container already
has `ffmpeg`). Each list item is either the name of a prepared clip or free
text; free text goes to the live Piper on port 10200.

```python
#!/usr/bin/env python3
"""Join prepared clips and live text into one announcement MP3.

  announce_build.py <base64 of a JSON list>
Prints the path under /local/. The same list gives the same file, built once
(until one of its prepared clips is rendered again).
"""
import base64
import hashlib
import json
import os
import re
import socket
import subprocess
import sys
import time
import wave

HERE = os.path.dirname(os.path.abspath(__file__))
READY = os.path.join(HERE, "www", "announcements")
DYN = os.path.join(READY, "dyn")
PIPER = ("127.0.0.1", 10200)   # host and Wyoming port of the live Piper


def speak(text, wav):
    s = socket.create_connection(PIPER, timeout=120)
    f = s.makefile("rwb")
    f.write((json.dumps({"type": "synthesize", "data": {"text": text}}) + "\n").encode())
    f.flush()
    pcm, fmt = b"", None
    while True:
        line = f.readline()
        if not line:
            break
        head = json.loads(line)
        data = head.get("data") or {}
        if head.get("data_length"):
            data = json.loads(f.read(head["data_length"]))
        payload = f.read(head["payload_length"]) if head.get("payload_length") else b""
        if head["type"] == "audio-start":
            fmt = data
        elif head["type"] == "audio-chunk":
            pcm += payload
            fmt = fmt or data
        elif head["type"] == "audio-stop":
            break
    s.close()
    with wave.open(wav, "wb") as w:
        w.setnchannels(fmt["channels"])
        w.setsampwidth(fmt["width"])
        w.setframerate(fmt["rate"])
        w.writeframes(pcm)


parts = json.loads(base64.b64decode(sys.argv[1]).decode("utf-8"))
if isinstance(parts, str):
    parts = [parts]
parts = [str(p).strip() for p in parts if str(p).strip()]
# A prepared clip that was rendered again gets a new name for the joined file.
stamps = [int(os.path.getmtime(os.path.join(READY, p + ".mp3")))
          if re.match(r"^[a-z0-9_]+$", p) and os.path.exists(os.path.join(READY, p + ".mp3")) else 0
          for p in parts]
mark = hashlib.sha1(json.dumps([parts, stamps], ensure_ascii=False).encode("utf-8")).hexdigest()[:16]
os.makedirs(DYN, exist_ok=True)
target = os.path.join(DYN, mark + ".mp3")
if not os.path.exists(target):
    sources, temp = [], []
    for nr, part in enumerate(parts):
        ready = os.path.join(READY, part + ".mp3")
        if re.match(r"^[a-z0-9_]+$", part) and os.path.exists(ready):
            sources.append(ready)
        else:
            wav = os.path.join(DYN, "%s-%d.wav" % (mark, nr))
            speak(part, wav)
            sources.append(wav)
            temp.append(wav)
    command = ["ffmpeg", "-y", "-loglevel", "error"]
    for source in sources:
        command += ["-i", source]
    chain = "".join("[%d:a]aresample=44100,aformat=sample_fmts=fltp:channel_layouts=mono[a%d];" % (i, i)
                    for i in range(len(sources)))
    chain += "".join("[a%d]" % i for i in range(len(sources))) + "concat=n=%d:v=0:a=1[out]" % len(sources)
    fresh = target + ".part.mp3"
    subprocess.run(command + ["-filter_complex", chain, "-map", "[out]", "-b:a", "128k", fresh], check=True)
    os.replace(fresh, target)
    for wav in temp:
        os.remove(wav)
for name in os.listdir(DYN):          # drop joined clips older than two days
    path = os.path.join(DYN, name)
    if path != target and time.time() - os.path.getmtime(path) > 2 * 86400:
        os.remove(path)
print("/local/announcements/dyn/%s.mp3" % mark)
```

`configuration.yaml` (a new `shell_command:` block needs one HA restart):

```yaml
shell_command:
  announce_build: "python3 /config/announce_build.py {{ parts | tojson | base64_encode }}"
```

The list travels base64-encoded because a templated `shell_command` is run
without a shell, where quotes and non-ASCII letters in the text would otherwise
break the argument.

Use it:

```yaml
- action: script.announce
  data:
    parts:
      - part_outside_it_is
      - "{{ states('sensor.outside_temperature') | round(0) | int }}"
      - part_degrees
    speakers: [kitchen]
```

Measured on the same Celeron N3150: a new combination takes 1 to 2 s until the
speaker is called (about 5 s while the CPU was busy with other work), a
repeated combination 0.6 s because the joined file is reused.

Things to know:

- A phrase start rendered on its own ("Outside it is") ends with a slightly
  final intonation. Short parts hide this better than long ones; listen once
  and decide whether a fully prepared sentence fits better.
- Prepared parts (voice `high`) and live text (voice `medium`) come from the
  same speaker model, so the change of quality is small but audible.
- Where only a handful of values are possible (rooms, people, appliances),
  prepare one whole sentence per value instead ("The window in the office is
  still open."). It sounds like one piece. A single live word in the middle of
  a sentence is the hardest spot for the voice. Keep building blocks for values
  that are really open: temperature, time, an appointment.
- Keep a value and its unit together in the live part ("zero degrees." as one
  text, not a live "zero" followed by a prepared "degrees."). A single word
  spoken on its own is stressed oddly and can be misheard; with its unit the
  intonation is right. A prepared phrase start plus one live ending worked best.
- A name is only taken as a clip when a file of that name exists; otherwise
  the word itself is spoken. A typo in a name is therefore heard, not silently
  dropped.
- Let HA turn numbers into words where the voice reads them badly (negative
  numbers, times): "minus two" is safer than "-2".

### 5.5 A chime before the voice

A voice that starts out of nowhere startles people. A short, soft two-tone
chime in front of every announcement tells the room "a notice follows" before
the first word, and it lets the voice stay calm instead of shouting
"Attention". In a side-by-side test this beat both a spoken "Notice:" prefix
and an exclamation mark.

Create the chime once. It is plain `ffmpeg`, no download and no licence to
think about: two sine tones (G5 and C6) with soft fades and a short pause
after them. Run it where `announce_build.py` runs, e.g. inside the HA
container:

```sh
ffmpeg -y -loglevel error \
  -f lavfi -i "sine=frequency=784:duration=0.35" \
  -f lavfi -i "sine=frequency=1047:duration=0.7" \
  -filter_complex "[0:a]afade=t=in:d=0.02,afade=t=out:st=0.2:d=0.15[a];[1:a]afade=t=in:d=0.02,afade=t=out:st=0.25:d=0.45[b];[a][b]concat=n=2:v=0:a=1,volume=0.5,apad=pad_dur=0.25,aresample=44100[o]" \
  -map "[o]" -ac 1 -b:a 128k /config/www/announcements/chime.mp3
```

The file sits next to the prepared clips, so `chime` is simply one more
building block (5.4): `parts: [chime, dishwasher_done]`. The renderer of 5.3
leaves it alone, because it only removes clips it created itself.

To put the chime in front of everything, send every kind of announcement
through the builder. Replace the whole `choose:` block of the `announce` script
(5.2) with this, and add a field `no_chime` to its `fields`:

```yaml
    - variables:
        blocks: >-
          {%- set t = parts | default([]) -%}
          {%- set t = [t] if t is string else (t | list) -%}
          {%- if (clip | default('') | string | length) > 0 %}{% set t = t + [clip | string] %}{% endif -%}
          {%- if (text | default('') | string | length) > 0 %}{% set t = t + [text | string] %}{% endif -%}
          {{ ([] if no_chime | default(false) else ['chime']) + t }}
    - condition: template
      value_template: "{{ (blocks | reject('eq', 'chime') | list | length) > 0 }}"
    - action: shell_command.announce_build
      data:
        parts: "{{ blocks }}"
      response_variable: built
    - condition: template
      value_template: "{{ built.returncode == 0 and built.stdout.startswith('/local/') }}"
    - action: script.announce_play
      data:
        url: "http://192.0.2.10:8123{{ built.stdout | trim }}"
        speakers: "{{ speakers | default(['living_room']) }}"
        volume: "{{ volume | default(30) }}"
```

`clip`, `text` and `parts` keep working as before and may even be combined.
Free text is now spoken by the builder itself (Piper directly), so the
`ha_tts_url` command and the long-lived token of 5.2 are no longer needed in
this variant. A prepared clip with the chime is joined on first use (about a
second) and reused afterwards.

Keep the chime quiet and short. The speaker plays it at the announcement
volume, and at more than about a second it starts to feel like waiting.

## 6. Example automation

```yaml
- id: announce_weather_warning
  alias: Announce weather warning
  triggers:
    - trigger: numeric_state
      entity_id: sensor.weather_warning_level
      above: 1
  actions:
    - action: script.announce
      data:
        clip: weather_warning
        speakers: [living_room, kitchen]
```

## Things that will trip you up

- **Connection refused on `:17008` or `:8888`.** The speaker answers on the
  other one. Take the address from the sensor instead of hard-coding a port.
- **Nothing is spoken, the call returns 502.** The agent could not fetch the
  clip. Open the clip URL from another device on the speaker's network; it must
  load without a login. `https://` with a self-signed certificate and names
  that only HA's own DNS knows are the usual causes.
- **The first word is cut off.** The clip is not MP3. Convert it, STR then adds
  its silent lead-in.
- **The speakers speak one after the other, not together.** That is what
  `announce_play` does on purpose, it waits for each clip to end. For one
  house-wide announcement at the same moment, put the speakers in a group and
  send the announcement to any of them with `"group": true` in the body: every
  speaker of the group plays it and goes back to what it did.
- **The next speaker starts too early or waits too long.** The wait comes from
  `durationMs`. Without it (a clip that is neither MP3 nor WAV, or STR older than
  1.10.0) the script waits a fixed 10 s. Convert clips to MP3 to get the exact
  length.
- **Apple Home shows old presets.** Reload the HomeKit Bridge (step 4).
- **The dropdown shows `Other` although a preset plays.** The speaker reports a
  different `itemName` than the preset's name, typically after renaming the
  preset in STR while it was playing. Start the preset again.
- **`/local/` files are public inside your LAN.** Do not put anything private
  into an announcement clip name or sentence that guests on your network should
  not be able to fetch.
