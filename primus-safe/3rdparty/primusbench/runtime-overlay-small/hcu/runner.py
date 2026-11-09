"""Safe, non-interactive suite runner used by guided PrimusBench workloads."""

from __future__ import annotations

import json
import os
import re
import signal
import shutil
import socket
import statistics
import subprocess
import sys
import tempfile
import time
from datetime import datetime
from pathlib import Path
from stat import S_ISREG
from typing import Any, Callable, Mapping

from .protocol import CheckResult, InputError, Status, utc_now
from .thresholds import load_json, rate_model


CommandRunner = Callable[..., subprocess.CompletedProcess[str]]
METRIC_PATTERN = re.compile(r"PRIMUSBENCH_METRIC\s+([A-Za-z0-9_.-]+)=([0-9]+(?:\.[0-9]+)?)")
NHC_EXCHANGE_DIR = Path("/var/run/primusbench-nhc")
NHC_METADATA_LIMIT = 64 * 1024
NHC_LOG_LIMIT = 8 * 1024 * 1024
NHC_RESULT_MARKER = re.compile(r"^\s*\[CHECK RESULT\]:\s*(.*?)\s*$", re.MULTILINE)
NHC_OUTCOMES = {
    "completed",
    "missing",
    "identity_mismatch",
    "locked",
    "timeout",
    "nonzero",
    "wrapper_error",
}


def _required_stage_port(name: str) -> int:
    raw = os.environ.get(name, "")
    try:
        port = int(raw)
    except ValueError as error:
        raise InputError(f"{name} must be an allocator-reserved port") from error
    if port < 1024 or port > 65535:
        raise InputError(f"{name} must be an allocator-reserved port")
    return port


def _command(
    argv: list[str],
    *,
    timeout: int,
    run: CommandRunner = subprocess.run,
    env: Mapping[str, str] | None = None,
    log_path: Path | None = None,
) -> subprocess.CompletedProcess[str]:
    deadline = float(os.environ.get("PRIMUSBENCH_STAGE_DEADLINE_EPOCH", "0") or 0)
    if deadline > 0:
        remaining = max(0, int(deadline - time.time()))
        if remaining <= 0:
            raise subprocess.TimeoutExpired(argv, timeout)
        timeout = min(timeout, remaining)
    # Preserve dependency-injected subprocess.run for unit tests. Production
    # execution streams directly to the 0644 log and owns an independent
    # process group so a deadline can terminate torchrun and all descendants.
    if run is not subprocess.run:
        completed = run(
            argv, check=False, capture_output=True, text=True, timeout=timeout,
            env=dict(env) if env is not None else None,
        )
        if log_path is not None:
            log_path.parent.mkdir(parents=True, exist_ok=True)
            log_path.write_text(completed.stdout + completed.stderr, encoding="utf-8", errors="replace")
            os.chmod(log_path, 0o644)
        return completed
    if log_path is None:
        return subprocess.run(
            argv, check=False, capture_output=True, text=True, timeout=timeout,
            env=dict(env) if env is not None else None, start_new_session=True,
        )
    log_path.parent.mkdir(parents=True, exist_ok=True)
    with log_path.open("w", encoding="utf-8", errors="replace") as stream:
        os.chmod(log_path, 0o644)
        process = subprocess.Popen(
            argv, stdout=stream, stderr=subprocess.STDOUT, text=True,
            env=dict(env) if env is not None else None, start_new_session=True,
        )
        try:
            return_code = process.wait(timeout=timeout)
        except subprocess.TimeoutExpired:
            os.killpg(process.pid, signal.SIGTERM)
            try:
                process.wait(timeout=30)
            except subprocess.TimeoutExpired:
                os.killpg(process.pid, signal.SIGKILL)
                process.wait(timeout=30)
            raise
    output = log_path.read_text(encoding="utf-8", errors="replace")
    return subprocess.CompletedProcess(argv, return_code, output, "")


def _binary(names: tuple[str, ...]) -> str | None:
    for name in names:
        found = shutil.which(name)
        if found:
            return found
    return None


def _regular_file(path: Path, maximum: int) -> os.stat_result:
    """Return a no-follow stat for a bounded regular file."""
    metadata = path.lstat()
    if not S_ISREG(metadata.st_mode) or path.is_symlink():
        raise ValueError(f"{path.name} is not a regular file")
    if metadata.st_size < 0 or metadata.st_size > maximum:
        raise ValueError(f"{path.name} exceeds {maximum} bytes")
    return metadata


def _utc_timestamp(value: Any, name: str) -> str:
    if not isinstance(value, str) or not value.endswith(("Z", "+00:00")):
        raise ValueError(f"{name} must be a UTC timestamp")
    datetime.fromisoformat(value.replace("Z", "+00:00"))
    return value


def _copy_nofollow_0644(source: Path, target: Path) -> None:
    source_stat = _regular_file(source, NHC_LOG_LIMIT)
    target.parent.mkdir(parents=True, exist_ok=True)
    descriptor, temporary = tempfile.mkstemp(prefix=f".{target.name}.", dir=str(target.parent))
    source_descriptor = os.open(source, os.O_RDONLY | getattr(os, "O_NOFOLLOW", 0))
    try:
        opened = os.fstat(source_descriptor)
        if (opened.st_dev, opened.st_ino, opened.st_size) != (
            source_stat.st_dev,
            source_stat.st_ino,
            source_stat.st_size,
        ):
            raise ValueError("run_nhc.log changed before it was copied")
        with os.fdopen(descriptor, "wb") as destination, os.fdopen(source_descriptor, "rb") as stream:
            source_descriptor = -1
            shutil.copyfileobj(stream, destination, length=1024 * 1024)
            destination.flush()
            os.fsync(destination.fileno())
        # Re-check the source identity so a replaced exchange artifact is not
        # silently imported after validation.
        after = source.lstat()
        if (after.st_dev, after.st_ino, after.st_size) != (
            source_stat.st_dev,
            source_stat.st_ino,
            source_stat.st_size,
        ):
            raise ValueError("run_nhc.log changed while it was copied")
        os.chmod(temporary, 0o644)
        os.replace(temporary, target)
        os.chmod(target, 0o644)
    finally:
        if source_descriptor >= 0:
            os.close(source_descriptor)
        if os.path.exists(temporary):
            os.unlink(temporary)


