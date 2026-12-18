"""Bounded, deterministic training-log rules used by the parser child.

Eight base rule families inspect log text here. The specific fault classifiers
are subrules of the fault family, while ``log-hang`` is evaluated by the Go
controller because it needs Kubernetes readiness and a durable wall clock.
"""

from __future__ import annotations

import math
import re
from dataclasses import dataclass
from typing import Any, Dict, Iterable, List, Optional, Tuple
from verl_rules import ANSI, parse_verl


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
ANSI_ESCAPE = re.compile(r"\x1b\[[0-?]*[ -/]*[@-~]")
PROCESS_PREFIX = re.compile(r"^(?:\([^\)\r\n]{1,256}\)\s*)+")
RAY_REPEAT_SUFFIX = re.compile(r"\s+\[repeated\s+\d+(?:x|\s+times?)?\s+across\s+cluster\]\s*$", re.I)
TRACE_PREFIX = r"(?:\[[^\]]+\]\s*:?\s*)*"
# Match a complete header after logging prefixes, including prefixes unknown to
# us. Requiring the header to end the line excludes quoted code and prose such
# as `print("Traceback ...")` and `Traceback ... is an example`.
TRACEBACK_START = re.compile(r"(?:^|[\s:|])Traceback\s+\(most recent call last\)\s*:?\s*$", re.I)
LOG_TIMESTAMP = r"(?:\d{4}-\d{2}-\d{2}[T ]|\d{2}-\d{2}\s+)\d{2}:\d{2}:\d{2}(?:[.,]\d+)?(?:Z|[+-]\d{2}:?\d{2})?"
LOG_PREFIX = re.compile(
    rf"^(?:{LOG_TIMESTAMP}|(?:TRACE|DEBUG|INFO|WARN(?:ING)?|ERROR|CRITICAL|FATAL)\b|\[[^\]\r\n]{{1,256}}\])\s*[:|\-]?\s*",
    re.I,
)
TRACEBACK_END = re.compile(
    rf"^{TRACE_PREFIX}(?:[A-Za-z_][\w.]*"
    r"(?:Error|Exception)|DistBackendError|AttributeError|RuntimeError|"
    r"AssertionError|ValueError|TypeError):(?:\s*.*)?$",
    re.I,
)
FATAL_PYTHON = re.compile(rf"{TRACE_PREFIX}Fatal Python error\s*:\s*(.+)", re.I)

