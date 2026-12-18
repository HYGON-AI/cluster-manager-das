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
include_nhc=false
if [[ $# == 1 && "$1" == --include-nhc ]]; then
    include_nhc=true
elif [[ $# != 0 ]]; then
    command_failed '用法：run_all.sh [--include-nhc]'
fi

require_command timeout
require_command sort
require_command cut
timeout_seconds="${CHECK_TIMEOUT_SECONDS:-300}"
[[ "$timeout_seconds" =~ ^[1-9][0-9]*$ ]] && [ "$timeout_seconds" -le 86400 ] || command_failed "CHECK_TIMEOUT_SECONDS 必须是 1 到 86400 的整数"
script_dir="$(cd -- "$(dirname -- "$0")" && pwd -P)" || command_failed "无法确定脚本目录"
shopt -s nullglob
candidates=(
    "$script_dir"/gpu_*_[0-9][0-9][0-9].sh
    "$script_dir"/net_*_[0-9][0-9][0-9].sh
    "$script_dir"/sys_*_[0-9][0-9][0-9].sh
    "$script_dir"/disk_*_[0-9][0-9][0-9].sh
)
shopt -u nullglob
[ "${#candidates[@]}" -gt 0 ] || command_failed "脚本目录中未发现编号检测脚本"
mapfile -t checks < <(
    for candidate in "${candidates[@]}"; do
        name="${candidate##*/}"; id="${name%.sh}"; id="${id##*_}"
        [[ "$id" =~ ^[0-9]{3}$ ]] || continue
        [[ "$id" != 211 || "$include_nhc" == true ]] || continue
        printf '%s\t%s\n' "$id" "$candidate"
    done | LC_ALL=C sort -n -k1,1 | cut -f2-
)
total=${#checks[@]}; passed=0; failed=0; command_errors=0
passed_names=(); failed_names=(); command_error_names=()
printf '开始串行执行 %d 个检测脚本，每项超时 %s 秒。\n' "$total" "$timeout_seconds"
index=0
for check in "${checks[@]}"; do
    index=$((index + 1)); name="${check##*/}"
    printf '[%d/%d] %s\n' "$index" "$total" "$name"
    check_timeout=$timeout_seconds
    if [[ "$name" == sys_run_nhc_211.sh ]]; then
        check_timeout=${CHECK_TIMEOUT_SECONDS:-330}
    fi
    output="$(LC_ALL=C timeout --signal=TERM --kill-after=10s "${check_timeout}s" bash "$check" 2>&1)"; status=$?
    [ -n "$output" ] && sed 's/^/  /' <<< "$output"
    last_line="${output##*$'\n'}"
    case "$status" in
        0)
            if [[ "$last_line" == '0，检查通过：'* ]]; then passed=$((passed + 1)); passed_names+=("$name"); else command_errors=$((command_errors + 1)); command_error_names+=("${name}(退出0但结果格式错误)"); fi ;;
        1)
            if [[ "$last_line" == '1，检查失败，具体原因：'* ]]; then failed=$((failed + 1)); failed_names+=("$name"); else command_errors=$((command_errors + 1)); command_error_names+=("${name}(退出1但结果格式错误)"); fi ;;
        2) command_errors=$((command_errors + 1)); command_error_names+=("$name") ;;
        3)
            if [[ "$name" != sys_run_nhc_211.sh || "$last_line" != '3，NHC 故障全部被过滤' ]]; then
                command_errors=$((command_errors + 1)); command_error_names+=("$name")
            fi ;;
        124|137) command_errors=$((command_errors + 1)); command_error_names+=("${name}(超时)"); printf '  2，命令执行失败，具体原因：执行超过 %s 秒\n' "$check_timeout" ;;
        *)
            if [ "$status" -gt 128 ]; then reason="被信号终止，退出码 ${status}"; else reason="异常退出码 ${status}"; fi
            command_errors=$((command_errors + 1)); command_error_names+=("${name}(${reason})")
            printf '  2，命令执行失败，具体原因：%s\n' "$reason" ;;
    esac
done
list_or_none() {
    if [ "$#" -eq 0 ]; then
        printf '无'
        return
    fi
    local first=1 item
    for item in "$@"; do
        if [ "$first" -eq 0 ]; then
            printf '、'
        fi
        printf '%s' "$item"
        first=0
    done
}
printf '汇总：总数=%d，通过=%d，检查失败=%d，命令执行失败=%d\n' "$total" "$passed" "$failed" "$command_errors"
printf '通过脚本：%s\n' "$(list_or_none "${passed_names[@]}")"
printf '检查失败脚本：%s\n' "$(list_or_none "${failed_names[@]}")"
printf '命令执行失败脚本：%s\n' "$(list_or_none "${command_error_names[@]}")"
if [ "$command_errors" -gt 0 ]; then command_failed "完整检查结束：存在 ${command_errors} 项命令执行失败"; fi
if [ "$failed" -gt 0 ]; then fail "完整检查结束：存在 ${failed} 项检查失败"; fi
ok "完整检查结束：${total} 项全部通过或不适用并已跳过"
