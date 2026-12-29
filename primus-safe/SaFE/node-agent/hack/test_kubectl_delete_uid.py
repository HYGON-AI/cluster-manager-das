#!/usr/bin/env python3

import json
import unittest

import kubectl_delete_uid as delete_uid


class KubectlDeleteUIDTest(unittest.TestCase):
    def test_namespaced_and_cluster_paths_are_allow_listed(self):
        self.assertEqual(
            delete_uid.resource_path("daemonset", "primus-safe", "primus-safe-node-agent"),
            "/apis/apps/v1/namespaces/primus-safe/daemonsets/primus-safe-node-agent",
        )
        self.assertEqual(
            delete_uid.resource_path("clusterrole", "", "primus-safe-node-agent"),
            "/apis/rbac.authorization.k8s.io/v1/clusterroles/primus-safe-node-agent",
        )
        with self.assertRaises(ValueError):
            delete_uid.resource_path("clusterrole", "primus-safe", "primus-safe-node-agent")

    def test_cleanup_gvk_and_fault_paths_are_explicitly_allow_listed(self):
        self.assertEqual(
            delete_uid.resource_path(
                "deployment.apps",
                "primus-safe",
                "primus-safe-apiserver",
                "apps/v1",
                "Deployment",
            ),
            "/apis/apps/v1/namespaces/primus-safe/deployments/primus-safe-apiserver",
        )
        self.assertEqual(
            delete_uid.resource_path(
                "faults.amd.com", "", "node-a-001", "amd.com/v1", "Fault"
            ),
            "/apis/amd.com/v1/faults/node-a-001",
        )

    def test_allowlist_rejects_arbitrary_or_mismatched_gvk(self):
        with self.assertRaises(ValueError):
            delete_uid.resource_path("nodes", "", "node-a", "v1", "Node")
        with self.assertRaises(ValueError):
            delete_uid.resource_path(
                "faults.amd.com", "", "node-a-001", "evil.example/v1", "Fault"
            )
        with self.assertRaises(ValueError):
            delete_uid.resource_path(
                "faults.amd.com", "", "node-a-001", "amd.com/v1", "Deployment"
            )
        for preserved in (
            "namespace",
            "persistentvolumeclaim",
            "customresourcedefinition.apiextensions.k8s.io",
        ):
            self.assertNotIn(preserved, delete_uid.RESOURCES)

    def test_delete_options_bind_uid(self):
        value = json.loads(delete_uid.delete_options("uid-123", "Foreground", "opaque:rv/42"))
        self.assertEqual(value["kind"], "DeleteOptions")
        self.assertEqual(value["preconditions"], {"uid": "uid-123", "resourceVersion": "opaque:rv/42"})
        self.assertEqual(value["propagationPolicy"], "Foreground")
        self.assertNotIn("dryRun", value)

        dry_run = json.loads(
            delete_uid.delete_options("uid-123", "Background", "opaque:rv/42", dry_run=True)
        )
        self.assertEqual(dry_run["dryRun"], ["All"])
        self.assertEqual(dry_run["preconditions"]["uid"], "uid-123")

    def test_resource_version_validation_treats_value_as_opaque(self):
        self.assertTrue(delete_uid.valid_opaque_precondition("opaque:rv/42"))
        self.assertFalse(delete_uid.valid_opaque_precondition(""))
        self.assertFalse(delete_uid.valid_opaque_precondition("bad\nvalue"))
        self.assertFalse(delete_uid.valid_opaque_precondition("x" * 513))


if __name__ == "__main__":
    unittest.main()