def _run_nhc_direct(*, log_dir: Path) -> CheckResult:
    """Run host NHC from the unified privileged runtime container."""
    started = utc_now()
    target_log = log_dir / "run_nhc.log"
    argv = ["nsenter", "--target", "1", "--mount", "--uts", "--ipc", "--net", "--pid", "--", "/usr/local/bin/run_nhc"]
    cap_eff = ""
    try:
        for line in Path("/proc/self/status").read_text(encoding="utf-8", errors="replace").splitlines():
            if line.startswith("CapEff:"):
                cap_eff = line.split()[1]
                break
    except OSError:
        pass
    try:
        if cap_eff and not (int(cap_eff, 16) & (1 << 21)):
            target_log.parent.mkdir(parents=True, exist_ok=True)
            target_log.write_text("run_nhc skipped: CAP_SYS_ADMIN is unavailable in this workload\n", encoding="utf-8")
            return CheckResult("health.run_nhc", "health", Status.UNRATED, "host NHC unavailable: CAP_SYS_ADMIN is missing", log_path=str(target_log), started_at=started, finished_at=utc_now())
        completed = _command(argv, timeout=int(os.environ.get("PRIMUSBENCH_HEALTH_TIMEOUT_SECONDS", "600") or "600"), env={**os.environ, "LC_ALL": "C"}, log_path=target_log)
        raw = target_log.read_text(encoding="utf-8", errors="replace") if target_log.is_file() else ""
        markers = NHC_RESULT_MARKER.findall(raw)
        if completed.returncode == 0 and len(markers) == 1 and markers[0].strip() == "PASSED":
            status, summary = Status.HEALTHY, "run_nhc passed"
        elif completed.returncode == 0 and len(markers) == 1:
            status, summary = Status.FAILED, f"run_nhc detected a fault: {' '.join(markers[0].split())[:512]}"
        else:
            status, summary = Status.FAILED, f"run_nhc exited {completed.returncode}"
        return CheckResult("health.run_nhc", "health", status, summary, log_path=str(target_log), started_at=started, finished_at=utc_now())
    except subprocess.TimeoutExpired:
        return CheckResult("health.run_nhc", "health", Status.TIMEOUT, "run_nhc timed out", log_path=str(target_log) if target_log.is_file() else None, started_at=started, finished_at=utc_now())
    except (OSError, ValueError) as error:
        return CheckResult("health.run_nhc", "health", Status.FAILED, f"run_nhc execution failed: {str(error)[:512]}", log_path=str(target_log) if target_log.is_file() else None, started_at=started, finished_at=utc_now())


def _run_nhc_result(*, log_dir: Path) -> CheckResult:
    """Import the bounded artifact emitted by the trusted NHC init container."""
    started = utc_now()
    target_log = log_dir / "run_nhc.log"
    metadata_path = NHC_EXCHANGE_DIR / "result.json"
    source_log = NHC_EXCHANGE_DIR / "run_nhc.log"
    if not metadata_path.exists():
        return _run_nhc_direct(log_dir=log_dir)
    try:
        _regular_file(metadata_path, NHC_METADATA_LIMIT)
        metadata = json.loads(metadata_path.read_text(encoding="utf-8"))
        if not isinstance(metadata, dict) or metadata.get("schemaVersion") != "primusbench.nhc/v1":
            raise ValueError("unsupported NHC artifact schema")
        outcome = metadata.get("outcome")
        if outcome not in NHC_OUTCOMES:
            raise ValueError("invalid NHC outcome")
        started = _utc_timestamp(metadata.get("startedAt"), "startedAt")
        finished = _utc_timestamp(metadata.get("finishedAt"), "finishedAt")
        exit_code = metadata.get("exitCode")
        captured = metadata.get("capturedBytes")
        total = metadata.get("totalBytes")
        truncated = metadata.get("truncated")
        if exit_code is not None and (isinstance(exit_code, bool) or not isinstance(exit_code, int)):
            raise ValueError("invalid NHC exitCode")
        if any(isinstance(item, bool) or not isinstance(item, int) or item < 0 for item in (captured, total)):
            raise ValueError("invalid NHC byte counts")
        if not isinstance(truncated, bool) or captured > NHC_LOG_LIMIT or total < captured:
            raise ValueError("inconsistent NHC byte counts")
        source_stat = _regular_file(source_log, NHC_LOG_LIMIT)
        if source_stat.st_size != captured or truncated != (total > captured):
            raise ValueError("NHC log does not match its metadata")
        _copy_nofollow_0644(source_log, target_log)
        raw = target_log.read_text(encoding="utf-8", errors="replace")
        if outcome != "completed" or exit_code != 0 or truncated:
            return CheckResult(
                "health.run_nhc", "health", Status.UNRATED,
                f"run_nhc execution unavailable: {outcome}", log_path=str(target_log),
                started_at=started, finished_at=finished,
            )
        markers = NHC_RESULT_MARKER.findall(raw)
        if len(markers) != 1 or not markers[0].strip():
            return CheckResult(
                "health.run_nhc", "health", Status.UNRATED,
                "run_nhc returned an ambiguous result marker", log_path=str(target_log),
                started_at=started, finished_at=finished,
            )
        result = " ".join(markers[0].split())[:512]
        if result == "PASSED":
            status, summary = Status.HEALTHY, "run_nhc passed"
        else:
            status, summary = Status.FAILED, f"run_nhc detected a fault: {result}"
        return CheckResult(
            "health.run_nhc", "health", status, summary, log_path=str(target_log),
            started_at=started, finished_at=finished,
        )
    except (OSError, ValueError, TypeError, json.JSONDecodeError, UnicodeError) as error:
        return CheckResult(
            "health.run_nhc", "health", Status.UNRATED,
            f"run_nhc result unavailable: {str(error)[:512]}",
            log_path=str(target_log) if target_log.is_file() else None,
            started_at=started, finished_at=utc_now(),
        )


