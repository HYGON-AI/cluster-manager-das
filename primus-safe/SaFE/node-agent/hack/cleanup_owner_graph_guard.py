#!/usr/bin/env python3
"""Validate a live Kubernetes owner graph against a sealed cleanup plan.

The cleanup command deletes roots with foreground propagation.  UID and
resourceVersion preconditions protect each root, but they do not protect a
new dependent created after the audit plan was sealed.  This guard rebuilds
the transitive ownerReference closure from a fresh discovery snapshot and
requires it to match the sealed graph before a deletion phase may start.
"""

from __future__ import annotations

import argparse
import json
import sys
from pathlib import Path
from typing import Any, Iterable


class OwnerGraphError(ValueError):
    pass


def _object(value: Any, label: str) -> dict[str, Any]:
    if not isinstance(value, dict):
        raise OwnerGraphError(f"{label} must be an object")
    return value


def _array(value: Any, label: str) -> list[Any]:
    if not isinstance(value, list):
        raise OwnerGraphError(f"{label} must be an array")
    return value


def _required_string(value: Any, label: str) -> str:
    if not isinstance(value, str) or not value:
        raise OwnerGraphError(f"{label} must be a non-empty string")
    return value


def _identity(record: dict[str, Any], label: str) -> tuple[str, str, str, str]:
    return (
        _required_string(record.get("apiVersion"), f"{label}.apiVersion"),
        _required_string(record.get("kind"), f"{label}.kind"),
        record.get("namespace", "") if isinstance(record.get("namespace", ""), str) else "",
        _required_string(record.get("name"), f"{label}.name"),
    )


def _owner_references(record: dict[str, Any], label: str) -> tuple[tuple[Any, ...], ...]:
    normalized: list[tuple[Any, ...]] = []
    for index, raw in enumerate(_array(record.get("ownerReferences", []), f"{label}.ownerReferences")):
        owner = _object(raw, f"{label}.ownerReferences[{index}]")
        normalized.append(
            (
                _required_string(owner.get("apiVersion"), f"{label}.ownerReferences[{index}].apiVersion"),
                _required_string(owner.get("kind"), f"{label}.ownerReferences[{index}].kind"),
                _required_string(owner.get("name"), f"{label}.ownerReferences[{index}].name"),
                _required_string(owner.get("uid"), f"{label}.ownerReferences[{index}].uid"),
                int(owner["controller"]) if isinstance(owner.get("controller"), bool) else -1,
                int(owner["blockOwnerDeletion"])
                if isinstance(owner.get("blockOwnerDeletion"), bool)
                else -1,
            )
        )
    return tuple(sorted(normalized))


def _finalizers(record: dict[str, Any], label: str) -> tuple[str, ...]:
    values = _array(record.get("finalizers", []), f"{label}.finalizers")
    if not all(isinstance(value, str) and value for value in values):
        raise OwnerGraphError(f"{label}.finalizers must contain non-empty strings")
    if len(values) != len(set(values)):
        raise OwnerGraphError(f"{label}.finalizers contains duplicates")
    return tuple(sorted(values))


def _common_signature(record: dict[str, Any], label: str) -> tuple[Any, ...]:
    classification = _required_string(record.get("classification"), f"{label}.classification")
    if classification not in {"delete", "preserve", "unknown"}:
        raise OwnerGraphError(f"{label}.classification is unsupported: {classification!r}")
    return (
        _identity(record, label),
        _required_string(record.get("uid"), f"{label}.uid"),
        _required_string(record.get("resourceVersion"), f"{label}.resourceVersion"),
        classification,
        _owner_references(record, label),
        _finalizers(record, label),
    )


def _root_signature(record: dict[str, Any], label: str, *, live: bool) -> tuple[Any, ...]:
    if live:
        release = record.get("helmRelease")
        namespace = record.get("helmNamespace")
        managed_by = record.get("managedBy")
    else:
        release = record.get("release")
        namespace = record.get("releaseNamespace")
        managed_by = "Helm"
    return (
        _common_signature(record, label),
        _required_string(release, f"{label}.helmRelease"),
        _required_string(namespace, f"{label}.helmNamespace"),
        managed_by,
    )


def _closure_signature(record: dict[str, Any], label: str) -> tuple[Any, ...]:
    for field in ("helmRelease", "helmNamespace", "managedBy", "instance"):
        if not isinstance(record.get(field, ""), str):
            raise OwnerGraphError(f"{label}.{field} must be a string")
    return (
        _common_signature(record, label),
        record.get("helmRelease", ""),
        record.get("helmNamespace", ""),
        record.get("managedBy", ""),
        record.get("instance", ""),
    )


def _index(
    records: Iterable[Any], label: str
) -> tuple[dict[tuple[str, str, str, str], dict[str, Any]], dict[str, dict[str, Any]]]:
    by_identity: dict[tuple[str, str, str, str], dict[str, Any]] = {}
    by_uid: dict[str, dict[str, Any]] = {}
    for index, raw in enumerate(records):
        record = _object(raw, f"{label}[{index}]")
        identity = _identity(record, f"{label}[{index}]")
        uid = _required_string(record.get("uid"), f"{label}[{index}].uid")
        if identity in by_identity:
            raise OwnerGraphError(f"{label} contains duplicate identity {identity!r}")
        if uid in by_uid:
            raise OwnerGraphError(f"{label} contains duplicate UID {uid!r}")
        by_identity[identity] = record
        by_uid[uid] = record
    return by_identity, by_uid


