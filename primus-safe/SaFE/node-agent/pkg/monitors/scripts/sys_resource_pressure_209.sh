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

require_command awk; require_command nproc
memory_threshold="${MEMORY_USAGE_THRESHOLD_PERCENT:-90}"; swap_threshold="${SWAP_USAGE_THRESHOLD_PERCENT:-80}"; load_ratio="${SYSTEM_LOAD_PER_CPU_THRESHOLD:-2.0}"; psi_threshold="${SYSTEM_PSI_FULL_AVG10_THRESHOLD:-20.0}"
[[ "$memory_threshold" =~ ^[1-9][0-9]*$ ]] && [ "$memory_threshold" -le 100 ] || command_failed "MEMORY_USAGE_THRESHOLD_PERCENT 必须为 1 到 100"
[[ "$swap_threshold" =~ ^[1-9][0-9]*$ ]] && [ "$swap_threshold" -le 100 ] || command_failed "SWAP_USAGE_THRESHOLD_PERCENT 必须为 1 到 100"
[[ "$load_ratio" =~ ^[0-9]+([.][0-9]+)?$ ]] && [[ "$psi_threshold" =~ ^[0-9]+([.][0-9]+)?$ ]] || command_failed "负载或 PSI 阈值格式无效"
[ -r /proc/meminfo ] && [ -r /proc/loadavg ] || command_failed "宿主机 /proc 内存或负载信息不可读"
values="$(awk '/^MemTotal:/{mt=$2}/^MemAvailable:/{ma=$2}/^SwapTotal:/{st=$2}/^SwapFree:/{sf=$2}END{if(mt<=0||ma<0||st<0||sf<0)exit 2;printf "%.2f %.2f\n",(mt-ma)*100/mt,(st>0?(st-sf)*100/st:0)}' /proc/meminfo)" || command_failed "无法解析 /proc/meminfo"
read -r mem swap <<< "$values"; load1="$(awk '{print $1}' /proc/loadavg)"; cpus="$(nproc)"; [[ "$load1" =~ ^[0-9]+([.][0-9]+)?$ ]] && [[ "$cpus" =~ ^[1-9][0-9]*$ ]] || command_failed "负载或 CPU 数无法解析"
limit="$(awk -v c="$cpus" -v r="$load_ratio" 'BEGIN{printf "%.2f",c*r}')"; failures=(); reports=("Mem=${mem}%" "Swap=${swap}%" "Load1=${load1}/${limit}")
awk -v v="$mem" -v t="$memory_threshold" 'BEGIN{exit !(v+0>=t+0)}' && failures+=("内存使用率=${mem}%>=${memory_threshold}%")
awk -v v="$swap" -v t="$swap_threshold" 'BEGIN{exit !(v+0>=t+0)}' && failures+=("Swap使用率=${swap}%>=${swap_threshold}%")
awk -v v="$load1" -v t="$limit" 'BEGIN{exit !(v+0>t+0)}' && failures+=("Load1=${load1}>${limit}")
for resource in cpu memory io; do path="/proc/pressure/${resource}"; [ -e "$path" ] || { reports+=("${resource} PSI未暴露，已跳过"); continue; }; [ -r "$path" ] || command_failed "${path} 不可读"; value="$(awk '$1=="full"{for(i=2;i<=NF;i++)if($i~/^avg10=/){sub(/^avg10=/,"",$i);print $i;exit}}' "$path")"; [ -n "$value" ] || { reports+=("${resource} PSI不支持full，已跳过"); continue; }; [[ "$value" =~ ^[0-9]+([.][0-9]+)?$ ]] || command_failed "${resource} PSI full avg10 无法解析"; reports+=("${resource}PSI=${value}%"); awk -v v="$value" -v t="$psi_threshold" 'BEGIN{exit !(v+0>=t+0)}' && failures+=("${resource} PSI full avg10=${value}%>=${psi_threshold}%"); done
[ "${#failures[@]}" -eq 0 ] || fail "$(join_reasons "${failures[@]}")"
ok "资源压力正常：$(join_reasons "${reports[@]}")"
