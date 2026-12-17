#!/bin/sh
# Functional test for sync_stick_to_nand_always, the boot-time copy of the
# stick's agent and Spotify engine onto the speaker's NAND.
#
# What it fixes (#2538): a SoundTouch 10 on v1.17.3 booted with a v1.16.0
# install stick in it. The agent copy failed for space and the speaker kept
# its v1.17.3 agent, but the engine branch replaced the NAND engine whenever
# the stick's md5 differed, so the speaker ended up with the stick's older
# (and 3 MB larger) engine beside a newer agent. The engine now follows the
# agent: it is taken from the stick only when NAND holds the stick's agent
# after the agent step, or when NAND has no engine at all (recovery).
#
# The function is cut out of the shipped run.sh and run in a sandbox: the
# stick and NAND files live in $WORK, df reports a roomy NAND, and cp can be
# told to fail for one destination.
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

extract() {
    awk -v fn="$2" '
        $0 == fn "() {"     { inside = 1 }
        inside              { print }
        inside && $0 == "}" { exit }
    ' "$1"
}

WORK=$(mktemp -d 2>/dev/null || echo "/tmp/stick_sync_test.$$")
mkdir -p "$WORK"
trap 'rm -rf "$WORK"' EXIT INT TERM

FN=$(extract "$RUN" sync_stick_to_nand_always)
if [ -n "$FN" ]; then ok; else fail "sync_stick_to_nand_always not found in run.sh"; fi
printf '%s\n' "$FN" | sed -e "s#/proc/sys/vm/drop_caches#$WORK/drop_caches#g" > "$WORK/fn.sh"

# The sandboxed environment the function runs in.
cat > "$WORK/env.sh" <<'EOF'
log() { echo "$*" >> "$WORK/setup.log"; }
setup_log() { echo "$*" >> "$WORK/setup.log"; }
df() { echo "Filesystem 1K-blocks Used Available Use% Mounted"; echo "ubi0 31000 0 ${FREE_KB:-30000} 0% /mnt/nv"; }
cp() {
    if [ -n "${CP_FAIL:-}" ]; then
        case "$2" in *"$CP_FAIL"*) return 1 ;; esac
    fi
    command cp "$@"
}
STICK="$WORK/stick"
STICK_BIN="$STICK/streborn-armv7l"
STICK_GLR="$STICK/go-librespot"
STICK_VER_FILE="$STICK/version.txt"
PERSIST="$WORK/nv"
CACHED_BIN="$PERSIST/bin/streborn-armv7l"
CACHED_GLR="$PERSIST/bin/go-librespot"
NAND_VER_FILE="$PERSIST/version.txt"
BIN_CORRUPT_MARK="$PERSIST/agent-bin-unverified"
NAND_BIN_CORRUPT=0
EOF

# reset STICK_AGENT STICK_ENGINE STICK_VERSION NAND_AGENT NAND_ENGINE NAND_VERSION
# An empty value means "no such file".
reset() {
    rm -rf "$WORK/stick" "$WORK/nv" "$WORK/setup.log"
    mkdir -p "$WORK/stick" "$WORK/nv/bin"
    [ -n "$1" ] && printf '%s' "$1" > "$WORK/stick/streborn-armv7l"
    [ -n "$2" ] && printf '%s' "$2" > "$WORK/stick/go-librespot"
    [ -n "$3" ] && printf '%s' "$3" > "$WORK/stick/version.txt"
    [ -n "$4" ] && printf '%s' "$4" > "$WORK/nv/bin/streborn-armv7l" && chmod +x "$WORK/nv/bin/streborn-armv7l"
    [ -n "$5" ] && printf '%s' "$5" > "$WORK/nv/bin/go-librespot"
    [ -n "$6" ] && printf '%s' "$6" > "$WORK/nv/version.txt"
    : > "$WORK/setup.log"
}
run_sync() {
    WORK="$WORK" CP_FAIL="${1:-}" sh -c '. "$WORK/env.sh"; . "$WORK/fn.sh"; sync_stick_to_nand_always' 2>&1
}
# Prints the first 14 bytes of a NAND file: enough to tell the versions apart.
nand() { if [ -r "$WORK/nv/$1" ]; then head -c 14 "$WORK/nv/$1"; else echo "<none>"; fi; }
# Engines are padded past 1 KB: the function treats a sub-KB engine as empty.
PAD=$(awk 'BEGIN { for (i = 0; i < 2048; i++) printf "x" }')
E_OLD="engine-v1.16.0-$PAD"
E_NEW="engine-v1.17.3-$PAD"
OLD=$(printf '%s' "$E_OLD" | head -c 14)
NEW=$(printf '%s' "$E_NEW" | head -c 14)

