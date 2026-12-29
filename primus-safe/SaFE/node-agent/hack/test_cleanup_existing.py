#!/usr/bin/env python3

import json
import re
import sys
import tempfile
import unittest
from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]
SCRIPT_PATH = ROOT / "deploy" / "maintenance" / "cleanup-existing-primus-safe.sh"
README_PATH = ROOT / "deploy" / "maintenance" / "README.md"


class ExistingClusterCleanupContractTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.script = SCRIPT_PATH.read_text(encoding="utf-8")
        cls.readme = README_PATH.read_text(encoding="utf-8")
        cls.policy = re.findall(
            r"<<'PY'\r?\n(.*?)\r?\nPY(?:\r?\n|$)", cls.script, re.S
        )[-1]

    def run_policy(self, records, live, metadata):
        releases = [
            {
                "name": "primus-safe",
                "namespace": "primus-safe",
                "status": "deployed",
                "revision": "1",
            }
        ]
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            paths = {
                name: root / name
                for name in (
                    "records.json",
                    "live.json",
                    "metadata.json",
                    "secrets.json",
                    "releases.json",
                    "blocked.tsv",
                    "plan.json",
                )
            }
            for name, value in (
                ("records.json", records),
                ("live.json", live),
                ("metadata.json", metadata),
                ("secrets.json", []),
                ("releases.json", releases),
            ):
                paths[name].write_text(json.dumps(value), encoding="utf-8")
            paths["blocked.tsv"].write_text("", encoding="utf-8")
            argv = [
                "owner-policy",
                str(paths["records.json"]),
                str(paths["live.json"]),
                str(paths["metadata.json"]),
                str(paths["secrets.json"]),
                str(paths["releases.json"]),
                str(paths["blocked.tsv"]),
                str(paths["plan.json"]),
                "fixture/v2",
                "fixture-tool/v2",
                "cluster-uid",
                "2026-08-11T00:00:00Z",
            ]
            original_argv = sys.argv
            try:
                sys.argv = argv
                exec(compile(self.policy, "<cleanup-owner-policy>", "exec"), {})
            finally:
                sys.argv = original_argv
            return (
                json.loads(paths["plan.json"].read_text(encoding="utf-8")),
                paths["blocked.tsv"].read_text(encoding="utf-8"),
            )

    @staticmethod
    def root_record(name="api", uid="root-uid", owners=None):
        return {
            "release": "primus-safe",
            "releaseNamespace": "primus-safe",
            "ref": f"deployment.apps/{name}",
            "resource": "deployment.apps",
            "source": "manifest",
            "classification": "delete",
            "phase": "controller",
            "exists": True,
            "apiVersion": "apps/v1",
            "kind": "Deployment",
            "name": name,
            "namespace": "primus-safe",
            "uid": uid,
            "resourceVersion": "10",
            "ownerReferences": owners or [],
            "finalizers": [],
            "objectFile": f"objects/{name}.json",
            "objectSha256": "fixture",
        }

    @staticmethod
    def live_record(record):
        return {
            "resource": record["resource"],
            "classification": record["classification"],
            "apiVersion": record["apiVersion"],
            "kind": record["kind"],
            "name": record["name"],
            "namespace": record["namespace"],
            "uid": record["uid"],
            "resourceVersion": record["resourceVersion"],
            "ownerReferences": record["ownerReferences"],
            "finalizers": [],
            "helmRelease": record["release"],
            "helmNamespace": record["releaseNamespace"],
            "managedBy": "Helm",
            "instance": record["release"],
        }

    def test_confirm_consumes_a_sealed_plan_instead_of_reinventorying(self):
        self.assertIn("--plan ABSOLUTE_AUDIT_DIR", self.script)
        self.assertIn("'--confirm is forbidden without an explicit --plan audit directory'", self.script)
        self.assertIn("verify_plan_seal", self.script)
        self.assertIn("checksumsSha256", self.script)
        self.assertIn("planSha256", self.script)
        self.assertIn('jq -e --arg schema "${PLAN_SCHEMA}"', self.script)
        execute = self.script[
            self.script.index("execute_plan()") : self.script.index(
                'if [[ -n "${PLAN_DIR}" ]]', self.script.index("execute_plan()")
            )
        ]
        self.assertLess(execute.index("verify_plan_seal"), execute.index("preflight_execution_plan"))
        self.assertLess(execute.index("preflight_execution_plan"), execute.index("delete_phase_objects"))

    def test_tsv_writers_emit_real_tabs(self):
        self.assertRegex(self.script, re.compile(r"printf '%s\\t%s\\t%s\\t%s\\n'"))
        self.assertNotIn('append_unique "${release}\\t', self.script)
        self.assertIn("real tab-separated files", self.readme)

    def test_plan_binds_objects_and_helm_records_to_identity(self):
        for field in (
            "resourceVersion",
            "objectSha256",
            "ownerReferences",
            "helmSecrets",
            "helmRevision",
        ):
            self.assertIn(field, self.script)
        self.assertIn("Helm release Secret set/UID/resourceVersion changed", self.script)
        self.assertIn("planned object changed or lost ownership", self.script)
        self.assertIn("live-helm-object-not-in-manifest-or-hooks", self.script)
        self.assertIn("manifest-live-helm-intersection-missing", self.script)

    def test_current_chart_gvks_have_explicit_delete_or_preserve_policy(self):
        for resource in (
            "ingress.networking.k8s.io",
            "tcproute.gateway.networking.k8s.io",
            "issuer.cert-manager.io",
            "certificate.cert-manager.io",
            "postgrescluster.postgres-operator.crunchydata.com",
            "grafana.grafana.integreatly.org",
            "grafanadashboard.grafana.integreatly.org",
            "grafanadatasource.grafana.integreatly.org",
            "servicemonitor.monitoring.coreos.com",
        ):
            self.assertIn(resource, self.script)
        self.assertIn("*.amd.com", self.script)
        self.assertIn("unknown-live-helm-gvk", self.script)

    def test_owner_graph_protects_preserved_descendants(self):
        self.assertIn("ownerReferenceClosure", self.script)
        self.assertIn("protected-resource-would-cascade", self.script)
        self.assertIn("unknown-ownerref-descendant-gvk", self.script)
        self.assertIn("ownerref-descendant-has-external-co-owner", self.script)
        self.assertIn("external-or-preserved-owner-reference", self.script)

    def test_owner_graph_fixture_blocks_a_preserved_secret_descendant(self):
        root = self.root_record()
        live_root = self.live_record(root)
        secret = {
            "resource": "secrets",
            "classification": "preserve",
            "apiVersion": "v1",
            "kind": "Secret",
            "name": "database-credentials",
            "namespace": "primus-safe",
            "uid": "secret-uid",
            "resourceVersion": "4",
            "ownerReferences": [{"uid": root["uid"], "kind": "Deployment", "name": root["name"]}],
            "finalizers": [],
            "helmRelease": "",
            "helmNamespace": "",
            "managedBy": "",
            "instance": "",
        }
        plan, blocked = self.run_policy([root], [live_root], [live_root, secret])
        self.assertFalse(plan["executable"])
        self.assertIn("protected-resource-would-cascade", blocked)
        self.assertEqual([secret["uid"]], [item["uid"] for item in plan["ownerReferenceClosure"]])

    def test_owner_graph_fixture_blocks_nested_manifest_roots(self):
        parent = self.root_record(name="parent", uid="parent-uid")
        child = self.root_record(
            name="child",
            uid="child-uid",
            owners=[{"uid": parent["uid"], "kind": "Deployment", "name": parent["name"]}],
        )
        live = [self.live_record(parent), self.live_record(child)]
        plan, blocked = self.run_policy([parent, child], live, live)
        self.assertFalse(plan["executable"])
        self.assertIn("nested-manifest-delete-root", blocked)

    def test_owner_graph_fixture_allows_an_exact_safe_root(self):
        root = self.root_record()
        live_root = self.live_record(root)
        plan, blocked = self.run_policy([root], [live_root], [live_root])
        self.assertTrue(plan["executable"])
        self.assertEqual("", blocked)
        self.assertEqual(root["uid"], plan["deleteObjects"][0]["uid"])

    def test_controller_deletion_is_foreground_and_pods_reach_zero(self):
        self.assertIn("--propagation-policy Foreground", self.script)
        self.assertIn("wait_for_plan_pods", self.script)
        execute = self.script[
            self.script.index("execute_plan()") : self.script.index(
                'if [[ -n "${PLAN_DIR}" ]]', self.script.index("execute_plan()")
            )
        ]
        self.assertLess(execute.index("delete_phase_objects \"${plan}\" controller"), execute.index("wait_for_plan_pods"))
        self.assertLess(execute.index("wait_for_plan_pods"), execute.index("delete_phase_objects \"${plan}\" remaining"))
        self.assertNotIn("--force", self.script)
        self.assertNotIn("patch finalizer", self.script.lower())

    def test_every_cluster_delete_has_uid_and_resource_version_preconditions(self):
        self.assertNotIn("kubectl delete", self.script)
        self.assertIn("kubectl_delete_uid.py", self.script)
        planned_delete = self.script[
            self.script.index("delete_planned_object()") : self.script.index(
                "delete_phase_objects()", self.script.index("delete_planned_object()")
            )
        ]
        for token in (
            '--resource "${resource}"',
            '--api-version "${api_version}"',
            '--kind "${kind}"',
            '--uid "${uid}"',
            '--resource-version "${rv}"',
        ):
            self.assertIn(token, planned_delete)
        helm_delete = self.script[
            self.script.index("delete_helm_secrets()") : self.script.index(
                "execute_plan()", self.script.index("delete_helm_secrets()")
            )
        ]
        for token in (
            "--resource secret",
            "--api-version v1",
            "--kind Secret",
            '--uid "${uid}"',
            '--resource-version "${rv}"',
        ):
            self.assertIn(token, helm_delete)

    def test_cleanup_checklist_requires_manual_integrated_lock_handoff(self):
        start = self.script.index('cat > "${AUDIT_DIR}/reinstall-checklist.txt"')
        checklist = self.script[start : self.script.index("\nEOF", start)]
        release = checklist.index("deploy/integrated/release-mode-lock.sh")
        standalone = checklist.index("deploy/standalone/install.sh")
        self.assertLess(release, standalone)
        self.assertIn("--state-root", checklist)
        self.assertIn("--dry-run", checklist)
        self.assertIn("--confirm ${CLUSTER_UID}", checklist)
        self.assertIn("never auto-releases", checklist)
        self.assertIn("Hand off from cleaned integrated mode to standalone", self.readme)
        self.assertIn("new empty directory", self.readme)

    def test_broad_destructive_targets_are_absent(self):
        forbidden = (
            "kubectl delete namespace",
            "kubectl delete all",
            "kubectl delete customresourcedefinition",
            "kubectl delete pvc",
            "kubectl delete pv ",
        )
        for token in forbidden:
            self.assertNotIn(token, self.script)
        self.assertIn("credentialSecretDeletion\":False", self.script)

    def test_preflight_rechecks_preserved_absent_and_cross_namespace_state(self):
        self.assertIn("validate_planned_absence", self.script)
        self.assertIn("preserved object changed or lost ownership", self.script)
        self.assertIn("recorded as absent now exists or cannot be checked", self.script)
        self.assertIn("args+=(--all-namespaces)", self.script)
        self.assertIn("cluster-scoped planned roots can have dependants anywhere", self.script)
        self.assertIn("live-ownership-incomplete", self.script)

    def test_execution_rebuilds_owner_graph_before_and_after_writer_quiesce(self):
        self.assertIn("cleanup_owner_graph_guard.py", self.script)
        self.assertIn("collect_live_owner_graph", self.script)
        self.assertIn("kubectl api-resources --verbs=list --namespaced=true", self.script)
        self.assertIn("kubectl api-resources --verbs=list --namespaced=false", self.script)
        collector = self.script[
            self.script.index("collect_live_owner_graph()") : self.script.index(
                "verify_live_owner_graph()", self.script.index("collect_live_owner_graph()")
            )
        ]
        self.assertNotIn("select((.ownerReferences|length)>0", collector)
        self.assertIn("ownerReferences:(.metadata.ownerReferences // [])", collector)
        execute = self.script[
            self.script.index("execute_plan()") : self.script.index(
                'if [[ -n "${PLAN_DIR}" ]]', self.script.index("execute_plan()")
            )
        ]
        initial = execute.index(
            'verify_live_owner_graph "${plan}" before-any-delete exact'
        )
        admission = execute.index('delete_phase_objects "${plan}" admission')
        before_custom = execute.index(
            'verify_live_owner_graph "${plan}" before-custom-runtime exact'
        )
        custom = execute.index('delete_phase_objects "${plan}" custom-runtime')
        before_controller = execute.index(
            'verify_live_owner_graph "${plan}" before-controller residual'
        )
        controller = execute.index('delete_phase_objects "${plan}" controller')
        wait = execute.index('wait_for_plan_pods "${plan}"')
        final_gate = execute.index(
            'verify_live_owner_graph "${plan}" after-writer-quiesce residual remaining'
        )
        remaining = execute.index('delete_phase_objects "${plan}" remaining')
        self.assertLess(initial, admission)
        self.assertLess(admission, before_custom)
        self.assertLess(before_custom, custom)
        self.assertLess(custom, before_controller)
        self.assertLess(before_controller, controller)
        self.assertLess(controller, wait)
        self.assertLess(wait, final_gate)
        self.assertLess(final_gate, remaining)
        self.assertIn("--allow-missing-descendants", self.script)


if __name__ == "__main__":
    unittest.main()
