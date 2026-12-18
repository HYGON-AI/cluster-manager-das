#!/usr/bin/env python3
"""Classify only Primus-SaFE Node Agent Fault objects.

The Kubernetes Kind name is not an ownership boundary.  This module accepts
objects from the supported Primus-SaFE API groups and requires the resource-manager labels, Fault
spec Node identity, Kubernetes Node label, and matching active NodeCondition
to agree before an object can be treated as Node Agent state.
"""

from __future__ import annotations

import argparse
import json
import re
import sys
from pathlib import Path
from typing import Any


sys.dont_write_bytecode = True
from fault_api import FAULT_RESOURCES
FAULT_KIND = "Fault"
NODE_ID_LABEL = "primus-safe.node.id"
CLUSTER_ID_LABEL = "primus-safe.cluster.id"
CONDITION_PREFIX = "primus-safe."

# Exact IDs shipped by the original vendor catalog.  They are accepted only by
# the explicit migration path and still require all object/Node associations.
LEGACY_MONITOR_IDS = {
    *(f"{value:03d}" for value in range(1, 15)),
    *(f"{value:03d}" for value in range(201, 216)),
    "301", "302", "303", "305", "306", "307", "308", "309", "310", "311",
    "401", "402", "403", "404", "405", "406", "407",
}


class OwnershipError(ValueError):
    pass


def _object(value: Any, label: str) -> dict[str, Any]:
    if not isinstance(value, dict):
        raise OwnershipError(f"{label} must be an object")
    return value


def load_policy(path: Path) -> dict[str, dict[str, Any]]:
    try:
        document = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError) as exc:
        raise OwnershipError(f"cannot read policy {path}: {exc}") from exc
    policies = _object(document, "policy").get("policies")
    if not isinstance(policies, dict):
        raise OwnershipError("policy.policies must be an object")
    by_id: dict[str, dict[str, Any]] = {}
    for value in policies.values():
        if not isinstance(value, dict) or not isinstance(value.get("id"), str):
            raise OwnershipError("policy contains an invalid entry")
        if value["id"] in by_id:
            raise OwnershipError(f"duplicate policy ID {value['id']}")
        by_id[value["id"]] = value
    return by_id


def candidate_monitor_ids(policy_by_id: dict[str, dict[str, Any]]) -> set[str]:
    return set(policy_by_id) | LEGACY_MONITOR_IDS


def _summary(item: dict[str, Any], reason: str) -> dict[str, Any]:
    metadata = item.get("metadata") if isinstance(item.get("metadata"), dict) else {}
    spec = item.get("spec") if isinstance(item.get("spec"), dict) else {}
    node = spec.get("node") if isinstance(spec.get("node"), dict) else {}
    version = item.get("apiVersion")
    return {
        "resource": FAULT_RESOURCES.get(version) if isinstance(version, str) else None,
        "apiVersion": version,
        "name": metadata.get("name"),
        "uid": metadata.get("uid"),
        "monitorId": spec.get("monitorId"),
        "node": node.get("adminName"),
        "reason": reason,
    }


