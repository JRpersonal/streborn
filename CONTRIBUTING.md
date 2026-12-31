# Contributing to STR (SoundTouch Reborn)

Thanks for considering a contribution. STR is a small project that
keeps a discontinued piece of consumer audio hardware alive, and
every model we get tested by a real user makes it more useful.

## Ways to help

- **Test on your speaker model.** ST10 is the reference target.
  Reports are a contribution, even just "ST20 works, presets
  survive standby cycle". Open a [Discussion][discussions] under
  Hardware, or attach to an existing thread.
- **File a bug.** Use Issues for things that are reproducibly
  broken. Use [Discussions][discussions] for questions, ideas,
  setup help, or "is this expected?".
- **Improve documentation.** README, `docs/`, FAQ on the website,
  or the German translation of any of those.
- **Send a code change.** See below.

[discussions]: https://github.com/JRpersonal/streborn/discussions

## Before opening a code PR

1. Open a Discussion or Issue first if the change is non-trivial
   (more than a typo, more than a one-file fix). It saves both
   sides time and avoids parallel work.
2. Read [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) for the
   component map, tech stack, port table, and the sequence
   diagrams showing discovery, playback, marge emulation, install,
   and OTA. It is the shortest path to understanding how the
   pieces interact.
3. Read [`docs/THREAT-MODEL.md`](docs/THREAT-MODEL.md) if you are
   touching anything under `internal/autopair/`,
   `internal/tlsgen/`, `usb-stick/setup-tls.sh`, or
   `usb-stick/iptables-setup.sh`.

## Local development

Requirements: Go 1.26+, Node 20+, [Wails CLI v2][wails], `make`.
Linux is the smoothest target; macOS and Windows work but have
extra Wails toolchain dependencies.

[wails]: https://wails.io/docs/gettingstarted/installation

```bash
git clone https://github.com/JRpersonal/streborn.git
cd streborn

# Sanity check. Both modules build natively on Linux, macOS, and Windows
# (Linux-only syscalls sit behind build tags). The speaker binary is still
# a cross-compile: GOOS=linux GOARCH=arm GOARM=5, or just `make build-arm`.
# GOARM=5 (softfloat) is intentional: some early SoundTouch CPUs lack working
# VFP and a hardware-float agent SIGILLs at startup (issue #302).
go build ./...
go test ./...

# Stick agent for the speaker hardware
make build-arm

# Desktop app, dev mode with hot reload AND the embedded helpers built
# (raw `wails dev` runs with empty embed stubs: no stick formatting, no OTA)
make wails-dev
```

