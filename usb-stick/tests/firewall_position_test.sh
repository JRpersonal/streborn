#!/bin/sh
# Functional test for run.sh's INPUT-chain position self-heal.
#
# Why this file exists. The 30 s firewall watchdog used `iptables -C` as its
# only check, and -C only asks whether a rule exists ANYWHERE in the chain. On
# a rhino ST10, Bose's own Firewall binary builds an INPUT chain that ends in
# `-i wlan0 -j DROP`; if that DROP lands above STR's ACCEPT rules, -C still
# answers "present", the watchdog repairs nothing, and the speaker stays
# unreachable from the LAN while outbound playback keeps working.
#
# The shim below plays the chain: it answers -S, -C, -D and -I the way
# iptables does, and records every call that changes the chain, so the test
# can assert both the resulting order and that a healthy chain is never
# touched.
#
# Runs under dash, busybox ash and bash. No arrays, no [[ ]], no local.
# Deliberately NOT in usb-stick/ itself: files.go embeds *.sh from that
# directory onto every stick.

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
expect_eq() {
    # $1 = description, $2 = want, $3 = got
    if [ "$2" = "$3" ]; then
        ok
    else
        fail "$1"
        echo "--- want:"
        echo "$2"
        echo "--- got:"
        echo "$3"
    fi
}

extract() {
    awk -v fn="$1" '
        $0 == fn "() {" { inside = 1 }
        inside          { print }
        inside && $0 == "}" { exit }
    ' "$RUNSH"
}

EXTRACTED="$HERE/.extracted_fw.sh"
trap 'rm -f "$HERE/.extracted_fw.sh" "$HERE/.fw_lan_state"' EXIT
: > "$EXTRACTED"
for fn in fw_have fw_insert fw_str_spec fw_heal_shadowed fw_net_of fw_lan_scan fw_lan_state is_real_sta_addr fw_heal_lan_accept fw_chain_evidence iptables_install_streborn_fw; do
    extract "$fn" >> "$EXTRACTED"
    if ! grep -q "^$fn() {" "$EXTRACTED"; then
        echo "FAIL: could not extract $fn from run.sh"
        rm -f "$EXTRACTED"
        exit 1
    fi
done

# shellcheck source=/dev/null
. "$EXTRACTED"
rm -f "$EXTRACTED"

# ---- stubs, defined AFTER sourcing so they win -----------------------------

INPUT_ACCEPT_PORTS="8888 9080 8081 8443"
NL='
'
LOG=""
CALLS=""
CHAIN=""
# What `ip -4 addr show IFACE` prints, and whether the firmware says that
# 192.168.1.1 is a router's address rather than its own setup access point.
IPADDR=""
SETUP_GW_IS_LAN=1
# A chain Bose "rebuilds" in the moment before the next numbered insert.
RACE_CHAIN=""
REFUSE_LAN_INSERT=""
STR_FW_LAN_STATE="$HERE/.fw_lan_state"

IPIF=wlan0
ip() {
    [ "$1 $2 $3 $4" = "-4 addr show $IPIF" ] || return 1
    printf '%s\n' "$IPADDR"
}
setup_gateway_is_lan_addr() {
    return $SETUP_GW_IS_LAN
}
setup_log() {
    LOG="$LOG$1$NL"
}
uptime_s() {
    echo 42
}

# norm turns a rule line into a comparable form: no "-A INPUT ", no quotes,
# no implicit "-m tcp" (iptables -S adds it, the scripts never pass it).
norm() {
    printf '%s\n' "$1" | sed -e 's/^-A INPUT //' -e 's/"//g' -e 's/ -m tcp / /'
}

