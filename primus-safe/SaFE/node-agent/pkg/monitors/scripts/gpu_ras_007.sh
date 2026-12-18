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

require_command awk; require_command sleep; require_command sort; require_command cut; require_command sed
sample_seconds="${GPU_ERROR_SAMPLE_SECONDS:-5}"
[[ "$sample_seconds" =~ ^[1-9][0-9]*$ ]] && [ "$sample_seconds" -le 60 ] || command_failed "GPU_ERROR_SAMPLE_SECONDS 必须是 1 到 60 的整数"
id_output="$(LC_ALL=C "$HY_SMI" --showid 2>&1)"; id_rc=$?
[ "$id_rc" -eq 0 ] || command_failed "hy-smi --showid 执行失败：$(single_line "$id_output")"
expected_cards="$(awk '/HCU\[[0-9]+\]/{v=$0;sub(/^.*HCU\[/,"",v);sub(/\].*$/,"",v);if(v~/^[0-9]+$/)seen[v]=1}END{for(v in seen)print v}' <<< "$id_output" | sort -n)"
[ -n "$expected_cards" ] || command_failed "hy-smi --showid 未返回可解析的 HCU 集合"
snapshot() {
    local output
    output="$(LC_ALL=C "$HY_SMI" --showrasinfo all 2>&1)" || return 1
    awk '
        /HCU\[[0-9]+\]/ {
            line=tolower($0)
            if (line !~ /block[[:space:]]+[[:alnum:]_-]+[[:space:]]+is:[[:space:]]+enabled/) next
            card=$0; sub(/^.*HCU\[/,"",card); sub(/\].*$/,"",card)
            block=line; sub(/^.*block[[:space:]]+/,"",block); sub(/[[:space:]]+is:.*$/,"",block)
            if (card !~ /^[0-9]+$/ || block !~ /^[[:alnum:]_-]+$/ || line !~ /\(ue:[[:space:]]*[0-9]+,[[:space:]]*ce:[[:space:]]*[0-9]+\)/) { bad=1; next }
            values=line; sub(/^.*\(ue:[[:space:]]*/,"",values)
            ue=values; sub(/,.*/,"",ue); gsub(/[[:space:]]/,"",ue)
            ce=values; sub(/^.*ce:[[:space:]]*/,"",ce); sub(/\).*/,"",ce); gsub(/[[:space:]]/,"",ce)
            key=card "/" block
            if (seen[key]++ || ue !~ /^[0-9]+$/ || ce !~ /^[0-9]+$/) { bad=1; next }
            print key "\t" ue "\t" ce
            count++
        }
        END { if (bad || count==0) exit 2 }
    ' <<< "$output" | sort -t $'\t' -k1,1
}
before="$(snapshot)" || command_failed "首次 hy-smi --showrasinfo all 执行或逐 Block 解析失败"
[ -n "$before" ] || command_failed "首次 RAS 输出缺少逐卡、逐 Block 的 UE/CE 字段"
before_cards="$(cut -f1 <<< "$before" | sed 's#/.*##' | sort -n -u)"
[ "$before_cards" = "$expected_cards" ] || command_failed "首次 RAS 输出未覆盖全部 HCU；期望=$(single_line "$expected_cards")，实际=$(single_line "$before_cards")"
sleep "$sample_seconds"
after="$(snapshot)" || command_failed "第二次 hy-smi --showrasinfo all 执行或逐 Block 解析失败"
[ -n "$after" ] || command_failed "第二次 RAS 输出缺少逐卡、逐 Block 的 UE/CE 字段"
[ "$(cut -f1 <<< "$before")" = "$(cut -f1 <<< "$after")" ] || command_failed "RAS 采样期间 HCU、Block 或字段集合发生变化"
failures=(); history=(); declare -A ue_totals=(); declare -A ce_totals=()
while IFS=$'\t' read -r key ue1 ce1; do
    line="$(awk -F '\t' -v c="$key" '$1==c{print;found++} END{exit(found!=1)}' <<< "$after")" || command_failed "${key} 第二次 RAS 记录缺失或重复"
    IFS=$'\t' read -r _ ue2 ce2 <<< "$line"
    [[ "$ue1$ce1$ue2$ce2" =~ ^[0-9]+$ ]] || command_failed "${key} RAS 字段无法解析"
    [ "$ue2" -ge "$ue1" ] || command_failed "${key} RAS UE 计数下降/重置 ${ue1}->${ue2}"
    [ "$ce2" -ge "$ce1" ] || command_failed "${key} RAS CE 计数下降/重置 ${ce1}->${ce2}"
    [ "$ue1" -eq 0 ] && [ "$ue2" -eq 0 ] || failures+=("${key} RAS UE=${ue1}->${ue2}")
    [ "$ce2" -eq "$ce1" ] || failures+=("${key} RAS CE 增长 ${ce1}->${ce2}")
    card="${key%%/*}"
    ue_totals["$card"]=$(( ${ue_totals["$card"]:-0} + ue2 ))
    ce_totals["$card"]=$(( ${ce_totals["$card"]:-0} + ce2 ))
done <<< "$before"
while IFS= read -r card; do history+=("HCU[${card}] UE=${ue_totals[$card]:-0},CE=${ce_totals[$card]:-0}"); done <<< "$expected_cards"
[ "${#failures[@]}" -eq 0 ] || fail "$(join_reasons "${failures[@]}")"
ok "已检查 ${#history[@]} 张 HCU 的全部 RAS Block；${sample_seconds} 秒内 RAS CE 未增长且 UE 为 0；历史值：$(join_reasons "${history[@]}")"
