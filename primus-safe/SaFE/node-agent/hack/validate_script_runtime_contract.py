#!/usr/bin/env python3
"""Validate the 60-script runtime/namespace/command-source contract.

The catalog is intentionally data, not inferred documentation. This checker
ties every row to the canonical monitor config and to observable shell syntax,
and locks the vendor-tool and net-only namespace boundaries that are easy to
break during script maintenance.
"""

from __future__ import annotations

import argparse
import json
import re
import sys
from pathlib import Path
from typing import Any


SCHEMA = "primus-safe.node-agent.script-runtime/v1"
MISSING_DEFAULT = "exit2-execution-error-log-only-preserve-existing-condition-and-taint"
ALLOWED_SOURCES = {"image", "host", "vendor-host"}
ALLOWED_NAMESPACES = {"mount", "pid", "net", "uts", "ipc"}

HY_SMI_SCRIPTS = {
    "gpu_hy_smi_001.sh",
    "gpu_bad_pages_002.sh",
    "gpu_version_003.sh",
    "gpu_topology_005.sh",
    "gpu_card_count_006.sh",
    "gpu_ras_007.sh",
    "gpu_temperature_009.sh",
    "gpu_healthcheck_011.sh",
    "gpu_hsl_status_012.sh",
    "gpu_pcie_replay_013.sh",
    "gpu_firmware_consistency_014.sh",
}
SHCACLI_SCRIPTS = {
    "net_shca_device_status_119.sh",
    "net_shca_temperature_121.sh",
    "net_shca_ber_122.sh",
    "net_shca_performance_123.sh",
    "net_shca_counters_124.sh",
}
NET_ONLY_SCRIPTS = {
    "net_dcb_pfc_109.sh",
    "net_shca_pcie_120.sh",
}
NET_ONLY_IMAGE_SCRIPTS = {
    "net_shca_pcie_120.sh",
}
CONTAINER_NVME_SCRIPTS = {
    "disk_nvme_count_301.sh",
    "disk_nvme_health_302.sh",
}

IMAGE_PROVIDER_PACKAGES = {
    "nsenter": "util-linux",
    "timeout": "coreutils",
    "awk": "gawk",
    "ethtool": "ethtool",
    "ibv_devinfo": "ibverbs-utils",
    "ibportstate": "infiniband-diags",
    "readlink": "coreutils",
    "lspci": "pciutils",
    "grep": "grep",
    "sed": "sed",
    "hostname": "hostname",
    "df": "coreutils",
    "nvme": "nvme-cli",
    "python3": "python3",
}

REEXEC = re.compile(
    r"PRIMUS_SAFE_HOST_CONTEXT=1\s+nsenter\s+--target\s+1\s+"
    r"(?P<options>.*?)\s+--\s+/bin/bash\s+-s"
)


class ContractError(ValueError):
    pass


def load_object(path: Path) -> dict[str, Any]:
    try:
        value = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError) as exc:
        raise ContractError(f"cannot read {path}: {exc}") from exc
    if not isinstance(value, dict):
        raise ContractError(f"{path} must contain a JSON object")
    return value


def command_present(text: str, command: str) -> bool:
    pattern = rf"(?<![A-Za-z0-9_.-]){re.escape(command)}(?![A-Za-z0-9_.-])"
    return re.search(pattern, text) is not None


def detected_execution(text: str) -> tuple[str, set[str]]:
    match = REEXEC.search(text)
    if match is None:
        return "container", set()
    namespaces = {
        token.removeprefix("--")
        for token in match.group("options").split()
        if token.startswith("--")
    }
    unknown = namespaces - ALLOWED_NAMESPACES
    if unknown:
        raise ContractError(f"unrecognized nsenter namespace option(s): {sorted(unknown)}")
    return "host", namespaces


def command_groups(entry: dict[str, Any]) -> list[dict[str, Any]]:
    groups = entry.get("keyCommands")
    if not isinstance(groups, list):
        raise ContractError(f"{entry.get('file')}: keyCommands must be an array")
    return groups


