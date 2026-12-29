#!/usr/bin/env python3
"""Durable planning and local-state migration for deleted-anchor recovery.

Kubernetes writes remain in recover-mode-lock.sh.  This helper owns the
transaction identity, immutable snapshots, state-file backup/transform hashes,
and the pure reconciliation decisions used to make every shell step resumable.
"""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import re
import shutil
import stat
import sys
import tempfile
import uuid
from datetime import datetime, timedelta, timezone
from pathlib import Path
from typing import Any, Callable, Iterable


SCHEMA = "primus-safe.node-agent.mode-lock-recovery/v1"
STATE_SCHEMA = "primus-safe.node-agent.mode-lock-recovery-state/v1"
PROGRESS_SCHEMA = "primus-safe.node-agent.mode-lock-recovery-progress/v1"
MODE = "standalone"
MANAGED_BY = "primus-node-agent-standalone"
PREFIX = "primus-safe.node-agent"
LOCAL_KEYS = {
    "mode": f"{PREFIX}/mode",
    "token": f"{PREFIX}/lock-token",
    "clusterUid": f"{PREFIX}/cluster-uid",
}
ANCHOR_KEYS = {
    "mode": f"{PREFIX}/anchor-mode",
    "token": f"{PREFIX}/anchor-lock-token",
    "clusterUid": f"{PREFIX}/anchor-cluster-uid",
    "nodeUid": f"{PREFIX}/anchor-node-uid",
    "phase": f"{PREFIX}/anchor-phase",
}
PHASES = (
    "planned",
    "old-fences-revoked",
    "writers-stopped",
    "state-prepared",
    "state-migrated",
    "anchor-recovering",
    "targets-fenced",
    "old-nontarget-cleared",
    "active",
    "completed",
)
SAFE_ID = re.compile(r"^[A-Za-z0-9._-]+$")
SHA256_REVISION = re.compile(r"^sha256:[0-9a-f]{64}$")


class RecoveryError(RuntimeError):
    pass


BEIJING_TIMEZONE = timezone(timedelta(hours=8), name="Asia/Shanghai")


def _beijing_now() -> str:
    return datetime.now(BEIJING_TIMEZONE).isoformat()


def _reject_duplicates(pairs: list[tuple[str, Any]]) -> dict[str, Any]:
    value: dict[str, Any] = {}
    for key, item in pairs:
        if key in value:
            raise RecoveryError(f"duplicate JSON key: {key}")
        value[key] = item
    return value


def _load_json_bytes(data: bytes, label: str) -> Any:
    try:
        return json.loads(data.decode("utf-8"), object_pairs_hook=_reject_duplicates)
    except (UnicodeDecodeError, json.JSONDecodeError) as exc:
        raise RecoveryError(f"invalid JSON in {label}: {exc}") from exc


def _load_json(path: Path) -> Any:
    if path.is_symlink() or not path.is_file():
        raise RecoveryError(f"expected regular non-symlink file: {path}")
    return _load_json_bytes(path.read_bytes(), str(path))


def _sha256(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def _fsync_directory(path: Path) -> None:
    if os.name == "nt":
        return
    descriptor = os.open(path, os.O_RDONLY)
    try:
        os.fsync(descriptor)
    finally:
        os.close(descriptor)


def _atomic_write(
    path: Path, data: bytes, mode: int = 0o640, *, exclusive: bool = False,
    owner: tuple[int, int] | None = None,
) -> None:
    path.parent.mkdir(parents=True, exist_ok=True, mode=0o750)
    if exclusive and path.exists():
        raise RecoveryError(f"refusing to overwrite transaction file: {path}")
    descriptor, temporary = tempfile.mkstemp(prefix=f".{path.name}.", dir=path.parent)
    temporary_path = Path(temporary)
    try:
        if owner is not None and hasattr(os, "fchown"):
            os.fchown(descriptor, owner[0], owner[1])
        if hasattr(os, "fchmod"):
            os.fchmod(descriptor, mode)
        else:
            os.chmod(temporary_path, mode)
        with os.fdopen(descriptor, "wb") as stream:
            descriptor = -1
            stream.write(data)
            stream.flush()
            os.fsync(stream.fileno())
        if exclusive and path.exists():
            raise RecoveryError(f"transaction file appeared concurrently: {path}")
        os.replace(temporary_path, path)
        _fsync_directory(path.parent)
    finally:
        if descriptor >= 0:
            os.close(descriptor)
        if temporary_path.exists():
            temporary_path.unlink()


def _json_bytes(value: Any) -> bytes:
    return (json.dumps(value, sort_keys=True, separators=(",", ":")) + "\n").encode("utf-8")


def _exclusive_write(path: Path, data: bytes, mode: int = 0o640) -> None:
    path.parent.mkdir(parents=True, exist_ok=True, mode=0o750)
    descriptor, temporary = tempfile.mkstemp(prefix=f".{path.name}.", dir=path.parent)
    temporary_path = Path(temporary)
    try:
        if hasattr(os, "fchmod"):
            os.fchmod(descriptor, mode)
        else:
            os.chmod(temporary_path, mode)
        view = memoryview(data)
        while view:
            written = os.write(descriptor, view)
            if written <= 0:
                raise OSError("short write while creating recovery claim")
            view = view[written:]
        os.fsync(descriptor)
    finally:
        os.close(descriptor)
    try:
        os.link(temporary_path, path)
    finally:
        temporary_path.unlink(missing_ok=True)
    _fsync_directory(path.parent)


def _append_journal(transaction_dir: Path, event: dict[str, Any]) -> None:
    path = transaction_dir / "journal.jsonl"
    payload = dict(event)
    payload.setdefault("at", _beijing_now())
    encoded = _json_bytes(payload)
    descriptor = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_APPEND, 0o640)
    try:
        view = memoryview(encoded)
        while view:
            written = os.write(descriptor, view)
            if written <= 0:
                raise OSError("short write while appending recovery journal")
            view = view[written:]
        os.fsync(descriptor)
    finally:
        os.close(descriptor)
    _fsync_directory(transaction_dir)


