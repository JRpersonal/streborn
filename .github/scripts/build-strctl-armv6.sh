#!/usr/bin/env bash
# build-strctl-armv6.sh cross-compiles strctl for 32-bit Raspberry Pis: one
# file for ARMv6 (Pi 1, Zero) and for ARMv7 and newer with a 32-bit OS.
#
#   build-strctl-armv6.sh <version> <build-stamp> <out>
#
# The release and the pull request CI both run this script, so a change that
# breaks the 32-bit build or start shows on the pull request. The finished
# binary runs once under qemu as an ARM1176, the Pi Zero's own core: an ARMv7
# instruction in it would stop it there. GOARM=6 is for this computer-side tool
# only; the speaker agent keeps its own GOARM=5 (issue #302).
set -euo pipefail

VERSION=$1
STAMP=$2
mkdir -p "$(dirname "$3")"
OUT=$(cd "$(dirname "$3")" && pwd)/$(basename "$3")

cd "$(dirname "$0")/../../desktop-app"
GOOS=linux GOARCH=arm GOARM=6 CGO_ENABLED=0 go build -tags strctl -trimpath \
  -ldflags "-s -w -X main.appVersion=${VERSION} -X main.appBuild=${STAMP}" \
  -o "$OUT" .
chmod 755 "$OUT"

go version -m "$OUT" | grep -E 'GOARM=6$'
file "$OUT" | grep -E 'ELF 32-bit LSB executable, ARM, .*statically linked'

if ! command -v qemu-arm >/dev/null 2>&1; then
  sudo apt-get update -qq
  sudo apt-get install -y -qq --no-install-recommends qemu-user
fi
qemu-arm -cpu arm1176 "$OUT" version --json | grep -F "\"${VERSION}\""
ls -l "$OUT"
