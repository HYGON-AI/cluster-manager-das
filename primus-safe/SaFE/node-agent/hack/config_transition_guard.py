#!/usr/bin/env python3
"""Pure config-transition and persistent-state gates for both deployment shapes."""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import sys
from pathlib import Path
from typing import Any


RECEIPT_SCHEMA = "primus-safe.node-agent.config-transition/v1"
TERMINAL_PHASES = {"committed", "notification-acked"}


class TransitionError(ValueError):
    pass


def _mapping(value: Any, label: str) -> dict[str, Any]:
    if not isinstance(value, dict):
        raise TransitionError(f"{label} must be an object")
    return value


def destructive_ids(
    old_monitors_doc: dict[str, Any],
    old_policy_doc: dict[str, Any],
    new_monitors_doc: dict[str, Any],
    new_policy_doc: dict[str, Any],
    *,
    deployment_mode: str = "standalone",
) -> list[str]:
    if deployment_mode not in {"standalone", "integrated"}:
        raise TransitionError(f"invalid deployment mode {deployment_mode!r}")
    old_monitors = _mapping(old_monitors_doc.get("monitors"), "old monitors")
    new_monitors = _mapping(new_monitors_doc.get("monitors"), "new monitors")
    old_policies = _mapping(old_policy_doc.get("policies"), "old policies")
    new_policies = _mapping(new_policy_doc.get("policies"), "new policies")
    names = set(old_monitors) | set(new_monitors) | set(old_policies) | set(new_policies)
    result: set[str] = set()
    for name in names:
        old_monitor = old_monitors.get(name)
        new_monitor = new_monitors.get(name)
        old_policy = old_policies.get(name)
        new_policy = new_policies.get(name)
        changed = (
            (old_monitor is not None and new_monitor is None)
            or (old_policy is not None and new_policy is None)
        )
        if isinstance(old_monitor, dict) and isinstance(new_monitor, dict):
            changed = changed or any(
                old_monitor.get(field) != new_monitor.get(field)
                for field in ("id", "script", "toggle")
            )
        if isinstance(old_policy, dict) and isinstance(new_policy, dict):
            # resource-manager owns action interpretation in integrated mode;
            # action-only policy edits are not Node Agent script/FSM changes.
            policy_fields = ("id", "toggle", "action") if deployment_mode == "standalone" else ("id", "toggle")
            changed = changed or any(
                old_policy.get(field, "" if field == "action" else None)
                != new_policy.get(field, "" if field == "action" else None)
                for field in policy_fields
            )
        if changed:
            values = (old_monitor, new_monitor, old_policy, new_policy)
            monitor_ids = {
                value.get("id") for value in values
                if isinstance(value, dict) and isinstance(value.get("id"), str) and value.get("id")
            }
            if not monitor_ids:
                raise TransitionError(f"cannot determine changed monitor ID for {name}")
            result.update(monitor_ids)
    return sorted(result)


def validate_receipt(
    receipt: dict[str, Any],
    *,
    cluster_uid: str,
    namespace: str,
    new_monitors_doc: dict[str, Any],
    new_policy_doc: dict[str, Any],
    deployment_mode: str = "standalone",
) -> list[str]:
    expected_revision = new_monitors_doc.get("revision")
    if receipt.get("schemaVersion") != RECEIPT_SCHEMA or receipt.get("phase") != "applied":
        raise TransitionError("maintenance receipt is not an applied v1 transition")
    if not isinstance(receipt.get("transitionId"), str) or not receipt["transitionId"]:
        raise TransitionError("maintenance receipt transitionId is missing")
    expected = {
        "clusterUid": cluster_uid,
        "confirmedClusterUid": cluster_uid,
        "namespace": namespace,
        "resourceName": "primus-safe-node-agent",
        "newRevision": expected_revision,
    }
    for key, value in expected.items():
        if receipt.get(key) != value:
            raise TransitionError(f"maintenance receipt {key} mismatch")
    old_monitors = _mapping(receipt.get("oldMonitors"), "receipt.oldMonitors")
    old_policy = _mapping(receipt.get("oldPolicy"), "receipt.oldPolicy")
    if receipt.get("oldRevision") != old_monitors.get("revision") or old_policy.get("revision") != old_monitors.get("revision"):
        raise TransitionError("maintenance receipt old revision is internally inconsistent")
    if receipt.get("newMonitors") != new_monitors_doc or receipt.get("newPolicy") != new_policy_doc:
        raise TransitionError("maintenance receipt new configuration differs from source")
    calculated = destructive_ids(
        old_monitors, old_policy, new_monitors_doc, new_policy_doc,
        deployment_mode=deployment_mode,
    )
    if receipt.get("destructiveIds") != calculated:
        raise TransitionError("maintenance receipt destructive ID classification is invalid")
    if deployment_mode == "standalone" and not calculated:
        raise TransitionError("standalone maintenance receipt has no destructive IDs")
    if deployment_mode == "integrated":
        new_ids = {
            value.get("id") for value in new_monitors_doc.get("monitors", {}).values()
            if isinstance(value, dict) and isinstance(value.get("id"), str)
        }
        retired = sorted(set(calculated) - new_ids)
        if receipt.get("retiredIds", []) != retired:
            raise TransitionError("integrated maintenance receipt retired ID classification is invalid")
    return calculated