def _read_json_argument(path: str) -> Any:
    return _load_json(Path(path).resolve())


def _metadata(node: dict[str, Any], label: str) -> tuple[str, str, str, dict[str, str]]:
    metadata = node.get("metadata")
    if not isinstance(metadata, dict):
        raise RecoveryError(f"{label} has no metadata")
    name, uid, rv = metadata.get("name"), metadata.get("uid"), metadata.get("resourceVersion")
    if not all(isinstance(item, str) and item for item in (name, uid, rv)):
        raise RecoveryError(f"{label} has incomplete name/UID/resourceVersion")
    annotations = metadata.get("annotations") or {}
    if not isinstance(annotations, dict) or not all(isinstance(k, str) and isinstance(v, str) for k, v in annotations.items()):
        raise RecoveryError(f"{label} annotations are invalid")
    return name, uid, rv, annotations


def _map_from_annotations(annotations: dict[str, str], keys: dict[str, str]) -> dict[str, str | None]:
    return {annotation: annotations.get(annotation) for annotation in keys.values()}


def _local_map(mode: str | None, token: str | None, uid: str | None) -> dict[str, str | None]:
    return {LOCAL_KEYS["mode"]: mode, LOCAL_KEYS["token"]: token, LOCAL_KEYS["clusterUid"]: uid}


def _anchor_map(plan: dict[str, Any], phase: str | None) -> dict[str, str | None]:
    result: dict[str, str | None] = {
        ANCHOR_KEYS["mode"]: MODE,
        ANCHOR_KEYS["token"]: plan["newToken"],
        ANCHOR_KEYS["clusterUid"]: plan["clusterUid"],
        ANCHOR_KEYS["nodeUid"]: plan["anchor"]["uid"],
        ANCHOR_KEYS["phase"]: phase,
    }
    return result


