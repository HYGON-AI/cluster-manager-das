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

require_command awk; require_command grep; require_command sort; require_command sleep
sample_seconds="${GPU_ERROR_SAMPLE_SECONDS:-5}"
[[ "$sample_seconds" =~ ^[1-9][0-9]*$ ]] && [ "$sample_seconds" -le 60 ] || command_failed "GPU_ERROR_SAMPLE_SECONDS 必须是 1 到 60 的整数"

extract_hcu_ids() {
    awk '
      /HCU\[[0-9]+\]/ {
        card=$0
        sub(/^.*HCU\[/,"",card)
        sub(/\].*$/,"",card)
        if (card ~ /^[0-9]+$/) seen[card]=1
      }
      END { for (card in seen) print card }' | sort -n
}
same_card_set() {
    [ "$1" = "$2" ]
}
unsupported_hcu_ids() {
    awk '
      {
        lower=tolower($0)
        if (lower !~ /(unsupported|not[[:space:]_-]*supported)/ || $0 !~ /HCU\[[0-9]+\]/) next
        card=$0
        sub(/^.*HCU\[/,"",card)
        sub(/\].*$/,"",card)
        if (card ~ /^[0-9]+$/) seen[card]=1
      }
      END { for (card in seen) print card }' | sort -n
}
supported_hcu_ids() {
    awk '
      /HCU\[[0-9]+\].*Link[[:space:]]+[0-9]+/ || /HCU\[[0-9]+\].*HSL Error count/ {
        card=$0
        sub(/^.*HCU\[/,"",card)
        sub(/\].*$/,"",card)
        if (card ~ /^[0-9]+$/) seen[card]=1
      }
      END { for (card in seen) print card }' | sort -n
}

id_output="$(LC_ALL=C "$HY_SMI" --showid 2>&1)"; id_rc=$?
[ "$id_rc" -eq 0 ] || command_failed "hy-smi --showid 执行失败：$(single_line "$id_output")"
all_cards="$(extract_hcu_ids <<< "$id_output")"
[ -n "$all_cards" ] || command_failed "hy-smi --showid 未返回可解析的 HCU 集合"

# 三条命令都是只读查询。先保留返回码和原始输出，不把“命令非零”直接当作“不支持 HSL”。
status_output="$(LC_ALL=C "$HY_SMI" --showhslstatus 2>&1)"; status_rc=$?
state_output="$(LC_ALL=C "$HY_SMI" --showcurrenthslstate 2>&1)"; state_rc=$?
error_output="$(LC_ALL=C "$HY_SMI" --showhslerr 2>&1)"; error_rc=$?
capability_text="${status_output}"$'\n'"${state_output}"$'\n'"${error_output}"
unsupported_cards="$(unsupported_hcu_ids <<< "$capability_text")"
if [ -n "$unsupported_cards" ]; then
    supported_cards="$(supported_hcu_ids <<< "$capability_text")"
    conflicts=()
    while IFS= read -r card; do
        grep -qx -- "$card" <<< "$supported_cards" && conflicts+=("HCU[${card}]")
    done <<< "$unsupported_cards"
    [ "${#conflicts[@]}" -eq 0 ] || command_failed "HSL 能力信息互相冲突，同一 HCU 同时出现支持证据和不支持证据：$(join_reasons "${conflicts[@]}")"
    same_card_set "$all_cards" "$unsupported_cards" || command_failed "仅部分 HCU 明确报告 HSL 不支持，能力信息不一致；全部 HCU=$(single_line "$all_cards")，不支持 HCU=$(single_line "$unsupported_cards")"
    ok "全部 HCU 均明确报告不支持 HSL，不适用，已跳过：$(single_line "$all_cards")"
fi
[ "$status_rc" -eq 0 ] || command_failed "hy-smi --showhslstatus 执行失败，且未逐卡明确报告不支持：$(single_line "$status_output")"
[ "$state_rc" -eq 0 ] || command_failed "hy-smi --showcurrenthslstate 执行失败，且未逐卡明确报告不支持：$(single_line "$state_output")"
[ "$error_rc" -eq 0 ] || command_failed "hy-smi --showhslerr 执行失败，且未逐卡明确报告不支持：$(single_line "$error_output")"

grep -qi -- '---failed---' <<< "$status_output" && fail "HSL 拓扑自检报告 failed"
grep -qi -- '---passed---' <<< "$status_output" || command_failed "HSL 状态未返回可识别的 passed/failed，无法确认支持情况"

