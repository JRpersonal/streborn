# Package managers: winget, Homebrew, .deb and .rpm

The desktop app is published to these package managers on top of the GitHub
release and st-reborn.de:

| Platform | Package manager | What users type |
|---|---|---|
| Windows | winget (the Windows Package Manager) | `winget install JRpersonal.STReborn` |
| macOS | Homebrew, own tap | `brew install --cask jrpersonal/tap/st-reborn` |
| Debian, Ubuntu, Mint, Raspberry Pi OS | `.deb` on the release | double click, or `sudo apt install ./STR-Linux-x64.deb` |
| Fedora, openSUSE | `.rpm` on the release | `sudo dnf install ./STR-Linux-x64.rpm`, or `sudo zypper install ./STR-Linux-x64.rpm` |

After the one-time setup below, every real release updates both by itself
(job `package-managers` in `.github/workflows/release.yml`). A preview release
never reaches either. Each half skips with a notice while its token is
missing, and a failure there never turns the release red.

## Why an own tap and not homebrew/cask

Homebrew's own cask collection only takes a cask submitted by the project's
owner once the repository has at least 225 stars, 90 forks or 90 watchers
(docs.brew.sh/Package-Acceptance-Policy). STR is below that, so it ships in its
own tap, `JRpersonal/homebrew-tap`. Users add nothing by hand: the
`jrpersonal/tap/` prefix in the install command taps it automatically.

## One-time setup

### 1. Homebrew tap

1. Create a new **public** repository `JRpersonal/homebrew-tap` (the name must
   start with `homebrew-`). No template, no README needed.
2. Copy `packaging/homebrew/Casks/st-reborn.rb` from this repository into it
   as `Casks/st-reborn.rb` and commit it on `main`.
3. Create a fine-grained token at
   https://github.com/settings/personal-access-tokens/new:
   - Name: `STR release -> homebrew-tap`
   - Repository access: only `JRpersonal/homebrew-tap`
   - Repository permissions: **Contents: Read and write** (Metadata read-only
     is added automatically), nothing else
   - Expiration: one year
4. Store it in this repository (`JRpersonal/streborn`) under Settings > Secrets
   and variables > Actions as **`HOMEBREW_TAP_TOKEN`**.

Check on a Mac: `brew install --cask jrpersonal/tap/st-reborn`.

### 2. winget

winget only accepts updates for a package that already exists in
`microsoft/winget-pkgs`, so the first version is submitted by hand.

1. Fork https://github.com/microsoft/winget-pkgs to your account
   (`JRpersonal/winget-pkgs`). The release workflow opens its pull requests
   from this fork.
2. Submit v1.0.2 from the prepared manifests in
   `packaging/winget/manifests/j/JRpersonal/STReborn/1.0.2/`:
   - copy that folder to the same path in your fork, on a new branch,
   - `winget validate --manifest <path to the 1.0.2 folder>` must succeed,
   - optional local test: `winget install --manifest <path>` (needs
     `winget settings --enable LocalManifestFiles` once, as admin),
   - open the pull request against `microsoft/winget-pkgs` and wait until the
     maintainers merge it (usually a few days; their bot runs the checks).
3. Create a **classic** token at https://github.com/settings/tokens/new
   (komac needs `public_repo` to push to your fork and open the PR; the
   fine-grained kind cannot open pull requests on repositories you do not own):
   - Note: `STR release -> winget-pkgs`
   - Scope: **`public_repo`** only
   - Expiration: one year
4. Store it in this repository as **`WINGET_TOKEN`**.

From then on each release opens a pull request in `microsoft/winget-pkgs`
with the new version; the winget maintainers merge it.

## What the release job does

