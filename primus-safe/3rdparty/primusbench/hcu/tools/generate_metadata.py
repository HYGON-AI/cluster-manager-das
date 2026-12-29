#!/usr/bin/env python3
"""Generate the supported-model catalog and BW1000 threshold source rows."""

from __future__ import annotations

import argparse
import hashlib
import html.parser
import json
import re
from datetime import datetime, timezone
from pathlib import Path
from typing import Any


ARGUMENTS = {
    "microBatchSize": "micro-batch-size",
    "globalBatchSize": "global-batch-size",
    "sequenceLength": "seq-length",
    "tensorParallel": "tensor-model-parallel-size",
    "pipelineParallel": "pipeline-model-parallel-size",
    "contextParallel": "context-parallel-size",
    "expertParallel": "expert-model-parallel-size",
    "expertTensorParallel": "expert-tensor-parallel-size",
}


def model_key(value: str) -> str:
    value = value.lower().replace("deekseek", "deepseek")
    value = value.replace("deepseekv3", "deepseek3")
    return re.sub(r"[^a-z0-9]", "", value)


def scalar(value: str, variables: dict[str, str]) -> int | str | None:
    value = value.strip().strip('"\'')
    match = re.fullmatch(r"\$\{([A-Za-z_][A-Za-z0-9_]*)[^}]*\}", value)
    if match:
        value = variables.get(match.group(1), value)
    return int(value) if value.isdigit() else value or None


def script_dimensions(text: str, stem: str, family: str) -> dict[str, Any]:
    variables = dict(re.findall(r"^([A-Z][A-Z0-9_]*)=([^\n#]+)", text, flags=re.MULTILINE))
    raw_model = re.sub(r"^train_", "", stem)
    raw_model = re.sub(r"_\d+nodes?$", "", raw_model, flags=re.IGNORECASE)
    if family == "qwen3.5" and not raw_model.endswith("_LLM"):
        raw_model = raw_model.replace("qwen35_", "qwen35vl_", 1)
    if raw_model == "qwen3_235B":
        raw_model = "qwen3_235B_A22B"
    dimensions: dict[str, Any] = {"model": model_key(raw_model)}
    dimensions["precision"] = "bf16" if "--bf16" in text else "fp16" if "--fp16" in text else "fp8" if "--fp8-" in text else "unknown"
    for field, flag in ARGUMENTS.items():
        match = re.search(rf"--{re.escape(flag)}\s+([^\s\\]+)", text)
        dimensions[field] = scalar(match.group(1), variables) if match else None
    node_match = re.search(r"_(\d+)nodes?$", stem, flags=re.IGNORECASE)
    dimensions["recommendedNodes"] = int(node_match.group(1)) if node_match else None
    return dimensions


def generate_catalog(root: Path, threshold_sources: dict[str, Any] | None = None) -> dict[str, Any]:
    files = sorted((root / "examples").glob("**/train_*.sh"))
    digest = hashlib.sha256()
    cases = []
    for file in files:
        data = file.read_bytes()
        digest.update(str(file.relative_to(root)).encode())
        digest.update(data)
        relative = file.relative_to(root / "examples").as_posix()
        family = file.parent.name
        stem = file.stem
        dimensions = script_dimensions(data.decode("utf-8"), stem, family)
        cases.append(
            {
                "id": f"{family}/{stem}",
                "family": family,
                "label": re.sub(r"^train_", "", stem).replace("_", " "),
                "script": relative,
                "dimensions": dimensions,
                "references": [],
            }
        )
    if not cases:
        raise ValueError(f"no training scripts found under {root}/examples")
    revision = digest.hexdigest()
    for case in cases:
        case["sourceRevision"] = revision
        model = case["dimensions"].get("model")
        case["references"] = [
            row for row in (threshold_sources or {}).get("rows", [])
            if row.get("dimensions", {}).get("model") == model
        ]
        case["referenceAvailable"] = bool(case["references"])
    return {
        "schemaVersion": "primusbench.model-catalog/v1",
        "generatedAt": datetime.now(timezone.utc).isoformat(timespec="seconds"),
        "sourceRevision": revision,
        "cases": cases,
    }


