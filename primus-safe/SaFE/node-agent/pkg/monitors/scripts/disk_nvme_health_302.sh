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
python3 - <<'PY'
import glob
import json
import re
import statistics
import subprocess
import sys

def done(code, message):
    prefix = {0: "0，检查通过：", 1: "1，检查失败，具体原因：", 2: "2，命令执行失败，具体原因："}[code]
    print(prefix + message)
    raise SystemExit(code)

def run_json(args):
    try:
        cp = subprocess.run(args, text=True, stdout=subprocess.PIPE,
                            stderr=subprocess.STDOUT, timeout=30)
    except (OSError, subprocess.SubprocessError) as exc:
        done(2, f"{' '.join(args)} 执行异常：{exc}")
    if cp.returncode != 0:
        done(2, f"{' '.join(args)} 执行失败（退出码 {cp.returncode}）：{' '.join(cp.stdout.split())[:500]}")
    try:
        return json.loads(cp.stdout)
    except Exception as exc:
        done(2, f"{' '.join(args)} 输出无法解析为 JSON：{exc}")

def integer(value, field, controller, allow_zero=True):
    try:
        if isinstance(value, bool):
            raise ValueError
        if isinstance(value, int):
            result = value
        elif isinstance(value, float) and value.is_integer():
            result = int(value)
        elif isinstance(value, str):
            text = value.strip().replace(',', '')
            match = re.search(r'0x[0-9a-fA-F]+|[0-9]+', text)
            if not match:
                raise ValueError
            result = int(match.group(0), 0)
        else:
            raise ValueError
    except Exception:
        done(2, f"{controller} 的 {field} 字段缺失或无法解析：{value!r}")
    if result < 0 or (not allow_zero and result == 0):
        done(2, f"{controller} 的 {field} 数值不合法：{result}")
    return result

def capacity_bytes(value, controller):
    if isinstance(value, list):
        try:
            if not value or any(not isinstance(v, int) or not 0 <= v <= 255 for v in value):
                raise ValueError
            result = int.from_bytes(bytes(value), 'little')
        except Exception:
            done(2, f"{controller} 的 tnvmcap 字节数组无法解析")
    else:
        result = integer(value, "tnvmcap", controller, allow_zero=False)
    if result <= 0:
        done(2, f"{controller} 的总物理容量为零")
    return result

def status_success(value):
    if isinstance(value, (int, float)):
        return int(value) == 0
    text = str(value).strip().lower()
    if "success" in text or "successful" in text:
        return True
    try:
        match = re.search(r'0x[0-9a-f]+|[0-9]+', text)
        return bool(match) and int(match.group(0), 0) == 0
    except Exception:
        return False

controllers = sorted(
    p.rsplit('/', 1)[-1] for p in glob.glob('/sys/class/nvme/nvme*')
    if re.fullmatch(r'nvme[0-9]+', p.rsplit('/', 1)[-1])
)
run_json(["nvme", "list", "-o", "json"])
if not controllers:
    done(0, "本节点未发现 NVMe 控制器，不适用，已跳过")

records = []
failures = []
reports = []
for controller in controllers:
    device = "/dev/" + controller
    identity = run_json(["nvme", "id-ctrl", device, "-o", "json"])
    smart = run_json(["nvme", "smart-log", device, "-o", "json"])
    errors = run_json(["nvme", "error-log", device, "-o", "json"])

    model = " ".join(str(identity.get("mn", "")).split())
    firmware = " ".join(str(identity.get("fr", "")).split())
    if not model or not firmware or "tnvmcap" not in identity:
        done(2, f"{controller} 的 Model Number、Firmware Revision 或 tnvmcap 必要字段缺失")
    capacity = capacity_bytes(identity["tnvmcap"], controller)
    for key in ("critical_warning", "media_errors", "num_err_log_entries"):
        if key not in smart:
            done(2, f"{controller} SMART 必要字段 {key} 缺失")
    critical = integer(smart["critical_warning"], "critical_warning", controller)
    media = integer(smart["media_errors"], "media_errors", controller)
    historical = integer(smart["num_err_log_entries"], "num_err_log_entries", controller)
    if critical != 0:
        failures.append(f"{controller} critical_warning={critical}")
    if media > 0:
        failures.append(f"{controller} media_errors={media}")

    entries = errors if isinstance(errors, list) else errors.get("error_log", errors.get("errors")) if isinstance(errors, dict) else None
    if not isinstance(entries, list):
        done(2, f"{controller} 的 nvme error-log 结构无法解析")
    active_errors = []
    for entry in entries:
        if not isinstance(entry, dict):
            done(2, f"{controller} 的 error-log 记录格式异常")
        count_value = entry.get("error_count", entry.get("error_count_value", 0))
        count = integer(count_value, "error_count", controller)
        if count == 0:
            continue
        status_keys = [k for k in entry if k.lower() in ("status", "status_field")]
        if len(status_keys) != 1:
            done(2, f"{controller} 的非空 error-log 缺少唯一状态字段")
        status_value = entry[status_keys[0]]
        if not status_success(status_value):
            active_errors.append(f"count={count},status={status_value}")
    if active_errors:
        failures.append(f"{controller} 当前 error-log 存在非 SUCCESS 状态：{';'.join(active_errors)}")
    elif historical > 0:
        reports.append(f"{controller} 历史 num_err_log_entries={historical}，当前无非 SUCCESS 记录")
    records.append({"controller": controller, "model": model, "firmware": firmware, "capacity": capacity})

for model in sorted({r["model"] for r in records}):
    group = [r for r in records if r["model"] == model]
    firmware_versions = sorted({r["firmware"] for r in group})
    if len(firmware_versions) > 1:
        failures.append(f"型号 {model} 固件版本不一致：" + ",".join(f"{r['controller']}={r['firmware']}" for r in group))
    baseline = statistics.median(r["capacity"] for r in group)
    for record in group:
        deviation = abs(record["capacity"] - baseline) / baseline
        reports.append(
            f"型号={model},控制器={record['controller']},容量={record['capacity']}B,"
            f"基准={baseline:g}B,偏差={deviation:.4%},固件={record['firmware']}"
        )
        if len(group) >= 2 and deviation > 0.01:
            failures.append(f"{record['controller']} 同型号容量偏差 {deviation:.4%} 超过 1%")

if failures:
    done(1, "；".join(failures) + "；详情：" + "；".join(reports))
done(0, "全部 NVMe 当前健康状态正常；" + "；".join(reports))
PY
status=$?
[ "$status" -eq 0 ] && exit 0
[ "$status" -eq 1 ] && exit 1
[ "$status" -eq 2 ] && exit 2
command_failed "NVMe 健康检查内部程序异常退出（退出码 ${status}）"
