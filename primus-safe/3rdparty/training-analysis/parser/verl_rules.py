"""Native verl metrics. No inferred rates, progress, or checkpoint success."""
import math
import re

ANSI = re.compile(r"\x1b\[[0-?]*[ -/]*[@-~]")
NUMBER = r"[+-]?(?:\d+(?:\.\d*)?|\.\d+)(?:[eE][+-]?\d+)?"
KV = re.compile(r"(?:^|\s+-\s+)([\w@./-]{1,160}):\s*(" + NUMBER + r")(?=\s+-\s+|\s*$)")
STEP = re.compile(r"\bstep:\s*(\d+)\s+-\s+")
SOURCE = re.compile(r"\((TaskRunner(?:V\d+)?|TransferQueueController|SimpleStorageUnit)\s+pid=(\d+)(?:,\s*ip=([^\)]+))?\)")
SUMMARY = re.compile(r"Total success requests:\s*(\d+),\s*Total req/min:\s*(" + NUMBER + r"),\s*Total avg process time:\s*(" + NUMBER + r")s")
OPERATION = re.compile(r"(?:^|;)\s*([A-Z][A-Z0-9_]{0,63}):\s*([^;]+)")
OP_VALUE = re.compile(r"(?:^|,)\s*(req_count|req/min|avg_time|max_time|min_time)\s*[=:]\s*(" + NUMBER + r")(?:s)?(?=\s*(?:,|$))")
CHECKPOINT = re.compile(r"\bSaving checkpoint to\s+(\S{1,4096})")
CHECKPOINT_STEP = re.compile(r"(?:^|/)global_step_(\d+)(?:/|$)")
MAX_FIELDS = 192


def number(value, integer=False):
    try:
        parsed = int(value) if integer else float(value)
    except (ValueError, OverflowError):
        return None
    if integer and not 0 <= parsed <= (1 << 53) - 1:
        return None
    return float(parsed) if math.isfinite(parsed) else None


def parse_verl(message):
    result = []
    # Ray may add color and a deduplication suffix. Neither changes the values.
    for line in ANSI.sub("", message).splitlines():
        line = re.sub(r"\s*\[repeated \d+x across cluster\]\s*$", "", line).strip()
        match = SOURCE.search(line)
        component = match.group(1) if match else ""
        process = ("pid=" + match.group(2) + (", ip=" + match.group(3) if match.group(3) else "")) if match else ""

        def emit(kind, values, **metadata):
            if values:
                result.append(dict(framework="verl", metricKind=kind, component=component,
                                   process=process, metrics=values, **metadata))

        step_match = STEP.search(line)
        if step_match:
            step = number(step_match.group(1), True)
            if step is None:
                continue
            values = {}
            for key, raw in KV.findall(line[step_match.end():]):
                value = number(raw, key in ("training/global_step", "training/epoch"))
                if value is not None and len(values) < MAX_FIELDS:
                    values[key] = value
            if not any(k.startswith(("training/", "actor/", "critic/", "val-core/", "val-aux/")) for k in values):
                continue
            if "training/global_step" in values and values["training/global_step"] != step:
                continue
            values["step"] = step
            # step:0 can contain evaluation only; do not invent a training step.
            if any(k.startswith(("training/", "actor/", "critic/")) for k in values):
                emit("train", values)
            validation = {k: v for k, v in values.items() if k.startswith(("val-core/", "val-aux/"))}
            if validation:
                validation["step"] = step
                if "timing_s/testing" in values:
                    validation["timing_s/testing"] = values["timing_s/testing"]
                emit("eval", validation)
            if "timing_s/save_checkpoint" in values:
                emit("checkpoint", {"step": step, "timing_s/save_checkpoint": values["timing_s/save_checkpoint"]})
            continue

        checkpoint = CHECKPOINT.search(line)
        if checkpoint and component.startswith("TaskRunner"):
            path = checkpoint.group(1)
            step_match = CHECKPOINT_STEP.search(path)
            step = number(step_match.group(1), True) if step_match else None
            if step is not None:
                emit("checkpoint", {"step": step}, checkpointPath=path)
            continue

        if component not in ("TransferQueueController", "SimpleStorageUnit"):
            continue
        kind = "queue" if component == "TransferQueueController" else "storage"
        summary = SUMMARY.search(line)
        if summary:
            fields = ("Total success requests", "Total req/min", "Total avg process time")
            values = {k: number(v, i == 0) for i, (k, v) in enumerate(zip(fields, summary.groups()))}
            emit(kind + "_summary", {k: v for k, v in values.items() if v is not None})
        marker = "Per-operation statistics:"
        if marker in line:
            for operation, text in OPERATION.findall(line.split(marker, 1)[1])[:32]:
                values = {k: number(v, k == "req_count") for k, v in OP_VALUE.findall(text)}
                emit(kind + "_operation", {k: v for k, v in values.items() if v is not None}, operation=operation)
    return result
