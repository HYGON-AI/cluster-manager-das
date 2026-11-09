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
    output="$(PRIMUS_SAFE_HOST_CONTEXT=1 nsenter --target 1 --net -- /bin/bash -s <<< "$payload" 2>&1)"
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

require_command lspci; require_command readlink
failures=(); errors=(); reports=()
for hca in "${shca_devices[@]}"; do
    bdf="$(basename "$(readlink -f "/sys/class/infiniband/${hca}/device" 2>/dev/null)")"
    [[ "$bdf" =~ ^[0-9a-fA-F]{4}:[0-9a-fA-F]{2}:[0-9a-fA-F]{2}\.[0-7]$ ]] || { errors+=("${hca} BDF 无法解析"); continue; }
    out="$(LC_ALL=C lspci -s "$bdf" -vvv 2>&1)"; rc=$?; [ "$rc" -eq 0 ] || { errors+=("${hca}/${bdf} lspci 失败：$(single_line "$out")"); continue; }
    cap="$(grep -E 'LnkCap:' <<< "$out")"; sta="$(grep -E 'LnkSta:' <<< "$out")"
    [ "$(grep -Ec 'LnkCap:' <<< "$out")" -eq 1 ] && [ "$(grep -Ec 'LnkSta:' <<< "$out")" -eq 1 ] || { errors+=("${hca}/${bdf} 缺少唯一 LnkCap/LnkSta"); continue; }
    cs="$(sed -nE 's/.*Speed[[:space:]]+([0-9.]+)GT\/s.*/\1/p' <<< "$cap")"; cw="$(sed -nE 's/.*Width[[:space:]]+x([0-9]+).*/\1/p' <<< "$cap")"
    as="$(sed -nE 's/.*Speed[[:space:]]+([0-9.]+)GT\/s.*/\1/p' <<< "$sta")"; aw="$(sed -nE 's/.*Width[[:space:]]+x([0-9]+).*/\1/p' <<< "$sta")"
    [ -n "$cs$cw$as$aw" ] || { errors+=("${hca}/${bdf} Speed/Width 无法解析"); continue; }
    awk -v a="$as" -v c="$cs" 'BEGIN{exit !(a+0>=c+0)}' || failures+=("${hca}/${bdf} Speed=${as}GT/s，能力=${cs}GT/s")
    [ "$aw" -ge "$cw" ] || failures+=("${hca}/${bdf} Width=x${aw}，能力=x${cw}")
    reports+=("${hca}/${bdf}:${as}GT/s x${aw}")
done
[ "${#errors[@]}" -eq 0 ] || command_failed "$(join_reasons "${errors[@]}")${failures[*]:+；同时异常：$(join_reasons "${failures[@]}")}"
[ "${#failures[@]}" -eq 0 ] || fail "$(join_reasons "${failures[@]}")"
ok "全部 SHCA PCIe 实际 Speed/Width 等于自身 LnkCap：$(join_reasons "${reports[@]}")"
