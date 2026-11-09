"""Bounded, deterministic training-log rules used by the parser child.

Seven rules inspect log text here. ``log-hang`` is the eighth rule family and
is evaluated by the Go controller because it needs Kubernetes readiness and a
durable wall clock rather than a regex.
"""

from __future__ import annotations

import math
import re
from dataclasses import dataclass
from typing import Any, Dict, Iterable, List, Optional, Tuple


MAX_STATE_LINE_BYTES = 4096
MAX_STATE_SUMMARY_BYTES = 8192
MAX_TRACE_LINES = 512
MAX_TRACE_BYTES = 512 * 1024
MAX_SAFE_INTEGER = (1 << 53) - 1


def bounded_line(line: Any, max_bytes: int = MAX_STATE_LINE_BYTES) -> str:
    """Return a valid UTF-8 string whose encoded size cannot exceed max_bytes."""
    data = str(line).encode("utf-8", "replace")[:max_bytes]
    return data.decode("utf-8", "ignore")


ITERATION = re.compile(r"\biteration\s+(\d+)\s*/\s*(\d+)", re.I)
CONSUMED_SAMPLES = re.compile(r"\bconsumed\s+samples\s*:\s*(\d+)\b", re.I)
FAIRSEQ_EPOCH = re.compile(r"(?:^|\|)\s*epoch\s+([\d.]+)", re.I)
FAIRSEQ_LOSS = re.compile(r"(?:^|\|)\s*loss\s+([+-]?(?:\d+(?:\.\d*)?|\.\d+)(?:[eE][+-]?\d+)?)", re.I)
FAIRSEQ_GNORM = re.compile(r"(?:^|\|)\s*gnorm\s+([+-]?(?:\d+(?:\.\d*)?|\.\d+)(?:[eE][+-]?\d+)?)", re.I)
FAIRSEQ_WPS = re.compile(r"(?:^|\|)\s*wps\s+([\d.]+)", re.I)
FAIRSEQ_UPS = re.compile(r"(?:^|\|)\s*ups\s+([\d.]+)", re.I)
FAIRSEQ_LR = re.compile(r"(?:^|\|)\s*lr\s+([+-]?(?:\d+(?:\.\d*)?|\.\d+)(?:[eE][+-]?\d+)?)", re.I)
LOSS = re.compile(r"\b(?:lm\s+)?loss\s*[:=]\s*([+-]?(?:\d+(?:\.\d*)?|\.\d+)(?:[eE][+-]?\d+)?)", re.I)
GRAD = re.compile(r"\bgrad(?:ient)?(?:\s+norm|_norm)?\s*[:=]\s*([+-]?(?:\d+(?:\.\d*)?|\.\d+)(?:[eE][+-]?\d+)?)", re.I)
TFLOPS = re.compile(r"\bthroughput per (?:GPU|HCU)\s*\(TFLOP/s/(?:GPU|HCU)\)\s*:\s*([\d.]+)", re.I)
STEP_TIME = re.compile(r"\belapsed time per iteration \(ms\)\s*:\s*([\d.]+)", re.I)
NAN_COUNT = re.compile(r"\bnumber of nan iterations\s*:\s*(\d+)", re.I)
RANK = re.compile(r"(?:\[rank\s*|\bRank\s+)(\d+)", re.I)