def create_plan(
    transaction_dir: Path,
    *,
    state_root: Path,
    cluster_uid: str,
    revision: str,
    namespace: str,
    resource_name: str,
    nodes: dict[str, Any],
    targets: dict[str, Any],
    configmap: dict[str, Any],
    daemonset: dict[str, Any] | None,
) -> dict[str, Any]:
    transaction_dir = transaction_dir.resolve()
    state_root = state_root.resolve()
    if not transaction_dir.is_absolute() or transaction_dir.exists():
        raise RecoveryError("new transaction directory must be an absent absolute path")
    if not state_root.is_dir() or state_root.is_symlink():
        raise RecoveryError("state root must be an existing non-symlink directory")
    if not cluster_uid or not SHA256_REVISION.fullmatch(revision):
        raise RecoveryError("cluster UID or revision is invalid")
    if not namespace or not resource_name:
        raise RecoveryError("namespace and resource name are required")

    node_items = nodes.get("items") if isinstance(nodes, dict) else None
    target_items = targets.get("items") if isinstance(targets, dict) else None
    if not isinstance(node_items, list) or not isinstance(target_items, list):
        raise RecoveryError("Node snapshots must be Kubernetes List objects")
    by_name: dict[str, dict[str, Any]] = {}
    for item in node_items:
        name, _, _, _ = _metadata(item, "Node")
        if name in by_name:
            raise RecoveryError(f"duplicate Node in snapshot: {name}")
        by_name[name] = item
    if not by_name:
        raise RecoveryError("cluster has no Nodes")

    for item in node_items:
        name, _, _, annotations = _metadata(item, "Node")
        if any(key in annotations for key in ANCHOR_KEYS.values()):
            raise RecoveryError(f"ordinary or torn anchor state still exists on {name}")

    old_fences: list[dict[str, Any]] = []
    old_tokens: set[str] = set()
    for item in node_items:
        name, node_uid, rv, annotations = _metadata(item, "Node")
        present = any(key in annotations for key in LOCAL_KEYS.values())
        if not present:
            continue
        current = _map_from_annotations(annotations, LOCAL_KEYS)
        if (current[LOCAL_KEYS["mode"]] != MODE or
                current[LOCAL_KEYS["clusterUid"]] != cluster_uid or
                not current[LOCAL_KEYS["token"]]):
            raise RecoveryError(f"orphan local fence is partial or foreign: {name}")
        old_tokens.add(str(current[LOCAL_KEYS["token"]]))
        old_fences.append({"name": name, "uid": node_uid, "resourceVersion": rv})
    if len(old_tokens) != 1 or not old_fences:
        raise RecoveryError("recovery requires one nonempty orphan standalone token")
    old_token = next(iter(old_tokens))

    target_records: list[dict[str, Any]] = []
    target_names: set[str] = set()
    old_names = {item["name"] for item in old_fences}
    for item in target_items:
        name, node_uid, rv, _ = _metadata(item, "target Node")
        if name in target_names or name not in by_name:
            raise RecoveryError(f"target snapshot is duplicate or absent from full snapshot: {name}")
        full_uid = _metadata(by_name[name], "Node")[1]
        if node_uid != full_uid:
            raise RecoveryError(f"target Node UID changed across snapshots: {name}")
        target_names.add(name)
        target_records.append({
            "name": name,
            "uid": node_uid,
            "resourceVersion": rv,
            "hadOldFence": name in old_names,
        })
    target_records.sort(key=lambda item: item["name"])
    if not target_records:
        raise RecoveryError("selector matches no Nodes")

    cm_name, cm_uid, cm_rv, _ = _metadata(configmap, "ConfigMap")
    cm_labels = configmap.get("metadata", {}).get("labels") or {}
    if cm_name != resource_name or cm_labels.get("app.kubernetes.io/managed-by") != MANAGED_BY:
        raise RecoveryError("installed ConfigMap lacks exact standalone ownership")
    installed_revision = str((configmap.get("data") or {}).get("bundle-revision", "")).strip()
    if installed_revision != revision:
        raise RecoveryError("installed ConfigMap revision differs from recovery source")

    ds_record = None
    if daemonset is not None:
        ds_name, ds_uid, ds_rv, _ = _metadata(daemonset, "DaemonSet")
        ds_labels = daemonset.get("metadata", {}).get("labels") or {}
        if ds_name != resource_name or ds_labels.get("app.kubernetes.io/managed-by") != MANAGED_BY:
            raise RecoveryError("DaemonSet lacks exact standalone ownership")
        modes = [
            env.get("value")
            for container in ((daemonset.get("spec") or {}).get("template") or {}).get("spec", {}).get("containers", [])
            for env in container.get("env", [])
            if env.get("name") == "DEPLOYMENT_MODE"
        ]
        if modes != [MODE]:
            raise RecoveryError("DaemonSet is not an exact standalone writer")
        generation = (daemonset.get("metadata") or {}).get("generation")
        if not isinstance(generation, int) or generation < 1:
            raise RecoveryError("DaemonSet generation is invalid")
        ds_record = {"name": ds_name, "uid": ds_uid, "resourceVersion": ds_rv, "generation": generation}

    transaction_dir.mkdir(mode=0o750, parents=True)
    new_token = str(uuid.uuid4())
    transaction_id = str(uuid.uuid4())
    anchor = target_records[0]
    plan = {
        "schemaVersion": SCHEMA,
        "transactionId": transaction_id,
        "createdAt": _beijing_now(),
        "mode": MODE,
        "clusterUid": cluster_uid,
        "revision": revision,
        "namespace": namespace,
        "resourceName": resource_name,
        "stateRoot": str(state_root),
        "oldToken": old_token,
        "newToken": new_token,
        "anchor": {"name": anchor["name"], "uid": anchor["uid"], "resourceVersion": anchor["resourceVersion"]},
        "oldFences": sorted(old_fences, key=lambda item: item["name"]),
        "targets": target_records,
        "configMap": {"name": cm_name, "uid": cm_uid, "resourceVersion": cm_rv, "revision": installed_revision},
        "daemonSet": ds_record,
        "nodeSnapshotSha256": _sha256(_json_bytes(nodes)),
    }
    plan_bytes = _json_bytes(plan)
    plan_sha256 = _sha256(plan_bytes)
    progress = {
        "schemaVersion": PROGRESS_SCHEMA,
        "transactionId": transaction_id,
        "planSha256": plan_sha256,
        "phase": "planned",
        "updatedAt": _beijing_now(),
    }
    _atomic_write(transaction_dir / "nodes-before.json", _json_bytes(nodes), exclusive=True)
    _atomic_write(transaction_dir / "targets-before.json", _json_bytes(targets), exclusive=True)
    _atomic_write(transaction_dir / "configmap-before.json", _json_bytes(configmap), exclusive=True)
    _atomic_write(transaction_dir / "daemonset-before.json", _json_bytes(daemonset), exclusive=True)
    _atomic_write(transaction_dir / "plan.json", plan_bytes, exclusive=True)
    _atomic_write(transaction_dir / "state.json", _json_bytes(progress), exclusive=True)
    _append_journal(transaction_dir, {
        "schemaVersion": SCHEMA,
        "transactionId": transaction_id,
        "event": "transaction-planned",
        "phase": "planned",
        "planSha256": plan_sha256,
    })
    claim = {
        "schemaVersion": SCHEMA,
        "transactionId": transaction_id,
        "transactionDir": str(transaction_dir),
        "clusterUid": cluster_uid,
        "revision": revision,
        "oldToken": old_token,
        "newToken": new_token,
        "stateRoot": str(state_root),
        "namespace": namespace,
        "resourceName": resource_name,
        "planSha256": plan_sha256,
    }
    try:
        _exclusive_write(state_root / "installer" / "mode-lock-recovery.active.json", _json_bytes(claim))
    except FileExistsError as exc:
        raise RecoveryError("another durable mode-lock recovery claim already exists") from exc
    return {**plan, "phase": progress["phase"]}


