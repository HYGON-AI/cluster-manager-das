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
    [ -r /proc/1/ns/net ] || command_failed "无法访问宿主机 PID 1 network namespace"
    payload="$(cat -- "$0" 2>&1)" || command_failed "无法读取当前脚本以进入宿主机 namespace"
    output="$(PRIMUS_SAFE_HOST_CONTEXT=1 nsenter --target 1 --mount --net -- /bin/bash -s <<< "$payload" 2>&1)"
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

rdma_hcas() {
    local path found=0
    for path in /sys/class/infiniband/*; do
        [ -d "$path" ] || continue
        printf '%s\n' "${path##*/}"
        found=1
    done
    return 0
}
rdma_ports() {
    local hca="$1" path found=0
    for path in "/sys/class/infiniband/${hca}/ports/"*; do
        [ -d "$path" ] || continue
        printf '%s\n' "${path##*/}"
        found=1
    done
    [ "$found" -eq 1 ]
}
hca_vendor() {
    local hca="$1" vendor driver module
    vendor="$(cat "/sys/class/infiniband/${hca}/device/vendor" 2>/dev/null)" || return 2
    driver="$(readlink -f "/sys/class/infiniband/${hca}/device/driver" 2>/dev/null)" || driver=""
    module="$(readlink -f "/sys/class/infiniband/${hca}/device/driver/module" 2>/dev/null)" || module=""
    case "${vendor,,}/${driver##*/}/${module##*/}/${hca,,}" in
        0x15b3/*mlx5*) printf 'MLNX\n' ;;
        *shca*) printf 'SHCA\n' ;;
        *) printf 'OTHER:%s:%s\n' "$vendor" "${driver##*/}" ;;
    esac
}
port_layer() {
    local value
    value="$(cat "/sys/class/infiniband/$1/ports/$2/link_layer" 2>/dev/null)" || return 2
    case "${value,,}" in infiniband) printf 'InfiniBand\n';; ethernet) printf 'Ethernet\n';; *) return 2;; esac
}
port_netdevs() {
    local hca="$1" port="$2" path ndev ports item port_count=0 found=0
    local -A seen=()

    [ -d "/sys/class/infiniband/${hca}/ports/${port}" ] || return 2
    for path in "/sys/class/infiniband/${hca}/ports/${port}/gid_attrs/ndevs/"*; do
        [ -e "$path" ] || continue
        [ -r "$path" ] || return 2
        ndev="$(cat "$path" 2>/dev/null)" || return 2
        [ -n "$ndev" ] && [ "$ndev" != "N/A" ] || continue
        [ -d "/sys/class/net/${ndev}" ] || return 2
        if [[ -z "${seen[$ndev]+x}" ]]; then
            printf '%s\n' "$ndev"
            seen["$ndev"]=1
            found=1
        fi
    done
    [ "$found" -eq 0 ] || return 0

    ports="$(rdma_ports "$hca")" || return 2
    while IFS= read -r item; do
        [ -n "$item" ] || continue
        port_count=$((port_count+1))
    done <<< "$ports"
    [ "$port_count" -eq 1 ] || return 2

    for path in "/sys/class/infiniband/${hca}/device/net/"*; do
        [ -e "$path" ] || continue
        ndev="${path##*/}"
        [ -d "/sys/class/net/${ndev}" ] || return 2
        if [[ -z "${seen[$ndev]+x}" ]]; then
            printf '%s\n' "$ndev"
            seen["$ndev"]=1
            found=1
        fi
    done
    [ "$found" -eq 1 ] || return 1
}

shca_devices=()
all_hcas="$(rdma_hcas)"
[ -n "$all_hcas" ] || fail "未发现任何 RDMA HCA"
while IFS= read -r hca; do
    vendor="$(hca_vendor "$hca")"; rc=$?
    [ "$rc" -eq 0 ] || command_failed "无法可靠识别 ${hca} 的网卡厂商"
    [ "$vendor" = SHCA ] && shca_devices+=("$hca")
done <<< "$all_hcas"
[ "${#shca_devices[@]}" -gt 0 ] || ok "本节点 RDMA HCA 均非 SHCA，当前检查不适用，已跳过"
require_command shcacli
require_command python3

