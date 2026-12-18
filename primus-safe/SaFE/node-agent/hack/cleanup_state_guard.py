#!/usr/bin/env python3
"""Validate the ownership boundary for standalone Node state cleanup.

The shell lifecycle code owns Kubernetes discovery.  This helper validates the
normalized records produced by the shared mode-lock helpers and by
fault_ownership_guard.py.  It deliberately distinguishes migration blockers
from damaged standalone fencing so operators are directed to the right,
explicit recovery path instead of bypassing the ownership proof.
"""

from __future__ import annotations

import argparse
import json
import sys
from typing import Any


class CleanupGuardError(ValueError):
    """The cluster does not have a complete standalone cleanup boundary."""


class MigrationRequired(CleanupGuardError):
    """Integrated or legacy state must use the formal migration workflow."""


def _object(value: Any, label: str) -> dict[str, Any]:
    if not isinstance(value, dict):
        raise CleanupGuardError(f"{label} must be an object")
    return value


def _array(value: Any, label: str) -> list[Any]:
    if not isinstance(value, list):
        raise CleanupGuardError(f"{label} must be an array")
    return value


def _migration(message: str) -> MigrationRequired:
    return MigrationRequired(
        f"{message}; run prepare-node-agent-migration.sh --phase inventory "
        "--dry-run and follow its two-phase migration workflow"
    )


def validate_cleanup_boundary(
    document: dict[str, Any], *, cluster_uid: str
) -> dict[str, Any]:
    """Return a stable lock identity or raise before any plan can be sealed."""

    if not isinstance(cluster_uid, str) or not cluster_uid:
        raise CleanupGuardError("the current cluster UID is empty")
    payload = _object(document, "input")
    anchors = _array(payload.get("anchors"), "input.anchors")
    local_fences = _array(payload.get("localFences"), "input.localFences")
    resource_managers = _object(
        payload.get("resourceManagers"), "input.resourceManagers"
    )
    deployments = _array(
        resource_managers.get("deployments"),
        "input.resourceManagers.deployments",
    )
    replica_sets = _array(
        resource_managers.get("replicaSets"),
        "input.resourceManagers.replicaSets",
    )
    pods = _array(resource_managers.get("pods"), "input.resourceManagers.pods")
    faults = _object(payload.get("faults"), "input.faults")
    owned_faults = _array(faults.get("owned"), "input.faults.owned")
    ambiguous_faults = _array(
        faults.get("ambiguous"), "input.faults.ambiguous"
    )
    _array(faults.get("ignored"), "input.faults.ignored")

    # These producers/consumers can make an integrated Condition/Fault/taint
    # chain live again.  They take precedence over a missing or damaged anchor
    # because the supported response is migration, never standalone cleanup.
    if deployments or replica_sets or pods:
        raise _migration("a resource-manager workload still exists")
    if owned_faults or ambiguous_faults:
        raise _migration("owned or ambiguous Node Agent Fault objects exist")
    if any(
        isinstance(record, dict) and record.get("mode") == "integrated"
        for record in anchors + local_fences
    ):
        raise _migration("an integrated mode anchor or local fence exists")

    if len(anchors) != 1:
        raise CleanupGuardError(
            "cleanup requires exactly one standalone anchor; use "
            "recover-mode-lock.sh for missing, duplicate, or torn fencing"
        )
    anchor = _object(anchors[0], "input.anchors[0]")
    token = anchor.get("token")
    phase = anchor.get("phase")
    if (
        anchor.get("mode") != "standalone"
        or anchor.get("clusterUid") != cluster_uid
        or not isinstance(token, str)
        or not token
        or not isinstance(anchor.get("name"), str)
        or not anchor.get("name")
        or not isinstance(anchor.get("uid"), str)
        or not anchor.get("uid")
        or anchor.get("uid") != anchor.get("anchorNodeUid")
        or phase not in (None, "releasing")
    ):
        raise CleanupGuardError(
            "the standalone anchor is incomplete, foreign, or outside the "
            "active/releasing protocol; use recover-mode-lock.sh"
        )

    normalized_fences: list[dict[str, str]] = []
    seen_nodes: set[str] = set()
    for index, raw_record in enumerate(local_fences):
        record = _object(raw_record, f"input.localFences[{index}]")
        name = record.get("name")
        node_uid = record.get("uid")
        if (
            record.get("mode") != "standalone"
            or record.get("clusterUid") != cluster_uid
            or record.get("token") != token
            or not isinstance(name, str)
            or not name
            or not isinstance(node_uid, str)
            or not node_uid
            or name in seen_nodes
        ):
            raise CleanupGuardError(
                "local fences are partial, duplicated, or do not match the "
                "standalone anchor cluster UID/token/mode; use "
                "recover-mode-lock.sh"
            )
        seen_nodes.add(name)
        normalized_fences.append(
            {
                "name": name,
                "uid": node_uid,
                "mode": "standalone",
                "clusterUid": cluster_uid,
                "token": token,
            }
        )

    normalized_fences.sort(key=lambda value: (value["name"], value["uid"]))
    return {
        "mode": "standalone",
        "clusterUid": cluster_uid,
        "token": token,
        "anchor": {
            "name": anchor["name"],
            "uid": anchor["uid"],
            "phase": "active" if phase is None else phase,
        },
        "localFences": normalized_fences,
    }


