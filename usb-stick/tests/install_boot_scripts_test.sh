#!/bin/sh
# Functional test for how install.sh puts the two boot scripts onto NAND
# (rc.local and run-override.sh): copy to a .new file, then rename into place.
#
# The plain `cp src dst` it replaces opens dst with O_TRUNC before reading a
# byte, so a copy cut short left a truncated, still-executable boot script, and
# on the SSH install the box is usually running those very scripts at that
# moment. A rename gives the destination a NEW inode and leaves the old one to
# whoever still has it open. That is what this test proves: a hard link taken
# to the old file before the install must still read the OLD content after it
# (with an in-place cp it would read the new one).
#
# The section is cut straight out of install.sh and run against a sandbox.
# Runs under dash, busybox ash and bash.

set -u

HERE=$(dirname "$0")
INSTALL="$HERE/../install.sh"
[ -r "$INSTALL" ] || { echo "cannot read $INSTALL"; exit 1; }

FAILED=0
CASES=0
ok() { CASES=$((CASES + 1)); }
fail() {
    CASES=$((CASES + 1))
    FAILED=$((FAILED + 1))
    echo "FAIL: $1"
}

WORK=$(mktemp -d 2>/dev/null || echo "/tmp/str-ibs-test.$$")
mkdir -p "$WORK"
cleanup() { rm -rf "$WORK"; }

# The section from the rc.local copy up to the agent binary seeding.
SECTION=$(awk '
    index($0, "echo \"Copying $RC_SRC to $RC_DST\"") { inside = 1 }
    index($0, "# Seed the NAND binary cache")        { exit }
    inside                                            { print }
' "$INSTALL")
if [ -n "$SECTION" ]; then ok; else fail "the boot-script section could not be cut out of install.sh"; fi

# Both copies must rename into place, not cp over the live file.
case "$SECTION" in
    *'mv -f "$RC_DST.new" "$RC_DST"'*) ok ;;
    *) fail "rc.local is not renamed into place" ;;
esac
case "$SECTION" in
    *'mv -f "$RUN_OVERRIDE.new" "$RUN_OVERRIDE"'*) ok ;;
    *) fail "run-override.sh is not renamed into place" ;;
esac
case "$SECTION" in
    *'cp "$RC_SRC" "$RC_DST"'[!.]*|*'cp "$RUN_SRC" "$RUN_OVERRIDE"'[!.]*) fail "a boot script is still copied in place" ;;
    *) ok ;;
esac

run_section() {
    {
        echo "RC_SRC=\"$WORK/src/rc.local\""
        echo "RC_DST=\"$WORK/nv/rc.local\""
        echo "RUN_SRC=\"$WORK/src/run.sh\""
        echo "RUN_OVERRIDE=\"$WORK/nv/streborn/run-override.sh\""
        printf '%s\n' "$SECTION"
    } > "$WORK/section.sh"
    sh "$WORK/section.sh" > "$WORK/out.txt" 2>&1
}

# ---- normal install over existing scripts -----------------------------------

mkdir -p "$WORK/src" "$WORK/nv/streborn"
# A shebang on each, so -x holds on every host the test runs on.
script() { printf '#!/bin/sh\n# %s\n' "$1" > "$2"; }
script "new rc" "$WORK/src/rc.local"
script "new run" "$WORK/src/run.sh"
script "old rc" "$WORK/nv/rc.local"
script "old run" "$WORK/nv/streborn/run-override.sh"
ln "$WORK/nv/rc.local" "$WORK/rc.held"
ln "$WORK/nv/streborn/run-override.sh" "$WORK/run.held"

run_section
rc=$?
if [ "$rc" = "0" ]; then ok; else fail "section exited $rc: $(cat "$WORK/out.txt")"; fi
if [ "$(tail -n 1 "$WORK/nv/rc.local")" = "# new rc" ]; then ok; else fail "rc.local not updated"; fi
if [ "$(tail -n 1 "$WORK/nv/streborn/run-override.sh")" = "# new run" ]; then ok; else fail "run-override.sh not updated"; fi
if [ -x "$WORK/nv/rc.local" ] && [ -x "$WORK/nv/streborn/run-override.sh" ]; then ok; else fail "boot scripts not executable"; fi
if [ "$(tail -n 1 "$WORK/rc.held")" = "# old rc" ]; then ok; else fail "rc.local was rewritten in place, not renamed"; fi
if [ "$(tail -n 1 "$WORK/run.held")" = "# old run" ]; then ok; else fail "run-override.sh was rewritten in place, not renamed"; fi
if [ -e "$WORK/nv/rc.local.new" ] || [ -e "$WORK/nv/streborn/run-override.sh.new" ]; then fail ".new left behind"; else ok; fi

# ---- unreadable rc.local source: fail loudly, keep the old one ---------------

rm -f "$WORK/src/rc.local"
script "old rc" "$WORK/nv/rc.local"
run_section
rc=$?
if [ "$rc" = "1" ]; then ok; else fail "a failed rc.local copy must exit 1, got $rc"; fi
if [ "$(tail -n 1 "$WORK/nv/rc.local")" = "# old rc" ]; then ok; else fail "a failed copy must leave the old rc.local intact"; fi
if grep -q "ERROR while copying" "$WORK/out.txt"; then ok; else fail "a failed copy must say ERROR"; fi
if [ -e "$WORK/nv/rc.local.new" ]; then fail "rc.local.new left behind after a failure"; else ok; fi

