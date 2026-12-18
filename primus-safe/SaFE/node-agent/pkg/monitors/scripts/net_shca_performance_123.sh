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
[ "${#shca_devices[@]}" -gt 0 ] || fail "HCU 节点未发现 SHCA RDMA HCA"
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

require_command sleep; require_command sort; require_command awk
samples="${SHCA_PERFORMANCE_SAMPLES:-3}"; interval="${SHCA_PERFORMANCE_SAMPLE_SECONDS:-5}"
[[ "$samples" =~ ^[2-5]$ ]] || command_failed "SHCA_PERFORMANCE_SAMPLES 必须为 2 到 5"
[[ "$interval" =~ ^[1-9][0-9]*$ ]] && [ "$interval" -le 60 ] || command_failed "SHCA_PERFORMANCE_SAMPLE_SECONDS 必须为 1 到 60"
failure_fields=(pcie_internal_back_pressure pcie_read_stalled_due_to_no_read_engines rx_packet_buffer_full_port_1 rd_crl_halt_time rd_data_halt_time wr_ctl_halt_time wr_data_halt_time)
pressure_fields=(outbound_stalled_reads outbound_stalled_writes)
fields=("${failure_fields[@]}" "${pressure_fields[@]}")
declare -A pressure_field expected_ports
for field in "${pressure_fields[@]}"; do pressure_field["$field"]=1; done
for hca in "${shca_devices[@]}"; do
    ports="$(rdma_ports "$hca")" || fail "${hca} 未发现可用 RDMA 端口"
    expected_ports["$hca"]="$(printf '%s\n' "$ports" | sort)"
done
declare -A nonzero values seen
errors=(); device_failures=()
for ((round=1;round<=samples;round++)); do
    current_shca=(); current_hcas="$(rdma_hcas)"; hca_scan_ok=1
    while IFS= read -r current_hca; do
        [ -n "$current_hca" ] || continue
        current_vendor="$(hca_vendor "$current_hca")"; rc=$?
        if [ "$rc" -ne 0 ]; then errors+=("第 ${round} 次采样时无法识别 ${current_hca} 的网卡厂商"); hca_scan_ok=0; continue; fi
        [ "$current_vendor" = SHCA ] && current_shca+=("$current_hca")
    done <<< "$current_hcas"
    [ "$hca_scan_ok" -eq 1 ] || continue
    [ "$(printf '%s\n' "${current_shca[@]}" | sort)" = "$(printf '%s\n' "${shca_devices[@]}" | sort)" ] || { device_failures+=("第 ${round} 次采样时 SHCA 设备集合发生变化"); continue; }
    for hca in "${shca_devices[@]}"; do
        ports="$(rdma_ports "$hca")" || { device_failures+=("${hca} 端口在第 ${round} 次采样时消失"); continue; }
        [ "$(printf '%s\n' "$ports" | sort)" = "${expected_ports[$hca]}" ] || { device_failures+=("${hca} 端口集合在第 ${round} 次采样时发生变化"); continue; }
        while IFS= read -r port; do
            selector="$(shca_selector "$hca" "$port")" || { errors+=("${hca}/${port} LID 无法解析"); continue; }
            json="$(LC_ALL=C shcacli performance -d "$selector" -i 1 -j 2>&1)"; rc=$?
            [ "$rc" -eq 0 ] && shca_status_ok <<< "$json" || { errors+=("${hca}/${port} 第 ${round} 次 performance 查询失败"); continue; }
            for field in "${fields[@]}"; do value="$(shca_performance_field "$field" <<< "$json")" || { errors+=("${hca}/${port} 缺少 ${field}"); continue; }; [[ "$value" =~ ^[0-9]+([.][0-9]+)?$ ]] || { errors+=("${hca}/${port} ${field}=${value} 无法解析"); continue; }; key="$hca/$port|$field"; seen["$key"]=$(( ${seen["$key"]:-0}+1 )); values["$key"]="${values["$key"]:+${values["$key"]},}${value}"; awk -v v="$value" 'BEGIN{exit !(v+0!=0)}' && nonzero["$key"]=$(( ${nonzero["$key"]:-0}+1 )); done
        done <<< "$ports"
    done
    [ "$round" -eq "$samples" ] || sleep "$interval"
done
[ "${#device_failures[@]}" -eq 0 ] || fail "SHCA 设备拓扑异常：$(join_reasons "${device_failures[@]}")"
[ "${#errors[@]}" -eq 0 ] || command_failed "$(join_reasons "${errors[@]}")"
failures=(); transient=(); pressure=()
for key in "${!seen[@]}"; do
    [ "${seen[$key]}" -eq "$samples" ] || command_failed "${key} 仅获得 ${seen[$key]}/${samples} 次采样"
    count="${nonzero[$key]:-0}"; field="${key##*|}"
    if [[ -n "${pressure_field[$field]+x}" ]]; then
        [ "$count" -eq 0 ] || pressure+=("${key}=[${values[$key]}]")
        continue
    fi
    [ "$count" -eq "$samples" ] && failures+=("${key}=[${values[$key]}]") || { [ "$count" -eq 0 ] || transient+=("${key}=[${values[$key]}]"); }
done
if [ "${#failures[@]}" -gt 0 ]; then
    reason="性能字段连续 ${samples} 次非零：$(join_reasons "${failures[@]}")"
    [ "${#pressure[@]}" -eq 0 ] || reason+="；outbound 性能压力仅报告：$(join_reasons "${pressure[@]}")"
    fail "$reason"
fi
ok "SHCA 性能字段未持续异常${transient[*]:+；瞬时非零仅报告：$(join_reasons "${transient[@]}")}${pressure[*]:+；outbound 性能压力仅报告：$(join_reasons "${pressure[@]}")}"
