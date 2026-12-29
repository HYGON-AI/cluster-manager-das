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

require_command nvme
require_command python3
list_json="$(LC_ALL=C nvme list -o json 2>&1)"; status=$?
[ "$status" -eq 0 ] || command_failed "nvme list 执行失败（退出码 ${status}）：$(single_line "$list_json")"
python3 -c 'import json,sys; json.load(sys.stdin)' <<< "$list_json" >/dev/null 2>&1 || command_failed "nvme list 输出不是有效 JSON"
list_devices="$(python3 -c 'import json,re,sys
try:
 data=json.load(sys.stdin); devices=data["Devices"]
 if not isinstance(devices,list): raise ValueError()
 names=[]
 for item in devices:
  if not isinstance(item,dict): raise ValueError()
  path=str(item.get("DevicePath", "")).strip()
  match=re.fullmatch(r"/dev/(nvme[0-9]+)n[0-9]+", path)
  if not match: raise ValueError()
  names.append(match.group(1))
 print("\n".join(sorted(set(names))))
except Exception: raise SystemExit(2)' <<< "$list_json")" || command_failed "nvme list JSON 缺少可解析的 Devices 数组"
controllers=()
for path in /sys/class/nvme/nvme*; do
    [ -e "$path" ] || continue
    name="${path##*/}"
    [[ "$name" =~ ^nvme[0-9]+$ ]] && controllers+=("$name")
done
if [ "${#controllers[@]}" -eq 0 ]; then
    [ -z "$list_devices" ] || command_failed "nvme list 发现设备，但 /sys/class/nvme 未发现控制器：$(single_line "$list_devices")"
    ok "本节点未发现 NVMe 控制器，不适用，已跳过"
fi
for listed_controller in $list_devices; do
    found=0
    for controller in "${controllers[@]}"; do
        [ "$listed_controller" = "$controller" ] && found=1
    done
    [ "$found" -eq 1 ] || command_failed "nvme list 发现 ${listed_controller}，但 sysfs 控制器集合中不存在"
done
for controller in "${controllers[@]}"; do
    device="/dev/${controller}"
    [ -e "$device" ] || command_failed "sysfs 发现 ${controller}，但 Pod 内缺少设备节点 ${device}"
    identity="$(LC_ALL=C nvme id-ctrl "$device" -o json 2>&1)"; status=$?
    [ "$status" -eq 0 ] || command_failed "nvme id-ctrl ${device} 执行失败（退出码 ${status}）：$(single_line "$identity")"
    python3 -c 'import json,sys; json.load(sys.stdin)' <<< "$identity" >/dev/null 2>&1 || command_failed "nvme id-ctrl ${device} 输出不是有效 JSON"
done
ok "动态发现 ${#controllers[@]} 个 NVMe 控制器：$(join_reasons "${controllers[@]}")"