# 1. The #2538 case: an older stick, the agent copy fails for space. The
#    speaker keeps its agent AND its engine.
reset "agent-v1.16.0" "$E_OLD" "v1.16.0" "agent-v1.17.3" "$E_NEW" "v1.17.3"
run_sync "streborn-armv7l.new" > /dev/null
check "#2538: the newer NAND agent stays when its copy fails" "agent-v1.17.3" "$(nand bin/streborn-armv7l)"
check "#2538: the engine of that agent stays beside it" "$NEW" "$(nand bin/go-librespot)"
check "#2538: the NAND version stays the agent's" "v1.17.3" "$(nand version.txt)"
if grep -q "keeping the NAND engine, the speaker's agent is not the stick's" "$WORK/setup.log"; then ok; else fail "the kept engine is not logged"; fi

# 2. The agent copy goes through: agent and engine both come from the stick,
#    so the two always belong to the same release (a deliberate older stick,
#    or a newer one, alike).
reset "agent-v1.16.0" "$E_OLD" "v1.16.0" "agent-v1.17.3" "$E_NEW" "v1.17.3"
run_sync > /dev/null
check "a copied agent comes from the stick" "agent-v1.16.0" "$(nand bin/streborn-armv7l)"
check "the engine follows a copied agent" "$OLD" "$(nand bin/go-librespot)"
check "the version follows a copied agent" "v1.16.0" "$(nand version.txt)"

# 3. NAND already runs the stick's agent: a different stick engine is taken.
reset "agent-v1.17.3" "$E_NEW" "v1.17.3" "agent-v1.17.3" "$E_OLD" "v1.17.3"
run_sync > /dev/null
check "an identical agent lets the stick's engine in" "$NEW" "$(nand bin/go-librespot)"

# 4. Recovery: NAND lost its engine, the agent copy fails. An engine from the
#    stick is better than none.
reset "agent-v1.16.0" "$E_OLD" "v1.16.0" "agent-v1.17.3" "" "v1.17.3"
run_sync "streborn-armv7l.new" > /dev/null
check "a speaker without an engine still takes the stick's" "$OLD" "$(nand bin/go-librespot)"

# 5. Recovery: an empty NAND takes everything from the stick.
reset "agent-v1.17.3" "$E_NEW" "v1.17.3" "" "" ""
run_sync > /dev/null
check "an empty NAND takes the stick's agent" "agent-v1.17.3" "$(nand bin/streborn-armv7l)"
check "an empty NAND takes the stick's engine" "$NEW" "$(nand bin/go-librespot)"
check "an empty NAND takes the stick's version" "v1.17.3" "$(nand version.txt)"

# 6. A stick that carries an engine but no agent never swaps a NAND engine.
reset "" "$E_OLD" "v1.16.0" "agent-v1.17.3" "$E_NEW" "v1.17.3"
run_sync > /dev/null
check "an engine-only stick keeps the NAND engine" "$NEW" "$(nand bin/go-librespot)"
check "an engine-only stick keeps the NAND agent" "agent-v1.17.3" "$(nand bin/streborn-armv7l)"

# 7. Steady state: identical files, nothing is rewritten or logged as swapped.
reset "agent-v1.17.3" "$E_NEW" "v1.17.3" "agent-v1.17.3" "$E_NEW" "v1.17.3"
run_sync > /dev/null
check "a steady-state boot keeps the engine" "$NEW" "$(nand bin/go-librespot)"
if grep -q "removing the old NAND engine" "$WORK/setup.log"; then fail "a steady-state boot removed the engine"; else ok; fi

if [ "$FAILED" -eq 0 ]; then
    echo "stick sync: $CASES checks, all passed"
    exit 0
fi
echo "stick sync: $CASES checks, $FAILED FAILED"
exit 1