def classify_faults(
    nodes_document: dict[str, Any],
    faults_document: dict[str, Any],
    policy_by_id: dict[str, dict[str, Any]],
    *,
    mode: str,
    condition_reason: str = "",
) -> dict[str, list[dict[str, Any]]]:
    """Return owned/ignored/ambiguous classifications without side effects."""

    if mode not in {"migration", "standalone-install", "integrated-upgrade", "integrated-prepare"}:
        raise OwnershipError(f"unsupported classification mode {mode!r}")
    nodes = _object(nodes_document, "nodes").get("items")
    faults = _object(faults_document, "faults").get("items")
    if not isinstance(nodes, list) or not isinstance(faults, list):
        raise OwnershipError("nodes.items and faults.items must be arrays")

    node_by_admin: dict[str, list[dict[str, Any]]] = {}
    for node in nodes:
        if not isinstance(node, dict):
            raise OwnershipError("nodes.items contains a non-object")
        metadata = node.get("metadata") if isinstance(node.get("metadata"), dict) else {}
        labels = metadata.get("labels") if isinstance(metadata.get("labels"), dict) else {}
        admin_name = labels.get(NODE_ID_LABEL)
        if isinstance(admin_name, str) and admin_name:
            node_by_admin.setdefault(admin_name, []).append(node)

    result: dict[str, list[dict[str, Any]]] = {
        "owned": [], "ignored": [], "ambiguous": []
    }
    candidates = candidate_monitor_ids(policy_by_id)
    canonical = set(policy_by_id)
    for item in faults:
        if not isinstance(item, dict):
            raise OwnershipError("faults.items contains a non-object")
        version = item.get("apiVersion")
        if not isinstance(version, str) or version not in FAULT_RESOURCES or item.get("kind") != FAULT_KIND:
            result["ignored"].append(_summary(item, "foreign-api-group-or-kind"))
            continue
        spec = item.get("spec") if isinstance(item.get("spec"), dict) else {}
        monitor_id = spec.get("monitorId")
        if not isinstance(monitor_id, str) or monitor_id not in candidates:
            result["ignored"].append(_summary(item, "non-node-agent-monitor-id"))
            continue
        if mode in {"integrated-upgrade", "integrated-prepare"} and monitor_id not in canonical:
            result["ambiguous"].append(_summary(item, "legacy-monitor-id"))
            continue

        metadata = item.get("metadata") if isinstance(item.get("metadata"), dict) else {}
        labels = metadata.get("labels") if isinstance(metadata.get("labels"), dict) else {}
        fault_node = spec.get("node") if isinstance(spec.get("node"), dict) else {}
        admin_name = fault_node.get("adminName")
        cluster_name = fault_node.get("clusterName")
        association_error = ""
        if not isinstance(metadata.get("name"), str) or not metadata.get("name"):
            association_error = "missing-object-name"
        elif not isinstance(metadata.get("uid"), str) or not metadata.get("uid"):
            association_error = "missing-object-uid"
        elif not isinstance(admin_name, str) or not admin_name:
            association_error = "missing-spec-node-adminName"
        elif labels.get(NODE_ID_LABEL) != admin_name:
            association_error = "node-label-does-not-match-spec"
        elif not isinstance(cluster_name, str) or not cluster_name:
            association_error = "missing-spec-node-clusterName"
        elif labels.get(CLUSTER_ID_LABEL) != cluster_name:
            association_error = "cluster-label-does-not-match-spec"
        elif len(node_by_admin.get(admin_name, [])) != 1:
            association_error = "admin-node-label-is-not-unique"

        matching_conditions: list[dict[str, Any]] = []
        if not association_error:
            node = node_by_admin[admin_name][0]
            status = node.get("status") if isinstance(node.get("status"), dict) else {}
            conditions = status.get("conditions") if isinstance(status.get("conditions"), list) else []
            matching_conditions = [
                value for value in conditions
                if isinstance(value, dict)
                and value.get("type") == CONDITION_PREFIX + monitor_id
                and value.get("status") == "True"
            ]
            if len(matching_conditions) != 1:
                association_error = "matching-active-condition-is-not-unique"
        if not association_error and mode in {"integrated-upgrade", "integrated-prepare"}:
            condition = matching_conditions[0]
            if condition.get("reason", "") != condition_reason:
                association_error = "condition-reason-is-not-compatible"
            elif mode == "integrated-upgrade":
                policy = policy_by_id[monitor_id]
                expected_action = policy.get("action", "")
                if policy.get("toggle") != "on":
                    association_error = "policy-is-disabled"
                elif spec.get("action", "") != expected_action:
                    association_error = "fault-action-does-not-match-policy"

        if association_error:
            result["ambiguous"].append(_summary(item, association_error))
        else:
            result["owned"].append(_summary(item, "proved-node-agent-ownership"))
    return result


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--policy", required=True, type=Path)
    parser.add_argument(
        "--mode",
        required=True,
        choices=("migration", "standalone-install", "integrated-upgrade", "integrated-prepare"),
    )
    parser.add_argument("--condition-reason", default="")
    parser.add_argument("--print-candidate-ids", action="store_true")
    args = parser.parse_args()
    try:
        policy = load_policy(args.policy)
        if args.print_candidate_ids:
            print(json.dumps(sorted(candidate_monitor_ids(policy)), separators=(",", ":")))
            return 0
        payload = json.load(sys.stdin)
        payload = _object(payload, "input")
        classified = classify_faults(
            _object(payload.get("nodes"), "input.nodes"),
            _object(payload.get("faults"), "input.faults"),
            policy,
            mode=args.mode,
            condition_reason=args.condition_reason,
        )
    except (OSError, json.JSONDecodeError, OwnershipError) as exc:
        print(f"Fault ownership validation failed: {exc}", file=sys.stderr)
        return 1
    print(json.dumps(classified, sort_keys=True, separators=(",", ":")))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
