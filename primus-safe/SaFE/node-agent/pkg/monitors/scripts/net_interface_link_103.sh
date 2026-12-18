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

hcas="$(rdma_hcas)"; [ -n "$hcas" ] || fail "未发现任何 RDMA HCA"
failures=(); errors=(); checked=0
while IFS= read -r hca; do
    ports="$(rdma_ports "$hca")" || { errors+=("${hca} 端口无法枚举"); continue; }
    while IFS= read -r port; do
        checked=$((checked+1)); base="/sys/class/infiniband/${hca}/ports/${port}"
        state="$(cat "$base/state" 2>/dev/null)" || { errors+=("${hca}/${port} state 不可读"); continue; }
        physical="$(cat "$base/phys_state" 2>/dev/null)" || { errors+=("${hca}/${port} phys_state 不可读"); continue; }
        layer="$(port_layer "$hca" "$port")" || { errors+=("${hca}/${port} link_layer 无法解析"); continue; }
        [[ "${state,,}" == *active* ]] || failures+=("${hca}/${port} state=${state}")
        [[ "${physical,,}" == *linkup* ]] || failures+=("${hca}/${port} phys_state=${physical}")
        ndevs="$(port_netdevs "$hca" "$port")"; map_rc=$?
        if [ "$map_rc" -ne 0 ]; then
            if [ "$layer" = "Ethernet" ]; then
                errors+=("${hca}/${port} RoCE 端口无法可靠映射 netdev（映射返回码 ${map_rc}）")
            fi
            continue
        fi
        while IFS= read -r ndev; do
            [ -n "$ndev" ] || continue
            [ -e "/sys/class/net/${ndev}" ] || { errors+=("${hca}/${port} 映射接口 ${ndev} 在检查期间消失"); continue; }
            oper="$(cat "/sys/class/net/${ndev}/operstate" 2>/dev/null)" || { errors+=("${ndev} operstate 不可读"); continue; }
            [ "$oper" = "up" ] || failures+=("${ndev} operstate=${oper}")
            if [ -r "/sys/class/net/${ndev}/carrier" ]; then carrier="$(cat "/sys/class/net/${ndev}/carrier" 2>/dev/null)"; [ "$carrier" = 1 ] || failures+=("${ndev} carrier=${carrier}"); fi
        done <<< "$ndevs"
    done <<< "$ports"
done <<< "$hcas"
[ "${#errors[@]}" -eq 0 ] || command_failed "$(join_reasons "${errors[@]}")${failures[*]:+；同时异常：$(join_reasons "${failures[@]}")}"
[ "$checked" -gt 0 ] || command_failed "未发现可检查的 RDMA 端口"
[ "${#failures[@]}" -eq 0 ] || fail "$(join_reasons "${failures[@]}")"
ok "已检查 ${checked} 个 RDMA 端口及其 netdev，链路均正常"
