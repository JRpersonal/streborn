# STR, SoundTouch Reborn

**Brings Bose SoundTouch speakers back without the cloud. STR is an add-on: the Bose firmware stays untouched.**

<p align="center">
  <a href="https://github.com/JRpersonal/streborn/actions/workflows/build.yml"><img src="https://github.com/JRpersonal/streborn/actions/workflows/build.yml/badge.svg" alt="CI"></a>
  <a href="https://github.com/JRpersonal/streborn/releases/latest"><img src="https://img.shields.io/github/v/release/JRpersonal/streborn" alt="Latest release"></a>
  <a href="https://scorecard.dev/viewer/?uri=github.com/JRpersonal/streborn"><img src="https://api.securityscorecards.dev/projects/github.com/JRpersonal/streborn/badge" alt="OpenSSF Scorecard"></a>
  <a href="https://www.bestpractices.dev/projects/15200"><img src="https://www.bestpractices.dev/projects/15200/badge" alt="OpenSSF Best Practices"></a>
  <a href="./LICENSE"><img src="https://img.shields.io/github/license/JRpersonal/streborn?cacheSeconds=3600" alt="License"></a>
  <a href="https://st-reborn.de"><img src="https://img.shields.io/badge/website-st--reborn.de-blue" alt="Website st-reborn.de"></a>
</p>

<p align="center">
  <img src="docs/screenshots/en/app-listen.png" alt="ST Reborn desktop app" width="820">
</p>

Bose switched the SoundTouch cloud off for good on 6 May 2026. STR keeps the speakers usable: a small agent is installed onto the speaker itself, stands in for the cloud locally, and brings back internet radio, Spotify, your own music library, multiroom, and the preset buttons. **The install runs over your home network from the desktop app**, no USB stick needed, and the agent starts with the speaker on every boot.

## What you get

- Internet radio from tens of thousands of stations, searchable, no account.
- The preset keys on the speaker and the remote work again, with a second row of six behind a double press.
- Spotify Connect, including Spotify playlists on the preset keys.
- Your own music from a media server at home (FRITZ!Box, Synology, Plex and others).
- Multiroom groups and stereo pairs.
- A phone remote in the browser of every phone, no app store and no account.
- Alarm clock, sleep timer, backup and restore, and a full "Uninstall STR".

The complete list, what is in the works, and more screenshots: [`docs/FEATURES.md`](./docs/FEATURES.md).

## Supported speakers

SoundTouch 10, 20, 30 and Portable, the SoundTouch 300 and 520, the Wave SoundTouch III and IV, the SA-4 and SA-5 amplifiers, CineMate 520, 220, 130 and 120, Lifestyle 135, 535, 600 and 650, and the Wireless Link Adapter. Details per model in [`docs/MODELS.md`](./docs/MODELS.md). If yours is not listed, I would like to hear from you.

### Raspberry Pi as a speaker (experimental)

