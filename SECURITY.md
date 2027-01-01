# Security Policy

## Supported Versions

| Version | Supported |
|---------|-----------|
| latest release | yes |
| prior releases | no |

Use the most recent release. Older builds may contain known vulnerabilities or compatibility issues.

## Reporting a Vulnerability

If you discover a security issue please do **not** open a public GitHub issue. Send an email to:

**str@sichtbar-app.de**

Subject line: `[security] STR (SoundTouch Reborn)`

Include:

- a clear description of the issue
- steps to reproduce
- affected version(s)
- your assessment of impact
- whether you wish to be credited

You can also use GitHub's private form: **Security > Report a vulnerability**
in this repository.

## What happens with a report

1. **Answer.** STR is maintained in spare time, so there is no formal SLA.
   I answer as quickly as I can, typically within a few days.
2. **Check.** I reproduce the issue, on a speaker if it needs one, and tell
   you whether I see it as a vulnerability and how serious it is. If it is
   already listed as a known limitation in
   [`docs/THREAT-MODEL.md`](docs/THREAT-MODEL.md), I say so.
3. **Fix.** The fix comes with a regression test where that is possible and
   ships in a normal release. Only the latest release gets fixes. A critical
   issue goes first.
4. **Publish.** After the release I publish a
   [security advisory](https://github.com/JRpersonal/streborn/security/advisories)
   with the affected versions, the fixed version and any workaround. Please
   keep the details private until then.
5. **Credit.** The advisory names you, unless you prefer to stay anonymous.

## Threat Model

STR (SoundTouch Reborn) installs a small agent onto a Bose SoundTouch speaker, normally over the network from the desktop app; a USB stick serves as the fallback and recovery install path. After the install, the agent runs from the speaker's own persistent storage. It also ships a desktop application and a website.

Critical trust boundaries:

1. **Binary release** users download to their machine
2. **Code that runs on the speaker** with root privileges
3. **TLS certificate authority** that the agent installs in the speaker's trust store
4. **GitHub repository** and its build artifacts
5. **Website** that hosts download links and donation channels

## Build Provenance

All binaries published on GitHub Releases are produced exclusively by the official GitHub Actions workflow in this repository. Manual uploads to releases are not part of the trusted build process.

Each release attaches:

- the binary itself
- a `SHA256SUMS` file
- a build attestation produced by GitHub's OIDC infrastructure (sigstore based)

Users can verify a download with either:

```bash
# Method 1: SHA256 checksum
sha256sum -c SHA256SUMS

# Method 2: GitHub CLI attestation verification
gh attestation verify STR-Windows.exe \
    --owner JRpersonal
```

The attestation proves:

- the binary was built by the official workflow
- in the official repository
- from a specific commit
- by GitHub's runners (not a developer machine)

## Supply Chain Security Practices

### Repository

- Branch protection on `main`: pull request required, status checks must pass, force push forbidden, admin enforcement enabled. Signed commits are not required.
- Two factor authentication required for all maintainers, hardware key preferred.
- Personal access tokens minimized; OIDC used for CI auth where possible.
- Dependabot enabled for Go modules, npm packages, and GitHub Actions.
- All third party GitHub Actions pinned to a full commit SHA (not a tag).
- Secret Scanning with Push Protection enabled: commits containing a leaked credential are blocked before they land.
- CodeQL static analysis runs on every push and pull request, plus weekly.
- OpenSSF Scorecard runs weekly and on push; it scores the repo's security posture, uploads the result to the Security tab, and feeds the Scorecard badge in the README, so the practices on this page are visible and verifiable, not just claimed.

### Build

- Builds run in clean GitHub hosted runners.
- Every push runs `golangci-lint`, `govulncheck` (Go vulnerability scan), and the test suite; a pull request cannot merge if the linter or the tests fail, and `govulncheck` findings are reported without blocking.
- `go mod verify` runs before build, and lockfile consistency (`go mod tidy`) is checked.
- `npm ci` is used (never `npm install`) to ensure the lockfile is honored.
- Build artifacts are attested using `actions/attest-build-provenance`.
- SHA256 sums are generated and uploaded alongside artifacts.
- All shipped binaries are compiled from source by the workflow, including the small speaker shim (built from `usb-stick/shim/shim.c`). The repository tracks only an empty stub, `usb-stick/str-shim.so`; the release workflow fills it.

### Release

- Releases are cut only by running the release workflow by hand; the workflow creates the tag itself from the commit it built.
- Release notes contain the commit hash and link to the workflow run.
- No manual binary uploads to releases.

### Website

- Static site plus one small server-side endpoint (`api/update-check.php`) that serves version metadata for the app update check.
- Download links point exclusively to GitHub Releases, never to the webspace.
- SHA256 hashes are shown on the download page for verification.
- CSP header restricts script sources to self plus GoatCounter analytics.

## What Users Can Do

- Always download from the official sources: `https://github.com/JRpersonal/streborn/releases` or `https://st-reborn.de`.
- Verify the SHA256 checksum before running an installer.
- Inspect the source code on GitHub if you are technical.
- Run the desktop app on a network where the SoundTouch lives only.
- Keep the app updated.

## Privacy and Data Collection

STR has no user accounts, no advertising, and no third-party trackers in the app.

- **The speaker no longer uses the Bose cloud.** STR redirects the hostnames of the Bose cloud it depended on to localhost and answers them itself. Two Bose names are left alone, the old update address and, on older chassis, the statistics server; neither gives the speaker anything ([details](docs/ARCHITECTURE.md#telemetry-analytics-and-privacy)). When the clock is wrong after a power cut, the speaker asks a few well-known web servers for the time, `www.bose.com` among them. The text of a spoken announcement goes to Google's speech service, a sound file of your own does not. Webhooks go to the addresses you enter. Otherwise the speaker reaches your LAN, the radio station's own stream, station logos through its `/art` proxy (for its display and the phone remote's keys: the station's own logo host, the station's homepage for the icon it declares (for stations you play or keep on a key), and `icons.duckduckgo.com`, sending only the station's public domain, never a LAN host), GitHub for STR's own releases (while the phone page is open on that speaker: it looks for a newer version at most once a day per phone by itself, and when you open More or start a check or an update there; plain file requests with no account and no device identifier), and, only if you enable Spotify Connect, Spotify's servers (the bundled go-librespot client). Station search moved to the desktop app; the speaker no longer contacts radio-browser.info.
- **The desktop app talks to:** `st-reborn.de` (optional version check at startup, sending only the app version, build, OS, CPU architecture, and UI language; and once more, with the new version, when it has downloaded an app update; disable both with `STR_NO_UPDATE_CHECK=1`), radio-browser.info (station search), and public favicon endpoints (station logos). No account, no device identifier, no personal data.
- **The website** uses GoatCounter, a privacy-friendly analytics tool: no cookies, no cross-site tracking, the visitor IP is not stored.

The full breakdown is in [docs/ARCHITECTURE.md](./docs/ARCHITECTURE.md#telemetry-analytics-and-privacy).

## Known Limitations

- **SSH is closed by default, but any device in the home network can open it.** The firmware's root account has no password, so an open SSH port means full access to the speaker. STR does not open SSH on a normal start. These ways open it:
  - A USB stick with Bose's `remote_services` marker, such as the STR stick. SSH closes at the next restart without the stick.
  - A request to the agent (`POST /api/agent/enable-ssh`). SSH stays open until the next restart. The desktop app uses this, for example to remove STR.
  - The switch "SSH access to this speaker" in the app's speaker settings (`/api/agent/ssh`). SSH then stays open across restarts until you switch it off.
  - The factory console on port 17000, which belongs to the Bose firmware. The app uses it to install STR without a stick.

  The agent and the console ask for no login, they only need a device in the home network. The app shows when SSH is open. Run the speaker on a network you trust or in its own VLAN. Details are in the [threat model](docs/THREAT-MODEL.md#inherited-speaker-firmware-caveats), and protecting the agent's part is discussed in [#1589](https://github.com/JRpersonal/streborn/discussions/1589).
- Windows releases are **code signed** with a Certum Open Source code signing certificate (since v0.9.20), so SmartScreen shows a verified publisher. SHA256 sums and Sigstore attestations additionally cover every release artifact.
- macOS releases are **signed with a Developer ID certificate and notarized by Apple** (since v0.9.33). The app and the disk image each carry a stapled ticket, so Gatekeeper opens them without a warning, offline included. If Apple's notary service does not return a verdict in time for a given build, that release ships signed but without a ticket, and its release notes say so.
- The desktop app does not implement application sandboxing. Future versions may use OS provided sandboxing.

## Changelog

- 2026 Dec 30: described how a report is handled, added GitHub's private report form, and corrected one statement: signed commits are not required on `main`.
- 2026 May 15: initial security policy.
- 2026 Jun 03: documented the privacy/telemetry posture, added OpenSSF Scorecard, and listed the per-push checks (golangci-lint, govulncheck, CodeQL, Secret Scanning + Push Protection).
- 2026 Jun 12: corrected the privacy section (app-side radio search, Spotify sidecar), documented the pre-1.0 SSH posture, noted the update-check endpoint, fixed the attestation example to the versioned asset name.
- 2026 Aug 11: recorded macOS Developer ID signing and Apple notarization, shipping since v0.9.33. The previous "not notarized yet" line had outlived the fact.
- 2027 Jan 01: corrected how SSH can be opened. Any device in the home network can do it, through the agent or the factory console on port 17000, not only the USB stick.
