#!/bin/bash
set -euo pipefail

command_failed() { printf '2，命令执行失败，具体原因：%s\n' "$*"; exit 2; }

[[ $# == 0 ]] || command_failed 'run_nhc 检测不接受位置参数'
script_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P) || command_failed '无法确定 NHC 脚本目录'
[[ -r "$script_dir/../nhc_result.py" ]] || command_failed '缺少 nhc_result.py'
command -v python3 >/dev/null || command_failed '未找到 python3'
status=0
output=$(python3 "$script_dir/../nhc_result.py" --run 2>&1) || status=$?
[[ "$output" != *$'\n'* && "$output" != *$'\r'* ]] || command_failed 'NHC 解析器未返回单行结果'
case "$status:$output" in
    '0:0，检查通过：run_nhc PASSED'|\
    '1:1，检查失败，具体原因：run_nhc '*|\
    '2:2，命令执行失败，具体原因：'*|\
    '3:3，NHC 故障全部被过滤')
        printf '%s\n' "$output"
        exit "$status"
        ;;
esac
command_failed "NHC 解析器返回异常（退出码 $status）"