# iptables shim. CHAIN holds the `iptables -S INPUT` listing, one rule per
# line, policy line first.
iptables() {
    [ "$1" = "-w" ] && shift
    op=$1
    shift
    case "$op" in
        -S)
            printf '%s\n' "$CHAIN"
            return 0
            ;;
        -nL)
            return 0
            ;;
    esac
    shift # chain name
    at=1
    if [ "$op" = "-I" ]; then
        at=$1
        shift
    fi
    want=$(norm "$*")
    case "$op" in
        -C)
            printf '%s\n' "$CHAIN" | while IFS= read -r l; do
                [ "$(norm "$l")" = "$want" ] && exit 3
            done
            [ $? -eq 3 ]
            return
            ;;
        -I)
            if [ "$at" != 1 ]; then
                # The subnet ACCEPT is the only insert that is not at the top.
                CALLS="${CALLS}N $at $*$NL"
                # Refuses the insert for one subnet, or for all of them.
                case "$REFUSE_LAN_INSERT" in
                    "") ;;
                    all) return 1 ;;
                    *) [ "$2" != "$REFUSE_LAN_INSERT" ] || return 1 ;;
                esac
                if [ -n "$RACE_CHAIN" ]; then
                    CHAIN=$RACE_CHAIN
                    RACE_CHAIN=""
                fi
                # Line 1 of the listing is the policy, so rule N is line N+1.
                [ "$at" -le "$(printf '%s\n' "$CHAIN" | grep -c '^-A ')" ] || return 1
                CHAIN=$(printf '%s\n' "$CHAIN" | awk -v n="$at" -v r="-A INPUT $*" \
                    'NR == n + 1 { print r } { print }')
                return 0
            fi
            CALLS="${CALLS}I $*$NL"
            policy=$(printf '%s\n' "$CHAIN" | grep '^-P ')
            rest=$(printf '%s\n' "$CHAIN" | grep -v '^-P ')
            CHAIN="$policy$NL-A INPUT $*"
            [ -z "$rest" ] || CHAIN="$CHAIN$NL$rest"
            return 0
            ;;
        -D)
            CALLS="${CALLS}D $*$NL"
            new=""
            done_one=0
            ifs=$IFS
            IFS=$NL
            for l in $CHAIN; do
                if [ $done_one -eq 0 ] && [ "$(norm "$l")" = "$want" ]; then
                    done_one=1
                    continue
                fi
                if [ -z "$new" ]; then new=$l; else new="$new$NL$l"; fi
            done
            IFS=$ifs
            CHAIN=$new
            [ $done_one -eq 1 ]
            return
            ;;
    esac
    return 1
}

reset() {
    LOG=""
    CALLS=""
    STR_FW_COMMENT=""
    STR_FW_PRIMED=1
    STR_FW_LAST_SIG=""
    STR_FW_CHAIN_SIG=""
    STR_FW_LAN_FAIL=""
    STR_FW_LAN_COUNT=0
    IPADDR=""
    SETUP_GW_IS_LAN=1
    RACE_CHAIN=""
    REFUSE_LAN_INSERT=""
    IPIF=wlan0
    STR_FW_LAN_OK=""
    STR_FW_LAN_BAD=""
    rm -f "$STR_FW_LAN_STATE"
    CHAIN=$1
}

STR_RULES='-A INPUT -p icmp -m comment --comment "streborn-fw" -j ACCEPT
-A INPUT -p tcp -m tcp --dport 8888 -m comment --comment "streborn-fw" -j ACCEPT
-A INPUT -p tcp -m tcp --dport 9080 -m comment --comment "streborn-fw" -j ACCEPT
-A INPUT -p tcp -m tcp --dport 8081 -m comment --comment "streborn-fw" -j ACCEPT
-A INPUT -p tcp -m tcp --dport 8443 -m comment --comment "streborn-fw" -j ACCEPT'
BOSE_HEAD='-A INPUT -i wlan0 -p tcp -m tcp --dport 17008 -j DROP
-A INPUT -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT
-A INPUT -s 192.0.2.0/24 -i wlan0 -j ACCEPT'
BOSE_DROP='-A INPUT -i wlan0 -j DROP'

# Normalised view of the chain, so the order assertion does not depend on
# whether the shim kept the quotes of a rule it re-inserted.
view() {
    ifs=$IFS
    IFS=$NL
    for l in $CHAIN; do norm "$l"; done
    IFS=$ifs
}
mutations() {
    printf '%s' "$CALLS" | grep -c '^[DIN] '
}

# ---- (a) STR rules pushed below Bose's DROP rules move to the top ----------