def load_plan(transaction_dir: Path) -> dict[str, Any]:
    transaction_dir = transaction_dir.resolve()
    if not transaction_dir.is_dir() or transaction_dir.is_symlink():
        raise RecoveryError("transaction directory must be an existing non-symlink directory")
    plan_path = transaction_dir / "plan.json"
    if plan_path.is_symlink() or not plan_path.is_file():
        raise RecoveryError("immutable recovery plan is missing or unsafe")
    plan_bytes = plan_path.read_bytes()
    plan = _load_json_bytes(plan_bytes, str(plan_path))
    plan_sha256 = _sha256(plan_bytes)
    required = {
        "schemaVersion", "transactionId", "mode", "clusterUid", "revision",
        "namespace", "resourceName", "stateRoot", "oldToken", "newToken", "anchor",
        "oldFences", "targets", "configMap", "daemonSet",
    }
    if not isinstance(plan, dict) or not required.issubset(plan):
        raise RecoveryError("recovery plan is incomplete")
    if "phase" in plan or "updatedAt" in plan:
        raise RecoveryError("immutable recovery plan contains mutable progress fields")
    if plan["schemaVersion"] != SCHEMA or plan["mode"] != MODE:
        raise RecoveryError("unsupported recovery plan schema/mode")
    if not SHA256_REVISION.fullmatch(str(plan["revision"])):
        raise RecoveryError("recovery plan revision is invalid")
    try:
        uuid.UUID(str(plan["transactionId"])); uuid.UUID(str(plan["newToken"]))
    except ValueError as exc:
        raise RecoveryError("recovery plan contains a non-UUID transaction/new-token identity") from exc
    if not isinstance(plan["oldToken"], str) or not plan["oldToken"] or len(plan["oldToken"]) > 256:
        raise RecoveryError("recovery plan old token is invalid")
    if plan["oldToken"] == plan["newToken"]:
        raise RecoveryError("old and new lock tokens must differ")
    progress = _load_json(transaction_dir / "state.json")
    if (not isinstance(progress, dict) or progress.get("schemaVersion") != PROGRESS_SCHEMA or
            progress.get("transactionId") != plan["transactionId"] or
            progress.get("planSha256") != plan_sha256 or progress.get("phase") not in PHASES):
        raise RecoveryError("recovery progress does not bind the immutable plan")
    journal = transaction_dir / "journal.jsonl"
    if journal.is_symlink() or not journal.is_file() or journal.stat().st_size == 0:
        raise RecoveryError("durable recovery journal is missing")
    try:
        journal_data = journal.read_bytes()
        if not journal_data.endswith(b"\n"):
            boundary = journal_data.rfind(b"\n")
            if boundary < 0:
                raise RecoveryError("recovery journal has no complete durable record")
            truncated = journal_data[boundary + 1:]
            quarantine = transaction_dir / "truncated-journal-tail" / f"{_sha256(truncated)}.bin"
            if not quarantine.exists():
                _atomic_write(quarantine, truncated, exclusive=True)
            _atomic_write(journal, journal_data[:boundary + 1])
            _append_journal(transaction_dir, {
                "transactionId": plan["transactionId"], "event": "truncated-journal-tail-repaired",
                "tailSha256": _sha256(truncated), "tailBytes": len(truncated),
            })
            journal_data = journal.read_bytes()
        journal_lines = journal_data.splitlines()
        if not journal_lines:
            raise RecoveryError("durable recovery journal is empty")
        first_event: dict[str, Any] | None = None
        for line_number, line in enumerate(journal_lines, 1):
            if not line.strip():
                continue
            event = _load_json_bytes(line, f"{journal}:{line_number}")
            if not isinstance(event, dict) or (
                event.get("transactionId") != plan["transactionId"] and
                event.get("attemptId") != plan["transactionId"]
            ):
                raise RecoveryError(f"foreign event in recovery journal at line {line_number}")
            if first_event is None:
                first_event = event
        if (first_event is None or first_event.get("event") != "transaction-planned" or
                first_event.get("planSha256") != plan_sha256):
            raise RecoveryError("recovery journal does not seal the immutable plan")
    except OSError as exc:
        raise RecoveryError(f"cannot validate recovery journal: {exc}") from exc
    if progress["phase"] != "completed":
        claim_path = Path(plan["stateRoot"]) / "installer" / "mode-lock-recovery.active.json"
        claim = _load_json(claim_path)
        if (claim.get("schemaVersion") != SCHEMA or claim.get("transactionId") != plan["transactionId"] or
                claim.get("transactionDir") != str(transaction_dir) or claim.get("newToken") != plan["newToken"] or
                claim.get("stateRoot") != plan["stateRoot"] or claim.get("namespace") != plan["namespace"] or
                claim.get("resourceName") != plan["resourceName"] or claim.get("planSha256") != plan_sha256):
            raise RecoveryError("active recovery claim does not match the transaction")
    return {**plan, "phase": progress["phase"]}


def release_claim(transaction_dir: Path) -> None:
    transaction_dir = transaction_dir.resolve()
    plan = load_plan(transaction_dir)
    if plan["phase"] != "completed":
        raise RecoveryError("recovery claim can be released only after completion")
    claim_path = Path(plan["stateRoot"]) / "installer" / "mode-lock-recovery.active.json"
    if not claim_path.exists():
        return
    claim = _load_json(claim_path)
    plan_sha256 = _sha256((transaction_dir / "plan.json").read_bytes())
    if (claim.get("transactionId") != plan["transactionId"] or
            claim.get("transactionDir") != str(transaction_dir) or
            claim.get("planSha256") != plan_sha256 or claim.get("newToken") != plan["newToken"] or
            claim.get("stateRoot") != plan["stateRoot"] or claim.get("namespace") != plan["namespace"] or
            claim.get("resourceName") != plan["resourceName"]):
        raise RecoveryError("refusing to remove another recovery transaction's claim")
    claim_path.unlink()
    _fsync_directory(claim_path.parent)
    _append_journal(transaction_dir, {"transactionId": plan["transactionId"], "event": "claim-released"})


def validate_plan(
    transaction_dir: Path, *, state_root: Path, cluster_uid: str, revision: str,
    namespace: str, resource_name: str,
) -> dict[str, Any]:
    plan = load_plan(transaction_dir)
    expected = {
        "stateRoot": str(state_root.resolve()), "clusterUid": cluster_uid, "revision": revision,
        "namespace": namespace, "resourceName": resource_name, "mode": MODE,
    }
    for key, value in expected.items():
        if plan.get(key) != value:
            raise RecoveryError(f"resume parameter differs from plan: {key}")
    return plan


def advance_phase(transaction_dir: Path, expected: str, next_phase: str) -> dict[str, Any]:
    plan = load_plan(transaction_dir)
    if expected not in PHASES or next_phase not in PHASES:
        raise RecoveryError("unknown transaction phase")
    if plan["phase"] == next_phase:
        return plan
    if plan["phase"] != expected or PHASES.index(next_phase) != PHASES.index(expected) + 1:
        raise RecoveryError(f"cannot advance recovery phase {plan['phase']} as {expected}->{next_phase}")
    plan_path = transaction_dir.resolve() / "plan.json"
    plan_sha256 = _sha256(plan_path.read_bytes())
    updated = {
        "schemaVersion": PROGRESS_SCHEMA,
        "transactionId": plan["transactionId"],
        "planSha256": plan_sha256,
        "phase": next_phase,
        "updatedAt": _beijing_now(),
    }
    _append_journal(transaction_dir, {
        "transactionId": plan["transactionId"], "event": "phase-advance-planned",
        "from": expected, "to": next_phase,
    })
    _atomic_write(transaction_dir / "state.json", _json_bytes(updated))
    _append_journal(transaction_dir, {
        "transactionId": plan["transactionId"], "event": "phase-advanced",
        "from": expected, "to": next_phase,
    })
    return {**{key: value for key, value in plan.items() if key != "phase"}, "phase": next_phase}


