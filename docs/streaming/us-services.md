# iHeartRadio and Pandora on US speakers

Status: **automatic on US speakers, untested against the live services.**
Tracking issue #243, call for testers in idea #1101. Background on
Pandora's second route (an engine inside STR) is in
[`pandora.md`](pandora.md).

A US owner reported that iHeartRadio and Pandora still work in the Bose
SoundTouch app after the cloud shutdown. Both clients live in the speaker
firmware and talk to iHeart and Pandora directly. What they lost is the
account bookkeeping around them, and that bookkeeping now runs through
STR's stand-in for the Bose cloud. Before this change the stand-in shut
both services on every speaker the moment STR was installed.

## How the firmware handles these sources

| | Pandora | iHeartRadio |
|---|---|---|
| source type (`/sources`, `serviceAvailability`) | `PANDORA` | `IHEART` |
| provider id in the source-provider catalogue | `1` | `16` |
| id STR gives it in the account documents | `200` | `201` |

1. The firmware asks the cloud which services are available
   (`serviceAvailability`) and keeps a service off while the answer says
   so.
2. When an account is added (in the Bose app, or through the speaker's
   local `POST :8090/setMusicServiceAccount`), the firmware registers the
   source with its cloud: `POST /streaming/account/<id>/source` with the
   provider id above, the account name, and a `<credential>` element.
3. On every boot it rebuilds its source list from the account document
   (`GET /streaming/account/<id>/full`) and drops any source that
   document does not name.

STR used to answer step 1 with "Pandora unavailable, geo-restricted" (a
value copied from a German speaker) and no iHeart entry, filed step 2 as a
media server, and named neither source in step 3.

## Which speakers count as US

The agent decides from data it already has (`internal/region`):

1. the STR region, the country picked in the setup wizard or later in the
   app (`region.txt`, `PUT /api/region`). It wins whenever it is set;
2. otherwise the firmware's own `countryCode` from `:8090/info`, which
   Bose set at the factory or during the original Bose pairing.

The `countryCode` is cached in `/mnt/nv/streborn/box-country.txt`
(written only when it changes) because the firmware asks for service
availability early in its boot, before the agent has read `/info`.

`GET /api/agent/version` reports the result as `region` (for example
`US`) and `regionSource` (`str` or `box`). Both are omitted while the
country is unknown.

A US speaker owned by someone who set a different country in the wizard
is treated as that country, on purpose: Pandora and iHeart decide by the
listener's IP address, and the wizard country is where the owner says
they listen.

## What changes

On a **US speaker**, automatically:

- `serviceAvailability` reports `PANDORA` available (no geo-restriction
  reason) and adds `IHEART` as available;
- the firmware's registration of either source (step 2) is answered the
  way Bose did (`201`, `METHOD_NAME: addSource`, the source echoed back)
  and stored in `/mnt/nv/streborn/pandora-source.json` or
  `/mnt/nv/streborn/iheart-source.json` (mode 0600, on the speaker only);
- `/full` and the account source list carry the stored sources on every
  boot. The credential the firmware sent is only handed back to the
  speaker itself (loopback); any other LAN client sees it masked.