reset "-P INPUT ACCEPT$NL$BOSE_HEAD$NL$STR_RULES$NL$BOSE_DROP"
iptables_install_streborn_fw
want_chain="-P INPUT ACCEPT$NL$STR_RULES$NL$BOSE_HEAD$NL$BOSE_DROP"
expect_eq "(a) shadowed STR rules moved to the top in order" \
    "$(CHAIN=$want_chain; view)" "$(view)"
expect_eq "(a) one delete and one insert per shadowed rule" "10" "$(mutations)"
# The comment's quotes from -S must not reach iptables as literal characters,
# or the re-inserted rule would carry the comment '"streborn-fw"'.
expect_eq "(a) no literal quotes passed to -D/-I" "0" "$(printf '%s' "$CALLS" | grep -c '"')"
expect_eq "(a) deletes keep the comment match" "5" \
    "$(printf '%s' "$CALLS" | grep -c '^D .*-m comment --comment streborn-fw -j ACCEPT$')"
expect_eq "(a) exactly one self-heal line naming the DROP" "1" \
    "$(printf '%s' "$LOG" | grep -c "^firewall self-heal: STR rule was shadowed by '-i wlan0 -p tcp -m tcp --dport 17008 -j DROP', moved to the top (moved=5 failed=0)")"
expect_eq "(a) no presence reinstall on top of the move" "0" \
    "$(printf '%s' "$LOG" | grep -c 'reinstalled')"

# A second pass on the healed chain is a no-op.
CALLS=""
iptables_install_streborn_fw
expect_eq "(a) second pass changes nothing" "0" "$(mutations)"

# Bare rules (kernel without xt_comment) are recognised too, and only the
# shadowed ones move; the unshadowed one stays put.
BARE_ABOVE='-A INPUT -p icmp -j ACCEPT'
BARE_BELOW='-A INPUT -p tcp -m tcp --dport 8888 -j ACCEPT
-A INPUT -p tcp -m tcp --dport 9080 -j ACCEPT
-A INPUT -p tcp -m tcp --dport 8081 -j ACCEPT
-A INPUT -p tcp -m tcp --dport 8443 -j ACCEPT'
reset "-P INPUT ACCEPT$NL$BARE_ABOVE$NL$BOSE_DROP$NL$BARE_BELOW"
iptables_install_streborn_fw
want_chain="-P INPUT ACCEPT$NL$BARE_BELOW$NL$BARE_ABOVE$NL$BOSE_DROP"
expect_eq "(a) bare-form shadowed rules moved, order kept" \
    "$(CHAIN=$want_chain; view)" "$(view)"
expect_eq "(a) bare form: 4 moves" "8" "$(mutations)"

# A REJECT counts as a DROP.
reset "-P INPUT ACCEPT$NL-A INPUT -i wlan0 -j REJECT --reject-with icmp-port-unreachable$NL$STR_RULES"
iptables_install_streborn_fw
expect_eq "(a) REJECT shadows too" "10" "$(mutations)"

# ---- (b) already-correct chain is left untouched ---------------------------

reset "-P INPUT ACCEPT$NL$STR_RULES$NL$BOSE_HEAD$NL$BOSE_DROP"
before=$CHAIN
iptables_install_streborn_fw
expect_eq "(b) correct chain: no delete/insert calls" "0" "$(mutations)"
expect_eq "(b) correct chain unchanged" "$before" "$CHAIN"
expect_eq "(b) no self-heal line" "0" "$(printf '%s' "$LOG" | grep -c 'firewall self-heal')"

# A shadowed duplicate whose twin sits above the DROP is left alone: the twin
# already accepts the traffic, and -D by spec would remove the twin.
reset "-P INPUT ACCEPT$NL$STR_RULES$NL$BOSE_DROP$NL-A INPUT -p tcp -m tcp --dport 8888 -m comment --comment \"streborn-fw\" -j ACCEPT"
iptables_install_streborn_fw
expect_eq "(b) shadowed duplicate with a live twin: untouched" "0" "$(mutations)"

