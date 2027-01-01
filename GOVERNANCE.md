# Governance

How decisions are made in STR (SoundTouch Reborn), who does what, and what happens if I stop.

## How decisions are made

STR has one maintainer, [@JRpersonal](https://github.com/JRpersonal). I make the final decision on features, code, releases and moderation. There is no committee and no formal vote.

- **Features.** Every wish is one discussion in [Ideas](https://github.com/JRpersonal/streborn/discussions/categories/ideas). The votes there guide the order, they do not bind me. A wish I turn down gets a reason in its thread, and the ones that come up often are listed in [`docs/NOT-POSSIBLE.md`](docs/NOT-POSSIBLE.md).
- **Code.** Every change, mine included, goes to `main` through a pull request, and the required checks have to pass. Because I am the only maintainer, my own pull requests have no second human reviewer.
- **Disagreement.** Say so in the issue, discussion or pull request, with your reasons. I answer there and then decide. A decision can be reopened when there is new information.

## Roles

| Role | Who | Tasks |
|---|---|---|
| Maintainer | [@JRpersonal](https://github.com/JRpersonal) | Decides on features, reviews and merges pull requests, triages issues, cuts and signs releases, runs the website and the package manager entries |
| Security contact | [@JRpersonal](https://github.com/JRpersonal) | Receives vulnerability reports, fixes them, publishes the advisory ([`SECURITY.md`](SECURITY.md)) |
| Code of conduct contact | [@JRpersonal](https://github.com/JRpersonal) | Handles reports under the [Code of Conduct](CODE_OF_CONDUCT.md) |
| Contributor | Anyone who sends a pull request | Follows [`CONTRIBUTING.md`](CONTRIBUTING.md) and answers review questions on their change |
| Tester | Anyone who reports how STR runs on their speaker | Names the model, the firmware and the STR version, and attaches a diagnostic log when something fails |

[`.github/CODEOWNERS`](.github/CODEOWNERS) lists the owner of each part of the tree. Contributors and testers need no appointment and get no repository access.

There is no fixed path to becoming a maintainer. If you have contributed for a while and want to share the work, write to me in a discussion.

## If I am not available

Today nobody else can merge, release or sign. If I drop out, issues stay unanswered and no new version appears until somebody forks the project.

What keeps working and what is public:

- Speakers and apps that are already installed keep running. Radio, presets and the phone remote do not depend on a server of mine.
- The source, its history, the build and the release workflow are in this repository under the [Apache License 2.0](LICENSE), so a fork can build everything. It needs its own name, its own signing certificates and its own update key (see "License" in the [README](README.md#license)).

What a fork would not have: the signing certificates, the key that signs speaker updates, the domain st-reborn.de, and the store and package manager accounts.
