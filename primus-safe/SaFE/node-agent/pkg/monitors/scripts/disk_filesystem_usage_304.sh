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
    [ -r /proc/1/ns/mnt ] || command_failed "无法访问宿主机 PID 1 mount namespace"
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

require_command df
require_command awk

df_output="$(LC_ALL=C df -lhP 2>&1)"
status=$?
[ "$status" -eq 0 ] || command_failed "df -lh 执行失败（退出码 ${status}）：$(single_line "$df_output")"
[ -n "$df_output" ] || command_failed "df -lh 未返回任何内容"

header="${df_output%%$'\n'*}"
[ "$header" != "$df_output" ] || command_failed "df -lh 未返回文件系统数据：$(single_line "$df_output")"
[[ "$header" == *"Use%"* && "$header" == *"Mounted on"* ]] || command_failed "df -lh 表头无法可靠解析：$(single_line "$header")"
body="${df_output#*$'\n'}"

failures=()
reports=()
checked=0
while IFS= read -r line; do
    [ -n "$line" ] || continue
    fields="$(LC_ALL=C awk 'NF < 6 { exit 2 } { print $(NF-1) "\t" $NF }' <<< "$line")"
    status=$?
    [ "$status" -eq 0 ] && [ -n "$fields" ] || command_failed "df -lh 数据行无法可靠解析：$(single_line "$line")"
    IFS=$'\t' read -r percent mount_point extra <<< "$fields"
    [ -n "$percent" ] && [ -n "$mount_point" ] && [ -z "$extra" ] || command_failed "df -lh 容量字段无法可靠解析：$(single_line "$line")"
    [[ "$percent" =~ ^[0-9]+%$ ]] || command_failed "df -lh 使用率字段无法解析：$(single_line "$line")"
    usage="${percent%%%}"
    [ "$usage" -ge 0 ] && [ "$usage" -le 100 ] || command_failed "df -lh 使用率超出有效范围：$(single_line "$line")"
    checked=$((checked + 1))
    reports+=("${mount_point}=${usage}%")
    if [ "$usage" -ge 90 ]; then
        failures+=("${mount_point}=${usage}%")
    fi
done <<< "$body"

[ "$checked" -gt 0 ] || command_failed "df -lh 未发现可检查的文件系统"
[ "${#failures[@]}" -eq 0 ] || fail "df -lh 检出的文件系统已用容量达到 90%：$(join_reasons "${failures[@]}")"
ok "df -lh 检出的 ${checked} 个文件系统已用容量均低于 90%：$(join_reasons "${reports[@]}")"
