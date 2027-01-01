# Speakers in a network of their own (VLAN)

You can keep the speakers in a separate network, away from computers and
phones. STR works that way. This page says what you gain, what it costs, and how
to set it up. It assumes a router that can run several networks with rules
between them.

Contents: [Do you need it?](#do-you-need-it) |
[How it fits together](#how-it-fits-together) |
[What the router must be able to do](#what-the-router-must-be-able-to-do) |
[The simplest setup](#the-simplest-setup-that-works) |
[Ports](#ports) |
[Finding speakers and Spotify](#finding-speakers-and-the-spotify-entry) |
[What stops working](#what-stops-working) |
[Check it](#check-it) | [Undo it](#undo-it) |
[Example: pfSense](#example-pfsense)

## Do you need it?

**What you gain.** SoundTouch speakers have open ports without a login. Some
come from Bose, some from STR ([THREAT-MODEL.md](THREAT-MODEL.md) lists them). In
a network of their own, only the devices you allow reach these ports. And with
the rules below a speaker cannot open connections to your computers.

**What it costs.** Your phone, the ST Reborn app and Home Assistant now sit in
another network. They need rules to reach the speakers, and the app no longer
finds the speakers by itself unless the router helps. You have to look after
these rules.

**You do not need it to keep out the internet.** Nobody outside your home can
reach a speaker behind a normal home router as long as you have not set up a
port forwarding to it. Never set one up for a speaker. From outside, use a VPN
into your home.

It makes sense when devices or people you do not trust share your network, or
when you keep all smart home devices separate anyway.

## How it fits together

An arrow points from the side that opens the connection. Replies always come
back on the same connection.

```mermaid
flowchart LR
  subgraph Home["Home network, 192.0.2.0/24"]
    direction TB
    Phone["Phones and computers"]
    Hub["Home Assistant<br/>or another hub"]
    PC["Everything else"]
  end
  subgraph IoT["Speaker network, 198.51.100.0/24"]
    direction TB
    S1["Speaker"]
    S2["Speaker"]
    S1 <-->|"groups"| S2
  end
  Net["Internet<br/>radio, Spotify, updates"]

  Phone -->|"allow: 8888, 17008"| IoT
  Hub -->|"allow: 8888, 17008"| IoT
  IoT -->|"allow only for remote keys<br/>and announcements"| Hub
  IoT --x|"block"| PC
  IoT -->|"allow"| Net
  Net --x|"block, no port forwarding"| IoT

  style Home fill:transparent,stroke:#1f6feb
  style IoT fill:transparent,stroke:#1a7f37
  style Net stroke:#d97706,stroke-width:2px
```

**Keep all speakers in the same network.** The Bose firmware forms groups and
stereo pairs inside one network only.

The addresses `192.0.2.0/24` and `198.51.100.0/24` are examples. Put your own
private ranges in their place, such as the ones your router already uses.

## What the router must be able to do

1. Run a second network with its own address range, as a VLAN with its own
   Wi-Fi name, for instance.
2. Allow and block connections between the two networks by port.
3. Optional: pass on mDNS, the way devices announce themselves. Routers call it
   mDNS reflector, repeater or Avahi. It lets the app find the speakers.
4. Optional: source NAT between the two networks. The Spotify entry ending in
   (STR) needs it.

**A guest network is usually not the right one.** It normally keeps its devices
apart from each other and from your home network. Then the speakers cannot form
groups, and neither the phone nor the app reaches them.

## The simplest setup that works

This needs points 1 and 2 only. Radio, presets, groups and the phone page work
with it. The steps follow from STR's code and the two field reports under
[What stops working](#what-stops-working). Nobody has reported this exact setup
yet.

1. Install STR while the speaker and the computer are in the same network. The
   installation uses more ports than daily use.
2. Create the second network.
3. Create these rules:

   | From | To | Rule |
   | :--- | :--- | :--- |
   | Home network | Speakers, TCP 8888 and 17008 | allow |
   | Home network | Speakers, everything else | block |
   | Speakers | The router, DNS and DHCP | allow |
   | Speakers | Home network | block |
   | Speakers | Internet | allow |

   Radio stations use all kinds of ports, so do not limit the last rule to 80 and
   443. Replies to allowed connections have to pass. Most routers do that by
   themselves.
4. Move the speakers over. In the ST Reborn app, open the speaker's settings and
   use **Change the speaker's Wi-Fi network**. A speaker on a cable goes to a
   port of the new network.
5. In the router, give every speaker a fixed address.
6. In the app, connect to the speaker by its address. On the phone, open
   `http://198.51.100.20:8888` (with the address of your speaker), or port `17008`
   if that does not answer, and save the page as a bookmark.

**With Home Assistant,** the hub needs the first rule too. Two functions open
a connection the other way, from the speaker to the hub: keys on the remote that
trigger something, and announcements whose sound file lies on the hub. For those,
allow the speakers to reach the hub's address and port (8123 for Home Assistant
unless you changed it). All functions are in [SMART-HOME.md](SMART-HOME.md).

**With a music server (NAS),** allow the speakers to reach the server on the port
it uses. The speaker fetches the music itself.

## Ports

STR answers on 8888 or on 17008, depending on the hardware inside the speaker.
The model name alone does not settle it, so allow both. Background:
[MODEL-VARIANTS.md](MODEL-VARIANTS.md).

| Port on the speaker | What uses it | Who must reach it | From the home network |
| :--- | :--- | :--- | :--- |
| TCP 8888 | STR: app, phone page, Home Assistant. Most SoundTouch 10 and 300, newer SoundTouch 20 and 30 | phones, computers, hub | **allow** |
| TCP 17008 | The same on the Portable, older SoundTouch 20 and 30, Wave and SA-4. On other speakers it belongs to Bose's updater or is closed | phones, computers, hub | **allow** |
| TCP 8090 | Bose's control interface. The app reads details such as the signal and the clock there, other SoundTouch programs use it too | optional | allow if you miss something |
| TCP 8091 | Bose's player interface, for programs that send music to the speaker | optional | block unless you use one |
| TCP 8080 | Bose's event channel, for other SoundTouch programs | optional | block unless you use one |
| TCP 17000 and 22 | Bose's maintenance port and SSH. The app needs them to install, repair and remove STR | nobody in daily use | **block** |
| TCP 443, 8081, 8443, 9080 | STR's replacement for the Bose cloud. Only the speaker itself uses it | nobody | **block** |
| TCP, a new number at each start | The Spotify entry ending in (STR) | phones with Spotify | see [below](#finding-speakers-and-the-spotify-entry) |
| TCP 8200 | The speaker's own Spotify entry, seen on a SoundTouch 300 | phones with Spotify | only if you use it |
| TCP 7000 and further UDP ports | AirPlay, on speakers that have it | Apple devices | see [What stops working](#what-stops-working) |
| UDP 5353 | mDNS, for finding speakers | handled by the router's mDNS function | no rule between the networks |

**The SoundTouch 10 blocks more by itself.** Its Bose firewall accepts other
networks only on the ports STR opens (8888, 8081, 8443, 9080) and for ping. Port
8090 and the other Bose ports stay closed for another network, whatever your
router allows. With source NAT the requests seem to come from the speaker's own
network, and the speaker lets them in. Your router's rules are then the only
protection, so keep the block rules.

## Finding speakers and the Spotify entry

Speakers announce themselves with mDNS, and mDNS does not cross a router. This
has two effects:

- The app does not list the speakers by itself. Connecting by address works
  without any help.
- The Spotify app does not show the speaker.

**mDNS reflection** solves the first one. The app then finds the speakers.

**The Spotify entry ending in (STR) also needs source NAT.** On a SoundTouch 300
the phone knew the speaker's address after the reflection, but the speaker never
answered requests from the other network. With source NAT the router puts its own
address from the speaker network on the request, and the speaker answers.

Two things to know:

- The Spotify entry uses a new port number at each start. The rule has to cover
  ports 1024 to 65535. Put the block rule for 17000 and the other ports **above**
  it.
- On a SoundTouch 10, AirPlay did not work through source NAT
  ([#815](https://github.com/JRpersonal/streborn/issues/815)), because part of
  AirPlay goes back from the speaker to the sender. The sender is then the
  router.

If you can do without the (STR) entry in the Spotify app, you do not need
source NAT. Spotify presets on the keys start from the speaker itself. Once the
Spotify account is on the speaker, they only need the internet.

## What stops working

| Function | In a separate network |
| :--- | :--- |
| Radio, presets, groups, alarms | work |
| Phone page, app, Home Assistant | work with the rules above |
| Finding speakers by themselves | needs mDNS reflection |
| Spotify entry ending in (STR) | needs mDNS reflection and source NAT |
| AirPlay | SoundTouch 10: failed through source NAT, and its own firewall blocks it without. Other models: not tested |
| The speaker's own Spotify entry | not tested |
| The Bose SoundTouch app | not tested |
| Installing, repairing and removing STR, Bose firmware update | not tested. Put the computer into the speaker network for that |
| Bluetooth and AUX | not affected |

Proven so far: a SoundTouch 300 behind pfSense
([#2549](https://github.com/JRpersonal/streborn/discussions/2549)) and a SoundTouch
10 behind OPNsense ([#815](https://github.com/JRpersonal/streborn/issues/815)).
Did it work on another router or model? Please write it in #2549.

## Check it

1. From a phone in the home network, open
   `http://198.51.100.20:8888/api/agent/version` with your speaker's address, or
   port 17008. An answer with a `version` means the rule works.
2. Play a radio station and let it run for a few minutes. That proves the way to
   the internet.
3. Form a group of two speakers.
4. Press a key you linked to Home Assistant. If nothing arrives, the rule from
   the speakers to the hub is missing.
5. With a computer in the speaker network, try to open a device in the home
   network. It must not answer.

| What you see | Look at |
| :--- | :--- |
| The page does not open at all | the allow rule, then try the other of the two ports |
| The page opens, radio does not play | DNS and internet for the speaker network |
| The app does not list the speaker | connect by address, or mDNS reflection |
| Listed, but missing in Spotify | source NAT and its port range |
| Speakers do not group | both in the same network? Is the Wi-Fi keeping its devices apart (client isolation)? |

## Undo it

1. First move every speaker back with **Change the speaker's Wi-Fi network** in
   its settings, while the rules still exist. A speaker on a cable goes back to
   its old port.
2. Check that the app finds the speakers.
3. Then delete the rules, the source NAT entry, the mDNS reflection and the
   second network.

Nothing on the speaker has to be reset. Presets and settings stay.

## Example: pfSense

Worked out by bastox42 on a SoundTouch 300 with pfSense 2.9.2 and written up in
[#2549](https://github.com/JRpersonal/streborn/discussions/2549). Thank you! The
same two steps apply to OPNsense, OpenWrt, UniFi and other routers that can do
both, with other menu names. They have not been tested there in this form.

| Network | Subnet | Gateway | Devices |
| :--- | :--- | :--- | :--- |
| Internal | `192.0.2.0/24` | `192.0.2.1` | computers, phones |
| IoT | `198.51.100.0/24` | `198.51.100.1` | SoundTouch speakers |

With routing and firewall rules alone, ping, the page on port 8888, radio and
basic control worked. The two steps below added finding the speaker and Spotify.

### Step 1: reflect mDNS between the networks

1. Install the **Avahi** package (`System` > `Package Manager`).
2. Open `Services` > `Avahi`:
   - enable IPv4 (and IPv6 if you use it),
   - select both the **Internal** and the **IoT** interface,
   - enable reflection and enable the service.
3. Check it with an mDNS browser app on a phone in the internal network. The
   speaker's services should be listed.

### Step 2: source NAT toward the speakers

1. Open `Firewall` > `NAT` > `Outbound`.
2. Switch to **Hybrid Outbound NAT rule generation**.
3. Add a manual mapping:
   - **Interface:** `IoT`
   - **Address family:** `IPv4`
   - **Protocol:** `TCP/UDP` (TCP alone looked sufficient in the traffic seen)
   - **Source:** your internal network, here `192.0.2.0/24`
   - **Destination:** `198.51.100.0/24`
   - **Destination port range:** `1024` to `65535`
   - **Translation address:** `IoT address`

Ping and ports below 1024 stay plain routed. STR's own ports lie inside the range
and are translated as well, which does no harm. The whole IoT network as the
destination covers every speaker you add later. For one speaker only, enter its
address instead.

### Afterwards

- NAT changes the sender address, it does not allow anything. The firewall rules
  decide that. Replace temporary "any to any" rules with the ones from
  [The simplest setup](#the-simplest-setup-that-works), plus ports 1024 to 65535
  for the devices that use Spotify, below the block rules.
- For a further network, such as one for guests, copy the mapping with that
  network as the source and select its interface in Avahi too. This worked in
  #2549.
- What STR accepts from which network is described in
  [THREAT-MODEL.md](THREAT-MODEL.md) and [CONTROL-API.md](CONTROL-API.md).
