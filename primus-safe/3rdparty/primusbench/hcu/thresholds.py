"""Threshold and historical-baseline evaluation."""

from __future__ import annotations

import json
import statistics
from dataclasses import dataclass
from pathlib import Path
from typing import Any, Iterable, Mapping

from .protocol import Status


EXACT_MODEL_DIMENSIONS = (
    "model",
    "precision",
    "nodes",
    "devicesPerNode",
    "microBatchSize",
    "globalBatchSize",
    "sequenceLength",
    "gradientAccumulation",
    "tensorParallel",
    "pipelineParallel",
    "contextParallel",
    "expertParallel",
    "expertTensorParallel",
    "gpuProduct",
    "gpuArch",
    "rocmVersion",
    "torchVersion",
    "megatronRevision",
    "sampleWindow",
)


@dataclass(frozen=True)
class Rating:
    status: Status
    ratio: float | None
    threshold: float | None
    reason: str


def load_json(path: Path, default: Any) -> Any:
    if not path.is_file():
        return default
    with path.open("r", encoding="utf-8") as stream:
        return json.load(stream)


def rate_model(
    measured: float,
    dimensions: Mapping[str, Any],
    thresholds: Iterable[Mapping[str, Any]],
) -> Rating:
    matches = [
        item
        for item in thresholds
        if all(item.get("dimensions", {}).get(key) == dimensions.get(key) for key in EXACT_MODEL_DIMENSIONS)
    ]
    if len(matches) != 1:
        return Rating(Status.UNRATED, None, None, "no unique exact-dimension BW1000 threshold")
    threshold = float(matches[0]["throughput"])
    if threshold <= 0:
        return Rating(Status.UNRATED, None, None, "threshold must be positive")
    ratio = measured / threshold
    if ratio >= 0.95:
        status = Status.HEALTHY
    elif ratio >= 0.60:
        status = Status.WARNING
    else:
        status = Status.FAILED
    return Rating(status, ratio, threshold, "rated against exact BW1000 threshold")


def rate_baseline(
    measured: float,
    successful_identical_values: Iterable[float],
    *,
    higher_is_better: bool,
) -> Rating:
    values = [float(value) for value in successful_identical_values][:3]
    if len(values) < 3:
        return Rating(Status.UNRATED, None, None, "three successful identical-config runs are required")
    baseline = statistics.median(values)
    if baseline <= 0 or measured < 0:
        return Rating(Status.UNRATED, None, baseline, "baseline and measurement must be non-negative")
    degradation = (baseline - measured) / baseline if higher_is_better else (measured - baseline) / baseline
    degradation = max(0.0, degradation)
    if degradation < 0.10:
        status = Status.HEALTHY
    elif degradation < 0.20:
        status = Status.WARNING
    else:
        status = Status.FAILED
    return Rating(status, degradation, baseline, "rated against median of first three successful runs")
