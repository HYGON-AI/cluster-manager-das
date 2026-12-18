#!/usr/bin/env python3
"""Collect host NHC output and decide which findings node-agent reports."""

import argparse
import fcntl
import os
from pathlib import Path
import re
import stat
import subprocess
import tempfile


# Change these rules, or edit filter_findings(), to select what to report.
# None keeps all codes. Example: {"hcu_xid_81"} reports only XID 81.
KEEP_CODES = None
# Example: {"hcu_vbios_version_error"} ignores that code on all devices.
# IGNORE_CODES = set()
IGNORE_CODES = {
    "hcu_vbios_version_error",
    "hcu_driver_version_error",
    "hcu_xid_81",
    "ib_firmware_version_error",
    "bmc_network_unavailable"
}
# Example: {"ib_firmware_version_error": {"HCA0"}} ignores only HCA0.
IGNORE_DEVICES = {}

HOST_PROC = Path("/host/proc/1")
HOST_ROOT = HOST_PROC / "root"
NHC_PATH = "/usr/local/bin/run_nhc"
LOCK_PATH = HOST_ROOT / "run/lock/primusbench-run-nhc.lock"
LOG_LIMIT = 8 * 1024 * 1024
SUMMARY_LIMIT = 1200
FILTERED_MESSAGE = "3，NHC 故障全部被过滤"
RESULT_LINE = re.compile(r"^[ \t]*\[CHECK RESULT\]:[ \t]*(.*)$")
FINDING = re.compile(r"(?P<code>[A-Za-z0-9_][A-Za-z0-9_.-]*)(?P<devices>(?:\[[A-Za-z0-9_.:-]+\])*)")


def _hcu_code(code):
    # Older run_nhc releases use this prefix for HCU findings.
    return "hcu_" + code[4:] if code.startswith("dcu_") else code


def _hcu_device(device):
    if re.fullmatch(r"DCU[0-9]+", device):
        return "HCU" + device[3:]
    return device


def filter_findings(findings):
    """Apply HCU filters and preserve original findings for audit."""
    keep_codes = None if KEEP_CODES is None else {_hcu_code(code) for code in KEEP_CODES}
    ignore_codes = {_hcu_code(code) for code in IGNORE_CODES}
    ignore_devices = {}
    for code, devices in IGNORE_DEVICES.items():
        ignore_devices.setdefault(_hcu_code(code), set()).update(map(_hcu_device, devices))

    kept = []
    for finding in findings:
        code = _hcu_code(finding["code"])
        if keep_codes is not None and code not in keep_codes:
            continue
        if code in ignore_codes:
            continue
        devices = finding["devices"]
        ignored = ignore_devices.get(code, set())
        remaining = [device for device in map(_hcu_device, devices) if device not in ignored]
        if devices and not remaining:
            continue
        kept.append({**finding, "code": code, "devices": remaining})
    return kept


def parse_findings(output):
    """Read exactly one [CHECK RESULT] line. PASSED returns an empty list."""
    markers = [match[1].strip() for line in output.splitlines() if (match := RESULT_LINE.fullmatch(line))]
    if len(markers) != 1 or not markers[0]:
        raise ValueError("缺少唯一且非空的 [CHECK RESULT]")
    if markers[0] == "PASSED":
        return []
    findings = []
    for item in markers[0].split(","):
        raw = item.strip()
        match = FINDING.fullmatch(raw)
        if not match or match["code"] == "PASSED":
            raise ValueError("[CHECK RESULT] 中的故障条目格式不正确")
        findings.append({
            "code": match["code"],
            "devices": re.findall(r"\[([^\]]+)\]", match["devices"]),
            "raw": raw,
        })
    return findings


def report_result(raw, exit_code=0, truncated=False):
    if exit_code in (124, 137):
        return 2, "2，命令执行失败，具体原因：run_nhc 超时"
    if exit_code != 0:
        return 2, f"2，命令执行失败，具体原因：run_nhc 退出码 {exit_code}"
    if truncated:
        return 2, "2，命令执行失败，具体原因：run_nhc 原始输出超过大小上限"
    try:
        findings = parse_findings(raw.decode("utf-8", errors="replace"))
    except ValueError as error:
        return 2, f"2，命令执行失败，具体原因：{error}"
    if not findings:
        return 0, "0，检查通过：run_nhc PASSED"
    kept = filter_findings(findings)
    if not kept:
        return 3, FILTERED_MESSAGE
    items = [finding["code"] + "".join(f"[{device}]" for device in finding["devices"]) for finding in kept]
    summary = ", ".join(items)
    if len(summary) > SUMMARY_LIMIT:
        summary = summary[:SUMMARY_LIMIT] + "…"
    return 1, f"1，检查失败，具体原因：run_nhc {summary}"