# Bose's own ACCEPTs below a DROP are never ours to move.
reset "-P INPUT ACCEPT$NL$STR_RULES$NL$BOSE_DROP$NL-A INPUT -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT$NL-A INPUT -p tcp -m tcp --dport 8090 -j ACCEPT"
iptables_install_streborn_fw
expect_eq "(b) foreign ACCEPTs below a DROP: untouched" "0" "$(mutations)"

# ---- (c) chain with no DROP rules is unchanged -----------------------------

reset "-P INPUT ACCEPT$NL-A INPUT -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT$NL$STR_RULES"
before=$CHAIN
iptables_install_streborn_fw
expect_eq "(c) policy ACCEPT, no DROP: no delete/insert calls" "0" "$(mutations)"
expect_eq "(c) chain unchanged" "$before" "$CHAIN"

# The existing presence path still works on such a chain (empty chain: every
# rule gets inserted once, no self-heal move line).
reset "-P INPUT ACCEPT"
iptables_install_streborn_fw
expect_eq "(c) empty chain: five inserts, no deletes" "5" "$(printf '%s' "$CALLS" | grep -c '^I ')"
expect_eq "(c) empty chain: no move line" "0" "$(printf '%s' "$LOG" | grep -c 'firewall self-heal')"

# ---- (d) chain evidence is edge-triggered ----------------------------------

reset "-P INPUT ACCEPT$NL$STR_RULES$NL$BOSE_HEAD$NL$BOSE_DROP"
iptables_install_streborn_fw
iptables_install_streborn_fw
iptables_install_streborn_fw
expect_eq "(d) stable chain: one dump over three passes" "1" \
    "$(printf '%s' "$LOG" | grep -c '^iptables INPUT chain changed')"
expect_eq "(d) the dump carries the rules" "1" \
    "$(printf '%s' "$LOG" | grep -c '^  -A INPUT -i wlan0 -j DROP$')"

CHAIN="$CHAIN$NL-A INPUT -i eth0 -j DROP"
iptables_install_streborn_fw
iptables_install_streborn_fw
expect_eq "(d) one more dump after a change" "2" \
    "$(printf '%s' "$LOG" | grep -c '^iptables INPUT chain changed')"

# A heal pass: the shadowed chain is dumped, then the healed one, then quiet.
reset "-P INPUT ACCEPT$NL$BOSE_DROP$NL$STR_RULES"
iptables_install_streborn_fw
iptables_install_streborn_fw
iptables_install_streborn_fw
iptables_install_streborn_fw
expect_eq "(d) heal: shadowed dump + healed dump, then quiet" "2" \
    "$(printf '%s' "$LOG" | grep -c '^iptables INPUT chain changed')"
expect_eq "(d) heal logged once" "1" "$(printf '%s' "$LOG" | grep -c '^firewall self-heal')"

# ---- (e) the subnet ACCEPT Bose's script left out ---------------------------
#
# Measured on an ST10 after a reboot: Bose's script ran while wlan0 had no
# address, so the chain ended in the DROP with no `-s NET -i wlan0 -j ACCEPT`.

DROP_17008='-A INPUT -i wlan0 -p tcp -m tcp --dport 17008 -j DROP'
ESTABLISHED='-A INPUT -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT'
LAN_ACCEPT='-A INPUT -s 192.0.2.0/24 -i wlan0 -j ACCEPT'
BROKEN="-P INPUT ACCEPT$NL$STR_RULES$NL$DROP_17008$NL$ESTABLISHED$NL$BOSE_DROP"
HEALTHY="-P INPUT ACCEPT$NL$STR_RULES$NL$DROP_17008$NL$ESTABLISHED$NL$LAN_ACCEPT$NL$BOSE_DROP"
inet() {
    printf '3: wlan0: <BROADCAST,MULTICAST,UP,LOWER_UP> mtu 1500 qdisc mq state UP qlen 1000'
    for a in "$@"; do
        printf '\n    inet %s brd 192.0.2.255 scope global wlan0' "$a"
    done
}
repairs() {
    printf '%s' "$LOG" | grep -c 'accept rule put back above its DROP'
}

