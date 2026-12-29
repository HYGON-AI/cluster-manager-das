#!/usr/bin/env python3
"""Validate and render the Node Agent's canonical HCU configuration bundle.

The two files in ``config/`` are JSON documents (and therefore valid YAML) so
the module can validate and render them without downloading a YAML library.
This tool never reads a parent SaFE Go module.  Parent-chart checks are
optional and only run when their paths are supplied explicitly.
"""

from __future__ import annotations

import argparse
import hashlib
import importlib.util
import json
import os
import re
import sys
import tempfile
from pathlib import Path
from typing import Any


SCHEMA_VERSION = "primus-safe.node-agent.config/v1"
MONITOR_IDS = {
    *(f"{value:03d}" for value in range(1, 16)),
    *(f"{value:03d}" for value in range(101, 126)),
    *(f"{value:03d}" for value in range(201, 212)),
    *(f"{value:03d}" for value in range(301, 310)),
}
CRON_RE = re.compile(r"^@every\s+[1-9][0-9]*(?:ms|s|m|h)$")
KEY_RE = re.compile(r"^[a-z0-9][a-z0-9_]*$")
HELM_ENTRY_RE = re.compile(
    r"^\s{2}([a-z0-9_]+):\s+'(\{.*\})'\s*$", re.MULTILINE
)


class ConfigError(ValueError):
    """Raised when the canonical configuration is not safe to deploy."""


def validate_runtime_contract(module_root: Path) -> None:
    """Run the co-located script/runtime contract checker without PYTHONPATH assumptions."""

    validator_path = module_root / "hack" / "validate_script_runtime_contract.py"
    spec = importlib.util.spec_from_file_location(
        "primus_safe_script_runtime_contract", validator_path
    )
    if spec is None or spec.loader is None:
        raise ConfigError(f"cannot load runtime contract validator: {validator_path}")
    module = importlib.util.module_from_spec(spec)
    try:
        spec.loader.exec_module(module)
        module.validate(module_root)
    except (OSError, ValueError) as exc:
        raise ConfigError(f"script runtime contract invalid: {exc}") from exc


def canonical_bytes(value: Any) -> bytes:
    return json.dumps(
        value, ensure_ascii=True, sort_keys=True, separators=(",", ":")
    ).encode("utf-8")


def sha256(value: Any) -> str:
    return "sha256:" + hashlib.sha256(canonical_bytes(value)).hexdigest()


def load_json_yaml(path: Path) -> dict[str, Any]:
    try:
        value = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError) as exc:
        raise ConfigError(f"cannot read {path}: {exc}") from exc
    if not isinstance(value, dict):
        raise ConfigError(f"{path} must contain an object")
    return value