def verify_host_executable():
    path = HOST_ROOT / NHC_PATH.lstrip("/")
    # Open without following a symlink or blocking on an unexpected FIFO.
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    with os.fdopen(fd, "rb") as stream:
        info = os.fstat(stream.fileno())
        if not stat.S_ISREG(info.st_mode) or info.st_uid != 0 or info.st_mode & 0o022 or not info.st_mode & 0o100:
            raise ValueError("宿主机 run_nhc 必须是 root 所有且组和其他用户不可写的可执行常规文件")


def save_raw_output(raw):
    node = os.environ.get("NODE_NAME", "")
    if not re.fullmatch(r"[a-z0-9](?:[-a-z0-9.]*[a-z0-9])?", node):
        raise ValueError("NODE_NAME 缺失或无效")
    state = Path(os.environ.get("NODE_AGENT_STATE_ROOT", "/var/lib/primus-node-agent"))
    directory = state / node / "nhc"
    directory.mkdir(mode=0o750, exist_ok=True)
    info = directory.lstat()
    if not stat.S_ISDIR(info.st_mode) or info.st_uid != os.geteuid() or info.st_mode & 0o022:
        raise ValueError("NHC 日志目录的类型、所有者或权限不符合要求")
    with tempfile.NamedTemporaryFile(dir=directory, prefix=".run_nhc.", delete=False) as stream:
        path = Path(stream.name)
        try:
            stream.write(raw)
            stream.flush()
            os.fsync(stream.fileno())
            path.replace(directory / "run_nhc.log")
        finally:
            path.unlink(missing_ok=True)


def collect_output():
    command = [
        "/usr/bin/timeout", "--foreground", "--signal=TERM", "--kill-after=10s", "300s",
        "/usr/bin/nsenter",
        "--mount=/host/proc/1/ns/mnt", "--uts=/host/proc/1/ns/uts",
        "--ipc=/host/proc/1/ns/ipc", "--net=/host/proc/1/ns/net",
        "--root=/host/proc/1/root", "--wd=/host/proc/1/root", "--", NHC_PATH,
    ]
    env = {
        "PATH": "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
        "LC_ALL": "C", "LANG": "C", "HOME": "/root",
    }
    captured = bytearray()
    truncated = False
    with subprocess.Popen(command, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                          stderr=subprocess.STDOUT, env=env) as child:
        for chunk in iter(lambda: child.stdout.read(65536), b""):
            remaining = LOG_LIMIT - len(captured)
            truncated = truncated or len(chunk) > remaining
            captured.extend(chunk[:remaining])
        return bytes(captured), child.wait(), truncated


def run_host_nhc():
    lock = os.open(LOCK_PATH, os.O_CREAT | os.O_RDWR | os.O_CLOEXEC | os.O_NOFOLLOW | os.O_NONBLOCK, 0o644)
    try:
        info = os.fstat(lock)
        if not stat.S_ISREG(info.st_mode) or info.st_uid != 0 or info.st_mode & 0o022:
            raise ValueError("NHC 锁文件的类型、所有者或权限不符合要求")
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            raise ValueError("宿主机已有 NHC 检测在运行") from None
        verify_host_executable()
        raw, exit_code, truncated = collect_output()
        save_raw_output(raw)
        return report_result(raw, exit_code, truncated)
    finally:
        os.close(lock)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    modes = parser.add_mutually_exclusive_group(required=True)
    modes.add_argument("--run", action="store_true")
    modes.add_argument("--parse-log", type=Path, metavar="FILE", help="只解析已有日志")
    args = parser.parse_args()
    try:
        if args.parse_log is not None:
            with args.parse_log.open("rb") as stream:
                raw = stream.read(LOG_LIMIT + 1)
            code, message = report_result(raw[:LOG_LIMIT], truncated=len(raw) > LOG_LIMIT)
        else:
            code, message = run_host_nhc()
    except (OSError, ValueError) as error:
        code, message = 2, f"2，命令执行失败，具体原因：{error}"
    print(message)
    return code


if __name__ == "__main__":
    raise SystemExit(main())