def _load_json(path: Path, label: str) -> dict[str, Any]:
    try:
        return _mapping(json.loads(path.read_text(encoding="utf-8")), label)
    except (OSError, json.JSONDecodeError) as exc:
        raise TransitionError(f"cannot read {label} {path}: {exc}") from exc


def validate_integrated_envelope(
    envelope: dict[str, Any],
    *,
    cluster_uid: str,
    namespace: str,
    new_monitors_doc: dict[str, Any],
    new_policy_doc: dict[str, Any],
) -> dict[str, Any]:
    if envelope.get("phase") not in {"ready", "consumed"}:
        raise TransitionError("integrated envelope is not ready/consumed")
    transition = _mapping(envelope.get("configTransition"), "envelope.configTransition")
    if transition.get("phase") != "applied":
        raise TransitionError("integrated config transition is not applied")
    destructive = validate_receipt(
        transition,
        cluster_uid=cluster_uid,
        namespace=namespace,
        new_monitors_doc=new_monitors_doc,
        new_policy_doc=new_policy_doc,
        deployment_mode="integrated",
    )
    if destructive:
        result = _mapping(transition.get("migrationResult"), "transition.migrationResult")
        archive_raw = result.get("archiveDir")
        if archive_raw != transition.get("archiveDir") or not isinstance(archive_raw, str):
            raise TransitionError("migration archive identity mismatch")
        archive = Path(archive_raw)
        if not archive.is_absolute() or archive.is_symlink() or not archive.is_dir():
            raise TransitionError("migration archive is missing or unsafe")
        plan = archive / "migration-plan.json"
        result_path = archive / "migration-result.json"
        if any(path.is_symlink() or not path.is_file() for path in (plan, result_path)):
            raise TransitionError("migration archive plan/result is missing or unsafe")
        if hashlib.sha256(plan.read_bytes()).hexdigest() != result.get("planSha256"):
            raise TransitionError("migration archive plan digest mismatch")
        if _load_json(result_path, "migration result") != result:
            raise TransitionError("migration result differs from the envelope")
    return {
        "transitionId": transition["transitionId"],
        "destructiveIds": destructive,
        "retiredIds": transition.get("retiredIds", []),
    }


