#!/bin/sh
# check.sh FILE: succeeds only when FILE is a filled speaker shim, a 32-bit ARM
# shared object, and not the empty stub the repository tracks or a cut-off
# build. Same rule as usbstick.IsShim in ../files.go.
set -eu

f=$1
[ -f "$f" ] || { echo "shim check: $f does not exist" >&2; exit 1; }
size=$(($(wc -c < "$f")))
if [ "$size" -lt 4096 ]; then
    echo "shim check: $f holds $size bytes, that is a stub or a cut-off build" >&2
    exit 1
fi
head=$(od -An -v -tx1 -N20 "$f" | tr -d ' \n')
case "$head" in
    7f454c46010101??????????????????03002800) ;;
    *) echo "shim check: $f is not a 32-bit ARM shared object (header $head)" >&2; exit 1 ;;
esac
echo "shim check: $f ok, $size bytes"