# ---- a damaged stick: refused before the first change to the speaker ---------
#
# The whole install.sh runs here, with /mnt/nv moved into the sandbox and the
# scripts as shipped on the stick.

NV="$WORK/nv2"
STK="$WORK/stick"
run_install() {
    # $1 = shell functions that stand in for the speaker's own tools
    rm -rf "$NV"
    mkdir -p "$NV/streborn" "$NV/aftertouch"
    script "old rc" "$NV/rc.local"
    script "old run" "$NV/streborn/run-override.sh"
    { printf '%s\n' "$1"; sed "s#/mnt/nv#$NV#g" "$INSTALL"; } > "$WORK/install.sh"
    STR_STICK="$STK" sh "$WORK/install.sh" install > "$WORK/out.txt" 2>&1
    rc=$?
}
good_stick() {
    rm -rf "$STK"
    mkdir -p "$STK"
    cp "$HERE/../rc.local" "$HERE/../run.sh" "$STK/"
}
installs() {
    run_install "${2:-}"
    if [ "$rc" = "0" ]; then ok; else fail "$1: exit $rc: $(cat "$WORK/out.txt")"; fi
    if cmp -s "$STK/rc.local" "$NV/rc.local" && cmp -s "$STK/run.sh" "$NV/streborn/run-override.sh"; then ok; else fail "$1: the new scripts are not in place"; fi
}
refuses() {
    # $1 = what, $2 = the damaged file, $3 = stand-ins as for run_install
    run_install "${3:-}"
    if [ "$rc" = "1" ]; then ok; else fail "$1: want exit 1, got $rc"; fi
    if grep -q "^ERROR: $STK/$2 is damaged (stick I/O error?)\$" "$WORK/out.txt"; then ok; else fail "$1: the app's words are missing: $(cat "$WORK/out.txt")"; fi
    if [ "$(tail -n 1 "$NV/rc.local")" = "# old rc" ] && [ "$(tail -n 1 "$NV/streborn/run-override.sh")" = "# old run" ]; then ok; else fail "$1: a working script was replaced"; fi
    if [ -d "$NV/aftertouch" ] && [ ! -e "$NV/rc.local.new" ]; then ok; else fail "$1: the speaker was changed before the check"; fi
}
zero() { dd if=/dev/zero of="$1" bs=512 seek="$2" count="$3" conv=notrunc 2>/dev/null; }

good_stick
installs "a good stick"
if [ -d "$NV/aftertouch" ]; then fail "a good stick did not get past the check"; else ok; fi

for s in rc.local run.sh; do
    size=$(wc -c < "$HERE/../$s" | tr -d " \t")
    good_stick; zero "$STK/$s" 0 8
    refuses "$s, first 4 KB zeroed" "$s"
    good_stick; zero "$STK/$s" $(( size / 1024 )) 1
    refuses "$s, middle block zeroed" "$s"
    # The first half of rc.local parses, so only its torn last line shows the
    # cut. One that falls exactly on a line end is the case nothing here sees.
    half=$(( size / 2 ))
    [ -n "$(head -c "$half" "$HERE/../$s" | tail -c 1)" ] || half=$(( half - 1 ))
    good_stick; head -c "$half" "$HERE/../$s" > "$STK/$s"
    refuses "$s, cut in half" "$s"
    # Two that one check alone has to see: NUL bytes inside a comment, which ash
    # accepts, and a cut at a line end inside a function.
    good_stick; dd if=/dev/zero of="$STK/$s" bs=1 seek=30 count=8 conv=notrunc 2>/dev/null
    refuses "$s, NUL bytes in a comment" "$s"
    good_stick; awk '{ print } /^[a-z_]*\(\) \{$/ { exit }' "$HERE/../$s" > "$STK/$s"
    refuses "$s, cut inside a function" "$s"
    good_stick; : > "$STK/$s"
    refuses "$s, empty" "$s"
done

# A tool that is missing or fails says nothing about a good script.
good_stick
installs "tr is missing" 'tr() { return 127; }'
installs "tr dies midway" 'tr() { case "$*" in *000*) head -c 700; return 1 ;; esac; command tr "$@"; }'
installs "wc is missing" 'wc() { return 127; }'
installs "tail is missing" 'tail() { return 127; }'
installs "tail ignores -c" 'tail() { command tail -n 10 "$3"; }'
installs "sh is missing" 'sh() { echo "sh: not found" >&2; return 127; }'
installs "sh has no -n" 'sh() { echo "illegal option -n" >&2; return 2; }'
refuses "bash's unexpected EOF" rc.local 'sh() { echo "unexpected EOF while looking for matching" >&2; return 2; }'
refuses "a shell that speaks German unless told" rc.local 'sh() { [ "${LC_ALL:-}" = C ] && echo "syntax error" >&2 || echo "Syntaxfehler" >&2; return 2; }'
installs "sh is killed" 'sh() { echo "syntax error" >&2; return 137; }'

cleanup

if [ "$FAILED" -eq 0 ]; then
    echo "install boot scripts: $CASES checks, all passed"
    exit 0
fi
echo "install boot scripts: $CASES checks, $FAILED FAILED"
exit 1
