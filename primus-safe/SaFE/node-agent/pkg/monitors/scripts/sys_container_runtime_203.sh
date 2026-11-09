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
service_state=""
service_is_active() {
    local unit="$1" output rc
    output="$(LC_ALL=C systemctl is-active "${unit}.service" 2>&1)"
    rc=$?
    service_state="$(single_line "$output")"
    if [ "$rc" -eq 0 ] && [ "$output" = "active" ]; then
        return 0
    fi
    case "$output" in
        inactive|failed|activating|deactivating|maintenance|unknown|not-found) return 1 ;;
        *) command_failed "无法查询 ${unit}.service 状态（退出码 ${rc}）：${service_state}" ;;
    esac
}
[ "$#" -eq 0 ] || command_failed "本脚本不接受位置参数"

if [ "${PRIMUS_SAFE_HOST_CONTEXT:-0}" != "1" ]; then
    command -v nsenter >/dev/null 2>&1 || command_failed "未找到 nsenter 命令"
    [ -r /proc/1/ns/mnt ] || command_failed "无法访问宿主机 PID 1 namespace"
    [ -r /proc/1/ns/net ] || command_failed "无法访问宿主机 PID 1 network namespace"
    payload="$(cat -- "$0" 2>&1)" || command_failed "无法读取当前脚本以进入宿主机 namespace"
    output="$(PRIMUS_SAFE_HOST_CONTEXT=1 nsenter --target 1 --mount --pid --net -- /bin/bash -s <<< "$payload" 2>&1)"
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

require_command ps; require_command systemctl; require_command grep; require_command pgrep; require_command awk
kubelet_pid="$(ps -eo pid=,comm= | awk '$2=="kubelet"{print $1; exit}')"
[[ "$kubelet_pid" =~ ^[1-9][0-9]*$ ]] || fail "宿主机未发现 kubelet 进程"
mapfile -d '' -t kubelet_args < "/proc/${kubelet_pid}/cmdline" 2>/dev/null || command_failed "无法读取 kubelet cmdline"
[ "${#kubelet_args[@]}" -gt 0 ] || command_failed "kubelet cmdline 为空"

