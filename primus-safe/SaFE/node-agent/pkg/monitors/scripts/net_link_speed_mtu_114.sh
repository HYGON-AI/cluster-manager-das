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
    [ -r /proc/1/ns/mnt ] || command_failed "无法访问宿主机 PID 1 mount namespace"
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

require_command awk
hcas="$(rdma_hcas)"; [ -n "$hcas" ] || fail "未发现任何 RDMA HCA"
failures=(); errors=(); roce_mtus=(); checked=0
while IFS= read -r hca; do
    ports="$(rdma_ports "$hca")" || { errors+=("${hca} 端口无法枚举"); continue; }
    while IFS= read -r port; do
        checked=$((checked+1)); base="/sys/class/infiniband/${hca}/ports/${port}"; layer="$(port_layer "$hca" "$port")" || { errors+=("${hca}/${port} link_layer 无法解析"); continue; }
        if [ "$layer" = Ethernet ]; then
            require_command ethtool
            ndevs="$(port_netdevs "$hca" "$port")"; map_rc=$?
            if [ "$map_rc" -ne 0 ] || [ -z "$ndevs" ]; then
                errors+=("${hca}/${port} RoCE 端口无法可靠映射 netdev（映射返回码 ${map_rc}）")
                continue
            fi
            while IFS= read -r ndev; do
                out="$(LC_ALL=C ethtool "$ndev" 2>&1)"; rc=$?; [ "$rc" -eq 0 ] || { errors+=("${ndev} ethtool 失败：$(single_line "$out")"); continue; }
                current="$(awk -F: '/^[[:space:]]*Speed:/{v=$2;gsub(/[^0-9]/,"",v);print v;exit}' <<< "$out")"
                maximum="$(awk 'BEGIN{s=0}/Supported link modes:/{s=1} s{while(match($0,/[0-9]+base/)){v=substr($0,RSTART,RLENGTH);gsub(/base/,"",v);if(v+0>m)m=v+0;$0=substr($0,RSTART+RLENGTH)}} s&&NR>1&&/^[[:space:]]*[A-Za-z].*:/{if($0!~/Supported link modes:/)s=0}END{if(m>0)print m}' <<< "$out")"
                [[ "$current$maximum" =~ ^[0-9]+$ ]] || { errors+=("${ndev} 当前/能力速率无法解析"); continue; }
                [ "$current" -ge "$maximum" ] || failures+=("${ndev} Speed=${current}Mb/s，能力=${maximum}Mb/s")
                mtu="$(cat "/sys/class/net/${ndev}/mtu" 2>/dev/null)"; [[ "$mtu" =~ ^[1-9][0-9]*$ ]] || { errors+=("${ndev} MTU 无法解析"); continue; }
                roce_mtus+=("${ndev}:${mtu}")
            done <<< "$ndevs"
        else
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
            read -r max_mtu active_mtu <<< "$mtu_values"
            [ "$active_mtu" -ge "$max_mtu" ] || failures+=("${hca}/${port} active_mtu=${active_mtu}，能力=${max_mtu}")
            require_command ibportstate
            lid_hex="$(cat "$base/lid" 2>/dev/null)"; [[ "$lid_hex" =~ ^0x[0-9a-fA-F]+$ ]] || { errors+=("${hca}/${port} LID 无效"); continue; }
            lid=$((16#${lid_hex#0x})); [ "$lid" -gt 0 ] || { errors+=("${hca}/${port} LID 为 0"); continue; }
            out="$(LC_ALL=C ibportstate -C "$hca" -P "$port" "$lid" "$port" query 2>&1)"; rc=$?
            [ "$rc" -eq 0 ] || { errors+=("${hca}/${port} ibportstate 查询失败：$(single_line "$out")"); continue; }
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
                }' <<< "$out")" || { errors+=("${hca}/${port} 无法解析 IB Speed/Width 能力和当前值"); continue; }
            read -r max_speed active_speed max_width active_width <<< "$values"
            awk -v a="$active_speed" -v c="$max_speed" 'BEGIN{exit !(a+0>=c+0)}' || failures+=("${hca}/${port} IB Speed=${active_speed}Gbps，能力=${max_speed}Gbps")
            [ "$active_width" -ge "$max_width" ] || failures+=("${hca}/${port} IB Width=x${active_width}，能力=x${max_width}")
        fi
    done <<< "$ports"
done <<< "$hcas"
if [ "${#roce_mtus[@]}" -gt 1 ]; then ref="${roce_mtus[0]#*:}"; for item in "${roce_mtus[@]}"; do [ "${item#*:}" = "$ref" ] || failures+=("RoCE MTU 不一致：$(join_reasons "${roce_mtus[@]}")"); done; fi
[ "${#errors[@]}" -eq 0 ] || command_failed "$(join_reasons "${errors[@]}")${failures[*]:+；同时异常：$(join_reasons "${failures[@]}")}"
[ "${#failures[@]}" -eq 0 ] || fail "$(join_reasons "${failures[@]}")"
ok "${checked} 个 RDMA 端口速率及 IB MTU 达到自身能力，RoCE MTU 一致"
