# STR Roadmap

What comes next is decided by the wish list, not by this file.

- **[Ideas](https://github.com/JRpersonal/streborn/discussions/categories/ideas)**: every wish is one discussion, and the votes set the order. The website shows the same list with its votes and what has shipped (st-reborn.de, section "Planned").
- **[Feature backlog #1591](https://github.com/JRpersonal/streborn/discussions/1591)**: the index of every idea and its vote thread.
- **Larger work I track myself**, each as one discussion: [UI 2.0 #1587](https://github.com/JRpersonal/streborn/discussions/1587), [speaker display #1588](https://github.com/JRpersonal/streborn/discussions/1588), [agent API protection #1589](https://github.com/JRpersonal/streborn/discussions/1589), [Wi-Fi provisioning #1590](https://github.com/JRpersonal/streborn/discussions/1590).
- **The ST Reborn app is in the [App Store](https://apps.apple.com/app/id6851684276) for iPhone and in beta for Android** (the most voted wish, [#1123](https://github.com/JRpersonal/streborn/discussions/1123)). How to get it: [st-reborn.de/app](https://st-reborn.de/app) and [`MOBILE-BETA.md`](MOBILE-BETA.md). The Android app goes into Google Play once Google grants production access and no blocker bug is open.
- **Bugs** are GitHub issues. Since 2026-10-28 Issues hold bug reports only; a wish that arrives as an issue moves to Ideas.

## The next twelve months (2027)

What I intend to work on. It is a direction, not a promise of dates.

- **Keep the speakers working**: fix bugs, follow changes at the radio directory and at Spotify, and keep every speaker model in [`MODELS.md`](MODELS.md) supported.
- **Bring the phone apps from beta into the stores** ([#1123](https://github.com/JRpersonal/streborn/discussions/1123)).
- **Protect the agent's update, engine and SSH endpoints** in the home network, while playback control stays open ([#1589](https://github.com/JRpersonal/streborn/discussions/1589)).
- **Finish the new look** of the app and the phone page ([#1587](https://github.com/JRpersonal/streborn/discussions/1587)) and STR's own speaker display ([#1588](https://github.com/JRpersonal/streborn/discussions/1588)).
- **The most voted ideas** that are technically possible.

What I do not intend to do: a cloud service or an account for STR, support for speakers that are not SoundTouch, changes to the Bose firmware itself, and the wishes listed in [`NOT-POSSIBLE.md`](NOT-POSSIBLE.md).

Per-model support state lives in [`MODELS.md`](MODELS.md).

## The 1.0 bar

The bar I set myself for 1.0 was deliberately low and measurable. All five are met:

1. **Two models verified end to end.** The SoundTouch 10 and the Portable are verified on hardware; the ST20, ST30, ST300, Wave, SA-4, SA-5, the CineMate and Lifestyle systems and the Wireless Link Adapter run it in the field (see [`docs/MODELS.md`](MODELS.md)).
2. **Hardware presets survive a cold boot, a standby cycle and a Wi-Fi outage** without a manual reset. The agent re-registers the keys whenever the speaker reports an empty list, and tests pin the empty-list, standby-exit and reconnect paths (`internal/boxws`).
3. **An honest first install.** Both desktop builds are signed (Windows by Certum, macOS notarized by Apple), so there is no SmartScreen or Gatekeeper workaround to explain. The website names the one prompt that does appear (the Windows firewall asking for home-network access), and its Verify section links the SHA256 sums and the Sigstore attestation.
4. **Threat model published**, including what a Bose factory reset does and does not remove ([`docs/THREAT-MODEL.md`](THREAT-MODEL.md)).
5. **Legal pages complete.** Imprint and privacy policy, in German and English, without placeholder text.
