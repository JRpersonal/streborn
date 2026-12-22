# Speakers on their own VLAN

Some people keep their speakers on a separate network segment (an IoT VLAN)
away from their PCs and phones. STR works there, but two things need help from
the router: the speakers have to be found across the segments, and the
Spotify entry ending in (STR) has to answer phones on the other segment.

The worked example below is pfSense. The same two steps apply to any router
that can reflect mDNS and apply source NAT between its own networks
(OPNsense, OpenWrt, UniFi and others); only the menu names differ.

Thanks to bastox42 for working this out on a SoundTouch 300 and writing it up
([#2549](https://github.com/JRpersonal/streborn/discussions/2549)).

## The example network

| Network | Subnet | Gateway | Devices |
| :--- | :--- | :--- | :--- |
| Internal | `192.168.1.0/24` | `192.168.1.1` | PCs, phones |
| IoT | `192.168.50.0/24` | `192.168.50.1` | SoundTouch speakers |

Replace the subnets and interface names with your own.

## What works with routing alone

With plain routing between the two segments (and firewall rules that allow
the traffic), the speaker answers ping, the ST Reborn app and the STR Remote
reach it by address, and radio and presets play. What does not work:

- the app does not find the speaker by itself, because discovery uses mDNS,
  which never crosses a router;
- the speaker does not show up in the Spotify app on a phone in the internal
  network.

## Step 1: reflect mDNS between the segments

1. Install the **Avahi** package (`System` > `Package Manager`).
2. Open `Services` > `Avahi`:
   - enable IPv4 (and IPv6 if you use it),
   - select both the **Internal** and the **IoT** interface,
   - enable reflection (forwarding) and enable the service.
3. Check it with an mDNS browser app on a phone in the internal network: the
   speaker's services should now be listed.

The ST Reborn app finds the speaker from here on. The Spotify entry ending in
(STR) still does not appear: the phone now knows the speaker's address, but in
bastox42's tests the speaker never answered Spotify Connect requests coming
from another subnet. The firewall states showed the phone's connections going
out and no reply coming back.

## Step 2: source NAT toward the speakers

Making those requests look as if they come from the IoT segment itself solves
it: the speaker sees the router's IoT address as the sender and answers.

1. Open `Firewall` > `NAT` > `Outbound`.
2. Switch to **Hybrid Outbound NAT rule generation**.
3. Add a manual mapping at the bottom:
   - **Interface:** `IoT`
   - **Address family:** `IPv4`
   - **Protocol:** `TCP/UDP` (TCP alone looked sufficient in the traffic seen;
     narrow it once everything works)
   - **Source:** your internal network (here `192.168.1.0/24`, or the
     internal subnets alias)
   - **Destination:** `192.168.50.0/24`
   - **Destination port range:** `1024` to `65535`
   - **Translation address:** `IoT address`

The port range keeps ping and anything below port 1024 plain routed, so the
speaker still sees the real sender there. STR's own ports (`8888`, `17008`)
lie inside the range and get translated as well, which does no harm.

Using the whole IoT subnet as the destination means every speaker you add
later works without touching the rule. To limit it to one speaker, put that
speaker's address there instead.

## Afterwards

- Replace any temporary "any to any" rules between the segments with rules
  that allow only what is needed.
- For a further network (a guest VLAN, say), copy the NAT rule with that
  network as the source and select its interface in Avahi too.
- What STR's own endpoints accept from which network is described in
  [THREAT-MODEL.md](THREAT-MODEL.md) and [CONTROL-API.md](CONTROL-API.md).