def inspect_state(
    state_root: Path,
    target_nodes: list[str],
    *,
    revision: str,
    configured_ids: set[str],
    destructive: set[str],
    receipt_valid: bool,
    include_all_state_dirs: bool = False,
    retired_ids: set[str] | None = None,
) -> dict[str, Any]:
    """Validate state which would otherwise be silently adopted by install."""

    if not state_root.is_absolute() or state_root.is_symlink() or not state_root.is_dir():
        raise TransitionError("state root must be an existing absolute non-symlink directory")
    retired = retired_ids or set()
    scan_nodes = set(target_nodes)
    if include_all_state_dirs:
        for entry in state_root.iterdir():
            if entry.is_symlink():
                raise TransitionError(f"symlink below state root blocks validation: {entry}")
            if not entry.is_dir():
                continue
            # The root may also contain installer journals.  It becomes Node
            # state when any durable Node Agent state is present.
            if ((entry / "fsm").exists() or (entry / "state-transition.wal").exists() or
                    (entry / "pending-observation").exists()):
                scan_nodes.add(entry.name)

    pending: list[dict[str, Any]] = []
    for node in sorted(scan_nodes):
        if not isinstance(node, str) or not node or "/" in node or "\\" in node or node in {".", ".."}:
            raise TransitionError(f"unsafe target Node name {node!r}")
        node_dir = state_root / node
        if not node_dir.exists():
            continue
        if node_dir.is_symlink() or not node_dir.is_dir():
            raise TransitionError(f"unexpected Node state path type: {node_dir}")
        pending_dir = node_dir / "pending-observation"
        if not pending_dir.exists():
            continue
        if pending_dir.is_symlink() or not pending_dir.is_dir():
            raise TransitionError(f"unexpected pending-observation path type: {pending_dir}")
        for path in sorted(pending_dir.iterdir(), key=lambda item: item.name):
            relative = path.relative_to(state_root).as_posix()
            if path.is_symlink() or not path.is_file():
                raise TransitionError(f"unexpected pending-observation entry type: {path}")
            if path.suffix != ".json":
                pending.append({"node": node, "path": relative, "slot": "record", "error": "unexpected file extension"})
                continue
            try:
                value = _load_json(path, "pending observation")
            except TransitionError as exc:
                pending.append({"node": node, "path": relative, "slot": "record", "error": str(exc)})
                continue
            found_slot = False
            for slot in ("current", "successor"):
                if slot not in value:
                    continue
                found_slot = True
                nested = value[slot]
                if isinstance(nested, dict):
                    pending.append({
                        "node": node, "path": relative, "slot": slot,
                        "monitorId": nested.get("monitorId"), "intentId": nested.get("intentId"),
                        "generation": nested.get("generation"),
                    })
                else:
                    pending.append({"node": node, "path": relative, "slot": slot, "error": "slot is not an object"})
            if any(key in value for key in ("monitorId", "intentId", "generation")) or not found_slot:
                pending.append({
                    "node": node, "path": relative, "slot": "record",
                    "monitorId": value.get("monitorId"), "intentId": value.get("intentId"),
                    "generation": value.get("generation"),
                })
    if pending:
        raise TransitionError(
            "unresolved pending-observation records block config adoption: "
            + json.dumps(pending, sort_keys=True, separators=(",", ":"))
        )

    stale: list[dict[str, str]] = []
    files = 0
    for node in sorted(scan_nodes):
        if not isinstance(node, str) or not node or "/" in node or "\\" in node or node in {".", ".."}:
            raise TransitionError(f"unsafe target Node name {node!r}")
        node_dir = state_root / node
        if not node_dir.exists():
            continue
        if node_dir.is_symlink() or not node_dir.is_dir():
            raise TransitionError(f"unexpected Node state path type: {node_dir}")
        fsm_dir = node_dir / "fsm"
        if fsm_dir.exists():
            if fsm_dir.is_symlink() or not fsm_dir.is_dir():
                raise TransitionError(f"unexpected FSM path type: {fsm_dir}")
            for path in sorted(fsm_dir.glob("*.json")):
                if path.is_symlink() or not path.is_file():
                    raise TransitionError(f"unexpected FSM file type: {path}")
                value = _load_json(path, "FSM")
                monitor_id = value.get("monitorId")
                if (
                    value.get("schemaVersion") != 1
                    or not isinstance(monitor_id, str)
                    or not isinstance(value.get("active"), bool)
                    or not isinstance(value.get("streak"), int)
                    or not isinstance(value.get("generation"), str)
                ):
                    raise TransitionError(f"invalid/unowned FSM blocks install: {path}")
                if monitor_id in retired:
                    raise TransitionError(f"retired-ID FSM was not removed by migration: {path}")
                if monitor_id not in configured_ids:
                    raise TransitionError(f"invalid/unowned FSM blocks install: {path}")
                files += 1
                if monitor_id in destructive:
                    if value["active"] or value["streak"] != 0 or value["generation"] != revision:
                        raise TransitionError(f"destructive-ID FSM was not safely migrated: {path}")
                elif value["generation"] != revision:
                    if not receipt_valid:
                        raise TransitionError(f"stale FSM generation requires an applied maintenance receipt: {path}")
                    stale.append({"node": node, "monitorId": monitor_id, "kind": "fsm"})

        wal_path = node_dir / "state-transition.wal"
        if wal_path.exists():
            if wal_path.is_symlink() or not wal_path.is_file():
                raise TransitionError(f"unexpected WAL file type: {wal_path}")
            latest: dict[str, dict[str, Any]] = {}
            try:
                for line_number, line in enumerate(wal_path.read_text(encoding="utf-8").splitlines(), 1):
                    if not line.strip():
                        continue
                    value = _mapping(json.loads(line), f"WAL line {line_number}")
                    transition_id = value.get("transitionId")
                    monitor_id = value.get("monitorId")
                    owned_id = monitor_id in configured_ids or (receipt_valid and monitor_id in retired)
                    if not isinstance(transition_id, str) or not transition_id or not owned_id:
                        raise TransitionError(f"invalid/unowned WAL entry: {wal_path}:{line_number}")
                    latest[transition_id] = value
            except (OSError, json.JSONDecodeError) as exc:
                raise TransitionError(f"invalid WAL blocks install: {wal_path}: {exc}") from exc
            files += int(bool(latest))
            for value in latest.values():
                terminal = value.get("phase") in TERMINAL_PHASES and (
                    not value.get("notificationRequired") or value.get("phase") == "notification-acked"
                )
                if not terminal and value.get("generation") != revision:
                    raise TransitionError(f"unfinished stale-generation WAL blocks install: {wal_path}")
                if value.get("generation") != revision:
                    if not receipt_valid:
                        raise TransitionError(f"stale WAL generation requires an applied maintenance receipt: {wal_path}")
                    stale.append({"node": node, "monitorId": value["monitorId"], "kind": "wal"})
    return {"stateFiles": files, "staleAcceptedByReceipt": stale}


