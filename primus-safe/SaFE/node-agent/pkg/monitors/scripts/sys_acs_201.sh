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

require_command lspci
output="$(LC_ALL=C lspci -vvv 2>&1)"; rc=$?
[ "$rc" -eq 0 ] || command_failed "lspci -vvv 执行失败：$(single_line "$output")"
[ -n "$output" ] || command_failed "lspci -vvv 输出为空"
access_errors="$(grep -Ei '(<access denied>|permission denied|cannot access|failed to (read|open)|unable to (read|access))' <<< "$output" || true)"
[ -z "$access_errors" ] || command_failed "lspci -vvv 未能可靠读取全部 PCIe 配置空间：$(single_line "$access_errors")"
matches="$(grep -E 'ACSCtl:.*SrcValid\+' <<< "$output" || true)"
[ -z "$matches" ] || fail "整机 PCIe 设备存在 ACSCtl SrcValid+：$(single_line "$matches")"
devices="$(grep -Ec '^[0-9a-fA-F]{2}:[0-9a-fA-F]{2}\.[0-7]' <<< "$output" || true)"
[ "$devices" -gt 0 ] || command_failed "无法从 lspci 输出解析设备"
ok "已扫描 ${devices} 个 PCIe 设备，未发现 ACSCtl SrcValid+"
