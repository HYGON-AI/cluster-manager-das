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
    output="$(PRIMUS_SAFE_HOST_CONTEXT=1 nsenter --target 1 --uts -- /bin/bash -s <<< "$payload" 2>&1)"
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

[ -n "${NODE_NAME:-}" ] || command_failed "NODE_NAME 环境变量缺失"
require_command hostname
host_name="$(hostname 2>&1)"; rc=$?
[ "$rc" -eq 0 ] && [ -n "${host_name//[[:space:]]/}" ] || command_failed "宿主机 hostname 为空或执行失败"
normalize() { local v="${1,,}"; while [[ "$v" == *. ]]; do v="${v%.}"; done; printf '%s' "$v"; }
host_norm="$(normalize "$host_name")"; node_norm="$(normalize "$NODE_NAME")"
[[ "$host_norm" =~ ^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$ ]] || command_failed "宿主机 hostname 格式无法解析：${host_name}"
[[ "$node_norm" =~ ^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$ ]] || command_failed "NODE_NAME 格式无法解析：${NODE_NAME}"
host_short="${host_norm%%.*}"; node_short="${node_norm%%.*}"
if [ "$host_norm" = "$node_norm" ] || { [ "$host_short" = "$node_short" ] && { [[ "$host_norm" == "$node_norm."* ]] || [[ "$node_norm" == "$host_norm."* ]] || [ "$host_short" = "$host_norm" ] || [ "$node_short" = "$node_norm" ]; }; }; then
    ok "宿主机 hostname=${host_name} 与 Kubernetes NODE_NAME=${NODE_NAME} 一致"
fi
fail "宿主机 hostname=${host_name} 与 Kubernetes NODE_NAME=${NODE_NAME} 不对应"
