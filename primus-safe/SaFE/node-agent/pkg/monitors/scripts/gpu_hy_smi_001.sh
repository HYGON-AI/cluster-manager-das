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

find_hy_smi() {
    local path
    for path in "$(command -v hy-smi 2>/dev/null)" /usr/local/hyhal/bin/hy-smi /opt/dtk-*/.hyhal/bin/hy-smi /opt/hyhal/bin/hy-smi /opt/dtk/bin/hy-smi /usr/local/bin/hy-smi /usr/bin/hy-smi; do
        [ -n "$path" ] && [ -x "$path" ] && [ ! -d "$path" ] || continue
        HY_SMI="$path"
        return 0
    done
    return 1
}
find_hy_smi || command_failed "宿主机未找到可执行的 hy-smi"

output="$(LC_ALL=C "$HY_SMI" 2>&1)"; status=$?
[ "$status" -eq 0 ] || command_failed "hy-smi 执行失败（退出码 ${status}）：$(single_line "$output")"
[ -n "$output" ] || command_failed "hy-smi 输出为空"
id_output="$(LC_ALL=C "$HY_SMI" --showid 2>&1)"; status=$?
[ "$status" -eq 0 ] || command_failed "hy-smi --showid 执行失败（退出码 ${status}）：$(single_line "$id_output")"
count="$(grep -Eo 'HCU\[[0-9]+\]' <<< "$id_output" | sort -u | wc -l | tr -d '[:space:]')"
[[ "$count" =~ ^[0-9]+$ ]] || command_failed "无法解析 hy-smi HCU 数量"
[ "$count" -gt 0 ] || fail "hy-smi 正常执行，但检测到 HCU 数量为 0"
if grep -Eiq '(unhealthy|failed|fatal|device[[:space:]]+(lost|unavailable)|not[[:space:]]+available)' <<< "$output"; then
    fail "hy-smi 检测到 HCU 异常状态：$(single_line "$(grep -Ei '(unhealthy|failed|fatal|device[[:space:]]+(lost|unavailable)|not[[:space:]]+available)' <<< "$output" | head -n 8)")"
fi
ok "hy-smi 正常，检测到 ${count} 张 HCU"
