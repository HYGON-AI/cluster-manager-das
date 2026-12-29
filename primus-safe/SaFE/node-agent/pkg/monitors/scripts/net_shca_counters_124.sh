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

require_command ibstat; require_command ibportstate; require_command sleep; require_command sort; require_command awk
sample_seconds="${NETWORK_ERROR_SAMPLE_SECONDS:-5}"
[[ "$sample_seconds" =~ ^[1-9][0-9]*$ ]] && [ "$sample_seconds" -le 60 ] || command_failed "NETWORK_ERROR_SAMPLE_SECONDS 必须是 1 到 60 的整数"
failures=(); errors=(); reports=(); link_reports=(); firmware_ref=""
for hca in "${shca_devices[@]}"; do
    ib="$(LC_ALL=C ibstat "$hca" 2>&1)"; rc=$?; [ "$rc" -eq 0 ] || { errors+=("${hca} ibstat 失败：$(single_line "$ib")"); continue; }
    fw="$(awk -F: 'tolower($1)~/firmware version/{v=$2;gsub(/^[[:space:]]+|[[:space:]]+$/,"",v);print v;exit}' <<< "$ib")"; [ -n "$fw" ] || { errors+=("${hca} 固件版本无法解析"); continue; }
    [ -z "$firmware_ref" ] && firmware_ref="$fw"; [ "$fw" = "$firmware_ref" ] || failures+=("${hca} 固件=${fw}，其他 SHCA=${firmware_ref}")
    ports="$(rdma_ports "$hca")" || { errors+=("${hca} 端口无法枚举"); continue; }
    while IFS= read -r port; do
        base="/sys/class/infiniband/${hca}/ports/${port}"
        state="$(cat "$base/state" 2>/dev/null)" || { errors+=("${hca}/${port} state 不可读"); continue; }
        phys="$(cat "$base/phys_state" 2>/dev/null)" || { errors+=("${hca}/${port} phys_state 不可读"); continue; }
        layer="$(port_layer "$hca" "$port")" || { errors+=("${hca}/${port} link_layer 无法解析"); continue; }
        [[ "${state,,}" == *active* ]] || failures+=("${hca}/${port} state=${state}")
        [[ "${phys,,}" == *linkup* ]] || failures+=("${hca}/${port} phys_state=${phys}")
        if [ "$layer" = InfiniBand ]; then
            require_command ibv_devinfo
            mtu_output="$(LC_ALL=C ibv_devinfo -d "$hca" -i "$port" 2>&1)"; rc=$?
            [ "$rc" -eq 0 ] || { errors+=("${hca}/${port} ibv_devinfo 查询失败：$(single_line "$mtu_output")"); continue; }
            mtu_values="$(awk -F: '
                function parse_mtu(text, parts) {
                    gsub(/^[[:space:]]+|[[:space:]]+$/, "", text)
                    if (text !~ /^[1-9][0-9]*([[:space:]]+\([0-9]+\))?$/) return 0
                    split(text, parts, /[[:space:]]+/)
                    return parts[1]
                }
                /^[[:space:]]*max_mtu:/    { mc++; max=parse_mtu($2);    if (!max) bad=1 }
                /^[[:space:]]*active_mtu:/ { ac++; active=parse_mtu($2); if (!active) bad=1 }
                END { if (!bad && mc==1 && ac==1) print max,active; else exit 2 }
            ' <<< "$mtu_output")" || { errors+=("${hca}/${port} 无法唯一解析 max_mtu/active_mtu"); continue; }
            read -r mm am <<< "$mtu_values"
            [ "$am" -ge "$mm" ] || failures+=("${hca}/${port} active_mtu=${am}<max_mtu=${mm}")
            selector="$(shca_selector "$hca" "$port")" || { errors+=("${hca}/${port} LID 无法解析"); continue; }; lid="${selector#lid-}"; lid="${lid%%,*}"
            capability="$(LC_ALL=C ibportstate -C "$hca" -P "$port" "$lid" "$port" query 2>&1)"; rc=$?; [ "$rc" -eq 0 ] || { errors+=("${hca}/${port} 能力查询失败：$(single_line "$capability")"); continue; }
            values="$(awk '
              function speed_max(line, current, value) {
                while (match(line, /[0-9]+([.][0-9]+)?[[:space:]]*Gbps/)) {
                  value=substr(line,RSTART,RLENGTH)
                  gsub(/[[:space:]]*Gbps/,"",value)
                  if (value+0>current) current=value+0
                  line=substr(line,RSTART+RLENGTH)
                }
                return current
              }
              function width_max(line, current, value) {
                while (match(line, /[0-9]+[[:space:]]*X/)) {
                  value=substr(line,RSTART,RLENGTH)
                  gsub(/[[:space:]]*X/,"",value)
                  if (value+0>current) current=value+0
                  line=substr(line,RSTART+RLENGTH)
                }
                return current
              }
              /LinkSpeed(Supported|ExtSupported)/ { ms=speed_max($0,ms) }
              /LinkSpeed(Active|ExtActive)/       { as=speed_max($0,as) }
              /LinkWidthSupported/                { mw=width_max($0,mw) }
              /LinkWidthActive/                   { aw=width_max($0,aw) }
              END {
                if (ms>0 && as>0 && mw>0 && aw>0)
                  printf "%.6f %.6f %d %d\n",ms,as,mw,aw
                else
                  exit 2
              }' <<< "$capability")" || { errors+=("${hca}/${port} Speed/Width 能力或当前值无法解析"); continue; }
            read -r max_speed active_speed max_width active_width <<< "$values"
            awk -v a="$active_speed" -v c="$max_speed" 'BEGIN{exit !(a+0>=c+0)}' || failures+=("${hca}/${port} Speed=${active_speed}Gbps<能力${max_speed}Gbps")
            [ "$active_width" -ge "$max_width" ] || failures+=("${hca}/${port} Width=x${active_width}<能力x${max_width}")
            link_reports+=("${hca}/${port}:IB ${active_speed}Gbps x${active_width},MTU=${am},fw=${fw}")
        else
            require_command ethtool
            ndevs="$(port_netdevs "$hca" "$port")"; map_rc=$?
            if [ "$map_rc" -ne 0 ] || [ -z "$ndevs" ]; then
                errors+=("${hca}/${port} RoCE 端口无法可靠映射 netdev（映射返回码 ${map_rc}）")
                continue
            fi
            while IFS= read -r ndev; do
                link="$(LC_ALL=C ethtool "$ndev" 2>&1)"; rc=$?; [ "$rc" -eq 0 ] || { errors+=("${ndev} ethtool 失败：$(single_line "$link")"); continue; }
                current="$(awk -F: '/^[[:space:]]*Speed:/{v=$2;gsub(/[^0-9]/,"",v);print v;exit}' <<< "$link")"
                maximum="$(awk 'BEGIN{s=0}/Supported link modes:/{s=1}s{while(match($0,/[0-9]+base/)){v=substr($0,RSTART,RLENGTH);gsub(/base/,"",v);if(v+0>m)m=v+0;$0=substr($0,RSTART+RLENGTH)}}s&&NR>1&&/^[[:space:]]*[A-Za-z].*:/{if($0!~/Supported link modes:/)s=0}END{if(m>0)print m;else exit 2}' <<< "$link")" || { errors+=("${ndev} RoCE 速率能力无法解析"); continue; }
                [[ "$current" =~ ^[0-9]+$ ]] || { errors+=("${ndev} 当前速率无法解析"); continue; }
                [ "$current" -ge "$maximum" ] || failures+=("${ndev} Speed=${current}Mb/s<能力${maximum}Mb/s")
                link_reports+=("${hca}/${port}/${ndev}:RoCE ${current}Mb/s,fw=${fw}")
            done <<< "$ndevs"
        fi
    done <<< "$ports"
