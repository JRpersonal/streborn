#!/bin/sh
# winget-manifests.sh writes the three winget manifests (version, default
# locale, installer) of one package for one release, as a portable exe:
#
#   winget-manifests.sh <out-dir> <package-id> <version> <exe-url> <sha256> <release-date> <release-notes-url>
#
# <package-id> is JRpersonal.STReborn (the app, STR-Windows.exe, command
# `streborn`) or JRpersonal.strctl (strctl-windows-amd64.exe, command
# `strctl`). <version> is bare (1.22.0), <release-date> YYYY-MM-DD. The files
# land in <out-dir>/manifests/j/JRpersonal/<name>/<version>/, the layout of
# microsoft/winget-pkgs that `komac submit` takes.
#
# Both packages are a single portable exe each, the shape JRpersonal.STReborn
# had up to v1.20.4: winget copies the exe into its package folder and links
# the command from WinGet\Links. v1.21.0 shipped one zip with both exes; the
# app's self-update still handles a copy installed from that zip
# (desktop-app/winget.go).
#
# Everything is written here rather than by `komac update`, so no manifest
# depends on how the previous version was packaged, and a package that does
# not exist on winget-pkgs yet (strctl's first submission) gets the same
# files. The output was checked with `winget validate` (packaging/README.md).
set -eu

OUT=$1
ID=$2
VERSION=$3
URL=$4
SHA=$5
DATE=$6
NOTES=$7
MV=1.12.0

case "$VERSION" in
  [0-9]*.[0-9]*.[0-9]*) ;;
  *) echo "winget-manifests.sh: version '$VERSION' is not X.Y.Z" >&2; exit 1 ;;
esac
if ! printf '%s' "$SHA" | grep -Eq '^[0-9A-Fa-f]{64}$'; then
  echo "winget-manifests.sh: '$SHA' is no SHA256" >&2
  exit 1
fi
if ! printf '%s' "$DATE" | grep -Eq '^[0-9]{4}-[0-9]{2}-[0-9]{2}$'; then
  echo "winget-manifests.sh: release date '$DATE' is not YYYY-MM-DD" >&2
  exit 1
fi
case "$URL" in
  https://github.com/JRpersonal/streborn/releases/download/*) ;;
  *) echo "winget-manifests.sh: '$URL' is not a release download of JRpersonal/streborn" >&2; exit 1 ;;
esac
SHA=$(printf '%s' "$SHA" | tr 'a-f' 'A-F')

case "$ID" in
  JRpersonal.STReborn)
    NAME=STReborn
    COMMAND=streborn
    PACKAGE_NAME="ST Reborn"
    MONIKER=st-reborn
    SHORT="Cloud-free revival for Bose SoundTouch speakers. Unofficial community project, not affiliated with Bose."
    DESCRIPTION="  ST Reborn (STR) brings internet radio, Spotify Connect, the hardware preset keys and multiroom back to Bose SoundTouch speakers after the Bose cloud shutdown. The desktop app installs a small agent onto the speaker over your home network and then controls every speaker running STR, with no Bose cloud and no account.

  STR is an independent open source project. It is not affiliated with, endorsed by or sponsored by Bose Corporation. Bose and SoundTouch are registered trademarks of Bose Corporation."
    TAGS="- bose
- internet-radio
- multiroom
- right-to-repair
- soundtouch
- speaker
- spotify-connect"
    ;;
  JRpersonal.strctl)
    NAME=strctl
    COMMAND=strctl
    PACKAGE_NAME="strctl (ST Reborn command line)"
    MONIKER=strctl
    SHORT="Command-line tool and MCP server to install and update ST Reborn on SoundTouch speakers"
    DESCRIPTION="  strctl is the command-line companion of ST Reborn (STR). It finds the Bose SoundTouch speakers on your network, installs and updates STR on them, brings their firmware up to date and reports their state, as JSON for scripts. Run as an MCP server it lets AI agents do the same, and every change shows its plan first.

  STR is an independent open source project. It is not affiliated with, endorsed by or sponsored by Bose Corporation. Bose and SoundTouch are registered trademarks of Bose Corporation."
    TAGS="- automation
- bose
- cli
- mcp
- soundtouch
- speaker"
    ;;
  *) echo "winget-manifests.sh: unknown package '$ID'" >&2; exit 1 ;;
esac

DIR="${OUT}/manifests/j/JRpersonal/${NAME}/${VERSION}"
mkdir -p "$DIR"

cat > "${DIR}/${ID}.yaml" <<YAML
# yaml-language-server: \$schema=https://aka.ms/winget-manifest.version.${MV}.schema.json

PackageIdentifier: ${ID}
PackageVersion: ${VERSION}
DefaultLocale: en-US
ManifestType: version
ManifestVersion: ${MV}
YAML

cat > "${DIR}/${ID}.locale.en-US.yaml" <<YAML
# yaml-language-server: \$schema=https://aka.ms/winget-manifest.defaultLocale.${MV}.schema.json

PackageIdentifier: ${ID}
PackageVersion: ${VERSION}
PackageLocale: en-US
Publisher: JRpersonal
PublisherUrl: https://github.com/JRpersonal
PublisherSupportUrl: https://github.com/JRpersonal/streborn/issues
PrivacyUrl: https://st-reborn.de/privacy/
Author: Jens Roggenfelder
PackageName: ${PACKAGE_NAME}
PackageUrl: https://st-reborn.de/
License: Apache-2.0
LicenseUrl: https://github.com/JRpersonal/streborn/blob/HEAD/LICENSE
Copyright: Copyright (c) 2026 Jens Roggenfelder
ShortDescription: ${SHORT}
Description: |-
${DESCRIPTION}
Moniker: ${MONIKER}
Tags:
${TAGS}
ReleaseNotesUrl: ${NOTES}
ManifestType: defaultLocale
ManifestVersion: ${MV}
YAML

cat > "${DIR}/${ID}.installer.yaml" <<YAML
# yaml-language-server: \$schema=https://aka.ms/winget-manifest.installer.${MV}.schema.json

PackageIdentifier: ${ID}
PackageVersion: ${VERSION}
InstallerType: portable
Commands:
- ${COMMAND}
ReleaseDate: ${DATE}
Installers:
- Architecture: x64
  InstallerUrl: ${URL}
  InstallerSha256: ${SHA}
ManifestType: installer
ManifestVersion: ${MV}
YAML

echo "$DIR"