def _state_paths(root: Path) -> list[Path]:
    if not root.is_dir() or root.is_symlink():
        raise RecoveryError("state root changed or became a symlink")
    paths: list[Path] = []
    for node_dir in sorted(root.iterdir(), key=lambda item: item.name):
        if node_dir.is_symlink():
            raise RecoveryError(f"symlink is forbidden below state root: {node_dir}")
        if not node_dir.is_dir():
            continue
        fsm_dir = node_dir / "fsm"
        if fsm_dir.exists():
            if fsm_dir.is_symlink() or not fsm_dir.is_dir():
                raise RecoveryError(f"FSM path must be a non-symlink directory: {fsm_dir}")
            for path in sorted(fsm_dir.glob("*.json"), key=lambda item: item.name):
                if path.is_symlink() or not path.is_file():
                    raise RecoveryError(f"FSM must be a regular non-symlink file: {path}")
                paths.append(path)
        wal = node_dir / "state-transition.wal"
        if wal.exists():
            if wal.is_symlink() or not wal.is_file():
                raise RecoveryError(f"WAL must be a regular non-symlink file: {wal}")
            paths.append(wal)
    return paths


def _pending_observations(root: Path) -> list[dict[str, Any]]:
    """Return every unresolved observation, including envelope slots.

    Pending observations are deliberately not migrated.  Their durable intent
    may still refer to the old token, so recovery must stop and let an operator
    reinstall the old writer to finish them instead of guessing an outcome.
    """

    if not root.is_dir() or root.is_symlink():
        raise RecoveryError("state root changed or became a symlink")
    records: list[dict[str, Any]] = []
    for node_dir in sorted(root.iterdir(), key=lambda item: item.name):
        if node_dir.is_symlink():
            raise RecoveryError(f"symlink is forbidden below state root: {node_dir}")
        if not node_dir.is_dir():
            continue
        pending_dir = node_dir / "pending-observation"
        if not pending_dir.exists():
            continue
        if pending_dir.is_symlink() or not pending_dir.is_dir():
            raise RecoveryError(f"pending-observation path must be a non-symlink directory: {pending_dir}")
        for path in sorted(pending_dir.iterdir(), key=lambda item: item.name):
            relative = path.relative_to(root).as_posix()
            if path.is_symlink() or not path.is_file():
                raise RecoveryError(f"pending-observation entry must be a regular non-symlink file: {path}")
            if path.suffix != ".json":
                records.append({"node": node_dir.name, "path": relative, "slot": "record", "error": "unexpected file extension"})
                continue
            try:
                value = _load_json(path)
            except RecoveryError as exc:
                records.append({"node": node_dir.name, "path": relative, "slot": "record", "error": str(exc)})
                continue
            if not isinstance(value, dict):
                records.append({"node": node_dir.name, "path": relative, "slot": "record", "error": "JSON value is not an object"})
                continue
            found_slot = False
            for slot in ("current", "successor"):
                if slot not in value:
                    continue
                found_slot = True
                nested = value[slot]
                if isinstance(nested, dict):
                    records.append({
                        "node": node_dir.name, "path": relative, "slot": slot,
                        "monitorId": nested.get("monitorId"), "intentId": nested.get("intentId"),
                        "generation": nested.get("generation"),
                    })
                else:
                    records.append({
                        "node": node_dir.name, "path": relative, "slot": slot,
                        "error": "slot is not an object",
                    })
            if any(key in value for key in ("monitorId", "intentId", "generation")) or not found_slot:
                records.append({
                    "node": node_dir.name, "path": relative, "slot": "record",
                    "monitorId": value.get("monitorId"), "intentId": value.get("intentId"),
                    "generation": value.get("generation"),
                })
    return records


def _assert_no_pending_observations(root: Path) -> None:
    records = _pending_observations(root)
    if records:
        raise RecoveryError(
            "unresolved pending-observation records block mode-lock recovery: "
            + json.dumps(records, sort_keys=True, separators=(",", ":"))
        )


def _validate_identity(value: dict[str, Any], label: str) -> None:
    monitor_id = value.get("monitorId")
    if not isinstance(monitor_id, str) or not SAFE_ID.fullmatch(monitor_id):
        raise RecoveryError(f"invalid monitorId in {label}")


def _transform_state(path: Path, raw: bytes, *, revision: str, old_token: str, new_token: str) -> tuple[bytes, int]:
    changed = 0
    if path.name == "state-transition.wal":
        output: list[bytes] = []
        for line_number, raw_line in enumerate(raw.splitlines(), 1):
            if not raw_line.strip():
                continue
            value = _load_json_bytes(raw_line, f"{path}:{line_number}")
            if not isinstance(value, dict):
                raise RecoveryError(f"WAL entry is not an object: {path}:{line_number}")
            _validate_identity(value, f"{path}:{line_number}")
            if not isinstance(value.get("transitionId"), str) or not value["transitionId"]:
                raise RecoveryError(f"invalid transitionId in {path}:{line_number}")
            if value.get("generation") != revision:
                raise RecoveryError(f"WAL generation differs from recovery revision: {path}:{line_number}")
            token = value.get("lockToken")
            if token not in (None, old_token, new_token):
                raise RecoveryError(f"foreign WAL lock token: {path}:{line_number}")
            if token != new_token:
                value["lockToken"] = new_token
                changed += 1
            output.append(_json_bytes(value))
        return (b"".join(output) if changed else raw), changed

    value = _load_json_bytes(raw, str(path))
    if not isinstance(value, dict) or value.get("schemaVersion") != 1:
        raise RecoveryError(f"unsupported FSM schema: {path}")
    _validate_identity(value, str(path))
    if value.get("generation") != revision:
        raise RecoveryError(f"FSM generation differs from recovery revision: {path}")
    if not isinstance(value.get("active"), bool) or not isinstance(value.get("streak"), int) or value["streak"] < 0:
        raise RecoveryError(f"FSM active/streak fields are invalid: {path}")
    token = value.get("lockToken")
    if token not in (None, old_token, new_token):
        raise RecoveryError(f"foreign FSM lock token: {path}")
    if token == new_token:
        return raw, 0
    value["lockToken"] = new_token
    return _json_bytes(value), 1


