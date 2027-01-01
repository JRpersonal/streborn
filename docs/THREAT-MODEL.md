# STR Threat Model

This document describes what STR protects against, what it does not,
and the security caveats inherited from the underlying speaker
firmware. It is written for users deciding whether to install STR
and for contributors touching the parts of the codebase that affect
the trust boundary.

For the user-facing reporting process, see
[`SECURITY.md`](../SECURITY.md). This file is the technical
companion.

## Scope

STR runs in a residential LAN and consists of:

1. A small Go agent installed onto a Bose SoundTouch speaker,
   normally over the network by the desktop app (via the speaker's
   setup service on `:17000`); a USB stick remains available as the
   fallback and recovery install path. After the install the agent
   runs from the speaker's own persistent storage. Agent updates are
   delivered over the LAN by the desktop app (a stick that is still
   inserted gets refreshed so it cannot revert the update on the
   next boot).
2. A cross-platform desktop application that discovers running
   agents via mDNS and offers a web UI.
3. A static website that hosts downloads and documentation.
4. An optional, experimental Raspberry Pi speaker daemon (`streborn-pi`,
   `cmd/pi`, `internal/pispeaker`). It runs as a normal user, not root,
   with no Bose firmware and no stick agent, and plays radio streams
   through mpv or ffplay on the Pi's audio output.

The agent emulates a handful of cloud endpoints which the speaker
reaches via `127.0.0.1`: a small set of Bose hostnames is pinned to
loopback in the speaker's `/etc/hosts`, and the speaker accepts a
locally generated TLS certificate for them. The stand-in listeners
themselves bind all interfaces and are LAN-reachable like the rest of
the agent surface. STR does not modify the broader LAN, does not act
as a DNS server for any other device, and does not phone home.