**Everywhere else** nothing changes, byte for byte, unless the opt-in
marker `/mnt/nv/streborn/pandora-optin` exists (the Pandora test from
#1140). The marker now enables both services, which lets a tester in
another iHeart country try it.

iHeart's own country lookup at `api2.iheart.com` is not touched. It goes
to iHeart directly, and answering it locally was considered and dropped
(see `docs/FIRMWARE-NOTES.md`).

## Accounts the speaker already had

The first time STR starts on a speaker it records the speaker's own
`/sources` list (`internal/boxsnapshot`). Any `PANDORA` or `IHEART`
entry in it, with its account name, is written to the reflect file
(`/mnt/nv/streborn/reflect-sources.json`), and `/full` names it from the
first boot on, the same mechanism that keeps Deezer accounts alive.

**Builds before the kept-login change carried the account over by its
name only.** `/sources` never shows the login, so `/full` named the
carried-over source with an empty `<credential>`. The firmware rebuilds
the source from `/full` at every boot, so after the first restart under
STR it lost the login: a field report (#2273, an ST10 on v1.11.1, 4
speakers) showed every Pandora play answering `1036 "Pandora currently
logging in"` and then `1007 PANDORA_LOGIN_ERROR` until the account was
signed in again in the STR app. Two plain Connect attempts did not help on
that build; Disconnect followed by Connect did. That is most likely the
`1024 SOURCE_ALREADY_EXISTS` refusal described below, which Connect
handles by itself since v1.13.0 (removal of the old entry, then a second
sign-in), for Pandora and iHeartRadio alike.

**Since the kept-login change** the agent also keeps the login the
speaker's own `Sources.xml` holds for the service, the way it keeps a
Deezer login (`internal/marge/keptlogins.go`):

- Once per start, before the stand-in answers the firmware, the agent
  reads `Sources.xml` and keeps every `PANDORA`, `IHEART` (and other
  carried-over cloud service, except Deezer, which has its own store)
  entry that has both an account and a secret in
  `/mnt/nv/streborn/kept-logins.json` (mode 0600, on the speaker only).
  An unchanged login is not rewritten; a login the firmware later drops
  from its file stays kept, since the kept copy may then be the only one.
- `/full` hands the kept login back as the `<credential>` of the
  carried-over entry with the same service and account, to the speaker
  itself only (loopback); any other LAN client sees `***`. A kept login
  never adds a source by itself: without a carried-over entry, or for
  another account, `/full` is unchanged.
- Disconnect (and the removal a Connect makes over an older entry)
  deletes the kept login of that service.
- Once the firmware registers the source with the stand-in (step 2), the
  stored registration replaces the carried-over entry, as before.

It is not proven yet that the secret in `Sources.xml` is what the
firmware posts when it registers the source. Two checks settle it, and
each logs only a yes or no (never a value or a hash):

1. When the firmware registers a service and account STR keeps a login
   for, the posted credential is compared with the kept one
   (`kept logins: the speaker registered a service it had a kept login
   for, compared the two` with `match` and `sameType`).
2. At the agent start, when the firmware registered that service and
   account with the stand-in before, the `Sources.xml` secret is compared
   with the registered credential (`kept logins: the speaker's own login
   compared with the one it registered`). This one compares the same
   login and outranks check 1, which may compare a fresh login with an
   older one.

A `no` turns the hand-back off for that service, which is the behaviour
of the builds before this change. Each outcome is logged once and kept in
the store, and both show in the `kept_logins` debug section.

So an account the speaker already had should play right after the first
restart under STR, but until a field bundle shows `match: true` for a
service this is expected, not confirmed. If the speaker lost the account
anyway, re-link it. In the Bose app if it still offers that, or through
the agent:

```
curl -s -X POST -H "Content-Type: application/json" \
  -d '{"user":"you@example.com","password":"your-password"}' \
  http://192.0.2.1:8888/api/pandora/account

curl -s -X POST -H "Content-Type: application/json" \
  -d '{"user":"you@example.com","password":"your-password"}' \
  http://192.0.2.1:8888/api/iheart/account
```

Both call the speaker's own `setMusicServiceAccount`. The Pandora form
(`displayName="Pandora Music Service"`) is the one the firmware's own
flow uses. The iHeart form (`source="IHEART"`,
`displayName="iHeartRadio"`) is unverified: if the speaker refuses it,
the error is passed back, and linking in the Bose app is the way.

A speaker can also keep an older sign-in of the account (typically made
with the Bose app) in its `Sources.xml` without listing the service in
`/sources`, and then refuse every new sign-in of that account with `1024
SOURCE_ALREADY_EXISTS` (#2324, an ST10 with a Bose-era iHeartRadio
sign-in). The agent answers that refusal by removing the account being
signed in (the same removal as Disconnect, which also drops STR's own
record of it) and trying the sign-in once more. When the speaker still
refuses, or will not remove the old entry, the answer is 502
`account-exists`, and the app offers "Remove the old sign-in and sign in
again" next to the error.

Some speakers keep refusing even when nothing is left to remove (#2324,
a freshly rebooted ST10): every candidate removal answers `1047
SOURCE_ALREADY_REMOVED`, the speaker's own `Sources.xml` holds no entry of
the service, and the retried sign-in still answers `1024` within
milliseconds. The block then sits inside the firmware, and offering the
removal again only loops. So when no removal removed anything, none was
refused, and the store was read and holds no entry of the service, the
answer is 502 `account-blocked` instead. The app says the firmware blocks
the account, offers no removal, and suggests another account for that
service on this speaker.

The password goes straight from the request to the speaker's `:8090` API
and is never written or logged by STR.

## Starting a station without the Bose app

Confirmed end to end on 2026-10-11 by a SoundTouch 30 owner outside the US
(region set to United States in STR, the speaker routed through a US VPN on
the router): account linked with `POST /api/pandora/account` above, the
station list read from the speaker, one station started, then held on a
preset key, which STR stored and which plays from the key since.

The Bose app used to browse the stations. Without it, two calls to the
speaker's own API do the same (Pandora; iHeartRadio untested):

```
# list the account's stations
curl -s -X POST   -d '<navigate source="PANDORA" sourceAccount="you@example.com" menu="radioStations" sort="dateCreated"><startItem>1</startItem><numItems>50</numItems></navigate>'   http://192.0.2.1:8090/navigate

# start one: send a <ContentItem ...>...</ContentItem> block from that answer as it is
curl -s -X POST -d '<ContentItem ...>...</ContentItem>' http://192.0.2.1:8090/select
```

`sourceAccount` is the account the speaker lists for `PANDORA` in
`:8090/sources`. Once a station plays, holding a preset key on the speaker
stores it (see Presets below). The STR app does both steps itself (see
"In the STR app").

## Presets

A Pandora or iHeartRadio station can live on preset keys 1 to 6
(discussion #1101). STR stores it as a preset of type `native` that
carries the speaker's own ContentItem (`native`: source, sourceAccount,
location, itemType, itemName, containerArt) and the service name as the
`source` badge. STR never plays or proxies these stations; the firmware's
own client does.

- **Holding the key on the speaker** while such a station plays: the
  firmware PUTs the item to the stand-in, STR keeps it and answers with the
  preset record (its source element is the registered Pandora/iHeart source
  from `/full`). A station already on another key is refused, as for radio.
- **Hold-to-save in the desktop app or the phone remote**: the app sends
  `{"type":"native","name":...}` and the agent reads the exact item from the
  speaker's `:8090/now_playing`.
- **Pressing the key** on the speaker: the firmware plays it itself, STR
  stands back. **Tapping it in an app**: STR hands the stored item to the
  speaker's `/select`.
- **Reconcile**: a key the speaker already holds with the stored item is
  never rewritten. A missing or overwritten key is written back with
  `ws AddPreset <SOURCE> <type> <location> "<name>" <account> <slot>`, only
  while the speaker lists the source as `READY`; otherwise it is logged and
  left alone (never deleted). A refused write is retried after an hour.

The account: the speaker's own store record (the flat
`<preset><sourceid>..<name>..<username>..` body) names no account. Its
`<username>` repeats the station name (observed on an ST20, #1101: Pandora
with sourceid 100, iHeartRadio with sourceid 201), so STR stores the item
without one. Every write-back and every `/select` fills in the account the
speaker itself lists for the service in `:8090/sources` (a stored account is
kept only when the speaker lists it). v1.0.4 and v1.0.5 stored the station
name as the account, which the speaker refused on `/select` (1005
UNKNOWN_SOURCE_ERROR) and its command line could not carry, so the key was
gone after every reboot; those presets heal without being saved again.