def catalog_commands(entry: dict[str, Any]) -> dict[str, str]:
    result: dict[str, str] = {}
    for group in command_groups(entry):
        source = group.get("source")
        names = group.get("names")
        if source not in ALLOWED_SOURCES or not isinstance(names, list) or not names:
            raise ContractError(f"{entry.get('file')}: invalid command group {group!r}")
        for name in names:
            if not isinstance(name, str) or not name:
                raise ContractError(f"{entry.get('file')}: invalid command name")
            if name in result:
                raise ContractError(f"{entry.get('file')}: command {name} is listed twice")
            result[name] = source
    return result


def validate(module_root: Path) -> tuple[int, int, int]:
    config_path = module_root / "config" / "monitors.yaml"
    catalog_path = module_root / "docs" / "script-runtime-contract.json"
    scripts_dir = module_root / "pkg" / "monitors" / "scripts"
    runtime_packages_path = module_root / "installer" / "runtime-packages.txt"
    config = load_object(config_path)
    catalog = load_object(catalog_path)

    if catalog.get("schemaVersion") != SCHEMA:
        raise ContractError(f"unsupported catalog schema: {catalog.get('schemaVersion')!r}")
    if catalog.get("missingCommandSemantics") != MISSING_DEFAULT:
        raise ContractError("global missing-command semantics drifted")
    if set(catalog.get("sourceKinds", [])) != ALLOWED_SOURCES:
        raise ContractError("sourceKinds must be exactly image/host/vendor-host")

    monitor_values = config.get("monitors")
    if not isinstance(monitor_values, dict) or len(monitor_values) != 60:
        raise ContractError("canonical monitors.yaml must contain exactly 60 monitors")
    expected = {
        value["script"]: str(value["id"])
        for value in monitor_values.values()
        if isinstance(value, dict) and "script" in value and "id" in value
    }
    if len(expected) != 60:
        raise ContractError("canonical config has duplicate or malformed script mappings")

    entries = catalog.get("scripts")
    if not isinstance(entries, list) or len(entries) != 60:
        raise ContractError("runtime catalog must contain exactly 60 script rows")
    actual: dict[str, str] = {}
    entry_by_file: dict[str, dict[str, Any]] = {}
    execution_by_file: dict[str, tuple[str, set[str]]] = {}
    for entry in entries:
        if not isinstance(entry, dict):
            raise ContractError("every script catalog row must be an object")
        file_name, monitor_id = entry.get("file"), entry.get("id")
        if not isinstance(file_name, str) or not isinstance(monitor_id, str):
            raise ContractError(f"invalid file/id row: {entry!r}")
        if file_name in actual or monitor_id in actual.values():
            raise ContractError(f"duplicate runtime row: {file_name}/{monitor_id}")
        actual[file_name] = monitor_id
        entry_by_file[file_name] = entry
    if actual != expected:
        missing = sorted(set(expected.items()) - set(actual.items()))
        extra = sorted(set(actual.items()) - set(expected.items()))
        raise ContractError(f"catalog/config mapping differs; missing={missing}, extra={extra}")

    for file_name, monitor_id in sorted(actual.items(), key=lambda item: item[1]):
        entry = entry_by_file[file_name]
        path = scripts_dir / file_name
        if not path.is_file():
            raise ContractError(f"{file_name}: script is missing")
        text = path.read_text(encoding="utf-8")
        if file_name == "sys_run_nhc_211.sh":
            if "../nhc_result.py" not in text:
                raise ContractError("NHC monitor must delegate to nhc_result.py")
            helper = (module_root / "pkg/monitors/nhc_result.py").read_text(encoding="utf-8")
            text += "\n" + helper
            namespaces = {"mount": "mnt", "uts": "uts", "ipc": "ipc", "net": "net"}
            detected_namespaces = {
                name for name, path in namespaces.items()
                if f'"--{name}=/host/proc/1/ns/{path}"' in helper
            }
            if '"/usr/bin/nsenter"' not in helper or '"--root=/host/proc/1/root"' not in helper:
                raise ContractError("NHC must execute in the host root through nsenter")
            detected_context = "host"
        else:
            detected_context, detected_namespaces = detected_execution(text)
        execution = entry.get("execution")
        if not isinstance(execution, dict):
            raise ContractError(f"{file_name}: execution must be an object")
        declared_context = execution.get("context")
        declared_namespaces = execution.get("namespaces")
        if declared_context not in {"container", "host"} or not isinstance(declared_namespaces, list):
            raise ContractError(f"{file_name}: invalid execution contract")
        if len(declared_namespaces) != len(set(declared_namespaces)) or not set(declared_namespaces) <= ALLOWED_NAMESPACES:
            raise ContractError(f"{file_name}: duplicate/invalid namespaces")
        if (declared_context, set(declared_namespaces)) != (detected_context, detected_namespaces):
            raise ContractError(
                f"{file_name}: execution drift; catalog={declared_context}/{declared_namespaces}, "
                f"script={detected_context}/{sorted(detected_namespaces)}"
            )
        execution_by_file[file_name] = (detected_context, detected_namespaces)

        if not isinstance(entry.get("missingSemantics"), str) or not entry["missingSemantics"]:
            raise ContractError(f"{file_name}: missingSemantics is required")
        commands = catalog_commands(entry)
        for group in command_groups(entry):
            effective_namespaces = set(group.get("executionNamespaces", declared_namespaces))
            if not effective_namespaces <= ALLOWED_NAMESPACES:
                raise ContractError(f"{file_name}: invalid command namespace override")
            if group["source"] in {"host", "vendor-host"} and "mount" not in effective_namespaces:
                raise ContractError(
                    f"{file_name}: {group['source']} command lacks a mount-namespace boundary: {group['names']}"
                )
            for command in group["names"]:
                if not command_present(text, command):
                    raise ContractError(f"{file_name}: catalog command {command!r} is absent from script text")
        interfaces = entry.get("hostInterfaces", [])
        if not isinstance(interfaces, list) or any(not isinstance(value, str) for value in interfaces):
            raise ContractError(f"{file_name}: hostInterfaces must be an array of strings")
        for interface in interfaces:
            if interface not in text:
                raise ContractError(f"{file_name}: catalog interface {interface!r} is absent from script")
        if not commands and not interfaces:
            raise ContractError(f"{file_name}: catalog must name a command or host interface")

    hy_catalog = {
        file_name
        for file_name, entry in entry_by_file.items()
        if catalog_commands(entry).get("hy-smi") == "vendor-host"
    }
    if hy_catalog != HY_SMI_SCRIPTS:
        raise ContractError(f"hy-smi catalog set drifted: {sorted(hy_catalog)}")
    for file_name in HY_SMI_SCRIPTS:
        text = (scripts_dir / file_name).read_text(encoding="utf-8")
        if "/usr/local/hyhal/bin/hy-smi" not in text or "/opt/dtk-*/.hyhal/bin/hy-smi" not in text:
            raise ContractError(f"{file_name}: remote-proven hy-smi discovery paths are incomplete")
        if execution_by_file[file_name] != ("host", {"mount"}):
            raise ContractError(f"{file_name}: hy-smi must execute in the host mount namespace")

    detected_shcacli = {
        path.name
        for path in scripts_dir.glob("*.sh")
        if re.search(r"(?m)^\s*require_command\s+shcacli\b", path.read_text(encoding="utf-8"))
    }
    if detected_shcacli != SHCACLI_SCRIPTS:
        raise ContractError(f"actual shcacli script set drifted: {sorted(detected_shcacli)}")
    for file_name in SHCACLI_SCRIPTS:
        if catalog_commands(entry_by_file[file_name]).get("shcacli") != "vendor-host":
            raise ContractError(f"{file_name}: shcacli must be cataloged as vendor-host")
        if execution_by_file[file_name] != ("host", {"mount", "net"}):
            raise ContractError(f"{file_name}: shcacli must execute in host mount+net namespaces")

    mlnx = "net_mlnx_qos_108.sh"
    if catalog_commands(entry_by_file[mlnx]).get("mlnx_qos") != "vendor-host":
        raise ContractError("net_mlnx_qos_108.sh must catalog mlnx_qos as vendor-host")
    if execution_by_file[mlnx] != ("host", {"mount", "net"}):
        raise ContractError("net_mlnx_qos_108.sh must enter host mount+net namespaces")

    detected_net_only = {
        file_name
        for file_name, (_, namespaces) in execution_by_file.items()
        if namespaces == {"net"}
    }
    if detected_net_only != NET_ONLY_SCRIPTS:
        raise ContractError(f"net-only script set drifted: {sorted(detected_net_only)}")
    packages = {
        line.strip()
        for line in runtime_packages_path.read_text(encoding="utf-8").splitlines()
        if line.strip() and not line.lstrip().startswith("#")
    }
    for file_name in NET_ONLY_IMAGE_SCRIPTS:
        commands = catalog_commands(entry_by_file[file_name])
        if any(source != "image" for source in commands.values()):
            raise ContractError(f"{file_name}: net-only commands must come from the image")
        for command in commands:
            provider = IMAGE_PROVIDER_PACKAGES.get(command)
            if provider is None or provider not in packages:
                raise ContractError(f"{file_name}: image command {command} has no locked runtime package")
    for file_name in CONTAINER_NVME_SCRIPTS:
        if execution_by_file[file_name] != ("container", set()):
            raise ContractError(f"{file_name}: nvme checks must execute in the container namespace")
        commands = catalog_commands(entry_by_file[file_name])
        if commands != {"nvme": "image", "python3": "image"}:
            raise ContractError(f"{file_name}: nvme/python3 must come from the image")
    for file_name, entry in entry_by_file.items():
        for command, source in catalog_commands(entry).items():
            if source != "image":
                continue
            provider = IMAGE_PROVIDER_PACKAGES.get(command)
            if provider is None or provider not in packages:
                raise ContractError(f"{file_name}: image command {command} has no locked runtime package")

    filesystem = "disk_filesystem_usage_304.sh"
    if execution_by_file[filesystem] != ("host", {"mount"}):
        raise ContractError("disk_filesystem_usage_304.sh must inspect the host mount namespace")
    filesystem_commands = catalog_commands(entry_by_file[filesystem])
    if filesystem_commands.get("df") != "host" or filesystem_commands.get("awk") != "host":
        raise ContractError("disk_filesystem_usage_304.sh must resolve df/awk after entering the host mount namespace")
    dcb_entry = entry_by_file["net_dcb_pfc_109.sh"]
    for group in command_groups(dcb_entry):
        if "dcb" in group["names"]:
            if group["source"] != "host" or set(group.get("executionNamespaces", [])) != {"mount", "net"}:
                raise ContractError("net_dcb_pfc_109.sh must run host dcb through explicit mount+net nsenter")

    baseline = catalog.get("remoteBaseline")
    if not isinstance(baseline, dict) or baseline.get("host") != "m09r2n10" or baseline.get("mode") != "read-only":
        raise ContractError("remote baseline identity/mode drifted")
    if set(baseline.get("absent", [])) != {"mlnx_qos", "nvme"}:
        raise ContractError("remote missing-command baseline drifted")
    present = baseline.get("present", {})
    if present.get("shcacli") != ["/usr/sbin/shcacli"]:
        raise ContractError("remote shcacli path baseline drifted")
    if not {"/usr/local/hyhal/bin/hy-smi", "/opt/dtk-*/.hyhal/bin/hy-smi"} <= set(present.get("hy-smi", [])):
        raise ContractError("remote hy-smi path baseline drifted")

    return len(entries), len(HY_SMI_SCRIPTS), len(SHCACLI_SCRIPTS)


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--module-root", type=Path, default=Path(__file__).resolve().parents[1])
    args = parser.parse_args()
    try:
        script_count, hy_count, shca_count = validate(args.module_root.resolve())
    except ContractError as exc:
        print(f"script runtime contract invalid: {exc}", file=sys.stderr)
        return 1
    print(
        f"validated runtime contract for {script_count} scripts; "
        f"hy-smi={hy_count}, actual-shcacli={shca_count}, net-only={len(NET_ONLY_SCRIPTS)}"
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
