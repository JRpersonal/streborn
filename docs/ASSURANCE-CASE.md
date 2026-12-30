# Assurance case

Why I think STR meets its security requirements, where the evidence is, and where the argument does not hold yet. The details live in [`THREAT-MODEL.md`](THREAT-MODEL.md); this page ties them together.

## What STR promises

| | Requirement | Main evidence |
|---|---|---|
| R1 | What you download was built from this repository | Build attestations and checksums ([how to verify](SECURITY-OVERVIEW.md#verifying-release-artifacts)), Windows and macOS code signing |
| R2 | A self-update installs an official release and nothing else | On the speaker an Ed25519 signature over version and hashes ([`updatesig/`](../updatesig)). In the app the download location is pinned to this repository's releases and each file is checked against its SHA-256. Neither goes back to an older version |
| R3 | A website you open cannot change your speaker | Cross-origin guard in front of every state-changing request ([`crossorigin.go`](../internal/webui/crossorigin.go)) |
| R4 | A malicious station, playlist or webhook cannot reach the speaker's own services | Dial-time address guard ([`ssrfguard.go`](../internal/netutil/ssrfguard.go)), only `http` and `https` |
| R5 | Your music service logins are not published | Logins sit in their own files readable by root only, and are kept out of logs and diagnostic files |

STR does **not** protect a speaker from other devices in the same home network. See [What STR does not do](THREAT-MODEL.md#what-str-does-not-do).

## Threat model and trust boundaries

The attackers I consider are a website open in a browser at home, a hostile radio catalogue entry or stream, a tampered download or update server, and a device in the home network. The last one is only partly countered.

The trust boundaries are listed in the [threat model](THREAT-MODEL.md#trust-boundaries). The home network is the outer one: STR treats what comes from the internet as hostile, and a device inside the network as allowed to control playback.

## Secure design principles

The list follows Saltzer and Schroeder.

| Principle | How STR applies it | Gap |
|---|---|---|
| Economy of mechanism | One small Go agent, few dependencies, the standard library for TLS and cryptography | |
| Fail-safe defaults | SSH is closed in normal operation, developer endpoints answer 404 unless switched on, unknown browser origins are refused, an update without a valid signature is not installed | |
| Complete mediation | The cross-origin guard runs in front of every handler, the home network check in front of the maintenance and diagnostic endpoints | No client authentication, see below |
| Open design | Source, build and threat model are public, nothing relies on a secret design | |
| Separation of privilege | A speaker's self-update needs the signature and the matching hash; the signing key is not on the website that announces versions | One maintainer, so no second person approves a change |
| Least privilege | CI jobs get read access unless they need more; the Raspberry Pi speaker runs as a normal user | The agent runs as root, as everything on this firmware does. The desktop app is not sandboxed |
| Least common mechanism | Each speaker has its own certificate authority, the Spotify engine is a separate process | |
| Psychological acceptability | Updates are offered in the app, and the app says when SSH is open | |

## Common weaknesses

| Weakness | Countered by |
|---|---|
| Memory errors (CWE-787, CWE-125) | Go for the agent and the app. The one C file, [`shim.c`](../usb-stick/shim/shim.c), is off by default |
| Cross-site scripting (CWE-79) | Catalogue text is escaped, and the app's Content Security Policy allows no inline script |
| Cross-site request forgery (CWE-352) | Go's `http.CrossOriginProtection` |
| Server-side request forgery (CWE-918) | Address guard at dial time, so a DNS answer cannot get around it |
| Path traversal (CWE-22) | Music files on a USB stick are opened through `os.Root` |
| Oversized or malformed input (CWE-20, CWE-400) | Size limits on request bodies, typed JSON decoding, fuzz tests for the stream parsers |
| Unsigned code (CWE-494) | R1 and R2 |
| Secrets in logs (CWE-532) | Values are masked on the speaker before a diagnostic file leaves it |
| Known vulnerable components (CWE-1395) | Dependabot, `govulncheck` on every push, a weekly OSV scan, a weekly check of the Spotify engine's upstream |

CodeQL and `golangci-lint` check the Go code on every pull request. Vulnerabilities that were found and fixed are in the [security advisories](https://github.com/JRpersonal/streborn/security/advisories).

## Where the argument does not hold yet

- **Maintenance endpoints are open to the home network.** Any device in it can replace the agent or open SSH on a speaker, without a login. Closing this is [#1589](https://github.com/JRpersonal/streborn/discussions/1589).
- **Two downloads on the speaker accept an unknown certificate issuer**, because some speakers have a thin list of certificate authorities. The self-update is covered by its own signature. The other one, the switch that announces the mobile app, is not signed; each of its links is only accepted for the one host it belongs to.
- **SSH to the speaker does not check the host key** and allows the old algorithms of the firmware's SSH server. STR treats that connection as no safer than the network it runs in.
- **`shim.c` is not tested with a memory checker.**

If you find another hole, please [report it](../SECURITY.md#reporting-a-vulnerability).