# These are intentionally narrower than the traceback fallback. A specific
# match is selected once per traceback, so the same failure printed by every
# rank is still one rule family and can be merged by the Go episode aggregator.
SPECIFIC_FAULTS = (
    ("numerical-inf", "NumericalInf", "Critical", 100, re.compile(
        r"\bfound\s+Inf\b|\bUnexpected\s+result\s+inf\b|"
        r"\blocal\s+grad(?:ient)?\s+norm\b[^\r\n]{0,100}\bInf\b", re.I)),
    ("memory-failure", "MemoryFailure", "Critical", 95, re.compile(
        r"\b(?:OOM|out\s+of\s+memory)\b|memory\s+capacity\s+is\s+unbalanced", re.I)),
    ("nccl-error", "NCCLError", "Critical", 90, re.compile(
        r"\b(?:NCCL|RCCL)\s+error\b|"
        r"\b(?:CUDA|HIP)\b[^\r\n]{0,100}\bcollective\b[^\r\n]{0,100}"
        r"\b(?:failure|failed|error)\b|"
        r"\bcollective\b[^\r\n]{0,100}\b(?:CUDA|HIP)\b[^\r\n]{0,100}"
        r"\b(?:failure|failed|error)\b", re.I)),
    ("compiler-resource-failure", "CompilerResourceFailure", "Error", 80, re.compile(
        r"Device or resource busy", re.I)),
    ("server-process-failure", "ServerProcessFailure", "Critical", 75, re.compile(
        r"Server process terminated unexpectedly", re.I)),
    ("ray-node-failure", "RayNodeFailure", "Critical", 70, re.compile(
        r"Raylet is terminated|\bnode\b[^\r\n]{0,120}\bmarked dead\b", re.I)),
    ("ray-actor-failure", "RayActorFailure", "Error", 60, re.compile(
        r"\bActorDiedError\b|\bRayTaskError\b", re.I)),
    ("transport-error", "TransportError", "Error", 50, re.compile(
        r"Failed to send typed request|All connection attempts failed", re.I)),
    ("service-unavailable", "ServiceUnavailable", "Error", 40, re.compile(
        r"\b503\s+Service\s+Unavailable\b|\bno_available_workers\b", re.I)),
)
EXPLICIT_NAN_INF = re.compile(
    r"found NaN|Unexpected result nan|loss\s*[:=]\s*nan\b|"
    r"grad(?:ient)?(?:\s+norm|_norm)?\s*[:=]\s*nan\b|"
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
SLIME_PERF         = re.compile(r"\bperf\s+(\d+)\s*:\s*\{")
SLIME_EVAL         = re.compile(r"\beval\s+(\d+)\s*:\s*\{")
SLIME_KV           = re.compile(
    r"'([\w/.-]+)'\s*:\s*([+-]?(?:\d+(?:\.\d*)?|\.\d+)(?:[eE][+-]?\d+)?)"
)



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
        message = ANSI.sub("", str(record.get("message") or ""))
        observations: List[Dict[str, Any]] = []
        verl = parse_verl(message)
        for item in verl:
            observations.append(self._observation(record, "training-metrics", "Metrics", "Info", "verl metrics", **item))
        metrics = {} if verl else self._metrics(message)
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
        else:
            for line in message.splitlines() or [message]:
                normalized = self._normalize_line(line)
                # A header is evidence by itself; detecting it does not require
                # a source with reliable cross-document ordering.
                if TRACEBACK_START.search(normalized):
                    observations.append(self._traceback_header(record))
                # Prefix cleanup is for traceback boundaries. Specific fault
                # rules still inspect the original text (e.g. "[CUDA OOM]").
                fault_line = ANSI_ESCAPE.sub("", line).strip()
                fault = self._specific_fault(fault_line)
                if fault is not None:
                    observations.append(self._specific_observation(record, fault, fault_line))

        nan_count = NAN_COUNT.search(message)
        explicit_nonfinite = EXPLICIT_NAN_INF.search(message)
        if explicit_nonfinite or (nan_count and int(nan_count.group(1)) > 0):
            observations.append(self._observation(record, "explicit-nan-inf", "Numerical", "Error", self._summary(message)))

        if CHECKPOINT_SUCCESS.search(message) and not (CHECKPOINT_START_ONLY.search(message) and not CHECKPOINT_SUCCESS.search(message)):
            observations.append(self._observation(record, "checkpoint-saved", "Checkpoint", "Info", self._summary(message), recovery=True))
        return self._dedupe(observations)

    def _traceback(self, record: Dict[str, Any], message: str) -> List[Dict[str, Any]]:
        result: List[Dict[str, Any]] = []
        for raw_line in message.splitlines() or [message]:
            line = self._normalize_line(raw_line)
            fault_line = ANSI_ESCAPE.sub("", raw_line).strip()
            rank_match = RANK.search(fault_line)
            rank = int(rank_match.group(1)) if rank_match else None
            key = self._trace_key(record, rank)
            state = self._find_trace(record, rank)
            fault = self._specific_fault(fault_line)
            fatal = FATAL_PYTHON.search(line)
            if fatal:
                if state is not None:
                    self._record_trace_fault(state.value, record, fault_line, fault)
                    result.extend(self._finish_trace(state.value, ""))
                    self._tracebacks.pop(self._key_for_state(state), None)
                elif fault is not None:
                    result.append(self._specific_observation(record, fault, fault_line))
                else:
                    result.append(self._observation(record, "python-traceback", "PythonException", "Error", self._summary(line)))
                continue
            if TRACEBACK_START.search(line):
                if state is not None:
                    # A new traceback proves that the preceding frame ended without
                    # a terminal line in the fetched context. Emit its useful prefix
                    # instead of silently overwriting it.
                    result.extend(self._finish_trace(state.value, "traceback superseded by a new traceback"))
                    self._tracebacks.pop(self._key_for_state(state), None)
                state = TraceState(value=self._new_trace_state(record, rank, line))
                self._tracebacks[key] = state
                self._record_trace_fault(state.value, record, fault_line, fault)
                # Report now: a killed process or a truncated log may never
                # produce a terminal exception line. Persist this flag through
                # the existing Go TraceFrameState.Emitted field to avoid
                # reporting the same generic traceback again after a restart.
                result.append(self._traceback_header(record))
                state.value["emitted"] = True
                continue
            if state is None:
                # With multiline parsing enabled, lines outside a traceback still
                # need the concrete rules (503, Raylet, transport, and so on).
                if fault is not None:
                    result.append(self._specific_observation(record, fault, fault_line))
                continue
            self._append_trace_state(state.value, record, line)
            self._record_trace_fault(state.value, record, fault_line, fault)
            if TRACEBACK_END.search(line):
                exception = TRACEBACK_END.match(line)
                state.value["exceptionType"] = exception.group(0).split(":", 1)[0].split("]: ")[-1].strip() if exception else "PythonException"
                state.value["terminalEvidenceId"] = str(record.get("evidenceId") or "")
                result.extend(self._finish_trace(state.value, ""))
                self._tracebacks.pop(self._key_for_state(state), None)
                state = None
        return result

    @staticmethod
    def _normalize_line(line: Any) -> str:
        value = ANSI_ESCAPE.sub("", str(line)).strip()
        value = RAY_REPEAT_SUFFIX.sub("", value).strip()
        # Prefixes can be nested: (Worker pid=...) ERROR 11-19 09:20:18
        # [multiproc_executor.py:944] ValueError: ... . Strip one layer at a
        # time; each iteration must consume characters. Rank is read from the
        # original line before these prefixes are removed.
        while value:
            if FATAL_PYTHON.match(value):
                break  # "Fatal Python error" is the exception, not a log level.
            stripped = PROCESS_PREFIX.sub("", value).strip()
            stripped = LOG_PREFIX.sub("", stripped, count=1).strip()
            if stripped == value:
                break
            value = stripped
        return value

    def _traceback_header(self, record: Dict[str, Any]) -> Dict[str, Any]:
        return self._observation(record, "python-traceback", "PythonException", "Error",
                                 "Python traceback detected; see the original log for details.")

    def _finish_trace(self, state: Dict[str, Any], suffix: str) -> List[Dict[str, Any]]:
        # Keep more specific classifiers (OOM, NCCL, Ray actor, etc.). The
        # generic header has already been reported, including its exact locator.
        if state.get("emitted") and not state.get("faultRule"):
            return []
        return [self._observation_from_state(state, suffix)]

    @staticmethod
    def _specific_fault(line: str) -> Optional[Tuple[str, str, str, int]]:
        matches = []
        for rule, category, severity, priority, pattern in SPECIFIC_FAULTS:
            if pattern.search(line):
                matches.append((rule, category, severity, priority))
        if not matches:
            return None
        return max(matches, key=lambda item: item[3])

    def _record_trace_fault(
        self, state: Dict[str, Any], record: Dict[str, Any], line: str,
        fault: Optional[Tuple[str, str, str, int]],
    ) -> None:
        if fault is None:
            return
        if int(state.get("faultPriority", -1)) >= fault[3]:
            return
        state["faultRule"], state["faultCategory"], state["faultSeverity"], state["faultPriority"] = fault
        state["faultEvidenceId"] = str(record.get("evidenceId") or "")
        state["faultMessage"] = self._summary(line)

    def _specific_observation(
        self, record: Dict[str, Any], fault: Tuple[str, str, str, int], line: str,
    ) -> Dict[str, Any]:
        rule, category, severity, _ = fault
        return self._observation(record, rule, category, severity, self._summary(line))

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
            "faultRule": "", "faultCategory": "", "faultSeverity": "",
            "faultPriority": -1, "faultEvidenceId": "", "faultMessage": "",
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
        rule = str(state.get("faultRule") or "python-traceback")
        category = str(state.get("faultCategory") or "PythonException")
        severity = str(state.get("faultSeverity") or "Error")
        if state.get("faultMessage"):
            message = str(state["faultMessage"])
            if suffix:
                message = self._summary(message + " [" + suffix + "]")
        record = {
            "evidenceId": state.get("faultEvidenceId") or state.get("terminalEvidenceId") or state.get("lastEvidenceId", ""),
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
        observation = self._observation(record, rule, category, severity, message)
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
            step_num = RuleEngine._number(m.group(1), safe_integer=True)
            raw = SLIME_KV.findall(message)
            values: Dict[str, float] = {}
            for k, v in raw:
                parsed = RuleEngine._number(v, safe_integer=(k in ("train/step", "train/global_batch_size")))
                if parsed is not None:
                    values[k] = parsed
            if "train/step" not in values:
                return {}
            if step_num is not None:
                values["step"] = step_num
            return values

        m = SLIME_ROLLOUT.search(message)
        if m:
            step_num = RuleEngine._number(m.group(1), safe_integer=True)
            values = RuleEngine._slime_kv_all(message)
            if step_num is not None:
                values["step"] = step_num
            return values

        m = SLIME_PERF.search(message)
        if m:
            step_num = RuleEngine._number(m.group(1), safe_integer=True)
            values = RuleEngine._slime_kv_all(message)
            if step_num is not None:
                values["step"] = step_num
            return values

        m = SLIME_EVAL.search(message)
        if m:
            step_num = RuleEngine._number(m.group(1), safe_integer=True)
            values = RuleEngine._slime_kv_all(message)
            if step_num is not None:
                values["step"] = step_num
            return values

        return {}

    @staticmethod
    def _slime_kv_all(message: str) -> Dict[str, float]:
        values: Dict[str, float] = {}
        for k, v in SLIME_KV.findall(message):
            parsed = RuleEngine._number(v)
            if parsed is not None:
                values[k] = parsed
        return values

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
            key = (item.get("rule"), item.get("evidenceId"), item.get("metricKind"),
                   item.get("component"), item.get("process"), item.get("operation"))
            if item.get("framework") == "verl":
                # A source record can contain several lines, including a
                # checkpoint path followed by its duration or multiple steps.
                key += (tuple(sorted(item.get("metrics", {}).items())), item.get("checkpointPath"))
            if key not in seen:
                seen.add(key)
                result.append(item)
        return result
