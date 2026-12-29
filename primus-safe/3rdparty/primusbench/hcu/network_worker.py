#!/usr/bin/env python3
"""Fixed-membership RCCL collective probes for PrimusBench."""

from __future__ import annotations

import argparse
import json
import os
import time

SIZES = (8, 16, 32, 64, 128, 256, 512, 1024, 2048)

# Imported only in main so topology/contract unit tests can run on the
# controller host, which intentionally has no ROCm PyTorch installation.
torch = None
dist = None


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser()
    parser.add_argument("--operation", choices=("all_reduce", "all_to_all"), required=True)
    return parser.parse_args()


def _timed(operation: str, source: torch.Tensor, target: torch.Tensor | None) -> float:
    dist.barrier()
    torch.cuda.synchronize()
    begin = time.perf_counter()
    if operation == "all_reduce":
        dist.all_reduce(source)
    else:
        assert target is not None
        dist.all_to_all_single(target, source)
    torch.cuda.synchronize()
    elapsed = time.perf_counter() - begin
    maximum = torch.tensor([elapsed], dtype=torch.float64, device=source.device)
    dist.all_reduce(maximum, op=dist.ReduceOp.MAX)
    return float(maximum.item())


def main() -> int:
    global torch, dist
    import torch as torch_module
    import torch.distributed as dist_module

    torch = torch_module
    dist = dist_module
    args = parse_args()
    local_rank = int(os.environ["LOCAL_RANK"])
    torch.cuda.set_device(local_rank)
    dist.init_process_group("nccl")
    rank = dist.get_rank()
    world = dist.get_world_size()
    measurements: list[dict[str, float | int | str]] = []

    for nominal_mib in SIZES:
        nominal = nominal_mib * 1024**2
        if args.operation == "all_reduce":
            elements = nominal // 4
            actual_total = elements * 4
        else:
            # Input plus output is the nominal per-process total. Each buffer
            # is divisible by world size so every peer receives equal data.
            elements = (nominal // 2 // 4 // world) * world
            actual_total = elements * 4 * 2
        free, _ = torch.cuda.mem_get_info()
        required = actual_total + 512 * 1024**2
        if elements <= 0 or free < required:
            raise RuntimeError(
                f"{args.operation} {nominal_mib}MiB needs {required} bytes; only {free} free"
            )
        source = torch.ones(elements, device="cuda", dtype=torch.float32)
        target = torch.empty_like(source) if args.operation == "all_to_all" else None
        for _ in range(3):
            _timed(args.operation, source, target)
        samples = [_timed(args.operation, source, target) for _ in range(10)]
        elapsed = sum(samples) / len(samples)
        algorithm_gbps = actual_total / elapsed / 1e9
        record: dict[str, float | int | str] = {
            "operation": args.operation,
            "nominalBytes": nominal,
            "actualBytes": actual_total,
            "elapsedSeconds": elapsed,
            "algorithmGBps": algorithm_gbps,
        }
        if args.operation == "all_reduce":
            record["busGBps"] = algorithm_gbps * (2 * (world - 1) / world if world > 1 else 1)
        measurements.append(record)
        del source, target
        torch.cuda.empty_cache()

    if rank == 0:
        peak = max(float(item["algorithmGBps"]) for item in measurements)
        print(f"PRIMUSBENCH_METRIC {args.operation}_peak_algorithm_gbps={peak}")
        if args.operation == "all_reduce":
            print(
                "PRIMUSBENCH_METRIC all_reduce_peak_bus_gbps="
                + str(max(float(item["busGBps"]) for item in measurements))
            )
        print(json.dumps({"operation": args.operation, "worldSize": world, "measurements": measurements}))
    dist.destroy_process_group()
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
