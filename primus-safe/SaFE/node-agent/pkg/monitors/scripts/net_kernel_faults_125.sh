#!/bin/bash
set -o pipefail

ok() { printf '0，检查通过：%s\n' "$*"; exit 0; }
fail() { printf '1，检查失败，具体原因：%s\n' "$*"; exit 1; }
command_failed() { printf '2，命令执行失败，具体原因：%s\n' "$*"; exit 2; }
single_line() { local v="$*"; v="${v//$'\r'/ }"; v="${v//$'\n'/；}"; printf '%s' "${v:-无输出}"; }
join_reasons() {
    local first=1 item
    for item in "$@"; do
        if [ "$first" -eq 0 ]; then
            printf '；'
        fi
        printf '%s' "$item"
        first=0
    done
}
require_command() { command -v "$1" >/dev/null 2>&1 || command_failed "未找到 $1 命令"; }
[ "$#" -eq 0 ] || command_failed "本脚本不接受位置参数"

if [ "${PRIMUS_SAFE_HOST_CONTEXT:-0}" != "1" ]; then
    command -v nsenter >/dev/null 2>&1 || command_failed "未找到 nsenter 命令"
    [ -r /proc/1/ns/mnt ] || command_failed "无法访问宿主机 PID 1 namespace"
    payload="$(cat -- "$0" 2>&1)" || command_failed "无法读取当前脚本以进入宿主机 namespace"
    output="$(PRIMUS_SAFE_HOST_CONTEXT=1 nsenter --target 1 --mount --net -- /bin/bash -s <<< "$payload" 2>&1)"
    status=$?
    case "$status" in
        0|1|2)
            if [[ "$output" == "${status}，"* ]]; then
                printf '%s\n' "$output"
                exit "$status"
            fi
            ;;
    esac
    command_failed "nsenter 宿主机检查异常（退出码 ${status}）：$(single_line "$output")"
fi

rdma_hcas() {
    local path found=0
    for path in /sys/class/infiniband/*; do
        [ -d "$path" ] || continue
        printf '%s\n' "${path##*/}"
        found=1
    done
    return 0
}
rdma_ports() {
    local hca="$1" path found=0
    for path in "/sys/class/infiniband/${hca}/ports/"*; do
        [ -d "$path" ] || continue
        printf '%s\n' "${path##*/}"
        found=1
    done
    [ "$found" -eq 1 ]
}
hca_vendor() {
    local hca="$1" vendor driver module
    vendor="$(cat "/sys/class/infiniband/${hca}/device/vendor" 2>/dev/null)" || return 2
    driver="$(readlink -f "/sys/class/infiniband/${hca}/device/driver" 2>/dev/null)" || driver=""
    module="$(readlink -f "/sys/class/infiniband/${hca}/device/driver/module" 2>/dev/null)" || module=""
    case "${vendor,,}/${driver##*/}/${module##*/}/${hca,,}" in
        0x15b3/*mlx5*) printf 'MLNX\n' ;;
        *shca*) printf 'SHCA\n' ;;
        *) printf 'OTHER:%s:%s\n' "$vendor" "${driver##*/}" ;;
    esac
}
port_layer() {
    local value
    value="$(cat "/sys/class/infiniband/$1/ports/$2/link_layer" 2>/dev/null)" || return 2
    case "${value,,}" in infiniband) printf 'InfiniBand\n';; ethernet) printf 'Ethernet\n';; *) return 2;; esac
}
port_netdevs() {
    local hca="$1" port="$2" path ndev ports item port_count=0 found=0
    local -A seen=()

    [ -d "/sys/class/infiniband/${hca}/ports/${port}" ] || return 2
    for path in "/sys/class/infiniband/${hca}/ports/${port}/gid_attrs/ndevs/"*; do
        [ -e "$path" ] || continue
        [ -r "$path" ] || return 2
        ndev="$(cat "$path" 2>/dev/null)" || return 2
        [ -n "$ndev" ] && [ "$ndev" != "N/A" ] || continue
        [ -d "/sys/class/net/${ndev}" ] || return 2
        if [[ -z "${seen[$ndev]+x}" ]]; then
            printf '%s\n' "$ndev"
            seen["$ndev"]=1
            found=1
        fi
    done
    [ "$found" -eq 0 ] || return 0

    ports="$(rdma_ports "$hca")" || return 2
    while IFS= read -r item; do
        [ -n "$item" ] || continue
        port_count=$((port_count+1))
    done <<< "$ports"
    [ "$port_count" -eq 1 ] || return 2

    for path in "/sys/class/infiniband/${hca}/device/net/"*; do
        [ -e "$path" ] || continue
        ndev="${path##*/}"
        [ -d "/sys/class/net/${ndev}" ] || return 2
        if [[ -z "${seen[$ndev]+x}" ]]; then
            printf '%s\n' "$ndev"
            seen["$ndev"]=1
            found=1
        fi
    done
    [ "$found" -eq 1 ] || return 1
}