def validate_bundle(module_root: Path) -> tuple[dict[str, Any], dict[str, Any]]:
    monitors_doc = load_json_yaml(module_root / "config" / "monitors.yaml")
    policy_doc = load_json_yaml(module_root / "config" / "fault-policy.yaml")
    for label, doc in (("monitors", monitors_doc), ("fault policy", policy_doc)):
        if doc.get("schemaVersion") != SCHEMA_VERSION:
            raise ConfigError(f"{label}: unsupported schemaVersion")
        if not isinstance(doc.get("revision"), str):
            raise ConfigError(f"{label}: revision is required")
        if not isinstance(doc.get("scriptPolicyDigest"), str):
            raise ConfigError(f"{label}: scriptPolicyDigest is required")

    monitors = monitors_doc.get("monitors")
    policies = policy_doc.get("policies")
    if not isinstance(monitors, dict) or not isinstance(policies, dict):
        raise ConfigError("monitors and policies must be objects")
    if len(monitors) != 60 or len(policies) != 60:
        raise ConfigError(
            f"expected 60 monitors and policies, got {len(monitors)} and {len(policies)}"
        )

    monitor_ids: set[str] = set()
    policy_ids: set[str] = set()
    script_names: set[str] = set()
    for key, value in monitors.items():
        if not KEY_RE.fullmatch(key) or not isinstance(value, dict):
            raise ConfigError(f"invalid monitor entry: {key!r}")
        monitor_id = value.get("id")
        script = value.get("script")
        if monitor_id not in MONITOR_IDS:
            raise ConfigError(f"{key}: invalid monitor id {monitor_id!r}")
        if monitor_id in monitor_ids:
            raise ConfigError(f"duplicate monitor id: {monitor_id}")
        if not isinstance(script, str) or not script.endswith(f"_{monitor_id}.sh"):
            raise ConfigError(f"{key}: script name and id do not match")
        if script in script_names:
            raise ConfigError(f"duplicate script: {script}")
        if key != script.removesuffix(".sh"):
            raise ConfigError(f"{key}: logical name must match script filename")
        if value.get("toggle") not in {"on", "off"}:
            raise ConfigError(f"{key}: toggle must be on or off")
        if not CRON_RE.fullmatch(str(value.get("cronjob", ""))):
            raise ConfigError(f"{key}: invalid cronjob")
        if not isinstance(value.get("timeoutSecond"), int) or value["timeoutSecond"] <= 0:
            raise ConfigError(f"{key}: timeoutSecond must be positive")
        consecutive = value.get("consecutiveCount", 1)
        if not isinstance(consecutive, int) or consecutive <= 0:
            raise ConfigError(f"{key}: consecutiveCount must be positive")
        arguments = value.get("arguments", [])
        sensitivity = value.get("argumentSensitivity")
        if not isinstance(arguments, list) or not isinstance(sensitivity, list):
            raise ConfigError(f"{key}: arguments and argumentSensitivity must be arrays")
        if len(arguments) != len(sensitivity):
            raise ConfigError(f"{key}: every argument needs sensitivity metadata")
        if any(item not in {"public", "sensitive"} for item in sensitivity):
            raise ConfigError(f"{key}: invalid argumentSensitivity value")
        script_path = module_root / "pkg" / "monitors" / "scripts" / script
        if not script_path.is_file():
            raise ConfigError(f"{key}: missing script {script_path}")
        monitor_ids.add(monitor_id)
        script_names.add(script)

    for key, value in policies.items():
        if not KEY_RE.fullmatch(key) or not isinstance(value, dict):
            raise ConfigError(f"invalid policy entry: {key!r}")
        policy_id = value.get("id")
        if policy_id not in MONITOR_IDS:
            raise ConfigError(f"{key}: invalid policy id {policy_id!r}")
        if policy_id in policy_ids:
            raise ConfigError(f"duplicate policy id: {policy_id}")
        if value.get("toggle") not in {"on", "off"}:
            raise ConfigError(f"{key}: toggle must be on or off")
        if value.get("action", "") not in {"", "taint"}:
            raise ConfigError(f"{key}: action must be empty or taint")
        if key not in monitors or monitors[key]["id"] != policy_id:
            raise ConfigError(f"{key}: monitor/policy mapping differs")
        policy_ids.add(policy_id)

    if monitor_ids != MONITOR_IDS or policy_ids != MONITOR_IDS:
        raise ConfigError("configured IDs do not exactly cover the 60-ID HCU contract")

    expected_policy_digest = sha256(policies)
    expected_revision = sha256({"monitors": monitors, "policies": policies})
    for label, doc in (("monitors", monitors_doc), ("fault policy", policy_doc)):
        if doc["scriptPolicyDigest"] != expected_policy_digest:
            raise ConfigError(f"{label}: scriptPolicyDigest does not match content")
        if doc["revision"] != expected_revision:
            raise ConfigError(f"{label}: revision does not match content")
    return monitors_doc, policy_doc


def compact_json(value: Any) -> str:
    return json.dumps(value, ensure_ascii=True, sort_keys=True, separators=(",", ":"))


def render_monitor_data(monitors_doc: dict[str, Any]) -> str:
    lines = []
    for key, value in sorted(monitors_doc["monitors"].items()):
        lines.append(f"  {key}: '{compact_json(value)}'")
    return "\n".join(lines)


def render_policy_data(policy_doc: dict[str, Any]) -> str:
    lines = []
    for key, value in sorted(policy_doc["policies"].items()):
        lines.append(f"  {key}: '{compact_json(value)}'")
    return "\n".join(lines)


def atomic_write(path: Path, content: str) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    descriptor, temporary_name = tempfile.mkstemp(prefix=f".{path.name}.", dir=path.parent)
    try:
        with os.fdopen(descriptor, "w", encoding="utf-8", newline="\n") as stream:
            stream.write(content)
            if not content.endswith("\n"):
                stream.write("\n")
            stream.flush()
            os.fsync(stream.fileno())
        os.replace(temporary_name, path)
    finally:
        if os.path.exists(temporary_name):
            os.unlink(temporary_name)


