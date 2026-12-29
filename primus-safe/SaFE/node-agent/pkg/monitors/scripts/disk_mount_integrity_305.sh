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
require_command awk
require_command readlink
[ -r /etc/fstab ] || command_failed "宿主机 /etc/fstab 缺失或不可读"
awk 'BEGIN{bad=0} /^[[:space:]]*($|#)/{next} {line=$0;sub(/[[:space:]]+#.*$/,"",line);n=split(line,a,/[[:space:]]+/);if(n<4)bad=1} END{exit bad}' /etc/fstab || command_failed "宿主机 /etc/fstab 存在无法可靠解析的记录"
root="$(LC_ALL=C findmnt -rn --mountpoint / -o SOURCE,FSTYPE,OPTIONS 2>&1)" || command_failed "无法读取宿主机根文件系统挂载状态：$(single_line "$root")"
[ -n "$root" ] || command_failed "宿主机根文件系统 / 不存在或状态为空"
fstab_entries="$(LC_ALL=C findmnt --fstab --evaluate --raw --noheadings -o TARGET,SOURCE,FSTYPE,OPTIONS 2>&1)"; status=$?
if [ "$status" -ne 0 ]; then
    noncomment="$(awk '!/^[[:space:]]*($|#)/{print}' /etc/fstab)"
    [ -z "$noncomment" ] || command_failed "findmnt 无法解析 /etc/fstab：$(single_line "$fstab_entries")"
    fstab_entries=""
fi
failures=(); checked=0
while read -r encoded_target expected_source expected_type expected_options extra; do
    [ -n "$encoded_target" ] || continue
    [ -n "$expected_source" ] && [ -n "$expected_type" ] && [ -n "$expected_options" ] && [ -z "$extra" ] || command_failed "fstab 字段无法可靠解析：${encoded_target} ${expected_source} ${expected_type} ${expected_options} ${extra}"
    case "$expected_type" in swap|proc|sysfs|devtmpfs|devpts|tmpfs|cgroup|cgroup2|securityfs|pstore|debugfs|tracefs|configfs|mqueue|hugetlbfs|rpc_pipefs|nsfs|fusectl|bpf|efivarfs|binfmt_misc|autofs) continue ;; esac
    target="$(printf '%b' "${encoded_target//\\x/\\x}")"
    optional=0; case ",${expected_options}," in *,noauto,*|*,x-systemd.automount,*) optional=1 ;; esac
    current="$(LC_ALL=C findmnt -rn --raw --mountpoint "$target" -o SOURCE,FSTYPE,OPTIONS 2>&1)"; current_status=$?
    if [ "$current_status" -ne 0 ] || [ -z "$current" ]; then
        [ "$optional" -eq 1 ] && continue
        failures+=("期望挂载 ${target} 缺失"); continue
    fi
    read -r actual_source actual_type actual_options current_extra <<< "$current"
    [ -z "$current_extra" ] || command_failed "${target} 当前挂载字段无法可靠解析：$(single_line "$current")"
    checked=$((checked + 1))
    compare_expected="$expected_source"
    compare_actual="$actual_source"
    if [[ "$expected_source" == /dev/* && "$actual_source" == /dev/* ]]; then
        compare_expected="$(readlink -f -- "$expected_source" 2>&1)"; resolve_status=$?
        [ "$resolve_status" -eq 0 ] && [ -n "$compare_expected" ] || command_failed "无法规范化 ${target} 的期望挂载源 ${expected_source}：$(single_line "$compare_expected")"
        compare_actual="$(readlink -f -- "$actual_source" 2>&1)"; resolve_status=$?
        [ "$resolve_status" -eq 0 ] && [ -n "$compare_actual" ] || command_failed "无法规范化 ${target} 的实际挂载源 ${actual_source}：$(single_line "$compare_actual")"
    fi
    [ "$compare_expected" = "$compare_actual" ] || failures+=("${target} 挂载源期望=${expected_source},实际=${actual_source}")
    [ "$expected_type" = "auto" ] || [ "$expected_type" = "$actual_type" ] || failures+=("${target} 类型期望=${expected_type},实际=${actual_type}")
    case ",${expected_options}," in
        *,ro,*) case ",${actual_options}," in *,ro,*) : ;; *) failures+=("${target} 期望只读但实际不是只读") ;; esac ;;
        *) case ",${actual_options}," in *,ro,*) failures+=("${target} 原本应为读写但实际变为只读") ;; esac ;;
    esac
done <<< "$fstab_entries"
[ "${#failures[@]}" -eq 0 ] || fail "挂载完整性异常：$(join_reasons "${failures[@]}")"
ok "宿主机根文件系统状态可读，且 ${checked} 个 fstab 期望挂载均一致；noauto、swap、伪文件系统及未触发 automount 已跳过"
