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
require_command df
require_command timeout
threshold="${STORAGE_INODE_THRESHOLD_PERCENT:-90}"
[[ "$threshold" =~ ^[0-9]+$ ]] && [ "$threshold" -ge 1 ] && [ "$threshold" -le 100 ] || command_failed "STORAGE_INODE_THRESHOLD_PERCENT 必须是 1 到 100 的整数"
mount_output="$(LC_ALL=C findmnt -rn -o TARGET,FSTYPE 2>&1)" || command_failed "findmnt 查询宿主机挂载表失败：$(single_line "$mount_output")"
[ -n "$mount_output" ] || command_failed "findmnt 未返回任何挂载点"
failures=(); fixed=(); unlimited=(); checked=0
while read -r encoded_target fstype extra; do
    [ -n "$encoded_target" ] && [ -n "$fstype" ] && [ -z "$extra" ] || command_failed "findmnt 输出字段无法可靠解析：${encoded_target} ${fstype} ${extra}"
    case "$fstype" in
        proc|sysfs|devtmpfs|devpts|tmpfs|cgroup|cgroup2|securityfs|pstore|debugfs|tracefs|configfs|mqueue|hugetlbfs|rpc_pipefs|nsfs|fusectl|bpf|efivarfs|binfmt_misc|overlay|squashfs|autofs) continue ;;
    esac
    target="$(printf '%b' "${encoded_target//\\x/\\x}")"
    data="$(LC_ALL=C timeout 15s df -Pi -- "$target" 2>&1)"; status=$?
    [ "$status" -eq 0 ] || command_failed "df -i 查询 ${target} 失败（退出码 ${status}）：$(single_line "$data")"
    fields="$(awk 'NR>1{line=$0} END{n=split(line,a,/[[:space:]]+/);if(n<6)exit 2;print a[n-4],a[n-3],a[n-2],a[n-1]}' <<< "$data")" || command_failed "df -i 无法解析 ${target}：$(single_line "$data")"
    read -r total used available percent extra_field <<< "$fields"
    [ -z "$extra_field" ] || command_failed "${target} inode 字段无法可靠解析：${fields}"
    checked=$((checked + 1))
    if [ "$total" = "0" ] && [ "$used" = "0" ] && [ "$available" = "0" ] && [ "$percent" = "-" ]; then
        unlimited+=("${target}=无固定 inode 上限"); continue
    fi
    if [ "$total" = "-" ] || [ "$percent" = "-" ]; then
        [ "$total" = "-" ] && [ "$used" = "-" ] && [ "$available" = "-" ] && [ "$percent" = "-" ] || command_failed "${target} inode 不适用字段互相矛盾：${fields}"
        unlimited+=("${target}=无固定 inode 上限"); continue
    fi
    [[ "$total" =~ ^[0-9]+$ && "$used" =~ ^[0-9]+$ && "$available" =~ ^[0-9]+$ && "$percent" =~ ^[0-9]+%$ ]] || command_failed "${target} inode 字段无法解析：${fields}"
    pct="${percent%%%}"
    if [ "$total" -eq 0 ]; then
        [ "$used" -eq 0 ] && [ "$available" -eq 0 ] || command_failed "${target} inode 总量为 0，但已用/可用不为 0：${fields}"
        unlimited+=("${target}=无固定 inode 上限"); continue
    fi
    [ $((used + available)) -le "$total" ] || command_failed "${target} inode 字段互相矛盾：${fields}"
    fixed+=("${target}=${pct}%")
    [ "$pct" -lt "$threshold" ] || failures+=("${target}=${pct}%")
done <<< "$mount_output"
[ "$checked" -gt 0 ] || command_failed "未发现可检查的真实文件系统"
[ "${#failures[@]}" -eq 0 ] || fail "inode 使用率达到 ${threshold}%：$(join_reasons "${failures[@]}")；无固定上限：$(join_reasons "${unlimited[@]}")"
ok "已遍历 ${checked} 个文件系统；固定 inode 使用率均低于 ${threshold}%：$(join_reasons "${fixed[@]}")；无固定 inode 上限：$(join_reasons "${unlimited[@]}")"
