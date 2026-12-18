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

[ -r /proc/cmdline ] || command_failed "宿主机 /proc/cmdline 不可读"
cmdline="$(cat /proc/cmdline 2>&1)" || command_failed "读取 /proc/cmdline 失败：$(single_line "$cmdline")"
[[ " $cmdline " == *" iommu=off "* ]] && fail "内核启动参数包含 iommu=off"
pattern='iommu:.*Default domain type:[[:space:]]*Passthrough'
journal_logs=""
journal_rc=127
if command -v journalctl >/dev/null 2>&1; then
    journal_logs="$(LC_ALL=C journalctl -k -b --no-pager 2>&1)"
    journal_rc=$?
    if [ "$journal_rc" -eq 0 ] && grep -Eiq "$pattern" <<< "$journal_logs"; then
        ok "IOMMU 当前启动使用 Passthrough（来源 journalctl）；cmdline=$(single_line "$cmdline")"
    fi
fi

# A successful but incomplete journal can legitimately contain no early-boot
# IOMMU line.  In that case dmesg is the required second source, not merely a
# fallback for a non-zero journalctl exit status.
require_command dmesg
dmesg_logs="$(LC_ALL=C dmesg 2>&1)"
dmesg_rc=$?
[ "$dmesg_rc" -eq 0 ] || command_failed "journalctl 未命中且无法读取 dmesg：$(single_line "$dmesg_logs")"
[ -n "$dmesg_logs" ] || command_failed "journalctl 未命中且 dmesg 为空"
if grep -Eiq "$pattern" <<< "$dmesg_logs"; then
    ok "IOMMU 当前启动使用 Passthrough（来源 dmesg）；cmdline=$(single_line "$cmdline")"
fi
fail "journalctl 与 dmesg 均未包含 IOMMU Default domain type: Passthrough"
