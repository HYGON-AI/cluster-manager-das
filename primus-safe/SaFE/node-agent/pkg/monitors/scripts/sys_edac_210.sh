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

root=/sys/devices/system/edac/mc
[ -d "$root" ] || ok "宿主机未暴露 EDAC，不适用，已跳过"
files=(); for path in "$root"/mc*/ce_count "$root"/mc*/ue_count; do [ -e "$path" ] && files+=("$path"); done
[ "${#files[@]}" -gt 0 ] || ok "EDAC 目录存在但未暴露内存控制器计数，不适用，已跳过"
declare -A ce ue; errors=(); failures=(); reports=()
for path in "${files[@]}"; do [ -r "$path" ] || { errors+=("${path} 不可读"); continue; }; value="$(cat "$path" 2>/dev/null)"; [[ "$value" =~ ^[0-9]+$ ]] || { errors+=("${path}=${value} 无法解析"); continue; }; mc="$(basename "$(dirname "$path")")"; case "${path##*/}" in ce_count) ce["$mc"]="$value";; ue_count) ue["$mc"]="$value";; esac; done
for mc in "${!ce[@]}"; do [ -n "${ue[$mc]+x}" ] || errors+=("${mc} 缺少 ue_count"); done; for mc in "${!ue[@]}"; do [ -n "${ce[$mc]+x}" ] || errors+=("${mc} 缺少 ce_count"); done
for mc in "${!ce[@]}"; do [ "${ce[$mc]}" -eq 0 ] || failures+=("${mc} CE=${ce[$mc]}"); [ "${ue[$mc]}" -eq 0 ] || failures+=("${mc} UE=${ue[$mc]}"); reports+=("${mc}:CE=${ce[$mc]},UE=${ue[$mc]}"); done
[ "${#errors[@]}" -eq 0 ] || command_failed "$(join_reasons "${errors[@]}")${failures[*]:+；同时异常：$(join_reasons "${failures[@]}")}"
[ "${#failures[@]}" -eq 0 ] || fail "EDAC CE/UE 非零：$(join_reasons "${failures[@]}")"
ok "全部 EDAC 内存控制器 CE/UE 为 0：$(join_reasons "${reports[@]}")"
