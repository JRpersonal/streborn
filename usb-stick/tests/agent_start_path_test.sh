#!/bin/sh
# Behaviour test for what stands between run.sh reaching the agent start and
# the agent actually running (#2212).
#
# Two pieces of slow, network- or NAND-bound work used to sit in front of the
# launch on every cold boot: the one-shot HTTP Date clock sync (up to 24 s when
# the internet drops packets instead of refusing them) and the md5sum of the
# ~16 MB agent binary (about 10 s on a booting ST10). Both still run, but next
# to the launch. These cases pin that: start_agent returns while the
# fingerprint is still being computed, the fingerprint still lands in
# setup.log, and the main flow puts the clock sync in the background.
#
# Runs under dash, busybox ash and bash. No arrays, no [[ ]], no local.
#
# Deliberately NOT in usb-stick/ itself: files.go embeds *.sh from that
# directory onto every stick, and a test script has no business shipping to a
# speaker.

set -u

HERE=$(dirname "$0")
RUNSH="$HERE/../run.sh"
[ -r "$RUNSH" ] || { echo "cannot read $RUNSH"; exit 1; }

FAILED=0
CASES=0

ok() {
    CASES=$((CASES + 1))
}
fail() {
    CASES=$((CASES + 1))
    FAILED=$((FAILED + 1))
    echo "FAIL: $1"
}

extract() {
    awk -v fn="$1" '
        $0 == fn "() {" { inside = 1 }
        inside          { print }
        inside && $0 == "}" { exit }
    ' "$RUNSH"
}

WORK=$(mktemp -d 2>/dev/null || echo "/tmp/agent_start_path_test.$$")
mkdir -p "$WORK/bin"
trap 'rm -rf "$WORK"' EXIT

EXTRACTED="$WORK/extracted.sh"
: > "$EXTRACTED"
for fn in agent_fingerprint start_agent; do
    extract "$fn" >> "$EXTRACTED"
    if ! grep -q "^$fn() {" "$EXTRACTED"; then
        echo "FAIL: could not extract $fn from run.sh"
        exit 1
    fi
done

# Stubs. md5sum is slow on purpose (the NAND read on a booting speaker); the
# "agent" is a script that stays up until killed, like the real daemon.
cat > "$WORK/bin/md5sum" <<'EOF'
#!/bin/sh
sleep 6
echo "0123456789abcdef0123456789abcdef  $1"
EOF
chmod +x "$WORK/bin/md5sum"
# nice records that it was asked for and runs the command at the test host's
# normal priority: a real nice 19 can starve on a busy CI or desktop host.
cat > "$WORK/bin/nice" <<EOF
#!/bin/sh
echo "\$*" >> "$WORK/nice.calls"
shift 2
exec "\$@"
EOF
chmod +x "$WORK/bin/nice"
cat > "$WORK/agent" <<'EOF'
#!/bin/sh
sleep 30
EOF
chmod +x "$WORK/agent"
PATH="$WORK/bin:$PATH"
export PATH

SETUP_LOG_NAND="$WORK/setup.log"
setup_log() { echo "$*" >> "$SETUP_LOG_NAND"; }
agent_resource_line() { echo "memAvail=1kB nandFree=1kB"; }
BIN="$WORK/agent"
PIDFILE="$WORK/agent.pid"
LOG="$WORK/agent.log"
AGENT_CRASH_LOG="$WORK/agent-crash.log"
PRESETS_NAND="$WORK/presets.json"
PERSIST="$WORK"

# shellcheck source=/dev/null
. "$EXTRACTED"

# --- start_agent does not wait for the fingerprint ---------------------------
T0=$(date +%s)
start_agent
T1=$(date +%s)
if [ $((T1 - T0)) -le 3 ]; then ok; else fail "start_agent took $((T1 - T0)) s, it waited for md5sum"; fi

if grep -q "^start_agent #1: bin=$BIN memAvail=" "$SETUP_LOG_NAND"; then ok; else
    fail "the start_agent line is missing or changed: $(cat "$SETUP_LOG_NAND")"
fi

# The agent is launched before the fingerprint is done.
_w=0
while [ ! -s "$PIDFILE" ] && [ $_w -lt 20 ]; do sleep 0.1 2>/dev/null || sleep 1; _w=$((_w + 1)); done
if [ -s "$PIDFILE" ] && kill -0 "$(cat "$PIDFILE")" 2>/dev/null; then ok; else fail "the agent was not launched"; fi
if grep -q "binary: bytes=" "$SETUP_LOG_NAND"; then
    fail "the fingerprint was already logged, so it ran in front of the launch"
else
    ok
fi

# --- the fingerprint still arrives ------------------------------------------
_w=0
while ! grep -q "binary: bytes=" "$SETUP_LOG_NAND" && [ $_w -lt 20 ]; do sleep 1; _w=$((_w + 1)); done
_sz=$(wc -c < "$BIN" | tr -d ' \t')
if grep -q "^start_agent #1 binary: bytes=$_sz md5=0123456789abcdef0123456789abcdef$" "$SETUP_LOG_NAND"; then ok; else
    fail "fingerprint line missing or wrong: $(cat "$SETUP_LOG_NAND")"
fi

if grep -q "^-n 19 md5sum " "$WORK/nice.calls" 2>/dev/null; then ok; else
    fail "md5sum did not run at the lowest priority: $(cat "$WORK/nice.calls" 2>/dev/null)"
fi

kill "$(cat "$PIDFILE")" 2>/dev/null
sleep 1

# --- the main flow backgrounds the clock sync -------------------------------
# The top-level call (column 0, not the definition) must end in '&' and come
# before the top-level start_agent call.
_sync_line=$(grep -n '^try_http_date_sync' "$RUNSH" | grep -v '() {' | head -1)
_start_line=$(grep -n '^start_agent$' "$RUNSH" | head -1 | cut -d: -f1)
case "$_sync_line" in
    *"try_http_date_sync &") ok ;;
    *) fail "the top-level try_http_date_sync call is not in the background: '$_sync_line'" ;;
esac
if [ -n "$_start_line" ] && [ "${_sync_line%%:*}" -lt "$_start_line" ] 2>/dev/null; then ok; else
    fail "the clock sync no longer starts before the agent (sync at ${_sync_line%%:*}, start at $_start_line)"
fi

echo "agent_start_path_test: $CASES cases, $FAILED failed"
[ "$FAILED" -eq 0 ]
