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
    # mlnx_qos 与网卡配置来自宿主机，同时进入 mount 和 network namespace。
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
    [[ "${vendor,,}" =~ ^0x[0-9a-f]{4}$ ]] || return 2
    driver="$(readlink -f "/sys/class/infiniband/${hca}/device/driver" 2>/dev/null)" || driver=""
    module="$(readlink -f "/sys/class/infiniband/${hca}/device/driver/module" 2>/dev/null)" || module=""
    case "${vendor,,}/${driver##*/}/${module##*/}/${hca,,}" in
        0x15b3/*) printf 'MLNX\n' ;;
        0x1d94/*|*shca*) printf 'SHCA\n' ;;
        *) printf 'OTHER:%s:%s\n' "$vendor" "${driver##*/}" ;;
    esac
}
port_layer() {
    local value
    value="$(cat "/sys/class/infiniband/$1/ports/$2/link_layer" 2>/dev/null)" || return 2
    case "${value,,}" in infiniband) printf 'InfiniBand\n';; ethernet) printf 'Ethernet\n';; *) return 2;; esac
}
reliable_port_netdevs() {
    local hca="$1" port="$2" path ndev port_count=0 netdev_count=0 only_netdev=""
    local -A seen=()
    for path in "/sys/class/infiniband/${hca}/ports/${port}/gid_attrs/ndevs/"*; do
        [ -r "$path" ] || continue
        ndev="$(cat "$path" 2>/dev/null)" || return 2
        [ -n "$ndev" ] && [ "$ndev" != "N/A" ] || continue
        [[ "$ndev" =~ ^[[:alnum:]_.:-]+$ ]] || return 2
        [ -d "/sys/class/net/${ndev}" ] || return 2
        [ -n "${seen[$ndev]:-}" ] || { printf '%s\n' "$ndev"; seen[$ndev]=1; }
    done

    [ "${#seen[@]}" -eq 0 ] || return 0

    # gid_attrs 未提供映射时，只有“单端口 HCA + 单 netdev”才可无歧义回退。
    for path in "/sys/class/infiniband/${hca}/ports/"*; do
        [ -d "$path" ] || continue
        port_count=$((port_count + 1))
    done
    for path in "/sys/class/infiniband/${hca}/device/net/"*; do
        [ -e "$path" ] || continue
        netdev_count=$((netdev_count + 1))
        only_netdev="${path##*/}"
    done
    if [ "$port_count" -eq 1 ] && [ "$netdev_count" -eq 1 ] && [ -d "/sys/class/net/${only_netdev}" ]; then
        printf '%s\n' "$only_netdev"
    fi
}
parse_mlnx_pfc() {
    awk '
        function candidate(text, n,a,i,v,count) {
            n=split(tolower(text),a,/[^[:alnum:]]+/); count=0
            for(i=1;i<=n;i++) {
                if(a[i]=="0" || a[i]=="off" || a[i]=="disabled") v=0
                else if(a[i]=="1" || a[i]=="on" || a[i]=="enabled") v=1
                else continue
                values[count++]=v
            }
            if(count!=8){delete values; return}
            rows++
            for(i=0;i<8;i++) {
                if(rows>1 && bits[i]!=values[i]) conflict=1
                bits[i]=values[i]
            }
            delete values
        }
        {
            line=tolower($0)
            if(line~/pfc[[:space:]]+configuration/) {
                section++
                p=index(line,":")
                if(p>0) candidate(substr(line,p+1))
                next
            }
            if(section && line~/^[[:space:]]*(enabled|prio-pfc)([[:space:]:]|$)/) {
                sub(/^[[:space:]]*(enabled|prio-pfc)[[:space:]:]*/,"",line)
                candidate(line)
            }
        }
        END {
            if(section!=1 || rows<1 || conflict) exit 2
            sep=""
            for(i=0;i<8;i++) if(bits[i]==1) {printf "%s%d",sep,i;sep=","}
        }
    '
}
parse_dcb_pfc() {
    awk '
        {
            label=tolower($1); sub(/:$/, "", label)
            if(label!="prio-pfc") next
            lines++
            for(i=2;i<=NF;i++) {
                token=tolower($i); gsub(/[,;]/,"",token)
                n=split(token,a,":")
                if(n==2 && a[1]~/^[0-7]$/ && (a[2]=="on" || a[2]=="off")) {
                    p=a[1]+0
                    if((p in seen) && state[p]!=a[2]) conflict=1
                    if(!(p in seen)) count++
                    seen[p]=1; state[p]=a[2]
                }
            }
        }
        END {
            if(lines<1 || count!=8 || conflict) exit 2
            sep=""
            for(i=0;i<8;i++) if(state[i]=="on") {printf "%s%d",sep,i;sep=","}
        }
    '
}