shca_selector() {
    local hca="$1" port="$2" lid_hex lid
    lid_hex="$(cat "/sys/class/infiniband/${hca}/ports/${port}/lid" 2>/dev/null)" || return 2
    [[ "$lid_hex" =~ ^0x[0-9a-fA-F]+$ ]] || return 2
    lid=$((16#${lid_hex#0x})); [ "$lid" -gt 0 ] || return 2
    printf 'lid-%s,%s,%s\n' "$lid" "$hca" "$port"
}
shca_status_ok() {
    python3 -c 'import json,sys
try:d=json.load(sys.stdin); c=d["Result"]["status"]["code"]
except Exception:raise SystemExit(2)
try:c=int(c)
except Exception:raise SystemExit(2)
raise SystemExit(0 if c==0 else 1)'
}
shca_query() {
    local target="$1" query="$2" out rc
    out="$(LC_ALL=C shcacli cmd -d "$target" -j "$query" 2>&1)"; rc=$?
    [ "$rc" -eq 0 ] || { printf '%s' "$out"; return 2; }
    shca_status_ok <<< "$out" || { printf '%s' "$out"; return 2; }
    printf '%s' "$out"
}
shca_field() {
    local section="$1" field="$2"
    python3 -c 'import json,sys
s,f=sys.argv[1:3]
try:
 d=json.load(sys.stdin); a=d["Result"][s]["Configurations"]
 v=[x.get("value") for x in a if isinstance(x,dict) and x.get("cliName")==f]
 if len(v)!=1 or isinstance(v[0],(dict,list,bool)) or v[0] is None: raise ValueError()
 t=str(v[0]).strip()
 if not t or any(x in t for x in "\r\n\t"): raise ValueError()
 print(t)
except Exception: raise SystemExit(2)' "$section" "$field"
}
shca_performance_field() {
    local field="$1"
    python3 -c 'import json,sys
f=sys.argv[1]
try:
 d=json.load(sys.stdin); vals=[]
 for k,e in d["Result"].items():
  if isinstance(k,str) and k.startswith("# Device: "):
   vals += [x.get("value") for x in e["Performance"] if isinstance(x,dict) and x.get("field")==f]
 if len(vals)!=1: raise ValueError()
 print(str(vals[0]).strip())
except Exception: raise SystemExit(2)' "$field"
}
enum_name() { sed -E 's/[[:space:]]*\([^()]*\)[[:space:]]*$//;s/^[[:space:]]+|[[:space:]]+$//g' <<< "$1"; }

require_command awk; require_command sleep
raw_limit="${SHCA_RAW_BER_MAX:-1e-6}"; min_window="${SHCA_BER_MIN_WINDOW_MIN:-125}"; sample_seconds="${NETWORK_ERROR_SAMPLE_SECONDS:-5}"
[[ "$raw_limit" =~ ^[0-9]+([.][0-9]+)?([eE][+-]?[0-9]+)?$ ]] || command_failed "SHCA_RAW_BER_MAX 格式无效"
[[ "$min_window" =~ ^[0-9]+([.][0-9]+)?$ ]] || command_failed "SHCA_BER_MIN_WINDOW_MIN 格式无效"
[[ "$sample_seconds" =~ ^[1-9][0-9]*$ ]] && [ "$sample_seconds" -le 60 ] || command_failed "NETWORK_ERROR_SAMPLE_SECONDS 必须是 1 到 60 的整数"
declare -A before after
fields=('Raw Physical BER' 'Effective Physical BER' 'Effective Physical Errors' 'Symbol BER' 'Time Since Last Clear [Min]' 'Link Down Counter' 'Link Error Recovery Counter' 'Symbol Errors')
capture() { local round="$1" hca port selector json field value; for hca in "${shca_devices[@]}"; do ports="$(rdma_ports "$hca")" || return 2; while IFS= read -r port; do selector="$(shca_selector "$hca" "$port")" || return 2; json="$(shca_query "$selector" phyCountersBERInfo)" || return 2; for field in "${fields[@]}"; do value="$(shca_field 'phyCountersBERInfo Info' "$field" <<< "$json")" || return 2; if [ "$round" = before ]; then before["$hca/$port|$field"]="$value"; else after["$hca/$port|$field"]="$value"; fi; done; done <<< "$ports"; done; }
capture before || command_failed "首次 SHCA BER 查询或解析失败"
sleep "$sample_seconds"
capture after || command_failed "第二次 SHCA BER 查询或解析失败"
[ "${#before[@]}" -eq "${#after[@]}" ] || command_failed "BER 采样期间设备、端口或字段集合发生变化"
failures=(); errors=(); reports=()
for key in "${!before[@]}"; do [ -n "${after[$key]+x}" ] || errors+=("第二次缺少 ${key}"); done
for hca in "${shca_devices[@]}"; do
    ports="$(rdma_ports "$hca")" || { errors+=("${hca} 端口无法重新枚举"); continue; }
    while IFS= read -r port; do
        prefix="$hca/$port"
        raw_first="${before["$prefix|Raw Physical BER"]}"; raw="${after["$prefix|Raw Physical BER"]}"
        effective_first="${before["$prefix|Effective Physical BER"]}"; effective="${after["$prefix|Effective Physical BER"]}"
        symbol_first="${before["$prefix|Symbol BER"]}"; symbol="${after["$prefix|Symbol BER"]}"
        window_first="${before["$prefix|Time Since Last Clear [Min]"]}"; window="${after["$prefix|Time Since Last Clear [Min]"]}"
        [[ "$raw_first" =~ ^[0-9]+([.][0-9]+)?([eE][+-]?[0-9]+)?$ ]] && [[ "$raw" =~ ^[0-9]+([.][0-9]+)?([eE][+-]?[0-9]+)?$ ]] || { errors+=("${prefix} 两次 Raw BER 无法解析：${raw_first},${raw}"); continue; }
        if awk -v a="$raw_first" -v b="$raw" -v t="$raw_limit" 'BEGIN{exit !((a+0>t+0)||(b+0>t+0))}'; then failures+=("${prefix} Raw BER=[${raw_first},${raw}]，任一采样超过 ${raw_limit}"); fi
        [[ "$window_first" =~ ^[0-9]+([.][0-9]+)?$ ]] && [[ "$window" =~ ^[0-9]+([.][0-9]+)?$ ]] || { errors+=("${prefix} 两次 BER 窗口无法解析：${window_first},${window}"); continue; }
        awk -v a="$window_first" -v b="$window" 'BEGIN{exit !(b+0<a+0)}' && errors+=("${prefix} BER 统计窗口下降/重置 ${window_first}->${window}")
        awk -v v="$window" -v t="$min_window" 'BEGIN{exit !(v+0<t+0)}' && errors+=("${prefix} BER 统计窗口 ${window} 分钟小于 ${min_window}")
        for field in 'Effective Physical Errors' 'Link Down Counter' 'Link Error Recovery Counter' 'Symbol Errors'; do first="${before["$prefix|$field"]}"; second="${after["$prefix|$field"]}"; [[ "$first$second" =~ ^[0-9]+$ ]] || { errors+=("${prefix} ${field} 无法解析"); continue; }; [ "$second" -ge "$first" ] || { errors+=("${prefix} ${field} 下降 ${first}->${second}"); continue; }; [ "$second" -eq "$first" ] || failures+=("${prefix} ${field} 增长 ${first}->${second}"); done
        eff_errors_first="${before["$prefix|Effective Physical Errors"]}"; eff_errors="${after["$prefix|Effective Physical Errors"]}"
        [[ "$eff_errors_first$eff_errors" =~ ^[0-9]+$ ]] || { errors+=("${prefix} Effective Physical Errors 两次值无法解析"); continue; }
        for pair in "${effective_first}|${eff_errors_first}|首次" "${effective}|${eff_errors}|第二次"; do IFS='|' read -r eff err label <<< "$pair"; if [[ "${eff^^}" = '15E-255' ]]; then [ "$err" -eq 0 ] || errors+=("${prefix} ${label} Effective BER=${eff} 但 Effective Errors=${err}"); else [[ "$eff" =~ ^[0-9]+([.][0-9]+)?([eE][+-]?[0-9]+)?$ ]] || errors+=("${prefix} ${label} Effective BER=${eff} 无法解析"); fi; done
        for symbol_value in "$symbol_first" "$symbol"; do symbol_bad=0; IFS=',' read -ra lanes <<< "$symbol_value"; [ "${#lanes[@]}" -gt 0 ] || symbol_bad=1; for lane in "${lanes[@]}"; do lane="${lane//[[:space:]]/}"; [[ "$lane" =~ ^[0-9]+([.][0-9]+)?([eE][+-]?[0-9]+)?$ ]] || symbol_bad=1; done; [ "$symbol_bad" -eq 0 ] || errors+=("${prefix} Symbol BER=${symbol_value} 无法解析"); done
        reports+=("${prefix}:Raw=[${raw_first},${raw}],Effective=[${effective_first},${effective}],Symbol=[${symbol_first};${symbol}],window=${window_first}->${window}m")
    done <<< "$ports"
done
[ "${#errors[@]}" -eq 0 ] || command_failed "$(join_reasons "${errors[@]}")${failures[*]:+；同时异常：$(join_reasons "${failures[@]}")}"
[ "${#failures[@]}" -eq 0 ] || fail "Raw BER 硬阈值或持续增量条件触发：$(join_reasons "${failures[@]}")"
ok "Raw BER 未超阈值且错误计数无增长：$(join_reasons "${reports[@]}")"
