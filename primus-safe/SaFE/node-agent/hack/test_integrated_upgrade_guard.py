#!/usr/bin/env python3

import importlib.util
import sys
import unittest
from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]
SPEC = importlib.util.spec_from_file_location("integrated_upgrade_guard", ROOT / "hack" / "integrated_upgrade_guard.py")
assert SPEC and SPEC.loader
GUARD = importlib.util.module_from_spec(SPEC)
sys.modules[SPEC.name] = GUARD
SPEC.loader.exec_module(GUARD)


def fixture():
    token = "token"
    uid = "cluster"
    receipt = {
        "schemaVersion": GUARD.SCHEMA, "phase": "ready", "attemptId": "attempt",
        "clusterUid": uid, "namespace": "ns", "policyDigest": "policy",
        "configRevision": "revision", "resourceName": "primus-safe-node-agent",
        "lockToken": token, "anchorName": "n1", "anchorUid": "node-uid-1",
        "quiescedDaemonSetUid": "ds-uid", "quiescedDaemonSetGeneration": "2",
        "targetNodes": ["n1", "n2"],
    }
    anchor = {
        "primus-safe.node-agent/anchor-mode": "integrated",
        "primus-safe.node-agent/anchor-lock-token": token,
        "primus-safe.node-agent/anchor-cluster-uid": uid,
        "primus-safe.node-agent/anchor-node-uid": "node-uid-1",
    }
    local = {
        "primus-safe.node-agent/mode": "integrated",
        "primus-safe.node-agent/lock-token": token,
        "primus-safe.node-agent/cluster-uid": uid,
    }
    nodes = {"items": [
        {"metadata": {"name": "n1", "uid": "node-uid-1", "annotations": anchor | local}},
        {"metadata": {"name": "n2", "uid": "node-uid-2", "annotations": local}},
    ]}
    journal = [
        {"attemptId": "attempt", "phase": "applied", "scope": "anchor", "node": "n1",
         "nodeUid": "node-uid-1", "result": "reused", "plannedAnnotations": anchor},
        {"attemptId": "attempt", "phase": "applied", "scope": "target", "node": "n1",
         "nodeUid": "node-uid-1", "result": "reused", "plannedAnnotations": local},
        {"attemptId": "attempt", "phase": "applied", "scope": "target", "node": "n2",
         "nodeUid": "node-uid-2", "result": "reused", "plannedAnnotations": local},
    ]
    return receipt, journal, nodes


class IntegratedUpgradeGuardTest(unittest.TestCase):
    def validate(self, receipt, journal, nodes, targets=("n1", "n2")):
        return GUARD.validate_staged_upgrade(
            receipt, journal, nodes, list(targets), cluster_uid="cluster", namespace="ns",
            policy_digest="policy", config_revision="revision", resource_name="primus-safe-node-agent",
        )

    def test_valid_prepare_receipt_allows_resume(self):
        receipt, journal, nodes = fixture()
        self.assertEqual("ds-uid", self.validate(receipt, journal, nodes)["daemonSetUid"])
        receipt["phase"] = "intent"
        with self.assertRaises(GUARD.UpgradeError):
            self.validate(receipt, journal, nodes)
        self.assertEqual("ds-uid", GUARD.validate_staged_upgrade(
            receipt, journal, nodes, ["n1", "n2"], cluster_uid="cluster",
            namespace="ns", policy_digest="policy", config_revision="revision",
            resource_name="primus-safe-node-agent", allowed_phases={"intent", "ready"},
        )["daemonSetUid"])

    def test_first_install_cannot_invent_or_reuse_partial_proof(self):
        receipt, journal, nodes = fixture()
        with self.assertRaises(GUARD.UpgradeError):
            self.validate(receipt, journal[:-1], nodes)
        receipt["phase"] = "consumed"
        with self.assertRaises(GUARD.UpgradeError):
            self.validate(receipt, journal, nodes)

    def test_target_or_fence_drift_fails_closed(self):
        receipt, journal, nodes = fixture()
        with self.assertRaises(GUARD.UpgradeError):
            self.validate(receipt, journal, nodes, targets=("n1",))
        nodes["items"][1]["metadata"]["annotations"]["primus-safe.node-agent/lock-token"] = "other"
        with self.assertRaises(GUARD.UpgradeError):
            self.validate(receipt, journal, nodes)

    def test_revision_change_requires_valid_integrated_transition(self):
        receipt, journal, nodes = fixture()
        with self.assertRaises(GUARD.UpgradeError):
            GUARD.validate_staged_upgrade(
                receipt, journal, nodes, ["n1", "n2"], cluster_uid="cluster",
                namespace="ns", policy_digest="policy", config_revision="revision",
                resource_name="primus-safe-node-agent", installed_revision="old",
                new_monitors_doc={}, new_policy_doc={},
            )
        old_monitors = {"revision": "old", "monitors": {"gpu": {"id": "001", "script": "gpu_001.sh", "toggle": "on"}}}
        old_policy = {"revision": "old", "policies": {"gpu": {"id": "001", "toggle": "on", "action": "taint"}}}
        new_monitors = {"revision": "revision", "monitors": old_monitors["monitors"]}
        new_policy = {"revision": "revision", "policies": {"gpu": {"id": "001", "toggle": "on"}}}
        receipt["configTransition"] = {
            "schemaVersion": "primus-safe.node-agent.config-transition/v1",
            "phase": "applied", "transitionId": "tx", "clusterUid": "cluster",
            "confirmedClusterUid": "cluster", "namespace": "ns",
            "resourceName": "primus-safe-node-agent", "oldRevision": "old",
            "newRevision": "revision", "destructiveIds": [],
            "oldMonitors": old_monitors, "oldPolicy": old_policy,
            "newMonitors": new_monitors, "newPolicy": new_policy,
        }
        result = GUARD.validate_staged_upgrade(
            receipt, journal, nodes, ["n1", "n2"], cluster_uid="cluster",
            namespace="ns", policy_digest="policy", config_revision="revision",
            resource_name="primus-safe-node-agent", installed_revision="old",
            new_monitors_doc=new_monitors, new_policy_doc=new_policy,
        )
        self.assertEqual("tx", result["configTransition"]["transitionId"])


if __name__ == "__main__":
    unittest.main()