reset "$BROKEN"
IPADDR=$(inet 192.0.2.35/24)
iptables_install_streborn_fw
expect_eq "(e) missing rule put back where Bose writes it" "$HEALTHY" "$CHAIN"
expect_eq "(e) one insert, nothing deleted" "N 8 -s 192.0.2.0/24 -i wlan0 -j ACCEPT" "$(printf '%s' "$CALLS")"
expect_eq "(e) one log line" "1" "$(repairs)"
expect_eq "(e) the diagnostic's state file" "repairs=1 last_uptime=42s iface=wlan0 net=192.0.2.0/24" \
    "$(cat "$STR_FW_LAN_STATE")"
iptables_install_streborn_fw
iptables_install_streborn_fw
expect_eq "(e) later passes change nothing" "1" "$(mutations)"
expect_eq "(e) later passes log no repair" "1" "$(repairs)"

# STR's rules flushed below the DROP in the same rebuild: the move shifts every
# rule number, so a number taken from the first listing would be wrong.
reset "-P INPUT ACCEPT$NL$DROP_17008$NL$ESTABLISHED$NL$BOSE_DROP$NL$STR_RULES"
IPADDR=$(inet 192.0.2.35/24)
iptables_install_streborn_fw
expect_eq "(e) repaired after STR's own rules moved up" "$(CHAIN=$HEALTHY; view)" "$(view)"

# Nothing to do, nothing done.
reset "$HEALTHY"
IPADDR=$(inet 192.0.2.35/24)
iptables_install_streborn_fw
expect_eq "(e) healthy chain untouched" "0" "$(mutations)"
expect_eq "(e) healthy chain: no state file" "no" "$([ -e "$STR_FW_LAN_STATE" ] && echo yes || echo no)"

reset "$BROKEN"
IPADDR=$(inet)
iptables_install_streborn_fw
expect_eq "(e) no address yet: nothing inserted" "0" "$(mutations)"
IPADDR=$(inet 192.0.2.35/24)
iptables_install_streborn_fw
expect_eq "(e) repaired once the address is back" "$HEALTHY" "$CHAIN"

for c in "-P INPUT ACCEPT$NL$STR_RULES" \
    "-P INPUT ACCEPT$NL$STR_RULES$NL$DROP_17008$NL$ESTABLISHED" \
    "-P INPUT ACCEPT$NL$STR_RULES$NL-A INPUT -i eth0 -j DROP" \
    "-P INPUT ACCEPT$NL$STR_RULES$NL-A INPUT -i wlan0 -m limit --limit 3/min -j DROP"; do
    reset "$c"
    IPADDR=$(inet 192.0.2.35/24)
    iptables_install_streborn_fw
    expect_eq "(e) no catch-all DROP on wlan0: untouched" "$c" "$CHAIN"
done

# An ACCEPT below the DROP does nothing, so it does not count.
reset "$BROKEN$NL$LAN_ACCEPT"
IPADDR=$(inet 192.0.2.35/24)
iptables_install_streborn_fw
expect_eq "(e) ACCEPT below the DROP does not count" "$HEALTHY$NL$LAN_ACCEPT" "$CHAIN"

# Address change: the outdated ACCEPT is no substitute, and it stays.
OLD='-A INPUT -s 198.51.100.0/24 -i wlan0 -j ACCEPT'
reset "-P INPUT ACCEPT$NL$STR_RULES$NL$DROP_17008$NL$ESTABLISHED$NL$OLD$NL$BOSE_DROP"
IPADDR=$(inet 192.0.2.35/24)
iptables_install_streborn_fw
expect_eq "(e) outdated subnet: the current one is added, the old one kept" \
    "-P INPUT ACCEPT$NL$STR_RULES$NL$DROP_17008$NL$ESTABLISHED$NL$OLD$NL$LAN_ACCEPT$NL$BOSE_DROP" "$CHAIN"

# Several addresses: one rule per subnet, none twice.
reset "$BROKEN"
IPADDR=$(inet 192.0.2.35/24 192.0.2.36/24 198.51.100.77/26 169.254.7.7/16 203.0.113.9/32)
iptables_install_streborn_fw
expect_eq "(e) several addresses: one rule per real subnet" \
    "-P INPUT ACCEPT$NL$STR_RULES$NL$DROP_17008$NL$ESTABLISHED$NL$LAN_ACCEPT$NL-A INPUT -s 198.51.100.64/26 -i wlan0 -j ACCEPT$NL$BOSE_DROP" "$CHAIN"

