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
    local hca="$1" port="$2" path ndev
    for path in "/sys/class/infiniband/${hca}/ports/${port}/gid_attrs/ndevs/"*; do
        [ -r "$path" ] || continue
        ndev="$(cat "$path" 2>/dev/null)" || continue
        [ -n "$ndev" ] && [ "$ndev" != "N/A" ] && printf '%s\n' "$ndev"
    done
    for path in "/sys/class/infiniband/${hca}/device/net/"*; do
        [ -e "$path" ] || continue
        printf '%s\n' "${path##*/}"
    done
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
shca_any_field() {
    local field="$1"
    python3 -c 'import json,sys
f=sys.argv[1]
try:
 d=json.load(sys.stdin); vals=[]
 for section in d["Result"].values():
  if not isinstance(section,dict): continue
  for key in ("Configurations","Performance"):
   entries=section.get(key,[])
   if not isinstance(entries,list): continue
   for item in entries:
    if not isinstance(item,dict): continue
    if item.get("cliName")==f or item.get("field")==f:
     vals.append(item.get("value"))
 if len(vals)!=1 or isinstance(vals[0],(dict,list,bool)) or vals[0] is None: raise ValueError()
 value=str(vals[0]).strip()
 if not value or any(x in value for x in "\r\n\t"): raise ValueError()
 print(value)
except Exception: raise SystemExit(2)' "$field"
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

require_command ibportstate
failures=(); errors=(); reports=()
for hca in "${shca_devices[@]}"; do
    ports="$(rdma_ports "$hca")" || { errors+=("${hca} 端口无法枚举"); continue; }
    while IFS= read -r port; do
        selector="$(shca_selector "$hca" "$port")" || { errors+=("${hca}/${port} LID 无法解析"); continue; }
        json="$(shca_query "$selector" deviceOperaInfo)" || { errors+=("${hca}/${port} deviceOperaInfo 查询失败：$(single_line "$json")"); continue; }
        parse=0
        state="$(shca_field 'deviceOperaInfo Info' State <<< "$json")" || parse=1
        physical="$(shca_field 'deviceOperaInfo Info' 'Physical State' <<< "$json")" || parse=1
        speed="$(shca_field 'deviceOperaInfo Info' Speed <<< "$json")" || parse=1
        width="$(shca_field 'deviceOperaInfo Info' Width <<< "$json")" || parse=1
        fec="$(shca_field 'deviceOperaInfo Info' FEC <<< "$json")" || parse=1
        loopback="$(shca_field 'deviceOperaInfo Info' 'Loopback Mode' <<< "$json")" || parse=1
        [ "$parse" -eq 0 ] || { errors+=("${hca}/${port} deviceOperaInfo 必要字段缺失或重复"); continue; }
        state_name="$(enum_name "$state")"; physical_name="$(enum_name "$physical")"; speed_name="$(enum_name "$speed")"; fec_name="$(enum_name "$fec")"
        [ "${state_name,,}" = active ] || failures+=("${hca}/${port} State=${state}")
        [ "${physical_name,,}" = linkup ] || failures+=("${hca}/${port} Physical State=${physical}")
        [[ "${fec_name,,}" =~ ^(unknown|invalid|disable|disabled|error)$ ]] && failures+=("${hca}/${port} FEC=${fec}")
        [[ "${loopback,,}" == *"no loopback"* ]] || failures+=("${hca}/${port} Loopback Mode=${loopback}")
        case "${speed_name^^}" in
            *NDR*) fec_capability_field='FEC Capability 106GbE' ;;
            *HDR*) fec_capability_field='FEC Capability 53GbE' ;;
            *SDR*) fec_capability_field='FEC Capability 2.5GbE' ;;
            *) errors+=("${hca}/${port} Speed=${speed} 无法映射到 FEC 链路模式"); continue ;;
        esac
        fec_capability_json="$(shca_query "$selector" showFECCapabilityInfo)" || { errors+=("${hca}/${port} showFECCapabilityInfo 查询失败：$(single_line "$fec_capability_json")"); continue; }
        fec_capability="$(shca_any_field "$fec_capability_field" <<< "$fec_capability_json")" || { errors+=("${hca}/${port} ${fec_capability_field} 缺失、重复或无法解析"); continue; }
        fec_capability_name="$(enum_name "$fec_capability")"
        case "${fec_capability_name,,}" in
            support|supported) ;;
            'not supported'|not-supported|not_supported|unsupported)
                failures+=("${hca}/${port} Speed=${speed},FEC=${fec},${fec_capability_field}=${fec_capability}")
                ;;
            *) errors+=("${hca}/${port} ${fec_capability_field}=${fec_capability} 无法可靠判断 FEC 兼容性"); continue ;;
        esac
        lid_hex="$(cat "/sys/class/infiniband/${hca}/ports/${port}/lid")"; lid=$((16#${lid_hex#0x}))
        cap="$(LC_ALL=C ibportstate -C "$hca" -P "$port" "$lid" "$port" query 2>&1)"; rc=$?
        [ "$rc" -eq 0 ] || { errors+=("${hca}/${port} 能力查询失败：$(single_line "$cap")"); continue; }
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
          }' <<< "$cap")" || { errors+=("${hca}/${port} Speed/Width 能力或当前值无法解析"); continue; }
        read -r max_speed active_speed max_width active_width <<< "$values"
        awk -v a="$active_speed" -v c="$max_speed" 'BEGIN{exit !(a+0>=c+0)}' || failures+=("${hca}/${port} Speed=${speed}，低于能力")
        [ "$active_width" -ge "$max_width" ] || failures+=("${hca}/${port} Width=${width}，低于能力")
        trouble="$(shca_query "$selector" deviceTroubInfo)" || { errors+=("${hca}/${port} deviceTroubInfo 查询失败"); continue; }
        opcode="$(shca_field 'deviceTroubInfo Info' 'Status Opcode' <<< "$trouble")" || { errors+=("${hca}/${port} Status Opcode 缺失"); continue; }
        recommendation="$(shca_field 'deviceTroubInfo Info' Recommendation <<< "$trouble")" || { errors+=("${hca}/${port} Recommendation 缺失"); continue; }
        [[ "$opcode" =~ ^[0-9]+$ ]] || { errors+=("${hca}/${port} Status Opcode=${opcode} 无法解析"); continue; }
        [ "$opcode" -eq 0 ] || failures+=("${hca}/${port} Status Opcode=${opcode},Recommendation=${recommendation}")
        reports+=("${hca}/${port}:${state_name}/${physical_name},Speed=${speed},Width=${width},FEC=${fec_name},${fec_capability_field}=${fec_capability}")
    done <<< "$ports"
done
[ "${#errors[@]}" -eq 0 ] || command_failed "$(join_reasons "${errors[@]}")${failures[*]:+；同时异常：$(join_reasons "${failures[@]}")}"
[ "${#failures[@]}" -eq 0 ] || fail "$(join_reasons "${failures[@]}")"
ok "SHCA 状态、动态 Speed/Width、FEC 及厂商诊断正常：$(join_reasons "${reports[@]}")"
