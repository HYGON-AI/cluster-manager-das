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

require_command lspci; require_command readlink; require_command awk
hcas="$(rdma_hcas)"; [ -n "$hcas" ] || fail "未发现任何 RDMA HCA"
failures=(); errors=(); descriptions=()
while IFS= read -r hca; do
    base="/sys/class/infiniband/${hca}/device"; bdf="$(basename "$(readlink -f "$base" 2>/dev/null)")"
    [[ "$bdf" =~ ^[0-9a-fA-F]{4}:[0-9a-fA-F]{2}:[0-9a-fA-F]{2}\.[0-7]$ ]] || { errors+=("${hca} PCI BDF 无法解析"); continue; }
    driver="$(basename "$(readlink -f "$base/driver" 2>/dev/null)")"; [ -n "$driver" ] || { failures+=("${hca} 未绑定驱动"); continue; }
    firmware="$(cat "/sys/class/infiniband/${hca}/fw_ver" 2>/dev/null)" || { errors+=("${hca} fw_ver 不可读"); continue; }; [ -n "$firmware" ] || { errors+=("${hca} fw_ver 为空"); continue; }
    pci="$(LC_ALL=C lspci -s "$bdf" -vvv 2>&1)"; rc=$?; [ "$rc" -eq 0 ] || { errors+=("${hca}/${bdf} lspci 失败：$(single_line "$pci")"); continue; }
    cap="$(grep -E 'LnkCap:' <<< "$pci")"; sta="$(grep -E 'LnkSta:' <<< "$pci")"
    [ "$(wc -l <<< "$cap" | tr -d ' ')" -eq 1 ] && [ "$(wc -l <<< "$sta" | tr -d ' ')" -eq 1 ] || { errors+=("${hca}/${bdf} 缺少唯一 LnkCap/LnkSta"); continue; }
    cap_speed="$(sed -nE 's/.*Speed[[:space:]]+([0-9.]+)GT\/s.*/\1/p' <<< "$cap")"; cap_width="$(sed -nE 's/.*Width[[:space:]]+x([0-9]+).*/\1/p' <<< "$cap")"
    act_speed="$(sed -nE 's/.*Speed[[:space:]]+([0-9.]+)GT\/s.*/\1/p' <<< "$sta")"; act_width="$(sed -nE 's/.*Width[[:space:]]+x([0-9]+).*/\1/p' <<< "$sta")"
    [ -n "$cap_speed$cap_width$act_speed$act_width" ] || { errors+=("${hca}/${bdf} PCIe Speed/Width 无法解析"); continue; }
    awk -v a="$act_speed" -v c="$cap_speed" 'BEGIN{exit !(a+0>=c+0)}' || failures+=("${hca}/${bdf} Speed=${act_speed}GT/s，能力=${cap_speed}GT/s")
    [ "$act_width" -ge "$cap_width" ] || failures+=("${hca}/${bdf} Width=x${act_width}，能力=x${cap_width}")
    descriptions+=("${hca}/${bdf}:${driver},fw=${firmware},${act_speed}GT/sx${act_width}")
done <<< "$hcas"
[ "${#errors[@]}" -eq 0 ] || command_failed "$(join_reasons "${errors[@]}")${failures[*]:+；同时异常：$(join_reasons "${failures[@]}")}"
[ "${#failures[@]}" -eq 0 ] || fail "$(join_reasons "${failures[@]}")"
ok "HCA 驱动/固件可读且 PCIe 未降级：$(join_reasons "${descriptions[@]}")"
