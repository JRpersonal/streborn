# STR Threat Model

What STR protects, what it does not, and what you can do about it. The
technical rules behind each point are in
[THREAT-MODEL-DETAILS.md](THREAT-MODEL-DETAILS.md), and how to report a
problem is in [SECURITY.md](../SECURITY.md).

## In short

- **STR trusts your home network.** A device in it can control a speaker, and
  also replace its software or open SSH, without a login.
- **STR does not trust the internet.** Websites, radio stations and downloads
  are checked before they can do anything.
- **The Bose firmware has open doors of its own**, with or without STR.
- **If you don't trust every device in your network**, put the speakers on
  their own VLAN: [VLAN-SETUP.md](VLAN-SETUP.md). Never make a speaker
  reachable from the internet.

## Who could attack, and what stops them

| Attacker | What STR does | What remains |
|---|---|---|
| A website open in a browser at home | Changes sent by a foreign web page are refused with `403` | A page served by a device in your own network can start the official, signed update |
| A radio station or catalogue entry | Only `http` and `https`, texts are escaped, addresses of the speaker itself are refused | Streams from your own network stay allowed |
| A forged update | The speaker checks an Ed25519 signature and a SHA-256, the app checks the download address and the SHA-256. Neither installs an older version by itself | |
| Somebody who takes over a Bose domain | The Bose names STR stands in for point to the speaker itself | |
| A visitor from the internet, through a reverse proxy | Maintenance requests with proxy headers are refused | A proxy that adds no such headers is not recognised, so put a login or a VPN in front |
| **A device in your home network** | Very little, see below | Full control of the speaker |

## What STR does not do

These are known limits. If one of them matters to you, give the speakers their
own network segment. [VLAN-SETUP.md](VLAN-SETUP.md) shows how, step by step.

- **No login for the speaker's web interface** (`:8888`, on some models
  `:17008`). Any device in the home network can:
  - play music, change presets, groups and settings,
  - replace the STR agent or the Spotify engine, or send a Bose firmware file,
  - open SSH, where `root` has no password,
  - read the stored Spotify login,
  - list and download the music on a USB stick in the speaker.

  Protecting the maintenance functions is discussed in
  [#1589](https://github.com/JRpersonal/streborn/discussions/1589).
- **No encryption** between app, phone and speaker. That includes a Pandora or
  iHeartRadio password while you type it in.
- **No sandbox** for the desktop app. It runs with your user's rights.
- **No check of the Bose firmware.** If it has been tampered with, STR cannot
  tell.

## Inherited speaker firmware caveats

All of this is true without STR as well:

- **Open services without a login:** control on `:8090`, WebSocket on `:8080`,
  UPnP on `:8091` and a service console on `:17000`. The console can change
  settings, restart the speaker and open SSH.
- **`root` has no password.** A USB stick with Bose's `remote_services` marker
  opens SSH.
- **The Wi-Fi password can be read** through the console on the Portable and
  the older SoundTouch 20 and 30.

### When SSH is open

STR keeps SSH closed in normal operation, and the app shows when it is open.

| What opens it | Until |
|---|---|
| The install stick is plugged in | the next restart without the stick |
| The app asks for it, for example to remove STR | the next restart |
| The SSH switch in the speaker's settings | you switch it off |
| The Bose console on `:17000` | depends on the command, the app uses it for the install |

The agent does not check who asks, so any device in the home network can do
the same. Compared with the Bose console this way is simpler, and on the
SoundTouch 10 it also works from other subnets.

## Trust boundaries

| Part | Why it matters |
|---|---|
| The download | Built by GitHub from this repository, with checksums and attestations ([how to verify](SECURITY-OVERVIEW.md#verifying-release-artifacts)) |
| The agent on the speaker | Runs as `root`, like everything on this firmware |
| The speaker's own certificate authority | Created on the speaker, never leaves it, signs only the Bose names STR stands in for |
| Extra root certificates | Some speakers lack common ones. STR brings a fixed set for its own connections, the firmware's trust stays as it is |
| The Spotify engine | A separate program built from a pinned fork. It stores your Spotify login on the speaker |
| Music service logins | Passwords are handed to the firmware and not stored by STR. Login tokens are kept in files only `root` can read, out of logs and diagnostic files |
| Radio catalogue | Entries come from the public, so they count as hostile input |
| Other speakers in the group | They coordinate without a login. A forged message can at worst show a wrong title, re-form a group or swallow a key press |
| Raspberry Pi speaker (experimental) | Runs as a normal user with the same network rules |
| The website | Only links to the downloads on GitHub |

## Selling or passing on a speaker

**A Bose factory reset does not remove STR.** Presets, the Spotify login and
other kept logins stay on the speaker.

1. **Before you give it away:** choose **Remove STR** in the speaker's settings
   in the desktop app. Leave the box for putting the old Bose settings back
   unticked, they hold your logins. Then hold Preset 1 and Volume − on the
   speaker for about 10 seconds to clear the Bose side. On some models the
   stored Wi-Fi survives that.
2. **Only a Spotify login:** open **Spotify accounts** on the Spotify page of
   the desktop app and remove the account there.
3. **If you got a used speaker with STR on it:** remove STR and install it
   fresh, so nothing of the previous owner stays.

The app keeps a copy of the original Bose settings on your computer, in the
folder `bose-backups`. It holds logins, never leaves the computer and is not
part of a diagnostic file. Delete it if you don't need it.

## For contributors

Read [THREAT-MODEL-DETAILS.md](THREAT-MODEL-DETAILS.md) before you change
anything in `internal/autopair/`, `internal/tlsgen/`, `internal/hosts/`,
`internal/netutil/`, `internal/webui/crossorigin.go` or `usb-stick/run.sh`.
Such changes need a review under `.github/CODEOWNERS`.
