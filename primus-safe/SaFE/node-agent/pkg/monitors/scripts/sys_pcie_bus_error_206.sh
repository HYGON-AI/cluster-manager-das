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
    output="$(PRIMUS_SAFE_HOST_CONTEXT=1 nsenter --target 1 --mount -- /bin/bash -s <<< "$payload" 2>&1)"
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

require_command lspci
load_recent_kernel_logs || command_failed "$KERNEL_LOG_ERROR"
headers="$(grep -Ei 'PCIe Bus Error:[[:space:]]*severity=(Corrected|Uncorrected|Fatal)' <<< "$KERNEL_LOGS" || true)"
all_pcie="$(grep -Ei 'PCIe Bus Error' <<< "$KERNEL_LOGS" || true)"
[ -n "$all_pcie" ] || ok "最近 1800 秒未发现 PCIe Bus Error"
[ -n "$headers" ] || command_failed "发现 PCIe Bus Error，但无法解析严重级别：$(single_line "$all_pcie")"
[ "$(wc -l <<< "$headers" | tr -d '[:space:]')" -eq "$(wc -l <<< "$all_pcie" | tr -d '[:space:]')" ] || command_failed "部分 PCIe Bus Error 无法关联严重级别：$(single_line "$all_pcie")"
events=(); errors=()
while IFS= read -r line; do
    severity="$(sed -nE 's/.*severity=(Corrected|Uncorrected|Fatal).*/\1/ip' <<< "$line")"
    bdf="$(grep -Eo '([0-9a-fA-F]{4}:)?[0-9a-fA-F]{2}:[0-9a-fA-F]{2}\.[0-7]' <<< "$line" | tail -n1)"
    [ -n "$severity" ] && [ -n "$bdf" ] || { errors+=("无法关联严重级别/BDF：$(single_line "$line")"); continue; }
    [[ "$bdf" == ????\:* ]] || bdf="0000:${bdf}"
    device="$(LC_ALL=C lspci -s "$bdf" 2>/dev/null)"; [ -n "$device" ] || device="未知设备"
    stamp="$(grep -Eo '^\[[^]]+\]' <<< "$line" | head -n1)"
    record="${stamp:-未知时间}|${bdf}|${severity}|${device}|$(single_line "$line")"
    seen=0; for old in "${events[@]}"; do [ "$old" = "$record" ] && seen=1; done; [ "$seen" -eq 1 ] || events+=("$record")
done <<< "$headers"
[ "${#errors[@]}" -eq 0 ] || command_failed "$(join_reasons "${errors[@]}")"
fail "最近 1800 秒发现 ${#events[@]} 个 PCIe AER 事件：$(join_reasons "${events[@]}")"