- **winget**: downloads komac 2.16.0 (checked against its recorded SHA256),
  lets `komac update JRpersonal.STReborn --version X.Y.Z --dry-run --output
  ...` write the version and locale manifests from the previous release,
  replaces the installer manifest with the output of
  `.github/scripts/winget-installer.sh` (the zip below, SHA256 from the
  release's `SHA256SUMS`) and opens the pull request with `komac submit`.
  komac would analyse a zip with two executables interactively, so the
  installer manifest is written by the script, not by komac. Check a change to
  the script locally: put its output next to the two manifests of a
  `komac update --dry-run --output` run and run `winget validate --manifest
  <folder>`.
- **Homebrew**: reads the SHA256 of `STR-macOS.dmg` from the release's
  `SHA256SUMS`, sets `version` and `sha256` in `Casks/st-reborn.rb` of the tap
  and pushes the commit.

## Things worth knowing

- **winget installs the app and strctl** (from v1.21.0): the package is
  `STR-Windows-winget.zip` (InstallerType `zip`, two nested portables,
  `streborn.exe` and `strctl.exe`, both signed, the zip built after signing).
  Both land in
  `%LOCALAPPDATA%\Microsoft\WinGet\Packages\JRpersonal.STReborn_<source>\`
  (machine scope: `%ProgramFiles%\WinGet\Packages\...`) and are on the PATH
  as `streborn` and `strctl`. Up to v1.20.x the package was the bare
  `STR-Windows.exe`; the file name `streborn.exe` and its folder stay the
  same across the switch, so the Start menu entry keeps working. winget itself does not create a Start menu entry for
  a portable app, so the app creates `ST Reborn.lnk` in the user's Start menu
  on its first start from that folder, once: an entry the user deletes stays
  deleted (flag `wingetStartMenuShortcut` in `app-state.json`).
- **`winget uninstall` leaves that Start menu entry behind.** winget removes
  only the files it installed; the shortcut then points at a missing exe and
  has to be deleted by hand
  (`%APPDATA%\Microsoft\Windows\Start Menu\Programs\ST Reborn.lnk`).
- **A winget install asks winget first, then updates itself from the
  download.** The app recognises the package folder. When winget already
  offers exactly the new version, the update button runs
  `winget upgrade --id JRpersonal.STReborn --exact --silent
  --accept-source-agreements --accept-package-agreements` in a hidden helper
  after the app quits, then starts the app again. The winget-pkgs pull request
  is usually merged days after a release (and the pipeline has missed
  releases), so when winget does not offer the version, is missing, does not
  answer, or its upgrade failed in the previous run, the app updates from the
  signed release download like any other Windows copy: same SHA256 check, the
  exe swapped in place in the package folder. It then writes the new version
  and the new file's SHA256 into winget's uninstall record
  (`HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\JRpersonal.STReborn_<source>`,
  values `DisplayVersion` and `SHA256`), so `winget list` shows the real
  version, `winget upgrade` never offers an older build over it, and winget
  later replaces or removes the file without calling it modified. For the
  zip package winget keeps the checksums not in that record but in a SQLite
  file list in the package folder
  (`JRpersonal.STReborn_<source>.db`, table `portable`); the app writes the
  new checksum there (through Windows' own `winsqlite3.dll`) and the version
  into the record. The swap replaces only the app: `strctl.exe` in the package
  folder stays at the version winget installed until winget itself upgrades
  the package. An older strctl never pushes an older agent over a newer one
  (`desktop-app/strctl_assets.go`). A copy installed with `--location`
  somewhere else is not recognised and updates itself as before.
- **Switching an existing winget install to the zip.** `winget upgrade`
  moves a v1.20.x install to the zip package by itself (same package, both
  are winget "portable" installs): it checks `streborn.exe` against the
  checksum in the record, removes it and unpacks the zip into the same
  folder. Two cases to know:
  - When the record's checksum does not match `streborn.exe`, winget refuses
    with "modified". The app mends its record at every start from v1.20.5
    on, so this only hits an older copy that swapped itself;
    `winget upgrade --id JRpersonal.STReborn --force` gets past it.
  - A copy that updated itself to v1.21.0 from the download (winget-pkgs
    did not offer it yet) records v1.21.0, so winget sees nothing to
    upgrade and `strctl` arrives through winget only with the next release.
    Until then it is `strctl-windows-amd64.exe` from the release (the
    From zero block in `docs/AUTOMATION.md` does that by itself).
- **The Homebrew app also updates itself.** The cask carries `auto_updates
  true`, so `brew upgrade` leaves an app alone that already updated itself.
- The tokens expire after a year. GitHub mails a reminder; renew them and
  replace the two secrets.

## Linux .deb

Every release carries `STR-Linux-x64.deb` and `STR-Linux-arm64.deb`, built by
`.github/scripts/build-deb.sh` from the same binary as the tar.gz, installed
once on the build runner and checked for missing libraries before it is
published. apt pulls in GTK, WebKitGTK 4.1 and libsoup 3. Nothing needs
setting up.

A copy the .deb installed updates through the next .deb: the app recognises
`/usr/bin/st-reborn` in dpkg's file list (`desktop-app/linuxpkg.go`),
downloads the new .deb from the release manifest (`desktop_linux_deb`,
`desktop_linux_arm64_deb`) and opens it in the system's package installer,
which asks for the password and upgrades the package. It never swaps the
binary behind dpkg's back. There is no apt repository, so `apt upgrade` does
not see new versions; the in-app banner is the update path.

## Linux .rpm

Every release carries `STR-Linux-x64.rpm` and `STR-Linux-arm64.rpm`, built by
`.github/scripts/build-rpm.sh` from the same binary as the tar.gz and the
.deb. Before it is published the package is installed once in a Fedora
container on the build runner and checked: the installed binary has the same
bytes as the release binary, no library is missing, and the package carries
no install script.

The package names no library package, because Fedora and openSUSE call GTK 3,
WebKitGTK 4.1 and libsoup 3 differently. rpmbuild records the shared
libraries the binary links, and dnf or zypper resolve them to the
distribution's own packages. A distribution without WebKitGTK 4.1 (older
enterprise releases) refuses the install with a clear dependency message.

The packages are not GPG-signed. dnf installs a local file without asking;
zypper asks once about the missing signature. The SHA256 sums and the
Sigstore attestation of the release cover both files.

A copy the .rpm installed updates through the next .rpm: the app asks rpm
who owns its binary (`rpm -qf`, `desktop-app/linuxpkg.go`), downloads the new
.rpm from the release manifest (`desktop_linux_rpm`,
`desktop_linux_arm64_rpm`) and opens it in the system's package installer,
which asks for the password and upgrades the package. It never swaps the
binary behind rpm's back. There is no repository, so `dnf upgrade` does not
see new versions; the in-app banner is the update path.

## Flathub, ruled out

Flathub was looked at on 2026-10-13 and dropped: its requirements forbid
AI-generated or AI-assisted content in manifests and AI tools opening or
writing submission pull requests, and require disclosing AI-generated code in
the application itself. Do not resubmit the idea without revisiting that
policy.