def _validate_manifest(plan: dict[str, Any], manifest: Any) -> list[dict[str, Any]]:
    if not isinstance(manifest, dict) or manifest.get("schemaVersion") != STATE_SCHEMA:
        raise RecoveryError("state manifest schema is invalid")
    for key in ("transactionId", "revision", "oldToken", "newToken"):
        if manifest.get(key) != plan.get(key):
            raise RecoveryError(f"state manifest does not match recovery plan: {key}")
    entries = manifest.get("entries")
    if not isinstance(entries, list):
        raise RecoveryError("state manifest entries must be an array")
    seen: set[str] = set()
    for entry in entries:
        if not isinstance(entry, dict):
            raise RecoveryError("state manifest entry is not an object")
        relative = entry.get("path")
        if not isinstance(relative, str) or not relative or "\\" in relative:
            raise RecoveryError("state manifest contains an invalid relative path")
        relative_path = Path(relative)
        if relative_path.is_absolute() or any(part in ("", ".", "..") for part in relative_path.parts):
            raise RecoveryError(f"state manifest path escapes the state root: {relative}")
        if relative in seen:
            raise RecoveryError(f"duplicate state manifest path: {relative}")
        seen.add(relative)
        if not all(isinstance(entry.get(key), int) and entry[key] >= 0 for key in ("mode", "uid", "gid", "changedRecords")):
            raise RecoveryError(f"state manifest metadata is invalid: {relative}")
        if entry["mode"] > 0o7777:
            raise RecoveryError(f"state manifest mode is invalid: {relative}")
        for key in ("beforeSha256", "afterSha256"):
            value = entry.get(key)
            if not isinstance(value, str) or not re.fullmatch(r"[0-9a-f]{64}", value):
                raise RecoveryError(f"state manifest hash is invalid: {relative}/{key}")
    return entries


def prepare_state(transaction_dir: Path) -> dict[str, Any]:
    transaction_dir = transaction_dir.resolve()
    plan = load_plan(transaction_dir)
    if plan["phase"] not in ("writers-stopped", "state-prepared"):
        raise RecoveryError("state can be prepared only after all writers stopped")
    _assert_no_pending_observations(Path(plan["stateRoot"]))
    manifest_path = transaction_dir / "state-manifest.json"
    if manifest_path.exists():
        manifest = _load_json(manifest_path)
    else:
        root = Path(plan["stateRoot"])
        entries: list[dict[str, Any]] = []
        prepared_payloads: list[tuple[Path, bytes, int]] = []
        for path in _state_paths(root):
            relative = path.relative_to(root).as_posix()
            raw = path.read_bytes()
            transformed, changed = _transform_state(
                path, raw, revision=plan["revision"], old_token=plan["oldToken"], new_token=plan["newToken"],
            )
            file_stat = path.stat()
            mode = stat.S_IMODE(file_stat.st_mode)
            entries.append({
                "path": relative, "mode": mode, "uid": file_stat.st_uid, "gid": file_stat.st_gid,
                "beforeSha256": _sha256(raw),
                "afterSha256": _sha256(transformed), "changedRecords": changed,
            })
            prepared_payloads.append((Path(relative), transformed, mode))
        manifest = {
            "schemaVersion": STATE_SCHEMA, "transactionId": plan["transactionId"],
            "revision": plan["revision"], "oldToken": plan["oldToken"], "newToken": plan["newToken"],
            "entries": entries, "preparedAt": _beijing_now(),
        }
        _atomic_write(manifest_path, _json_bytes(manifest), exclusive=True)
        for relative, transformed, mode in prepared_payloads:
            _atomic_write(transaction_dir / "prepared" / relative, transformed, mode, exclusive=True)

    entries = _validate_manifest(plan, manifest)
    root = Path(plan["stateRoot"])
    actual = {path.relative_to(root).as_posix(): path for path in _state_paths(root)}
    expected = {entry["path"] for entry in entries}
    if set(actual) != expected:
        raise RecoveryError("FSM/WAL inventory changed after writers stopped")
    for entry in entries:
        relative = Path(entry["path"])
        source = actual[entry["path"]]
        source_stat = source.stat()
        if (stat.S_IMODE(source_stat.st_mode) != entry["mode"] or
                source_stat.st_uid != entry["uid"] or source_stat.st_gid != entry["gid"]):
            raise RecoveryError(f"state file ownership/mode changed after planning: {source}")
        current = source.read_bytes()
        current_hash = _sha256(current)
        if current_hash not in (entry["beforeSha256"], entry["afterSha256"]):
            raise RecoveryError(f"state file differs from both planned hashes: {source}")
        backup = transaction_dir / "backup" / relative
        if backup.exists():
            if backup.is_symlink() or not backup.is_file() or _sha256(backup.read_bytes()) != entry["beforeSha256"]:
                raise RecoveryError(f"state backup is corrupt: {backup}")
        else:
            if current_hash != entry["beforeSha256"]:
                raise RecoveryError(f"cannot create original backup after migration: {source}")
            _atomic_write(backup, current, entry["mode"], exclusive=True)
        prepared = transaction_dir / "prepared" / relative
        if not prepared.exists():
            original = backup.read_bytes()
            transformed, _ = _transform_state(
                source, original, revision=plan["revision"], old_token=plan["oldToken"], new_token=plan["newToken"],
            )
            if _sha256(transformed) != entry["afterSha256"]:
                raise RecoveryError(f"cannot reconstruct prepared state payload: {prepared}")
            _atomic_write(prepared, transformed, entry["mode"], exclusive=True)
        if prepared.is_symlink() or not prepared.is_file() or _sha256(prepared.read_bytes()) != entry["afterSha256"]:
            raise RecoveryError(f"prepared state payload is corrupt: {prepared}")
    _append_journal(transaction_dir, {
        "transactionId": plan["transactionId"], "event": "state-backed-up",
        "fileCount": len(entries),
        "manifestSha256": _sha256(_json_bytes(manifest)),
    })
    return manifest


