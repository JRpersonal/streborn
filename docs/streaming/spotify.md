# Spotify Connect: integration spike

Status: shipped. Spotify Connect went live as a beta in v0.7.0 and has been
hardened through the v0.9.x line (go-librespot sidecar, see the decision
update below); #78 carries the history. The rest of this document is the
spike trail plus the shipping notes, kept for the reasoning behind the
architecture.

## TL;DR (updated after live testing)

**What ships: STR's own Spotify Connect receiver (go-librespot) on the
speaker, shown in the Spotify app as "<name> (STR)".** It is the only entry
that can put a playlist on a preset key. The speaker's native entry still
plays on boxes that had a Spotify account linked before the Bose cloud shut
down (live-verified on a taigan Portable, 2026-06-04: now_playing
`source="SPOTIFY"`, the box connected to Spotify's AP on port 4070) and is
not touched by STR. The rest of this document is the spike trail, and its
older sections describe plans that the shipped engine has since replaced.

## Known limitation: accounts in Spotify's PlayPlay-DRM cohort (2026)

Since roughly December 2025 Spotify has been forcing a per-account DRM
migration: affected accounts get **every** legacy AES audio-key request
refused with `code 1`, while other accounts on the same device, track, and
network keep playing. Newer accounts (created from about 2024 on) are hit
most often, but account age is not a reliable rule: an account from 2022
(#1077, 2026-11-21) and one more than eight years old (#1737) were refused
too, as were older accounts reported on librespot-org/librespot#1649. This hits
every open-source Spotify Connect client (go-librespot, librespot-org,
spotifyd); official/eSDK partner clients use the licensed PlayPlay path
and are unaffected, so the box's NATIVE Spotify Connect keeps working for
exactly the accounts that fail on STR's engine.

Spotify's own answer, relayed from Spotify support in the Volumio forum
(community.volumio.com/t/2026-spotify-plugin/77605/30) and quoted by the
go-librespot maintainer on devgianlu/go-librespot#279 (2026-11-19): these
devices are "being phased out for security reasons", only accounts that
played on an eSDK v1 device within the last year can keep using them, and
new accounts can no longer be enabled. That reads "new" as new to such
devices, not newly created, and it fits the field data better than account
age: on #1077 (2026-11-23) a 2022 account that had never played on one was
refused on a Premium trial and again after a paid upgrade, while two 2020 accounts with paid Premium
history played on their first (STR) use in autumn 2026. If the statement
holds, an account keeps working as long as it plays at least once a year,
and one that pauses for longer may not come back.

The period itself is not settled. Spotify publishes no policy, and its own
answers differ: support named one year in the case above, and a Spotify
chat said the same to the reporter on discussion #2267, but Spotify's
escalation team then wrote to that reporter in December 2026 that the
window is three months for new users and for accounts without recent
playback on that specific speaker. STR's texts (`spotify.refusedWhy` in
the desktop bundles, `spRefusedWhy` on the phone remote) therefore name
no period and only say that Spotify lets an account play on such players
only if it played there recently, and enables no account that is new to
them.

Signature in the agent log: engine authenticates fine (`authenticated AP`,
`authenticated Login5`), then `failed retrieving aes key with code 1` on
every track ("skipping track ... stopping after N consecutive unplayable
tracks"), often plus `context resolve: 403` and a `429` from the put-state
fallout. Premium status does not matter; family sub-accounts created
recently (e.g. the "Basic Family" plan, which only exists since Nov 2025)
are typical victims.

There is no engine-side fix: OAuth re-login, credential resets, bitrate
and client-token changes are all documented not to help, and implementing
PlayPlay upstream was rejected as a DMCA hazard (go-librespot#317). Our
fork already carries the mitigations that exist (alternative-track
relinking, PR #267; skip-on-refusal, commit bad77f3). Discriminator for
support: another account plays on the same (STR) device while this one
does not. That proves the speaker and the engine fine and the refusal
per account; asking for the account's creation date only gives a hint. Upstream tracking: librespot-org/librespot#1649,
devgianlu/go-librespot#279. First field case: #78 (2026-08-01).

Engine builds from JRpersonal/go-librespot#9 on (#480) stop on the third
refusal in a row instead of skipping through the playlist: one
`playback_error` event (stage `session`, kind `key_denied`), the log line
`stopping playback: spotify refused the audio key for several tracks in a
row ...`, then new loads are refused with the same wording for a back-off
(30 s doubling to 5 min, cleared when a track plays). The agent handles
both generations (`internal/spotify/keydenied.go`): an older engine still
trips the five-refusal run and gets paused by the agent; a newer one trips
`AudioKeyRefused()` through its event or log line, gets no agent pause, and
a recall during its back-off fails at once with an explaining message
instead of waiting out the load timeouts.

A play that fails on a refused key is returned as an error with an
`AudioKeyDenied` method (`spotify.IsAudioKeyDenied`), whichever of the two
messages explains it. The app recall asks that method before its last-attempt
re-play (`webui.isSpotifyKeyDenied`); it used to look for the words "audio key
denied", which the back-off message does not contain, so a play refused during
the back-off was answered with another play (discussion #1947).

`AudioKeyRefused()` lasts ten minutes, or until the engine delivers real
audio again, whichever comes first (discussion #1930: the notice used to
outlive a preset that played). That first audio page also resets the
five-refusal run, so refusals on either side of a track that plays never add
up to a run, and a refusal after it is reported again at once
(`noteKeyRefusalStreamedLocked`). The `spotify_auth` debug section carries
the run, the timestamps of each source and of the last clear. For the apps
the speaker also keeps
a sticky, per-account record (`internal/spotify/accountrefused.go`,
discussion #1671): each refusal episode (either trip above, deduplicated
within the 30 s run gap of one engine run) asks the engine once which account is logged in
and stores it in `sp-accounts/refused.json` beside `names.json` and
`plans.json`, written only when an account is added or removed. The first
audio page the Ogg drain sees for that account (real decoded audio, which a
refused account never produces) removes it again. Both lookups run in the
background a moment after the event, and both keep to the engine run the
event happened in (`accountOfRun`): when the engine restarted in that moment
(a recall switching to another account's key, the usual next press after a
refusal), the account that run was seen as is used, or nothing, never the
account the restart logged in. Up to v1.17.1 the refusal went to the account
switched to, and since that account's keys then fell back to an account that
works, it never played here again to clear the record (discussion #2516). The
debug section's `refusedAccountsSince` says when each record was written. `/spotify/info` reports
`accountRefused` (true only for the account logged in now) and
`accountRefusedName`. The desktop app shows a short notice in the
now-playing area while STR's Spotify is the source, in the UI 2.0 Spotify
accounts card, and, unfolded and whatever the speaker plays, under the lead
of the Spotify section of Music services for the selected speaker; the
phone page under its now-playing line while STR's Spotify is the source.

`/spotify/info` names accounts by their Spotify user ID (`account`, and the
keys of `accountNames`). A client built on it should not show the full ID: it
opens the account's public profile page, and it travels on in screenshots and
support posts. Show the name from `accountNames`, and where no name is known
the first six characters with an ellipsis ("Account 316r7m…"), as the app does
(`spotifyAccountLabel` in `desktop-app/frontend/src/spotifyaccountlabel.js`).

The Music services place exists since 2026-12-06 because a reporter (ST20,
v1.12.1, `audioKeyRefused` true, her account in the ST10's
`refusedAccounts` too) saw no explanation anywhere. Three gaps can each
explain that:
the now-playing notice only shows while the selected speaker reports STR's
stream, which a failed key press usually leaves behind (standby or the
previous source); the classic layout had no other place at all; and
`accountRefused` is only reported for the account logged in NOW, so once a
key fell back to another, working account (`keyaccount.go`, choice reason
`refused`) the speaker that recorded her account said nothing, and the
ten-minute `audioKeyRefused` was gone soon after. The panel closes the first
two. The third is closed since 2026-12-07 by `blockedAccounts`
(`internal/spotify/blockedaccounts.go`): `/spotify/info` lists every account
the speaker knows Spotify blocks, logged in or not, as `{account, kind,
free}` by id. `kind` is `refused` (in `refused.json`; `free` when the
remembered plan is free/open; also the account logged in now while its plan
is free/open and `refused.json` does not list it, see below) or `loginRejected` (the login set aside in
`rejected-credential.json` by `credreject.go`, while no newer login of that
account is on the speaker and the engine is not logged in as it; only the
most recently rejected login is kept, so this names one account at most, and
a rejected login is not listed again as refused), or `noLogin` (a Spotify key
on the speaker is saved under the account and the speaker holds no usable
login of it: Spotify ended it before the one `loginRejected` names, or the
speaker never had one; listed while somebody is logged in, and while nobody is
although the speaker keeps a login, never for the account logged in or one
already listed, `keyloginmissing.go`, discussion #1077). The desktop app draws `noLogin` as "Not signed in on this speaker" and
a `loginRejected` account a key here uses as "Spotify ended this login", both
with the keys in the name and the tap that signs the account in on the same
line; older apps skip the unknown kind. Absent when nothing is
blocked and on older agents. The desktop app names each entry from
`accountNames` (never the id, #2318; "an account without a known name"
otherwise) with a badge: "Spotify blocks this account on (STR) speakers",
the free-account variant, or "Spotify rejected this account's login" with
the tap-the-(STR)-entry step. It draws them in the Music services Spotify
panel for the selected speaker (below the logged-in account's own notice,
which keeps that account) with the why, what still plays and the Spotify
support request with its two buttons, once, and on every speaker's row of
the UI 2.0 accounts list. The phone page lists no accounts and is unchanged.
An entry without a known name is named by the keys that play with it ("Account
of keys 2, 5"): the accounts list reads the keys (`GetPresets`) of every
speaker that reports a blocked account, once per read of the list, so this
works on every speaker's row, not only the selected one's
(`views/spotifykeysknown.js`).

A speaker can keep logins and still be unable to play any key. Once the account
that plays is removed and only accounts Spotify refuses are left, nobody is
signed in, and no start signs in with one of those (`bestStoredLogin`), while
`canRecall` stays true (discussion #2737, ST10, v1.26.4: the tab read "Has an
account" and the removed account's keys had no badge). `/spotify/info` then
says `savedLoginBlocked`, `free` or `refused` (`savedloginblocked.go`). "Free"
needs both the refusal on record and the plan the speaker read while that
account was signed in; a login nothing is on record against is never called
blocked, since the next press tries it. The Music services tab says "Needs
Premium" or "Account refused" from it. It clears when any account signs in, or
when the refused account plays again (its own key, or a tap in the Spotify app).

A key whose account is listed as `noLogin` is badged amber "Not logged in" when
nothing plays it instead: `savedLoginBlocked` with nobody signed in, a refused
account signed in, or a key with the account's own Liked Songs, which never
plays with another account. With a free account signed in it stays "Needs
Premium". A key saved without an account wears the same word under
`savedLoginBlocked`. The phone page marks the same keys. While a key waits for
a login, `/spotify/info` is read again every few seconds (`loginWaits`). A
`noLogin` key counts for that only while nobody is signed in or the account
signed in is blocked: next to a playing account, somebody else's Liked Songs
may keep the mark for good, and the usual five minutes apply.

A key saved without an account (saved while the phone played to the speaker's
native entry, not the "(STR)" one) plays with the account logged in now. When
that account is blocked, the key's badge is the amber "No account", never the
red "Blocked" with the Spotify support request: the key has no account of its
own, and playing the playlist once on the (STR) entry and saving the key again
gives it one (`spotifykeyblock.js`, the phone page's copy too, #2318).

Since discussion #2434 such a key is not created in the first place. A save
of what plays (`PUT /api/presets/<n>?save=live`, used by the desktop app, the
phone page and a held hardware key) asks the agent's save gate
(`webui/spotifysavegate.go`) after the account is stamped and before anything
is written, and refuses with `422`:

| code | when |
|---|---|
| `spotify-key-no-login` | no account to stamp (`no-account`), no live session and no usable stored login (`no-usable-login`, the recall's `CanRecall`), or Spotify rejected the account's saved login (`login-rejected`) |
| `spotify-key-account-cannot-play` | `KeySaveBlock` (`keysave.go`): the account is refused or free/open and `chooseKeyAccount` finds no account to fall back to (or the key holds that account's own Liked Songs), or the recall's plan gate (`PremiumRequiredForKeyWhy`) says the free account logged in now would play it |

The gate reads the same facts as the recall and the badge, so a key is
refused exactly when it would come up silent; an unknown plan never refuses,
and a key the speaker's fallback plays with another household account is
stored as before. The apps say what helps (connect once to the speaker's
"(STR)" entry, with a Premium account for the second code, then save again;
`preset.spotifyKeyNoLogin`, `preset.spotifyKeyNoPlayableAccount`, the phone
page's `spKeyNoLogin`, `spKeyNoPlay`). A `PUT` without `?save=live` (restore,
copy between speakers, move, rename) is never judged: the key keeps working
the moment its account plays again.

`/spotify/info` says `"keySaveGate": true` on an agent with this gate. The
desktop app then trusts a save that went through and adds no warning of its
own after it (only the once-per-run hint when the plan could not be read,
which the gate lets through). An older agent stores such a key, and the app
judges the stored key as the badge does (`keySaveNotice`,
`spotifykeyblock.js`): no login at all is `needs-login`; a key the badge
marks is the gate's own wording (`no-login`, `cannot-play`); the logged-in
account's `premiumRequired` counts only when that account is the key's (or the
key has none) and the speaker does not list it with a fallback
(`needs-premium`). Before this, "needs Premium" read only the account logged
in now and showed for a key another household account plays.

A notice in a key's line (UI 2.0 key tiles, `ui2radio.js keyReport`) and in
the key editor's outcome line answers one action: a done leaves after 6 s, a
warning or an error after 20 s (`KEY_NOTE_FADE_MS`, as on the phone page),
and a tile's line also leaves as soon as the key's content or badge changes.
The badge is what stays while it is true (#2434: a save notice was still on
the key half an hour later).

Both records (`refused.json` and `rejected-credential.json`) are wiped once
per speaker by the first agent start with `ResetStaleRefusalsOnce`
(`refusalreset.go`, marker `/mnt/nv/streborn/spotify-refusals-reset-v1`):
many were written by engines before the Login5 fix (v1.14.0) for accounts that
play with the fixed engine, and neither record expires on its own. The
set-aside login is renamed to `rejected-credential.json.before-reset-v1`, not
deleted. A real refusal is recorded again on the next press of a key of that
account. Not so for the account logged in now when its plan is free/open: the
recall gate refuses its keys before the speaker is woken ("recall needs
Premium, not waking the speaker"), the engine is never asked for an audio key,
and nothing is recorded. A second wipe, of `refused.json` alone (marker
`spotify-refused-reset-v2`), runs once on the first start with the run-bound
lookup above, because records filed under the wrong account before it cannot
be told apart. The first wipe left one thing behind: the account's copy in the
per-account store, which credreject.go renames to `<account>.json.rejected`
together with the refused login. A key of that account then found no copy
("no stored credential for account, playing with current"), played with
whoever was logged in, and never met the refusal again, so the account came
back only by a new tap from its owner's phone (discussion #1077, 2026-12-18:
a household member's login, stored on two speakers in November, was gone from
both while its plan stayed). A third step (marker
`spotify-set-aside-copies-reset-v3`, `setasidecopies.go`) renames those copies
back once, except the one `rejected-credential.json` holds now and any account
that has a newer copy; a refusal that is real sets it aside again on the next
press, with the badge. The "no stored credential" line says `setAside=true`
when such a copy is there. After the first wipe such a key had lost its badge for good
and a press only showed the short "needs Premium" outcome (#2318, v1.16.0), so
`blockedAccounts` lists that account as `refused` + `free` from its plan alone
(`freeActiveAccountLocked`); the entry leaves by itself once Spotify reports
Premium for it. "Check again" in the app only re-reads `/spotify/info`; it does not
re-test a refusal, because the only proof is audio playing under that account.

The desktop app's list of blocked accounts (Music services and the UI 2.0
accounts card, `blockedAccountsFromReply`) names every account the speaker
lists, and marks a refused account other than the one logged in whose keys the
speaker plays with another account (`keysPlay`) with a line naming the keys that
play anyway. A key of it that still gets the badge from `keyBlock` (its own
Liked Songs) is named on a second line as staying silent. Discussion
#2516 had left such an account out, because the list called the account of a
key blocked and asked its owner to write to Spotify while the key, with no
badge, played. That made the notice depend on which account happened to be
logged in (discussion #1077, 2026-12-15): with the refused account logged in
the panel asked for Spotify support, one press of its key played with another
account and the whole notice went, although Spotify still refused the account.
Spotify's refusal is about the account, so the notice now stays as long as the
speaker records it, and the keys line keeps it from reading as if the keys
were silent. The account logged in now keeps its own notice whatever its keys
do.

While a recall switches accounts the refusal fields (`premiumRequired`,
`audioKeyRefused`, `accountRefused`, `accountRefusedName`) are reported empty,
because until the restarted engine is up they still describe the account being
left (`accountswitchinfo.go`, discussion #1947: the "free account" notice sat
over a Premium account's key for the eight seconds of the switch). A switch is
read from state that already exists: the restart a cross-account recall just
made, or a recall in flight while the logged-in account gates as free (the
gate refuses that account's own keys before a recall is marked, so it can only
be another account's key). A recall on the account that stays keeps its notice.
A press that is to play the key with another account than the one signed in
holds those fields back from its start (`refusalhold.go`): a refused Premium
account shows no free plan, and the busy check keeps the switch waiting for
seconds (discussion #1077, issue 46). The hold ends with the first audio of
that account, at once when Spotify refuses that one too, 15 seconds after the
engine took the play when no audio comes, and a minute after the press
whatever happens. When Spotify is not reachable yet it stays for up to 15
seconds more, for the second try the press gets. A play that fails for any
other reason ends the hold but shows no refusal: the one on record is the
other account's.

Under the notice a folded "Why, and what you can try" says the reason,
what still plays, and how to ask Spotify. A free account (`product`
free/open, or `premiumRequired`) gets its own words: Spotify on (STR) needs
Premium, upgrade and restart, or play once from a Premium account on the
(STR) entry and then save the Spotify presets again (a preset switches back
to the account it was saved under before each recall); nothing is promised
about the box's native entry there, and no support step is offered.
Everything else, an unknown plan and an older agent's ten-minute flag
included, gets the cohort words:

1. Why: even with Premium, Spotify only lets an account play on players
   like (STR) if it played on such players recently, and enables no account
   that is new to them. Spotify's rule, not a fault of the speaker.
2. What still plays: the box's own entry, the one with just the speaker's
   name and no (STR), if it shows one (only boxes that had a Spotify account
   linked before the Bose cloud shut down do, #2119); the Spotify keys go
   through (STR) and stay silent with this account.
3. Ask Spotify: only Spotify can lift it, so the notice asks people to tell
   Spotify support (the more people report it, the likelier they act), with
   a button to Spotify's contact page
   (`https://support.spotify.com/contact-spotify-support/`) and one that
   copies a short English message (Bose SoundTouch, a Spotify Connect device
   built on librespot, the audio key refused for every track, please enable
   my account). The message is one English constant in both apps
   (`SPOTIFY_SUPPORT_MESSAGE`, `SP_SUPPORT_MESSAGE`), not a translated
   string: it goes to Spotify, not to the user.

The support step was offered from 2026-11-22, removed on 2026-11-23 (Spotify
support had said it cannot lift the block, discussion #1077) and is back
since 2026-12-06 by Jens' decision: people asking Spotify is the only
pressure there is. The words say nothing about account age, which is not a
reliable discriminator (see above), and the decisive test (another account
on the same (STR) entry) is left to support conversations.

The notice (in its three desktop places) is the only place the apps say
this. An app-side preset recall
(`/api/play/<slot>`) answers 200 as soon as the box is pointed at the slot
stream and asks the engine in the background, so `keyDeniedBackoffHint`
from a recall during the back-off only reaches the agent log, never the
play answer. Turning that into a synchronous refusal would need a
key-denied check in the recall gate with its own code, like
`spotify-premium-required`.

## The speaker is listed in the Spotify app but never connects: a tap without a login

Signature in the agent log, four times about three seconds apart for each tap:
`failed handling zeroconf add user request" error="missing blob"`. Discovery,
network and engine work (the app asked the engine who it is and then posted its
`addUser`), but the message carries no encrypted login, so the engine can only
refuse it. First field case: discussion #1077 (ST10, v1.22.3, 2026-12-25), 24
such messages between 07:11 and 09:27 while another account was logged in on
the same engine and could still be played from its own Spotify app. The
speaker was then power-cycled, and at 09:53 a complete login arrived.

Why the app leaves the login out is not known. devgianlu/go-librespot#433
(2026-10-29, macOS and iOS apps) saw it start within a minute without any
update, restarting the apps and advertising a fresh device did not help, and
it ended by itself. librespot-org/librespot#1847 saw the app send it again to
a device whose `getInfo` reports `version` 2.12.0 instead of 2.9.0; #433 tried
the same and it did not help. The engine reports 2.9.0, and the login that
worked at 09:53 went to that same version, so the version alone does not
decide it. Nor is the power cycle a proven cure: it is one case, 26 minutes
after the last failed tap.

So the agent repairs nothing here, it records (`internal/spotify/taplogin.go`):
one log line per tap (at most one a minute) and the debug section
`spotify_taps` with the engine's uptime, what its `getInfo` answers on the
speaker itself (reachable, protocol version, whether it names a logged-in
account) and, once a login does arrive, how much later and whether from the
same engine run (`loginSameEngineRun`). Several `false` and no `true` across
bundles would justify an engine restart as the self-repair. Which fields the
app did send is only visible inside the engine.

## Decision update (2026-06-04): go-librespot is the open backend, not librespot-org

The earlier spike picked librespot-org (MIT) as the sidecar. Building the
**Spotify-preset** feature surfaced a requirement that flips the choice:
**hardware preset buttons 1..6 must recall a saved Spotify playlist
autonomously**, with no phone app present. That means the box itself must
issue "play URI X".

- **librespot-org has no local control API.** Its only autonomous path is
  the Spotify **Web API** with a refreshable OAuth token **stored on the
  box**, a real security surface and a token-refresh subsystem on every
  user's device.
- **go-librespot ships a local HTTP control API**
  (`POST /player/play {uri}`) that plays a URI from its own cached
  credential, no Web API, no token plane.

So the **primary open backend is go-librespot**; librespot-org stays the
**fallback** (cleaner pure-Rust static build, and its Ogg passthrough is
the audio fallback if a Bose model refuses the live WAV stream).

Costs accepted with go-librespot:
- **Audio is PCM, not Ogg.** Its pipe backend emits s16le only. We wrap it
  as a streaming **WAV** and serve it at `/spotify/stream` (today
  `/spotify/stream.ogg`, plus `/spotify/stream-<slot>.ogg` per preset); the box plays
  it over UPnP. Bose lists WAV as a supported format, but the live-WAV
  path is the **one on-box unknown to validate** (de-risk: stream any WAV
  to the box's UPnP before trusting the full chain). If it fails, fall
  back to librespot-org + Ogg and revisit control. (Resolved in the end:
  rather than stream WAV, go-librespot was patched to emit **raw Ogg
  passthrough** (config key `audio_output_pipe_passthrough`; the fork's
  `master` carries it, and `.github/patches/go-librespot-passthrough.patch`
  is the original patch, kept for reference and no longer applied), so the
  box decodes Ogg natively and no
  PCM/WAV is ever served, see "Where the engine comes from" below.)
- **Build.** Upstream decodes Vorbis/FLAC through C libraries. STR never
  decodes, so the workflow strips the decoders and the ALSA driver
  (`.github/scripts/golibrespot-lean-prep.sh`) and builds pure Go:
  `CGO_ENABLED=0 GOARM=5` (softfloat, #302), static, no container.
  `go-librespot.yml` (manual) and the release workflow's engine job share the
  script. (The first builds were a cgo cross build in an emulated Alpine
  container.) The same script also stubs the MPRIS server, the avahi
  zeroconf backend and the PulseAudio driver so godbus/dbus and
  jfreymuth/pulse drop out of the binary (16.8 MB to 13.5 MB; dbus'
  `reflect.Value.Method` call had disabled the linker's dead-method
  elimination). `mpris_enabled: true` then only logs a warning and
  `zeroconf_backend: avahi` or `audio_backend: pulseaudio` fail with a clear
  error; STR writes none of them.

Implementation landed (commit pivoting the manager): `internal/spotify`
supervises go-librespot (config: pipe -> /dev/stdout raw Ogg passthrough
via the STR patch, local API on, zeroconf + persist credentials),
`ServeOgg` streams the audio, `Play` drives recall; `cmd/agent` +
`internal/webui` route both hardware and software Spotify preset presses
to `Play(uri)` + `/spotify/stream.ogg`.

### Where the engine comes from (build it from `master`, nothing else)

The speaker's engine is built by `.github/workflows/go-librespot.yml` from
**`JRpersonal/go-librespot` `master`**. That branch, and only that branch,
carries both halves the box needs: the Ogg-passthrough (the box decodes,
the engine never does) and the merged upstream. Every other branch in the
fork is history.

Last upstream merge: 2026-12-08 (fork PR #17, upstream e03bec6, 18 commits; it carries the zeroconf `clientID` fix for devgianlu/go-librespot#458, the login failure from the Spotify phone app since 2026-12-07).
Relevant to STR: a stalled audio chunk is fetched again, dead pooled HTTP/2
connections are replaced, incomplete metadata no longer panics, the
playback id is cleared with the track (an Android Spotify client crashed on
the stale id), and a Web API play of a plain track list plays. The Vorbis,
ALSA and PulseAudio fixes do not reach the lean build. Field-tested on the
Portable (.79) on 2026-11-17: two skips and two natural track changes.

Building an older topic branch is not a harmless mistake, because the
failure looks like a box problem: the engine starts, authenticates, and
then refuses every single track with `failed initializing ogg vorbis
stream: vorbis decoder not compiled in this build (pipe passthrough
only)`, while the speaker just sits on a byte-less stream and dies with
`3101 AUDIO_ERROR_BAD_URL`. That cost a deploy round on 2026-08-21.

Rule of thumb: fix it on `master`, run the workflow with the default ref,
verify the artifact's SHA256, hot-swap it onto a test box
(`POST :PORT/api/agent/sidecar`, no reboot needed), then listen through at
least two track changes before believing it.

### Before shipping go-librespot (standing gate)

1. **Security audit of the go-librespot source** at the pinned tag:
   malware / backdoors / data exfiltration / unexpected network calls.
   The bundled binary must be trustworthy for end users.
2. (Obsolete: no WAV is served, the box decodes the engine's Ogg.)
3. **Credits**: add go-librespot (and librespot-org) to the project
   credits and the website.
4. **Architecture diagram / docs** updated to show the sidecar + the
   audio (`/spotify/stream.ogg`) and control (local API) planes.

### Long tracks: where the memory goes, and the seam mechanism (off)

**Read this first (2026-09-08).** The retention is the SPOTIFY ENGINE's,
not the speaker firmware's, and the seam mechanism described below is
therefore OFF by default. A measurement on a live Portable cut three seams
a megabyte apart while a track played: every seam was accepted, playback
continued, and the box freed nothing (`freedKB` -928, +80, -556, the
effectiveness latch engaged after the third), while the engine's own
resident memory climbed from 19.9 to 22.4 MB across the same three links.
go-librespot's chunked reader keeps every fetched chunk of the current
track in memory (`audio/chunked-reader.go`, one 256 KiB `chunkItem` per
chunk of the whole file, never cleared) and the reader is only dropped at a
track change, which is exactly why a playlist is stable and one long track
is not.

**Fixed in the engine, same night.** The fork releases the chunks the read
position has passed and keeps four behind plus the two prefetched, so the
reader holds 1.75 MiB whatever the track length; a released chunk is
re-downloaded transparently, and the window is switched off while a
completion callback is registered, because that callback reads the whole
file back to persist it to the audio cache (STR pins that cache off, so on
a speaker the window is always active). Measured on the Portable
immediately afterwards, same preset, same length of run: the engine's
resident size settles around 20 MB and stays there for six minutes while
the speaker's free memory is flat, against 19.3 to 24.5 MB and 7.3 MB lost
in two minutes before. The release pipeline builds the engine from the
fork's master, so a release carries it.

What remains valuable on the STR side is the instrument: the engine's
resident size now sits next to the speaker's free memory in the health
line, the heartbeat and the diagnostic file, which is what settled this in
two minutes.

**The field finding (2026-09-07, SoundTouch 20 sm2, FW 27.0.6, 122 MB
RAM).** Memory falls in proportion to the audio delivered *within one
logical Ogg stream* and recovers when a new logical stream begins, i.e. at
a BOS page with a new serial. That reading was consistent with the
firmware holding the buffer, and the paragraph below was built on it; the
measurement above showed the same pattern has a different owner, because
the engine drops its chunk cache at exactly that moment. Ordinary
playlists (3 to 9 minute songs, a BOS between every two) kept
`memAvailableKB` flat for 46 minutes and 45 MB of audio, even inside one
uninterrupted 15-minute HTTP attach. One 60-minute track, a single logical
stream for the whole hour, dropped it monotonically at ~1.25 bytes per byte
of audio (29.9 MB to 3.8 MB in 1092 s) until STR's memory guard rebooted the
box after 20 to 30 minutes. Bluetooth does not leak; an HTTP re-attach, a
pause or a standby frees nothing. The "irreducible ~0.4 MB/min floor" of
the earlier flush-size sweep was this same retention measured across the
frees at track boundaries. Details in `docs/FIRMWARE-NOTES.md`.

**The mechanism (`internal/spotify/oggchain.go`), off unless switched on.**
It gives the decoder a logical-stream boundary of STR's own making: it splits a long track into a chain
of logical streams. At the seam the current page P goes out with the EOS
flag, then the track's own header pages (identification, comment, setup)
are re-emitted under a fresh serial S2 with page sequence 0..h-1, and every
following page is re-stamped with S2 and a contiguous sequence. Granule
positions are never touched (absolute continuation, the late-join shape
the box already decodes), no packet is reassembled, the HTTP connection
and chunking stay as they are. P must complete its last packet (final
lacing value below 255) so the next page starts a fresh packet; a page that
completes no packet, a BOS or an already-EOS page is never P. The decoder
re-initialises from identical headers and the firmware frees the old
link. Cost: a naive cut loses the overlap between the last packet before
and the first after the seam, a quarter block each (a few milliseconds),
at most once every ~10 minutes of a long track. A primer packet that would
make it sample-exact is deliberately not built until a hardware A/B says
which decoder class the box runs; `openLink` is the hook.

**Trigger.** Never inside the first 2 MiB of a link; at the latest at the
ceiling (12 MiB, ~10.5 min at 160 kbps); 4 MiB when meminfo is unreadable.
A `MemAvailable` reading may end a link earlier only when the memory can be
attributed to *that link*, which takes three things together: the reading is
below 12 MiB, it has fallen by at least 0.5 bytes per byte of the link since
the link's first probe (the field leak runs at 1.25), and the link carries at
least 60 s of audio, counted from the granule positions the pages already
carry rather than from wall clock. The level alone is not enough: a box that
sits between the memory guard's 6 MiB and this 12 MiB gate for hours or days
for an unrelated reason (the BoseApp leak family) would otherwise be seamed at
the 2 MiB minimum on every ordinary song, once per ~105 s at 160 kbps and once
per ~52 s at 320, each an audible ~23 ms dropout and one line into the NAND
log, with the effectiveness latch never engaging because each seam does free
its own link. Such a box now only ever sees the 12 MiB ceiling. The baseline
the fall is measured against is the link's first probe, which lands at the
2 MiB minimum (the cadence from there is one probe per 512 KiB of audio, about
twice a minute, no timer) and therefore after the box has finished freeing the
previous link, so it is a settled reading; the price is that a leak at the
field rate seams at ~3.5 MiB rather than at the 2 MiB minimum. Ordinary songs
on a healthy box never see a seam. Three consecutive seams that free under
10 % of their link warn once and stop seaming until the next real track
boundary (the engine holding the memory instead of the firmware).

**Knob / kill switch.** `/mnt/nv/streborn/spotify-chain-mb`: absent = OFF (the default since 2026-09-08),
`0` = off (byte-identical passthrough), 1..64 = the ceiling in MiB. Read
at engine start, at every real track boundary and after every seam, never
polled, so `echo 0 > /mnt/nv/streborn/spotify-chain-mb` lands at the next
boundary without a restart; remove the file to return to the default.

**What the log shows.** One Info line per seam, `spotify: chain seam, long
track split so the box frees its stream buffer`, written ~20 s after the
cut (earlier at a real BOS, a detach or the engine exit, then with
`forcedBy`), carrying `track, seam, reason=memory|period|fallback, linkKB,
linkSec, granuleSec, oldSerial, newSerial, memBeforeKB, memAfterKB,
availAtLinkStartKB, fellKB, fellPerByte, freedKB, probeSec, engineRSSKB`.
`freedKB` positive and roughly `linkKB * 1.25` confirms the mechanism;
`availAtLinkStartKB`, `fellKB` and `fellPerByte` are the evidence a
`reason=memory` seam was judged on, so a bundle shows whether the box really
was losing memory to that link (`fellPerByte` at or above 0.50, the field
value ~1.25) or was merely low; the latch warning `chain seams are not
freeing memory on this box` marks the other cases. `resource health` lines and
the crash heartbeat now carry `engineRSSKB` (a climb in step with the
audio means go-librespot's chunk reader holds the track and the fix
belongs in the fork), the detach line carries `seams`, and the
`spotify_chain` section of `/api/debug/state` keeps the last seam's
readings for a bundle after the NAND ring has rolled.

### The engine going quiet mid-playback is logged (`enginestall.go`)

The pacing keeps about a dozen seconds of audio ahead of the speaker. When
go-librespot sends nothing for longer than that, the speaker runs dry: its
white "Loading" light, and after about twenty seconds of nothing a BAD_URL.
Field bundles of #1077 and #2550 showed the speaker's own
`LoadingPleaseWait` about forty seconds into a song with no STR line at all.
The drain now logs `spotify: the engine sent no audio for a while in the
middle of playback` with `gapSec` when the next page arrives after five
seconds or more, measured as the time the drain waited for the engine (its
own pacing and holds are not counted), and only while the same speaker stayed
attached and the engine stayed in play. No timer.

### Lyrics run ahead of the audio: the buffer lag is measured, not corrected

Field report (2026-09): with STR's Spotify entry the lyrics in the Spotify
app run ahead of the sound, with the speaker's own Spotify entry they line
up. The mechanism follows from the architecture above. go-librespot reports
its position from the bytes it has written to the pipe, while that audio is
still travelling through STR's batch and the box's own buffer, and STR
deliberately keeps roughly ten seconds there (`leadCapSec` in
`internal/spotify/engine.go`, the flush batch in `drain.go`). The app shows
the delivered position; the lyrics follow the app.

What was never known is the size of the offset on real hardware, and any
correction applied before that number exists would be a guess. So
`internal/spotify/boxlag.go` measures it and applies nothing to the Spotify app: the drain
publishes the delivered timeline of the last page it handed to the box, the
speaker's own clock comes from UPnP `RelPosition` (`GetPositionInfo`'s
`RelTime`), and the difference is logged as `spotify: buffer lag measured
(audio delivered vs audio played)` with both sides and `diffSec`. The last
reading is also in the `spotify_chain` section of `/api/debug/state`, so a
field bundle carries it after the NAND ring has rolled.

Event-driven only: once when an attachment receives its first audio
(`attach`, a zero check: both sides are at zero by construction), once more
15 s later while the box is still on that attachment (`settled`, the
attachment's first real number), and once per track boundary. No ticker, no
standing poll, nothing on the wire while nothing happens. A boundary caused
by a skip is labelled `track-boundary after a skip`, because the box drops
its buffer there and both clocks are mid-jump. Without the settled reading an
attachment had only its zero check until the next natural track end, and
after a skip's re-push nothing at all (#1797). The first reading of a run and
the first real lag are logged at INFO, the rest at Debug.

One consumer acts on the number: Back on a Spotify playlist (`HeardPrev`,
`remotekeys.go`) subtracts the lag from the engine position to tell what the
room has heard. It takes only readings that are a lag (`lagUsable`: not the
zero check, not mid-jump, both sides above zero) and only from the current
attachment; without one it estimates the attachment's lag as the audio
delivered since its first page less the wall clock since the speaker took its
first audio write (`attachBoxStartLocked`: the write blocks while the box is
not reading, so it carries the box's start-up delay, 5 to 10 s after a standby
wake; before that write the first page stands in), and without an attachment
it uses the lead cap. The Spotify app's position and lyrics are still not
corrected.

The playing time STR's own apps show takes the same number (#2253).
`GET /api/position` answers for STR's Spotify (`TrackClock`,
`trackclock.go`) with the song position of the newest audio the drain has
handed to the speaker less that lag, and the track's duration from the
engine's `/status`, with `"clock":"spotify"`. That is the base STR's pause
keeps the song's place with. The speaker's `RelTime` is no use there: it
counts from the moment the box attached the stream, restarts on every
handover, pause and skip, and runs on across songs. The engine's own
position is no base either: right after a cold preset start it trails the
audio already delivered by some 11 s (engine 44.6 s, 55.6 s delivered, live
Portable 2026-12-04), so the lag took the audio in flight off twice and the
apps showed 30 s where the room was at 41.5 until the first pause re-anchored
the engine; in the steady state it runs a second or so ahead of the delivered
audio (what sits in the pipe the paced drain has not read yet). Right after
a track boundary the engine is already in the next song while the room hears
the end of the one before; the position is then below zero, or the drain has
handed none of the new song on yet, or the delivered audio is far beyond the
engine's position, and no reading is given, so the apps keep counting the old
song.

The first 15 s of an attachment, before its settled box reading, need their
own rule (`clockLag`). Counted from the attachment's first page, the lag
missed the box's start-up delay: after a cold recall from standby the apps
showed 9 s and 14 s while the speaker's own counter said 3 and 8, then the
settled reading (25.06 s delivered, box at 10 s: 15.06 s, against 10.06 s by
that wall clock) pulled it 5 s back, and after skips it read 7 s and 12 s
with the speaker still at 0 (Portable, 2026-12-04). The apps ignore a step
back of 2 to 5 s (`trackprogress.js`), so such an error stayed on screen. Now
there is no reading while the speaker has not started playing what the
attachment handed it (no baseline, no first audio write, or its `RelTime`
still at 0 within the first 30 s), so the apps show nothing instead of a
count. Until the settled reading, the speaker's `RelTime` is read on the spot
and the lag is the audio delivered since the first page less it: the sum the
settled reading makes, so that arrives without a step. A speaker with no
usable clock (unreadable, a zero past 30 s, more than was ever delivered or
than the attachment has run, i.e. the previous stream's count)
falls back to the wall clock from its first audio write, which on the field
numbers reads 9.5 s where the settled lag gives 10. The extra speaker read
happens only while an app asks for the time in those first seconds; nothing
polls it. The bar stays read-only: a jump inside a Spotify song
is made in the Spotify app (#2210), and `/api/seek` refuses Spotify. An
engine with no speaker on its stream gives no reading either: a group
member's `now_playing` names the master's stream, and the member's own engine
plays none of it. The speaker's own Spotify entry is not STR's stream; its
time comes from the `<time>` element of its `now_playing`.

The two clocks only mean something against a shared base, which is most of
what the code does:

- The baseline is taken in the drain, on the first audio page the new
  attachment actually receives, not where the box attached. The engine keeps
  producing while no box is attached (`engineHot`, see `recall.go`), so the
  delivered counter at the attach instant is the value at the PREVIOUS
  detach, and basing on it folded that whole detached window into every later
  reading of the attachment.
- The baseline is ARMED in the same locked step that registers the sink
  (`attachSinkLocked`), together with zeroing the attachment's counters and
  its first-audio stamp. The drain hands a speaker audio the moment it sees
  it: STR's resume gate gives the new connection everything it collected at
  once. ServeOgg used to arm the baseline only after its "box attached" NAND
  line, and on a Portable (2026-12-04 07:25) the gate handed over 45 pages
  (about 4.5 s) in that gap. They were played but counted before the
  baseline, so that attachment's lag read 6.85 s against the usual 12 to
  13 s, the playing time ran 5 s ahead of the room, and the next pause from
  STR kept a place 5 s too far on. For the same reason the baseline counts
  the drain's batch a re-fetching box takes over (pages batched under the
  connection before and written to the new one), also when that batch goes
  out ahead of the first audio page (a song's tail flushed at the next
  song's boundary, a seek's flush: `flushTo`), and a page always takes the
  baseline of the sink it actually goes to.
- Delivered counts only audio handed to the box. The pages a skip cut throws
  away, and a batch dropped when the box goes, are never played, so the
  box's `RelTime` cannot contain them; counting them inflated every later
  reading by up to a full lead cap, i.e. by the same order of magnitude as
  the quantity being measured.
- The delivered timeline carries across go-librespot runs. The sink outlives
  one engine run by design (crash restart, volume-config restart, the OTA
  sidecar swap), and a per-run counter starting at zero under an attached box
  made every later reading negative.
- `RelPosition` reports whether the field was READABLE, not whether the call
  succeeded. Bose answers `NOT_IMPLEMENTED` for fields it has no value for,
  which parses as zero, and a zero box clock reads as the largest lag the
  measurement can express. No usable clock means no line and no stored
  reading; the same goes for a baseline that has not been taken yet and for a
  timeline that was rebuilt underneath the box. A missing number is worth
  more than a plausible wrong one.

### A cold recall starts the track once: the staging gate

A cold preset recall loads the context with `"paused": true`, sets shuffle
and repeat, and only then sends `/player/resume`. go-librespot is not silent
during that paused load: it emits the track's BOS and 13-29 KB of audio, and
the resume starts a fresh logical stream at granule 0. The recall's skip cut
used to be consumed by the first of those two boundaries, so the box played
the first 0.5-1.6 s of the track, then started it again (#1077, ST10: two
BOS per press, a bad-checksum mid-page handoff between them).

The opposite also happens. On a recall after playback was stopped
(Portable, v1.0.10 engine) the load is logged `paused: false`, its BOS and
the track flow before the resume, and the resume brings no fresh BOS. A gate
that dropped pages until the next BOS lost 1.5-1.8 MB of the track's start
there.

`internal/spotify/recallstaging.go` therefore closes a gate before the paused
`/player/play` that HOLDS pages instead of dropping them. From the newest BOS
on, the drain keeps the pages back (1 MB at most; past that, before the
resume, it stops reading and the engine stops producing). A BOS after the
resume means the held pages were a preamble: they are dropped and the fresh
BOS takes the normal path. No BOS within 1.5 s of the resume, or a full
buffer after it, means the held pages are the real start: they go out in
order through the normal path, and their BOS consumes the skip cut like any
boundary. Pages before any BOS are the old track and meet the skip cut as
before. A failed play or resume and a user stop open the gate (held pages
then go out if the stream goes on), and no recall holds it longer than 45 s.
Playback outside a cold recall (the warm same-context path, app control,
natural track ends) never sees the gate.

Since the 2026-09 upstream merge the engine loads tracks off its player loop:
`/player/play` answers once the context is resolved, the track lands seconds
later, and until then `/status` still names the PREVIOUS track (its `track`
comes from the playing stream) with `buffering` set. The recall used to take
any track name as "loaded", so on a warm engine it toggled shuffle and sent
the resume before the load had landed; the toggle was superseded and the late
load committed `paused: true` after the resume (ST30, 2026-10-10: one silent
switch in six, `forwardedKB=0`, box `ERROR_NO_DECODED_DATA`). The
belt-and-braces `/player/pause` made it worse: sent while the load ran, it
paused the previous stream, whose pause event cleared `buffering`, and that
stream's position (about 30 s) was carried into the new track's load
(`passthrough stream cannot seek to 30794ms`); the resume then woke the
previous stream for the seconds until the load landed paused (four silent
soft recalls in a row).

So a recall now waits for a committed load: `buffering` off AND go-librespot's
`loaded track ...` line logged after the recall's `/player/play` (an engine
that does not report `buffering` behaves as before). A load still running
after 5 s gets a second, 8 s wait rather than being mistaken for a missing
resume track. The pause goes out only after the load has landed. Every route
(the cold reload, the warm same-context fast path, and through `Play` the soft
and the hardware recall) ends in one `resumeRecall`, which sends the resume
and starts a 12 s background check on `/status`: "playing" only counts once
the recalled track's load has committed, and a paused engine is resumed again
(at most twice, each logged at Warn) when a load committed after the last
resume or the resume had a second to show. A pause after confirmed playback
with no new load is the listener's and is left alone. The same check
re-applies a shuffle setting the engine dropped.

Play also holds the recall window (`recallUntil`) open until it has finished,
capped at 45 s, instead of a fixed 8 s from the press: a 10.8 s play POST
outlived the fixed window and the recall's own track start read as a
Spotify-app skip.

### A play the engine refuses leaves the context that plays (`recall.go`)

A cold recall sets `lastContext` to the key's playlist before its
`/player/play`, so the resume store and `/spotify/info` follow the new list.
When the engine refuses that play outright (500, for example "failed resolving
context ... 403" for a private playlist of another account), it goes on with
what it played before. Until v1.20.0 the speaker kept the refused playlist as
its context anyway: `/spotify/info` named it over the other playlist's songs,
a save in that moment could write it onto a key, and the next press of the key
took the warm fast path and skipped a song of the playlist that played
(discussion #1077, issue 39). The refused play now puts the context and song
back (`restoreContextAfterRefusedPlayLocked`), unless a newer recall or an
engine track change has said what plays since.

### Shuffle is decided at load, when the engine can

A shuffle preset used to load the playlist paused on its first song, turn
shuffle off and on (`/player/shuffle_context`, for a fresh seed), send
`/player/next` and wait for the pick before resuming. Nothing was audible
before the pick, but the engine logged `loaded track A (paused: true)` and
then `loaded track B`, and the Spotify app showed song A first: users saw a
skip. Setting shuffle before the play does not help on the engine API as
upstream has it: `/player/shuffle_context` only acts on a LOADED context,
where it starts a reorder walk of the old list that the play then queues
behind, and a superseding load turns that walk's commit into a revert.

The fork's `/player/play` takes `shuffle_context` (JRpersonal/go-librespot#10).
It sets the option before the context loads; the engine then shuffles the new
list first and starts on its first, random, track with a single load. The
recall sends it on every cold recall, `false` included: a non-shuffle preset
then starts in order (or on its resume point via `skip_to_uri`) even when an
earlier preset left shuffle on, and skips the separate toggle.

An older engine silently drops a field it does not know, so the recall asks
first: the fork lists `features` on `GET /` (`play_shuffle_context`), which
`internal/spotify/enginefeatures.go` reads once per engine process, reset at
every engine start (an OTA can swap the build). No list, an unreadable answer
or an unreachable engine means the old toggle-and-skip staging, unchanged.
The warm same-context fast path (pressing the playing preset again) still
toggles and skips, because there the skip is the point.

### Jumping inside a track (`seek.go`, fork `player/oggseek.go`, #2210)

Until the fork's PR #14 the passthrough source refused every seek except a
restart (`passthrough source cannot seek mid-stream`), so the seek bar and the
15-second buttons in the Spotify app did nothing. A raw byte seek would split
an Ogg page, which is why it was refused.

The engine now places the jump on a page: it probes the header layout once
(serial, first audio page, sample rate), estimates the byte offset at the
track's average rate, takes the first checksum-valid page of the track's own
serial with a known granule from there, and corrects the estimate by the time
error up to six times (it stops within 750 ms). The jump is applied in
`ReadBytes` at the next page boundary, and never before the three header
pages are out, so the pipe carries whole pages and the headers once. A
restart still serves the stream from byte 0, BOS included, so the drain reads
it as a new track exactly as before. A start position given at load (a Connect
transfer, an episode's resume point) is honoured the same way instead of
starting the track from zero.

The daemon re-asserts the state position before every resume. For a
passthrough source that is the wall clock since the last report, while the
source counts the bytes it has served, which run ahead by the drain's lead. As
long as the source refused every jump, the re-assert was harmless. Once the
source could jump, it threw the listener back by the whole lead whenever the
engine resumed. A seek re-points the box, the re-attach resumes the engine,
and that resume jumped from 133 s back to 123 s (live Portable 2026-12-01). So
in passthrough mode `play()` re-asserts only a restart to zero. Only an
explicit seek moves the stream.

The drain sees only the granule jump, in the same logical stream. A page holds
about a second of audio, so a step forward of more than three seconds or any
step back is a seek (`seekJump`). On a jump `noteSeekJump`:

- rebases the continuous timeline. Pacing counts audio produced, so a naive
  two-minute jump forward held the drain for two minutes, and a jump back let
  it race until the granule passed the old maximum;
- measures the bitrate again from the page jumped to;
- mid-track with a box attached: sends the unsent batch to the box first,
  because it may carry a chain link's headers and the re-point below is
  debounced, then re-points the box like an app skip, so the box drops its
  buffer of the old position. Without that, the jump would be heard only after
  the lead cap (about ten seconds).

A jump on a track's first audio page is a start position at load. The box has
nothing of that track yet, so only the timeline is rebased, and the log says
`spotify: track starts at a position`. That line is also the thing to look
for if a preset recall ever starts mid-track: the stale-position carry-over
described in the staging section was harmless while the engine refused every
seek, and would now be heard.

A box that is not re-pointed (a second seek within the 5 s re-point debounce)
receives the jump as a discontinuity inside its stream. libvorbis and FFmpeg
decode that with a warning and no gap (checked on a real libvorbis file).

### A change in the Spotify app does not wait for the queue (`lookahead.go`, #2351)

Field case (ST10 pair, 2026-12-08 08:48:44): a skip in the Spotify app. The
engine logged `loaded track ... (paused: false, ... prefetched: false)` at
44.966, the drain met the new song's BOS at 51.247, and only then did the
app-skip detector re-point the speaker, which started the song about two
seconds later. The 6.3 s in between were the old song still queued in front
of the drain, read at the music's pace:

- the engine's pending pipe write (go-librespot's passthrough output reads
  16 KiB from the source and writes it to the pipe in one call);
- the kernel pipe between the engine's stdout and the agent (64 KiB);
- the drain's read buffer (`newOggPageReader`, a `bufio.Reader` that holds
  what one pipe read returned, up to another 64 KiB).

About 144 KiB at most; 87 KiB in the field case, 6.3 s at that song's 114
kbps (524 KB over 37.6 s on its boundary line). The pacing (lead cap) keeps
the drain reading at real time once the speaker is ten seconds ahead, so
whatever the engine writes last waits for all of that.
STR's own skips never had the problem (their skip cut drops the old song up
to its BOS unpaced); a change made in the Spotify app was only seen at the
boundary.

Now the engine's announcement starts a look-ahead: a "loaded track/episode"
line that plays (`paused: false`) and is not the late line of a boundary
already handed on, or the engine's `seek` event. The drain then reads on
unpaced and HOLDS the pages, nothing goes to the speaker, until the queue
shows what happened. A new song's BOS after a song cut clearly short of its
length (`cutShortOfDuration`, the detector's own rule) drops the held pages
and the BOS takes the normal path, where the detector re-points as before. An
audio page that jumps (`seekJump`) drops them and the jump takes the normal
path (`noteSeekJump`). Anything else hands the held pages on unchanged, in
order and paced: a song that ran to its end (its last seconds are what the
room is about to hear), a jump of under three seconds, 192 KiB held or 3 s
spent without a verdict, a speaker that leaves, or one of STR's own flows
taking over (skip or recall cut, recall, STR's pause and resume). None of
those flows start a look-ahead either.

Dropped pages count as produced for the track's books (the detector and the
seek rebase read them) but not for the pacing timeline, so the new song is
paced from where the speaker's audio stopped, as it was before after the old
pages had played out: no extra lead, no gap. They were never delivered, so
the buffer-lag and playing-time books are untouched. A drop is logged once at
INFO, `spotify: dropped the audio still queued from before the change in the
Spotify app, so the change is heard at once`, with `kind`, `droppedKB`,
`droppedSec` and `heldMs` (and `toSec`/`targetSec` for a jump). In a bundle
that line should sit within milliseconds of the engine's `loaded track` line,
and the BOS and re-point lines right behind it.

What remains after a skip from the app: the engine's own load (it logs
`loaded track` once the song is fetched), the speaker's re-fetch after the
re-point, and the speaker's start-up. The speaker's buffer of up to the lead
cap is dropped by the re-point as before. Not measured yet: how much of the
two seconds between the re-attach and the speaker's first audio
(`firstAudioAfterMs` on the detach line, 2229 in the field case) is the
speaker and how much the drain's batch age bound (`maxFlushAge`).

### A song skipped to starts at its first page (`skipstart.go`, #2747)

A skip makes the speaker fetch the stream again, so it drops the old song it
has buffered. The new song's first page comes before that: on an ST20
(2026-12-22, four skips) the new connection opened 0.9 to 2.1 s after it, and
what the engine wrote in between went to the old connection or to nobody. The
room heard each song without its first one or two seconds. In the gap the
drain also paused the engine for want of a speaker; in one of the four skips
the resume came 3.3 s after the new connection was open.

The drain now keeps a copy of a skipped-to song from its BOS on, for 5 s or
256 KB. The first song on a connection is kept too, a key's included, until 3 s
after that connection's first audio (`openingKeep`): the connection gets a lead of
10 s at once, and a speaker that replaces it directly would hear the song from
there. The pages still go their normal way, so a speaker that is not
re-pointed (the re-point is debounced) sees no difference. The first other
connection inside the window gets the copy ahead of the live pages, once,
without the header pages when `ServeOgg` has sent it that song's set already.
At the byte bound the drain stops reading until the connection opens or the
window ends, so no page falls between the copy and the live audio. The engine
is not paused while the window is open. A recall (for a skip's keep), STR's pause,
another skip, a seek and the next song end the keep. A song that starts at a
position (a key that resumes at 60 s) is kept from there. A connection that replaces
another one later than that goes on where the engine is, with a lead of its own.

In a bundle: `spotify: the speaker fetched the stream again at the
start of a song, handed it the song from its first page`, with `keptKB` and `keptSec`, right
behind `box attached to Ogg stream`. `keptSec` is what the room would have
missed. Not measured on a speaker yet.

A skip in the Spotify app that meets a speaker with at most 3 s of audio on its
connection does not re-point it (`freshSpeaker`, discussion #1761): hearing that
out is shorter than a second fetch, and the re-point took the new song away
again after it had begun to play. The old song's unsent batch is thrown away and
the new song goes to the connection that is waiting. In a bundle: `Spotify-app
skip on a speaker that has just joined`.
The 3 s are audio sent, counted when the new song's boundary is reached, and not
the time since the speaker joined: a speaker gets some ten seconds ahead at once,
so in practice this is a skip before or with its first audio. Any later one is
re-pointed.

A recall owns the song changes of its window only until its own song has started,
or not at all when it resumes the song the engine holds (`recallOwnsStreamLocked`).
A skip in the Spotify app after that is read ahead for and re-pointed like any
other, and does not count as the boundary the recall's own re-push waits for.

Where the time of a re-point goes: `spotify: speaker pointed at the stream`
(`stateMs` and `sourceMs` are the two now_playing reads, `pushMs` the rest) and
`upnp: the speaker took a stream` (`setURIms`, `playMs`, one per push). Gaps of
the engine from 2 s on have a line too, `spotify: a gap in the engine's audio`.

### The drop recovery leaves a skip alone (`webui/resume_standby.go`)

A remote key makes the speaker let go of the stream, and the drop recovery
(`maybeRePush`) is armed by that like by any dropout. Its decision was made on
readings up to 1.2 s old: a Portable (2027-01-01) was re-attached 20 ms after
its play state was read as idle, the key was recalled over it, and the new song
gave way to another one after some 8 s (two of eight skips). Now everything is
checked right before the recall. While a skip is under way
(`spotifySkipsOpen`, from the press until `spotifyRecoverAfterSkip` is done) or
the speaker has held the stream again for less than 10 s, the recovery looks
again every 2 s (`re-push: not recalling now, looking again shortly`, with
`why`). A speaker that stays silent is recalled after that. A recovery armed by
an older drop also gives a newer one its own 2 s first.

The engine names no track in `/status` while it fetches the song skipped to
(`buffering` is set), which is not an engine whose session moved away: the
skip's own recovery keeps that song (`engineLoadingSong`) instead of loading
the playlist again.

### Pause and resume from STR keep the song's place (`pausekeep.go`)

Field case (Portable, 2026-12-04): a Spotify preset paused in the app at about
27 s into the song came back at about 66 s, so every pause and resume cost some
40 s of the song. Three things added up:

- The speaker's buffer. A UPnP pause makes the speaker let go of the stream,
  and the audio in flight (the lead, 12 to 13 s measured on that box, see the
  buffer-lag section above) is gone. The engine had produced it and does not
  produce it again.
- The engine's pause never landed (`go-librespot /player/pause ... context
  deadline exceeded`). The passthrough output writes to the pipe while it
  holds the lock `Pause` needs, so a pause only lands while somebody reads the
  pipe. The drain sent its own pause for want of a speaker from inside its
  loop and waited for it: nothing read the pipe, both sides waited out the
  3 s deadline, and the engine played on to nobody afterwards. The drain now
  sends that pause in the background and keeps reading (a speaker that
  attaches while it is on its way gets the engine resumed, as ServeOgg's
  attach-resume would have).
- The resume. The speaker's plain Play reopened the paused stream under its
  stale url id and dropped it twice within half a second (`play_stale_url`,
  0 KB delivered, about 10 s), while the attach had already resumed the
  engine. The stream only came back when an auto-switch pushed it afresh.

A pause from STR while its Spotify stream plays (`/api/pause`) now goes engine
first, speaker second. `PauseForUser` reads the song from the engine, takes
the place the room hears from the drain (the song position of the last page
handed to the box less the attachment's lag, `heardLag`), and pauses the
engine while the speaker is still attached, two attempts of 4 s. A pause that
still does not land holds the drain once the speaker has let go: it stops
reading the pipe, so the engine cannot run on past what the pipe holds
(released by the resume, any new play, or after 30 seconds). The hold is short
on purpose: while it lasts the engine's output sits in a pipe write with the
lock `Pause` needs, so the engine's command loop stalls at its next pause or
seek, and the Spotify app and `/status` with it. Once it ends, a queued pause
or the drain's own pause lands within one write, and the resume's seek takes
the song back to its place anyway. `SpeakerPaused` stamps when the speaker took
the pause, since it played its buffer until then; `PauseForUser` also notes the
engine's position once its pause landed.

`/api/resume` for such a pause calls `ResumeForUser`: the engine is sent back
to that place (less 1.5 s; re-hearing a moment beats missing one) when it
still has the same song and stands past that place, resumed, and its first
audio is collected in the resume gate (the drain holds it instead of
discarding it; what the pipe still held from before the jump is dropped). The
seek only ever goes back, and not at all when the song was moved during the
pause (Back restarting it, a seek in the Spotify app): the resume then plays
from where it was moved to. Then the speaker is pointed at the
stream with a fresh `SetAVTransportURI`, so it attaches once, with a current
url id, to audio that is already waiting. The jump is rebased before that
audio goes out, so it is not read as a seek inside the new attachment (which
would re-point the speaker it just took).

A pause STR did not make (the Spotify app, the speaker's own key) has no place
on record and resumes with the plain Play as before. The Spotify-app pause
keeps its own hook (`connectPauseStands`), and the resume repair veto
(`webui/resume_veto.go`, #2253) still judges the result.

Not yet measured on hardware: the size of the speaker's start-up delay after
the fresh push, which the 1.5 s rewind is meant to cover.

### A skip during STR's pause keeps the pause (`pauseskip.go`)

Field case (Portable, 2026-12-04): a Spotify preset paused from STR, Next in
the app six seconds later. The room heard the next song about 70 s in:

- go-librespot's Next always plays the song it moves to (`loaded track ...
  paused: false`). The pause had landed, so the stop latch let the engine's
  "playing" through as somebody starting Spotify from the app: the auto-switch
  pointed the paused speaker at the stream and the place on record was dropped.
- The skip's cut (`NoteSkip`) was consumed only at a boundary that reached a
  speaker. The new song's BOS passed with none (`boxAttached=false`), the cut
  stayed armed, and once the speaker attached the drain threw away every page
  of the new song (`attachedMs=7651 forwardedKB=0`, then
  `ERROR_NO_DECODED_DATA`) while the engine, no longer paced, raced on through
  it.
- The skip recovery read the silent speaker as a failed skip and recalled the
  slot, which kept the song where the engine had raced to.

Now the cut ends at the boundary it waits for, with or without a speaker
(stamped as a boundary with nothing stale delivered, so the recall re-push
stands down). With no speaker on the stream an armed cut throws away no more
than 20 s of audio unpaced (`cutRaceMaxSec`); past that it still drops, at the
music's pace, and a speaker that attaches takes over at once.

With a speaker on the stream the cut is never bounded. The first version of
the bound counted every second the cut dropped, speaker or not, and broke the
ordinary skip (Portable, 2026-12-04 06:25): the pipe and the box's lead held
more than 20 s of the old song at the press, so the budget was spent 6 s in,
before the engine had loaded the next song (15 s, against 6 s for an unpaced
skip a few minutes later). The rest of the old song went at the music's pace,
the box starved (`BUFFERING` for 20 s), the boundary reached it 28 s after the
press, and with the skip's 15 s window run out it was taken for a skip in the
Spotify app and re-pointed. Racing with a speaker attached is bounded in time
anyway: by the new song's boundary or the cut's own window (15 s for a skip,
30 s for a recall). A bound by wall time since the press would only repeat the
window, and one counting only the audio written after the press cannot be
measured from the pages (nothing in them says when the engine wrote them).

A skip while STR's pause stands keeps the pause. `NoteSkip` marks it, and the
engine's "playing" inside the skip's 15 s window is taken as the skip's own
echo: no auto-switch, no lifted latch, the place stays on record. The drain
keeps the new song's first pages from its BOS (`pausedSkipPage`, up to 192 KB,
held to the music's pace) and pauses the engine on them. The resume finds the
engine on another song than the one paused, so it does not seek; the kept
pages go into the resume gate first and the engine's audio follows from where
it stopped, so the speaker's fresh attach starts the new song at its first
page (logged as `the resume starts the song the engine moved to during the
pause`, without the paused song's `targetSec`). A speaker that takes the stream on its own gets the kept pages first
too, and a second skip during the pause replaces them with the next song's.
Any other song that starts first (a preset recall, a play from the Spotify
app) drops them at its own BOS, so a speaker pointed at the stream for a
preset never hears the kept start ahead of the preset's song. The skip recovery in webui (`spotifyRecoverAfterSkip`) stands down while the
pause stands (`PauseStands`): a paused speaker is not a failed skip.

### Liked Songs from the remote's thumbs keys (`liked.go`, `webui/likekey.go`)

Thumbs up while STR's Spotify plays saves the current song to the account's
Liked Songs, thumbs down removes it (discussion #1165; the key rules are in
`docs/AUTOMATION.md`). `LikeCurrentTrack` and `UnlikeCurrentTrack` read the
loaded song from the engine's `/status` and post it to the engine's
`POST /library/liked` as `{"uris":["spotify:track:..."],"liked":true}` or
`"liked":false`. The value is always sent: the engine answers 400 without it.

A repeat of the same action on the same song inside 30 s is answered from
memory (a save re-stamps the song's "added" date). The memory holds the
action as well as the song, so a removal right after a save and a save right
after a removal are always written. The keys do not ask whether the song is in
the list before removing it (`GET /library/liked` exists for that): the
collection write carries the removal either way, so a song that was not
liked is not an error and costs no second round trip.

The heart on the phone page does show the state (`CurrentTrackLiked`, `GET
/api/spotify/liked`): it asks `GET /library/liked` once per song. The last
known state (read or written, per song and account, memory only) is repeated
as `liked` in `/spotify/info`, so a press on the remote shows on the page too.
Not known leaves the field out and the heart empty.

No Web API call and no OAuth scope are involved. The engine writes to
Spotify's internal collection service (`spclient` `/collection/v2/write`,
`is_removed` for a removal) with the session it plays with. The access token
`POST /token` hands out is deliberately not used: whether it carries
`user-library-modify` for `PUT /v1/me/tracks` is not known, and the Web API
is the part Spotify rate-limits for hours on some households (see the plan
read above).

The route is in the fork since the 2026-10 upstream merge (upstream
`479f3fc`, `feat: add POST /library/liked and /library/playlists/add_tracks`).
It is not in the `features` list of `GET /`, so an older build is told by its
answer on the press itself: the engine's router is `net/http`'s `ServeMux`,
which answers an unknown route with 404 (or 405) and a text body, while the
daemon's own error answers carry no body. That reads as `engine-too-old`.
The daemon's other answers: 200 written, 204 no session, 400 not a track URI,
403 passed on from Spotify, 502 or 500 for everything else Spotify refused
(a 401 or 429 from the collection service arrives as one of those two, the
daemon does not pass them on as such; STR still maps a 401 or 429 should a
later build do so).

Field state (2026-11-18): the save is confirmed on a Portable with the
release engine (key trace, write, panel notice, the song in Liked Songs). The
removal has not run against Spotify from STR yet.

### Volume: the speaker owns it, the app's slider follows (`volumesync.go`)

The engine runs with `external_volume`, so a Connect volume command only
arrives as a `volume` event that STR writes to the speaker. The other
direction (speaker keys, IR remote, the STR app, the Bose API) is the box's
gabbo `volumeUpdated` frame, which carries the new level; STR passes it to
the engine with `/player/volume`, waiting out a key burst first. Every value
STR sends either way is remembered for 3 s and its echo is dropped by value,
so nothing bounces.

In a group the engine runs only on the main speaker, so STR moves the members
(`internal/webui/spotifygroupvolume.go`): by the number of steps the main
speaker moved, like the group slider, and never to its level. The step is
counted from the speaker's own level, read at the start of a drag. Values that
are skipped during a drag cost no distance, because each write is worked out
from the level the member had when the drag began. A member that reached 0 or
100 gets its distance back within the drag, 0 silences the whole group until
the slider goes up again (each member's distance is kept as long as it is
silent, less what the main speaker was turned up on its own meanwhile above its
old level; a volume key in the first 3 s ends the silence only once they are
over, because its frame can be from before the 0), the other half of a stereo pair gets the main
speaker's level, and a level somebody gives a member meanwhile is where that
member goes on from. When the main speaker's level is not known, or STR is
holding it for a muted wake, the members keep theirs; only 0 is always passed
on. The volume keys and the Spotify app share one gesture, so a member has one
writer. As a safety net a member never rises by more than the main speaker
rose since the gesture took it, and never when that one fell. A line `held a
member back` at WARN with all inputs says when it bit.

An older go-librespot announces a new device at volume 100 % whatever
`initial_volume` says: under `external_volume` `daemon/player.go` skips its
`initialVolumeOnce` block and `initState` (`daemon/player_state.go`) hard-codes
`player.MaxStateVolume`. That is why the app's slider sat at max and the first
touch sent max to the speaker. STR therefore seeds the speaker's level at the
engine's `playback_ready` event (the session has just registered the device),
again when its events socket connects, and on `active` only if the engine
does not hold the level yet. The current fork starts a session at the last
volume set in this process, else at `initial_volume` (`sessionVolume` in
`daemon/controls.go`). STR writes `initial_volume` before the speaker answers,
so the value for "not known yet" is a quiet one and not 100. A narrow guard
stays: a Spotify volume of 100 that would raise the speaker by 25 points or
more, or that arrives while the speaker's level is not known, is held for 1.2 s
and dropped if another level follows (logged `ignored a jump to full volume`).

`volume mirrored to box` is the line to read when a speaker "jumped by
itself": `from` and `pct` are the old and the new level (`from=-1` not known),
`sliderWas` is the Connect volume before it, `sameValuePushedAgoMs` how long
ago STR itself last put that value into the engine (a little over 3000 means an
echo that came back too late, -1 never) and `groupMembers` how many members
moved with it (-1 while they are still being looked up). One line every 2 s at
most, but every rise of 25 or more is logged. The
`spotify_volume` debug section shows both sides and the engine's live Connect
volume.

## Why native Spotify works without the Bose cloud

Spotify Connect has two login paths. Bose's app used the **account-linked**
one: enter your account in the Bose iOS app, the Bose cloud brokered the
Spotify OAuth and stored the account on the speaker so it appeared
everywhere. That broker (the Bose cloud) is dead, which is why the account
can no longer be changed from the Bose app.

But the **zeroconf path** is independent and alive: the speaker's eSDK
advertises Spotify Connect on the LAN; the user's Spotify app (logged in
to their account) discovers it and performs the login handshake **itself**,
handing the speaker a one-time credential derived from the app's own
session (via the eSDK's Diffie-Hellman exchange). The speaker logs in to
Spotify's AP (port 4070) directly and streams from the CDN. The Bose cloud
is never in this path, so it survived the shutdown. Evidence:
now_playing shows `sourceAccount="SpotifyConnectUserName"` with no stored
account, and the box holds a live TCP connection to a Spotify AP on 4070.

## Connecting accounts (there is no "linking" step)

Any Spotify account just: open the Spotify app on the same Wi-Fi as the
speaker, tap the device picker, choose the speaker, play. The app does the
auth; whoever connects last controls it. No Bose app, no stored account,
no cloud, no STR config. The only thing lost versus the old Bose flow is
the permanent "appears everywhere under one account" presence (that needed
the cloud-brokered stored account); the practical pick-and-play works.

STR's role: the marge stub answers the Bose cloud source-provider list,
so BoseApp enables the SPOTIFY source, loads the eSDK, and advertises
zeroconf. STR therefore likely delivers native Spotify essentially for
free (to confirm: whether a post-cloud box without STR leaves the source
disabled).

### When Spotify refuses the saved login (`internal/spotify/credreject.go`)

go-librespot persists the tap's credential in `state.json` and logs in
with it on every start. When Spotify stops accepting it (password change,
"sign out everywhere", revoked account), the engine exits fatally with
`failed authenticating accesspoint with stored credentials: ...
BadCredentials` before it ever serves a tap. Until v1.0.3 the supervisor
paced that as an ordinary crash (cap one minute), so the box restarted the
engine every minute forever and never appeared in the Spotify app again
(ST10 bundle, 2026-10-04: 150 cycles and counting).

The supervisor now recognises that exit, moves the refused login aside
(`rejected-credential.json` in the config dir, plus `.rejected` on a
legacy `credentials.json` and on an identical per-account copy) and
restarts the engine with no saved login: a tap in the Spotify app logs it
back in. If the same refused login keeps coming back, or nothing could be
moved, consecutive refusals back off 1, 2, 4 ... minutes up to 30.
`ImportCredential` refuses to stage the refused blob again. When the refused
login was one a key's account switch had put in, the login it replaced goes
back in the same step (`switchrefused.go`), also when the switch had stopped
waiting by then; a login of another account saved since is left alone. The
`spotify_auth` debug section shows the state (no account names).

### Removing the Spotify logins from a speaker (`internal/spotify/forgetlogins.go`, #2533)

A speaker keeps the login of everybody who picked its "(STR)" entry: the
active one in `sp-cache/state.json`, a copy per account in `sp-accounts/`,
what each account is called and which plan it is on (`names.json`,
`plans.json`, `refused.json`), and a login Spotify refused
(`rejected-credential.json`). Keys play with these logins, also keys saved by
another person (`keyaccount.go`, `busyaccount.go`). Until v1.17.2 the only way
to take a login off a speaker was Remove STR: a Bose factory reset does not
touch `/mnt/nv/streborn` (docs/THREAT-MODEL.md), and nothing in the apps
removed it (discussions #2434, #2533: a login added by accident, and a key
saved by one account that played with another person's stored login).

`DELETE /spotify/credential` (LAN only, like the export) removes all of them,
on the desktop app's Spotify tab: **Spotify accounts → Remove Spotify logins**
on the speaker's row. The engine is stopped and held back until the files are
gone (`credMu`), then starts without a login, exactly like a fresh install:
the "(STR)" entry stays in the Spotify app and the next tap logs it in again.
A write of a login that was read before the removal (an account switch under
way, the restore after a refused switch, staging a stored copy) is dropped
(`loginGen`), so nothing brings a removed login back. What stays: the keys
(with the account id they were saved under), the streaming quality choice,
the busy-account switch, and the engine's device id and volume. The log line
names counts only, never an account.

Only this speaker is cleared: a login copied to other speakers with "Copy the
Spotify login" stays there until it is removed on each of them.

A removal while the speaker plays STR's Spotify stream stops the speaker at
once (`webui/spotifyforget.go`), as a stop of the owner's: the engine restart
has ended that stream for good. Left alone, the speaker played out its buffer,
gave up with a BAD_URL half a minute later, and the drop recovery took that
for a stream to bring back (#1077 Issue 40: a library album the speaker had
played that morning started by itself).

### A session the Spotify app takes over is the play on record (`activatereason.go`)

The auto-switch (`SetOnActivate`) always points the speaker at the slot-less
`/spotify/stream.ogg`, but the reason travels with the call
(`ActivateReasonOf`): a takeover (the app started playback while the speaker
was on another source), a context change (another playlist picked in the
app), or a re-point of the same session (an app skip or seek, or any switch
while one of STR's own recalls is in flight). The first two record the
slot-less stream as the play on record (`webui.NoteSpotifyAppPlay`), so the
drop recovery, the skip recovery and the resume repair leave an app session
to the Spotify app instead of recalling the key, station or library track STR
started before. Before, the record kept that older play, and a dropped app
session brought it back: Spotify key 9 recalled hours after it was last
pressed, or a library album (#1077 Issues 37 and 40, ST10 on v1.20.0).

### Telling the apps what a key press ended with (`webui/keyoutcome.go`, #2318)

A Spotify key answers the press at once and loads the playlist afterwards.
A hardware key, a Home Assistant press, or an app press whose answer already
returned has no one to tell when that later part gives up or changes course,
so the key tile only lit up and went dark again. The agent keeps the last
such outcome per slot, only for outcomes it is certain of:

| code | when |
|---|---|
| `no-login` | the play found no login the speaker can use (`ErrNoSpotifySession`, or the hardware path's `CanRecall` gate) |
| `not-reachable` | a login is there, no session came up in time, also not on the second try (`ErrSpotifyNotReachable`) |
| `account-refused-played-current` | Spotify refused the key account's login, the previous login went back and the key played with it (`switchrefused.go`, `KeyAccountRefusedSince`), with the account's display name or none, never its id |
| `spotify-refused` | the audio key was refused (PlayPlay); the apps reuse the refusal notice's first line. With `keyFree="1"` the key belongs to another account, one on Spotify Free (`account` carries its display name), and the account refused is the Premium one signed in: the apps say both and how to fix it (`keyaccountfree.go`, #1077). A key account without a login on the pressed speaker has no known plan there, so the other speakers are asked (agents from v1.24.0 hand plans out); when none knows it, the plain refusal stands. An app that does not know the mark shows the plain refusal |
| `account-busy-played-other` | the key's account was playing on another device, so the key played with another household account (`busyaccount.go`); `account` and `playsAs` carry both display names |
| `account-busy-continued-other` | the key's account started playing on another device while the speaker played the key, and the speaker went on with another household account; the note goes to the lowest key holding that context |
| `key-account-no-login` | the key holds its account's own list (Liked Songs, a collection) and the speaker has no login of that account, so it did not play (`keyaccountnologin.go`); `account` carries its display name |
| `key-login-missing` | the key's account has no usable login on the speaker, the account logged in played it instead and could not open the key's list (the engine logged a context resolve failure, typically 403 for another account's private playlist), so it did not play; the speaker is stopped instead of the verify's dead re-attach (`keyloginmissing.go`, `ErrKeyLoginMissing`, discussion #1077). Also when the account logged in is known to be refused or free and no other stored one works: then nothing is played at all (`keywithoutlogin.go`, #1587); `account` carries its display name |

Nothing is recorded when a newer press or play took over first. The next
press of the slot clears its outcome. `/api/status` carries the outcomes of
the last two minutes as `<strKeyNote slot code id ageSec account/>`
elements before `</nowPlaying>` (none otherwise), so the desktop app and the
phone remote read them from the poll they already run: no new poll, no
timer, no write. Each app shows a note once (under the keys on the desktop,
in the notice area on the phone), until it is dismissed or the key is
pressed again; a note that was on screen does not come back after a
restart. Before a Spotify key goes to an agent older than v1.22.3, the desktop
app reads the speaker's version and does not send it when the engine is
missing: such an agent worked through its retries for about a minute first
(`enginestate.js` `refuseKeyWithoutEngine`, #2694). The `key_outcomes` debug section has every slot's last outcome.

### Where the account plan comes from (`accounts.go`, `accountplans.go`)

The Premium/free plan gates preset saves and recall (`PremiumRequired`).
It is taken from the engine first: Spotify's access point sends a
ProductInfo packet at login, and the fork's `GET /status` reports it as
`product_type` (JRpersonal/go-librespot PR #7) in the same answer as
`username`, so the plan is tied to the account that is logged in. That
answer is fresh: it gates exactly like a `/v1/me` answer and is stored in
`plans.json`. Only an engine without the field (or before the packet has
arrived) falls back to the Web API `GET /v1/me`, which on some households
answers 429/503 for hours (#1077). The log says once per engine process
which source was used: `read the account plan from the engine` or
`read the account plan from Spotify`.

The recall gate asks `PremiumRequiredFor(<the key's account>)`, not the
plan of whoever is logged in. A key saved by another account that has a
credential copy in `sp-accounts/` switches to that account before it plays,
so the logged-in account's plan says nothing about it and does not refuse
it. Until v1.6.4 it did: with the engine sitting on an account that had
lapsed to free, every Spotify key on the speaker answered
`spotify-premium-required`, the Premium account's keys included, until that
Premium account was tapped in again (discussion #1947). A key of the
logged-in account, a key without an account, and a key whose account has no
usable copy (it would play with the logged-in account) keep the old answer.
Before all of these, a key whose own account is known not to stream on (STR)
and that plays with a working household account instead is never refused
(case `key-account-cannot-play-uses-another`, see "A key whose account cannot
stream on (STR)" below).

Both gate log lines (`... account is free/open, recall needs Premium ...`, app
and hardware key) say which of those cases decided: `account` is the key's
account, masked like every other account in the log, and `why` comes from
`PremiumRequiredForWhy`: the case (`key-has-no-account`,
`key-account-is-logged-in`, `key-account-has-no-stored-login`,
`key-account-stored-login-unusable`), the logged-in account (masked), its
plan as read in this engine run, whether the engine's free-account log line
latched, and the plan remembered for the key's account. The `presets` section
of `/api/debug/state` carries the same masked `account` per key, so a bundle
shows which keys belong to which account without naming anyone.

The account's display name (`accountnames.go`) comes from the profile view
(next section) or from `/v1/me`. So when the engine reports the plan but no name is
remembered for that account, the check makes one `/v1/me` call per
engine process for the name alone (honouring the 429 quiet window). The
`product` in that answer is ignored: the engine's report gates. Once the
name is known, the engine path makes no Web API call at all.

A call that gets no answer (a 429, an error, or Spotify's quiet window still
running) schedules a retry (`accountnameretry.go`, #2318: three ST10s kept
"unknown" names because their one try per engine process got a 429): after
2 min, 10 min, then 1 h, never sooner than the quiet window (which honours
`Retry-After`), at most three retries per engine process. No timer: the next
`/spotify/info` read (`PremiumRequired`) starts a retry once it is due, so a
speaker nobody looks at asks nobody. Each retry and the give-up are logged
with the masked account.

A 429 logs what its body says about why (`rateLimitBody`): the Web API's
`error.reason` (`QUOTA_EXCEEDED` for a client over its quota, absent for the
short-term limit) and `error.message`, bounded to one short line, in the
error text of the `could not read the account name/plan` line. Discussion
#1077 (2026-12-15) is why: three ST10s and several accounts got a 429 on
every try for days, first try of an engine process included, which no
per-account limit explains and points at the client id the engine's token is
issued for. The desktop app's accounts card then shows "Logged in" and
nothing more, no sentence promising a name.

A call that never reached Spotify because the engine handed out no access
token (its `/token` ran into the deadline, typically right after another
account connected from the Spotify app and the engine was still logging in),
or whose answer could not be tied to the account because it changed during
the read, first gets a short burst instead: tries after 5 s, 15 s and 45 s,
once per engine process, ending at the first name or answer. Only if the burst
ends without one does the schedule above take over. This is the one place the
name is asked for without a `/spotify/info` read: the person who just
connected the account is looking at the accounts card right then.

### Where an account's name comes from without the Web API (`accountnameprofile.go`)

Older accounts have a user name somebody chose, newer ones a random id. For
those the apps need the display name, and `/v1/me` answers 429 for days. The
agent therefore also reads Spotify's client service, with the engine's session
token (`POST /token`, a Login5 token):

`GET https://spclient.wg.spotify.com/user-profile-view/v3/profile/<id>?playlist_limit=0&artist_limit=0&episode_limit=0`

The JSON answer has `uri` (`spotify:user:<id>`), `name`, `image_url`, counts and
`is_current_user`. It names any account, so one token serves every login stored
on the speaker, and it does not matter who is logged in when the answer comes.

Evidence (read 2026-12-31; Spotify documents the endpoint nowhere):

- librespot has it as `get_user_profile` (`core/src/spclient.rs`), sent with its
  Login5 token, and says there that these endpoints work without a client token.
- SpotOn (`API/SpClient.pm`, `getDisplayName`) sends a Login5 token of the
  librespot client id and nothing else, which is what STR sends.
- RyoTunes for Windows (`profile_name.go`) uses go-librespot and added it for this
  very case, `/v1/me` answering 429. Boombrick and Spotimy use it on go-librespot
  too, for the names of other people as well.
- Without a token, or with a bad one, it answers 401; a made-up path answers 404.

Not confirmed: an answer to a token of STR's own engine, a rate limit of its own,
and whether `uri` always carries the id STR knows (the answer also has a
`public_id`). The log says how it answered: `asked for an account's name`,
`source=profile-view`, `answer=200`, `200, no name`, `200, not this account`,
`profile-view-403`, or how the connection ended. `source=engine-token` means the
engine handed out no token and Spotify was not asked. The line carries no
account, name or address.

When: in the plan round (`accountplanlearn.go`), a minute after the engine
logged in or 5 s after a login was copied here, and before a due `/v1/me` retry.
It waits while music starts. Each account without a name is asked once in six
hours at most; a refusal other than 404 ends the round, because the next account
would hear the same. A 429 here starts no quiet window for the Web API. An empty
name, or one that only repeats the id, is not kept, and the apps go on showing
"Account 316r7m…".

### Where a key's name and cover come from (`serve.go`, `webui/spotify_key_label.go`)

A Spotify key stores a name and a cover URL beside its context URI. The apps
send neither on a save (the desktop app sends the now-playing name or the
placeholder "Spotify", the held hardware key always "Spotify"); the agent
fills them in `savePresetSlot` from `PlaylistMeta`:

1. Spotify's public oEmbed endpoint, no token.
2. Whatever oEmbed left empty, from the Web API
   (`/v1/playlists/<id>?fields=name,images`, likewise albums, tracks and
   artists) with the engine's access token. oEmbed only knows public content;
   a playlist it has no answer for was stored as "Spotify" with the green glyph
   however often it was saved (discussion #1870, one playlist on two speakers).
   Skipped without an engine and inside the Web API quiet window the plan read
   keeps; a 429 here starts that window.
3. Still no cover on a save of what plays: the playing song's album cover.

A key that ended up without a cover, or still called "Spotify", is completed
the first time it plays: the song hook (`NoteRecentSpotifyTrack`) finds the
key holding the engine's context, repeats the lookup at most once per playlist
per agent run, and otherwise takes the playing song's album cover. The store
is written only when a field changed (at most twice in a key's life), a name
the user typed is never replaced, and only a new name is pushed to the
speaker's own key entry. The apps pick the change up through the preset
revision. The live now-playing art is still never drawn on a key.

That one lookup can fail without Spotify ever being asked: the engine had no
access token in time (an ST30, 2026-12-12: a playlist started four seconds
after a second account connected, `/token` ran past the lookup's deadline).
`PlaylistMetaRetry` reports that case apart from a final "Spotify does not
know it" (a 4xx), and the webui then asks again in the background after 5 s,
15 s and 45 s, once per playlist per agent run (`webui/spotify_meta_retry.go`).
The first answer with a name renames the open Recently played card and its
rows already in the history (a song cover the card took as a stand-in is
replaced by the playlist's cover), and gives a key that still carries the
placeholder its name, under the same rules as above: a name the user typed
stays, a cover the key has stays, and nothing is written when nothing changed.

### Streaming quality: Premium defaults to 320 kbps (`quality.go`)

The engine's Vorbis bitrate (`bitrate:` in `config.yml`) is decided per
speaker, in this order:

1. **An explicit choice** made for the speaker in the desktop app (Spotify
   tab, "Streaming quality": 160 or 320 kbps; 96 via the API) always wins.
2. **Otherwise the default follows the account plan:** 320 kbps for a
   Premium account, 160 kbps for any other plan, and 160 kbps while the
   plan is unknown. Spotify serves the 320 files only to Premium, so a Free
   account gets 160 anyway. "Automatic" in the selector (POST
   `/spotify/quality` with `{"bitrate":0}`) goes back to this default.

**When it is applied.** At every engine start `prepareBitrateForStart`
computes the bitrate from the plan remembered in `plans.json` for the
account whose credential `state.json` names (falling back to the account
the engine was last seen logged in as), rewrites `config.yml` only if the
value changed, drops the late-joiner header cache only if the new process
runs at a different bitrate than the last one, and logs one line:
`spotify: engine streaming quality kbps=320 reason=premium-default
plan=premium`. Reasons are `chosen`, `premium-default`, `free-default` and
`plan-unknown`.

A plan answer that arrives later (a fresh install, the very first check)
and moves the default never restarts the engine on the spot, not even when
idle, because a plan read lands right after a login, when somebody is
about to listen. `reconcilePlanBitrate` rewrites `config.yml` and marks the
restart as owed; the box's next detach from the stream (after the usual
10 s grace) or the next engine start pays it. The owed restart is armed at
most once per account and target bitrate per agent process
(`bitrPlanTried`), so a start that cannot see the plan and the plan read
that follows it can never take turns restarting the engine. An explicit
choice is never touched by a plan answer. Choosing a bitrate that already
runs (320 on a Premium speaker on the default) only records the choice and
does not restart.

**Storage and migration.** `sp-bitrate.txt` (beside `sp-accounts/`) still
holds the chosen number, so a downgraded agent reads it as before. A new
sibling `sp-bitrate.choice` marks it as an explicit choice. Automatic
removes both. A `sp-bitrate.txt` without the marker was written by an
older agent: its selector only offered 160 (the default) and 320, stored
nothing while the default ran, and selecting 160 on a speaker already at
160 was a no-op. Such a file says 160 only after somebody tried 320 and
went back, which was the only way back to the default that UI had, so a
legacy 160 is read as **the default** (a Premium speaker moves to 320 at
its next engine start). A legacy 96 or 320 can only have been chosen and
stays an explicit choice. Whoever wants 160 on Premium picks it once more
and it sticks, now with the marker.

**Where it shows.** `GET /spotify/quality` answers `bitrate` (what
`config.yml` carries), `pending` (a restart is owed), `choice` (0 =
automatic) and `reason`; an older agent omits `choice`, which is how the
desktop app knows whether to offer "Automatic". Each speaker row in the
desktop app's Spotify tab reads e.g. "Streaming quality: 320 kbps (Premium
default)". The phone page has no quality setting.

## Goal

A SoundTouch speaker running STR should be linkable to one or more
Spotify accounts and then appear as a playback target ("device") in the
Spotify app, so a user picks it in the app and audio plays on the
speaker. The Spotify setting is network-wide: it is configured once in
the desktop app and rolled out to every speaker on the LAN.

## The constraint (why the old path is dead)

Dead is the account-linked path only: the Bose cloud brokered the login and
kept the account on the speaker, and Spotify presets hung off that account.
The speaker's native Spotify Connect entry itself still works over zeroconf,
see "Why native Spotify works without the Bose cloud". (This section used to
call the native source dead as a whole; that was wrong.) STR cannot start
playback or fill a preset key through the native entry, so those features need
a Spotify Connect implementation STR controls. See #78 for the longer history.

## How Spotify Connect actually works

A Connect "device" advertises itself on the LAN over mDNS/zeroconf
(`_spotify-connect._tcp`). The Spotify app discovers it and authenticates
through Spotify's own servers, so:

- **No password is stored on the device** in zeroconf/discovery mode. The
  user picks the device in their app and it just works.
- **Multiple accounts work for free**: anyone on the LAN sees the device
  and can take it over from their own app. This satisfies "one or more
  accounts" with zero per-account configuration.

This is the UX the goal asks for, and it is implemented by the open
`librespot` family.

## Building blocks (researched)

| Project | Lang | License | Zeroconf | Audio out | Notes |
|---|---|---|---|---|---|
| [librespot](https://github.com/librespot-org/librespot) | Rust | **MIT** | yes (discovery mode) | ALSA, pipe, subprocess, ... | Reference impl. MIT = clean to bundle. |
| [go-librespot](https://github.com/devgianlu/go-librespot) | Go | **GPL-3.0** | yes (builtin mDNS or avahi) | ALSA, PulseAudio, **pipe** (s16le/f32le) | Active. Has an HTTP control API. GPL matters, see below. |
| [AfterTouch / gesellix](https://github.com/gesellix/Bose-SoundTouch) | Go | - | - | - | Community post-cloud SoundTouch toolkit; references for the box side. |

### Licensing (decisive)

STR is Apache-2.0 (MIT up to v1.0.12). **go-librespot is GPL-3.0, so its Go packages must never be
imported/linked into STR's Go code** (that would force STR to GPL).
Either implementation may only be used as a **separate sidecar binary**
invoked over a process boundary (exec + its HTTP API / pipe), which is
mere aggregation, not a derivative work. STR uses go-librespot exactly
this way: it execs the binary and talks to it over localhost HTTP, never
importing its packages, so STR stays Apache-2.0. Shipping a GPL-3.0 binary
obliges us to offer its source; it is public and the build is pinned +
Sigstore-attested (`go-librespot.yml`). See the Decision update at the
top: go-librespot is chosen for its local control API; librespot-org
(MIT, no GPL obligation) remains the fallback.

## Where does the audio go?

A Connect receiver decodes the Spotify stream to PCM and needs an audio
sink. On the box, Bose owns the audio output, which first looked like the
hard blocker. It is not: STR already plays audio on the box by pointing
its UPnP at an HTTP stream, so the on-box receiver can feed that same path
on loopback (see Architecture A). The design:

### Architecture A: on-box sidecar (the chosen path)

The STR agent ships and supervises a librespot sidecar **on the speaker**
in zeroconf mode, so the box itself appears as its own Connect device.
No PC has to be running; the network-wide config is rolled out to every
agent and each box self-advertises.

**The audio path is the key insight, and it is already solved in STR.**
STR does not write audio to ALSA; it plays on the speaker by pointing the
box's own UPnP AVTransport at an HTTP stream URL (the radio path,
Box:8091). Architecture A reuses exactly that:

1. on-box librespot runs in zeroconf mode (box = the Connect device);
2. when a user plays, librespot decodes to a **local HTTP stream** served
   by the agent's stream layer (pipe backend -> PCM/WAV over HTTP, or a
   light transcode);
3. the agent tells the box's own UPnP to play
   `http://127.0.0.1:<port>/spotify`.

So there is no direct ALSA access and no fight with Bose's audio
ownership: Spotify audio reaches the speaker over the same proven path as
radio. The remaining unknowns shrink to a hardware session:

- librespot ARMv7l build (Rust, MIT) and NAND footprint, stripped.
- sustained CPU on the weakest model (ST10): decode + serve/transcode.
- play / pause / seek latency through the Bose UPnP buffer.
- track metadata: surface the current title via the agent's now-playing.

### Architecture B: desktop bridge (fallback only)

librespot runs on the desktop host instead, advertising one device per
speaker and re-streaming to the box via UPnP. This was considered and
**rejected as the primary path**: its one distinguishing piece (re-stream
from the PC) is thrown away in A, so it does not de-risk A's real
question, and it forces the PC to stay on while the device shown is a
PC-hosted proxy, not the box itself. Keep B in reserve only if librespot
turns out not to run on the box at all (NAND / CPU limits).

## Network-wide config and rollout

Per the requirement, Spotify is one network-wide setting, configured in
the desktop app and applied to all speakers:

- A single `spotify` config object (at least: `enabled`, device-naming
  pattern, bitrate, normalization) lives in the desktop app.
- **Architecture A:** the desktop app pushes that config to every
  discovered agent (a new `/api/spotify/config` on the agent, same
  rollout pattern as presets/region). Each agent starts/stops and
  configures its own librespot sidecar. Each box self-advertises, so
  multi-box is natural.
- **Architecture B:** the desktop app owns N librespot instances (one per
  speaker) directly; "network-wide" is intrinsic since one app manages
  all of them. Heavier on the host (N decoders, N streams).
- Multi-account needs no rollout: zeroconf stores no credentials, so the
  same `enabled` config gives every account on the LAN access to every
  speaker.

## Proof-of-concept plan (Architecture A, on approval)

A hardware session on the test speaker (SSH to the maintainer's own box
on his LAN):

1. Cross-compile librespot for ARMv7l (Rust, MIT), strip it, and check
   the NAND footprint against free space.
2. Run it on the box in zeroconf mode; confirm the box appears in the
   Spotify app and a session starts (no audio yet).
3. pipe backend -> a minimal agent HTTP endpoint that serves the PCM/WAV
   stream on loopback.
4. Point the box's own UPnP AVTransport at `http://127.0.0.1:<port>/...`;
   confirm audio plays on the speaker and measure play/pause/seek latency.
5. Measure sustained CPU on the weakest reachable model.
6. Then wrap it: agent supervises the sidecar; a new `/api/spotify/config`
   receives the network-wide config the desktop app rolls out to all
   agents; surface track metadata via now-playing.

## Component choice: native eSDK now, librespot as the fallback

(Updated: the on-box test showed the native eSDK actually works via
zeroconf, see the TL;DR. So native is the primary path today; the
analysis below is why librespot is kept ready as the fallback for the
frozen-component risk, not why it is primary.)

The speaker already ships Spotify's official embedded SDK
(`/usr/lib/libspotify_embedded_shared.so`, dated Aug 2022) plus the audio
socket `/var/volatile/tmp/spotifyaudio.uds`. Bose used the account-linked
Connect model: you entered your Spotify account in the Bose iOS app, the
Bose cloud brokered the Spotify OAuth and pushed the credential to the
speaker, which logged in and registered with Spotify so it appeared in
your app everywhere. Only that broker (the Bose cloud) is dead; the eSDK
itself is intact.

Reusing the eSDK is in fact the primary path: it works today (zeroconf,
no cloud, verified). But it carries one structural risk that keeps
librespot in reserve:

- The eSDK is **frozen at Aug 2022 and will never be updated by Bose**.
  When Spotify next deprecates the protocol version or revokes the
  embedded partner key, native Spotify dies with no recourse, the exact
  vendor-abandonment failure STR exists to undo.
- Driving a closed Spotify C library with Bose's partner key outside
  Bose's flow is heavy reverse engineering with uncertain payoff.

### librespot on-box results (live, 2026-06-04)

Validated end to end on the taigan Portable except the final audio
plumbing:

- Builds + runs (static musl). OAuth login works; the credential is
  cached to `credentials.json` and is **persistent (survives reboot)** ,
  this is the session cache that makes autonomous presets possible.
- Authenticated as a Premium account and registered as a Spotify Connect
  device; it even shows up account-bound ("devices on another network")
  since local zeroconf is off on this box. **librespot refuses Free
  accounts** (`does not support "free" accounts`); the native eSDK does
  not, so Free users keep native live Spotify, presets are Premium-only
  (on-demand recall needs Premium anyway).
- **Idle RAM ~4 MB** (VmRSS 4208 kB), NAND 5.5 MB. Footprint is a
  non-issue.
- Control path works: pressing play in the app makes librespot decode and
  emit audio to the pipe backend.
- Audio routing is the one remaining build: run librespot with
  **`-P/--passthrough`** so it emits the raw Ogg/Vorbis stream (not PCM),
  have the agent serve that over HTTP (streamproxy), and point the box's
  own UPnP at it, so the Bose firmware decodes the Ogg (offloading the
  Cortex-A8). Then preset save/recall: a preset stores the Spotify URI,
  recall tells librespot to play it and routes the audio this way.
  (Pitfall found: without `--passthrough`, librespot writes raw PCM at
  ~176 KB/s; never let that land on NAND.)

librespot is the fallback because it is **open, actively
maintained (v0.8.0, Nov 2025), and STR controls its update path**: if
Spotify ever drops the frozen eSDK, we rebuild librespot from source and
ship it over OTA. It also does the
same **account-linked** model via its OAuth login (`librespot-oauth`), so
the familiar "appears in your Spotify app under your account" UX is
preserved, not just local zeroconf. This mirrors STR already replacing
the dead TuneIn integration with radio-browser. The eSDK reuse stays
documented only as a rejected alternative.

## How login works (no special Spotify partnership) and the data flow

librespot has no partner status with Spotify; it is reverse-engineered.
The robust, least-grey login is **zeroconf**, where Spotify's own app
does the authentication:

1. librespot advertises `_spotify-connect._tcp` on the LAN.
2. The user's official Spotify app (same LAN) discovers the device and,
   being legitimately logged in, performs the auth and hands librespot a
   reusable session credential. librespot itself does no OAuth here.
3. librespot logs in to `ap.spotify.com` with that credential and
   registers the device with Spotify's backend. From then on it shows up
   in the user's Spotify app, including remotely, exactly the
   account-linked UX Bose had. One-time LAN login, then account-bound.

Data flow during playback: control ("play on device X") goes through
Spotify's servers to librespot; librespot pulls the encrypted Ogg from
Spotify's CDN, decrypts it, and with `passthrough-decoder` hands the Ogg
through undecoded to the box, whose Bose firmware decodes and plays it
(Architecture A). Audio never streams phone-to-speaker directly.

A standalone OAuth path also exists (`librespot-oauth`, using a public
Spotify client id) but it is the more fragile, greyer route and is not
needed when zeroconf is used. The residual risk that Spotify breaks
unofficial clients is the reason for choosing a maintained OSS component
we can rebuild and ship over OTA.

The frozen Bose eSDK keeps no idle footprint to stop: `ps` shows no
Spotify process; the eSDK is loaded on demand only when Bose's (now
account-less, dead) Spotify source is selected. Integration just avoids
triggering it and ensures only librespot advertises Spotify Connect.

## Spike results so far

- **Build (transparent, from source):** `.github/workflows/librespot.yml`
  builds librespot v0.8.0 from source as a static-musl armv7 binary,
  size-optimised, Sigstore-attested, no opaque blob. Features:
  `with-libmdns` (zeroconf), `rustls-tls-webpki-roots` (pure-Rust TLS, no
  OpenSSL), `passthrough-decoder` (pass Ogg/Vorbis through so the Bose
  firmware decodes it, not the Cortex-A8). No ALSA.
- **Footprint:** the binary is **5.5 MB** (5,542,460 bytes). The box has
  ~20.4 MB free on `/mnt/nv`; the STR agent is 11.3 MB, so agent +
  librespot is ~17 MB, under budget. NAND is **not** a blocker, and a
  hand-rolled client would not save meaningful disk (a Go binary would be
  similar or larger). The library-vs-custom question therefore comes down
  to runtime RAM/CPU, not size.
- **Box profile (taigan Portable):** armv7l, single-core Cortex-A8
  (AM33XX) with NEON, glibc 2.15 (hence static musl), ~52 MB RAM
  available. CPU/RAM at runtime is the one open risk; `passthrough-decoder`
  exists specifically to keep decode off the box.
- **On-box run (taigan Portable, live):** the static-musl binary
  **executes** on the box (`librespot 0.8.0 ... exit 0`), confirming the
  build is compatible. With the 5.5 MB binary on `/mnt/nv` there is still
  14.6 MB free.
- **zeroconf is blocked on this box:** the kernel (3.14) has **no IPv6**
  (`/proc/net/if_inet6` absent, no `net.ipv6` sysctl), so libmdns's
  discovery server fails to bind (`os error 97`, EAFNOSUPPORT) and
  librespot, with no discovery and no credentials, exits. `avahi-daemon`
  is installed but not running.
- **Therefore the credential/OAuth path is the one for this hardware:**
  librespot with a provided credential authenticates straight to
  `ap.spotify.com` with no discovery server, side-stepping the IPv6
  issue, and it is exactly the account-linked model (device appears in
  the user's Spotify app). The zeroconf-is-cleaner point is moot here
  because the box cannot run the mDNS responder. (Alternative, not
  chosen: build `with-avahi` and run the box's avahi-daemon, more moving
  parts and Bose-mDNS conflict risk.)
- **Still to measure (needs a one-time OAuth login):** run librespot with
  cached OAuth credentials so it stays up, then idle RAM/CPU, CPU during
  a session, and play/pause/seek latency through the box's UPnP buffer.

## Spotify presets via librespot (multi-account design)

Native eSDK gives live Spotify but cannot recall a preset autonomously
(no persistent session). librespot with a cached credential can: a preset
holds a Spotify URI, recall tells librespot to play it, audio routes to
the box. The vision (which the Bose original never did): several household
members each log in their own Spotify account and save their own
playlists; a preset tile shows it is Spotify and whose account it is.

Data model (done, `internal/presets`): a preset carries `Type="spotify"`,
`URI` (the resource), and `Account` (whose it is) instead of a StreamURL.

Build phases:
- **P0 foundation (done):** preset model carries URI + Account, tested.
- **P1 single account:** agent supervises one librespot (cached cred,
  `--passthrough`), serves its Ogg over HTTP (streamproxy), recall =
  librespot play URI -> box UPnP plays the Ogg. Frontend: save the
  current Spotify now-playing as a preset (capture the URI) and play it.
- **P2 multi-account:** per-account cached credentials; a preset's
  `Account` selects which credential/session plays it (one librespot per
  account, or switch). OAuth done once per account.
- **P3 UI:** preset tiles show a Spotify badge + the account, so each
  member recognises their own.

Prerequisites that are their own work: the OAuth credential must reach
the box (desktop app does the OAuth in a webview, pushes the credential),
and librespot must be deployed (built in CI, see librespot.yml; shipped
on the stick / via OTA, MIT so bundling is fine after the security
audit).

### A key whose account cannot stream on (STR) (`keyaccount.go`)

A recall normally switches the engine to the account the key was saved
under (`switchAccountFrom`), so each household member's keys play under
their own account and never take over another member's phone session.
That stops making sense when the key's account cannot stream on (STR) at
all: switching to it stops what played, restarts the engine and ends in
the refusal notice. So a key whose account is KNOWN not to work plays with
an account that is known to work (`chooseKeyAccount`, asked by both recall
paths in `PlayAccount` and by the plan gate):

| Key's account | Logged-in account | Other stored login | The key plays with | Log case |
|---|---|---|---|---|
| works, or nothing known against it | any | any | its own account, switch as before | (none) |
| refused or free/open | works | any | the logged-in account, no switch, no restart | `fallback-to-logged-in-account` |
| refused or free/open | does not work | one works | that account (first in name order), switch | `fallback-to-stored-account` |
| refused or free/open | does not work | none works | its own account, switch as before, notice explains | `no-working-account` |
| refused or free/open, key holds Liked Songs | any | any | its own account as before | `key-holds-the-accounts-own-list` |
| no account on the key, or no usable stored login for it | any but the next two rows | any | as before (the logged-in account) | (none) |
| no stored login for it | refused or free/open | one works | that account (first in name order), switch | `no-login-fallback-to-stored-account` |
| no stored login for it | refused or free/open | none works | nothing: the press asks for the key account's login | `no-login-no-working-account` |
| no usable stored login for it, key holds Liked Songs or a collection | not the key's | any | nothing: the key does not play, the apps say whose login is missing | `key-account-no-login` |

The last row is `keyaccountnologin.go` (discussion #1077, issue 38): under the
logged-in account the shared Liked Songs alias plays that person's Liked
Songs, so a key whose account has no login here used to play someone else's
list under its own name. The app gate (`webui recallgate.go`, refusal code
`spotify-key-account-no-login` with the account's display name) and the
hardware key path refuse it before the speaker is woken, and `PlayAccount`
refuses a press that got past them (`ErrKeyAccountNoLogin`). The hardware and
background cases leave the key note `key-account-no-login`. Both apps tell the
person to pick the speaker's "(STR)" entry once in that account's Spotify app;
the capture loop stores the login within 15 s. Playlists and albums keep the
fallback: any account can open a public one. A private one only its own
account can open: the engine's context resolve answers 403 and the play 500,
and `PlayAccount` then returns `ErrKeyLoginMissing` instead of the bare
failure, so both recall paths stop the speaker and leave the key note
`key-login-missing` (`keyloginmissing.go`, discussion #1077). A bare 500
without the resolve line keeps the verify and retry, since a cold engine
answers the same way.

The two `no-login-*` rows are `keywithoutlogin.go` (discussion #1587): such a
key used to be played with an account already known to be refused, three
tracks were refused, and the message was about that account instead of the
missing login. With no other working login the press now ends before any play:
the app gate answers `spotify-key-account-no-login` with
`"reason":"login-missing"` before the wake, the hardware path and a press that
got past the gate leave the key note `key-login-missing`. Exceptions, where
the press goes on as before: the key's own account is on record as refused or
is on a free plan (the other speakers are asked for it), since signing it in
would not help; and once a day the logged-in account is tried after all
(`retestDue`), because only a play shows that Spotify lifted a refusal. A list
private to the key's account still ends as `key-login-missing` when the other
stored account cannot open it. The log line carries `next` (what the press
does), the debug section `keyAccountChoiceNext`.

What counts:

- **Refused**: the account is in `sp-accounts/refused.json`
  (`accountrefused.go`), which a refusal episode (the code-1 PlayPlay
  refusal, either trip described under "Known limitation") writes and the
  first audio that account plays erases.
- **Free/open**: the plan read in this engine run for the logged-in account
  (or its free-account log line), otherwise the plan remembered in
  `sp-accounts/plans.json`. A remembered free plan does not count against the
  logged-in account once the engine has delivered its audio: a free account
  gets none, so the plan has changed since.
- **Works**: not refused AND a known plan that is not free/open. An account
  whose plan the speaker has never read is neither: its own keys switch to
  it as before, and it is never picked as the fallback. A stored login
  Spotify rejected (`credreject.go`) is never picked either.
- A key holding Liked Songs (the shared alias id or any `collection` URI)
  never falls back: under another account it would play that person's list.

Nothing about what is SAVED changes: a key keeps the account it was saved
under. Once that account plays again (a tap on the (STR) entry from its own
phone clears the refusal and re-reads the plan), its keys switch back to it
by themselves.

While another account plays its keys, though, the passed-over account never
gets that chance by itself: a Premium subscription that lapsed to Free and was
renewed, or a refusal Spotify (or an engine fix) has lifted since, left the
key on the other account for good (discussion #1077, issue 36: the tester
re-saved the keys and proposed telling everybody to). So a key retries its
own account (`keyaccountretest.go`): once the evidence against it (the
refusal's record time in `refused.json`, or the remembered plan's
`checkedAt`) is a day old and no retry was made in the last day, the next
press plays the key with its own account again, once. If it plays, the first
audio clears the refusal and the plan the engine reports at login replaces the
remembered Free, so the key stays on its own account. If Spotify still refuses
it, the same press plays the key with the account it used before (the replay
below, or a switch back), and the engine reporting the plan as still free
sends it straight back without asking Spotify for audio. A free plan the
engine reported in this run is fresh evidence and is never retried. The cost
is one slower press a day per such account; the retry times live in memory
(nothing is written to the flash for them), so an agent restart can bring one
retry more. Log line: "trying the key's own account again; it may stream by
now". The plan gate (`PremiumRequiredForKeyWhy`, which takes the
key's URI for the Liked Songs case) answers "not required" for a key that
falls back, also for a key of the free account logged in now, with the case
`key-account-cannot-play-uses-another` and the account it plays as in `why`.

The press that first MEETS the refusal (nothing was recorded against the
key's account yet: its first refused press ever, or the first one after a
`refusalreset.go` wipe) used to stay silent, and only the next press fell
back (discussion #2534). Now `PlayAccount` replays it once
(`keyrefusedreplay.go`): when the play of the key's own account comes back
as a refused audio key and the engine run that refused it was logged in as
that account (`accountOfRun`), the refusal is recorded at once and the
account is chosen again; if that now gives `fallback-to-stored-account`, the
same press switches to that account and plays the key. Never a second play
under the refused account, and only once per press: the replay's result is
final. A failed play counts as refused only by what the engine reported since
that play began and in the same engine run (`playDenialHint`; the replay asks
for the same account only, an engine restart within the press is fine): the
refusal of an account left seconds before used to be taken for it, and the
working account switched to was stored as refused. A speaker that still holds such a wrong
record drops it through the daily retry above, with the account's first audio:
one try a day, used up as well when that play fails for another reason.
Log line: "Spotify refused the key's own account on this press;
playing the key once more with a stored account that can".

Each recall that passes over a key's account writes one INFO line
(`case`, `keyAccount`, `playsAs`, `loggedIn` masked, `reason` refused/free/
open). The `spotify_auth` debug section carries the last such choice
(`keyAccountChoice*`) and what the speaker knows against each account
(`refusedAccounts`, `accountPlans`), masked.

### A key whose account is listening elsewhere (`busyaccount.go`)

Spotify streams an account on ONE device at a time. A key saved under person
A's account, pressed at home, took A's session over and stopped A's phone; and
when A started Spotify on the phone, Spotify took the session off the speaker
and the music at home stopped. Both directions now leave A alone where another
household account can play instead.

**Forward (a key press, from the speaker, the app or the phone page).** In
`PlayAccount`, after `chooseKeyAccount` and before any account switch,
`avoidBusyKeyAccount` asks whether the account the key is about to play with
is PLAYING on another device. Paused is not busy. If it plays, the key's list
allows it and another household account is free, the key plays with that one:
the logged-in account first (no switch, no restart), otherwise the first stored
account in name order that is known to work (keyaccount.go's rule: not
refused, a plan known and not free) and is itself confirmed not playing
anywhere. When none is confirmed free, a working account whose playing state
could not be read (Spotify's 429 or its quiet window, a timeout) plays the key
(case `busy-elsewhere-uses-account-of-unknown-state`): it may disturb nobody,
the key's own account certainly does. An account known to be playing, a free or
refused one, one of unknown plan and one whose login Spotify refuses are never
picked. Otherwise nothing changes. One INFO line per decision, accounts masked,
the playing device by type only (`smartphone`), never by name; when no account
qualifies (`no-free-account`) the line and the debug section say for each one
why it was passed over (`skipped`).

**A start that names no account** (`avoidBusyLoggedIn`). `POST /api/spotify/play`
(an app, Home Assistant, a card of Recently played) and a key saved without an
account play with whoever is logged in, and until 2026-12-30 skipped the check:
a playlist started that way ended a podcast on the owner's phone. The logged-in
account now stands in for the key's. The question is put after the engine has
its session, costs one local call when nothing plays elsewhere, and ends the
same three ways: another household account plays, the account is taken because
the list is its own or nobody else is free (somebody pressed Play), or nothing
is known and it plays as before. `GET /api/spotify/play` carries the result as
`note` (`account-busy-taken-over` with `own-list`, `no-free-account` or
`switch-failed` when the account was taken).

After such a switch the other account stays logged in. So that the next start
without an account does not run as the wrong person, the speaker remembers whom
it set aside (`accountaside.go`, file `sp-accounts/account-set-aside`) and goes
back to that account when the list is its own or not confirmed public, or once
it is confirmed not playing. A pick in the Spotify app, a key that plays
with its own account, and a login copied here from another speaker end the
memory. A pick that arrives while a start is still loading does not: it looks
like that start's own echo, so only the next pick counts. While an account is
set aside such a start asks first whether anyone can play the list (at most 3 s,
once per playlist), then Spotify about the account (at most 4 s).

Liked Songs never play as the stand-in in that state, they would be the
stand-in's. When the account set aside cannot be logged in here (no usable login,
refused, free), the start ends with `spotify-not-logged-in`; when the switch back
fails, with `spotify-not-reachable`.

**A start that is no longer wanted** (`startwanted.go`). The checks and a switch
can take seconds. When another start, a stop or another source comes in that
time, the older start ends without switching, loading or leaving a note
(`ErrStartSuperseded`); this holds for keys too. It also takes back the cut it
armed for its first song, unless a newer start is under way.

Which start asks:

| Start | Asks |
|---|---|
| a key on the speaker or the remote, in the app, on the phone page, over the API | yes |
| an alarm, a snooze, the repeat of a key that fell silent, a re-push after a dropped stream | yes, each is a key's start (`recallSlotClean`) |
| `POST /api/spotify/play`, a key without an account | yes (`avoidBusyLoggedIn`) |
| Play after a pause, the engine's resume when the speaker attaches | the resume itself no, and it cannot take a session: once another device of the account plays, the engine has dropped its song and `/player/resume` has nothing to start. When the speaker does not hold the play, the repair (`watchResume`, `repairResume`) recalls the key that played, which is a key's start and asks |
| forming a group | no: at most the main speaker is pointed at the Spotify stream again (`zones_afterform.go`), which loads nothing in the engine |
| a pick in the Spotify app | no, the person moves the music there |

`GET /api/spotify/elsewhere` (LAN only, `elsewhere.go`) answers the question
without starting anything.

**Learning a copied login's plan (`accountplanlearn.go`).** "Known to work"
needs a plan, and the plan of an account used to be read only while the engine
was logged in as it. A login copied from another speaker that never played here
stayed `plan-unknown` and was never picked (field case 2026-12-26: the key took
the session from another room although a second Premium login was stored). The
plan is now learned without switching to the account and kept in `plans.json`.
Three sources, in this order, the first answer counts:

| Source | Why there | What can go wrong |
|---|---|---|
| the other STR speakers (`householdspeakers.go`, `webui/spotifyspeakers.go`): `/spotify/info` (`account`, `product`) and `/spotify/credential?accounts=1` (`plan` per stored account, never a login) | no Spotify call; the speaker the account usually plays on knows it | none of them ever played it, or its agent is older |
| `GET https://spclient.wg.spotify.com/melody/v1/product_state` with a minted token, JSON with `product` | not the Web API and its shared client id | undocumented, see below |
| `GET /v1/me` with the same token | documented | 429 most of the time (field 2026-12-26: every try, on two speakers) |

What is known about `product_state`: Spotify documents it nowhere. Several
public clients use it with nothing but `Authorization: Bearer` and read
`product` (`free`, `premium`) from it, one of them noting that no client token
is needed. They use tokens of the web player or of an app login. Whether it
takes the Login5 token this engine mints, and whether it has a rate limit of its
own, is not confirmed; the log says how it answered.

It is asked 5 s after a login was copied, a minute after the engine logged in,
and once on the key press itself when it is still missing. A background round is
four tries (then 2 min, 10 min, 1 h apart). A try that ended in the Web API's
429 or its quiet window is not one of them: it is repeated after the window, at
most six times with growing waits (1 min to 1 h). An account that gave no plan
four times is left alone until the agent restarts or its login is copied again;
a 429 and an engine without `token_for_account` do not count there. Every new
engine process starts a fresh round, so a swapped engine is asked a minute after
its login. The log names the source that answered ("learned a stored account's
plan", `source`) or what each one said (`product-state-403, web-api-429`), and
the debug section has the newest outcome (`accountPlanLearnResult`). "Copy the
Spotify login" also carries the plan along (`plan` beside `name` in
`/spotify/credential` `?all=1` and `?store=1`; an older agent or app leaves it
out or ignores it); a plan the receiving speaker already knows is kept. Of two
speakers that disagree, the one logged in as the account is believed, and
otherwise the free plan.

**An account another speaker plays.** `/spotify/info` says `playing` while the
speaker is being fed the engine's audio. The Web API being throttled so often,
a key press asks the other speakers too, all at once and for at most 1 s: when
an account that could stand in is looked at, and when the key's own account is
not the one logged in and Spotify gave no answer about it. An account one of
them plays is busy (`source` `str-speaker`). A press under the logged-in account
that is not busy asks nobody. An older agent does not say `playing`, which
reads as not known.

**Reverse (the session moves away).** The engine logs `playback was
transferred to <device>` when another device of the same account takes the
session. When the speaker was playing a key STR started (not a context picked
in the Spotify app), the device that took it is a person's device
(smartphone, computer, tablet, car, watch) and plays now, the speaker switches
to another free household account and starts the same list on the same song at
about the place the room had reached (`/player/play` with `skip_to_uri` and
`position`). A move to another speaker or a TV is somebody moving the music
and is left alone; so is a context only the account can play, and a second
hop (the account it went on with being taken too). It never touches the busy
account's session. The box, which STR stopped on the transfer's stop event, is
pointed back at the stream. Here only an account confirmed free is taken: the
alternative is a silent speaker, which disturbs nobody.

Around a transfer the engine often renews its login and for about 2 s has
neither a cluster nor a token. It is then asked again once a second for up to
10 s (`whoTookTheSession`); the Web API is asked once, and its "nothing plays"
only counts when the cluster stays away for three more questions. A stop, another
key or source (also AUX or Bluetooth), or a newer transfer ends it
(`takeover-superseded`). When nobody could say, the decision is
`takeover-state-unknown`, not `takeover-nothing-plays-elsewhere`.

**`recallReclaim` no longer steals.** A recall that loses its session while it
is still starting used to be repeated once, unconditionally. It now asks first:
a device that PLAYS the account is its owner listening, and the recall leaves
it alone (and goes on with another account as above, or stays stopped). Only a
session that went astray (nothing plays, the 2026-10-16 case of another
speaker letting go) is taken back. When nobody can be asked, a device the
engine named is taken to be a person's; `<unknown>` is reclaimed as before.

A transfer that came while the recall was still loading, and that the
recall's own load outlasted (a track load committed after the transfer, so
the session is back with this recall's playlist), is not taken back at all
(`loadedAfterTransfer`). Discussion #2534 (ST10, v1.20.0): the session went
to `<unknown>` one second into a key press, the engine signed in again, the
recall's load landed and "Chicago - demo" played; the take-back then re-ran
the recall over the playlist that was playing, the warm fast path read it as
the key pressed again and moved on to the next song six seconds in. A real
take-back now also starts on the song the recall was on, with a full load
that claims the session (`startTrack`, plus `recallintent.WithKeepTrack` for
the case the song is not known), never with the re-press skip. And a resume
point whose load only came to nothing because of the transfer is kept
instead of being forgotten as stale.

**When the take-back happens** (`reclaimLostLoad`, `waitSessionBack`). On a
transfer the engine drops the running load with the session (`stopPlayback`),
signs in again and holds nothing. Until 2026-12-31 the recall did not know that:
it waited 5 s and then 8 s for the load, and only the check after its resume saw
the transfer and waited 3 s more. A key press on a Portable took 21 s to its
first audio, twice, when the account was last used on another STR speaker that
had been switched off; the transfer was in the log one second after the press.
A recall with a resume point even played again from the top after those waits,
without asking who plays the account. Now the wait for the load ends as soon as
the engine, after a transfer, reports no track and no load running. The decision
is asked as soon as the engine has its new session (`playback_ready`), at the
latest 3 s after the transfer, or up to 12 s while the engine is still signing
in (an engine that never sent `playback_ready` has to show its cluster, the user
name in `/status` comes too early). A device the engine named always gets the
full 3 s to show up as playing. A listed device that holds the session without
playing may be another STR speaker that is still loading, whose key press is the
newer one: it is asked about again until 10 s after the transfer. Who may be
taken back from is otherwise unchanged (`reclaimIsSafe`). A key, a stop, another
source or an input chosen since the transfer ends the take-back, and also going
on with another account. The last repeat of a start the speaker did not play
(`recallintent.WithLastResort`) asks once more who plays when the start left its
session to another device, and stands down unless nothing plays there any more. A
device that holds the session without playing gets up to 10 s to start, as above.
It keeps its caller's deadline: the app path holds the lock of every other
command to the speaker meanwhile.

Measured on the Portable, the account last used on an ST10 that its power key had
switched off, key press to first audio: 21 s twice before; 8.6 s with the first
version; 17.0 s and 8.0 s with the final one. The 17.0 s run was the first start
after an agent update. The take-back itself took 4 s there as well, but the
speaker had left the stream before the first audio:

| After the attach | What happened |
|---|---|
| 0 s | stream open, no byte sent (`headerBytes` in the attach line is the set on record, not what was sent) |
| 7.3 s | the song's first page (BOS), kept in the batch; `headerFallback` stands down for it |
| 8 s | the fallback would have sent the headers on record |
| 9.8 s | the speaker leaves (`forwardedKB=0 pages=0`) |
| 14.8 s | the speaker attaches again, audio about 2 s later |

Now a song's header pages go out as they come to a connection that has no audio
yet (`noAudioYet`). The first audio goes out with 2 s of music in the batch
(`openingLead`), or `maxFlushAge` (2 s) after the song's first page, whichever is
sooner. The clock has to start with the first page: the first version started it
with the first audio page, which the Portable's engine brings 1.5 to 2.1 s later,
and its audio came 3.5 and 4.1 s after the first page instead of 2.0 s (ST10:
1.5 and 1.0 s). The speaker stayed on the stream in that version, with the first
audio 10 s after the attach. Its log names a decoded buffer of 352800 bytes (2 s
of 16 bit stereo at 44.1 kHz) and `minBufferDepth` 1.5, taken to be seconds (`capSize`
is 384000 on another speaker, 2 s at 48 kHz). Until
the speaker has its whole lead (`oggLeadCapSec`), batches are 0.5 s old at most
(`fillFlushAge`), so a small first batch is not followed by a 2 s gap; after that,
or after 30 s with an engine that never gets ahead, they are as before.

The other speaker's side: its power key pauses the engine there, and a paused
engine stays the account's active device until another one takes over. The
engine could let go (`POST /player/stop`), but it would then hold nothing, and
the resume at the next power-on only points the speaker at the stream and
counts on the engine still holding the song. So the agent does not do that.

**How "playing elsewhere" is found out, and what it costs.**

| Account | Source | Cost |
|---|---|---|
| the one the engine is logged in as | the engine's Connect cluster, `GET /connect/devices` (fork since 2026-10-24) | a local call, no Web API, no rate limit |
| another stored account | `GET /v1/me/player` with a token the engine mints from that account's stored login, `POST /token/account` (fork, feature `token_for_account`) | one Login5 + one Web API call (a TLS handshake on the speaker), only when the key's account is busy or a stored account is a candidate |

The minted token comes from a Login5 of its own (`login5.Login5.Fork`) with
the engine's device id and client token: no access point connection for that
account, no Connect device registered under it, nothing persisted, so that
person's phone sees nothing. Option (b), switching the engine to the key's
account and reading the cluster before the transfer, was not taken: it costs
an engine restart (3 s or more) on every cross-account press and a second one
when the account turns out busy, and a restart into the busy account already
registers a device under it.

A key press reads the cluster only (no Web API fallback for the logged-in
account): the usual press must not wait for a TLS handshake that changes
nothing. Every candidate check is bounded (`busyCheckBudget`, 8 s for the
whole decision); the reverse path may use the Web API with the engine's own
token when the cluster is missing. A 429 starts the same quiet window the plan
read honours.

**What a key's list allows.** Albums, artists, tracks, shows and episodes play
for anyone. A playlist only when Spotify's public oEmbed knows it (a private
playlist of A may not play under B; positive answers are remembered for the
agent's run). Liked Songs and any collection URI never.

**Degrades to today's behaviour** whenever something cannot be confirmed: an
engine without `token_for_account` (it cannot clear a stored account, so the
key switches to its own account as before), an engine without a cluster yet
for the key's account, no household account that qualifies.

**Switch.** On by default. `POST /api/debug/spotify-busy-check
{"enabled": false}` (LAN only) writes `sp-accounts/busy-account-check-off` and
turns both directions off on that speaker; `GET` reads it. The `spotify_auth`
debug section carries `busyCheckEnabled`, the last decision and its reason,
and the last forward and reverse choices (masked).

**Notice.** The apps show the key note `account-busy-played-other` ("Played
with Sam because Alex is listening elsewhere.") or
`account-busy-continued-other` ("Alex started listening elsewhere, so this
speaker went on with Sam."), with display names from the names store, never
ids; the unnamed wording when either name is unknown.

**Field test still open**: two Premium accounts on the speaker (one of them only
copied there, its plan listed under `accountPlans` in the debug section); (1) A plays on a phone, press a key of A with a public
playlist: the phone keeps playing, the speaker plays with B, the note names
both; (2) the speaker plays A's key, A starts something on the phone: the
speaker goes on with B on the same song; (3) as (1) with A paused on the phone:
the key plays with A; (4) as (1) with A playing on another STR speaker: that
speaker keeps playing.

## Before shipping (mandatory gates)

Once the on-box test confirms librespot works, these must be done before
it ships to any user:

1. **Security audit of the librespot source at the pinned tag.** STR
   bundles a binary that runs on users' speakers, so review for
   backdoors, malware, data exfiltration, and unexpected outbound
   endpoints; sanity-check the dependency tree (the Cargo.lock) and
   diff the pinned tag against upstream. Pin to an audited tag and only
   bump after re-auditing. Users must not be surprised one day.
2. **Credits / thanks.** Add librespot (librespot-org, MIT) to the
   project's credits, alongside the existing community acknowledgements.
3. **Website.** Add librespot to the credits/acknowledgements on
   st-reborn.de and describe the Spotify feature on the relevant page.
4. **Architecture.** Add the librespot sidecar + the Ogg-passthrough ->
   UPnP-loopback path to docs/ARCHITECTURE.md (component map + the
   external-dependency / data-flow tables) and the CLAUDE.md diagram.

## Acceptance for closing #78

This doc plus a working (even hacky) PoC of the chosen path on at least
one model, and the remaining blockers before it can ship to all users
(licensing posture for the bundled sidecar, NAND footprint for A, the
PC-on caveat for B).

## Falsified / non-options

- Reviving the account-linked login of the native Spotify source (a stored
  account and presets on it): impossible without Bose's cloud broker. The
  native Connect entry works without it.
- 30-second Web API previews: useless for real playback.
- Importing go-librespot into STR's Go modules: license-incompatible
  (GPL-3.0 vs Apache-2.0). Sidecar only.
