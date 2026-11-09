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

require_command awk; require_command sleep; require_command sort
sample_seconds="${NETWORK_ERROR_SAMPLE_SECONDS:-5}"
[[ "$sample_seconds" =~ ^[1-9][0-9]*$ ]] && [ "$sample_seconds" -le 60 ] || command_failed "NETWORK_ERROR_SAMPLE_SECONDS 必须是 1 到 60 的整数"
hcas="$(rdma_hcas)"; [ -n "$hcas" ] || fail "未发现任何 RDMA HCA"
inventory=""; roce_seen=0; inventory_failures=(); inventory_errors=()
while IFS= read -r hca; do
    ports="$(rdma_ports "$hca")" || { inventory_errors+=("${hca} 端口无法枚举"); continue; }
    while IFS= read -r port; do
        layer="$(port_layer "$hca" "$port")" || { inventory_errors+=("${hca}/${port} link_layer 无法解析"); continue; }
        if [ "$layer" = Ethernet ]; then
            roce_seen=1
            ndevs="$(port_netdevs "$hca" "$port")"; map_rc=$?
            if [ "$map_rc" -ne 0 ] || [ -z "$ndevs" ]; then
                inventory_errors+=("${hca}/${port} RoCE 端口无法可靠映射 netdev（映射返回码 ${map_rc}）")
                continue
            fi
        else
            ndevs="$(port_netdevs "$hca" "$port")"; map_rc=$?
            [ "$map_rc" -eq 0 ] || ndevs=""
        fi
        inventory="${inventory}${inventory:+$'\n'}${hca}"$'\t'"${port}"$'\t'"${layer}"$'\t'"${ndevs//$'\n'/,}"
    done <<< "$ports"
done <<< "$hcas"
[ "${#inventory_errors[@]}" -eq 0 ] || command_failed "$(join_reasons "${inventory_errors[@]}")"
[ "${#inventory_failures[@]}" -eq 0 ] || fail "$(join_reasons "${inventory_failures[@]}")"
[ -n "$inventory" ] || command_failed "未发现可采样的 RDMA 端口"
[ "$roce_seen" -eq 0 ] || require_command ethtool

is_hard_error_name() {
    local name="${1,,}"
    [[ "$name" =~ (pfc|ecn|cnp|pause|xmit_wait) ]] && return 1
    [[ "$name" =~ (error|drop|discard|crc|symbol|fec.*uncorrectable|uncorrectable|local_link_integrity|buffer_overrun|out_of_sequence|retry|retrans) ]]
}

snapshot() {
    local hca port layer encoded_ndevs base path name value key ndev out parsed port_fields=0 total=0
    while IFS=$'\t' read -r hca port layer encoded_ndevs; do
        base="/sys/class/infiniband/${hca}/ports/${port}"
        [ -d "$base" ] || return 10
        port_fields=0
        for path in "$base/counters/"* "$base/hw_counters/"*; do
            [ -f "$path" ] || continue
            name="${path##*/}"; is_hard_error_name "$name" || continue
            value="$(cat "$path" 2>/dev/null)" || return 11
            [[ "$value" =~ ^[0-9]+$ ]] || return 12
            printf '%s\t%s\n' "${hca}/${port}/rdma/${name}" "$value"
            port_fields=$((port_fields + 1)); total=$((total + 1))
        done
        [ "$port_fields" -gt 0 ] || return 13
        [ -n "$encoded_ndevs" ] || continue
        for ndev in ${encoded_ndevs//,/ }; do
            [ -d "/sys/class/net/${ndev}" ] || return 14
            for name in rx_errors tx_errors rx_dropped tx_dropped; do
                path="/sys/class/net/${ndev}/statistics/${name}"
                [ -r "$path" ] || return 15
                value="$(cat "$path" 2>/dev/null)" || return 16
                [[ "$value" =~ ^[0-9]+$ ]] || return 17
                printf '%s\t%s\n' "${ndev}/netdev/${name}" "$value"; total=$((total + 1))
            done
            [ "$layer" = Ethernet ] || continue
            out="$(LC_ALL=C ethtool -S "$ndev" 2>&1)" || return 18
            parsed="$(awk '{p=index($0,":");if(!p)next;n=tolower(substr($0,1,p-1));gsub(/^[[:space:]]+|[[:space:]]+$/,"",n);v=substr($0,p+1);gsub(/^[[:space:]]+|[[:space:]]+$/,"",v);if(n~/(error|drop|discard|crc|symbol|fec.*uncorrectable|uncorrectable|local_link_integrity|buffer_overrun|out_of_sequence|retry|retrans)/&&n!~/(pfc|ecn|cnp|pause|xmit_wait)/){if(v!~/^[0-9]+$/)exit 2;print n "\t" v}}' <<< "$out")" || return 19
            while IFS=$'\t' read -r name value; do
                [ -n "$name" ] || continue
                printf '%s\t%s\n' "${ndev}/ethtool/${name}" "$value"; total=$((total + 1))
            done <<< "$parsed"
        done
    done <<< "$inventory"
    [ "$total" -gt 0 ] || return 20
}

before="$(snapshot | sort -u)"; rc=$?
[ "$rc" -eq 0 ] && [ -n "$before" ] || command_failed "首次 RDMA 错误计数采样失败（内部状态 ${rc}）"
sleep "$sample_seconds"
after="$(snapshot | sort -u)"; rc=$?
[ "$rc" -eq 0 ] && [ -n "$after" ] || command_failed "第二次 RDMA 错误计数采样失败或设备消失（内部状态 ${rc}）"
[ "$(cut -f1 <<< "$before")" = "$(cut -f1 <<< "$after")" ] || command_failed "两次采样的设备、端口或错误字段集合不一致"
failures=(); errors=(); reports=()
while IFS=$'\t' read -r key first; do
    second="$(awk -F '\t' -v k="$key" '$1==k{print $2;found++}END{exit(found!=1)}' <<< "$after")" || { errors+=("${key} 第二次值缺失或重复"); continue; }
    [[ "$first$second" =~ ^[0-9]+$ ]] || { errors+=("${key} 数值无法解析"); continue; }
    [ "$second" -ge "$first" ] || { errors+=("${key} 计数下降/重置 ${first}->${second}"); continue; }
    [ "$second" -eq "$first" ] || failures+=("${key}:${first}->${second}")
    [ "$second" -eq 0 ] || reports+=("${key}=${second}")
done <<< "$before"
[ "${#errors[@]}" -eq 0 ] || command_failed "$(join_reasons "${errors[@]}")${failures[*]:+；同时异常：$(join_reasons "${failures[@]}")}"
[ "${#failures[@]}" -eq 0 ] || fail "${sample_seconds} 秒内硬错误计数增长：$(join_reasons "${failures[@]}")"
ok "${sample_seconds} 秒内全部 RDMA 端口及 netdev 硬错误计数无增长；历史非零值：${reports[*]:-无}；PFC/ECN/CNP 等拥塞计数未作为故障"