def migrate_state(
    transaction_dir: Path, *, fail_after_files: int | None = None,
    before_replace: Callable[[Path], None] | None = None,
) -> dict[str, Any]:
    transaction_dir = transaction_dir.resolve()
    plan = load_plan(transaction_dir)
    if plan["phase"] not in ("state-prepared", "state-migrated"):
        raise RecoveryError("state migration is not at a resumable phase")
    _assert_no_pending_observations(Path(plan["stateRoot"]))
    manifest = _load_json(transaction_dir / "state-manifest.json")
    entries = _validate_manifest(plan, manifest)
    root = Path(plan["stateRoot"])
    actual = {path.relative_to(root).as_posix(): path for path in _state_paths(root)}
    expected = {entry["path"] for entry in entries}
    if set(actual) != expected:
        raise RecoveryError("FSM/WAL inventory changed during migration")
    applied = 0
    for entry in entries:
        path = actual[entry["path"]]
        current_hash = _sha256(path.read_bytes())
        if current_hash == entry["afterSha256"]:
            continue
        if current_hash != entry["beforeSha256"]:
            raise RecoveryError(f"cannot resume file with an unplanned hash: {path}")
        backup = transaction_dir / "backup" / entry["path"]
        prepared = transaction_dir / "prepared" / entry["path"]
        if _sha256(backup.read_bytes()) != entry["beforeSha256"] or _sha256(prepared.read_bytes()) != entry["afterSha256"]:
            raise RecoveryError(f"backup/prepared hash mismatch: {path}")
        _append_journal(transaction_dir, {
            "transactionId": plan["transactionId"], "event": "state-file-write-planned",
            "path": entry["path"], "beforeSha256": entry["beforeSha256"], "afterSha256": entry["afterSha256"],
        })
        if before_replace is not None:
            before_replace(path)
        _atomic_write(path, prepared.read_bytes(), entry["mode"], owner=(entry["uid"], entry["gid"]))
        if _sha256(path.read_bytes()) != entry["afterSha256"]:
            raise RecoveryError(f"state file post-write hash mismatch: {path}")
        migrated_stat = path.stat()
        if (stat.S_IMODE(migrated_stat.st_mode) != entry["mode"] or
                migrated_stat.st_uid != entry["uid"] or migrated_stat.st_gid != entry["gid"]):
            raise RecoveryError(f"state file ownership/mode was not preserved: {path}")
        _append_journal(transaction_dir, {
            "transactionId": plan["transactionId"], "event": "state-file-written",
            "path": entry["path"], "afterSha256": entry["afterSha256"],
        })
        applied += 1
        if fail_after_files is not None and applied >= fail_after_files:
            raise RecoveryError("injected failure after state-file replacement")
    verify_state(transaction_dir)
    return manifest


def verify_state(transaction_dir: Path) -> dict[str, Any]:
    transaction_dir = transaction_dir.resolve()
    plan = load_plan(transaction_dir)
    _assert_no_pending_observations(Path(plan["stateRoot"]))
    manifest = _load_json(transaction_dir / "state-manifest.json")
    entries = _validate_manifest(plan, manifest)
    root = Path(plan["stateRoot"])
    actual = {path.relative_to(root).as_posix(): path for path in _state_paths(root)}
    expected = {entry["path"] for entry in entries}
    if set(actual) != expected:
        raise RecoveryError("FSM/WAL inventory differs from migration manifest")
    for entry in entries:
        path = actual[entry["path"]]
        raw = path.read_bytes()
        if _sha256(raw) != entry["afterSha256"]:
            raise RecoveryError(f"state file has not reached planned after hash: {path}")
        current_stat = path.stat()
        if (stat.S_IMODE(current_stat.st_mode) != entry["mode"] or
                current_stat.st_uid != entry["uid"] or current_stat.st_gid != entry["gid"]):
            raise RecoveryError(f"state file ownership/mode differs from plan: {path}")
        transformed, changed = _transform_state(
            path, raw, revision=plan["revision"], old_token=plan["oldToken"], new_token=plan["newToken"],
        )
        if changed or transformed != raw:
            raise RecoveryError(f"state file still contains an old/null token: {path}")
    return manifest


def _planned_node(plan: dict[str, Any], operation: str, name: str) -> dict[str, Any]:
    if operation in ("anchor", "activate"):
        if name != plan["anchor"]["name"]:
            raise RecoveryError("operation targets an unplanned anchor")
        return plan["anchor"]
    collection = plan["oldFences"] if operation in ("revoke", "cleanup") else plan["targets"]
    matches = [item for item in collection if item["name"] == name]
    if len(matches) != 1:
        raise RecoveryError(f"operation targets an unplanned Node: {name}")
    return matches[0]


