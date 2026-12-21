#!/bin/sh
# winget-installer.sh writes the winget installer manifest of one release:
# STR-Windows-winget.zip, a zip with two nested portables, so winget installs
# both commands, `streborn` (the app) and `strctl` (the command-line tool).
#
#   winget-installer.sh <version> <zip-url> <sha256> <release-date> <manifest-version>
#
# <version> is bare (1.21.0), <release-date> YYYY-MM-DD, <manifest-version> the
# schema version komac wrote the other two manifests in (1.12.0). komac writes
# the version and locale manifests from the previous release; this file
# replaces its installer manifest, because komac analyses an archive with two
# executables interactively and would not keep both command aliases.
#
# The inner file names equal the command aliases, so winget puts a link to each
# on the PATH and no hard link next to the files (desktop-app/winget.go relies
# on that when the app swaps itself in the package folder).
set -eu

VERSION=$1
URL=$2
SHA=$3
DATE=$4
MV=$(printf '%s' "$5" | tr -d '\r[:space:]')

case "$VERSION" in
  [0-9]*.[0-9]*.[0-9]*) ;;
  *) echo "winget-installer.sh: version '$VERSION' is not X.Y.Z" >&2; exit 1 ;;
esac
if ! printf '%s' "$SHA" | grep -Eq '^[0-9A-Fa-f]{64}$'; then
  echo "winget-installer.sh: '$SHA' is no SHA256" >&2
  exit 1
fi
if ! printf '%s' "$DATE" | grep -Eq '^[0-9]{4}-[0-9]{2}-[0-9]{2}$'; then
  echo "winget-installer.sh: release date '$DATE' is not YYYY-MM-DD" >&2
  exit 1
fi
if ! printf '%s' "$MV" | grep -Eq '^1\.[0-9]+\.[0-9]+$'; then
  echo "winget-installer.sh: manifest version '$MV' is not 1.x.y" >&2
  exit 1
fi
SHA=$(printf '%s' "$SHA" | tr 'a-f' 'A-F')

cat <<YAML
# yaml-language-server: \$schema=https://aka.ms/winget-manifest.installer.${MV}.schema.json

PackageIdentifier: JRpersonal.STReborn
PackageVersion: ${VERSION}
InstallerType: zip
NestedInstallerType: portable
NestedInstallerFiles:
- RelativeFilePath: streborn.exe
  PortableCommandAlias: streborn
- RelativeFilePath: strctl.exe
  PortableCommandAlias: strctl
Commands:
- streborn
- strctl
ReleaseDate: ${DATE}
Installers:
- Architecture: x64
  InstallerUrl: ${URL}
  InstallerSha256: ${SHA}
ManifestType: installer
ManifestVersion: ${MV}
YAML