def _descendant_uids(records: Iterable[dict[str, Any]], root_uids: set[str]) -> set[str]:
    closure = set(root_uids)
    changed = True
    materialized = list(records)
    while changed:
        changed = False
        for record in materialized:
            uid = record["uid"]
            if uid in closure:
                continue
            owners = record.get("ownerReferences", [])
            if any(isinstance(owner, dict) and owner.get("uid") in closure for owner in owners):
                closure.add(uid)
                changed = True
    return closure - root_uids


def validate_owner_graph(
    plan_document: dict[str, Any],
    live_document: list[Any],
    *,
    phases: set[str],
    allow_missing_descendants: bool = False,
) -> dict[str, int]:
    """Validate roots in ``phases`` and their complete transitive closure."""

    plan = _object(plan_document, "plan")
    if not phases:
        raise OwnerGraphError("at least one delete phase is required")
    allowed_phases = {"admission", "custom-runtime", "controller", "remaining"}
    if not phases <= allowed_phases:
        raise OwnerGraphError(f"unsupported delete phase: {sorted(phases - allowed_phases)!r}")

    all_roots = _array(plan.get("deleteObjects"), "plan.deleteObjects")
    expected_roots: list[dict[str, Any]] = []
    for index, raw in enumerate(all_roots):
        root = _object(raw, f"plan.deleteObjects[{index}]")
        phase = _required_string(root.get("phase"), f"plan.deleteObjects[{index}].phase")
        if phase not in allowed_phases:
            raise OwnerGraphError(f"plan contains unsupported delete phase {phase!r}")
        if phase in phases:
            expected_roots.append(root)

    sealed_closure = [
        _object(raw, f"plan.ownerReferenceClosure[{index}]")
        for index, raw in enumerate(_array(plan.get("ownerReferenceClosure"), "plan.ownerReferenceClosure"))
    ]
    live_records = [
        _object(raw, f"live[{index}]")
        for index, raw in enumerate(_array(live_document, "live"))
    ]
    live_by_identity, live_by_uid = _index(live_records, "live")
    sealed_by_identity, sealed_by_uid = _index(sealed_closure, "plan.ownerReferenceClosure")

    expected_root_uids: set[str] = set()
    for index, root in enumerate(expected_roots):
        label = f"selectedRoot[{index}]"
        identity = _identity(root, label)
        live_root = live_by_identity.get(identity)
        if live_root is None:
            raise OwnerGraphError(f"selected delete root disappeared or lost discoverable ownership: {identity!r}")
        if _root_signature(root, label, live=False) != _root_signature(live_root, f"liveRoot[{index}]", live=True):
            raise OwnerGraphError(f"selected delete root changed identity, version, graph, finalizers, or Helm ownership: {identity!r}")
        expected_root_uids.add(root["uid"])

    expected_descendant_uids = _descendant_uids(sealed_by_uid.values(), expected_root_uids)
    live_descendant_uids = _descendant_uids(live_by_uid.values(), expected_root_uids)
    expected_descendants = {
        _identity(sealed_by_uid[uid], f"sealedClosure[{uid}]"): sealed_by_uid[uid]
        for uid in expected_descendant_uids
    }
    live_descendants = {
        _identity(live_by_uid[uid], f"liveClosure[{uid}]"): live_by_uid[uid]
        for uid in live_descendant_uids
    }

    unexpected = sorted(set(live_descendants) - set(expected_descendants))
    if unexpected:
        raise OwnerGraphError(
            f"live ownerReference closure contains unsealed descendants: unexpected={unexpected!r}"
        )
    missing = sorted(set(expected_descendants) - set(live_descendants))
    if missing and not allow_missing_descendants:
        raise OwnerGraphError(
            f"live ownerReference closure is missing sealed descendants: missing={missing!r}"
        )
    for identity, expected in expected_descendants.items():
        expected_uid = expected["uid"]
        live_for_uid = live_by_uid.get(expected_uid)
        live_for_identity = live_by_identity.get(identity)
        if live_for_uid is None and live_for_identity is None and allow_missing_descendants:
            # A quiesced controller/foreground delete may have legitimately
            # removed a sealed dependant.  Absence is the only relaxed state.
            continue
        if live_for_uid is None or live_for_identity is None or live_for_uid is not live_for_identity:
            raise OwnerGraphError(
                f"sealed ownerReference descendant was replaced or changed identity: {identity!r}"
            )
        if expected_uid not in live_descendant_uids:
            raise OwnerGraphError(
                f"sealed ownerReference descendant still exists but its owner edge changed: {identity!r}"
            )
        live = live_for_uid
        if _closure_signature(expected, f"sealedClosure[{identity!r}]") != _closure_signature(
            live, f"liveClosure[{identity!r}]"
        ):
            raise OwnerGraphError(
                f"ownerReference descendant changed UID, version, graph, finalizers, classification, or ownership: {identity!r}"
            )

    return {"roots": len(expected_roots), "descendants": len(expected_descendants)}


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--plan", required=True, type=Path)
    parser.add_argument("--live", required=True, type=Path)
    parser.add_argument("--phase", action="append", required=True)
    parser.add_argument(
        "--allow-missing-descendants",
        action="store_true",
        help="allow sealed descendants to be absent after writer/controller quiescence",
    )
    args = parser.parse_args()
    try:
        plan = _object(json.loads(args.plan.read_text(encoding="utf-8")), "plan")
        live = _array(json.loads(args.live.read_text(encoding="utf-8")), "live")
        result = validate_owner_graph(
            plan,
            live,
            phases=set(args.phase),
            allow_missing_descendants=args.allow_missing_descendants,
        )
    except (OSError, json.JSONDecodeError, OwnerGraphError) as exc:
        print(f"live owner graph validation failed: {exc}", file=sys.stderr)
        return 1
    print(json.dumps(result, sort_keys=True, separators=(",", ":")))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