Known limit: an iHeartRadio location is an XML fragment
(`<IHeartCILocation id=".." locationType="LIVE_STATION" />`) with spaces and
quotes, which `ws AddPreset` cannot carry. Such a key cannot be written back
after the speaker drops its presets on a reboot; tapping it in an app still
works through `/select`.

Every store request for a source other than STR's own radio is logged at
INFO as `marge preset store: the box asked to keep a non-radio item` with
all fields (account masked).

## In the STR app

- **Music services tab, "Pandora & iHeartRadio" section** (until December
  2026 a card in Speaker settings, which now keeps one line that leads
  there): for the selected speaker, a heading line that says where both
  stand, then per service where it stands (not connected, connected as the
  masked account, ready), e-mail and password with Connect, and Disconnect
  once an account is on the speaker, or while STR still carries over one
  from before STR that nothing signed in since, whether or not the speaker
  lists it (#2324). The section is open on a US speaker and
  folded elsewhere (open again once the owner switched the opt-in on);
  outside the US it says that both services only play from a US connection
  and offers the opt-in switch. iHeartRadio is marked experimental. The
  password goes from the form to the agent and on to the speaker; neither
  the app nor the agent keeps it.
- **Find stations, "Pandora"**: appears next to Top and Favorites while the
  speaker lists `PANDORA` as `READY`. It lists the account's stations with
  their art; each one can be played, or put on a key (the app starts the
  station, waits until the speaker plays it, and then saves the key from
  now-playing, see Presets above). New stations are created in the Pandora
  app.
- **Phone remote, Find tab**: the same list with Play, shown only when the
  agent can list the stations.

There is no station search or station creation in STR.

## Agent endpoints (LAN only)

All on the agent's web port (`:8888`, or `:17008` on speakers that use
the redirect, see `docs/MODEL-VARIANTS.md`). POST bodies must be JSON.