A Raspberry Pi can also be a speaker of its own ([discussion #1670](https://github.com/JRpersonal/streborn/discussions/1670)): the ST Reborn app finds it on the network, and it plays internet radio and stream URLs through its own audio output. Spotify and groups do not work on it. Wire the Pi's headphone jack or a USB sound card to the AUX input of a speaker, a soundbar or a home theater, and it feeds them like the Bose Wireless Link Adapter did. Build it with `make build-pi` (64-bit) or `make build-pi-arm` (32-bit), copy it to the Pi, and follow [`docs/PI-SPEAKER.md`](./docs/PI-SPEAKER.md).

## Install

Download the app for Windows, macOS or Linux from **[st-reborn.de](https://st-reborn.de)**, open it on a computer in the same Wi-Fi as your speaker, and follow the setup. On Windows `winget install JRpersonal.STReborn` works too, on macOS `brew install --cask jrpersonal/tap/st-reborn`; more in [`packaging/README.md`](./packaging/README.md).

Speaker firmware too old? [`docs/FIRMWARE-UPDATE.md`](./docs/FIRMWARE-UPDATE.md) shows how to bring it to Bose's last version.

Scripts and AI agents install and update STR without the window through **`strctl`**, the app's command-line twin (also an MCP server): every write shows its plan first, firmware needs an extra confirmation. Start with [`AGENTS.md`](./AGENTS.md), full reference in [`docs/AUTOMATION.md`](./docs/AUTOMATION.md#install-and-update-str-from-a-script-or-an-ai-agent-strctl). Setting up from zero in a terminal: [one block to paste per system](./docs/AUTOMATION.md#from-zero-one-block-per-system) (Windows, macOS, Linux) installs the app, shows the plan, asks for your yes, installs STR and opens the app.

Install stops because the speaker was reset and never set up again, or it still carries a previous owner's setup? [`docs/RESET-AND-SETUP.md`](./docs/RESET-AND-SETUP.md) walks through a factory reset and one setup in the Bose SoundTouch app.

## ST Reborn app for iPhone and Android

STR's own app finds your speakers on its own and opens their remote, with presets, groups and Spotify, like the phone page in your browser, but as a real app. On the iPhone and iPad it is in the **[App Store](https://apps.apple.com/app/id6851684276)**. On Android it is in a public beta; how to join (a tester group, then Google Play) is on **[st-reborn.de/app](https://st-reborn.de/app)**, and the desktop app and the phone page show it too. Requirements, the Android beta and how to report a bug: [`docs/MOBILE-BETA.md`](./docs/MOBILE-BETA.md).

## Community apps

Independent community projects that build on STR:

- [Remote for SoundTouchReborn](https://apps.apple.com/app/id6811924121) for iPhone, free, by Wagges ([discussion #1233](https://github.com/JRpersonal/streborn/discussions/1233)).
- [SoundFork](https://github.com/twitnic/SoundFork) for Android 14 and newer, by twitnic, early version without a download yet ([discussion #456](https://github.com/JRpersonal/streborn/discussions/456)).
- [Ragutis Remote](https://github.com/JRpersonal/streborn/discussions/1738) for Android, by K-Cosmo, in a Google Play closed beta that you join through its tester group ([discussion #1738](https://github.com/JRpersonal/streborn/discussions/1738)).
- [SoundRebornRemote](https://github.com/ben240374/SoundRebornRemote) for Android 7 and newer, by ben240374: both rows of keys with station logos, groups and permanent groups, alarms and start volume, copying keys to another speaker, Spotify like and dislike, and recording internet radio, in five languages. Signed APK and manuals on GitHub.
- [ST-Reborn Controller](https://homey.app/en-nl/app/nl.zlimm.streborn/) for the Homey smart home hub, by martijnhuiskens, in the Homey App Store ([discussion #2650](https://github.com/JRpersonal/streborn/discussions/2650)).

## Help and community

- Questions and ideas: [GitHub Discussions](https://github.com/JRpersonal/streborn/discussions). Vote on what comes next in the [Ideas](https://github.com/JRpersonal/streborn/discussions/categories/ideas) category.
- Bug reports: [Issues](https://github.com/JRpersonal/streborn/issues), with a diagnostic log from the app ("Save diagnostic log" at the very bottom).
- Security reports: [SECURITY.md](./SECURITY.md).

## Further reading

- **Security, privacy and verifying a download:** [`docs/SECURITY-OVERVIEW.md`](./docs/SECURITY-OVERVIEW.md), threat model in [`docs/THREAT-MODEL.md`](./docs/THREAT-MODEL.md), assurance case in [`docs/ASSURANCE-CASE.md`](./docs/ASSURANCE-CASE.md), speakers in a network of their own in [`docs/VLAN-SETUP.md`](./docs/VLAN-SETUP.md).
- **Smart home:** start with [`docs/SMART-HOME.md`](./docs/SMART-HOME.md) (what is possible, with scenarios). Details in [`docs/HOME-ASSISTANT.md`](./docs/HOME-ASSISTANT.md), [`docs/CONTROL-API.md`](./docs/CONTROL-API.md), [`docs/AUTOMATION.md`](./docs/AUTOMATION.md).
- **Developers:** [`CONTRIBUTING.md`](./CONTRIBUTING.md) (build, tests, repository layout), [`docs/ARCHITECTURE.md`](./docs/ARCHITECTURE.md) and [`GOVERNANCE.md`](./GOVERNANCE.md) (who decides).
- **What comes next:** the [Ideas](https://github.com/JRpersonal/streborn/discussions/categories/ideas) wish list, ordered by votes. What 1.0 meant: [`docs/ROADMAP.md`](./docs/ROADMAP.md).
- **Credits:** [`docs/ACKNOWLEDGEMENTS.md`](./docs/ACKNOWLEDGEMENTS.md) and [THIRD-PARTY-NOTICES.md](./THIRD-PARTY-NOTICES.md).

## Support the project

STR is free and funded by voluntary support.

[![GitHub Sponsors](https://img.shields.io/github/sponsors/JRpersonal?label=Sponsor%20on%20GitHub&logo=GitHub&color=ea4aaa)](https://github.com/sponsors/JRpersonal)

More payment options on [st-reborn.de](https://st-reborn.de/#donate).

## Disclaimer

STR is an independent open source project. The abbreviation **ST** references compatibility with Bose SoundTouch family speakers. STR is **not affiliated with, endorsed by, sponsored by, or otherwise connected to** Bose Corporation. **Bose** and **SoundTouch** are registered trademarks of Bose Corporation in the United States and other countries.

STR exists solely to restore functionality of these speakers after the official Bose cloud service shutdown on 6 May 2026. Reverse engineering for interoperability is permitted under EU Directive 2009/24/EC, Article 6, and comparable provisions in other jurisdictions.

The software is provided AS IS, without warranty. Use at your own risk. The full disclaimer is in [DISCLAIMER.md](./DISCLAIMER.md).

## License

STR is licensed under the [Apache License 2.0](./LICENSE). Releases up to and including v1.0.12 were published under the MIT License, which still applies to them.

You may use, change and redistribute STR, also commercially. A work based on STR has to keep the [NOTICE](./NOTICE) file and show its attribution wherever it shows its other credits.

**The names "STR", "ST Reborn" and "SoundTouch Reborn" are not part of the license.** A fork or derived work must use a name of its own, so users can tell it apart from this project.

See [DISCLAIMER.md](./DISCLAIMER.md) for the trademark and interoperability notice. The bundled go-librespot binary is GPL-3.0; see [`docs/ACKNOWLEDGEMENTS.md`](./docs/ACKNOWLEDGEMENTS.md).
