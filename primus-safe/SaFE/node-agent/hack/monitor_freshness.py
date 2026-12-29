#!/usr/bin/env python3
"""Fail-closed freshness audit for an integrated Node Agent rollout."""

import argparse
import datetime as dt
import hashlib
import json
import os
import pathlib
import re
import stat
import sys


TERMINAL_WAL_PHASES = {"committed", "notification-acked"}


def fail(message: str) -> None:
    raise ValueError(message)


def load_json_file(path: pathlib.Path):
    info = path.lstat()
    if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1:
        fail(f"unsafe non-regular or hard-linked file: {path}")
    with path.open("r", encoding="utf-8") as stream:
        return json.load(stream)


def safe_directory(path: pathlib.Path) -> None:
    info = path.lstat()
    if not stat.S_ISDIR(info.st_mode):
        fail(f"unsafe non-directory path: {path}")


def parse_time(value: str) -> dt.datetime:
    # Go's RFC3339Nano formatter can emit up to nine fractional digits, while
    # Python datetime accepts microseconds (six). Truncating the final three
    # digits preserves ordering at the precision used by this rollout audit.
    match = re.fullmatch(r"(.+?)(\.\d+)?(Z|[+-]\d{2}:\d{2})", value)
    if match and match.group(2) and len(match.group(2)) > 7:
        value = match.group(1) + match.group(2)[:7] + match.group(3)
    if value.endswith("Z"):
        value = value[:-1] + "+00:00"
    parsed = dt.datetime.fromisoformat(value)
    if parsed.tzinfo is None:
        fail(f"timestamp has no timezone: {value}")
    return parsed.astimezone(dt.timezone.utc)


def pod_projection(pods: dict, nodes: list[str]) -> dict:
    values = {}
    for pod in pods.get("items", []):
        node = pod.get("spec", {}).get("nodeName", "")
        if node not in nodes:
            continue
        statuses = [item for item in pod.get("status", {}).get("containerStatuses", []) if item.get("name") == "node-agent"]
        if node in values or len(statuses) != 1:
            fail(f"Node {node} does not have exactly one node-agent Pod/container status")
        status = statuses[0]
        values[node] = {
            "podName": pod.get("metadata", {}).get("name", ""),
            "podUID": pod.get("metadata", {}).get("uid", ""),
            "startTime": pod.get("status", {}).get("startTime", ""),
            "containerID": status.get("containerID", ""),
            "imageID": status.get("imageID", ""),
            "restartCount": status.get("restartCount"),
            "ready": status.get("ready"),
        }
    if sorted(values) != sorted(nodes):
        fail("Pod Node set does not exactly match the frozen target set")
    for node, value in values.items():
        if not value["podUID"] or not value["containerID"] or not value["imageID"] or value["restartCount"] != 0 or value["ready"] is not True:
            fail(f"Pod identity/readiness is incomplete or restarted on {node}")
        parse_time(value["startTime"])
    return values


def audit(args: argparse.Namespace) -> dict:
    root = pathlib.Path(args.state_root)
    safe_directory(root)
    nodes = json.loads(args.nodes_json)
    if not isinstance(nodes, list) or not nodes or len(set(nodes)) != len(nodes) or any(not isinstance(v, str) or not v for v in nodes):
        fail("target Node JSON is invalid")
    with open(args.pods_json, "r", encoding="utf-8") as stream:
        pods = json.load(stream)
    pod_state = pod_projection(pods, nodes)
    with open(args.monitors, "r", encoding="utf-8") as stream:
        catalog = json.load(stream)
    enabled = sorted(value["id"] for value in catalog["monitors"].values() if value.get("toggle") == "on")
    if not enabled:
        fail("monitor catalog has no enabled checks")
    since = parse_time(args.since) if args.since else None
    results = {}
    for node in nodes:
        node_dir = root / node
        safe_directory(node_dir)
        fsm_dir = node_dir / "fsm"
        safe_directory(fsm_dir)
        node_results = {}
        pod_start = parse_time(pod_state[node]["startTime"])
        lower_bound = max(filter(None, [pod_start, since])) if since else pod_start
        for monitor_id in enabled:
            value = load_json_file(fsm_dir / f"{monitor_id}.json")
            if value.get("monitorId") != monitor_id or value.get("generation") != args.revision:
                fail(f"FSM identity/generation mismatch: node={node} monitor={monitor_id}")
            result = value.get("lastResult")
            if result not in {"healthy", "fault", "unknown"} and not (monitor_id == "211" and result == "filtered"):
                fail(f"monitor has no explicit result: node={node} monitor={monitor_id}")
            observed = parse_time(value.get("lastResultAt", ""))
            if observed < lower_bound:
                fail(f"monitor result is stale: node={node} monitor={monitor_id} observed={observed.isoformat()} bound={lower_bound.isoformat()}")
            node_results[monitor_id] = {"result": result, "observedAt": observed.isoformat()}
        pending = node_dir / "pending-observation"
        if pending.exists():
            safe_directory(pending)
            if any(pending.iterdir()):
                fail(f"pending observations remain on {node}")
        wal = node_dir / "state-transition.wal"
        if wal.exists() and wal.stat().st_size:
            latest = {}
            info = wal.lstat()
            if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1:
                fail(f"unsafe WAL path on {node}")
            with wal.open("r", encoding="utf-8") as stream:
                for line in stream:
                    record = json.loads(line)
                    transition_id = record.get("transitionId")
                    if not transition_id:
                        fail(f"WAL record has no transitionId on {node}")
                    latest[transition_id] = record
            unfinished = [key for key, value in latest.items() if value.get("phase") not in TERMINAL_WAL_PHASES]
            if unfinished:
                fail(f"unfinished WAL transitions on {node}: {unfinished}")
        results[node] = node_results
    canonical = json.dumps({"pods": pod_state, "results": results}, ensure_ascii=False, sort_keys=True, separators=(",", ":"))
    return {
        "schemaVersion": "primus-safe.node-agent.monitor-freshness/v1",
        "revision": args.revision,
        "enabledMonitorCount": len(enabled),
        "nodeCount": len(nodes),
        "pods": pod_state,
        "sampleSha256": "sha256:" + hashlib.sha256(canonical.encode()).hexdigest(),
    }


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--state-root", required=True)
    parser.add_argument("--nodes-json", required=True)
    parser.add_argument("--pods-json", required=True)
    parser.add_argument("--monitors", required=True)
    parser.add_argument("--revision", required=True)
    parser.add_argument("--since", default="")
    args = parser.parse_args()
    try:
        print(json.dumps(audit(args), ensure_ascii=False, sort_keys=True))
    except (OSError, ValueError, json.JSONDecodeError) as exc:
        print(f"monitor freshness validation failed: {exc}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
