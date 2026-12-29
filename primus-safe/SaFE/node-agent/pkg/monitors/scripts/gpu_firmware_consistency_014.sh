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
driver="$(LC_ALL=C "$HY_SMI" --showdriverversion 2>&1)" || command_failed "hy-smi --showdriverversion 执行失败"
vbios="$(LC_ALL=C "$HY_SMI" --showvbios 2>&1)" || command_failed "hy-smi --showvbios 执行失败"
firmware="$(LC_ALL=C "$HY_SMI" --showfwinfo 2>&1)" || command_failed "hy-smi --showfwinfo 执行失败"
driver_version="$(awk -F: 'tolower($1)~/driver version/{v=$2;gsub(/^[[:space:]]+|[[:space:]]+$/,"",v);if(v!=""){print v;c++}} END{exit(c!=1)}' <<< "$driver")" || command_failed "无法唯一解析 Driver Version"
vbios_summary="$(awk '/HCU\[[0-9]+\].*VBIOS version:/ {card=$0;sub(/^.*HCU\[/,"",card);sub(/\].*$/,"",card);v=$0;sub(/^.*VBIOS version:[[:space:]]*/,"",v);if(v==""||seen[card]++)bad++;else{cards++;versions[v]=1;last=v}} END{for(v in versions)u++;printf "%d %d %d %s\n",cards,u,bad,last}' <<< "$vbios")"
read -r cards versions malformed vbios_version <<< "$vbios_summary"
[ "$cards" -gt 0 ] && [ "$malformed" -eq 0 ] || command_failed "VBIOS 记录为空、重复或格式异常"
[ "$versions" -eq 1 ] || fail "${cards} 张 HCU 存在 ${versions} 个不同 VBIOS 版本"
fw_summary="$(awk '/HCU\[[0-9]+\].*Firmware Version:/ {card=$0;sub(/^.*HCU\[/,"",card);sub(/\].*$/,"",card);line=$0;sub(/^.*HCU\[[0-9]+\][[:space:]]*:[[:space:]]*/,"",line);split(line,a,/Firmware Version:/);component=a[1];v=a[2];gsub(/^[[:space:]]+|[[:space:]]+$/,"",component);gsub(/^[[:space:]]+|[[:space:]]+$/,"",v);if(component==""||v==""||seen[card,component]++)bad++;else{cards[card]=1;components[component]=1;versions[component,v]=1;cc[component]++}} END{for(c in cards)nc++;for(x in components){ncomp++;u=0;for(k in versions)if(index(k,x SUBSEP)==1)u++;if(u!=1)inconsistent++;if(cc[x]!=nc)incomplete++}printf "%d %d %d %d %d\n",nc,ncomp,inconsistent,incomplete,bad}' <<< "$firmware")"
read -r fw_cards components inconsistent incomplete malformed <<< "$fw_summary"
[ "$fw_cards" -eq "$cards" ] && [ "$components" -gt 0 ] && [ "$malformed" -eq 0 ] && [ "$incomplete" -eq 0 ] || command_failed "固件记录不完整或格式异常"
[ "$inconsistent" -eq 0 ] || fail "${inconsistent} 个固件组件在不同 HCU 上版本不一致"
ok "${cards} 张 HCU 的 VBIOS=${vbios_version} 及 ${components} 类固件版本一致，Driver=${driver_version}"
