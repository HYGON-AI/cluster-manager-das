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
    output="$(PRIMUS_SAFE_HOST_CONTEXT=1 nsenter --target 1 --mount --pid -- /bin/bash -s <<< "$payload" 2>&1)"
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

require_command findmnt
require_command ps
mounts="$(LC_ALL=C findmnt -rn -o SOURCE,FSTYPE,TARGET 2>&1)" || command_failed "findmnt 执行失败：$(single_line "$mounts")"
if ! grep -Eqi '(^|[[:space:]])(wekafs|fuse\.weka)([[:space:]]|$)|weka' <<< "$mounts" && ! grep -Eqi '(^|[[:space:]])weka' /proc/modules 2>/dev/null; then
    ok "本节点未发现 Weka 文件系统，不适用，已跳过"
fi
processes="$(LC_ALL=C ps -e -o pid=,stat=,comm=,args= 2>&1)" || command_failed "ps 查询进程状态失败：$(single_line "$processes")"
d_state="$(awk '$2 ~ /^D/ {print}' <<< "$processes")"
[ -n "$d_state" ] || ok "已发现 Weka，当前没有 D 状态进程"
weka_blocked=()
while read -r pid _; do
    [ -n "$pid" ] || continue
    [ -r "/proc/${pid}/stack" ] || command_failed "无法读取 D 状态进程 ${pid} 的内核调用栈"
    stack="$(LC_ALL=C sed -n '1,30p' "/proc/${pid}/stack" 2>&1)" || command_failed "读取进程 ${pid} 调用栈失败：$(single_line "$stack")"
    if grep -Eqi 'weka|wekafs' <<< "$stack"; then
        line="$(awk -v p="$pid" '$1==p{print;exit}' <<< "$processes")"
        weka_blocked+=("PID=${pid} ${line}")
    fi
done <<< "$d_state"
[ "${#weka_blocked[@]}" -eq 0 ] || fail "发现 Weka 相关 D 状态进程：$(join_reasons "${weka_blocked[@]}")"
ok "存在 D 状态进程但调用栈均与 Weka 无关"