def run_health(*, log_dir: Path, run: CommandRunner = subprocess.run) -> list[CheckResult]:
    """Run the immutable, container-safe health manifest serially."""
    manifest_path = Path(__file__).with_name("checks") / "health" / "manifest.json"
    try:
        manifest = json.loads(manifest_path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError) as error:
        return [CheckResult("health.manifest", "health", Status.FAILED, f"invalid health manifest: {error}")]
    results: list[CheckResult] = []
    log_dir.mkdir(parents=True, exist_ok=True)
    # The diagnostic files remain 0644 as requested, while the owning health
    # directory prevents disclosure through the otherwise shared result tree.
    if getattr(os, "geteuid", lambda: -1)() == 0:
        os.chown(log_dir, -1, 1056)
    os.chmod(log_dir, 0o2750)
    results.append(_run_nhc_result(log_dir=log_dir))
    for item in manifest.get("checks", []):
        started = utc_now()
        name = str(item.get("name", "invalid"))
        script = (manifest_path.parent / str(item.get("script", ""))).resolve()
        log_path = log_dir / f"{name}.log"
        if manifest_path.parent.resolve() not in script.parents or not script.is_file():
            results.append(CheckResult(name, "health", Status.FAILED, "required health script is absent", log_path=str(log_path), started_at=started, finished_at=utc_now()))
            continue
        try:
            completed = _command(
                ["/bin/bash", str(script)], timeout=int(item.get("timeoutSeconds", 30)),
                run=run, env={**os.environ, "LC_ALL": "C"}, log_path=log_path,
            )
            raw = (completed.stdout + completed.stderr).strip()
            statuses = {0: Status.HEALTHY, 1: Status.FAILED, 2: Status.WARNING}
            status = statuses.get(completed.returncode, Status.FAILED)
            summary = {0: "check passed", 1: "check detected a fault", 2: "check returned unknown/unsupported evidence"}.get(completed.returncode, f"check exited {completed.returncode}")
            results.append(CheckResult(name, "health", status, summary, evidence=[raw[-2000:]] if raw else [], log_path=str(log_path), started_at=started, finished_at=utc_now()))
        except subprocess.TimeoutExpired:
            results.append(CheckResult(name, "health", Status.FAILED, "health check timed out", log_path=str(log_path), started_at=started, finished_at=utc_now()))

    adapters = sorted(item.name for item in Path("/sys/class/infiniband").glob("shca_*") if item.is_dir())
    expected = [f"shca_{index}" for index in range(4)]
    results.append(CheckResult(
        "rdma.driver-family", "health",
        Status.HEALTHY if adapters == expected else Status.FAILED,
        f"expected {expected}; detected {adapters}",
        metrics={"expectedAdapters": expected, "detectedAdapters": adapters},
        started_at=utc_now(), finished_at=utc_now(),
    ))
    return results


def run_compute(*, log_path: Path, run: CommandRunner = subprocess.run) -> CheckResult:
    started = utc_now()
    code = r'''
import json, os, time, torch
if not torch.cuda.is_available():
    raise RuntimeError("ROCm/HCU is not available through torch.cuda")
count = torch.cuda.device_count()
expected = int(os.environ.get("PRIMUSBENCH_ASSIGNED_HCU_COUNT", "0"))
if expected <= 0 or count != expected:
    raise RuntimeError(f"allocation proof mismatch: torch={count}, assigned={expected}")
size = int(os.environ.get("PRIMUSBENCH_COMPUTE_MATRIX", "4096"))
iterations = int(os.environ.get("PRIMUSBENCH_COMPUTE_ITERS", "10"))
values = []
bandwidth_values = []
for device in range(count):
    torch.cuda.set_device(device)
    a = torch.randn((size, size), device="cuda", dtype=torch.float16)
    b = torch.randn((size, size), device="cuda", dtype=torch.float16)
    for _ in range(3): torch.mm(a, b)
    torch.cuda.synchronize()
    begin = time.perf_counter()
    for _ in range(iterations): torch.mm(a, b)
    torch.cuda.synchronize()
    elapsed = time.perf_counter() - begin
    values.append((2 * size ** 3 * iterations) / elapsed / 1e12)
    elements = int(os.environ.get("PRIMUSBENCH_MEMORY_ELEMENTS", str(64 * 1024 * 1024)))
    source = torch.randn(elements, device="cuda", dtype=torch.float32)
    target = torch.empty_like(source)
    for _ in range(3): target.copy_(source)
    torch.cuda.synchronize()
    begin = time.perf_counter()
    for _ in range(iterations): target.copy_(source)
    torch.cuda.synchronize()
    elapsed = time.perf_counter() - begin
    bandwidth_values.append((source.numel() * source.element_size() * 2 * iterations) / elapsed / 1e9)
print("PRIMUSBENCH_METRIC aggregate_tflops=" + str(sum(values)))
print("PRIMUSBENCH_METRIC aggregate_memory_gbps=" + str(sum(bandwidth_values)))
print(json.dumps({"perDeviceTflops": values, "perDeviceMemoryGBps": bandwidth_values, "deviceCount": count}))
'''
    try:
        completed = _command([sys.executable, "-c", code], timeout=600, run=run, log_path=log_path)
    except subprocess.TimeoutExpired:
        return CheckResult("hcu.compute", "compute", Status.TIMEOUT, "compute stage exceeded its execution deadline", log_path=str(log_path), started_at=started, finished_at=utc_now())
    metrics = _parse_metrics(completed.stdout)
    return CheckResult(
        "hcu.compute",
        "compute",
        Status.UNRATED if completed.returncode == 0 else Status.FAILED,
        "compute measurement completed; historical baseline is evaluated by the service" if completed.returncode == 0 else f"compute test exited {completed.returncode}",
        metrics=metrics,
        log_path=str(log_path),
        started_at=started,
        finished_at=utc_now(),
    )


