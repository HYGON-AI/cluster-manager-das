#!/usr/bin/env python3

import importlib.util
import unittest
from pathlib import Path


MODULE_PATH = Path(__file__).with_name("cleanup_owner_graph_guard.py")
SPEC = importlib.util.spec_from_file_location("cleanup_owner_graph_guard", MODULE_PATH)
GUARD = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
SPEC.loader.exec_module(GUARD)


def owner(uid="root-uid", name="root"):
    return {
        "apiVersion": "apps/v1",
        "kind": "Deployment",
        "name": name,
        "uid": uid,
        "controller": True,
        "blockOwnerDeletion": True,
    }


def root(*, name="root", uid="root-uid", phase="controller"):
    return {
        "release": "primus-safe",
        "releaseNamespace": "primus-safe",
        "resource": "deployment.apps",
        "classification": "delete",
        "phase": phase,
        "apiVersion": "apps/v1",
        "kind": "Deployment",
        "name": name,
        "namespace": "primus-safe",
        "uid": uid,
        "resourceVersion": "10",
        "ownerReferences": [],
        "finalizers": [],
    }


def live_root(value):
    return {
        **{key: value[key] for key in (
            "resource", "classification", "apiVersion", "kind", "name", "namespace",
            "uid", "resourceVersion", "ownerReferences", "finalizers"
        )},
        "helmRelease": value["release"],
        "helmNamespace": value["releaseNamespace"],
        "managedBy": "Helm",
        "instance": value["release"],
    }


def child(*, name="pod", uid="pod-uid", classification="delete", owner_ref=None):
    return {
        "resource": "pods",
        "classification": classification,
        "apiVersion": "v1",
        "kind": "Pod" if classification == "delete" else "Secret",
        "name": name,
        "namespace": "primus-safe",
        "uid": uid,
        "resourceVersion": "20",
        "ownerReferences": [owner_ref or owner()],
        "finalizers": [],
        "helmRelease": "",
        "helmNamespace": "",
        "managedBy": "",
        "instance": "",
    }


class CleanupOwnerGraphGuardTest(unittest.TestCase):
    def validate(self, plan, live, phases=("controller",), allow_missing=False):
        return GUARD.validate_owner_graph(
            plan,
            live,
            phases=set(phases),
            allow_missing_descendants=allow_missing,
        )

    def test_exact_root_and_transitive_closure_pass(self):
        root_value = root()
        pod = child()
        plan = {"deleteObjects": [root_value], "ownerReferenceClosure": [pod]}
        self.assertEqual(
            {"roots": 1, "descendants": 1},
            self.validate(plan, [live_root(root_value), pod]),
        )

    def test_new_protected_descendant_after_plan_fails_closed(self):
        root_value = root()
        plan = {"deleteObjects": [root_value], "ownerReferenceClosure": []}
        secret = child(name="credential", uid="secret-uid", classification="preserve")
        with self.assertRaisesRegex(GUARD.OwnerGraphError, "unexpected"):
            self.validate(plan, [live_root(root_value), secret])

    def test_replacement_or_changed_owner_edge_fails_closed(self):
        root_value = root()
        pod = child()
        plan = {"deleteObjects": [root_value], "ownerReferenceClosure": [pod]}
        replacement = {**pod, "uid": "replacement-uid"}
        with self.assertRaisesRegex(GUARD.OwnerGraphError, "changed"):
            self.validate(plan, [live_root(root_value), replacement])

        changed = {**pod, "ownerReferences": [owner(uid="other-root")]}
        with self.assertRaisesRegex(GUARD.OwnerGraphError, "missing"):
            self.validate(plan, [live_root(root_value), changed])

    def test_resource_version_finalizer_and_helm_ownership_changes_fail(self):
        root_value = root()
        plan = {"deleteObjects": [root_value], "ownerReferenceClosure": []}
        for field, value in (
            ("resourceVersion", "11"),
            ("finalizers", ["new.example/finalizer"]),
            ("helmRelease", "other"),
            ("managedBy", "manual"),
        ):
            with self.subTest(field=field):
                changed = {**live_root(root_value), field: value}
                with self.assertRaisesRegex(GUARD.OwnerGraphError, "selected delete root changed"):
                    self.validate(plan, [changed])

    def test_phase_filter_builds_residual_graph_only(self):
        controller = root(name="operator", uid="operator-uid", phase="controller")
        remaining = {
            **root(name="service", uid="service-uid", phase="remaining"),
            "resource": "service",
            "apiVersion": "v1",
            "kind": "Service",
        }
        old_pod = child(owner_ref=owner(uid="operator-uid", name="operator"))
        endpoint = {
            **child(name="endpoint", uid="endpoint-uid", owner_ref={
                "apiVersion": "v1", "kind": "Service", "name": "service", "uid": "service-uid"
            }),
            "resource": "endpoints",
            "kind": "Endpoints",
        }
        plan = {
            "deleteObjects": [controller, remaining],
            "ownerReferenceClosure": [old_pod, endpoint],
        }
        result = self.validate(plan, [live_root(remaining), endpoint], phases=("remaining",))
        self.assertEqual({"roots": 1, "descendants": 1}, result)

    def test_residual_mode_allows_absence_but_not_replacement_or_edge_drift(self):
        root_value = root()
        pod = child()
        plan = {"deleteObjects": [root_value], "ownerReferenceClosure": [pod]}
        self.validate(plan, [live_root(root_value)], allow_missing=True)

        replacement = {**pod, "uid": "replacement-uid"}
        with self.assertRaisesRegex(GUARD.OwnerGraphError, "replaced"):
            self.validate(plan, [live_root(root_value), replacement], allow_missing=True)

        changed_edge = {**pod, "ownerReferences": [owner(uid="other-root")]}
        with self.assertRaisesRegex(GUARD.OwnerGraphError, "owner edge changed"):
            self.validate(plan, [live_root(root_value), changed_edge], allow_missing=True)

        cleared_edge = {
            **pod,
            "ownerReferences": [],
            "helmRelease": "",
            "helmNamespace": "",
            "managedBy": "",
            "instance": "",
        }
        with self.assertRaisesRegex(GUARD.OwnerGraphError, "owner edge changed"):
            self.validate(plan, [live_root(root_value), cleared_edge], allow_missing=True)

        changed_version = {**pod, "resourceVersion": "21"}
        with self.assertRaisesRegex(GUARD.OwnerGraphError, "descendant changed"):
            self.validate(plan, [live_root(root_value), changed_version], allow_missing=True)

    def test_resource_alias_is_not_part_of_root_identity(self):
        root_value = root()
        live = {**live_root(root_value), "resource": "deployments.apps"}
        plan = {"deleteObjects": [root_value], "ownerReferenceClosure": []}
        self.validate(plan, [live])


if __name__ == "__main__":
    unittest.main()