def render_parent_fault_template(policy_doc: dict[str, Any]) -> str:
    digest = policy_doc["scriptPolicyDigest"]
    return f'''# Generated script-policy section: SaFE/node-agent/config/fault-policy.yaml
# Validate with SaFE/node-agent/hack/config_tool.py before packaging.
apiVersion: v1
kind: ConfigMap
metadata:
  name: primus-safe-fault
  namespace: {{{{ .Release.Namespace }}}}
  labels:
    app.kubernetes.io/managed-by: Helm
  annotations:
    meta.helm.sh/release-name: {{{{ .Release.Name }}}}
    meta.helm.sh/release-namespace: {{{{ .Release.Namespace }}}}
    primus-safe.hygon.com/script-policy-digest: "{digest}"
data:
{render_policy_data(policy_doc)}
  # Primus-SaFE extensions are intentionally outside scriptPolicyDigest.
  addon: '{{"id":"501","action":"taint","toggle":"on"}}'
  sticky_nodes: '{{"id":"502","action":"taint","toggle":"on"}}'
  NotReady: '{{"id":"NotReady","action":"taint","toggle":"on"}}'
  DiskPressure: '{{"id":"DiskPressure","action":"taint","toggle":"on"}}'
  MemoryPressure: '{{"id":"MemoryPressure","action":"taint","toggle":"on"}}'
  PIDPressure: '{{"id":"PIDPressure","action":"taint","toggle":"on"}}'
  NetworkUnavailable: '{{"id":"NetworkUnavailable","action":"taint","toggle":"on"}}'
'''


def parsed_script_entries(path: Path, require_script: bool) -> dict[str, Any]:
    try:
        text = path.read_text(encoding="utf-8")
    except OSError as exc:
        raise ConfigError(f"cannot read generated template {path}: {exc}") from exc
    result: dict[str, Any] = {}
    for key, raw in HELM_ENTRY_RE.findall(text):
        try:
            value = json.loads(raw)
        except json.JSONDecodeError as exc:
            raise ConfigError(f"{path}: invalid JSON for {key}: {exc}") from exc
        monitor_id = str(value.get("id", ""))
        if monitor_id in MONITOR_IDS and (not require_script or "script" in value):
            result[key] = value
    return result


def check_generated(
    monitors_doc: dict[str, Any],
    policy_doc: dict[str, Any],
    chart_config: Path | None,
    chart_policy: Path | None,
    parent_fault: Path | None,
) -> None:
    if chart_config is not None:
        if chart_config.name == "monitors.yaml":
            generated_doc = load_json_yaml(chart_config)
            actual = generated_doc.get("monitors")
        else:
            actual = parsed_script_entries(chart_config, require_script=True)
        if actual != monitors_doc["monitors"]:
            raise ConfigError(f"{chart_config}: generated monitor data has drifted")
    if chart_policy is not None:
        generated_policy_doc = load_json_yaml(chart_policy)
        if generated_policy_doc != policy_doc:
            raise ConfigError(f"{chart_policy}: generated policy document has drifted")
    if parent_fault is not None:
        actual = parsed_script_entries(parent_fault, require_script=False)
        if actual != policy_doc["policies"]:
            raise ConfigError(f"{parent_fault}: generated script policy has drifted")


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument(
        "--module-root", type=Path, default=Path(__file__).resolve().parents[1]
    )
    parser.add_argument("--check-chart-config", type=Path)
    parser.add_argument("--check-chart-policy", type=Path)
    parser.add_argument("--check-parent-fault", type=Path)
    parser.add_argument("--write-chart-catalog", type=Path)
    parser.add_argument("--write-chart-policy", type=Path)
    parser.add_argument("--write-parent-fault", type=Path)
    parser.add_argument(
        "--render", choices=("monitor-data", "policy-data", "digest", "revision")
    )
    args = parser.parse_args()
    try:
        module_root = args.module_root.resolve()
        monitors_doc, policy_doc = validate_bundle(module_root)
        validate_runtime_contract(module_root)
        check_generated(
            monitors_doc,
            policy_doc,
            args.check_chart_config,
            args.check_chart_policy,
            args.check_parent_fault,
        )
        if args.write_chart_catalog is not None:
            atomic_write(
                args.write_chart_catalog,
                json.dumps(monitors_doc, sort_keys=True, indent=2, ensure_ascii=False),
            )
        if args.write_chart_policy is not None:
            atomic_write(
                args.write_chart_policy,
                json.dumps(policy_doc, sort_keys=True, indent=2, ensure_ascii=False),
            )
        if args.write_parent_fault is not None:
            atomic_write(args.write_parent_fault, render_parent_fault_template(policy_doc))
    except ConfigError as exc:
        print(f"config validation failed: {exc}", file=sys.stderr)
        return 1

    if args.render == "monitor-data":
        print(render_monitor_data(monitors_doc))
    elif args.render == "policy-data":
        print(render_policy_data(policy_doc))
    elif args.render == "digest":
        print(policy_doc["scriptPolicyDigest"])
    elif args.render == "revision":
        print(policy_doc["revision"])
    else:
        print(
            "validated 60 HCU monitors; "
            f"revision={policy_doc['revision']} "
            f"scriptPolicyDigest={policy_doc['scriptPolicyDigest']}"
        )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