def _mpi_hostnames(*, required: bool = False) -> list[str]:
    raw = os.environ.get("PRIMUSBENCH_MPI_HOSTS", "").strip()
    if not raw and required:
        raise InputError("PRIMUSBENCH_MPI_HOSTS is required for multi-node network")
    if not raw:
        raw = os.environ.get("PRIMUSBENCH_GROUP_NODES", "").strip()
    if raw.startswith("["):
        try:
            values = json.loads(raw)
        except (TypeError, ValueError) as error:
            raise InputError(f"invalid PRIMUSBENCH_MPI_HOSTS: {error}") from error
    else:
        values = [item.strip() for item in re.split(r"[,\s]+", raw) if item.strip()]
    if not isinstance(values, list):
        raise InputError("PRIMUSBENCH_MPI_HOSTS must be a list or comma-separated host list")
    if not values:
        if required:
            raise InputError("PRIMUSBENCH_MPI_HOSTS is required for multi-node network")
        values = [os.environ.get("NODE_NAME", os.environ.get("HOSTNAME", "")).strip()]
    hosts = [str(item).strip() for item in values if str(item).strip()]
    if not hosts or any(any(ch in host for ch in "/\\'\";|&$") for host in hosts):
        raise InputError("PRIMUSBENCH_MPI_HOSTS contains an invalid hostname")
    return hosts


def _parse_rccl_table(text: str) -> dict[str, float]:
    header = None
    for line in text.splitlines():
        tokens = [token.lstrip("#").lower() for token in line.split() if token != "#"]
        if "algbw" in tokens and "busbw" in tokens:
            header = tokens
            break
    if header is None:
        raise ValueError("RCCL output has no algbw/busbw table header")
    ai, bi = header.index("algbw"), header.index("busbw")
    maxima = {"algbw": (-1.0, 0), "busbw": (-1.0, 0)}
    for line in text.splitlines():
        fields = line.split()
        if not fields or not re.fullmatch(r"\d+", fields[0]) or len(fields) <= max(ai, bi):
            continue
        try:
            size, algbw, busbw = int(fields[0]), float(fields[ai]), float(fields[bi])
        except ValueError:
            continue
        if algbw > maxima["algbw"][0]: maxima["algbw"] = (algbw, size)
        if busbw > maxima["busbw"][0]: maxima["busbw"] = (busbw, size)
    if maxima["algbw"][0] < 0 or maxima["busbw"][0] < 0:
        raise ValueError("RCCL output has no numeric algbw/busbw rows")
    return {"maxAlgbwGBps": maxima["algbw"][0], "maxBusbwGBps": maxima["busbw"][0],
            "maxAlgbwMessageBytes": maxima["algbw"][1], "maxBusbwMessageBytes": maxima["busbw"][1]}


def _mpi_host_script(path: Path, hosts: list[str], slots: int) -> None:
    host_arg = ",".join(f"{host}:{slots}" for host in hosts)
    np = len(hosts) * slots
    text = f"""#!/usr/bin/env bash
set -uo pipefail
operation="${{1:?operation}}"
hosts="{host_arg}"
np="{np}"
source /etc/profile.d/modules.sh
module purge
module load compiler/dtk/26.04
module load mpi/openmpi/5.0.10-gcc8.5.0-shca
if [[ "$operation" == all_reduce ]]; then binary=all_reduce_perf
elif [[ "$operation" == all_to_all ]]; then binary=alltoall_perf
else echo "unknown operation: $operation" >&2; exit 2
fi
exec mpirun -np "$np" -H "$hosts" --bind-to none bash -lc '
set -euo pipefail
source /etc/profile.d/modules.sh
module purge
module load compiler/dtk/26.04
module load mpi/openmpi/5.0.10-gcc8.5.0-shca
module load app/rccl/shca_rdma_plugins/v8
module load app/rccl/tests
export NCCL_TOPO_FILE="${{NCCL_TOPO_FILE:-/opt/hpc/software/app/rccl/topos/508/built-in-508-topo-input-tj-default.xml}}"
export NCCL_IB_DISABLE=0
export NCCL_IB_HCA="${{NCCL_IB_HCA:-shca_0,shca_1,shca_2,shca_3}}"
export NCCL_CROSS_NIC=0
exec "$1" -b 1M -e 2G -f 2 -g 1
' bash "$binary"
"""
    path.write_text(text, encoding="utf-8"); os.chmod(path, 0o755)


def _network_output_root(log_dir: Path) -> Path: return log_dir.parents[2]
def _network_marker(root: Path, operation: str) -> Path: return root / f".mpi-{operation}.json"


def _wait_network_marker(marker: Path, operation: str, timeout: int) -> dict[str, Any]:
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        try: return json.loads(marker.read_text(encoding="utf-8"))
        except (FileNotFoundError, json.JSONDecodeError): time.sleep(1)
    raise subprocess.TimeoutExpired(["mpi", operation], timeout)


