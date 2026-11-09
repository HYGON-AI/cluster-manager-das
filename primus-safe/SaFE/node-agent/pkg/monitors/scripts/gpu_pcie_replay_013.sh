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

require_command awk; require_command sleep
sample_seconds="${GPU_ERROR_SAMPLE_SECONDS:-5}"
[[ "$sample_seconds" =~ ^[1-9][0-9]*$ ]] && [ "$sample_seconds" -le 60 ] || command_failed "GPU_ERROR_SAMPLE_SECONDS 必须是 1 到 60 的整数"
snapshot() {
    local out
    out="$(LC_ALL=C "$HY_SMI" --showreplaycount 2>&1)" || return 1
    awk '/HCU\[[0-9]+\].*PCIe Replay Count:/ {card=$0; sub(/^.*HCU\[/,"",card); sub(/\].*$/,"",card); value=$0; sub(/^.*PCIe Replay Count:[[:space:]]*/,"",value); sub(/[^0-9].*$/,"",value); if(value~/^[0-9]+$/) print card "\t" value; else exit 2}' <<< "$out" | sort -n
}
before="$(snapshot)" || command_failed "首次 PCIe Replay Count 查询或解析失败"; [ -n "$before" ] || command_failed "未发现 PCIe Replay Count"
sleep "$sample_seconds"
after="$(snapshot)" || command_failed "第二次 PCIe Replay Count 查询或解析失败"
[ "$(cut -f1 <<< "$before")" = "$(cut -f1 <<< "$after")" ] || command_failed "采样期间 HCU 集合发生变化"
failures=(); history=()
while IFS=$'\t' read -r card first; do
    second="$(awk -F '\t' -v c="$card" '$1==c{print $2;found++} END{exit(found!=1)}' <<< "$after")" || command_failed "HCU[${card}] 第二次 Replay 记录缺失"
    [ "$second" -ge "$first" ] || command_failed "HCU[${card}] PCIe Replay Count 下降 ${first}->${second}"
    [ "$second" -eq "$first" ] || failures+=("HCU[${card}] ${first}->${second}")
    history+=("HCU[${card}]=${second}")
done <<< "$before"
[ "${#failures[@]}" -eq 0 ] || fail "PCIe Replay Count 在 ${sample_seconds} 秒内增长：$(join_reasons "${failures[@]}")"
ok "${sample_seconds} 秒内 PCIe Replay Count 无增长；历史值：$(join_reasons "${history[@]}")"
