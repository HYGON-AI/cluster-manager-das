#!/usr/bin/env python3
"""Crash-recoverable destructive FSM migration for a stopped Node Agent.

The caller owns the Kubernetes-side zero-Pod and active-state gates.  This
helper validates every persisted Node WAL, archives each affected FSM before
mutation, resets only inactive records, and can resume the same transition
after a crash without guessing which writes completed.
"""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import stat
import sys
import tempfile
from pathlib import Path
from typing import Any


SCHEMA = "primus-safe.node-agent.config-state-migration/v1"
TERMINAL_PHASES = {"committed", "notification-acked"}


class MigrationError(ValueError):
    pass


def _object(value: Any, label: str) -> dict[str, Any]:
    if not isinstance(value, dict):
        raise MigrationError(f"{label} must be an object")
    return value


def _sha256(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def _fsync_dir(path: Path) -> None:
    try:
        descriptor = os.open(path, os.O_RDONLY)
    except OSError:
        if os.name == "nt":
            return
        raise
    try:
        os.fsync(descriptor)
    finally:
        os.close(descriptor)


def _atomic_write(path: Path, data: bytes, mode: int) -> None:
    descriptor, temporary_raw = tempfile.mkstemp(prefix=f".{path.name}-", dir=path.parent)
    temporary = Path(temporary_raw)
    try:
        with os.fdopen(descriptor, "wb") as stream:
            stream.write(data)
            stream.flush()
            os.fsync(stream.fileno())
        os.chmod(temporary, mode)
        os.replace(temporary, path)
        _fsync_dir(path.parent)
    finally:
        if temporary.exists():
            temporary.unlink()


def _json_bytes(value: Any) -> bytes:
    return (json.dumps(value, sort_keys=True, separators=(",", ":")) + "\n").encode()


def _load_json_bytes(data: bytes, label: str) -> dict[str, Any]:
    try:
        return _object(json.loads(data), label)
    except (UnicodeDecodeError, json.JSONDecodeError) as exc:
        raise MigrationError(f"invalid {label}: {exc}") from exc


def _discover_node_dirs(state_root: Path) -> list[Path]:
    result: list[Path] = []
    for entry in sorted(state_root.iterdir(), key=lambda value: value.name):
        if entry.is_symlink():
            raise MigrationError(f"symlink below state root blocks migration: {entry}")
        if not entry.is_dir():
            continue
        if ((entry / "fsm").exists() or (entry / "state-transition.wal").exists() or
                (entry / "pending-observation").exists()):
            result.append(entry)
    return result


def _pending_observations(state_root: Path) -> list[dict[str, Any]]:
    records: list[dict[str, Any]] = []
    for node_dir in _discover_node_dirs(state_root):
        pending_dir = node_dir / "pending-observation"
        if not pending_dir.exists():
            continue
        if pending_dir.is_symlink() or not pending_dir.is_dir():
            raise MigrationError(f"unexpected pending-observation path type: {pending_dir}")
        for path in sorted(pending_dir.iterdir(), key=lambda value: value.name):
            relative = path.relative_to(state_root).as_posix()
            if path.is_symlink() or not path.is_file():
                raise MigrationError(f"unexpected pending-observation entry type: {path}")
            if path.suffix != ".json":
                records.append({"node": node_dir.name, "path": relative, "slot": "record", "error": "unexpected file extension"})
                continue
            try:
                value = _load_json_bytes(path.read_bytes(), f"pending observation {path}")
            except (OSError, MigrationError) as exc:
                records.append({"node": node_dir.name, "path": relative, "slot": "record", "error": str(exc)})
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
                    records.append({"node": node_dir.name, "path": relative, "slot": slot, "error": "slot is not an object"})
            if any(key in value for key in ("monitorId", "intentId", "generation")) or not found_slot:
                records.append({
                    "node": node_dir.name, "path": relative, "slot": "record",
                    "monitorId": value.get("monitorId"), "intentId": value.get("intentId"),
                    "generation": value.get("generation"),
                })
    return records


def _assert_no_pending_observations(state_root: Path) -> None:
    records = _pending_observations(state_root)
    if records:
        raise MigrationError(
            "unresolved pending-observation records block config migration: "
            + json.dumps(records, sort_keys=True, separators=(",", ":"))
        )


def _validate_wal(path: Path, configured_ids: set[str]) -> None:
    if not path.exists():
        return
    if path.is_symlink() or not path.is_file():
        raise MigrationError(f"unexpected WAL file type: {path}")
    latest: dict[str, dict[str, Any]] = {}
    try:
        lines = path.read_text(encoding="utf-8").splitlines()
    except OSError as exc:
        raise MigrationError(f"cannot read WAL {path}: {exc}") from exc
    for number, line in enumerate(lines, 1):
        if not line.strip():
            continue
        try:
            value = _object(json.loads(line), f"WAL {path}:{number}")
        except json.JSONDecodeError as exc:
            raise MigrationError(f"invalid WAL {path}:{number}: {exc}") from exc
        transition_id = value.get("transitionId")
        monitor_id = value.get("monitorId")
        if not isinstance(transition_id, str) or not transition_id:
            raise MigrationError(f"WAL transitionId is invalid: {path}:{number}")
        if monitor_id not in configured_ids:
            raise MigrationError(f"WAL monitorId is not owned by this config: {path}:{number}")
        latest[transition_id] = value
    for value in latest.values():
        terminal = value.get("phase") in TERMINAL_PHASES and (
            not value.get("notificationRequired")
            or value.get("phase") == "notification-acked"
        )
        if not terminal:
            raise MigrationError(
                f"unfinished transition {value.get('transitionId')} blocks migration: {path}"
            )


def build_plan(
    state_root: Path,
    *,
    transition_id: str,
    old_revision: str,
    new_revision: str,
    destructive_ids: set[str],
    configured_ids: set[str],
    retained_ids: set[str],
) -> tuple[dict[str, Any], dict[str, bytes]]:
    if not state_root.is_absolute() or state_root.is_symlink() or not state_root.is_dir():
        raise MigrationError("state root must be an existing absolute non-symlink directory")
    if not transition_id or not old_revision or not new_revision or old_revision == new_revision:
        raise MigrationError("transition ID and distinct old/new revisions are required")
    if not destructive_ids.issubset(configured_ids):
        raise MigrationError("destructive IDs are not a subset of the new configured IDs")
    if not retained_ids.issubset(configured_ids):
        raise MigrationError("retained IDs are not a subset of configured IDs")
    _assert_no_pending_observations(state_root)

    entries: list[dict[str, Any]] = []
    source_bytes: dict[str, bytes] = {}
    for node_dir in _discover_node_dirs(state_root):
        _validate_wal(node_dir / "state-transition.wal", configured_ids)
        fsm_dir = node_dir / "fsm"
        if not fsm_dir.exists():
            continue
        if fsm_dir.is_symlink() or not fsm_dir.is_dir():
            raise MigrationError(f"unexpected FSM directory type: {fsm_dir}")
        for path in sorted(fsm_dir.glob("*.json"), key=lambda value: value.name):
            if path.is_symlink() or not path.is_file():
                raise MigrationError(f"unexpected FSM file type: {path}")
            raw = path.read_bytes()
            value = _load_json_bytes(raw, f"FSM {path}")
            monitor_id = value.get("monitorId")
            if (
                value.get("schemaVersion") != 1
                or monitor_id not in configured_ids
                or not isinstance(value.get("active"), bool)
                or not isinstance(value.get("streak"), int)
                or value["streak"] < 0
                or not isinstance(value.get("generation"), str)
            ):
                raise MigrationError(f"invalid or unowned FSM blocks migration: {path}")
            if monitor_id not in destructive_ids:
                continue
            if value["active"]:
                raise MigrationError(f"active destructive-ID FSM blocks migration: {path}")
            if value["generation"] == new_revision and value["streak"] == 0:
                # A prior invocation may already have applied this exact reset.
                continue
            if value["generation"] != old_revision:
                raise MigrationError(f"unexpected destructive-ID FSM generation blocks migration: {path}")
            relative = f"fsm/{node_dir.name}/{path.name}"
            source_bytes[relative] = raw
            entries.append({
                "node": node_dir.name,
                "monitorId": monitor_id,
                "sourcePath": str(path),
                "archivePath": relative,
                "sha256": _sha256(raw),
                "oldGeneration": value["generation"],
                "oldStreak": value["streak"],
                "action": "reset" if monitor_id in retained_ids else "remove",
            })
    plan = {
        "schemaVersion": SCHEMA,
        "transitionId": transition_id,
        "oldRevision": old_revision,
        "newRevision": new_revision,
        "destructiveIds": sorted(destructive_ids),
        "retainedIds": sorted(retained_ids),
        "entries": entries,
    }
    return plan, source_bytes


def _validate_existing_plan(existing: dict[str, Any], expected: dict[str, Any]) -> None:
    for key in ("schemaVersion", "transitionId", "oldRevision", "newRevision", "destructiveIds", "retainedIds"):
        if existing.get(key) != expected.get(key):
            raise MigrationError(f"existing migration plan {key} mismatch")
    expected_by_source = {entry["sourcePath"]: entry for entry in expected["entries"]}
    existing_entries = existing.get("entries")
    if not isinstance(existing_entries, list):
        raise MigrationError("existing migration plan entries are invalid")
    for entry in existing_entries:
        entry = _object(entry, "existing migration entry")
        source = entry.get("sourcePath")
        if not isinstance(source, str):
            raise MigrationError("existing migration entry sourcePath is invalid")
        current = expected_by_source.get(source)
        if current is not None and current != entry:
            raise MigrationError(f"persisted migration entry changed: {source}")


def _validate_plan_paths(plan: dict[str, Any], state_root: Path) -> None:
    seen: set[tuple[str, str]] = set()
    destructive = set(plan["destructiveIds"])
    for raw_entry in plan["entries"]:
        entry = _object(raw_entry, "migration entry")
        node = entry.get("node")
        monitor_id = entry.get("monitorId")
        if (
            not isinstance(node, str) or not node or "/" in node or "\\" in node
            or not isinstance(monitor_id, str) or monitor_id not in destructive
        ):
            raise MigrationError("migration entry has an unsafe Node/monitor identity")
        identity = (node, monitor_id)
        if identity in seen:
            raise MigrationError(f"duplicate migration entry: {node}/{monitor_id}")
        seen.add(identity)
        expected_source = state_root / node / "fsm" / f"{monitor_id}.json"
        expected_archive = f"fsm/{node}/{monitor_id}.json"
        if Path(str(entry.get("sourcePath"))) != expected_source or entry.get("archivePath") != expected_archive:
            raise MigrationError(f"migration entry escapes its Node FSM path: {node}/{monitor_id}")
        expected_action = "reset" if monitor_id in set(plan["retainedIds"]) else "remove"
        if entry.get("action") != expected_action:
            raise MigrationError(f"migration entry action is invalid: {node}/{monitor_id}")
        digest = entry.get("sha256")
        if not isinstance(digest, str) or len(digest) != 64 or any(ch not in "0123456789abcdef" for ch in digest):
            raise MigrationError(f"migration entry digest is invalid: {node}/{monitor_id}")


def apply_plan(state_root: Path, archive_dir: Path, plan: dict[str, Any], source_bytes: dict[str, bytes]) -> dict[str, Any]:
    if not archive_dir.is_absolute():
        raise MigrationError("archive directory must be absolute")
    if archive_dir == state_root:
        raise MigrationError("archive directory must not equal state root")
    _assert_no_pending_observations(state_root)
    for node_dir in _discover_node_dirs(state_root):
        if archive_dir == node_dir or node_dir in archive_dir.parents:
            raise MigrationError(f"archive directory overlaps Node state: {node_dir}")
    if archive_dir.exists() and (archive_dir.is_symlink() or not archive_dir.is_dir()):
        raise MigrationError("archive path must be a directory, never a symlink")
    archive_dir.mkdir(parents=True, exist_ok=True, mode=0o750)
    plan_path = archive_dir / "migration-plan.json"
    result_path = archive_dir / "migration-result.json"

    if plan_path.exists():
        if plan_path.is_symlink() or not plan_path.is_file():
            raise MigrationError("migration plan has an unsafe file type")
        existing = _load_json_bytes(plan_path.read_bytes(), "existing migration plan")
        _validate_existing_plan(existing, plan)
        plan = existing
    else:
        # Every original is durable before the plan becomes authoritative.
        for entry in plan["entries"]:
            relative = entry["archivePath"]
            destination = archive_dir / relative
            destination.parent.mkdir(parents=True, exist_ok=True, mode=0o750)
            raw = source_bytes[relative]
            if destination.exists():
                if destination.is_symlink() or destination.read_bytes() != raw:
                    raise MigrationError(f"partial archive conflicts with source: {destination}")
            else:
                _atomic_write(destination, raw, 0o440)
            os.chmod(destination, 0o440)
        _atomic_write(plan_path, _json_bytes(plan), 0o440)

    _validate_plan_paths(plan, state_root)

    # Verify every durable backup before touching its live FSM.  A source may
    # already be reset if the prior process crashed after os.replace().
    for entry in plan["entries"]:
        backup = archive_dir / entry["archivePath"]
        if backup.is_symlink() or not backup.is_file() or _sha256(backup.read_bytes()) != entry["sha256"]:
            raise MigrationError(f"migration backup verification failed: {backup}")
        source = Path(entry["sourcePath"])
        if not source.exists() and entry["action"] == "remove":
            continue
        if source.is_symlink() or not source.is_file():
            raise MigrationError(f"FSM disappeared or changed type during migration: {source}")
        current_raw = source.read_bytes()
        current = _load_json_bytes(current_raw, f"FSM {source}")
        if entry["action"] == "reset" and (
            current.get("monitorId") == entry["monitorId"]
            and current.get("active") is False
            and current.get("generation") == plan["newRevision"]
            and current.get("streak") == 0
        ):
            continue
        if _sha256(current_raw) != entry["sha256"] or current.get("active") is not False:
            raise MigrationError(f"FSM changed after archive gate: {source}")
        if entry["action"] == "remove":
            source.unlink()
            _fsync_dir(source.parent)
        else:
            current["streak"] = 0
            current["generation"] = plan["newRevision"]
            mode = stat.S_IMODE(source.stat().st_mode)
            _atomic_write(source, _json_bytes(current), mode)

    plan_sha = _sha256(plan_path.read_bytes())
    result = {
        "schemaVersion": SCHEMA,
        "phase": "applied",
        "transitionId": plan["transitionId"],
        "oldRevision": plan["oldRevision"],
        "newRevision": plan["newRevision"],
        "destructiveIds": plan["destructiveIds"],
        "entryCount": len(plan["entries"]),
        "planSha256": plan_sha,
        "archiveDir": str(archive_dir),
    }
    if result_path.exists():
        existing_result = _load_json_bytes(result_path.read_bytes(), "migration result")
        if existing_result != result:
            raise MigrationError("existing migration result differs from reconstructed result")
    else:
        _atomic_write(result_path, _json_bytes(result), 0o440)
    return result


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("command", choices=("plan", "apply"))
    parser.add_argument("--state-root", required=True, type=Path)
    parser.add_argument("--archive-dir", type=Path)
    parser.add_argument("--transition-id", required=True)
    parser.add_argument("--old-revision", required=True)
    parser.add_argument("--new-revision", required=True)
    parser.add_argument("--destructive-ids-json", required=True)
    parser.add_argument("--configured-ids-json", required=True)
    parser.add_argument("--retained-ids-json", required=True)
    args = parser.parse_args()
    try:
        destructive = json.loads(args.destructive_ids_json)
        configured = json.loads(args.configured_ids_json)
        retained = json.loads(args.retained_ids_json)
        if not isinstance(destructive, list) or not isinstance(configured, list) or not isinstance(retained, list):
            raise MigrationError("configured/destructive/retained IDs must be arrays")
        plan, sources = build_plan(
            args.state_root,
            transition_id=args.transition_id,
            old_revision=args.old_revision,
            new_revision=args.new_revision,
            destructive_ids=set(destructive),
            configured_ids=set(configured),
            retained_ids=set(retained),
        )
        if args.command == "plan":
            result: Any = plan
        else:
            if args.archive_dir is None:
                raise MigrationError("apply requires --archive-dir")
            result = apply_plan(args.state_root, args.archive_dir, plan, sources)
    except (OSError, json.JSONDecodeError, MigrationError) as exc:
        print(f"config state migration failed: {exc}", file=sys.stderr)
        return 1
    print(json.dumps(result, sort_keys=True, separators=(",", ":")))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
