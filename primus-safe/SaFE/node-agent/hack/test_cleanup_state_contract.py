#!/usr/bin/env python3

import unittest
from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]
README = ROOT / "deploy" / "standalone" / "README.md"


class CleanupStateContractTest(unittest.TestCase):
    def test_cleanup_is_snapshot_and_object_exact(self):
        script = (ROOT / "deploy" / "standalone" / "cleanup-state.sh").read_text(encoding="utf-8")
        self.assertIn("primus-safe.node-agent.state-cleanup/v1", script)
        self.assertIn("uid:$n.metadata.uid", script)
        self.assertIn("resourceVersion:$n.metadata.resourceVersion", script)
        self.assertIn("{index:.key,object:.value}", script)
        self.assertIn('{op:"test",path:"/metadata/resourceVersion"', script)
        self.assertIn('{op:"test",path:("/spec/taints/"', script)
        self.assertIn('{op:"test",path:("/status/conditions/"', script)
        self.assertIn("--subresource=status --type=json", script)

    def test_cleanup_never_uses_broad_delete(self):
        script = (ROOT / "deploy" / "standalone" / "cleanup-state.sh").read_text(encoding="utf-8")
        self.assertNotIn("kubectl delete node", script)
        self.assertNotIn("kubectl taint", script)
        self.assertNotIn("--all", script)
        self.assertNotIn("kubectl delete all", script)

    def test_cleanup_seals_and_rechecks_standalone_mode_identity(self):
        script = (ROOT / "deploy" / "standalone" / "cleanup-state.sh").read_text(encoding="utf-8")
        first_gate = script.index('cleanup_mode_lock=$(cleanup_boundary_snapshot')
        plan_schema = script.index("primus-safe.node-agent.state-cleanup/v1")
        confirmation = script.index('assert_cluster_uid "${CONFIRM_UID}"')
        second_gate = script.index('live_mode_lock=$(cleanup_boundary_snapshot')
        first_patch = script.index('kubectl patch node "${node}"', second_gate)
        self.assertLess(first_gate, plan_schema)
        self.assertLess(first_gate, script.index('die "Node Agent DaemonSet still exists'))
        self.assertLess(confirmation, second_gate)
        self.assertLess(second_gate, first_patch)
        self.assertIn("modeLock:$modeLock", script)
        self.assertIn("'$planned == $live'", script)
        self.assertIn('--validate-plan <<< "${plan}"', script)
        self.assertLess(script.index('live_candidate_ds=$(agent_daemonset_candidates'), first_patch)
        self.assertLess(script.index('live_candidate_pods=$(agent_pod_candidates'), first_patch)
        mode_lock_compare = script.index("'$planned == $live'")
        final_daemonset_gate = script.index('final_candidate_ds=$(agent_daemonset_candidates')
        final_pod_gate = script.index('final_candidate_pods=$(agent_pod_candidates')
        self.assertLess(mode_lock_compare, final_daemonset_gate)
        self.assertLess(mode_lock_compare, final_pod_gate)
        self.assertLess(final_daemonset_gate, first_patch)
        self.assertLess(final_pod_gate, first_patch)
        # The supported writer is a DaemonSet.  Make that API LIST the final
        # workload observation so a DS created between the two LIST calls is
        # still detected even if its Pod has not been created yet.
        self.assertLess(final_pod_gate, final_daemonset_gate)

    def test_cleanup_uses_formal_mode_and_fault_ownership_contracts(self):
        script = (ROOT / "deploy" / "standalone" / "cleanup-state.sh").read_text(encoding="utf-8")
        self.assertIn("mode_lock_anchor_records", script)
        self.assertIn("mode_lock_local_records", script)
        self.assertIn("fault_ownership_guard.py", script)
        self.assertIn("hack/fault_api.py", script)
        self.assertIn("--mode migration", script)
        self.assertIn("resource-manager", script)
        self.assertIn("is_resource_manager_container", script)
        self.assertIn("replicasets.apps", script)
        self.assertIn("ownerReferences", script)
        self.assertIn("prepare-node-agent-migration.sh", script)
        self.assertIn("recover-mode-lock.sh", script)

    def test_large_cluster_snapshots_are_not_passed_on_process_argv(self):
        script = (ROOT / "deploy" / "standalone" / "cleanup-state.sh").read_text(encoding="utf-8")
        for argument in (
            '--argjson deployments',
            '--argjson replicaSets',
            '--argjson pods',
            '--argjson nodes',
            '--argjson managers',
            '--argjson faults',
        ):
            self.assertNotIn(argument, script)
        self.assertIn("jq -cs", script)
        self.assertIn("Kubernetes LIST responses can exceed the process ARG_MAX limit", script)

    def test_cleanup_documents_the_non_transactional_final_list_window(self):
        readme = README.read_text(encoding="utf-8")
        self.assertIn("必须暂停 standalone 安装、升级和 CD 操作", readme)
        self.assertIn("workload LIST 与后续 Node patch", readme)
        self.assertIn("已接受残余风险", readme)


if __name__ == "__main__":
    unittest.main()