TORCHRUN_ROOT = re.compile(r"Root Cause \(first observed failure\)|ChildFailedError", re.I)
TORCHRUN_EXIT = re.compile(r"\bexitcode\s*:\s*(-?\d+)", re.I)
NCCL_TIMEOUT = re.compile(
    r"Watchdog caught collective operation timeout|ran for \d+ milliseconds before timing out|"
    r"timed out (?:waiting for|running) (?:collective|NCCL|RCCL)|"
    r"(?:NCCL|RCCL)[^\n]{0,120}(?:watchdog|collective)[^\n]{0,120}tim(?:e|ed)out",
    re.I,
)
NCCL_CONFIG_NEGATIVE = re.compile(
    r"NCCL_IB_TIMEOUT|TIMEOUT\(ms\)|DUMP_ON_TIMEOUT|HEARTBEAT_TIMEOUT|WAIT_TIMEOUT",
    re.I,
)
NCCL_CONFIG_LINE = re.compile(r"initialization options|environments:|\bTORCH_NCCL_", re.I)
TRANSPORT_CLOSED = re.compile(
    r"Connection (?:closed|reset) by peer|Broken pipe|Socket Timeout|"
    r"connection unexpectedly closed",
    re.I,
)
IB_COMPLETION = re.compile(
    r"send completion with error\s*:\s*(?:Work Request Flushed Error|Local Protection Error|Retry Exceeded)|"
    r"(?:ibv_poll_cq|mlx5)[^\n]{0,120}(?:error|failed)",
    re.I,
)
TRACEBACK_START = re.compile(r"(?:\[rank\s*\d+\]:\s*)?Traceback \(most recent call last\):", re.I)
TRACEBACK_END = re.compile(
    r"^(?:\[rank\s*\d+\]:\s*)?(?:[A-Za-z_][\w.]*"
    r"(?:Error|Exception)|DistBackendError|AttributeError|RuntimeError|"
    r"AssertionError|ValueError|TypeError):(?:\s*.*)?$",
    re.I,
)
FATAL_PYTHON = re.compile(r"(?:\[rank\s*\d+\]:\s*)?Fatal Python error\s*:\s*(.+)", re.I)
EXPLICIT_NAN_INF = re.compile(
    r"found NaN|Unexpected result nan|loss\s*[:=]\s*(?:nan|inf|-inf)\b|"
    r"grad(?:ient)?(?:\s+norm|_norm)?\s*[:=]\s*(?:nan|inf|-inf)\b|"
    r"overflow detected|non[- ]finite",
    re.I,
)
CHECKPOINT_SUCCESS = re.compile(
    r"(?:successfully|finished|completed)\s+(?:saved|saving)\s+(?:the\s+)?checkpoint|"
    r"checkpoint\s+(?:was\s+)?saved\s+(?:successfully|to\s+\S+)|"
    r"save-checkpoint\s+\.{2,}\s*:\s*\([\d.]+\s*,\s*[\d.]+\)",
    re.I,
)
CHECKPOINT_START_ONLY = re.compile(r"\bsaving checkpoint at iteration\b", re.I)

SLIME_STEP         = re.compile(r"\bstep\s+(\d+)\s*:\s*\{")
SLIME_ROLLOUT      = re.compile(r"\brollout\s+(\d+)\s*:\s*\{")
SLIME_PERF_TRAIN   = re.compile(r"\bperf\s+(\d+)\s*:\s*\{[^}]*'perf/step_time'")
SLIME_PERF_ROLLOUT = re.compile(r"\bperf\s+(\d+)\s*:\s*\{[^}]*'perf/rollout_time'")
SLIME_EVAL         = re.compile(r"\beval\s+(\d+)\s*:\s*\{")
SLIME_KV           = re.compile(
    r"'([\w/.-]+)'\s*:\s*([+-]?(?:\d+(?:\.\d*)?|\.\d+)(?:[eE][+-]?\d+)?)"
)

_SLIME_STEP_MAP: Dict[str, str] = {
    "train/step":                      "iteration",
    "train/loss":                      "loss",
    "train/grad_norm":                 "grad",
    "train/lr-pg_0":                   "lr",
    "train/lr-pg_1":                   "lr1",
    "train/pg_loss":                   "pgLoss",
    "train/entropy_loss":              "entropyLoss",
    "train/pg_clipfrac":               "pgClipfrac",
    "train/ppo_kl":                    "ppoKl",
    "train/kl_loss":                   "klLoss",
    "train/train_rollout_logprob_abs_diff": "logprobAbsDiff",
    "train/global_batch_size":         "globalBatchSize",
}

_SLIME_ROLLOUT_MAP: Dict[str, str] = {
    "rollout/response_lengths":  "responseLengths",
    "rollout/total_lengths":     "totalLengths",
    "rollout/rewards":           "rewards",
    "rollout/raw_reward":        "rawReward",
    "rollout/truncated":         "truncated",
    "rollout/rollout_log_probs": "rolloutLogProbs",
    "rollout/ref_log_probs":     "refLogProbs",
    "rollout/log_probs":         "logProbs",
    "rollout/kl":                "rolloutKl",
    "rollout/advantages":        "advantages",
    "rollout/returns":           "returns",
}

_SLIME_PERF_TRAIN_MAP: Dict[str, str] = {
    "perf/step_time":            "stepTimeSec",
    "perf/train_wait_time":      "trainWaitTimeSec",
    "perf/train_time":           "trainTimeSec",
    "perf/actor_train_time":     "actorTrainTimeSec",
    "perf/ref_log_probs_time":   "refLogProbsTimeSec",
    "perf/log_probs_time":       "logProbsTimeSec",
    "perf/update_weights_time":  "updateWeightsTimeSec",
    "perf/data_preprocess_time": "dataPreprocessTimeSec",
    "perf/actor_train_tflops":   "tflops",
    "perf/log_probs_tflops":     "logProbsTflops",
    "perf/ref_log_probs_tflops": "refLogProbsTflops",
    "perf/actor_train_tok_per_s": "tokPerS",
    "perf/wait_time_ratio":      "waitTimeRatio",
}