| Call | Effect |
|---|---|
| `GET /api/us-services` | region, the availability list as served, the stored sources (masked), the recent registrations, and the firmware's own `PANDORA` and `IHEART` lines from `:8090/sources` |
| `POST /api/us-services` `{"enabled":true}` | create the opt-in marker (`false` removes it); only needed outside the US |
| `POST /api/pandora/account`, `POST /api/iheart/account` `{"user":"...","password":"..."}` | call `setMusicServiceAccount` on the speaker (needs a US speaker or the opt-in); a refusal answers 502 `account-refused` (or `iheart-profileid-too-large`). `1024 SOURCE_ALREADY_EXISTS` is answered by removing that account and trying once more; still refused, 502 `account-exists`, or 502 `account-blocked` when nothing removable is left |
| `DELETE /api/pandora/account`, `DELETE /api/iheart/account` | call `removeMusicServiceAccount` with the STR registration's account, else the one `/sources` lists, else the carried-over one; delete the stored source and the reflect-file entry; answer 502 (`remove-refused`, `still-linked`) when the speaker refuses or still lists the account READY afterwards. The firmware's `1047 SOURCE_ALREADY_REMOVED` counts as removed (logged at INFO). One removal runs per service at a time: a DELETE arriving meanwhile waits and gets the same answer (503 `remove-busy` if it gives up first), so a client firing several at once (#1937) sends one removal to the speaker |
| `GET /api/pandora/stations` | the linked account's stations from the speaker's own `/navigate` (`menu="radioStations"`, paged, up to 500): name, art, location, type. The account is read from `:8090/sources` and never returned. `409` `service-off` / `not-linked`, `502` with a short reason |
| `POST /api/pandora/play` `{"location":"...","name":"..."}` | hand the station to the speaker's `/select`: the exact `<ContentItem>` the last list carried, or, for a location not in it, the same item rebuilt with the account from `:8090/sources` |

`/api/pandora` is the older name of `/api/us-services` and still works.

Error answers carry a `code` and a short reason (the firmware's error code
and name, or the HTTP status), never the speaker's raw reply: its error
envelope holds the unmasked deviceID. The full reply goes to the agent log.

## Diagnostics

- The diagnostic bundle has a `usServices` section: `region` (effective
  country, its source, and both raw inputs), `standIn` (`served`, the
  availability list exactly as answered; per service its `mode`, `us`,
  `optin` or `off`, the stored registration masked, and `carriedOver`;
  `posts`, the last 16 registrations the firmware made for either
  service, masked, with `accepted` false when the service was off), and
  `boxSources` (the firmware's own `PANDORA` and `IHEART` entries:
  `status`, `displayName`, whether an account is attached, or `absent`).
- Every stand-in request that names either service (path or body) is
  logged at INFO as `marge: US service request from the box` (service,
  method, path, body size, never the body).
- Every registration logs `marge: US service source registration from
  the box` with the service, the masked account, the credential type,
  whether a credential was present, and whether it was accepted.
- The agent's request log (`/__spy/log`) masks every `<credential>`
  value of these requests.
- The `kept_logins` section lists each login kept from `Sources.xml`
  (`type`, masked `account`, `secretType`, `from`, `keptAt`, and
  `handedBack`: whether `/full` hands it back right now) and the checks
  (`type`, `basis` `registration` or `sources-file`, `match`, `sameType`,
  `at`). It never carries a login or a hash of one.

## What a US tester should check

Replace `192.0.2.1` with the speaker's address and `8888` with `17008`
if the STR app shows that port. Turn the volume down first.

1. Install the STR release that carries this change (the first release
   after v1.0.2) and confirm the speaker plays internet radio.
2. Check the region: `curl -s http://192.0.2.1:8888/api/agent/version`
   should show `"region":"US"`. If it shows another country or none, set
   it: `curl -s -X PUT -H "Content-Type: application/json" -d
   '{"country":"US"}' http://192.0.2.1:8888/api/region`.
3. Restart the speaker from the STR app ("Restart speaker") so the
   firmware asks for service availability again.
4. `curl -s http://192.0.2.1:8090/sources` and note the `PANDORA` and
   `IHEART` lines and their status (`READY` or `UNAVAILABLE`).
5. Open the Bose SoundTouch app: are iHeartRadio and Pandora listed, do
   your old presets for them play, can you browse and pick a station?
6. If a service is missing or `UNAVAILABLE`, link it again (Bose app, or
   the `curl` calls under "Accounts the speaker already had"), wait a
   minute, and repeat step 4.
7. Restart the speaker once more and check that the services are still
   there (step 4) and still play.
8. Save a diagnostic from the STR app ("Save diagnostic log" at the
   bottom) and attach it to idea #1101. It never contains a password; the
   account name is masked.

How to read the result:

- Both `READY` and playing after a restart: done, nothing else is needed.
- A service stays `UNAVAILABLE` and `posts` is empty: the firmware never
  registered it. Most likely the service no longer accepts the Bose
  partner login.
- `posts` has entries but the source does not reach `READY`: the firmware
  wants something more from the stand-in; the logged paths tell us what.
- `kept_logins.checks` with `match: false` for a service: the secret in
  `Sources.xml` is not what the firmware registers, so STR stopped
  handing it back for that service and a carried-over account needs one
  Connect after the first restart, as before.