# No LAN: link-local, a host address, a form without prefix, the setup AP.
for a in 169.254.7.7/16 192.0.2.35/32 192.0.2.35/0 192.0.2.35 192.0.2.1/24 192.168.1.1/24; do
    reset "$BROKEN"
    IPADDR=$(inet "$a")
    iptables_install_streborn_fw
    expect_eq "(e) $a gets no rule" "$BROKEN" "$CHAIN"
done
reset "$BROKEN"
IPADDR=$(inet 192.168.1.1/24)
SETUP_GW_IS_LAN=0
iptables_install_streborn_fw
expect_eq "(e) 192.168.1.1 from a router gets its rule" "1" \
    "$(printf '%s\n' "$CHAIN" | grep -c -- '^-A INPUT -s 192.168.1.0/24 -i wlan0 -j ACCEPT$')"

# Bose rebuilds the chain between the read and the insert, so the rule lands
# above the :17008 DROP: it must not stay there.
RACED="-P INPUT ACCEPT$NL$ESTABLISHED$NL$ESTABLISHED$NL$ESTABLISHED$NL$ESTABLISHED$NL$ESTABLISHED$NL$ESTABLISHED$NL$ESTABLISHED$NL$DROP_17008$NL$BOSE_DROP"
reset "$BROKEN"
IPADDR=$(inet 192.0.2.35/24)
RACE_CHAIN=$RACED
fw_heal_lan_accept "$CHAIN"
expect_eq "(e) misplaced rule taken out again" "$RACED" "$CHAIN"
expect_eq "(e) misplaced rule is not reported as a repair" "0" "$(repairs)"

# Same, but Bose's own rebuild brought the rule: Bose's copy survives.
reset "$BROKEN"
IPADDR=$(inet 192.0.2.35/24)
RACE_CHAIN="${RACED%"$NL$BOSE_DROP"}$NL$LAN_ACCEPT$NL$BOSE_DROP"
want_chain=$RACE_CHAIN
fw_heal_lan_accept "$CHAIN"
expect_eq "(e) only our misplaced copy goes, Bose's stays" "$want_chain" "$CHAIN"

# A failure that repeats is logged once.
reset "$BROKEN"
IPADDR=$(inet 192.0.2.35/24)
REFUSE_LAN_INSERT=all
iptables_install_streborn_fw
iptables_install_streborn_fw
iptables_install_streborn_fw
expect_eq "(e) refused insert: tried every pass" "3" "$(mutations)"
expect_eq "(e) refused insert: logged once" "1" "$(printf '%s' "$LOG" | grep -c 'could not put back')"

expect_eq "(e) refused insert: the diagnostic sees it" \
    "repairs=0 failed_uptime=42s failed_iface=wlan0 failed_net=192.0.2.0/24 reason='insert refused'" \
    "$(cat "$STR_FW_LAN_STATE")"
# It works again, breaks again and fails again: that is news, so it is logged.
REFUSE_LAN_INSERT=""
iptables_install_streborn_fw
expect_eq "(e) repaired once the insert is accepted" "$HEALTHY" "$CHAIN"
CHAIN=$BROKEN
REFUSE_LAN_INSERT=all
iptables_install_streborn_fw
expect_eq "(e) a failure after a repair is logged again" "2" "$(printf '%s' "$LOG" | grep -c 'could not put back')"

# The counter counts.
reset "$BROKEN"
IPADDR=$(inet 192.0.2.35/24)
iptables_install_streborn_fw
CHAIN=$BROKEN
iptables_install_streborn_fw
CHAIN=$BROKEN
iptables_install_streborn_fw
expect_eq "(e) three repairs are counted" "repairs=3 last_uptime=42s iface=wlan0 net=192.0.2.0/24" \
    "$(cat "$STR_FW_LAN_STATE")"

