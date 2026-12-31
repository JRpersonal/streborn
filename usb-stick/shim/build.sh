#!/bin/sh
# build.sh OUT: compiles shim.c for the speaker with zig. The release workflow
# and `make shim-embed` both run this. glibc 2.15 because the Bose firmware
# ships it; a newer target would not load there.
set -eu

out=$1
here=$(dirname "$0")
mkdir -p "$(dirname "$out")"
zig cc -target arm-linux-gnueabihf.2.15 -shared -fPIC -O2 -ldl -lpthread \
    -o "$out" "$here/shim.c"
sh "$here/check.sh" "$out"
