#!/usr/bin/env python3

import importlib.util
import unittest
from pathlib import Path


MODULE_PATH = Path(__file__).with_name("cleanup_state_guard.py")
SPEC = importlib.util.spec_from_file_location("cleanup_state_guard", MODULE_PATH)
GUARD = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
SPEC.loader.exec_module(GUARD)


def valid_payload(*, phase=None):
    return {
        "anchors": [
            {
                "name": "node-a",
                "uid": "node-a-uid",
                "mode": "standalone",
                "token": "lock-token",
                "clusterUid": "cluster-uid",
                "anchorNodeUid": "node-a-uid",
                "phase": phase,
            }
        ],
        "localFences": [
            {
                "name": "node-b",
                "uid": "node-b-uid",
                "mode": "standalone",
                "token": "lock-token",
                "clusterUid": "cluster-uid",
            },
            {
                "name": "node-a",
                "uid": "node-a-uid",
                "mode": "standalone",
                "token": "lock-token",
                "clusterUid": "cluster-uid",
            },
        ],
        "resourceManagers": {"deployments": [], "replicaSets": [], "pods": []},
        "faults": {"owned": [], "ambiguous": [], "ignored": []},
    }


class CleanupStateGuardTest(unittest.TestCase):
    def validate(self, payload):
        return GUARD.validate_cleanup_boundary(payload, cluster_uid="cluster-uid")

    def test_active_and_releasing_standalone_boundaries_are_accepted(self):
        active = self.validate(valid_payload())
        releasing = self.validate(valid_payload(phase="releasing"))
        self.assertEqual("active", active["anchor"]["phase"])
        self.assertEqual("releasing", releasing["anchor"]["phase"])
        self.assertEqual(["node-a", "node-b"], [v["name"] for v in active["localFences"]])

    def test_integrated_anchor_or_fence_requires_formal_migration(self):
        for location in ("anchors", "localFences"):
            with self.subTest(location=location):
                payload = valid_payload()
                payload[location][0]["mode"] = "integrated"
                with self.assertRaisesRegex(
                    GUARD.MigrationRequired, "prepare-node-agent-migration.sh"
                ):
                    self.validate(payload)

    def test_fault_or_running_resource_manager_requires_formal_migration(self):
        cases = (
            ("deployment", ("resourceManagers", "deployments"), {"name": "resource-manager"}),
            ("replica-set", ("resourceManagers", "replicaSets"), {"name": "resource-manager-rs"}),
            ("pod", ("resourceManagers", "pods"), {"name": "resource-manager-abc"}),
            ("owned-fault", ("faults", "owned"), {"name": "fault-001"}),
            ("ambiguous-fault", ("faults", "ambiguous"), {"name": "fault-002"}),
        )
        for name, path, blocker in cases:
            with self.subTest(name=name):
                payload = valid_payload()
                payload[path[0]][path[1]].append(blocker)
                with self.assertRaisesRegex(
                    GUARD.MigrationRequired, "two-phase migration"
                ):
                    self.validate(payload)

    def test_ignored_non_node_agent_fault_does_not_claim_ownership(self):
        payload = valid_payload()
        payload["faults"]["ignored"].append({"name": "unrelated-fault"})
        self.assertEqual("standalone", self.validate(payload)["mode"])

    def test_torn_anchor_or_mismatched_fence_fails_closed(self):
        payload = valid_payload()
        payload["anchors"][0]["phase"] = "recovering"
        with self.assertRaisesRegex(GUARD.CleanupGuardError, "recover-mode-lock.sh"):
            self.validate(payload)

        payload = valid_payload()
        payload["anchors"][0]["clusterUid"] = "other-cluster"
        with self.assertRaisesRegex(GUARD.CleanupGuardError, "foreign"):
            self.validate(payload)

        payload = valid_payload()
        payload["localFences"][0]["token"] = "other-token"
        with self.assertRaisesRegex(GUARD.CleanupGuardError, "recover-mode-lock.sh"):
            self.validate(payload)

    def test_missing_anchor_and_duplicate_local_node_fail_closed(self):
        payload = valid_payload()
        payload["anchors"] = []
        with self.assertRaisesRegex(GUARD.CleanupGuardError, "exactly one"):
            self.validate(payload)

        payload = valid_payload()
        payload["localFences"][1]["name"] = "node-b"
        with self.assertRaisesRegex(GUARD.CleanupGuardError, "duplicated"):
            self.validate(payload)

    def test_cleanup_target_without_matching_fence_fails_closed(self):
        boundary = self.validate(valid_payload())
        plan = {
            "clusterUid": "cluster-uid",
            "modeLock": boundary,
            "nodes": [{"name": "node-c", "uid": "node-c-uid"}],
        }
        with self.assertRaisesRegex(GUARD.CleanupGuardError, "no matching standalone local fence"):
            GUARD.validate_plan_targets(plan, cluster_uid="cluster-uid")

        plan["nodes"] = [{"name": "node-a", "uid": "node-a-uid"}]
        GUARD.validate_plan_targets(plan, cluster_uid="cluster-uid")


if __name__ == "__main__":
    unittest.main()