state_cards="$(awk '/HCU\[[0-9]+\].*Link[[:space:]]+[0-9]+/ {print}' <<< "$state_output" | extract_hcu_ids)"
same_card_set "$all_cards" "$state_cards" || command_failed "HSL 链路输出未覆盖全部 HCU；全部 HCU=$(single_line "$all_cards")，链路记录 HCU=$(single_line "$state_cards")"
state_summary="$(awk '
  /HCU\[[0-9]+\].*Link[[:space:]]+[0-9]+/ {
    card=$0; sub(/^.*HCU\[/,"",card); sub(/\].*$/,"",card)
    link=$0; sub(/^.*Link[[:space:]]+/,"",link); sub(/[^0-9].*$/,"",link)
    if (card !~ /^[0-9]+$/ || link !~ /^[0-9]+$/) { malformed++; next }
    key=card SUBSEP link
    if (seen[key]++) { duplicate++; next }
    cards[card]=1; counts[card]++; total++
    lower=tolower($0)
    if (lower !~ /link[[:space:]_-]*up[[:space:]]*$/) { down++; detail[card "/" link]=$0 }
  }
  END {
    expected=-1; inconsistent=0; card_count=0
    for (card in cards) {
      card_count++
      if (expected<0) expected=counts[card]
      else if (counts[card]!=expected) inconsistent=1
    }
    printf "%d %d %d %d %d %d\n",card_count,total+0,down+0,malformed+0,duplicate+0,inconsistent+0
  }' <<< "$state_output")" || command_failed "HSL 链路状态解析失败"
read -r state_card_count link_count down_count malformed duplicate inconsistent <<< "$state_summary"
[ "$state_card_count" -gt 0 ] && [ "$link_count" -gt 0 ] || command_failed "HSL 当前状态缺少链路记录"
[ "$malformed" -eq 0 ] && [ "$duplicate" -eq 0 ] || command_failed "HSL 链路记录格式异常或重复（格式异常=${malformed}，重复=${duplicate}）"
[ "$inconsistent" -eq 0 ] || command_failed "各 HCU 返回的 HSL 链路数量不一致，无法确认链路枚举完整"
if [ "$down_count" -gt 0 ]; then
    down="$(grep -Ei 'HCU\[[0-9]+\].*Link[[:space:]]+[0-9]+' <<< "$state_output" | grep -Eiv 'link[[:space:]_-]*up[[:space:]]*$' || true)"
    fail "${down_count} 条 HSL 链路未 LinkUp：$(single_line "$down")"
fi

parse_snapshot() {
    awk '
      /HCU\[[0-9]+\].*HSL Error count/ {
        card=$0; sub(/^.*HCU\[/,"",card); sub(/\].*$/,"",card)
        value=$0; sub(/^.*HSL Error count[[:space:]]*/,"",value); sub(/[^0-9].*$/,"",value)
        if (card !~ /^[0-9]+$/ || value !~ /^[0-9]+$/ || seen[card]++) exit 2
        print card "\t" value
      }' | sort -n
}
before="$(parse_snapshot <<< "$error_output")" || command_failed "首次 HSL Error Count 解析失败"
[ -n "$before" ] || command_failed "首次采样未发现 HSL Error Count"
before_cards="$(cut -f1 <<< "$before")"
same_card_set "$all_cards" "$before_cards" || command_failed "首次 HSL Error Count 未覆盖全部 HCU"
sleep "$sample_seconds"
after_id_output="$(LC_ALL=C "$HY_SMI" --showid 2>&1)"; after_id_rc=$?
[ "$after_id_rc" -eq 0 ] || command_failed "HSL 采样后 hy-smi --showid 执行失败：$(single_line "$after_id_output")"
after_all_cards="$(extract_hcu_ids <<< "$after_id_output")"
same_card_set "$all_cards" "$after_all_cards" || command_failed "HSL 采样期间 HCU 设备集合发生变化"
after_output="$(LC_ALL=C "$HY_SMI" --showhslerr 2>&1)"; after_rc=$?
[ "$after_rc" -eq 0 ] || command_failed "第二次 hy-smi --showhslerr 执行失败：$(single_line "$after_output")"
after="$(parse_snapshot <<< "$after_output")" || command_failed "第二次 HSL Error Count 解析失败"
after_cards="$(cut -f1 <<< "$after")"
same_card_set "$all_cards" "$after_cards" || command_failed "HSL 采样期间 HCU 集合发生变化或记录不完整"

failures=(); history=()
while IFS=$'\t' read -r card first; do
    second="$(awk -F '\t' -v c="$card" '$1==c{print $2;found++} END{exit(found!=1)}' <<< "$after")" || command_failed "HCU[${card}] 第二次 HSL 计数缺失或重复"
    [ "$second" -ge "$first" ] || command_failed "HCU[${card}] HSL Error Count 下降 ${first}->${second}"
    [ "$second" -eq "$first" ] || failures+=("HCU[${card}] ${first}->${second}")
    history+=("HCU[${card}]=${second}")
done <<< "$before"
[ "${#failures[@]}" -eq 0 ] || fail "HSL Error Count 在 ${sample_seconds} 秒内增长：$(join_reasons "${failures[@]}")"
ok "${state_card_count} 张 HCU 的 ${link_count} 条 HSL 链路均 LinkUp，错误计数无增长；历史值：$(join_reasons "${history[@]}")"
