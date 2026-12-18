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

require_command findmnt
require_command timeout
require_command stat
mount_output="$(LC_ALL=C findmnt -rn -o TARGET,FSTYPE,OPTIONS 2>&1)" || command_failed "findmnt 查询远程存储失败：$(single_line "$mount_output")"
remote=()
while read -r encoded_target fstype options extra; do
    [ -n "$encoded_target" ] || continue
    [ -n "$fstype" ] && [ -n "$options" ] && [ -z "$extra" ] || command_failed "findmnt 输出字段无法可靠解析：${encoded_target} ${fstype} ${options} ${extra}"
    case "$fstype" in nfs|nfs4|cifs|ceph|lustre|wekafs|fuse.weka|glusterfs|fuse.sshfs|beegfs|gpfs) remote+=("$encoded_target") ;; *) case ",$options," in *,_netdev,*) remote+=("$encoded_target") ;; esac ;; esac
done <<< "$mount_output"
[ "${#remote[@]}" -gt 0 ] || ok "本节点未发现远程存储挂载，不适用，已跳过"
failures=(); reports=()
for encoded_target in "${remote[@]}"; do
    target="$(printf '%b' "${encoded_target//\\x/\\x}")"
    output="$(LC_ALL=C timeout 15s stat -L -- "$target" 2>&1)"; status=$?
    if [ "$status" -eq 124 ] || [ "$status" -eq 137 ]; then failures+=("${target} 访问超时"); continue; fi
    if [ "$status" -ne 0 ]; then
        if grep -Eqi 'permission denied|operation not permitted' <<< "$output"; then command_failed "访问 ${target} 权限不足：$(single_line "$output")"; fi
        failures+=("${target} 无法访问：$(single_line "$output")"); continue
    fi
    reports+=("${target}=可访问")
done
[ "${#failures[@]}" -eq 0 ] || fail "远程存储访问异常：$(join_reasons "${failures[@]}")"
ok "全部 ${#remote[@]} 个远程存储挂载均可访问：$(join_reasons "${reports[@]}")"