done
snapshot_error() { printf '__ERROR__\t%s\n' "$(single_line "$*")"; }
snapshot() {
    local hca ports port selector json field metric value raw compact lane_index ndevs ndev path name total=0 rc
    local -a lanes
    for hca in "${shca_devices[@]}"; do
        [ -d "/sys/class/infiniband/${hca}" ] || { snapshot_error "${hca} 在采样期间消失"; return 10; }
        ports="$(rdma_ports "$hca")" || { snapshot_error "${hca} 端口无法枚举"; return 11; }
        while IFS= read -r port; do
            layer="$(port_layer "$hca" "$port")" || { snapshot_error "${hca}/${port} link_layer 无法解析"; return 12; }
            selector="$(shca_selector "$hca" "$port")" || { snapshot_error "${hca}/${port} 无法生成 shcacli 查询目标"; return 12; }
            json="$(shca_query "$selector" phyCountersBERInfo)"; rc=$?
            [ "$rc" -eq 0 ] || { snapshot_error "${hca}/${port} phyCountersBERInfo 查询失败：$(single_line "$json")"; return 13; }

            for field in 'Effective Physical Errors' 'Symbol Errors' 'Link Down Counter' 'Link Error Recovery Counter'; do
                case "$field" in
                    'Effective Physical Errors') metric=effective_physical_errors ;;
                    'Symbol Errors') metric=symbol_errors ;;
                    'Link Down Counter') metric=link_down_counter ;;
                    'Link Error Recovery Counter') metric=link_error_recovery_counter ;;
                esac
                value="$(shca_field 'phyCountersBERInfo Info' "$field" <<< "$json")" || { snapshot_error "${hca}/${port} ${field} 缺失、重复或无法解析"; return 14; }
                [[ "$value" =~ ^[0-9]+$ ]] || { snapshot_error "${hca}/${port} ${field} 不是非负整数：${value}"; return 15; }
                printf '%s\t%s\n' "$hca/$port/shca/$metric" "$value"
                total=$((total+1))
            done

            raw="$(shca_field 'phyCountersBERInfo Info' 'Raw Physical Errors Per Lane' <<< "$json")" || { snapshot_error "${hca}/${port} Raw Physical Errors Per Lane 缺失、重复或无法解析"; return 16; }
            compact="${raw//[[:space:]]/}"
            [[ "$compact" =~ ^[0-9]+(,[0-9]+)*$ ]] || { snapshot_error "${hca}/${port} Raw Physical Errors Per Lane 不是逗号分隔的非负整数：${raw}"; return 17; }
            IFS=',' read -r -a lanes <<< "$compact"
            [ "${#lanes[@]}" -gt 0 ] || { snapshot_error "${hca}/${port} Raw Physical Errors Per Lane 没有 lane 值"; return 18; }
            for lane_index in "${!lanes[@]}"; do
                printf '%s\t%s\n' "$hca/$port/shca/raw_physical_errors_lane${lane_index}" "${lanes[$lane_index]}"
                total=$((total+1))
            done

            ndevs="$(port_netdevs "$hca" "$port")"; map_rc=$?
            if [ "$map_rc" -ne 0 ]; then
                if [ "$layer" = "Ethernet" ]; then
                    snapshot_error "${hca}/${port} RoCE 端口无法可靠映射 netdev（映射返回码 ${map_rc}）"
                    return 19
                fi
                ndevs=""
            fi
            while IFS= read -r ndev; do
                [ -n "$ndev" ] || continue
                [ -d "/sys/class/net/${ndev}" ] || { snapshot_error "${hca}/${port} 映射的 netdev ${ndev} 在采样期间消失"; return 19; }
                for name in rx_errors tx_errors rx_dropped tx_dropped; do
                    path="/sys/class/net/${ndev}/statistics/${name}"
                    [ -r "$path" ] || { snapshot_error "${ndev} 的 ${name} 不可读"; return 20; }
                    value="$(cat "$path" 2>/dev/null)" || { snapshot_error "读取 ${ndev} 的 ${name} 失败"; return 21; }
                    [[ "$value" =~ ^[0-9]+$ ]] || { snapshot_error "${ndev} 的 ${name} 不是非负整数：${value}"; return 22; }
                    printf '%s\t%s\n' "$hca/$port/$ndev/$name" "$value"
                    total=$((total+1))
                done
            done <<< "$ndevs"
        done <<< "$ports"
    done
    [ "$total" -gt 0 ] || { snapshot_error '没有采集到 SHCA 错误计数字段'; return 23; }
}
congestion_snapshot() {
    local hca ports port base path name value found=0
    for hca in "${shca_devices[@]}"; do
        ports="$(rdma_ports "$hca")" || continue
        while IFS= read -r port; do
            base="/sys/class/infiniband/${hca}/ports/${port}"
            for path in "$base/counters/"* "$base/hw_counters/"*; do
                [ -f "$path" ] || continue
                name="${path##*/}"
                [[ "${name,,}" =~ (xmit_wait|pfc|ecn|cnp|pause) ]] || continue
                value="$(cat "$path" 2>/dev/null)"
                if [[ "$value" =~ ^[0-9]+$ ]]; then
                    printf '%s=%s\n' "$hca/$port/$name" "$value"
                else
                    printf '%s=%s\n' "$hca/$port/$name" '无法读取或解析（仅报告）'
                fi
                found=1
            done
        done <<< "$ports"
    done
    [ "$found" -eq 1 ] || printf '未暴露\n'
    return 0
}
require_command cut
before_raw="$(snapshot)"; rc=$?
if [ "$rc" -ne 0 ] || [ -z "$before_raw" ]; then
    snapshot_reason="$(awk -F '\t' '$1=="__ERROR__"{print substr($0,index($0,"\t")+1);exit}' <<< "$before_raw")"
    command_failed "首次 SHCA 错误计数采样失败：${snapshot_reason:-无可靠错误详情（内部状态 ${rc}）}"