_SLIME_PERF_ROLLOUT_MAP: Dict[str, str] = {
    "perf/rollout_time":                         "rolloutTimeSec",
    "perf/tokens_per_gpu_per_sec":               "tokPerGpuPerSec",
    "perf/longest_sample_tokens_per_sec":        "longestSampleTokPerSec",
    "perf/effective_tokens_per_gpu_per_sec":     "effectiveTokPerGpuPerSec",
    "perf/longest_effective_sample_tokens_per_sec": "longestEffectiveTokPerSec",
    "rollout/response_len/mean":                 "rolloutRespLenMean",
    "rollout/response_len/median":               "rolloutRespLenMedian",
    "rollout/response_len/max":                  "rolloutRespLenMax",
    "rollout/response_len/min":                  "rolloutRespLenMin",
    "rollout/truncated_ratio":                   "rolloutTruncatedRatio",
    "rollout/prefix_cache_hit_rate":             "prefixCacheHitRate",
    "rollout/avg_cached_tokens_per_sample":      "avgCachedTokens",
    "rollout/repetition_frac":                   "repetitionFrac",
    "rollout/zero_std/count_0":                  "zeroStdCount0",
    "rollout/zero_std/count_1":                  "zeroStdCount1",
}


@dataclass
class TraceState:
    value: Dict[str, Any]


