#!/usr/bin/env python3
"""Per-device worker for the bounded PrimusBench HCU/RCCL stress test."""

from __future__ import annotations

import json
import os
import time

import torch
import torch.distributed as dist


def main() -> int:
    local_rank = int(os.environ["LOCAL_RANK"])
    torch.cuda.set_device(local_rank)
    dist.init_process_group("nccl")
    deadline = time.monotonic() + int(os.environ["PRIMUSBENCH_STRESS_SECONDS"])
    size = int(os.environ.get("PRIMUSBENCH_STRESS_MATRIX", "4096"))
    a = torch.randn((size, size), device="cuda", dtype=torch.float16)
    b = torch.randn((size, size), device="cuda", dtype=torch.float16)
    collective = torch.ones(8 * 1024 * 1024, device="cuda", dtype=torch.float32)
    iterations = 0
    while time.monotonic() < deadline:
        output = torch.mm(a, b)
        if not torch.isfinite(output).all():
            raise RuntimeError("non-finite HCU stress result")
        dist.all_reduce(collective)
        collective.div_(dist.get_world_size())
        iterations += 1
    torch.cuda.synchronize()
    counts: list[int | None] = [None] * dist.get_world_size()
    dist.all_gather_object(counts, iterations)
    if dist.get_rank() == 0:
        numeric = [item for item in counts if item is not None]
        print("PRIMUSBENCH_METRIC stress_min_iterations=" + str(min(numeric)))
        print(json.dumps({"iterationsPerRank": counts, "worldSize": dist.get_world_size()}))
    dist.destroy_process_group()
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