def classify_node(plan: dict[str, Any], operation: str, node: dict[str, Any]) -> dict[str, Any]:
    name, node_uid, rv, annotations = _metadata(node, "live Node")
    planned = _planned_node(plan, operation, name)
    if node_uid != planned["uid"]:
        raise RecoveryError(f"Node UID changed during recovery: {name}")
    current_local = _map_from_annotations(annotations, LOCAL_KEYS)
    current_anchor = _map_from_annotations(annotations, ANCHOR_KEYS)
    old = _local_map(MODE, plan["oldToken"], plan["clusterUid"])
    revoked = _local_map("revoked", plan["oldToken"], plan["clusterUid"])
    new = _local_map(MODE, plan["newToken"], plan["clusterUid"])
    absent_local = _local_map(None, None, None)
    absent_anchor = {annotation: None for annotation in ANCHOR_KEYS.values()}
    recovering = _anchor_map(plan, "recovering")
    active = _anchor_map(plan, None)

    if operation == "revoke":
        if current_local == revoked:
            return {"action": "reused", "resourceVersion": rv, "expectedPrior": revoked, "planned": revoked}
        if current_local == old:
            return {"action": "apply", "resourceVersion": rv, "expectedPrior": old, "planned": revoked}
    elif operation == "target":
        if current_local == new:
            return {"action": "reused", "resourceVersion": rv, "expectedPrior": new, "planned": new}
        expected = revoked if planned.get("hadOldFence") else absent_local
        if current_local == expected:
            return {"action": "apply", "resourceVersion": rv, "expectedPrior": expected, "planned": new}
    elif operation == "cleanup":
        if current_local == absent_local:
            return {"action": "reused", "resourceVersion": rv, "expectedPrior": absent_local, "planned": absent_local}
        if current_local == revoked:
            return {"action": "apply", "resourceVersion": rv, "expectedPrior": revoked, "planned": absent_local}
    elif operation == "anchor":
        if current_anchor == recovering:
            return {"action": "reused", "resourceVersion": rv, "expectedPrior": recovering, "planned": recovering}
        if current_anchor == absent_anchor:
            return {"action": "apply", "resourceVersion": rv, "expectedPrior": absent_anchor, "planned": recovering}
    elif operation == "activate":
        if current_anchor == active:
            return {"action": "reused", "resourceVersion": rv, "expectedPrior": active, "planned": active}
        if current_anchor == recovering:
            return {"action": "apply", "resourceVersion": rv, "expectedPrior": recovering, "planned": active}
    else:
        raise RecoveryError(f"unsupported Node recovery operation: {operation}")
    raise RecoveryError(f"live annotations conflict with planned {operation} step on {name}")


def _parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser()
    sub = parser.add_subparsers(dest="command", required=True)
    create = sub.add_parser("create-plan")
    create.add_argument("--transaction-dir", required=True); create.add_argument("--state-root", required=True)
    create.add_argument("--cluster-uid", required=True); create.add_argument("--revision", required=True)
    create.add_argument("--namespace", required=True); create.add_argument("--resource-name", required=True)
    create.add_argument("--nodes-json", required=True); create.add_argument("--targets-json", required=True)
    create.add_argument("--configmap-json", required=True); create.add_argument("--daemonset-json", required=True)
    validate = sub.add_parser("validate-plan")
    validate.add_argument("--transaction-dir", required=True); validate.add_argument("--state-root", required=True)
    validate.add_argument("--cluster-uid", required=True); validate.add_argument("--revision", required=True)
    validate.add_argument("--namespace", required=True); validate.add_argument("--resource-name", required=True)
    advance = sub.add_parser("advance")
    advance.add_argument("--transaction-dir", required=True); advance.add_argument("--expected", required=True); advance.add_argument("--to", required=True)
    for name in ("prepare-state", "migrate-state", "verify-state"):
        item = sub.add_parser(name); item.add_argument("--transaction-dir", required=True)
    release = sub.add_parser("release-claim"); release.add_argument("--transaction-dir", required=True)
    classify = sub.add_parser("classify-node")
    classify.add_argument("--transaction-dir", required=True)
    classify.add_argument("--operation", choices=("revoke", "target", "cleanup", "anchor", "activate"), required=True)
    classify.add_argument("--node-json", required=True)
    return parser


def main(argv: list[str] | None = None) -> int:
    args = _parser().parse_args(argv)
    try:
        transaction_dir = Path(args.transaction_dir).resolve()
        if args.command == "create-plan":
            plan = create_plan(
                transaction_dir, state_root=Path(args.state_root), cluster_uid=args.cluster_uid,
                revision=args.revision, namespace=args.namespace, resource_name=args.resource_name,
                nodes=_read_json_argument(args.nodes_json), targets=_read_json_argument(args.targets_json),
                configmap=_read_json_argument(args.configmap_json), daemonset=_read_json_argument(args.daemonset_json),
            )
            print(json.dumps(plan, sort_keys=True, separators=(",", ":")))
        elif args.command == "validate-plan":
            print(json.dumps(validate_plan(
                transaction_dir, state_root=Path(args.state_root), cluster_uid=args.cluster_uid,
                revision=args.revision, namespace=args.namespace, resource_name=args.resource_name,
            ), sort_keys=True, separators=(",", ":")))
        elif args.command == "advance":
            print(json.dumps(advance_phase(transaction_dir, args.expected, args.to), sort_keys=True, separators=(",", ":")))
        elif args.command == "prepare-state":
            print(json.dumps(prepare_state(transaction_dir), sort_keys=True, separators=(",", ":")))
        elif args.command == "migrate-state":
            print(json.dumps(migrate_state(transaction_dir), sort_keys=True, separators=(",", ":")))
        elif args.command == "verify-state":
            print(json.dumps(verify_state(transaction_dir), sort_keys=True, separators=(",", ":")))
        elif args.command == "release-claim":
            release_claim(transaction_dir)
        elif args.command == "classify-node":
            plan = load_plan(transaction_dir)
            print(json.dumps(classify_node(plan, args.operation, _read_json_argument(args.node_json)), sort_keys=True, separators=(",", ":")))
        return 0
    except (RecoveryError, OSError) as exc:
        print(f"mode-lock recovery: {exc}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
