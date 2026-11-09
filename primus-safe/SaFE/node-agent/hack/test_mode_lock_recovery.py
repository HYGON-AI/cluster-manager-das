#!/usr/bin/env python3

import importlib.util
import json
import tempfile
import unittest
import uuid
from pathlib import Path


MODULE_PATH = Path(__file__).with_name("mode_lock_recovery.py")
SPEC = importlib.util.spec_from_file_location("mode_lock_recovery", MODULE_PATH)
RECOVERY = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
SPEC.loader.exec_module(RECOVERY)


class InjectedFailure(RuntimeError):
    pass


class ModeLockRecoveryTest(unittest.TestCase):
    revision = "sha256:" + "a" * 64
    cluster_uid = "cluster-uid-1"

    def node(self, name, uid, rv, *, local=None, anchor=None):
        annotations = {}
        if local:
            annotations.update({
                RECOVERY.LOCAL_KEYS["mode"]: local[0],
                RECOVERY.LOCAL_KEYS["token"]: local[1],
                RECOVERY.LOCAL_KEYS["clusterUid"]: local[2],
            })
        if anchor:
            annotations.update({
                RECOVERY.ANCHOR_KEYS["mode"]: anchor[0],
                RECOVERY.ANCHOR_KEYS["token"]: anchor[1],
                RECOVERY.ANCHOR_KEYS["clusterUid"]: anchor[2],
                RECOVERY.ANCHOR_KEYS["nodeUid"]: anchor[3],
            })
            if anchor[4] is not None:
                annotations[RECOVERY.ANCHOR_KEYS["phase"]] = anchor[4]
        return {"metadata": {"name": name, "uid": uid, "resourceVersion": rv, "annotations": annotations}}

    def configmap(self):
        return {
            "metadata": {
                "name": "primus-safe-node-agent", "uid": "cm-uid", "resourceVersion": "9",
                "labels": {"app.kubernetes.io/managed-by": RECOVERY.MANAGED_BY},
            },
            "data": {"bundle-revision": self.revision},
        }

    def daemonset(self):
        return {
            "metadata": {
                "name": "primus-safe-node-agent", "uid": "ds-uid", "resourceVersion": "10",
                "generation": 2, "labels": {"app.kubernetes.io/managed-by": RECOVERY.MANAGED_BY},
            },
            "spec": {"template": {"spec": {"containers": [{"env": [
                {"name": "DEPLOYMENT_MODE", "value": "standalone"}
            ]}]}}},
        }

    def make_transaction(self, root: Path, *, two_old=True):
        state = root / "state"
        state.mkdir()
        old = str(uuid.uuid4())
        items = [self.node("node-a", "uid-a", "1", local=("standalone", old, self.cluster_uid))]
        if two_old:
            items.append(self.node("node-b", "uid-b", "2", local=("standalone", old, self.cluster_uid)))
        else:
            items.append(self.node("node-b", "uid-b", "2"))
        nodes = {"items": items}
        targets = {"items": items}
        transaction = state / "installer" / "recovery-test"
        plan = RECOVERY.create_plan(
            transaction, state_root=state, cluster_uid=self.cluster_uid, revision=self.revision,
            namespace="primus-safe", resource_name="primus-safe-node-agent",
            nodes=nodes, targets=targets, configmap=self.configmap(), daemonset=self.daemonset(),
        )
        return state, transaction, plan, items

    def write_state(self, state: Path, old_token: str):
        node_a = state / "node-a"
        (node_a / "fsm").mkdir(parents=True)
        fsm = node_a / "fsm" / "001.json"
        fsm.write_text(json.dumps({
            "schemaVersion": 1, "monitorId": "001", "generation": self.revision,
            "lockToken": old_token, "active": False, "streak": 1,
        }) + "\n", encoding="utf-8")
        wal = node_a / "state-transition.wal"
        wal.write_text(json.dumps({
            "transitionId": "transition-1", "monitorId": "001", "generation": self.revision,
            "lockToken": None, "phase": "committed",
        }) + "\n", encoding="utf-8")
        return fsm, wal

    def advance_to_state_prepared(self, transaction: Path):
        RECOVERY.advance_phase(transaction, "planned", "old-fences-revoked")
        RECOVERY.advance_phase(transaction, "old-fences-revoked", "writers-stopped")
        RECOVERY.prepare_state(transaction)
        RECOVERY.advance_phase(transaction, "writers-stopped", "state-prepared")

    def test_mid_file_failure_leaves_original_hash_and_resume_succeeds(self):
        with tempfile.TemporaryDirectory() as directory:
            state, transaction, plan, _ = self.make_transaction(Path(directory))
            fsm, _ = self.write_state(state, plan["oldToken"])
            before = fsm.read_bytes()
            self.advance_to_state_prepared(transaction)

            def fail_before_replace(_):
                raise InjectedFailure("before atomic replace")

            with self.assertRaises(InjectedFailure):
                RECOVERY.migrate_state(transaction, before_replace=fail_before_replace)
            self.assertEqual(before, fsm.read_bytes())
            RECOVERY.migrate_state(transaction)
            RECOVERY.verify_state(transaction)
            self.assertEqual(plan["newToken"], json.loads(fsm.read_text(encoding="utf-8"))["lockToken"])

    def test_mid_file_list_failure_resumes_by_before_after_hash(self):
        with tempfile.TemporaryDirectory() as directory:
            state, transaction, plan, _ = self.make_transaction(Path(directory))
            fsm, wal = self.write_state(state, plan["oldToken"])
            self.advance_to_state_prepared(transaction)
            with self.assertRaisesRegex(RECOVERY.RecoveryError, "injected failure"):
                RECOVERY.migrate_state(transaction, fail_after_files=1)
            hashes = {
                RECOVERY._sha256(fsm.read_bytes()), RECOVERY._sha256(wal.read_bytes())
            }
            manifest = json.loads((transaction / "state-manifest.json").read_text(encoding="utf-8"))
            planned_hashes = {
                value for entry in manifest["entries"] for value in (entry["beforeSha256"], entry["afterSha256"])
            }
            self.assertTrue(hashes.issubset(planned_hashes))
            RECOVERY.migrate_state(transaction)
            RECOVERY.verify_state(transaction)

    def test_mid_node_revocation_reconciles_reused_and_pending_nodes(self):
        with tempfile.TemporaryDirectory() as directory:
            _, transaction, plan, items = self.make_transaction(Path(directory))
            revoked = self.node("node-a", "uid-a", "11", local=("revoked", plan["oldToken"], self.cluster_uid))
            pending = items[1]
            self.assertEqual("reused", RECOVERY.classify_node(plan, "revoke", revoked)["action"])
            decision = RECOVERY.classify_node(plan, "revoke", pending)
            self.assertEqual("apply", decision["action"])
            self.assertEqual("revoked", decision["planned"][RECOVERY.LOCAL_KEYS["mode"]])
            changed_uid = self.node("node-b", "replacement-uid", "12", local=("standalone", plan["oldToken"], self.cluster_uid))
            with self.assertRaisesRegex(RECOVERY.RecoveryError, "UID changed"):
                RECOVERY.classify_node(plan, "revoke", changed_uid)

    def test_new_lock_failure_remains_recovering_and_target_steps_resume(self):
        with tempfile.TemporaryDirectory() as directory:
            _, transaction, plan, _ = self.make_transaction(Path(directory))
            recovering = self.node(
                plan["anchor"]["name"], plan["anchor"]["uid"], "20",
                local=("standalone", plan["newToken"], self.cluster_uid),
                anchor=("standalone", plan["newToken"], self.cluster_uid, plan["anchor"]["uid"], "recovering"),
            )
            self.assertEqual("reused", RECOVERY.classify_node(plan, "anchor", recovering)["action"])
            self.assertEqual("apply", RECOVERY.classify_node(plan, "activate", recovering)["action"])

            already_new = recovering
            still_revoked = self.node("node-b", "uid-b", "21", local=("revoked", plan["oldToken"], self.cluster_uid))
            self.assertEqual("reused", RECOVERY.classify_node(plan, "target", already_new)["action"])
            target_decision = RECOVERY.classify_node(plan, "target", still_revoked)
            self.assertEqual("apply", target_decision["action"])
            self.assertEqual(plan["newToken"], target_decision["planned"][RECOVERY.LOCAL_KEYS["token"]])

            active = self.node(
                plan["anchor"]["name"], plan["anchor"]["uid"], "22",
                local=("standalone", plan["newToken"], self.cluster_uid),
                anchor=("standalone", plan["newToken"], self.cluster_uid, plan["anchor"]["uid"], None),
            )
            self.assertEqual("reused", RECOVERY.classify_node(plan, "activate", active)["action"])

    def test_active_claim_blocks_a_second_transaction_before_kubernetes_work(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            state, _, plan, items = self.make_transaction(root)
            with self.assertRaisesRegex(RECOVERY.RecoveryError, "another durable"):
                RECOVERY.create_plan(
                    state / "installer" / "second-recovery", state_root=state,
                    cluster_uid=self.cluster_uid, revision=self.revision,
                    namespace="primus-safe", resource_name="primus-safe-node-agent",
                    nodes={"items": items}, targets={"items": items},
                    configmap=self.configmap(), daemonset=self.daemonset(),
                )
            claim = json.loads((state / "installer" / "mode-lock-recovery.active.json").read_text(encoding="utf-8"))
            self.assertEqual(plan["transactionId"], claim["transactionId"])

    def test_truncated_final_journal_record_is_quarantined_for_idempotent_resume(self):
        with tempfile.TemporaryDirectory() as directory:
            _, transaction, plan, _ = self.make_transaction(Path(directory))
            with (transaction / "journal.jsonl").open("ab") as stream:
                stream.write(b'{"transactionId":"partial')
            loaded = RECOVERY.load_plan(transaction)
            self.assertEqual(plan["transactionId"], loaded["transactionId"])
            quarantined = list((transaction / "truncated-journal-tail").glob("*.bin"))
            self.assertEqual(1, len(quarantined))
            self.assertEqual(b'{"transactionId":"partial', quarantined[0].read_bytes())
            self.assertTrue((transaction / "journal.jsonl").read_bytes().endswith(b"\n"))

    def test_plan_is_immutable_and_progress_is_separately_hash_bound(self):
        with tempfile.TemporaryDirectory() as directory:
            state, transaction, plan, _ = self.make_transaction(Path(directory))
            immutable = (transaction / "plan.json").read_bytes()
            self.assertNotIn("phase", json.loads(immutable))
            plan_hash = RECOVERY._sha256(immutable)
            progress = json.loads((transaction / "state.json").read_text(encoding="utf-8"))
            claim = json.loads((state / "installer" / "mode-lock-recovery.active.json").read_text(encoding="utf-8"))
            self.assertEqual(plan_hash, progress["planSha256"])
            self.assertEqual(plan_hash, claim["planSha256"])
            RECOVERY.advance_phase(transaction, "planned", "old-fences-revoked")
            RECOVERY.advance_phase(transaction, "old-fences-revoked", "writers-stopped")
            self.assertEqual(immutable, (transaction / "plan.json").read_bytes())
            self.assertEqual("writers-stopped", RECOVERY.load_plan(transaction)["phase"])
            self.assertEqual(plan["transactionId"], RECOVERY.load_plan(transaction)["transactionId"])

    def test_pending_current_and_successor_observations_block_state_recovery(self):
        with tempfile.TemporaryDirectory() as directory:
            state, transaction, _, _ = self.make_transaction(Path(directory))
            pending = state / "node-a" / "pending-observation"
            pending.mkdir(parents=True)
            (pending / "001.json").write_text(json.dumps({
                "current": {"monitorId": "001", "intentId": "intent-current", "generation": self.revision},
                "successor": {"monitorId": "002", "intentId": "intent-successor", "generation": self.revision},
            }), encoding="utf-8")
            RECOVERY.advance_phase(transaction, "planned", "old-fences-revoked")
            RECOVERY.advance_phase(transaction, "old-fences-revoked", "writers-stopped")
            with self.assertRaisesRegex(RECOVERY.RecoveryError, "pending-observation") as caught:
                RECOVERY.prepare_state(transaction)
            message = str(caught.exception)
            self.assertIn("intent-current", message)
            self.assertIn("intent-successor", message)
            self.assertIn('"slot":"current"', message)
            self.assertIn('"slot":"successor"', message)

    def test_shell_orders_state_before_recovering_anchor_and_activation_last(self):
        script = (MODULE_PATH.parents[1] / "deploy" / "standalone" / "recover-mode-lock.sh").read_text(encoding="utf-8")
        migrate = script.index('migrate-state --transaction-dir')
        recovering_anchor = script.index('recovery-anchor', migrate)
        target = script.index('recovery-target', recovering_anchor)
        cleanup = script.index('remove_old_nontarget_fence', target)
        activate = script.index('activate_anchor', cleanup)
        self.assertLess(migrate, recovering_anchor)
        self.assertLess(recovering_anchor, target)
        self.assertLess(target, cleanup)
        self.assertLess(cleanup, activate)
        self.assertIn('--resume ${TRANSACTION_DIR}', script)
        self.assertIn('kubectl_delete_uid.py', script)
        self.assertIn('--uid "${ds_uid}" --resource-version "${ds_rv}"', script)
        self.assertNotIn('--preconditions="uid=${ds_uid}"', script)
        self.assertNotIn('kubectl delete --raw=', script)

        integrated_release = (MODULE_PATH.parents[1] / "deploy" / "integrated" / "release-mode-lock.sh").read_text(encoding="utf-8")
        standalone_release = (MODULE_PATH.parents[1] / "deploy" / "standalone" / "release-mode-lock.sh").read_text(encoding="utf-8")
        self.assertIn("pending-observation", standalone_release)
        self.assertIn("pending-observation", integrated_release)

    def test_shared_cas_checks_uid_and_reconciles_ambiguous_patch_errors(self):
        library = (MODULE_PATH.parents[1] / "deploy" / "lib" / "mode-lock.sh").read_text(encoding="utf-8")
        self.assertIn("expected_node_uid", library)
        self.assertIn("node-uid-conflict", library)
        self.assertIn("reconciled-after-error", library)
        self.assertIn("not-applied-after-error", library)
        self.assertIn("outcome-unknown", library)
        planned = library.index('phase planned')
        mutation = library.index('kubectl patch node', planned)
        self.assertLess(planned, mutation)


if __name__ == "__main__":
    unittest.main()