def validate_plan_targets(document: dict[str, Any], *, cluster_uid: str) -> None:
    """Require every selected Node to be covered by the sealed local fence."""

    plan = _object(document, "plan")
    if plan.get("clusterUid") != cluster_uid:
        raise CleanupGuardError("cleanup plan cluster UID does not match the live cluster")
    mode_lock = _object(plan.get("modeLock"), "plan.modeLock")
    if mode_lock.get("mode") != "standalone" or mode_lock.get("clusterUid") != cluster_uid:
        raise CleanupGuardError("cleanup plan does not carry a standalone mode lock for this cluster")
    fences = _array(mode_lock.get("localFences"), "plan.modeLock.localFences")
    fence_keys: set[tuple[str, str]] = set()
    for index, raw_fence in enumerate(fences):
        fence = _object(raw_fence, f"plan.modeLock.localFences[{index}]")
        key = (fence.get("name"), fence.get("uid"))
        if not all(isinstance(value, str) and value for value in key) or key in fence_keys:
            raise CleanupGuardError("cleanup plan contains an invalid or duplicate local fence")
        fence_keys.add(key)

    selected = _array(plan.get("nodes"), "plan.nodes")
    seen: set[tuple[str, str]] = set()
    for index, raw_node in enumerate(selected):
        node = _object(raw_node, f"plan.nodes[{index}]")
        key = (node.get("name"), node.get("uid"))
        if not all(isinstance(value, str) and value for value in key) or key in seen:
            raise CleanupGuardError("cleanup plan contains an invalid or duplicate target Node")
        if key not in fence_keys:
            raise CleanupGuardError(
                f"target Node {key[0]!r} UID {key[1]!r} has owned state but no matching standalone local fence"
            )
        seen.add(key)


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--cluster-uid", required=True)
    parser.add_argument("--validate-plan", action="store_true")
    args = parser.parse_args()
    try:
        document = _object(json.load(sys.stdin), "input")
        if args.validate_plan:
            validate_plan_targets(document, cluster_uid=args.cluster_uid)
            result = {"validated": True}
        else:
            result = validate_cleanup_boundary(document, cluster_uid=args.cluster_uid)
    except (OSError, json.JSONDecodeError, CleanupGuardError) as exc:
        print(f"standalone cleanup boundary validation failed: {exc}", file=sys.stderr)
        return 1
    print(json.dumps(result, sort_keys=True, separators=(",", ":")))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
