#!/usr/bin/env python3
"""Validate the durable receipt which bridges integrated prepare/install phases."""

from __future__ import annotations

import argparse
import hashlib
import importlib.util
import json
import sys
from pathlib import Path
from typing import Any


SCHEMA = "primus-safe.node-agent.integrated-upgrade/v1"
PREFIX = "primus-safe.node-agent/"

_TRANSITION_SPEC = importlib.util.spec_from_file_location(
    "node_agent_config_transition_guard",
    Path(__file__).with_name("config_transition_guard.py"),
)
assert _TRANSITION_SPEC and _TRANSITION_SPEC.loader
_TRANSITION = importlib.util.module_from_spec(_TRANSITION_SPEC)
sys.modules[_TRANSITION_SPEC.name] = _TRANSITION
_TRANSITION_SPEC.loader.exec_module(_TRANSITION)


class UpgradeError(ValueError):
    pass


def _object(value: Any, label: str) -> dict[str, Any]:
    if not isinstance(value, dict):
        raise UpgradeError(f"{label} must be an object")
    return value


def validate_staged_upgrade(
    receipt: dict[str, Any],
    journal: list[dict[str, Any]],
    nodes_doc: dict[str, Any],
    current_targets: list[str],
    *,
    cluster_uid: str,
    namespace: str,
    policy_digest: str,
    config_revision: str,
    resource_name: str,
    allowed_phases: set[str] | None = None,
    installed_revision: str = "",
    new_monitors_doc: dict[str, Any] | None = None,
    new_policy_doc: dict[str, Any] | None = None,
) -> dict[str, Any]:
    expected = {
        "schemaVersion": SCHEMA,
        "clusterUid": cluster_uid,
        "namespace": namespace,
        "policyDigest": policy_digest,
        "configRevision": config_revision,
        "resourceName": resource_name,
    }
    for key, value in expected.items():
        if receipt.get(key) != value:
            raise UpgradeError(f"staged upgrade receipt {key} mismatch")
    allowed = allowed_phases or {"ready"}
    if receipt.get("phase") not in allowed:
        raise UpgradeError(f"staged upgrade receipt phase is not allowed here: {receipt.get('phase')!r}")
    strings = (
        "attemptId", "lockToken", "anchorName", "anchorUid",
        "quiescedDaemonSetUid", "quiescedDaemonSetGeneration",
    )
    for key in strings:
        if not isinstance(receipt.get(key), str) or not receipt[key]:
            raise UpgradeError(f"staged upgrade receipt {key} is missing")
    if receipt.get("targetNodes") != sorted(current_targets) or len(current_targets) != len(set(current_targets)):
        raise UpgradeError("target Node set changed since prepare-policy")

    transition = receipt.get("configTransition")
    if installed_revision and installed_revision != config_revision and not isinstance(transition, dict):
        raise UpgradeError("revision change has no config-transition receipt")
    if isinstance(transition, dict):
        if new_monitors_doc is None or new_policy_doc is None:
            raise UpgradeError("config transition validation requires the new config bundle")
        expected_transition_phase = "applied" if receipt.get("phase") in {"ready", "consumed"} else None
        if expected_transition_phase and transition.get("phase") != expected_transition_phase:
            raise UpgradeError("ready staged upgrade has no applied config transition")
        if receipt.get("phase") == "intent" and transition.get("phase") not in {"planned", "applied"}:
            raise UpgradeError("intent has an invalid config transition phase")
        validation_copy = dict(transition)
        validation_copy["phase"] = "applied"
        try:
            calculated = _TRANSITION.validate_receipt(
                validation_copy,
                cluster_uid=cluster_uid,
                namespace=namespace,
                new_monitors_doc=new_monitors_doc,
                new_policy_doc=new_policy_doc,
                deployment_mode="integrated",
            )
        except _TRANSITION.TransitionError as exc:
            raise UpgradeError(f"invalid integrated config transition: {exc}") from exc
        if installed_revision != config_revision and transition.get("oldRevision") != installed_revision:
            raise UpgradeError("config transition old revision differs from the live ConfigMap")
        if calculated and transition.get("phase") == "applied":
            result = transition.get("migrationResult")
            if not isinstance(result, dict) or result.get("phase") != "applied":
                raise UpgradeError("destructive transition has no applied FSM migration result")
    elif transition not in (None, {}):
        raise UpgradeError("configTransition must be an object or null")

    nodes = _object(nodes_doc, "nodes").get("items")
    if not isinstance(nodes, list):
        raise UpgradeError("nodes.items must be an array")
    by_name = {
        item.get("metadata", {}).get("name"): item
        for item in nodes if isinstance(item, dict) and isinstance(item.get("metadata"), dict)
    }
    anchor = by_name.get(receipt["anchorName"])
    if not isinstance(anchor, dict) or anchor.get("metadata", {}).get("uid") != receipt["anchorUid"]:
        raise UpgradeError("staged anchor Node is missing or its UID changed")
    anchor_annotations = anchor.get("metadata", {}).get("annotations", {}) or {}
    anchor_expected = {
        PREFIX + "anchor-mode": "integrated",
        PREFIX + "anchor-lock-token": receipt["lockToken"],
        PREFIX + "anchor-cluster-uid": cluster_uid,
        PREFIX + "anchor-node-uid": receipt["anchorUid"],
    }
    if any(anchor_annotations.get(key) != value for key, value in anchor_expected.items()):
        raise UpgradeError("staged anchor fence no longer matches receipt")
    local_expected = {
        PREFIX + "mode": "integrated",
        PREFIX + "lock-token": receipt["lockToken"],
        PREFIX + "cluster-uid": cluster_uid,
    }
    for name in current_targets:
        node = by_name.get(name)
        if not isinstance(node, dict):
            raise UpgradeError(f"target Node disappeared: {name}")
        annotations = node.get("metadata", {}).get("annotations", {}) or {}
        if any(annotations.get(key) != value for key, value in local_expected.items()):
            raise UpgradeError(f"target fence no longer matches receipt: {name}")

    if not journal:
        raise UpgradeError("prepare-policy journal is empty")
    if any(not isinstance(entry, dict) or entry.get("attemptId") != receipt["attemptId"] for entry in journal):
        raise UpgradeError("prepare-policy journal attempt identity mismatch")
    applied = [entry for entry in journal if entry.get("phase") == "applied"]
    anchors = [
        entry for entry in applied
        if entry.get("scope") == "anchor"
        and entry.get("node") == receipt["anchorName"]
        and entry.get("nodeUid") == receipt["anchorUid"]
        and entry.get("result") in {"created", "changed", "reused"}
        and all(entry.get("plannedAnnotations", {}).get(key) == value for key, value in anchor_expected.items())
    ]
    targets = {
        entry.get("node") for entry in applied
        if entry.get("scope") == "target"
        and entry.get("result") in {"created", "changed", "reused"}
        and isinstance(by_name.get(entry.get("node")), dict)
        and entry.get("nodeUid") == by_name[entry.get("node")].get("metadata", {}).get("uid")
        and all(entry.get("plannedAnnotations", {}).get(key) == value for key, value in local_expected.items())
    }
    if not anchors or not set(current_targets).issubset(targets):
        raise UpgradeError("prepare-policy journal does not prove anchor and every target fence")
    return {
        "attemptId": receipt["attemptId"],
        "daemonSetUid": receipt["quiescedDaemonSetUid"],
        "daemonSetGeneration": receipt["quiescedDaemonSetGeneration"],
        "targetNodes": sorted(current_targets),
        "configTransition": transition,
    }