class RuleEngine:
    def __init__(self, multiline_enabled: bool = True) -> None:
        self._tracebacks: Dict[Tuple[str, ...], TraceState] = {}
        self.multiline_enabled = multiline_enabled

    def reset(self) -> None:
        self._tracebacks.clear()

    def load_state(self, value: Dict[str, Any]) -> None:
        self._tracebacks.clear()
        if not isinstance(value, dict):
            raise ValueError("parserState must be an object")
        if len(value) > 10000:
            raise ValueError("parserState has too many frames")
        for key, frame in value.items():
            if not isinstance(key, str) or not isinstance(frame, dict):
                raise ValueError("invalid parserState entry")
            clean = dict(frame)
            clean["summary"] = bounded_line(clean.get("summary", ""), MAX_STATE_SUMMARY_BYTES)
            clean["lineCount"] = min(max(int(clean.get("lineCount", 0)), 0), MAX_TRACE_LINES)
            clean["byteCount"] = min(max(int(clean.get("byteCount", 0)), 0), MAX_TRACE_BYTES)
            self._tracebacks[tuple(key.split("\x1f"))] = TraceState(value=clean)

    def export_state(self) -> Dict[str, Dict[str, Any]]:
        return {
            "\x1f".join(key): dict(state.value)
            for key, state in sorted(self._tracebacks.items())
        }

    def analyze(self, record: Dict[str, Any]) -> List[Dict[str, Any]]:
        message = str(record.get("message") or "")
        observations: List[Dict[str, Any]] = []
        metrics = self._metrics(message)
        if metrics:
            observations.append(self._observation(record, "training-metrics", "Metrics", "Info", "training progress", metrics=metrics))

        if TORCHRUN_ROOT.search(message):
            match = TORCHRUN_EXIT.search(message)
            detail = f"torchrun process exited with code {match.group(1)}" if match else "torchrun reported a child failure"
            observations.append(self._observation(record, "torchrun-exit", "ProcessExit", "Error", detail))

        is_nccl_config = NCCL_CONFIG_LINE.search(message) and NCCL_CONFIG_NEGATIVE.search(message)
        if NCCL_TIMEOUT.search(message) and not is_nccl_config:
            observations.append(self._observation(record, "nccl-timeout", "CollectiveTimeout", "Critical", self._summary(message)))

        if TRANSPORT_CLOSED.search(message):
            observations.append(self._observation(record, "transport-closed", "Transport", "Error", self._summary(message)))

        if IB_COMPLETION.search(message):
            observations.append(self._observation(record, "ib-completion-error", "RDMA", "Critical", self._summary(message)))

        if self.multiline_enabled:
            observations.extend(self._traceback(record, message))

        nan_count = NAN_COUNT.search(message)
        explicit_nonfinite = EXPLICIT_NAN_INF.search(message)
        if explicit_nonfinite or (nan_count and int(nan_count.group(1)) > 0):
            observations.append(self._observation(record, "explicit-nan-inf", "Numerical", "Error", self._summary(message)))

        if CHECKPOINT_SUCCESS.search(message) and not (CHECKPOINT_START_ONLY.search(message) and not CHECKPOINT_SUCCESS.search(message)):
            observations.append(self._observation(record, "checkpoint-saved", "Checkpoint", "Info", self._summary(message), recovery=True))
        return self._dedupe(observations)

    def _traceback(self, record: Dict[str, Any], message: str) -> List[Dict[str, Any]]:
        result: List[Dict[str, Any]] = []
        for line in message.splitlines() or [message]:
            rank_match = RANK.search(line)
            rank = int(rank_match.group(1)) if rank_match else None
            key = self._trace_key(record, rank)
            state = self._find_trace(record, rank)
            fatal = FATAL_PYTHON.search(line.strip())
            if fatal:
                result.append(self._observation(record, "python-traceback", "PythonException", "Error", self._summary(line)))
                if state is not None:
                    self._tracebacks.pop(self._key_for_state(state), None)
                continue
            if TRACEBACK_START.search(line):
                if state is not None:
                    # A new traceback proves that the preceding frame ended without
                    # a terminal line in the fetched context. Emit its useful prefix
                    # instead of silently overwriting it.
                    result.append(self._observation_from_state(state.value, "traceback superseded by a new traceback"))
                    self._tracebacks.pop(self._key_for_state(state), None)
                state = TraceState(value=self._new_trace_state(record, rank, line))
                self._tracebacks[key] = state
                continue
            if state is None:
                continue
            self._append_trace_state(state.value, record, line)
            if TRACEBACK_END.search(line.strip()):
                exception = TRACEBACK_END.match(line.strip())
                state.value["exceptionType"] = exception.group(0).split(":", 1)[0].split("]:")[-1].strip() if exception else "PythonException"
                state.value["terminalEvidenceId"] = str(record.get("evidenceId") or "")
                result.append(self._observation_from_state(state.value, ""))
                self._tracebacks.pop(self._key_for_state(state), None)
                state = None
        return result

    @staticmethod
    def _trace_key(record: Dict[str, Any], rank: Optional[int]) -> Tuple[str, ...]:
        return (
            str(record.get("indexUuid") or ""),
            str(record.get("primaryShard", 0)),
            str(record.get("podUid") or ""),
            str(record.get("containerId") or ""),
            str(record.get("stream") or ""),
            "" if rank is None else str(rank),
        )

    def _find_trace(self, record: Dict[str, Any], rank: Optional[int]) -> Optional[TraceState]:
        exact = self._tracebacks.get(self._trace_key(record, rank))
        if exact is not None or rank is not None:
            return exact
        prefix = self._trace_key(record, None)[:-1]
        matches = [state for key, state in self._tracebacks.items() if key[:-1] == prefix]
        return matches[0] if len(matches) == 1 else None

    def _key_for_state(self, state: TraceState) -> Tuple[str, ...]:
        for key, candidate in self._tracebacks.items():
            if candidate is state:
                return key
        return ()

    @staticmethod
    def _locator(record: Dict[str, Any]) -> Dict[str, Any]:
        return {
            "index": record.get("index", ""),
            "indexUuid": record.get("indexUuid", ""),
            "primaryShard": record.get("primaryShard", 0),
            "seqNo": record.get("seqNo", 0),
            "documentId": record.get("documentId", ""),
        }

    def _new_trace_state(self, record: Dict[str, Any], rank: Optional[int], line: str) -> Dict[str, Any]:
        locator = self._locator(record)
        return {
            "state": "collecting", "indexUuid": record.get("indexUuid", ""),
            "primaryShard": record.get("primaryShard", 0), "pod": record.get("pod", ""),
            "podUid": record.get("podUid", ""), "containerId": record.get("containerId", ""),
            "stream": record.get("stream", ""), "rank": rank, "node": record.get("node", ""),
            "role": record.get("role", ""), "replicaIndex": record.get("replicaIndex", 0),
            "start": locator, "last": locator, "startedAt": record.get("eventTime"),
            "lastEventTime": record.get("eventTime"), "lastEvidenceId": record.get("evidenceId", ""),
            "lineCount": 1, "byteCount": len(str(line).encode("utf-8", "replace")),
            "summary": bounded_line(line, MAX_STATE_SUMMARY_BYTES),
        }

    def _append_trace_state(self, state: Dict[str, Any], record: Dict[str, Any], line: str) -> None:
        state["last"] = self._locator(record)
        state["lastEventTime"] = record.get("eventTime")
        state["lastEvidenceId"] = record.get("evidenceId", "")
        state["lineCount"] = min(int(state.get("lineCount", 0)) + 1, MAX_TRACE_LINES)
        state["byteCount"] = min(int(state.get("byteCount", 0)) + len(str(line).encode("utf-8", "replace")), MAX_TRACE_BYTES)
        if state["lineCount"] <= 24:
            current = str(state.get("summary") or "")
            state["summary"] = bounded_line((current + "\n" + str(line)).strip(), MAX_STATE_SUMMARY_BYTES)

    def _observation_from_state(self, state: Dict[str, Any], suffix: str) -> Dict[str, Any]:
        message = self._summary(str(state.get("summary") or "Python traceback"))
        if suffix:
            message = self._summary(message + " [" + suffix + "]")
        record = {
            "evidenceId": state.get("terminalEvidenceId") or state.get("lastEvidenceId", ""),
            "eventTime": state.get("lastEventTime") or state.get("startedAt"),
            "pod": state.get("pod", ""), "podUid": state.get("podUid", ""),
            "containerId": state.get("containerId", ""), "stream": state.get("stream", ""),
            "node": state.get("node", ""), "role": state.get("role", ""),
            "replicaIndex": state.get("replicaIndex", 0), "rank": state.get("rank"),
            "index": state.get("last", {}).get("index", ""),
            "indexUuid": state.get("last", {}).get("indexUuid", ""),
            "primaryShard": state.get("last", {}).get("primaryShard", 0),
            "seqNo": state.get("last", {}).get("seqNo", 0),
            "documentId": state.get("last", {}).get("documentId", ""),
        }
        observation = self._observation(record, "python-traceback", "PythonException", "Error", message)
        if state.get("rank") is not None:
            observation["rank"] = int(state["rank"])
        return observation

    @staticmethod
    def _metrics(message: str) -> Dict[str, float]:
        for fn in (
            RuleEngine._megatron_metrics,
            RuleEngine._slime_metrics,
        ):
            result = fn(message)
            if result:
                return result
        return {}

    @staticmethod
    def _megatron_metrics(message: str) -> Dict[str, float]:
        iteration = ITERATION.search(message)
        epoch = FAIRSEQ_EPOCH.search(message)
        if not iteration and not epoch:
            return {}
        values: Dict[str, float] = {}
        if iteration:
            current = RuleEngine._number(iteration.group(1), safe_integer=True)
            total = RuleEngine._number(iteration.group(2), safe_integer=True)
            if current is not None:
                values["iteration"] = current
            if total is not None:
                values["totalIterations"] = total
        if epoch:
            value = RuleEngine._number(epoch.group(1))
            if value is not None:
                values["epoch"] = value
        if "iteration" not in values and "epoch" not in values:
            return {}
        consumed = CONSUMED_SAMPLES.search(message)
        if consumed:
            value = RuleEngine._number(consumed.group(1), safe_integer=True)
            if value is not None:
                values["consumedSamples"] = value
        patterns = (
            ("loss", LOSS if iteration else FAIRSEQ_LOSS),
            ("grad", GRAD),
            ("gnorm", FAIRSEQ_GNORM),
            ("tflops", TFLOPS),
            ("stepTimeMs", STEP_TIME),
            ("wps", FAIRSEQ_WPS),
            ("ups", FAIRSEQ_UPS),
            ("lr", FAIRSEQ_LR),
        )
        for key, pattern in patterns:
            match = pattern.search(message)
            if match:
                value = RuleEngine._number(match.group(1))
                if value is not None:
                    values[key] = value
        return values

    @staticmethod
    def _slime_metrics(message: str) -> Dict[str, float]:
        m = SLIME_STEP.search(message)
        if m:
            raw = {k: v for k, v in SLIME_KV.findall(message)}
            values: Dict[str, float] = {}
            for src, dst in _SLIME_STEP_MAP.items():
                if src in raw:
                    v = RuleEngine._number(raw[src], safe_integer=(src == "train/step" or src == "train/global_batch_size"))
                    if v is not None:
                        values[dst] = v
            if "iteration" not in values:
                return {}
            return values

        m = SLIME_ROLLOUT.search(message)
        if m:
            raw = {k: v for k, v in SLIME_KV.findall(message)}
            values = {}
            for src, dst in _SLIME_ROLLOUT_MAP.items():
                if src in raw:
                    v = RuleEngine._number(raw[src])
                    if v is not None:
                        values[dst] = v
            return values

        m = SLIME_PERF_TRAIN.search(message)
        if m:
            raw = {k: v for k, v in SLIME_KV.findall(message)}
            values = {}
            for src, dst in _SLIME_PERF_TRAIN_MAP.items():
                if src in raw:
                    v = RuleEngine._number(raw[src])
                    if v is not None:
                        values[dst] = v
            return values

        m = SLIME_PERF_ROLLOUT.search(message)
        if m:
            raw = {k: v for k, v in SLIME_KV.findall(message)}
            values = {}
            for src, dst in _SLIME_PERF_ROLLOUT_MAP.items():
                if src in raw:
                    v = RuleEngine._number(raw[src])
                    if v is not None:
                        values[dst] = v
            return values

        m = SLIME_EVAL.search(message)
        if m:
            raw = {k: v for k, v in SLIME_KV.findall(message)}
            if not raw:
                return {}
            # Derive dataset name from the shortest eval/* key (the top-level score key).
            dataset = ""
            for key in raw:
                if key.startswith("eval/") and "/" not in key[5:] and "-" not in key[5:]:
                    dataset = key[5:]
                    break
            if not dataset:
                return {}
            prefix_slash = f"eval/{dataset}/"
            prefix_dash  = f"eval/{dataset}-"
            _eval_map = {
                f"eval/{dataset}":                           "evalScore",
                f"{prefix_dash}truncated_ratio":            "evalTruncatedRatio",
                f"{prefix_slash}truncated_ratio":           "evalTruncatedRatio",
                f"{prefix_slash}response_len/mean":         "evalRespLenMean",
                f"{prefix_slash}response_len/median":       "evalRespLenMedian",
                f"{prefix_slash}response_len/max":          "evalRespLenMax",
                f"{prefix_slash}response_len/min":          "evalRespLenMin",
                f"{prefix_slash}prefix_cache_hit_rate":     "evalPrefixCacheHitRate",
                f"{prefix_slash}avg_cached_tokens_per_sample": "evalAvgCachedTokens",
                f"{prefix_slash}repetition_frac":           "evalRepetitionFrac",
            }
            values = {}
            for src, dst in _eval_map.items():
                if src in raw and dst not in values:
                    v = RuleEngine._number(raw[src])
                    if v is not None:
                        values[dst] = v
            return values

        return {}

    @staticmethod
    def _number(raw: Any, safe_integer: bool = False) -> Optional[float]:
        try:
            if safe_integer:
                integer = int(str(raw), 10)
                if integer < 0 or integer > MAX_SAFE_INTEGER:
                    return None
                return float(integer)
            value = float(raw)
        except (TypeError, ValueError, OverflowError):
            return None
        return value if math.isfinite(value) else None

    @staticmethod
    def _observation(record: Dict[str, Any], rule: str, category: str, severity: str, message: str, **extra: Any) -> Dict[str, Any]:
        observation: Dict[str, Any] = {
            "evidenceId": record.get("evidenceId", ""),
            "rule": rule,
            "category": category,
            "severity": severity,
            "eventTime": record.get("eventTime"),
            "message": message,
            "pod": record.get("pod", ""),
            "podUid": record.get("podUid", ""),
            "containerId": record.get("containerId", ""),
            "node": record.get("node", ""),
            "role": record.get("role", ""),
            "replicaIndex": record.get("replicaIndex", 0),
            "locator": {
                "index": record.get("index", ""),
                "indexUuid": record.get("indexUuid", ""),
                "primaryShard": record.get("primaryShard", 0),
                "seqNo": record.get("seqNo", 0),
                "documentId": record.get("documentId", ""),
            },
        }
        rank = RANK.search(str(record.get("message") or ""))
        if rank:
            observation["rank"] = int(rank.group(1))
        observation.update(extra)
        return observation

    @staticmethod
    def _summary(message: str) -> str:
        compact = " ".join(message.split())
        return compact[:2048]

    @staticmethod
    def _dedupe(observations: Iterable[Dict[str, Any]]) -> List[Dict[str, Any]]:
        result: List[Dict[str, Any]] = []
        seen = set()
        for item in observations:
            key = (item.get("rule"), item.get("evidenceId"))
            if key not in seen:
                seen.add(key)
                result.append(item)
        return result