def main() -> int:
    parser = argparse.ArgumentParser()
    sub = parser.add_subparsers(dest="command", required=True)
    classify = sub.add_parser("classify")
    classify.add_argument("--old-monitors", required=True, type=Path)
    classify.add_argument("--old-policy", required=True, type=Path)
    classify.add_argument("--new-monitors", required=True, type=Path)
    classify.add_argument("--new-policy", required=True, type=Path)
    classify.add_argument("--deployment-mode", choices=("standalone", "integrated"), default="standalone")
    receipt = sub.add_parser("validate-receipt")
    receipt.add_argument("--receipt", required=True, type=Path)
    receipt.add_argument("--cluster-uid", required=True)
    receipt.add_argument("--namespace", required=True)
    receipt.add_argument("--new-monitors", required=True, type=Path)
    receipt.add_argument("--new-policy", required=True, type=Path)
    receipt.add_argument("--deployment-mode", choices=("standalone", "integrated"), default="standalone")
    envelope = sub.add_parser("validate-integrated-envelope")
    envelope.add_argument("--receipt", required=True, type=Path)
    envelope.add_argument("--cluster-uid", required=True)
    envelope.add_argument("--namespace", required=True)
    envelope.add_argument("--new-monitors", required=True, type=Path)
    envelope.add_argument("--new-policy", required=True, type=Path)
    state = sub.add_parser("validate-state")
    state.add_argument("--state-root", required=True, type=Path)
    state.add_argument("--target-nodes-json", required=True)
    state.add_argument("--revision", required=True)
    state.add_argument("--configured-ids-json", required=True)
    state.add_argument("--destructive-ids-json", default="[]")
    state.add_argument("--receipt-valid", action="store_true")
    state.add_argument("--include-all-state-dirs", action="store_true")
    state.add_argument("--retired-ids-json", default="[]")
    args = parser.parse_args()
    try:
        if args.command == "classify":
            result = destructive_ids(
                _load_json(args.old_monitors, "old monitors"),
                _load_json(args.old_policy, "old policy"),
                _load_json(args.new_monitors, "new monitors"),
                _load_json(args.new_policy, "new policy"),
                deployment_mode=args.deployment_mode,
            )
        elif args.command == "validate-receipt":
            result = validate_receipt(
                _load_json(args.receipt, "maintenance receipt"),
                cluster_uid=args.cluster_uid,
                namespace=args.namespace,
                new_monitors_doc=_load_json(args.new_monitors, "new monitors"),
                new_policy_doc=_load_json(args.new_policy, "new policy"),
                deployment_mode=args.deployment_mode,
            )
        elif args.command == "validate-integrated-envelope":
            result = validate_integrated_envelope(
                _load_json(args.receipt, "integrated envelope"),
                cluster_uid=args.cluster_uid,
                namespace=args.namespace,
                new_monitors_doc=_load_json(args.new_monitors, "new monitors"),
                new_policy_doc=_load_json(args.new_policy, "new policy"),
            )
        else:
            target_nodes = json.loads(args.target_nodes_json)
            configured_ids = json.loads(args.configured_ids_json)
            destructive = json.loads(args.destructive_ids_json)
            retired = json.loads(args.retired_ids_json)
            if not isinstance(target_nodes, list) or not isinstance(configured_ids, list) or not isinstance(destructive, list) or not isinstance(retired, list):
                raise TransitionError("target/configured/destructive/retired IDs must be arrays")
            result = inspect_state(
                args.state_root, target_nodes, revision=args.revision,
                configured_ids=set(configured_ids), destructive=set(destructive),
                receipt_valid=args.receipt_valid,
                include_all_state_dirs=args.include_all_state_dirs,
                retired_ids=set(retired),
            )
    except (OSError, json.JSONDecodeError, TransitionError) as exc:
        print(f"config transition validation failed: {exc}", file=sys.stderr)
        return 1
    print(json.dumps(result, sort_keys=True, separators=(",", ":")))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