A Lifestyle console's second computer, which sits behind the SoundTouch
module on an internal USB network and resolves names through the firmware's
own dnsmasq, is left alone. An experiment (#2091) pointed three of its Bose
names at the module's address on that link; the console refused STR's
certificate every time, so it ended and none of the console's names is
redirected any more.

## Trust boundaries

- **Binary release** the user downloads.
- **Code that runs on the speaker** with root privileges.
- **Local TLS certificate authority** that the agent installs in the
  speaker's own trust store.
- **GitHub repository** and its CI build artifacts.
- **Website** that hosts download links.
- **Raspberry Pi speaker daemon and its audio players (experimental).**
  `streborn-pi` runs with the privileges of the user who starts it, not
  root, and stores its settings, presets and recently played list under
  `~/.config/streborn-pi`. It has no agent OTA, no Spotify engine, no
  groups and no Bose firmware access. It runs `mpv` or `ffplay` from PATH
  on stream URLs; every stream is validated, preflighted and fetched
  through a tokenized loopback-only proxy guarded by
  `netutil.SafeHTTPURL` and `netutil.DialGuardSSRF`. Both listeners (agent
  API on `:8888`, emulated Bose API on `:8090`) refuse callers outside
  the home network and requests carrying proxy headers
  (`isLocalRequest`), and state-changing browser requests pass the
  cross-origin guard. Like the rest of STR, the LAN API has no client
  authentication.
- **Third-party radio catalogue (radio-browser.info).** Station
  entries (name, tags, homepage, favicon URL, stream URL) are
  community-submitted and fully untrusted. They flow into the desktop
  app's webview and into the speaker (playback + presets), so they are
  treated as an attacker-controlled input boundary.
- **Bundled go-librespot sidecar and its credentials.** The Spotify
  Connect integration runs a third-party GPL binary on the speaker,
  built by this repo's CI from a pinned fork and Sigstore-attested,
  and persists Spotify credentials on the speaker's NAND for preset
  recall. Anyone with root SSH access can read those credentials, which
  is part of why SSH is closed by default. Who can open it is described
  under "Inherited speaker firmware caveats" below.
- **Music-service logins handed to the firmware (Pandora, iHeartRadio;
  Deezer only as a kept login).** The e-mail and password typed into the app
  or the phone page travel app (or phone) to agent over the LAN and agent to
  the speaker's own `:8090/setMusicServiceAccount` over loopback, the path
  Pandora has always used. STR never stores, logs or echoes the password.
  Deezer takes no new login (it cannot work without Bose): the agent refuses
  it with `410` without reading the body. What the firmware stores is its
  own business (its `Sources.xml`). The token the firmware then registers
  with STR's cloud stand-in is kept in `/mnt/nv/streborn/` (mode 0600) and
  handed back only to a loopback caller, the speaker itself; a LAN client
  gets `***`. Like every agent endpoint the account calls are LAN-only but
  not authenticated: anyone on the LAN can sign the speaker into an account
  of their own or sign it out, not read the owner's login. One exception: a
  kept Deezer login leaves a speaker **only when the owner presses Copy** in
  the Deezer area, never on its own (not at the agent start, not when a peer
  comes up, not on Check again). It then goes, sealed (X25519 + AES-GCM), to
  another speaker in the peer roster whose agent says it uses the same
  account and whose Deezer does not work (`docs/streaming/deezer.md`,
  "Copying a kept login within a home"). Sealing keeps it from a passive
  listener; a LAN device that poses as an STR speaker and knows the account
  could take a copy the owner presses for. The overview of the home's
  Deezer logins carries no login and no account, only whether two speakers
  share one (a salted hash compared agent side). A kept login that another
  one replaces is backed up beside it (`deezer-login-previous.json`, 0600,
  at most three), never dropped, since no new Deezer login can be made.
  Disconnect deletes STR's kept copy and its backups. A Pandora,
  iHeartRadio or other cloud-service login the speaker's own `Sources.xml`
  already held is kept the same way (`kept-logins.json`, 0600, handed back
  only over loopback, never copied to another speaker); the diagnostic
  file says only whether it matched the credential the firmware
  registers, never the login or a hash of it, and Disconnect deletes it.
  The firmware log lines in a diagnostic file have e-mail
  addresses masked and token, secret and password values dropped, in case
  the firmware prints one while it logs in.
- **Group coordination between speakers.** Three LAN-only, unauthenticated
  calls let speakers of a group coordinate:
  `POST /api/group/master-key` (the main speaker tells its members that it
  just took a remote key, so a member that caught the same infrared press
  does not act on it), `POST /api/group/member-started` (a member tells
  its main speaker that its agent came up, so the group re-forms after an
  update) and `POST /api/group/now-playing` (the main speaker tells its
  members which station and song it plays, so their displays show it).
  None carries a secret or changes a stored setting. A LAN device sending
  them can at worst make a member ignore its own remote presses for about
  two seconds, make a main speaker re-form its stored group once (repeats
  from the same address within 30 s are ignored), or put a made-up song
  title on the display of a speaker that is in a group, until the main
  speaker's next song or the group's end (each text is capped at 512
  characters and only drawn, never played or stored).

Each boundary is covered in detail in
[`SECURITY.md`](../SECURITY.md).

## What STR mitigates

- The discontinued Bose cloud cannot phone home, exfiltrate, or be
  impersonated by a third party against the speaker: the speaker
  resolves the Bose hostnames to `127.0.0.1` via pinned `/etc/hosts`
  entries and only ever reaches STR's local stand-in.
- The locally issued TLS certificate is generated on first boot,
  stored in NAND, never transmitted, and is only valid for the
  Bose hostnames STR stands in for (`internal/tlsgen.DefaultDomains`).
  When a name joins that list, a speaker that already holds a bundle gets a
  new server certificate signed by its existing root CA; the root and the
  trust store stay unchanged.
- All audio traffic uses the speaker's existing UPnP AVTransport
  endpoint. STR never proxies audio through an external service.
- Untrusted radio-catalogue fields are escaped before they reach the
  desktop app's DOM (HTML/attribute escaping), the favicon URL is only
  ever placed in escaped data-attributes and the live `<img src>` is set
  to a Go-validated URL, and a strict Content-Security-Policy (no
  `unsafe-inline` script) means an injected handler could not reach the
  Wails Go bindings even if escaping were bypassed.
- The stream proxy refuses to fetch loopback/link-local/unspecified
  addresses (incl. the 169.254.169.254 cloud-metadata IP) at dial time,
  so a malicious station stream URL cannot turn the agent into an SSRF
  vector against the speaker's own privileged services. Private LAN
  ranges stay reachable so a user's local Icecast/DLNA stream still
  plays.
- Announcement audio (`POST /api/announce` with a `url`) is fetched only for
  a caller on the home network (`isLocalRequest`), through
  `netutil.DialGuardOutbound`: loopback, link-local, multicast and the
  speaker's own addresses are refused at dial time, on the first connection
  and on each of at most five redirects, while other LAN devices (Home
  Assistant, a NAS) and the internet stay reachable. The one loopback
  exception is a file on the speaker's own music stick
  (`isUSBLoopbackFile`). A web page, XML, SVG, JSON, a script or a picture is
  refused by its type and by its first bytes (audio that a script labels
  `text/html` passes only when its bytes are clearly audio), the clip is played
  and served
  only under a type from a fixed audio list, and `/announce/audio` answers
  only the speaker's own player over loopback, with `nosniff`. Error answers
  are fixed texts that repeat nothing of what the source said
  (`announce_source.go`).
- A music stick in the speaker (`/usb/`, docs/streaming/usb-stick.md) is
  served like any DLNA server: anyone on the LAN (`isLocalLAN`) can list and
  download its music, with no authentication. Nothing else on it can be
  reached: every path goes through `os.Root` (no `..`, no absolute path, no
  symlink out), only audio files and cover images are served by name, the
  agent's own mount is `ro,nosuid,nodev,noexec`, the firmware's read-write
  mount of a music stick is remounted read-only (never an install stick's),
  nothing is ever written to the stick, and a stick carrying any STR or Bose marker (an install stick
  with `wlan.pass`, a firmware image) is never served at all. Only the
  speaker's own stick files may be probed over loopback (`isUSBLoopbackFile`);
  every other loopback URL stays refused by the SSRF guard.
- Every URL the agent hands to the speaker's UPnP renderer or fetches
  through the stream proxy (including HLS playlist segments) is
  restricted to `http`/`https` schemes (`safeHTTPURL`), so `file://`
  and friends never reach the Bose renderer.
- The experimental Raspberry Pi speaker (`cmd/pi`, `internal/pispeaker`)
  applies the LAN and cross-origin guards to both its listeners through
  `webui.GuardHandler`: requests must come directly from the home network
  (`isLocalRequest`, no proxy headers) and state-changing browser requests
  must pass the cross-origin guard. Stream URLs are checked with
  `SafeHTTPURL`, preflighted through `netutil.GuardedClient` and played
  through a tokenized loopback-only proxy that dials with
  `DialGuardSSRF`, so the Pi's audio player cannot be pointed at loopback,
  link-local or cloud-metadata services. Private LAN stream sources stay
  reachable.
- State-changing and diagnostic webui endpoints (agent OTA update,
  reboot, WLAN reconfigure, AirPlay toggle, debug state, the webhook
  settings and their test button) only
  accept requests from private LAN source addresses, or from an
  address on one of the speaker's own subnets (`isLocalLAN`), and only
  when the request carries no proxy header (`Forwarded`,
  `X-Forwarded-For`, `X-Real-IP`, `Via` and similar; `isLocalRequest`).
  The second half exists because a reverse proxy on the LAN forwards
  internet visitors from a LAN address (discussion #2168). A proxy that
  adds none of those headers stays invisible, so publishing the agent
  through one still needs a login or a VPN in front. There is still no
  client authentication (see below), but these endpoints are at least
  source-gated. The desktop app never sends speaker traffic through an
  HTTP(S)_PROXY (`speakerProxy`), so a proxy set on the PC cannot get
  the app refused.
- Development harnesses that act or fetch on request
  (`/api/debug/native-preset-probe`, `/api/debug/marge-lab`,
  `/api/debug/probe`, `/api/debug/hold-save-test`) are off on every
  speaker and answer `404` unless the developer switch is set
  (`STR_DEV_TOOLS=1` or the `/mnt/nv/streborn/devtools` marker,
  `devtools.go`). Even then they stay LAN-only.
- **Other websites cannot change the speaker.** The LAN gate does not
  stop a web page the owner opens: its JavaScript runs in a browser that
  is on the LAN. So every state-changing request (anything but `GET`,
  `HEAD`, `OPTIONS`) passes Go's `http.CrossOriginProtection` first
  (`crossorigin.go`): a browser request whose `Sec-Fetch-Site` says it is
  not same-origin, or whose `Origin` host differs from the `Host` it was
  sent to, is refused with `403` before any handler runs. Allowed are
  the speaker's own page (same-origin on `:8888`, `:17008` and its
  `.local` name), the desktop app's webview origins
  (`allowedCORSOrigins`), `/api/agent/self-update` and
  `/api/box/stereo` (their own origin check, see below), a page a reverse proxy serves for its own host
  (`Origin` equal to `X-Forwarded-Host`, a header a foreign page cannot
  add without a preflight that is refused), and every client that sends
  no `Origin` (the desktop app's Go code, Home Assistant, the mobile
  apps, curl). `/api/agent/ssh` and `/api/agent/enable-ssh` also require
  a JSON content type. Limits: a browser dashboard served from another
  origin cannot drive the speaker (native clients are unaffected); and a
  page whose own host name resolves to the speaker's address is
  same-origin to the guard, as it always was to CORS, so the LAN gate
  is what still applies there.
- **Webhooks cannot reach the speaker's own services.** A webhook is a
  request the speaker sends to an address the owner typed in. Its client
  refuses loopback, unspecified, link-local, multicast and every address
  of the speaker itself at dial time (`netutil.DialGuardOutbound`),
  follows no redirect, and every request carries
  `Via: 1.1 str-webhook`, so any STR speaker it reaches treats it as
  proxied and keeps its LAN-only endpoints shut. UDP and Wake-on-LAN
  targets refuse loopback, unspecified, link-local and the speaker's own
  addresses; broadcast and other LAN devices stay allowed. The stream
  proxy's guard (`DialGuardSSRF`) is unchanged: it still allows the LAN,
  including other speakers, because that is where users' own streams
  and the group peers live.
- **The app updates only from STR's own releases.** The update check
  accepts only a release tag (`v1.2.3`, optionally `-preview.N`), the
  release manifest must name that same version, every artifact URL must
  sit directly under
  `https://github.com/JRpersonal/streborn/releases/download/<version>/`,
  its file name must be a plain name, and the download is verified
  against the manifest's SHA-256 (macOS additionally checks the code
  signature and Team ID before an in-place swap). The notice's manual
  download link opens only `st-reborn.de` or the project's GitHub
  releases.
- A speaker that updates itself (the phone remote's "Software update",
  `/api/agent/self-update`) installs only what the release's
  `update.json` lists, and only when its Ed25519 signature verifies
  against a key compiled into the agent. The signature covers the
  version, so an older signed release cannot be passed off as newer, and
  the agent refuses anything not newer than what it runs. Each download
  is checked against the signed SHA-256 and size before the final byte
  reaches the install handler, so a tampered or truncated file is
  discarded without being renamed into place. The endpoint is LAN-gated
  like the OTA upload; what a LAN client gains is the ability to start
  an update to the official latest release, not to choose its content.
  "Update all speakers" adds no new trust: the phone page (or, as a
  fallback, the speaker serving it) only asks each peer to run that same
  self-update, one at a time, and every peer verifies the release itself
  and applies its own LAN gate. When the serving speaker does it, peers
  come from its peer list only, must be bare private LAN addresses, are
  reached on the two agent ports through the dial-time SSRF guard, and no
  redirect is followed.
- **The two cross-origin openings.** So that the phone page served by one
  speaker can drive the others, `/api/agent/self-update` and
  `/api/box/stereo` (and no other path) answer CORS for an `Origin` that is `http://` plus a LAN host:
  a private or link-local IP literal, an address on one of the speaker's
  own subnets (the rule `isLocalLAN` applies to callers), or a bare local
  name (single label or `.local`). The origin is echoed exactly with
  `Vary: Origin`, only `GET, POST, OPTIONS` and `Content-Type` are
  allowed, and a preflight that asks for Private Network Access gets
  `Access-Control-Allow-Private-Network: true`. Never `*`, never `null`,
  never loopback, never a public or dotted name. The caller's own
  address still has to pass the LAN gate, and a POST from any other
  browser origin is refused with 403 before it acts (a missing CORS
  header would only stop the page from reading the answer, not the
  speaker from acting on a simple POST). Limits: any page that really is
  served from a LAN address (another device's web interface, a router
  page with a script injection) can start an update to the official,
  signed latest release on the speakers it can reach, which is exactly
  what any LAN client could already do with curl; it cannot choose what
  is installed. A DNS-rebinding page arrives with its own (public) origin
  and is refused; one that rebinds onto the speaker's own address is
  same-origin by definition and was never stopped by CORS.
  On `/api/box/stereo` such a page can pair this speaker with one it has
  in its own peer list, or with the speaker that served the page, and only
  when both are a SoundTouch 10 that is in no pair and no group. Its other
  two actions carry no document: the speaker writes down, or drops, a pair
  record only when its own firmware (and for writing, the partner's too)
  confirms it. Separating a pair is not reachable from another origin.
- **Two drivers.** A phone run claims a random token on the serving
  speaker (`run-claim`, renewed while it walks, expiring after 20
  minutes without renewal). While it is held, a second phone cannot
  claim a run, and `install`, `engine` and `install-all` on that speaker
  without the token answer 409, so nobody reboots the serving speaker in
  the middle of the run. Every peer refuses a second install while its
  own one runs. The token is not a credential: the status shows that a
  run is going, never the token.
  See [`SELF-UPDATE.md`](SELF-UPDATE.md).

## Inherited speaker firmware caveats

STR runs on top of stock Bose SoundTouch firmware. STR does not
remove pre-existing weaknesses of that firmware. Users on a shared
or untrusted LAN should be aware of the following before installing
STR:

- The speaker's stock firmware exposes a small number of services on
  the LAN (HTTP control on `:8090`, WebSocket on `:8080`, UPnP on
  `:8091`, a service console on `:17000`) with no client
  authentication. Any device on the LAN can control playback. Through
  the console it can also change the speaker's configuration, restart
  the speaker and open SSH. This is unchanged by STR. On the SoundTouch 10 the
  firmware's own firewall limits this to the speaker's subnet. When that
  firewall comes up without its "accept my subnet" rule, STR puts the same
  rule back (`fw_heal_lan_accept` in `usb-stick/run.sh`), never a wider one.
- The speakers ship with a passwordless `root` account, and Bose's
  init starts an SSH service when a `remote_services` marker is
  present on a mounted USB stick. STR follows that gate: SSH is open
  while the STR stick is inserted (install / recovery / diagnostics)
  and closes again on the next stickless reboot; STR no longer
  forces SSH open on every boot. The SSH switch in the speaker's
  settings (`/api/agent/ssh`) sets `/mnt/nv/streborn/enable-ssh`; a
  `/mnt/nv/remote_services` marker has the same effect. A reboot does
  not close SSH in that case. The desktop
  app's yellow banner reflects the actual SSH state the agent
  reports: it recommends a restart while SSH is still open after the
  stick was pulled, and shows a distinct notice when the persistent
  marker is set.

- **The agent can also be asked to open SSH, by anyone on the LAN.**
  `POST /api/agent/enable-ssh` writes the `remote_services` marker and
  starts sshd, and its only gate is that the caller's address is on the
  local network. There is no authentication, and the root account has no
  password, so any device already on the network can obtain a root shell
  on the speaker. The endpoint exists because the desktop app needs it to
  uninstall STR from a stickless speaker, which otherwise cannot be
  undone without opening the box up.

  This is worth stating plainly because it is easy to describe STR as
  "keeping SSH closed" and be wrong: besides the stick there are ways in
  that need nothing but LAN access. `/api/agent/ssh` is open in the same
  way, and it keeps SSH open across restarts. `/api/agent/update` and
  `/api/agent/sidecar` replace the agent and the Spotify engine, so they
  also let a LAN device run its own code on the speaker.

  A speaker without STR is not closed to this either. The firmware's own
  console on `:17000` can switch SSH on without a stick and without a
  login, and the desktop app installs STR that way
  (`desktop-app/telnet_enable_ssh.go`). So root access from the LAN does
  not begin with STR. What STR adds is a second way, and it is simpler and
  more dependable: one request opens SSH at once, while the console way
  needs several steps and a restart and does not work on every speaker at
  every attempt. On the SoundTouch 10 it also reaches further: the
  firmware's firewall limits the console to the speaker's own subnet, while
  STR opens its own ports to every subnet and the agent accepts any private
  address.

  The practical mitigation is the same one that covers the unauthenticated
  firmware services: keep the speakers on a network segment you trust. A
  segment, not a guest network, since guest networks usually isolate
  clients from one another and that breaks discovery and multiroom.

- **The Wi-Fi passphrase can be read back from the speaker.** On the
  older chassis (Portable, the older SoundTouch 20 and 30) the stock
  setup service on `:17000` answers a configuration read of the radio
  chip's stored profile with the passphrase in clear, again without
  authentication. The firmware also writes the passphrase into its own
  system log while it verifies a newly added network. STR cannot close
  the first: the service belongs to the firmware. It does keep the
  second out of everything it publishes: the agent drops every
  passphrase, password and PSK value from the firmware log lines it keeps
  for `/api/debug/state` and the diagnostic bundle, on the speaker,
  before anything leaves it (measured on a Portable, 2026-10-14).

If your speaker is on a network with untrusted devices (guest Wi-Fi,
shared student housing, public-facing IoT segment), put it on a
dedicated VLAN or trusted SSID before installing STR ([VLAN-SETUP.md](VLAN-SETUP.md)
shows how). The same advice applies whether or not STR is installed.

## Supplied certificate roots

Some speakers were manufactured with a certificate store that is missing widely
used authorities. On the `scm` chassis, `/etc/pki/tls/certs/ca-bundle.crt`
carries 2 certificates where the `sm2` chassis carries 166, and the thin set
lacks DigiCert Global Root G2 and ISRG Root X1. Such a speaker refuses most
https radio stations, and the Spotify engine fails on its first call. The file
belongs to the read-only firmware and a factory reset does not touch it. Bose
no longer makes new firmware. Its last images are still on its download server,
but STR knows of none that brings a longer list.

The agent therefore carries a pinned set of public root certificates
(`internal/tlsgen/extraroots.pem`, Mozilla's roots via the curl project, see
[THIRD-PARTY-NOTICES.md](../THIRD-PARTY-NOTICES.md)). At startup it reads the
speaker's own stores, appends only the roots that are genuinely absent, writes
the result to tmpfs and points its own process at it with `SSL_CERT_FILE`. The
Spotify engine inherits that through the environment.

What this means for trust:

- **The speaker's own trust is unchanged.** Nothing is mounted, nothing under
  `/etc` is modified, nothing is written to NAND. The Bose firmware, its app
  and its native services keep exactly the certificate authorities Bose
  shipped, and remain as limited as before.
- **It is additive, never subtractive.** `SSL_CERT_FILE` replaces only the file
  half of Go's certificate loader; the directory scan is governed by
  `SSL_CERT_DIR`, which STR never sets. The composed bundle is the speaker's
  own store plus the missing roots, and it is read back and counted before it
  is used: if it would hold fewer usable certificates than the store it was
  built from, it is discarded and nothing changes.
- **The set is frozen between releases.** An authority that is distrusted after
  a build keeps being trusted by STR's own connections until the speaker is
  updated. The set is deliberately short so it can be reviewed, and
  authorities that the wider ecosystem is retiring are not included.
- **It can be refused.** A file at `/mnt/nv/streborn/no-extra-roots` stops it,
  and the diagnostic reports whether anything was added and why not.

## STR survives a Bose factory reset

A Bose factory reset clears what the firmware itself owns: its preset
database, the account, the friendly name and the Wi-Fi profile. It does not
touch `/mnt/nv/streborn/`, and that directory holds everything STR consists
of on the speaker: the agent binary, the boot hook (`run-override.sh`), the
per-speaker CA and its private key, the preset store, the persisted Spotify
credential, the speaker's own Deezer login if it had one (kept from the
firmware's `Sources.xml`, registered by the firmware, or copied from another
speaker on the owner's press, plus up to three older ones it replaced, see
`docs/streaming/deezer.md`), the Pandora, iHeartRadio and other
cloud-service logins kept from that same file (`kept-logins.json`, see
`docs/streaming/us-services.md`) and the SSH opt-in
marker if one was set. After a factory reset the
speaker boots straight back into STR.

What that means for an owner:

- **Taking a Spotify login off a speaker.** The desktop app's Spotify tab
  has **Spotify accounts → Remove Spotify logins** on each speaker's row. It
  deletes every Spotify login the speaker keeps (the active one, the copies
  per account and the refused one) without removing STR; the next tap in the
  Spotify app logs the speaker in again (docs/streaming/spotify.md, #2533).
- **Passing a speaker on.** A factory reset alone hands the next owner a
  speaker that still runs STR, with the previous owner's presets and, if
  Spotify was used, a stored Spotify credential on its NAND, and a kept Deezer
  login if the speaker had one. Before a speaker
  changes hands, use Speaker Settings → **Remove STR** in the desktop app. It
  deletes `/mnt/nv/streborn/` and the boot hook and returns the speaker to
  stock firmware; **True Factory Reset** then clears the Bose side as well.
  The dialog can also put back the Bose settings from before STR, with the
  logins they held. That box is unticked and stays so when the speaker goes
  to somebody else.
- **The copy of the Bose settings on your computer.** The first install of STR
  on a speaker keeps a copy of the firmware's own settings folder in the app's
  config folder (`bose-backups/`, #2829). It holds the logins of the music
  services, so the file is readable by your user account only, is never part
  of a diagnostic file and never leaves the computer. The files with the Wi-Fi
  password are left out. Delete the file to be rid of the copy.
- **A speaker that came from somebody else.** If it already runs STR, the
  desktop app shows it as an STR speaker. Remove STR and install it fresh, so
  the CA, the stored credential and any SSH marker are your own.
- **Recovery.** The persistence is deliberate: it is what lets a factory reset
  repair a confused Bose state without losing the install. It is also why the
  SSH opt-in marker is a file in that directory and not a firmware setting: a
  marker set once stays set until it is switched off in the app or STR is
  removed.

STR does not try to detect a factory reset and wipe itself. A reset is the
first thing owners are told to try when a speaker misbehaves, and an install
that destroyed itself on that step would turn every support case into a
reinstall.

## Hardening roadmap

SSH is closed in normal operation since v0.9.91 (the boot script stopped
forcing it in v0.8.1; an agent regression that reopened it on every boot was
fixed on 2026-09-28): it opens with the install stick, the opt-in marker or
a request from the LAN, as described above. What remains is tracked in
discussion [#1589](https://github.com/JRpersonal/streborn/discussions/1589):
protecting the agent's update, engine and SSH endpoints, while playback
control stays open to every device on the LAN. For users who prefer
network-level isolation, [VLAN-SETUP.md](VLAN-SETUP.md) walks through putting
the speakers on their own VLAN (pfSense example, contributed in #2549).

The corresponding code lives under `internal/autopair/`,
`internal/tlsgen/`, `internal/hosts/` and in `usb-stick/run.sh` (firewall
rules, the `/etc/hosts` and trust-store bind mounts, SSH bring-up).
`usb-stick/setup-tls.sh` and `usb-stick/iptables-setup.sh` are legacy: they
are still copied to the stick but no boot script calls them. Changes to
those paths require coordinated review per `.github/CODEOWNERS`.

## What STR does not do

- STR does not encrypt traffic between the desktop app and the
  stick. Both sit on the same LAN, and the LAN is the trust
  boundary.
- STR does not authenticate clients of the agent web UI. Any device
  on the LAN that can reach the agent (`:8888`, or `:17008` on
  whitelisted/BCO-chassis boxes) can edit presets, trigger playback,
  replace the agent or the Spotify engine, and open SSH.
  What it does refuse is a state-changing request a browser sends for a
  page from another origin (see "Other websites cannot change the
  speaker" above).
- STR does not sandbox the desktop application. It runs with the
  privileges of the user who launched it.
- The Raspberry Pi speaker daemon (experimental) does not sandbox mpv or
  ffplay and does not use root. Its `:8888` and `:8090` listeners are
  LAN-only and unauthenticated; do not expose them to the internet.
- STR does not attempt to verify the integrity of the stock speaker
  firmware. If the firmware is compromised, STR cannot detect it.

These are documented limitations, not bugs. If you need any of these
properties, isolate the speaker on its own network segment.

## Reporting

Security reports go to the address listed in
[`SECURITY.md`](../SECURITY.md), not to a public GitHub issue.