class TableParser(html.parser.HTMLParser):
    def __init__(self) -> None:
        super().__init__()
        self.rows: list[list[str]] = []
        self.row: list[str] | None = None
        self.cell: list[str] | None = None

    def handle_starttag(self, tag: str, attrs: list[tuple[str, str | None]]) -> None:
        if tag == "tr": self.row = []
        elif tag == "td" and self.row is not None: self.cell = []

    def handle_data(self, data: str) -> None:
        if self.cell is not None: self.cell.append(data)

    def handle_endtag(self, tag: str) -> None:
        if tag == "td" and self.row is not None and self.cell is not None:
            self.row.append(" ".join("".join(self.cell).split()))
            self.cell = None
        elif tag == "tr" and self.row is not None:
            if self.row: self.rows.append(self.row)
            self.row = None


def number(value: str) -> int | float | None:
    if value in ("", "-"):
        return None
    try:
        result = float(value)
        return int(result) if result.is_integer() else result
    except ValueError:
        return None


def generate_threshold_sources(root: Path, cookbook_root: Path | None = None) -> dict[str, Any]:
    rows: list[dict[str, Any]] = []
    cookbook_root = (cookbook_root or root.parent / "train-cookbook-das").resolve()
    docs = cookbook_root / "docs" / "model-framework" / "megatron" / "BW1000"
    if not docs.is_dir():
        raise ValueError(f"cookbook documentation directory is missing: {docs}")
    for document in sorted(docs.glob("**/*.md")):
        parser = TableParser()
        parser.feed(document.read_text(encoding="utf-8"))
        for cells in parser.rows:
            if len(cells) < 12:
                continue
            cards, throughput = number(cells[1]), number(cells[11].removesuffix("s"))
            values = [number(item) for item in cells[3:11]]
            if not isinstance(cards, int) or throughput is None or any(item is None for item in values[:5]):
                continue
            micro, global_batch, sequence, tp, cp, etp, ep, pp = values
            devices_per_node = 8
            nodes = cards // devices_per_node if cards % devices_per_node == 0 else None
            data_parallel = cards / (float(tp) * float(cp) * float(pp))
            accumulation = float(global_batch) / (float(micro) * data_parallel)
            rows.append(
                {
                    "dimensions": {
                        "model": model_key(cells[0]), "precision": cells[2].lower(),
                        "nodes": nodes, "devicesPerNode": devices_per_node,
                        "microBatchSize": micro, "globalBatchSize": global_batch,
                        "sequenceLength": sequence, "gradientAccumulation": int(accumulation) if accumulation.is_integer() else accumulation,
                        "tensorParallel": tp, "pipelineParallel": pp, "contextParallel": cp,
                        "expertTensorParallel": etp, "expertParallel": ep,
                        "sampleWindow": {"trainIters": 20, "warmup": 5, "measured": 15},
                    },
                    "throughput": throughput,
                    "unit": "seconds/iteration" if cells[11].endswith("s") else "tokens/second/device",
                    "source": (Path(cookbook_root.name) / document.relative_to(cookbook_root)).as_posix(),
                }
            )
    return {
        "schemaVersion": "primusbench.model-threshold-sources/v1",
        "generatedAt": datetime.now(timezone.utc).isoformat(timespec="seconds"),
        "source": (Path(cookbook_root.name) / "docs/model-framework/megatron/BW1000").as_posix(),
        "rows": rows,
    }


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("root", type=Path, help="PrimusBench root containing examples/")
    parser.add_argument("--cookbook-root", type=Path, help="Independent training cookbook root")
    parser.add_argument("--output-dir", type=Path, required=True)
    args = parser.parse_args()
    args.output_dir.mkdir(parents=True, exist_ok=True)
    root = args.root.resolve()
    threshold_sources = generate_threshold_sources(root, args.cookbook_root)
    outputs = {
        "model_cases.json": generate_catalog(root, threshold_sources),
        "threshold_sources.json": threshold_sources,
    }
    for name, value in outputs.items():
        path = args.output_dir / name
        path.write_text(json.dumps(value, ensure_ascii=False, indent=2, sort_keys=True) + "\n", encoding="utf-8")
        path.chmod(0o644)
        print(path)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
