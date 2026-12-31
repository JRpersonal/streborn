#!/bin/sh
# Functional test for how run.sh treats an EMPTY str-shim.so. The repository
# tracks only an empty stub (the release build and `make shim-embed` fill it),
# so an empty file must count as "not there": it never replaces a good shim on
# the speaker, and a shim path never starts Bose's SoftwareUpdate with it.
#
# The functions are cut out of the shipped run.sh and run in a sandbox.
#
# Runs under dash, busybox ash and bash. No arrays, no [[ ]], no local.

set -u

HERE=$(dirname "$0")
RUN="$HERE/../run.sh"
[ -r "$RUN" ] || { echo "cannot read $RUN"; exit 1; }

FAILED=0
CASES=0
ok() { CASES=$((CASES + 1)); }
fail() {
    CASES=$((CASES + 1))
    FAILED=$((FAILED + 1))
    echo "FAIL: $1"
}
check() { if [ "$2" = "$3" ]; then ok; else fail "$1 (want '$2', got '$3')"; fi; }
logged() { if grep -q "$2" "$WORK/setup.log"; then ok; else fail "$1: no log line with '$2': $(cat "$WORK/setup.log")"; fi; }

extract() {
    awk -v fn="$2" '
        $0 == fn "() {"     { inside = 1 }
        inside              { print }
        inside && $0 == "}" { exit }
    ' "$1"
}

WORK=$(mktemp -d 2>/dev/null || echo "/tmp/shim_sync_test.$$")
mkdir -p "$WORK"
trap 'rm -rf "$WORK"' EXIT INT TERM

for fn in sync_shim_to_nand shim_stage_wrapper shim_late_swap hijack_softwareupdate; do
    extract "$RUN" "$fn" | sed -e "s#/opt/Bose/#$WORK/bose/#g" > "$WORK/$fn.sh"
    if [ -s "$WORK/$fn.sh" ]; then ok; else fail "$fn not found in run.sh"; fi
done

setup_log() { echo "$*" >> "$WORK/setup.log"; }
shim_wanted_here() { return 0; }
wget() { echo "health wait" >> "$WORK/killed"; echo "<info "; }
sleep() { :; }
mount() { echo "mount $*" >> "$WORK/killed"; return 1; }
killall() { echo "killall $*" >> "$WORK/killed"; }
STICK_SHIM="$WORK/stick/str-shim.so"
NAND_SHIM="$WORK/nv/str-shim.so"
SHIM_DISABLE="$WORK/nv/shim-disable"
SHIM_BACKUP="$WORK/nv/SoftwareUpdate-real"
SHIM_WRAPPER="$WORK/nv/SU-wrapper.sh"
. "$WORK/sync_shim_to_nand.sh"
. "$WORK/shim_stage_wrapper.sh"
. "$WORK/shim_late_swap.sh"
. "$WORK/hijack_softwareupdate.sh"

# reset STICK NAND: "-" means no such file, "" an empty one.
reset() {
    rm -rf "$WORK/stick" "$WORK/nv" "$WORK/bose" "$WORK/killed"
    mkdir -p "$WORK/stick" "$WORK/nv" "$WORK/bose"
    printf '#!/bin/sh\n' > "$WORK/bose/SoftwareUpdate"
    chmod +x "$WORK/bose/SoftwareUpdate"
    [ "$1" = "-" ] || printf '%s' "$1" > "$STICK_SHIM"
    [ "$2" = "-" ] || printf '%s' "$2" > "$NAND_SHIM"
    : > "$WORK/setup.log"
}
nand() { if [ -e "$NAND_SHIM" ]; then cat "$NAND_SHIM"; else echo "<none>"; fi; }

reset "new" "old"; sync_shim_to_nand
check "a filled shim on the stick is taken" "new" "$(nand)"
logged "a filled shim on the stick" "synced stick -> NAND"

reset "" "old"; sync_shim_to_nand
check "an empty shim on the stick leaves the speaker's alone" "old" "$(nand)"
logged "empty on the stick" "is empty, treating it as missing"
logged "empty on the stick" "reusing NAND copy"

reset "" "-"; sync_shim_to_nand
check "an empty shim on the stick is not copied to a speaker without one" "<none>" "$(nand)"
logged "empty on the stick, none on NAND" "hijack permanently disabled"

reset "-" "old"; sync_shim_to_nand
check "no shim on the stick leaves the speaker's alone" "old" "$(nand)"
logged "none on the stick" "reusing NAND copy"

reset "-" ""; sync_shim_to_nand
logged "empty on NAND counts as none" "hijack permanently disabled"

reset "new" ""; sync_shim_to_nand
check "a filled shim replaces an empty one on NAND" "new" "$(nand)"

for state in "" "-"; do
    reset "-" "$state"
    shim_stage_wrapper
    logged "staging with NAND shim '$state'" "BAIL — no shim .so"
    if [ -e "$SHIM_WRAPPER" ] || [ -e "$SHIM_BACKUP" ]; then fail "staged a wrapper without a shim"; else ok; fi
    if hijack_softwareupdate; then fail "hijack went ahead without a shim"; else ok; fi
    if [ -e "$WORK/killed" ]; then fail "hijack killed SoftwareUpdate without a shim"; else ok; fi

    # Backup and wrapper from an earlier boot are not enough for the late swap.
    printf '#!/bin/sh\n' > "$SHIM_BACKUP"; cp "$SHIM_BACKUP" "$SHIM_WRAPPER"
    chmod +x "$SHIM_BACKUP" "$SHIM_WRAPPER"
    shim_late_swap
    logged "late swap with NAND shim '$state'" "shim late-swap: BAIL — no shim .so"
    if [ -e "$WORK/killed" ]; then fail "the late swap went ahead without a shim"; else ok; fi
done

if [ "$FAILED" -eq 0 ]; then
    echo "shim sync: $CASES checks, all passed"
    exit 0
fi
echo "shim sync: $CASES checks, $FAILED FAILED"
exit 1