endpoint_records=()
config_records=()
for ((i=0; i<${#kubelet_args[@]}; i++)); do
    arg="${kubelet_args[$i]}"
    case "$arg" in
        --container-runtime-endpoint=*) endpoint_records+=("${arg#*=}") ;;
        --container-runtime-endpoint)
            ((i + 1 < ${#kubelet_args[@]})) || command_failed "kubelet --container-runtime-endpoint 缺少参数"
            endpoint_records+=("${kubelet_args[$((i + 1))]}")
            i=$((i + 1))
            ;;
        --config=*) config_records+=("${arg#*=}") ;;
        --config)
            ((i + 1 < ${#kubelet_args[@]})) || command_failed "kubelet --config 缺少参数"
            config_records+=("${kubelet_args[$((i + 1))]}")
            i=$((i + 1))
            ;;
    esac
done

# CRI endpoint 以正在运行的 kubelet cmdline 为准；仅当 cmdline 未指定时才读取它实际使用的 config。
if [ "${#endpoint_records[@]}" -eq 0 ]; then
    declare -A config_seen=()
    configs=()
    for path in "${config_records[@]}"; do
        [ -n "$path" ] || continue
        if [ -z "${config_seen[$path]+x}" ]; then
            configs+=("$path")
            config_seen["$path"]=1
        fi
    done
    [ "${#configs[@]}" -le 1 ] || command_failed "kubelet cmdline 中发现多个不同 --config，无法可靠确定生效配置"
    config_path="${configs[0]:-/var/lib/kubelet/config.yaml}"
    [ -r "$config_path" ] || command_failed "无法读取 kubelet 实际 config：${config_path}"
    while IFS= read -r endpoint; do
        [ -n "$endpoint" ] && endpoint_records+=("$endpoint")
    done < <(LC_ALL=C awk '
        /^[[:space:]]*containerRuntimeEndpoint[[:space:]]*:/ {
            line=$0
            sub(/^[[:space:]]*containerRuntimeEndpoint[[:space:]]*:[[:space:]]*/, "", line)
            sub(/[[:space:]]+#.*$/, "", line)
            gsub(/^[[:space:]\047\"]+|[[:space:]\047\"]+$/, "", line)
            if (line != "") print line
        }
    ' "$config_path" 2>/dev/null)
fi

declare -A endpoint_seen=()
endpoints=()
for endpoint in "${endpoint_records[@]}"; do
    endpoint="${endpoint#unix://}"
    [ -n "$endpoint" ] || continue
    if [ -z "${endpoint_seen[$endpoint]+x}" ]; then
        endpoints+=("$endpoint")
        endpoint_seen["$endpoint"]=1
    fi
done
[ "${#endpoints[@]}" -eq 1 ] || command_failed "无法从 kubelet 实际配置唯一确定 CRI socket（发现 ${#endpoints[@]} 个：${endpoints[*]:-无}）"
endpoint="${endpoints[0]}"
runtime=""; service=""; process=""
service_candidates=()
case "$endpoint" in
    *containerd*) runtime=containerd; process=containerd; service_candidates=(containerd) ;;
    *crio*|*cri-o*) runtime=CRI-O; process=crio; service_candidates=(crio) ;;
    *cri-dockerd*|*cri-docker.sock)
        runtime=cri-dockerd
        process=cri-dockerd
        # 不检查 docker.service/dockerd/docker.sock；仅检查 kubelet 实际选中的 CRI 适配器。
        service_candidates=(cri-docker cri-dockerd)
        ;;
    *dockershim*|*/docker.sock)
        command_failed "kubelet 实际使用不受支持的旧 Docker/dockershim CRI socket：${endpoint}；不会回退检查偶然安装的 Docker"
        ;;
    *) command_failed "kubelet 实际 CRI socket 不是可识别的 containerd、CRI-O 或 cri-dockerd：${endpoint}" ;;
esac

if service_is_active kubelet; then
    :
else
    fail "kubelet.service 状态为 ${service_state}"
fi

inactive_services=()
for candidate in "${service_candidates[@]}"; do
    if service_is_active "$candidate"; then
        service="$candidate"
        break
    fi
    inactive_services+=("${candidate}.service=${service_state}")
done
[ -n "$service" ] || fail "kubelet 使用 ${runtime}，但对应 service 未运行：$(join_reasons "${inactive_services[@]}")"

pgrep -x "$process" >/dev/null 2>&1
rc=$?
case "$rc" in
    0) ;;
    1) fail "${service}.service active，但未发现 ${process} 进程" ;;
    *) command_failed "查询 ${process} 进程失败（退出码 ${rc}）" ;;
esac
[ -S "$endpoint" ] || fail "kubelet 使用 ${runtime}，但 CRI socket ${endpoint} 不存在或不是 Unix socket"
[ -r /proc/net/unix ] || command_failed "无法读取宿主机 /proc/net/unix 以确认 CRI socket 监听状态"
socket_state="$(LC_ALL=C awk -v target="$endpoint" '
    NR == 1 { next }
    $8 == target {
        seen = 1
        if ($4 == "00010000" && $6 == "01") listening = 1
    }
    END {
        if (listening) print "listening"
        else if (seen) print "not-listening"
        else print "absent"
    }
' /proc/net/unix 2>&1)"
rc=$?
[ "$rc" -eq 0 ] || command_failed "解析宿主机 /proc/net/unix 失败（退出码 ${rc}）：$(single_line "$socket_state")"
case "$socket_state" in
    listening) ;;
    not-listening|absent) fail "CRI socket ${endpoint} 存在但未监听" ;;
    *) command_failed "无法解析 CRI socket ${endpoint} 的监听状态：$(single_line "$socket_state")" ;;
esac
if command -v crictl >/dev/null 2>&1; then info="$(LC_ALL=C crictl --runtime-endpoint "unix://${endpoint}" info 2>&1)"; rc=$?; [ "$rc" -eq 0 ] || fail "crictl 无法连接 ${runtime}：$(single_line "$info")"; fi
ok "kubelet 使用 ${runtime}；kubelet.service、${service}.service、${process} 进程和 CRI socket ${endpoint} 均正常"
