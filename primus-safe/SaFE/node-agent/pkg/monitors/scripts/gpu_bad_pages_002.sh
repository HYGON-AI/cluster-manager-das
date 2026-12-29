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

require_command awk
failures=(); checked=0
for option in --showunreservablepages --showpagesinfo; do
    output="$(LC_ALL=C "$HY_SMI" "$option" 2>&1)"; status=$?
    [ "$status" -eq 0 ] || command_failed "hy-smi ${option} 执行失败：$(single_line "$output")"
    summary="$(awk '
        BEGIN{records=0;bad=0;malformed=0}
        { line=tolower($0) }
        line ~ /no[[:space:]]+bad[[:space:]]+page/ {records++; next}
        line ~ /current[[:space:]]+reserved[[:space:]]+bad[[:space:]]+page/ {
            value=line; sub(/^.*current[[:space:]]+reserved[[:space:]]+bad[[:space:]]+page[^0-9]*/,"",value)
            if (match(value,/^[0-9]+/)) {records++; if (substr(value,RSTART,RLENGTH)+0>0) bad++} else malformed++
            next
        }
        line ~ /page[[:space:]_-]*address[[:space:]]*:/ || (line ~ /0x[0-9a-f]+/ && line ~ /(reserved|pending|unreservable)/) {records++; bad++}
        END{printf "%d %d %d\n",records,bad,malformed}
    ' <<< "$output")" || command_failed "解析 ${option} 输出失败"
    read -r records bad malformed <<< "$summary"
    [ "$malformed" -eq 0 ] && [ "$records" -gt 0 ] || command_failed "${option} 缺少可可靠解析的坏页字段"
    checked=$((checked+records))
    [ "$bad" -eq 0 ] || failures+=("${option} 检测到 ${bad} 条坏页/不可保留页记录")
done
[ "${#failures[@]}" -eq 0 ] || fail "$(join_reasons "${failures[@]}")"
ok "已检查 ${checked} 条坏页状态记录，未发现坏页或不可保留页"