hcas="$(rdma_hcas)"; [ -n "$hcas" ] || fail "未发现任何 RDMA HCA"
MLNX_INTERFACES=(); MLNX_ROCE_PORTS=(); inventory_errors=(); has_mlnx=0
declare -A NETDEV_OWNER=()
while IFS= read -r hca; do
    vendor="$(hca_vendor "$hca")" || { inventory_errors+=("${hca} 厂商无法可靠识别"); continue; }
    [ "$vendor" = "MLNX" ] && has_mlnx=1
    ports="$(rdma_ports "$hca")" || { inventory_errors+=("${hca} 没有可解析端口"); continue; }
    while IFS= read -r port; do
        layer="$(port_layer "$hca" "$port")" || { inventory_errors+=("${hca}/${port} link_layer 无法解析"); continue; }
        [ "$vendor" = "MLNX" ] && [ "$layer" = "Ethernet" ] || continue
        MLNX_ROCE_PORTS+=("${hca}/${port}")
        ndevs="$(reliable_port_netdevs "$hca" "$port")"; map_rc=$?
        if [ "$map_rc" -ne 0 ]; then
            inventory_errors+=("${hca}/${port} 的 netdev 映射读取或解析失败")
            continue
        fi
        if [ -z "$ndevs" ]; then
            inventory_errors+=("${hca}/${port} 是 MLNX RoCE 端口，但无法获得可靠 netdev 映射")
            continue
        fi
        while IFS= read -r ndev; do
            [ -n "$ndev" ] || continue
            if [ -n "${NETDEV_OWNER[$ndev]:-}" ] && [ "${NETDEV_OWNER[$ndev]}" != "${hca}/${port}" ]; then
                inventory_errors+=("${ndev} 同时映射到 ${NETDEV_OWNER[$ndev]} 和 ${hca}/${port}")
                continue
            fi
            NETDEV_OWNER[$ndev]="${hca}/${port}"
            MLNX_INTERFACES+=("$ndev")
        done <<< "$ndevs"
    done <<< "$ports"
done <<< "$hcas"
[ "${#inventory_errors[@]}" -eq 0 ] || command_failed "$(join_reasons "${inventory_errors[@]}")"

if [ "${#MLNX_ROCE_PORTS[@]}" -eq 0 ]; then
    [ "$has_mlnx" -eq 1 ] && ok "MLNX HCA 均为纯 InfiniBand，MLNX RoCE QoS 不适用，已跳过"
    ok "本节点没有 MLNX HCA，MLNX QoS 不适用，已跳过"
fi
[ "${#MLNX_INTERFACES[@]}" -gt 0 ] || command_failed "发现 MLNX RoCE 端口，但无法获得可靠 netdev 映射"

# mlnx_qos 和 dcb 均使用宿主机命令，并在宿主机 mount+network namespace 内执行。
require_command mlnx_qos
require_command nsenter
[ -r /proc/1/ns/mnt ] && [ -r /proc/1/ns/net ] || command_failed "无法访问宿主机 PID 1 mount/network namespace"
host_dcb_path="$(nsenter --target 1 --mount --net -- /bin/sh -c 'command -v dcb' 2>&1)"; rc=$?
if [ "$rc" -ne 0 ] || [[ "$host_dcb_path" != /* ]] || [[ "$host_dcb_path" == *$'\n'* ]]; then
    command_failed "宿主机未找到可执行的 dcb 命令：$(single_line "$host_dcb_path")"
fi

mapfile -t MLNX_INTERFACES < <(printf '%s\n' "${MLNX_INTERFACES[@]}" | sort -u)
failures=(); errors=(); descriptions=()
for interface in "${MLNX_INTERFACES[@]}"; do
    qos="$(LC_ALL=C mlnx_qos -i "$interface" 2>&1)"; rc=$?
    [ "$rc" -eq 0 ] || { errors+=("${interface} mlnx_qos 失败：$(single_line "$qos")"); continue; }
    trust="$(awk -F: 'tolower($1)~/^[[:space:]]*priority[[:space:]]+trust[[:space:]]+state/{v=$2;gsub(/^[[:space:]]+|[[:space:]]+$/,"",v);print tolower(v);c++} END{exit(c!=1)}' <<< "$qos")" || { errors+=("${interface} Priority trust state 缺失或重复"); continue; }
    [ "$trust" = dscp ] || failures+=("${interface} Priority trust state=${trust}，必须为 dscp")
    qos_set="$(parse_mlnx_pfc <<< "$qos")"; parse_rc=$?
    [ "$parse_rc" -eq 0 ] || { errors+=("${interface} mlnx_qos 的 8 个 PFC 优先级无法唯一解析"); continue; }
    [ -n "$qos_set" ] || failures+=("${interface} mlnx_qos 报告 PFC 队列全部关闭")
    dcb_out="$(LC_ALL=C nsenter --target 1 --mount --net -- "$host_dcb_path" pfc show dev "$interface" 2>&1)"; rc=$?
    [ "$rc" -eq 0 ] || { errors+=("${interface} dcb pfc show 失败：$(single_line "$dcb_out")"); continue; }
    dcb_set="$(parse_dcb_pfc <<< "$dcb_out")"; parse_rc=$?
    [ "$parse_rc" -eq 0 ] || { errors+=("${interface} 宿主机 dcb 的 prio-pfc 无法完整解析为 8 个队列"); continue; }
    [ -n "$dcb_set" ] || failures+=("${interface} dcb 报告 PFC 队列全部关闭")
    [ "$qos_set" = "$dcb_set" ] || errors+=("${interface} mlnx_qos PFC=${qos_set:-无}，dcb PFC=${dcb_set:-无}，两者冲突")
    descriptions+=("${interface}:trust=${trust},PFC=${qos_set:-无}")
done
[ "${#errors[@]}" -eq 0 ] || command_failed "$(join_reasons "${errors[@]}")${failures[*]:+；同时异常：$(join_reasons "${failures[@]}")}"
[ "${#failures[@]}" -eq 0 ] || fail "$(join_reasons "${failures[@]}")"
ok "MLNX RoCE QoS 正常：$(join_reasons "${descriptions[@]}")"