def verify_migration_archive(transition: dict[str, Any] | None) -> None:
    if not isinstance(transition, dict) or not transition.get("destructiveIds"):
        return
    result = transition.get("migrationResult")
    if not isinstance(result, dict):
        raise UpgradeError("migration result is missing")
    archive_raw = result.get("archiveDir")
    if not isinstance(archive_raw, str):
        raise UpgradeError("migration archive path is missing")
    archive = Path(archive_raw)
    if not archive.is_absolute() or archive.is_symlink() or not archive.is_dir():
        raise UpgradeError("migration archive is not a regular absolute directory")
    plan = archive / "migration-plan.json"
    result_path = archive / "migration-result.json"
    for path in (plan, result_path):
        if path.is_symlink() or not path.is_file():
            raise UpgradeError(f"migration archive file is missing/unsafe: {path}")
    digest = hashlib.sha256(plan.read_bytes()).hexdigest()
    if digest != result.get("planSha256"):
        raise UpgradeError("migration plan digest mismatch")
    try:
        persisted_result = json.loads(result_path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError) as exc:
        raise UpgradeError(f"cannot validate migration result: {exc}") from exc
    if persisted_result != result:
        raise UpgradeError("receipt migration result differs from the durable archive")


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--receipt", required=True, type=Path)
    parser.add_argument("--journal", required=True, type=Path)
    parser.add_argument("--cluster-uid", required=True)
    parser.add_argument("--namespace", required=True)
    parser.add_argument("--policy-digest", required=True)
    parser.add_argument("--config-revision", required=True)
    parser.add_argument("--resource-name", required=True)
    parser.add_argument("--target-nodes-json", required=True)
    parser.add_argument("--allowed-phases", default="ready")
    parser.add_argument("--installed-revision", default="")
    parser.add_argument("--new-monitors", type=Path)
    parser.add_argument("--new-policy", type=Path)
    parser.add_argument("--verify-migration-archive", action="store_true")
    args = parser.parse_args()
    try:
        if args.receipt.is_symlink() or not args.receipt.is_file():
            raise UpgradeError("receipt must be a regular non-symlink file")
        if args.journal.is_symlink() or not args.journal.is_file():
            raise UpgradeError("journal must be a regular non-symlink file")
        receipt = _object(json.loads(args.receipt.read_text(encoding="utf-8")), "receipt")
        journal = [json.loads(line) for line in args.journal.read_text(encoding="utf-8").splitlines() if line.strip()]
        nodes = _object(json.load(sys.stdin), "nodes")
        targets = json.loads(args.target_nodes_json)
        if not isinstance(targets, list) or any(not isinstance(value, str) for value in targets):
            raise UpgradeError("target Nodes must be a string array")
        result = validate_staged_upgrade(
            receipt, journal, nodes, targets,
            cluster_uid=args.cluster_uid, namespace=args.namespace,
            policy_digest=args.policy_digest, config_revision=args.config_revision,
            resource_name=args.resource_name,
            allowed_phases=set(filter(None, args.allowed_phases.split(","))),
            installed_revision=args.installed_revision,
            new_monitors_doc=(_object(json.loads(args.new_monitors.read_text(encoding="utf-8")), "new monitors") if args.new_monitors else None),
            new_policy_doc=(_object(json.loads(args.new_policy.read_text(encoding="utf-8")), "new policy") if args.new_policy else None),
        )
        if args.verify_migration_archive:
            verify_migration_archive(result.get("configTransition"))
    except (OSError, json.JSONDecodeError, UpgradeError) as exc:
        print(f"integrated staged-upgrade validation failed: {exc}", file=sys.stderr)
        return 1
    print(json.dumps(result, sort_keys=True, separators=(",", ":")))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
