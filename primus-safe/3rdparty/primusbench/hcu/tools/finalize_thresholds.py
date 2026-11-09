#!/usr/bin/env python3
"""Bind BW1000 source rows to one exact image/runtime identity."""

from __future__ import annotations

import argparse
import json
from pathlib import Path


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("source", type=Path)
    parser.add_argument("output", type=Path)
    parser.add_argument("--gpu-product", required=True)
    parser.add_argument("--gpu-arch", required=True)
    parser.add_argument("--rocm-version", required=True)
    parser.add_argument("--torch-version", required=True)
    parser.add_argument("--megatron-revision", required=True)
    args = parser.parse_args()
    value = json.loads(args.source.read_text(encoding="utf-8"))
    runtime = {
        "gpuProduct": args.gpu_product, "gpuArch": args.gpu_arch,
        "rocmVersion": args.rocm_version, "torchVersion": args.torch_version,
        "megatronRevision": args.megatron_revision,
    }
    thresholds = []
    for row in value.get("rows", []):
        if row.get("unit") != "tokens/second/device":
            continue
        item = dict(row)
        item["dimensions"] = {**row["dimensions"], **runtime}
        thresholds.append(item)
    output = {
        "schemaVersion": "primusbench.model-thresholds/v1",
        "source": value.get("source"), "runtime": runtime, "thresholds": thresholds,
    }
    args.output.write_text(json.dumps(output, ensure_ascii=False, indent=2, sort_keys=True) + "\n", encoding="utf-8")
    args.output.chmod(0o644)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