KERNEL_LOG_WINDOW_SECONDS=1800
KERNEL_LOGS=""
KERNEL_LOG_ERROR=""

load_recent_kernel_logs() {
    local output status help uptime
    if command -v journalctl >/dev/null 2>&1; then
        output="$(LC_ALL=C journalctl -k -b --since "${KERNEL_LOG_WINDOW_SECONDS} seconds ago" --no-pager -o short-monotonic 2>&1)"
        status=$?
        if [ "$status" -eq 0 ]; then
            if grep -Fq -- '-- No entries --' <<< "$output"; then output=""; fi
            KERNEL_LOGS="$output"
            return 0
        fi
    fi

    command -v dmesg >/dev/null 2>&1 || {
        KERNEL_LOG_ERROR="journalctl 不可用且未找到 dmesg"
        return 2
    }
    help="$(LC_ALL=C dmesg --help 2>&1)"
    if grep -Eq -- '(^|[[:space:],])--since([=[:space:]]|$)' <<< "$help"; then
        output="$(LC_ALL=C dmesg --since "${KERNEL_LOG_WINDOW_SECONDS} seconds ago" 2>&1)"
        status=$?
        [ "$status" -eq 0 ] || {
            KERNEL_LOG_ERROR="dmesg --since 执行失败：$(single_line "$output")"
            return 2
        }
        KERNEL_LOGS="$output"
        return 0
    fi

    output="$(LC_ALL=C dmesg 2>&1)"
    status=$?
    [ "$status" -eq 0 ] || {
        KERNEL_LOG_ERROR="dmesg 执行失败：$(single_line "$output")"
        return 2
    }
    uptime="$(cat /proc/uptime 2>&1)" || {
        KERNEL_LOG_ERROR="无法读取 /proc/uptime：$(single_line "$uptime")"
        return 2
    }
    KERNEL_LOGS="$(LC_ALL=C awk -v uptime_text="$uptime" -v window="$KERNEL_LOG_WINDOW_SECONDS" '
        BEGIN {
            split(uptime_text, u, /[[:space:]]+/)
            if (u[1] !~ /^[0-9]+([.][0-9]+)?$/) exit 2
            threshold=u[1]-window; if (threshold<0) threshold=0
            seen=0; previous=-1; first=-1; include=0; invalid=0
        }
        {
            line=$0
            if (match(line, /^[[:space:]]*(<[0-9]+>)?[[:space:]]*\[[[:space:]]*[0-9]+([.][0-9]+)?[[:space:]]*\]/)) {
                stamp=substr(line,RSTART,RLENGTH); sub(/^.*\[/,"",stamp); sub(/\].*$/,"",stamp); gsub(/[[:space:]]/,"",stamp)
                value=stamp+0
                if (seen && value+0.000001<previous) invalid=1
                if (value>u[1]+5) invalid=1
                if (!seen) first=value
                seen=1; previous=value; include=(value>=threshold)
                if (include) print line
                next
            }
            if ($0 !~ /^[[:space:]]*$/) {
                if (!seen) invalid=1
                else if (include) print line
            }
        }
        END { if (!seen || invalid || first>threshold) exit 2 }
    ' <<< "$output")"
    status=$?
    [ "$status" -eq 0 ] || {
        KERNEL_LOG_ERROR="无法根据单调时间戳可靠过滤最近 ${KERNEL_LOG_WINDOW_SECONDS} 秒 dmesg"
        return 2
    }
    return 0
}

hcas="$(rdma_hcas)"; [ -n "$hcas" ] || fail "未发现任何 RDMA HCA"
load_recent_kernel_logs || command_failed "$KERNEL_LOG_ERROR"
generic_faults="$(grep -Ei '(rdma|infiniband|mlx4|mlx5|shca|hca|netdev).*(firmware.*(crash|fatal)|tx[[:space:]_-]*timeout|reset.*fail|unrecoverable|hardware[[:space:]]+error)' <<< "$KERNEL_LOGS" || true)"
watchdog_faults="$(grep -Ei 'NETDEV[[:space:]]+WATCHDOG' <<< "$KERNEL_LOGS" | grep -Ei 'mlx[45]_core' | grep -Ei 'transmit[[:space:]]+queue.*timed[[:space:]]+out' || true)"
combined_faults="${generic_faults}${generic_faults:+$'\n'}${watchdog_faults}"
faults="$(awk 'NF && !seen[$0]++' <<< "$combined_faults")"
[ -z "$faults" ] || fail "最近 1800 秒发现 RDMA/HCA 内核故障：$(single_line "$faults")"
ok "最近 1800 秒未发现 RDMA/HCA firmware crash、tx timeout、reset failed 或 unrecoverable"
