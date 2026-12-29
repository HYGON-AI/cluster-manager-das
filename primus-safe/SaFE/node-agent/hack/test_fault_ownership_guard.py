#!/usr/bin/env python3

import importlib.util
import sys
import unittest
import json
from unittest.mock import patch

from fault_api import collect_faults
from pathlib import Path


MODULE_ROOT = Path(__file__).resolve().parents[1]
SPEC = importlib.util.spec_from_file_location(
    "fault_ownership_guard", MODULE_ROOT / "hack" / "fault_ownership_guard.py"
)
assert SPEC and SPEC.loader
GUARD = importlib.util.module_from_spec(SPEC)
sys.modules[SPEC.name] = GUARD
SPEC.loader.exec_module(GUARD)


def node(admin="admin-1", monitor="001", reason="PrimusNodeAgentCheckFailed"):
    return {
        "metadata": {"name": "k8s-1", "labels": {"primus-safe.node.id": admin}},
        "status": {"conditions": [{
            "type": f"primus-safe.{monitor}", "status": "True", "reason": reason,
        }]},
    }


def fault(monitor="001", admin="admin-1", action="taint"):
    return {
        "apiVersion": "amd.com/v1", "kind": "Fault",
        "metadata": {
            "name": f"{admin}-{monitor}", "uid": "fault-uid",
            "labels": {"primus-safe.node.id": admin, "primus-safe.cluster.id": "validation"},
        },
        "spec": {
            "monitorId": monitor, "action": action,
            "node": {"adminName": admin, "clusterName": "validation"},
        },
    }


POLICY = {"001": {"id": "001", "toggle": "on", "action": "taint"}}


class FaultOwnershipGuardTest(unittest.TestCase):
    def classify(self, item, *, mode="migration", nodes=None):
        return GUARD.classify_faults(
            {"items": nodes or [node()]}, {"items": [item]}, POLICY,
            mode=mode, condition_reason="PrimusNodeAgentCheckFailed",
        )

    def test_exact_owned_fault_is_selected(self):
        self.assertEqual(1, len(self.classify(fault())["owned"]))

    def test_current_fault_group_is_selected_with_exact_identity(self):
        item = fault()
        item["apiVersion"] = "hygon.com/v1"
        result = self.classify(item)
        self.assertEqual("faults.hygon.com", result["owned"][0]["resource"])
        self.assertEqual("hygon.com/v1", result["owned"][0]["apiVersion"])

    def test_inventory_queries_only_installed_primus_fault_groups(self):
        item = fault()
        item["apiVersion"] = "hygon.com/v1"
        with patch("fault_api._kubectl", side_effect=[
            "customresourcedefinition.apiextensions.k8s.io/faults.hygon.com",
            json.dumps({"items": [item]}),
            "",
        ]) as command:
            self.assertEqual([item], collect_faults()["items"])
        self.assertEqual(("get", "faults.hygon.com"), command.call_args_list[1].args[:2])
        self.assertEqual(3, command.call_count)

    def test_inventory_rejects_wrong_fault_group_in_response(self):
        with patch("fault_api._kubectl", side_effect=[
            "customresourcedefinition.apiextensions.k8s.io/faults.hygon.com",
            json.dumps({"items": [fault()]}),
        ]):
            with self.assertRaisesRegex(ValueError, "unexpected Fault list"):
                collect_faults()

    def test_same_kind_other_api_group_is_ignored(self):
        item = fault()
        item["apiVersion"] = "other.example/v1"
        result = self.classify(item)
        self.assertEqual(1, len(result["ignored"]))
        self.assertFalse(result["owned"])

    def test_parent_non_agent_fault_is_ignored(self):
        self.assertEqual(1, len(self.classify(fault("501"))["ignored"]))

    def test_candidate_without_owned_labels_is_ambiguous(self):
        item = fault()
        del item["metadata"]["labels"]["primus-safe.node.id"]
        self.assertEqual(1, len(self.classify(item)["ambiguous"]))

    def test_integrated_requires_current_id_reason_and_action(self):
        accepted = self.classify(fault(), mode="integrated-upgrade")
        self.assertEqual(1, len(accepted["owned"]))
        rejected = self.classify(fault(action=""), mode="integrated-upgrade")
        self.assertEqual("fault-action-does-not-match-policy", rejected["ambiguous"][0]["reason"])
        preparing = self.classify(fault(action=""), mode="integrated-prepare")
        self.assertEqual(1, len(preparing["owned"]))
        wrong_reason = self.classify(
            fault(), mode="integrated-upgrade", nodes=[node(reason="OldAgent")]
        )
        self.assertEqual("condition-reason-is-not-compatible", wrong_reason["ambiguous"][0]["reason"])

    def test_exact_legacy_id_is_migration_only(self):
        legacy = fault("407", action="")
        migrated = self.classify(legacy, nodes=[node(monitor="407")])
        self.assertEqual(1, len(migrated["owned"]))
        integrated = self.classify(
            legacy, mode="integrated-upgrade", nodes=[node(monitor="407")]
        )
        self.assertEqual("legacy-monitor-id", integrated["ambiguous"][0]["reason"])


if __name__ == "__main__":
    unittest.main()
