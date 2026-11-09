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
    output="$(PRIMUS_SAFE_HOST_CONTEXT=1 nsenter --target 1 --mount --pid --net -- /bin/bash -s <<< "$payload" 2>&1)"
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

used=0
target="$(readlink -f /etc/resolv.conf 2>/dev/null)" || target=""
[[ "$target" == /run/systemd/resolve/* || "$target" == /run/systemd/resolve ]] && used=1
if command -v systemctl >/dev/null 2>&1; then
    enabled="$(systemctl is-enabled systemd-resolved 2>&1)"; rc=$?
    [ "$rc" -eq 0 ] && used=1
fi
[ "$used" -eq 1 ] || ok "宿主机未使用 systemd-resolved，不适用，已跳过"
require_command systemctl
active="$(systemctl is-active systemd-resolved 2>&1)"; rc=$?
[ "$rc" -eq 0 ] && [ "$active" = active ] || fail "systemd-resolved 已被使用但状态为 ${active:-unknown}"
if command -v resolvectl >/dev/null 2>&1; then
    status="$(resolvectl status 2>&1)"; rc=$?
    [ "$rc" -eq 0 ] || command_failed "resolvectl status 执行失败：$(single_line "$status")"
fi
ok "systemd-resolved 正在使用且服务 active"
