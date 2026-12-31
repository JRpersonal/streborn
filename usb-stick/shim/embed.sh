#!/bin/sh
# embed.sh OUT: fills the embed slot OUT with the speaker shim. Compiled with
# zig when it is installed, otherwise the latest release's str-shim.so, checked
# against that release's SHA256SUMS. OUT changes only once a checked file is
# ready, so a failure leaves the stub (or an earlier good copy) in place.
set -eu

out=$1
here=$(dirname "$0")
url=${SHIM_RELEASE_URL:-https://github.com/JRpersonal/streborn/releases/latest/download}
new="$out.new.tmp"
sums="$out.sums.tmp"
trap 'rm -f "$new" "$sums"' EXIT

if [ "$here/shim.c" -nt "$out" ] || [ "$here/build.sh" -nt "$out" ]; then
    :
elif sh "$here/check.sh" "$out" 2>/dev/null; then
    echo "shim-embed: already filled"
    exit 0
fi

fill() {
    mv -f "$new" "$out"
    echo "shim-embed: $1 -- restore the stub with 'git checkout -- $out' before committing"
}

if command -v zig >/dev/null 2>&1; then
    if sh "$here/build.sh" "$new"; then
        fill "compiled from shim.c"
        exit 0
    fi
    echo "shim-embed: zig could not build the shim, trying the latest release" >&2
fi

command -v curl >/dev/null 2>&1 || { echo "shim-embed: needs zig or curl" >&2; exit 1; }
for pair in "str-shim.so $new" "SHA256SUMS $sums"; do
    if ! curl -fsSL --connect-timeout 15 --max-time 180 -o "${pair#* }" "$url/${pair%% *}"; then
        echo "shim-embed: could not download ${pair%% *} from the latest release" >&2
        exit 1
    fi
done
want=$(awk '$2 == "str-shim.so" || $2 == "*str-shim.so" { print $1; exit }' "$sums")
if command -v sha256sum >/dev/null 2>&1; then
    got=$(sha256sum < "$new")
else
    got=$(shasum -a 256 < "$new")
fi
got=${got%% *}
if [ -z "$want" ] || [ "$want" != "$got" ]; then
    echo "shim-embed: checksum mismatch, download thrown away (want '$want', got '$got')" >&2
    exit 1
fi
sh "$here/check.sh" "$new"
fill "downloaded from the latest release"
