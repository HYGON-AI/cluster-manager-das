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

[ -r /etc/resolv.conf ] || command_failed "宿主机 /etc/resolv.conf 不可读"
output="$(cat /etc/resolv.conf 2>&1)" || command_failed "读取宿主机 /etc/resolv.conf 失败：$(single_line "$output")"
nameservers="$(awk '$1=="nameserver"&&$2!~/^#/{print $2}' <<< "$output")"
[ -n "$nameservers" ] || fail "宿主机 /etc/resolv.conf 没有 nameserver"
bad="$(awk '$1=="nameserver" {v=$2;if(v!~/^[0-9a-fA-F:.]+$/)print v}' <<< "$output")"
[ -z "$bad" ] || command_failed "nameserver 地址格式无法解析：$(single_line "$bad")"
count="$(wc -l <<< "$nameservers" | tr -d '[:space:]')"
ok "宿主机 /etc/resolv.conf 包含 ${count} 个可解析 nameserver：$(single_line "$nameservers")"
