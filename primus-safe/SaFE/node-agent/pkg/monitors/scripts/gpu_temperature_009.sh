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
threshold="${GPU_TEMPERATURE_THRESHOLD_C:-80}"
[[ "$threshold" =~ ^[0-9]+([.][0-9]+)?$ ]] || command_failed "GPU_TEMPERATURE_THRESHOLD_C 必须是正数"
output="$(LC_ALL=C "$HY_SMI" --showtemp 2>&1)"; status=$?
[ "$status" -eq 0 ] || command_failed "hy-smi --showtemp 执行失败：$(single_line "$output")"
id_output="$(LC_ALL=C "$HY_SMI" --showid 2>&1)"; status=$?
[ "$status" -eq 0 ] || command_failed "hy-smi --showid 执行失败：$(single_line "$id_output")"
expected_cards="$(grep -Eo 'HCU\[[0-9]+\]' <<< "$id_output" | sort -u)"
[ -n "$expected_cards" ] || command_failed "hy-smi --showid 未返回任何 HCU"
summary="$(awk -v limit="$threshold" '
    /HCU\[[0-9]+\]/ {card=$0; sub(/^.*HCU\[/,"",card); sub(/\].*$/,"",card)}
    tolower($0) ~ /temp/ {line=$0; gsub(/[^0-9.]+/," ",line); n=split(line,a,/ +/); value=""; for(i=1;i<=n;i++) if(a[i]~/^[0-9]+([.][0-9]+)?$/) value=a[i]; if(card!=""&&value!=""){sensors++; cards[card]=1; if(value+0>=limit+0){bad++; printf "BAD\tHCU[%s]=%sC\n",card,value}else printf "OK\tHCU[%s]=%sC\n",card,value}}
    END{for(card in cards){card_count++;printf "CARD\tHCU[%s]\n",card}printf "COUNT\t%d\t%d\t%d\n",card_count,sensors,bad}
' <<< "$output")" || command_failed "解析 HCU 温度失败"
card_count="$(awk -F '\t' '$1=="COUNT"{print $2}' <<< "$summary")"; sensor_count="$(awk -F '\t' '$1=="COUNT"{print $3}' <<< "$summary")"; bad="$(awk -F '\t' '$1=="COUNT"{print $4}' <<< "$summary")"
[[ "$card_count$sensor_count$bad" =~ ^[0-9]+$ ]] && [ "$card_count" -gt 0 ] && [ "$sensor_count" -gt 0 ] || command_failed "温度输出缺少可解析记录"
temperature_cards="$(awk -F '\t' '$1=="CARD"{print $2}' <<< "$summary" | sort -u)"
[ "$temperature_cards" = "$expected_cards" ] || command_failed "温度记录中的 HCU 集合与 hy-smi --showid 不一致"
details="$(awk -F '\t' '$1=="BAD"{print $2}' <<< "$summary" | paste -sd '；' -)"
[ "$bad" -eq 0 ] || fail "${bad} 个温度传感器达到或超过 ${threshold}C：${details}"
ok "已检查 ${card_count} 张 HCU 的 ${sensor_count} 个温度传感器，均低于 ${threshold}C"
