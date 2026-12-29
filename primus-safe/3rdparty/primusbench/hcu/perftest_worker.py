#!/usr/bin/env python3
"""One-process-per-node SHCA ib_write_bw/ib_write_lat coordinator."""

from __future__ import annotations

import json
import os
import signal
import socket
import subprocess
import time
from pathlib import Path
from typing import Any

HCAS = ("shca_0", "shca_1", "shca_2", "shca_3")
PROCESS_TIMEOUT = 30
dist = None


def ring_phases(nodes: int) -> list[list[tuple[int, int]]]:
    if nodes < 2:
        return []
    edges = {(0, 1)} if nodes == 2 else {
        tuple(sorted((rank, (rank + 1) % nodes))) for rank in range(nodes)
    }
    phases: list[list[tuple[int, int]]] = []
    for edge in sorted(edges):
        for phase in phases:
            used = {item for pair in phase for item in pair}
            if edge[0] not in used and edge[1] not in used:
                phase.append(edge)
                break
        else:
            phases.append([edge])
    return phases


def _listening(port: int) -> bool:
    token = f"{port:04X}"
    for filename in ("/proc/net/tcp", "/proc/net/tcp6"):
        try:
            for line in Path(filename).read_text(encoding="ascii").splitlines()[1:]:
                fields = line.split()
                if len(fields) > 3 and fields[1].endswith(":" + token) and fields[3] == "0A":
                    return True
        except OSError:
            pass
    return False


def _command(operation: str, hca: str, port: int, peer: str | None) -> list[str]:
    base = [operation, "-d", hca, "-i", "1", "-F", "-p", str(port)]
    if operation == "ib_write_bw":
        base += ["-q", "1", "-s", str(8 * 1024**2), "-D", "5", "--report_gbits"]
    else:
        base += ["-s", "8", "-n", "10000"]
    if peer:
        base.append(peer)
    return base


def _last_data_row(text: str) -> list[float]:
    rows: list[list[float]] = []
    for line in text.splitlines():
        fields = line.split()
        if len(fields) < 3:
            continue
        try:
            rows.append([float(item) for item in fields])
        except ValueError:
            continue
    if not rows:
        raise ValueError("perftest output has no numeric result row")
    return rows[-1]


def _parse(operation: str, text: str) -> dict[str, float]:
    row = _last_data_row(text)
    if operation == "ib_write_bw":
        if len(row) < 4:
            raise ValueError("ib_write_bw result row is too short")
        return {"peakGbitPerSecond": row[-3], "averageGbitPerSecond": row[-2]}
    if len(row) < 7:
        raise ValueError("ib_write_lat result row is too short")
    # Perftest latency columns are size, iterations, min, max, typical, avg,
    # stdev, 99%, 99.9%. Older versions can omit typical; keep raw evidence.
    return {
        "minUsec": row[2],
        "maxUsec": row[3],
        "medianUsec": row[4],
        "averageUsec": row[5],
        "p99Usec": row[-2],
    }


def _terminate(process: subprocess.Popen[str] | None) -> None:
    if process is None or process.poll() is not None:
        return
    try:
        os.killpg(process.pid, signal.SIGTERM)
        process.wait(timeout=3)
    except (OSError, subprocess.TimeoutExpired):
        try:
            os.killpg(process.pid, signal.SIGKILL)
        except OSError:
            pass


def main() -> int:
    global dist
    import torch.distributed as dist_module

    dist = dist_module
    dist.init_process_group("gloo")
    rank, world = dist.get_rank(), dist.get_world_size()
    port = int(os.environ.get("PRIMUSBENCH_PERFTEST_DATA_PORT", "0"))
    if port < 1024 or port > 65535:
        raise ValueError("PRIMUSBENCH_PERFTEST_PORT must be an allocator-reserved port")
    address = socket.gethostbyname(socket.gethostname())
    addresses: list[str | None] = [None] * world
    dist.all_gather_object(addresses, address)
    records: list[dict[str, Any]] = []
    failed = False

    for hca in HCAS:
        for operation in ("ib_write_bw", "ib_write_lat"):
            for direction in (0, 1):
                for phase_id, pairs in enumerate(ring_phases(world)):
                    pair = next((item for item in pairs if rank in item), None)
                    server: int | None = None
                    client: int | None = None
                    if pair is not None:
                        server, client = pair if direction == 0 else (pair[1], pair[0])
                    process: subprocess.Popen[str] | None = None
                    local_ready: bool | None = None
                    try:
                        dist.barrier()
                        if rank == server:
                            process = subprocess.Popen(
                                _command(operation, hca, port, None),
                                stdout=subprocess.PIPE,
                                stderr=subprocess.STDOUT,
                                text=True,
                                env={**os.environ, "LC_ALL": "C"},
                                start_new_session=True,
                            )
                            deadline = time.monotonic() + 10
                            while time.monotonic() < deadline and process.poll() is None and not _listening(port):
                                time.sleep(0.1)
                            local_ready = process.poll() is None and _listening(port)
                        readiness: list[bool | None] = [None] * world
                        dist.all_gather_object(readiness, local_ready)
                        if server is not None and not readiness[server]:
                            raise RuntimeError(f"server rank {server} did not become ready")
                        if rank == client:
                            completed = subprocess.run(
                                _command(operation, hca, port, str(addresses[server])),
                                capture_output=True,
                                text=True,
                                timeout=PROCESS_TIMEOUT,
                                env={**os.environ, "LC_ALL": "C"},
                                check=False,
                            )
                            raw = completed.stdout + completed.stderr
                            if completed.returncode != 0:
                                raise RuntimeError(f"client exited {completed.returncode}: {raw[-1000:]}")
                            records.append({
                                "hca": hca,
                                "port": 1,
                                "serverRank": server,
                                "clientRank": client,
                                "serverAddress": addresses[server],
                                "direction": direction,
                                "phase": phase_id,
                                "operation": operation,
                                "metrics": _parse(operation, raw),
                            })
                        dist.barrier()
                        if rank == server and process is not None:
                            output, _ = process.communicate(timeout=PROCESS_TIMEOUT)
                            if process.returncode != 0:
                                raise RuntimeError(f"server exited {process.returncode}: {output[-1000:]}")
                    except Exception as error:
                        failed = True
                        records.append({
                            "hca": hca, "operation": operation, "direction": direction,
                            "phase": phase_id, "rank": rank, "error": str(error),
                        })
                    finally:
                        _terminate(process)
                        try:
                            dist.barrier()
                        except Exception:
                            failed = True

    gathered: list[list[dict[str, Any]] | None] = [None] * world
    dist.all_gather_object(gathered, records)
    failed_flags: list[bool | None] = [None] * world
    dist.all_gather_object(failed_flags, failed)
    if rank == 0:
        flattened = [record for node in gathered if node for record in node]
        print(json.dumps({"worldSize": world, "records": flattened}, sort_keys=True))
        print(f"PRIMUSBENCH_METRIC perftest_record_count={len(flattened)}")
    dist.destroy_process_group()
    return 1 if any(failed_flags) else 0


if __name__ == "__main__":
    raise SystemExit(main())
