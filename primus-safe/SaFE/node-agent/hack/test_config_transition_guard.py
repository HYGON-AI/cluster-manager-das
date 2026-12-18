#!/usr/bin/env python3

import importlib.util
import json
import sys
import tempfile
import unittest
from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]
SPEC = importlib.util.spec_from_file_location("config_transition_guard", ROOT / "hack" / "config_transition_guard.py")
assert SPEC and SPEC.loader
GUARD = importlib.util.module_from_spec(SPEC)
sys.modules[SPEC.name] = GUARD
SPEC.loader.exec_module(GUARD)


def bundle(action="taint", script="gpu_001.sh", revision="old"):
    monitors = {"revision": revision, "monitors": {"gpu": {"id": "001", "script": script, "toggle": "on"}}}
    policy = {"revision": revision, "policies": {"gpu": {"id": "001", "toggle": "on", "action": action}}}
    return monitors, policy


class ConfigTransitionGuardTest(unittest.TestCase):
    def test_action_or_script_change_is_destructive(self):
        om, op = bundle()
        nm, np = bundle(action="", script="other_001.sh", revision="new")
        self.assertEqual(["001"], GUARD.destructive_ids(om, op, nm, np))

    def test_integrated_action_only_change_is_parent_owned(self):
        om, op = bundle()
        nm, np = bundle(action="", revision="new")
        self.assertEqual([], GUARD.destructive_ids(
            om, op, nm, np, deployment_mode="integrated"
        ))
        receipt = {
            "schemaVersion": GUARD.RECEIPT_SCHEMA, "phase": "applied",
            "transitionId": "transition-1", "clusterUid": "uid",
            "confirmedClusterUid": "uid", "namespace": "ns",
            "resourceName": "primus-safe-node-agent", "oldRevision": "old",
            "newRevision": "new", "destructiveIds": [],
            "oldMonitors": om, "oldPolicy": op,
            "newMonitors": nm, "newPolicy": np,
        }
        self.assertEqual([], GUARD.validate_receipt(
            receipt, cluster_uid="uid", namespace="ns",
            new_monitors_doc=nm, new_policy_doc=np,
            deployment_mode="integrated",
        ))
        envelope = {"phase": "ready", "configTransition": receipt}
        self.assertEqual("transition-1", GUARD.validate_integrated_envelope(
            envelope, cluster_uid="uid", namespace="ns",
            new_monitors_doc=nm, new_policy_doc=np,
        )["transitionId"])

    def test_receipt_recomputes_classification(self):
        om, op = bundle()
        nm, np = bundle(action="", revision="new")
        receipt = {
            "schemaVersion": GUARD.RECEIPT_SCHEMA, "phase": "applied",
            "transitionId": "transition-1",
            "clusterUid": "uid", "confirmedClusterUid": "uid", "namespace": "ns",
            "resourceName": "primus-safe-node-agent", "newRevision": "new",
            "oldRevision": "old",
            "oldMonitors": om, "oldPolicy": op, "newMonitors": nm, "newPolicy": np,
            "destructiveIds": ["001"],
        }
        self.assertEqual(["001"], GUARD.validate_receipt(
            receipt, cluster_uid="uid", namespace="ns",
            new_monitors_doc=nm, new_policy_doc=np,
        ))
        receipt["destructiveIds"] = []
        with self.assertRaises(GUARD.TransitionError):
            GUARD.validate_receipt(receipt, cluster_uid="uid", namespace="ns", new_monitors_doc=nm, new_policy_doc=np)

    def test_stale_state_requires_receipt_and_destructive_state_must_be_reset(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            fsm_dir = root / "node-1" / "fsm"
            fsm_dir.mkdir(parents=True)
            path = fsm_dir / "001.json"
            path.write_text(json.dumps({
                "schemaVersion": 1, "monitorId": "001", "generation": "old",
                "active": False, "streak": 0,
            }), encoding="utf-8")
            with self.assertRaises(GUARD.TransitionError):
                GUARD.inspect_state(root, ["node-1"], revision="new", configured_ids={"001"}, destructive=set(), receipt_valid=False)
            allowed = GUARD.inspect_state(root, ["node-1"], revision="new", configured_ids={"001"}, destructive=set(), receipt_valid=True)
            self.assertEqual(1, len(allowed["staleAcceptedByReceipt"]))
            with self.assertRaises(GUARD.TransitionError):
                GUARD.inspect_state(root, ["node-1"], revision="new", configured_ids={"001"}, destructive={"001"}, receipt_valid=True)

    def test_all_state_directory_scan_catches_node_outside_target_set(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            fsm_dir = root / "node-left-selector" / "fsm"
            fsm_dir.mkdir(parents=True)
            (fsm_dir / "001.json").write_text(json.dumps({
                "schemaVersion": 1, "monitorId": "001", "generation": "old",
                "active": False, "streak": 0,
            }), encoding="utf-8")
            with self.assertRaises(GUARD.TransitionError):
                GUARD.inspect_state(
                    root, [], revision="new", configured_ids={"001"},
                    destructive=set(), receipt_valid=False,
                    include_all_state_dirs=True,
                )

    def test_pending_observation_blocks_and_lists_current_and_successor(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            pending = root / "node-pending" / "pending-observation"
            pending.mkdir(parents=True)
            (pending / "001.json").write_text(json.dumps({
                "current": {"monitorId": "001", "intentId": "current-intent", "generation": "new"},
                "successor": {"monitorId": "001", "intentId": "successor-intent", "generation": "next"},
            }), encoding="utf-8")
            with self.assertRaisesRegex(GUARD.TransitionError, "pending-observation") as caught:
                GUARD.inspect_state(
                    root, [], revision="new", configured_ids={"001"},
                    destructive=set(), receipt_valid=True,
                    include_all_state_dirs=True,
                )
            message = str(caught.exception)
            self.assertIn("node-pending", message)
            self.assertIn("current-intent", message)
            self.assertIn("successor-intent", message)
            self.assertIn('"slot":"current"', message)
            self.assertIn('"slot":"successor"', message)

    def test_legacy_top_level_pending_observation_also_blocks(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            pending = root / "node-legacy" / "pending-observation"
            pending.mkdir(parents=True)
            (pending / "002.json").write_text(json.dumps({
                "monitorId": "002", "intentId": "legacy-intent", "generation": "old",
            }), encoding="utf-8")
            with self.assertRaisesRegex(GUARD.TransitionError, "pending-observation") as caught:
                GUARD.inspect_state(
                    root, [], revision="new", configured_ids={"002"},
                    destructive=set(), receipt_valid=True,
                    include_all_state_dirs=True,
                )
            self.assertIn("legacy-intent", str(caught.exception))
            self.assertIn('"slot":"record"', str(caught.exception))


if __name__ == "__main__":
    unittest.main()
