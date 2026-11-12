#!/usr/bin/env python3
"""Read the supported Primus-SaFE Fault APIs without weakening ownership checks."""

import json
import subprocess
import sys


FAULT_RESOURCES = {
    "hygon.com/v1": "faults.hygon.com",
    "amd.com/v1": "faults.amd.com",
}


def _kubectl(*args):
    return subprocess.check_output(["kubectl", *args], text=True, timeout=45)


def collect_faults():
    items = []
    for version, resource in FAULT_RESOURCES.items():
        name = _kubectl("get", "crd", resource, "--ignore-not-found",
                        "--request-timeout=15s", "-o", "name").strip()
        if not name:
            continue
        if name != f"customresourcedefinition.apiextensions.k8s.io/{resource}":
            raise ValueError(f"unexpected CRD result for {resource}: {name!r}")
        document = json.loads(_kubectl("get", resource, "--request-timeout=30s", "-o", "json"))
        found = document.get("items") if isinstance(document, dict) else None
        if not isinstance(found, list) or any(
            not isinstance(item, dict) or item.get("apiVersion") != version
            or item.get("kind") != "Fault" for item in found
        ):
            raise ValueError(f"unexpected Fault list returned for {resource}")
        items.extend(found)
    return {"apiVersion": "v1", "kind": "List", "items": items}


if __name__ == "__main__":
    try:
        print(json.dumps(collect_faults(), separators=(",", ":")))
    except (ValueError, OSError, subprocess.SubprocessError) as exc:
        print(f"Cannot inventory Primus-SaFE Fault objects: {exc}", file=sys.stderr)
        sys.exit(1)