The website is a separate repository,
[`JRpersonal/streborn-website`](https://github.com/JRpersonal/streborn-website);
clone and run it there (`npm ci && npm run dev`).

The `desktop-app/agentbin/streborn-armv7l` and
`sticksetup/embedded/winformat.exe` files are empty stubs in the
repo. CI overwrites them with the real binaries during release.
On a developer machine `agentbin.Available()` returns `false`, and
the desktop app falls back to a configured external path.
A third stub, `desktop-app/agentbin/go-librespot-armv7l` (the Spotify
engine), is filled only by CI; `make engine-embed` pulls the latest
release's engine for a dev build. Restore the stub before committing.
The fourth, `usb-stick/str-shim.so`, is filled by `make shim-embed`, which
`make wails-dev`, `make wails-build` and `make strctl` run for you.

## Architecture

If you want to understand how the agent, the desktop app, and the speaker's stock firmware fit together (components, ports, data flows for discovery, playback, marge emulation, install, OTA), read [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md). It is short, has diagrams, and is the right starting point for contributors.

## Repository layout

| Path | Description |
|------|-------------|
| `cmd/` | Stick agent entry point, plus `winformat`, `relnotes`, `mdns-probe` helpers |
| `internal/` | Agent-only packages: marge cloud stub, BMX, UPnP, WebSocket hook, preset store, stream proxy, Spotify manager, zones, webhooks |
| `discovery/` | mDNS discovery (top level so the desktop app can import it) |
| `dlna/` | DLNA MediaServer client for the Library tab (top level) |
| `radiobrowser/` | radio-browser.info client for the app-side radio search (top level) |
| `sticksetup/` / `wifiprofiles/` | Embedded stick provisioning + saved-Wi-Fi reader (top level) |
| `usb-stick/` | Bootstrap and runtime scripts on the speaker |
| `setup/` | Legacy PowerShell wizard (superseded by the in-app stick setup) |
| `desktop-app/` | Cross-platform Wails app (own Go module) |
| `.github/` | CI and release workflows |
| `docs/` | Public documentation (architecture, threat model, models, roadmap) |

For a release-like local build of the desktop app with the embedded helpers and the version stamp, use `make wails-build` (raw `wails build` leaves the embeds empty).

## Code style and conventions

- **Language.** All code, comments, identifiers, commit messages,
  and PR descriptions are in English. User-facing UI strings live
  in i18n bundles. Every new key must be added to **all** bundles in
  `desktop-app/frontend/src/i18n/bundles/` (20 locales today): English and
  German written by hand, the other locales translated with the same care.
  A key that exists only in `en.json` silently falls back to English for
  everyone else, which is the gap #514 had to close repeatedly.
- **Go.** Follow [Effective Go][effective-go] and the
  [Go Code Review Comments][go-review]. `gofmt` clean, `go vet ./...`
  clean, `golangci-lint` clean ([`.golangci.yml`](.golangci.yml)).
  Logging via `log/slog`.
- **JavaScript and CSS.** Plain ES modules, no framework. The standard is
  ESLint's recommended rule set as configured in
  [`eslint.config.js`](desktop-app/frontend/eslint.config.js), and
  [stylelint](desktop-app/frontend/.stylelintrc.json) for CSS. Run
  `npm run lint` in `desktop-app/frontend/`. There is no formatter, so
  match the code around your change.
- **Shell.** Scripts for the speaker are POSIX `sh` and have to run in the
  firmware's busybox `ash`. They have to pass ShellCheck.
- **PowerShell.** No errors from PSScriptAnalyzer.
- **Exceptions.** If a rule has to be broken, switch it off for that one
  line and write the reason next to it (`//nolint:gosec // reason`).
- CI checks these rules on every pull request.
- **Wails bindings.** If you add or change a Wails-bound Go method,
  run `wails generate module` in `desktop-app/` and commit the
  `wailsjs/` changes, otherwise the frontend CI build breaks.
- **Commits.** Conventional Commits, imperative mood, present tense,
  one logical change per commit. Reference the Issue or Discussion if
  there is one: `fix(agent): preset reconcile loop on standby (#42)`.

  Format: `type(scope): summary`. Common types: `feat`, `fix`, `perf`,
  `refactor`, `docs`, `test`, `build`, `ci`, `chore`. Scope is the area
  touched (`agent`, `desktop`, `frontend`, `i18n`, `boxws`, ...). A
  breaking change adds `!` before the colon: `feat(api)!: ...`.

  **Commit subjects become the release notes.** The release pipeline
  (`cmd/relnotes`) turns the `feat` / `fix` / `perf` / breaking commits
  since the last tag into the user-facing "What's changed" list, and the
  summary after the colon is shown to end users almost verbatim. So:

  - Write the summary as a clear, user-facing statement of the change or
    benefit, not internal jargon. Good: `fix(frontend): blank station
    logos now show a generated tile`. Bad: `fix: tweak fallback chain`.
  - Do not put the version in the subject (`v0.6.17 ...`); the tag
    already carries it.
  - Use a non-user-facing type (`chore`, `ci`, `build`, `test`,
    `refactor`, `docs`, `style`) for work that should NOT appear in the
    notes; those are dropped from the changelog automatically.
  - If one squashed commit ships several user-visible changes, name the
    extras as `Release-Note: type(scope): summary` trailers in the
    commit body; each trailer is parsed like a subject and lands in the
    notes.

  See [`docs/RELEASE-NOTES.md`](docs/RELEASE-NOTES.md) for the full
  pipeline.
- **No emoji** in code, commits, or PR descriptions unless the
  change is specifically about UI emoji.

[effective-go]: https://go.dev/doc/effective_go
[go-review]: https://go.dev/wiki/CodeReviewComments

## Tests

- **New functionality needs automated tests.** A pull request that adds a
  major feature must add tests for it to the automated suite, in the same
  pull request.
- **A bug fix needs a regression test** that fails without the fix, unless
  the fault cannot be reproduced in a test (a wording change, a style
  sheet, the behaviour of real hardware). Say so in the pull request then.
- **No tests for the number.** A test has to check behaviour somebody
  relies on.

| Suite | Where | Run it with |
|---|---|---|
| Go, agent and shared packages | `_test.go` next to the code | `go test ./...` |
| Go, desktop app (its own module) | `desktop-app/` | `cd desktop-app && go test ./...` |
| Frontend units | `*.test.js` next to the code | `cd desktop-app/frontend && npm ci && npm test` |
| UI in a browser, app and phone page | [`desktop-app/frontend/e2e/`](desktop-app/frontend/e2e/README.md) | see its README |

CI runs all four on every pull request, and a failing one blocks the merge.

## Adding a streaming service or account integration

Learned from real submissions; read this before writing a Spotify-sized
feature so the work lands rather than stalls.

- **A third-party streaming engine is a sidecar, not embedded code.** STR
  drives Spotify through go-librespot as a separate process over a localhost
  HTTP API and merely aggregates it: the agent stays Apache-2.0, and the engine is
  built, attested, and licensed on its own. A new service that needs a
  reimplemented client (SiriusXM, Amazon, YouTube, ...) belongs in its own
  repository the same way, with STR talking to it over a small local API, not
  as thousands of lines of networking and crypto pasted into this tree. That
  keeps the upkeep of a moving third-party API, and its legal exposure, where
  the code lives. Propose the API shape in a Discussion first.
- **Terms of service.** If a service's terms forbid non-official clients, say
  so in the proposal and explain how comparable open-source projects handle
  it. The maintainer has to weigh that before anything ships, so surface it
  early rather than burying it in a finished PR.
- **Credentials never touch disk in plaintext.** A saved password or token
  goes into the OS credential store (DPAPI on Windows, Keychain on macOS,
  libsecret / Secret Service on Linux), not a JSON file, not even at `0600`.
- **LAN-facing listeners bind an address, not `0.0.0.0`.** Anything a speaker
  pulls from binds the machine's own LAN IP with a guard so only the speaker
  reaches it. An open `0.0.0.0` audio or control endpoint is an
  unauthenticated hole in the user's network.

## PR checklist

Tick these in your PR description:

- [ ] `go vet ./...` and `go test ./...` pass locally, and
      `make build-arm` cross-compiles cleanly.
- [ ] New functionality comes with automated tests, a bug fix with a
      regression test (or I say why that is not possible).
- [ ] If the change touches the stick agent, I have either tested
      on real hardware or noted in the PR that I have not.
- [ ] No personal data, real LAN IPs, MAC addresses, or device
      serial numbers were added.
- [ ] If a new dependency was added, it is on a current, supported
      version.
- [ ] New UI strings are in **all** `i18n/bundles/` locales (English
      and German by hand), not only `en.json`.
- [ ] Any saved credential goes to the OS credential store, not a
      plaintext file, and no new listener binds `0.0.0.0`.

## Licensing

STR is licensed under the Apache License 2.0 (releases up to v1.0.12
were MIT). By submitting a contribution, you agree to license it under
the same terms. The full text is in [`LICENSE`](LICENSE); the
attribution every derived work must keep is in [`NOTICE`](NOTICE).

## Conduct

This project follows the [Contributor Covenant](CODE_OF_CONDUCT.md).
Be civil, disagree on the technical merits, assume good intent.
Report incidents to the address listed in
[`CODE_OF_CONDUCT.md`](CODE_OF_CONDUCT.md).

## Maintainers

[`GOVERNANCE.md`](GOVERNANCE.md) says who decides and how. See [`.github/CODEOWNERS`](.github/CODEOWNERS) for the current
owners of each part of the tree.

## Support the project

If you cannot contribute code but want to help anyway, financial support
keeps the lights on.

[![GitHub Sponsors](https://img.shields.io/github/sponsors/JRpersonal?label=Sponsor%20on%20GitHub&logo=GitHub&color=ea4aaa)](https://github.com/sponsors/JRpersonal)

More payment options are listed on [st-reborn.de](https://st-reborn.de/#donate).