def _stage_host_ssh_key() -> str:
    source_key = os.environ.get(
        "PRIMUSBENCH_HOST_SSH_KEY",
        "/run/primusbench-ssh/id_rsa",
    )
    staged_key = Path("/tmp/primusbench-id_rsa")
    shutil.copyfile(source_key, staged_key)
    os.chmod(staged_key, 0o600)
    return str(staged_key)


def _run_mpi_collective(operation: str, *, log_dir: Path, hosts: list[str], slots: int,
                        rank: int, timeout: int, run: CommandRunner, launcher: str) -> CheckResult:
    root, marker = _network_output_root(log_dir), _network_marker(_network_output_root(log_dir), operation)
    started, log_path = utc_now(), log_dir / f"{operation}.log"
    if rank != 0:
        try:
            value = _wait_network_marker(marker, operation, timeout)
            return CheckResult(f"rdma.rccl.{operation}", "network", Status(value.get("status", "FAILED")),
                f"{operation} completed by launcher; metrics are stored in rank 0 report", log_path=str(log_path), started_at=started, finished_at=utc_now())
        except subprocess.TimeoutExpired:
            return CheckResult(f"rdma.rccl.{operation}", "network", Status.TIMEOUT, f"{operation} launcher marker timed out", log_path=str(log_path), started_at=started, finished_at=utc_now())
    script = root / "mpi-host-run.sh"; _mpi_host_script(script, hosts, slots)
    key, user = _stage_host_ssh_key(), os.environ.get("PRIMUSBENCH_HOST_SSH_USER", "zhaoyu")
    launcher = launcher.strip()
    if not launcher: raise InputError("PRIMUSBENCH_MPI_LAUNCHER_HOST is required")
    argv = ["ssh", "-F", "/dev/null", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=no", "-o", "IdentitiesOnly=yes", "-o", "ConnectTimeout=10", "-i", key, f"{user}@{launcher}", "bash", str(script), operation]
    try:
        completed = _command(argv, timeout=timeout, run=run, env=os.environ, log_path=log_path)
        status, metrics, summary = Status.UNRATED, {}, f"{operation} measurement completed"
        if completed.returncode != 0: status, summary = Status.FAILED, f"{operation} exited {completed.returncode}"
        else:
            try: metrics = _parse_rccl_table(log_path.read_text(encoding="utf-8", errors="replace"))
            except (OSError, ValueError) as error: status, summary = Status.FAILED, f"{operation} output parse failed: {error}"
        result = CheckResult(f"rdma.rccl.{operation}", "network", status, summary, metrics=metrics, log_path=str(log_path), started_at=started, finished_at=utc_now())
    except subprocess.TimeoutExpired:
        result = CheckResult(f"rdma.rccl.{operation}", "network", Status.TIMEOUT, f"{operation} timed out", log_path=str(log_path), started_at=started, finished_at=utc_now())
    marker.write_text(json.dumps(result.to_dict(), ensure_ascii=False), encoding="utf-8"); os.chmod(marker, 0o644)
    return result


def run_network(*, log_dir: Path, run: CommandRunner = subprocess.run) -> list[CheckResult]:
    devices = int(os.environ.get("PRIMUSBENCH_ASSIGNED_HCU_COUNT", "0"))
    raw_nodes = os.environ.get("NNODES", "").strip()
    if not raw_nodes:
        raise InputError("NNODES is required for network test")
    try:
        nodes = int(raw_nodes)
    except ValueError as error:
        raise InputError("NNODES must be a positive integer") from error
    rank = int(os.environ.get("NODE_RANK", os.environ.get("RANK", "0")))
    if devices < 1 or nodes < 1 or rank < 0 or rank >= nodes: raise InputError("network test requires a valid fixed HCU allocation")
    hosts = _mpi_hostnames(required=nodes > 1)
    if len(hosts) != nodes: raise InputError(f"MPI host count {len(hosts)} does not match NNODES={nodes}")
    launcher = os.environ.get("PRIMUSBENCH_MPI_LAUNCHER_HOST", "").strip()
    if nodes > 1 and not launcher:
        raise InputError("PRIMUSBENCH_MPI_LAUNCHER_HOST is required for multi-node network")
    if not launcher:
        launcher = hosts[0]
    if launcher not in hosts:
        raise InputError(f"PRIMUSBENCH_MPI_LAUNCHER_HOST {launcher!r} is not in PRIMUSBENCH_MPI_HOSTS")
    slots = devices if devices != 8 else int(os.environ.get("PRIMUSBENCH_MPI_DEFAULT_SLOTS", "8"))
    timeout = int(os.environ.get("PRIMUSBENCH_NETWORK_TIMEOUT_SECONDS", "900")); log_dir.mkdir(parents=True, exist_ok=True)
    if rank == 0:
        root = _network_output_root(log_dir); hostfile = root / "mpi-hosts.txt"
        hostfile.write_text("\n".join(hosts) + "\n", encoding="utf-8"); os.chmod(hostfile, 0o644)
    results = [_run_mpi_collective(op, log_dir=log_dir, hosts=hosts, slots=slots, rank=rank, timeout=timeout, run=run, launcher=launcher) for op in ("all_reduce", "all_to_all")]
    if nodes == 1:
        results.append(CheckResult("rdma.shca.perftest", "network", Status.SKIPPED, "point-to-point perftest requires at least two nodes", started_at=utc_now(), finished_at=utc_now())); return results
    started, log_path = utc_now(), log_dir / "perftest.log"; master_port = _required_stage_port("PRIMUSBENCH_PERFTEST_MASTER_PORT")
    argv = [sys.executable, "-m", "torch.distributed.run", f"--nnodes={nodes}", f"--node_rank={rank}", "--nproc_per_node=1", f"--master_addr={os.environ.get('MASTER_ADDR', '')}", f"--master_port={master_port}", "--rdzv_backend=static", "--max_restarts=0", str(Path(__file__).with_name("perftest_worker.py"))]
    try:
        completed = _command(argv, timeout=int(os.environ.get("PRIMUSBENCH_PERFTEST_TIMEOUT_SECONDS", "1800")), run=run, env=os.environ, log_path=log_path)
        results.append(CheckResult("rdma.shca.perftest", "network", Status.UNRATED if completed.returncode == 0 else Status.FAILED, "all-HCA write bandwidth/latency completed" if completed.returncode == 0 else f"perftest exited {completed.returncode}", metrics=_parse_metrics(completed.stdout), log_path=str(log_path), started_at=started, finished_at=utc_now()))
    except subprocess.TimeoutExpired: results.append(CheckResult("rdma.shca.perftest", "network", Status.TIMEOUT, "perftest timed out", log_path=str(log_path), started_at=started, finished_at=utc_now()))
    return results


def run_stress(*, log_path: Path, run: CommandRunner = subprocess.run) -> CheckResult:
    """Run bounded HCU matrix and cross-node RCCL collective stability load."""
    started = utc_now()
    minutes = int(os.environ.get("STRESS_MINUTES", "10"))
    if minutes < 1 or minutes > 60:
        raise InputError("STRESS_MINUTES must be between 1 and 60")
    devices = int(os.environ.get("PRIMUSBENCH_ASSIGNED_HCU_COUNT", "0"))
    nodes = int(os.environ.get("NNODES", "1"))
    node_rank = int(os.environ.get("NODE_RANK", os.environ.get("RANK", "0")))
    if devices < 1 or nodes < 1 or node_rank < 0 or node_rank >= nodes:
        raise InputError("stress test requires a valid fixed HCU allocation")
    environment = dict(os.environ)
    environment["PRIMUSBENCH_STRESS_SECONDS"] = str(minutes * 60)
    master_port = _required_stage_port("PRIMUSBENCH_STRESS_MASTER_PORT")
    argv = [
        sys.executable, "-m", "torch.distributed.run",
        f"--nnodes={nodes}", f"--node_rank={node_rank}", f"--nproc_per_node={devices}",
        f"--master_addr={os.environ.get('MASTER_ADDR', '')}",
        f"--master_port={master_port}",
        "--rdzv_backend=static", "--max_restarts=0", str(Path(__file__).with_name("stress_worker.py")),
    ]
    try:
        completed = _command(argv, timeout=minutes * 60 + 180, run=run, env=environment, log_path=log_path)
    except subprocess.TimeoutExpired:
        return CheckResult("hcu.fabric-stress", "stress", Status.TIMEOUT, "stress stage exceeded its execution deadline", log_path=str(log_path), started_at=started, finished_at=utc_now())
    return CheckResult(
        "hcu.fabric-stress", "stress",
        Status.HEALTHY if completed.returncode == 0 else Status.FAILED,
        f"{minutes}-minute HCU/RCCL stress completed" if completed.returncode == 0 else f"stress test exited {completed.returncode}",
        metrics=_parse_metrics(completed.stdout), log_path=str(log_path),
        started_at=started, finished_at=utc_now(),
    )


def run_storage(*, log_path: Path) -> CheckResult:
    started = utc_now()
    raw = os.environ.get("PRIMUSBENCH_STORAGE_FILE", "")
    required = 4 * 1024**3
    if raw:
        path = Path(raw).resolve()
    else:
        path = (log_path.parent / "storage-test.bin").resolve()
        try:
            path.parent.mkdir(parents=True, exist_ok=True)
            if not path.exists() or path.stat().st_size < required:
                with path.open("ab") as stream:
                    stream.truncate(required)
        except OSError as error:
            return CheckResult("storage.sequential", "storage", Status.FAILED, f"unable to allocate storage test file: {error}", started_at=started, finished_at=utc_now())
    if not path.is_file() or path.stat().st_size < required:
        return CheckResult("storage.sequential", "storage", Status.FAILED, "storage test requires one preallocated file of at least 4 GiB", evidence=[str(path)], started_at=started, finished_at=utc_now())
    free = shutil.disk_usage(path.parent).free
    if free < 20 * 1024**3:
        return CheckResult("storage.sequential", "storage", Status.FAILED, "filesystem has less than the required 20 GiB safety margin", metrics={"freeBytes": free}, started_at=started, finished_at=utc_now())
    chunk = 16 * 1024**2
    payload = b"\xA5" * chunk
    begin = time.perf_counter()
    try:
        with path.open("r+b", buffering=0) as stream:
            for offset in range(0, required, chunk):
                stream.seek(offset)
                stream.write(payload)
            os.fsync(stream.fileno())
        elapsed = time.perf_counter() - begin
        throughput = required / elapsed / 1024**2
        log_path.write_text(f"bytes={required}\nelapsed_seconds={elapsed}\nwrite_mib_s={throughput}\n", encoding="utf-8")
        os.chmod(log_path, 0o644)
        return CheckResult("storage.sequential", "storage", Status.UNRATED, "storage measurement completed; historical baseline is evaluated by the service", metrics={"writeMiBps": throughput, "bytes": required}, log_path=str(log_path), started_at=started, finished_at=utc_now())
    except OSError as error:
        return CheckResult("storage.sequential", "storage", Status.FAILED, f"storage test failed: {error}", log_path=str(log_path), started_at=started, finished_at=utc_now())


def _apply_model_group_topology(environment: dict[str, str]) -> None:
    """Map a model group's physical node set to local torchrun ranks.

    A separate model Workload receives a local Kubernetes/PyTorch rank through
    RANK. When a group node list is available, prefer the physical node name
    mapping so a stale global rank can never leak into a group torchrun.
    """
    raw_nodes = environment.get("PRIMUSBENCH_GROUP_NODES", "").strip()
    if raw_nodes:
        try:
            group_nodes = json.loads(raw_nodes)
        except (TypeError, ValueError) as error:
            raise InputError(f"invalid PRIMUSBENCH_GROUP_NODES: {error}") from error
        if not isinstance(group_nodes, list) or not group_nodes or not all(isinstance(node, str) and node for node in group_nodes):
            raise InputError("PRIMUSBENCH_GROUP_NODES must be a non-empty JSON node list")
        # PyTorchJob assigns the authoritative local replica rank through RANK.
        # Do not replace it with the physical node-list index: scheduler order
        # may differ from group_nodes, and mixing the two makes torchrun rendezvous forever.
        raw_rank = environment.get("RANK", "").strip()
        local_rank = None
        if raw_rank:
            try:
                parsed_rank = int(raw_rank)
            except (TypeError, ValueError) as error:
                raise InputError("model group RANK is invalid") from error
            if parsed_rank < 0 or parsed_rank >= len(group_nodes):
                raise InputError("model group rank is outside the local group")
            local_rank = parsed_rank
        if local_rank is None:
            candidates = [
                environment.get("NODE_NAME", "").strip(),
                environment.get("K8S_NODE_NAME", "").strip(),
                environment.get("HOSTNAME", "").strip(),
            ]
            local_rank = next((group_nodes.index(node) for node in candidates if node in group_nodes), None)
        if local_rank is None:
            raw_rank = environment.get("NODE_RANK", "").strip()
            try:
                parsed_rank = int(raw_rank)
            except (TypeError, ValueError) as error:
                raise InputError("model group node identity and rank are unavailable") from error
            if parsed_rank < 0 or parsed_rank >= len(group_nodes):
                raise InputError("model group rank is outside the local group")
            local_rank = parsed_rank
        environment["NNODES"] = str(len(group_nodes))
        environment["NODE_RANK"] = str(local_rank)
    else:
        # Generated benchmark scripts require NODE_RANK, while PyTorchJob
        # commonly exposes the equivalent local value as RANK.
        environment["NODE_RANK"] = environment.get("NODE_RANK", environment.get("RANK", "0"))

def run_model(
    *,
    case_id: str,
    source: str,
    script_path: str,
    catalog_path: Path,
    threshold_path: Path,
    log_path: Path,
    run: CommandRunner = subprocess.run,
) -> CheckResult:
    started = utc_now()
    case: dict[str, Any] = {}
    if source == "case":
        catalog = load_json(catalog_path, {"cases": []})
        matches = [item for item in catalog.get("cases", []) if item.get("id") == case_id]
        if len(matches) != 1:
            raise InputError(f"unknown or duplicate model case: {case_id}")
        case = matches[0]
        examples_root = Path(os.environ.get("PRIMUSBENCH_MODEL_ROOT", str(Path(__file__).resolve().parents[1] / "examples"))).resolve()
        script = (examples_root / str(case["script"])).resolve()
        if examples_root not in script.parents:
            raise InputError("model script is outside the image allowlist root")
    elif source == "script":
        script = Path(script_path).resolve()
    else:
        raise InputError("MODEL_SOURCE must be case or script")
    try:
        metadata = script.stat()
    except OSError as error:
        raise InputError(f"model script is unavailable: {error}") from error
    if not script.is_file() or script.suffix != ".sh" or not os.access(script, os.R_OK):
        raise InputError("model script must be a readable regular .sh file")
    required_paths = {
        "DATASET_PATH": os.environ.get("MODEL_DATASET_PATH", ""),
        "TOKENIZER_PATH": os.environ.get("MODEL_TOKENIZER_PATH", ""),
        "CHECKPOINT_PATH": os.environ.get("MODEL_CHECKPOINT_PATH", ""),
    }
    missing = [name for name, value in required_paths.items() if not value]
    if missing:
        raise InputError(f"model suite requires: {', '.join(missing)}")
    environment = dict(os.environ)
    environment.update(required_paths)
    _apply_model_group_topology(environment)
    environment["MASTER_PORT"] = str(_required_stage_port("PRIMUSBENCH_MODEL_MASTER_PORT"))
    environment.update(
        {
            "MODEL_TRAIN_ITERS": os.environ.get("MODEL_TRAIN_ITERS", "20"),
            "MODEL_WARMUP_ITERS": os.environ.get("MODEL_WARMUP_ITERS", "5"),
            "MODEL_ENABLE_CHECKPOINT": os.environ.get("MODEL_ENABLE_CHECKPOINT", "false"),
            "HF_HUB_OFFLINE": "1",
            "TRANSFORMERS_OFFLINE": "1",
        }
    )
    if environment["MODEL_ENABLE_CHECKPOINT"].lower() == "true":
        # Loading is opt-in.  The source remains read-only; model scripts receive
        # it only through DATASET_PATH/TOKENIZER_PATH/CHECKPOINT_PATH.
        environment["LOAD_CHECKPOINT_PATH"] = required_paths["CHECKPOINT_PATH"]
    if os.environ.get("MODEL_ENABLE_SAVE", "false").lower() == "true":
        # Never let a selected example overwrite the user supplied checkpoint.
        checkpoint_output = (log_path.parent.parent / "checkpoints").resolve()
        checkpoint_output.mkdir(parents=True, exist_ok=True)
        os.chmod(checkpoint_output, 0o755)
        environment["MODEL_CHECKPOINT_SAVE_PATH"] = str(checkpoint_output)
    timeout = min(900, int(os.environ.get("PRIMUSBENCH_MODEL_TIMEOUT_SECONDS", "900")))
    try:
        completed = _command(["/bin/bash", str(script)], timeout=timeout, run=run, env=environment, log_path=log_path)
    except subprocess.TimeoutExpired:
        return CheckResult("model.training", "model", Status.TIMEOUT, "model test exceeded the 900-second execution deadline", log_path=str(log_path), started_at=started, finished_at=utc_now())
    output_text = completed.stdout + completed.stderr
    metrics = _parse_metrics(output_text)
    if completed.returncode != 0:
        return CheckResult("model.training", "model", Status.FAILED, f"model script exited {completed.returncode}; inspect the training log", metrics=metrics, log_path=str(log_path), started_at=started, finished_at=utc_now())
    dimensions = dict(case.get("dimensions", {}))
    nodes = int(os.environ.get("NNODES", "1"))
    devices = int(os.environ.get("PRIMUSBENCH_ASSIGNED_HCU_COUNT", "0"))
    tp = float(dimensions.get("tensorParallel") or 1)
    pp = float(dimensions.get("pipelineParallel") or 1)
    cp = float(dimensions.get("contextParallel") or 1)
    micro = float(dimensions.get("microBatchSize") or 0)
    global_batch = float(dimensions.get("globalBatchSize") or 0)
    data_parallel = (nodes * devices) / (tp * pp * cp) if devices else 0
    accumulation = global_batch / (micro * data_parallel) if micro and data_parallel else None
    try:
        import torch  # type: ignore

        torch_version = str(torch.__version__)
    except Exception:
        torch_version = os.environ.get("TORCH_VERSION", "")
    train_iters = int(environment["MODEL_TRAIN_ITERS"])
    warmup_iters = int(environment["MODEL_WARMUP_ITERS"])
    dimensions.update(
        {
            "nodes": nodes,
            "devicesPerNode": devices,
            "gradientAccumulation": int(accumulation) if accumulation is not None and accumulation.is_integer() else accumulation,
            "gpuProduct": os.environ.get("GPU_PRODUCT", ""),
            "gpuArch": os.environ.get("GPU_ARCH", ""),
            "rocmVersion": os.environ.get("ROCM_VERSION", ""),
            "torchVersion": torch_version,
            "megatronRevision": case.get("sourceRevision", os.environ.get("MEGATRON_REVISION", "")),
            "sampleWindow": {"trainIters": train_iters, "warmup": warmup_iters, "measured": max(0, train_iters - warmup_iters)},
        }
    )
    throughput = metrics.get("throughput")
    if throughput is None:
        throughput = _parse_megatron_throughput(
            output_text,
            sequence_length=float(dimensions.get("sequenceLength") or 0),
            total_devices=nodes * devices,
            warmup=warmup_iters,
        )
        if throughput is not None:
            metrics["throughput"] = throughput
    tflops = _parse_megatron_tflops(output_text, warmup=warmup_iters)
    if tflops is not None:
        metrics["tflops"] = tflops
    if throughput is None:
        return CheckResult("model.training", "model", Status.UNRATED, "training completed but no normalized token throughput could be extracted", metrics=metrics, log_path=str(log_path), started_at=started, finished_at=utc_now())
    if source == "script":
        metrics["dimensions"] = dimensions
        return CheckResult("model.training", "model", Status.UNRATED, "custom model script completed; no built-in threshold applies", metrics=metrics, log_path=str(log_path), started_at=started, finished_at=utc_now())
    rating = rate_model(float(throughput), dimensions, load_json(threshold_path, {"thresholds": []}).get("thresholds", []))
    metrics.update({"threshold": rating.threshold, "ratio": rating.ratio, "dimensions": dimensions})
    return CheckResult("model.training", "model", rating.status, rating.reason, metrics=metrics, log_path=str(log_path), started_at=started, finished_at=utc_now())


def _parse_metrics(text: str) -> dict[str, float]:
    return {name: float(value) for name, value in METRIC_PATTERN.findall(text)}


def _parse_rccl(text: str) -> dict[str, float]:
    metrics = _parse_metrics(text)
    values: list[float] = []
    for line in text.splitlines():
        fields = line.split()
        if fields and fields[0].isdigit() and len(fields) >= 8:
            try:
                values.append(float(fields[-2]))
            except ValueError:
                pass
    if values:
        metrics["maxBusBandwidthGBps"] = max(values)
    return metrics


def _parse_megatron_tflops(
    text: str,
    *,
    warmup: int,
) -> float | None:
    pattern = re.compile(
        r"iteration\s+(\d+)/.*?throughput per GPU \(TFLOP/s/GPU\):\s*([0-9.]+)",
        re.IGNORECASE,
    )
    by_iteration: dict[int, float] = {}
    for iteration, tflops in pattern.findall(text):
        by_iteration[int(iteration)] = float(tflops)
    measured = [v for k, v in sorted(by_iteration.items()) if k > warmup]
    return statistics.mean(measured) if measured else None


def _parse_megatron_throughput(
    text: str,
    *,
    sequence_length: float,
    total_devices: int,
    warmup: int,
) -> float | None:
    pattern = re.compile(
        r"iteration\s+(\d+)/.*?elapsed time per iteration \(ms\):\s*([0-9.]+).*?global batch size:\s*([0-9]+)",
        re.IGNORECASE,
    )
    by_iteration: dict[int, tuple[float, int]] = {}
    for iteration, elapsed_ms, global_batch in pattern.findall(text):
        by_iteration[int(iteration)] = (float(elapsed_ms), int(global_batch))
    measured = [value for iteration, value in sorted(by_iteration.items()) if iteration > warmup]
    if not measured or sequence_length <= 0 or total_devices <= 0:
        return None
    throughputs = [
        global_batch * sequence_length / (elapsed_ms / 1000.0) / total_devices
        for elapsed_ms, global_batch in measured
        if elapsed_ms > 0
    ]
    return statistics.median(throughputs) if throughputs else None