fi
before="$(sort -u <<< "$before_raw")"
sleep "$sample_seconds"
after_raw="$(snapshot)"; rc=$?
if [ "$rc" -ne 0 ] || [ -z "$after_raw" ]; then
    snapshot_reason="$(awk -F '\t' '$1=="__ERROR__"{print substr($0,index($0,"\t")+1);exit}' <<< "$after_raw")"
    command_failed "第二次 SHCA 错误计数采样失败：${snapshot_reason:-无可靠错误详情（内部状态 ${rc}）}"
fi
after="$(sort -u <<< "$after_raw")"
[ "$(cut -f1 <<< "$before")" = "$(cut -f1 <<< "$after")" ] || command_failed "两次 SHCA 计数字段集合不一致（设备、端口、lane、shcacli 字段或 netdev 发生变化）"
raw_reports=()
while IFS=$'\t' read -r key first; do
    second="$(awk -F '\t' -v k="$key" '$1==k{print $2;found++}END{exit(found!=1)}' <<< "$after")" || { errors+=("${key} 第二次值缺失或重复"); continue; }
    relation="$(python3 -c 'import sys; a,b=map(int,sys.argv[1:3]); print((b>a)-(b<a))' "$first" "$second" 2>/dev/null)" || { errors+=("${key} 两次计数无法可靠比较：${first},${second}"); continue; }
    case "$relation" in
        -1) errors+=("${key} 下降/重置 ${first}->${second}") ;;
        0)
            if [[ "$key" == */raw_physical_errors_lane* ]]; then
                [ "$second" = 0 ] || raw_reports+=("${key}=${second}（历史累计稳定）")
            else
                [ "$second" = 0 ] || reports+=("${key}=${second}")
            fi
            ;;
        1)
            if [[ "$key" == */raw_physical_errors_lane* ]]; then
                raw_reports+=("${key}:${first}->${second}（原始物理错误仅报告，由 BER 脚本判定链路质量）")
            else
                failures+=("${key}:${first}->${second}")
            fi
            ;;
        *) errors+=("${key} 比较结果无效：${relation}") ;;
    esac
done <<< "$before"
congestion="$(congestion_snapshot)"
[ "${#errors[@]}" -eq 0 ] || command_failed "$(join_reasons "${errors[@]}")${failures[*]:+；同时异常：$(join_reasons "${failures[@]}")}"
[ "${#failures[@]}" -eq 0 ] || fail "SHCA 状态、固件或错误增量异常：$(join_reasons "${failures[@]}")"
ok "SHCA 链路能力/固件正常：$(join_reasons "${link_reports[@]}")；${sample_seconds} 秒内硬错误计数无增长；历史硬错误：${reports[*]:-无}；Raw Physical Errors Per Lane 仅报告：${raw_reports[*]:-无}；拥塞/流控计数仅报告：$(single_line "$congestion")"
