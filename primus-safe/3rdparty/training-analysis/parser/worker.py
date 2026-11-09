#!/usr/bin/env python3
"""Persistent NDJSON parser child. Network and Kubernetes access are unused."""

from __future__ import annotations

import json
import os
import sys
from typing import Any, Dict

from rules import RuleEngine

VERSION = "training-analysis/v4"


def emit(value: Dict[str, Any]) -> None:
    sys.stdout.write(json.dumps(value, ensure_ascii=False, separators=(",", ":")) + "\n")
    sys.stdout.flush()


def main() -> int:
    emit({"type": "ready", "version": VERSION, "rules": 8, "pid": os.getpid()})
    for raw in sys.stdin:
        try:
            request = json.loads(raw)
            request_id = str(request.get("id") or "")
            kind = request.get("type")
            if kind == "reset":
                emit({"type": "result", "id": request_id, "observations": [], "nextState": {}})
                continue
            if kind != "batch" or not isinstance(request.get("records"), list):
                raise ValueError("expected a batch request with records")
            scope = str(request.get("sessionScope") or "")
            if not scope:
                raise ValueError("sessionScope is required")
            engine = RuleEngine(multiline_enabled=bool(request.get("multilineEnabled", False)))
            engine.load_state(request.get("parserState") or {})
            observations = []
            for record in request["records"]:
                if not isinstance(record, dict):
                    raise ValueError("record must be an object")
                record["sessionScope"] = scope
                observations.extend(engine.analyze(record))
            emit({"type": "result", "id": request_id, "observations": observations, "nextState": engine.export_state()})
        except Exception as exc:  # keep protocol alive and make the batch fail explicitly
            emit({"type": "error", "id": locals().get("request_id", ""), "error": str(exc)[:1024]})
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