# Two subnets, both refused: each logged once, not in turns on every pass.
LAN2='-A INPUT -s 198.51.100.0/24 -i wlan0 -j ACCEPT'
reset "$BROKEN"
IPADDR=$(inet 192.0.2.35/24 198.51.100.7/24)
REFUSE_LAN_INSERT=all
iptables_install_streborn_fw
iptables_install_streborn_fw
iptables_install_streborn_fw
expect_eq "(e) two refused subnets: one line each" "2" "$(printf '%s' "$LOG" | grep -c 'could not put back')"

# One of them refused: the other still gets its rule on the same pass.
reset "$BROKEN"
IPADDR=$(inet 192.0.2.35/24 198.51.100.7/24)
REFUSE_LAN_INSERT=192.0.2.0/24
iptables_install_streborn_fw
expect_eq "(e) a refused subnet does not starve the other" \
    "-P INPUT ACCEPT$NL$STR_RULES$NL$DROP_17008$NL$ESTABLISHED$NL$LAN2$NL$BOSE_DROP" "$CHAIN"

# Two subnets and Bose's rebuild between our insert's read and our check brings
# both rules itself. Ours lands as a harmless twin; none of Bose's may go.
reset "$BROKEN"
IPADDR=$(inet 192.0.2.35/24 198.51.100.7/24)
RACE_CHAIN="-P INPUT ACCEPT$NL$STR_RULES$NL$DROP_17008$NL$ESTABLISHED$NL$LAN_ACCEPT$NL$LAN2$NL$BOSE_DROP"
fw_heal_lan_accept "$CHAIN"
expect_eq "(e) two subnets: nothing taken out after Bose's rebuild" "0" "$(printf '%s' "$CALLS" | grep -c '^D ')"
expect_eq "(e) two subnets: both rules above the DROP" \
    "-P INPUT ACCEPT$NL$STR_RULES$NL$DROP_17008$NL$ESTABLISHED$NL$LAN_ACCEPT$NL$LAN_ACCEPT$NL$LAN2$NL$BOSE_DROP" "$CHAIN"
# The same with our own copy flushed by that rebuild: [A, B, DROP] exactly.
fw_lan_scan "-P INPUT ACCEPT$NL$DROP_17008$NL$LAN_ACCEPT$NL$LAN2$NL$BOSE_DROP" wlan0 192.0.2.0/24
expect_eq "(e) [A, B, DROP]: A is well placed" "1" "$FW_ADJ"
fw_lan_scan "-P INPUT ACCEPT$NL$LAN_ACCEPT$NL$DROP_17008$NL$LAN2$NL$BOSE_DROP" wlan0 192.0.2.0/24
expect_eq "(e) [A, other DROP, B, DROP]: A is not" "0" "$FW_ADJ"

# The interface comes from the DROP, it is not always wlan0.
reset "-P INPUT ACCEPT$NL$STR_RULES$NL-A INPUT -i eth0 -j DROP"
IPIF=eth0
IPADDR=$(inet 192.0.2.35/24)
iptables_install_streborn_fw
expect_eq "(e) another interface gets its own rule" \
    "-P INPUT ACCEPT$NL$STR_RULES$NL-A INPUT -s 192.0.2.0/24 -i eth0 -j ACCEPT$NL-A INPUT -i eth0 -j DROP" "$CHAIN"

# The subnet as iptables prints it.
for c in 192.168.178.35/24=192.168.178.0/24 10.20.30.40/8=10.0.0.0/8 172.16.99.5/20=172.16.96.0/20 \
    192.168.1.255/31=192.168.1.254/31 200.1.2.3/1=128.0.0.0/1 1.2.3/24= 1..2.3/24= 1.2.3.4.5/24= .1.2.3/24= \
    1.2.3./24= 1.2.3.4/33= 1.2.3.4/024= 1.2.3.4/= /24= a.b.c.d/24= =; do
    fw_net_of "${c%%=*}"
    expect_eq "(e) network of '${c%%=*}'" "${c#*=}" "$FW_NET"
done
echo "firewall_position_test: $CASES cases, $FAILED failed"
[ "$FAILED" -eq 0 ]
