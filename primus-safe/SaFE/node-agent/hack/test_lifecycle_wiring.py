#!/usr/bin/env python3

import unittest
import json
import re
import os
import subprocess
import tempfile
from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]


class LifecycleWiringTest(unittest.TestCase):
    def text(self, relative):
        return (ROOT / relative).read_text(encoding="utf-8")

    def test_standalone_install_cannot_bypass_transition_guard(self):
        script = self.text("deploy/standalone/install.sh")
        self.assertIn("config_transition_guard.py\" validate-receipt", script)
        self.assertIn('run_state_transition_guard ||', script)
        self.assertIn('state_snapshot_guard.py" extract', script)
        self.assertIn('tar --null --verbatim-files-from --no-recursion', script)
        self.assertIn('config_transition_guard.py" "${state_args[@]}"', script)
        self.assertIn('select(($owners|length)==1', script)
        self.assertIn('$owners[0].uid==$uid', script)
        self.assertIn('state_args[2]="${snapshot_root}"', script)
        self.assertNotIn('python3 - "${pod_state_args[@]}"', script)
        self.assertIn('guard_rc=$?', script)
        self.assertIn('return "${guard_rc}"', script)
        self.assertLess(script.index('guard_rc=$?'), script.index('cleanup_state_snapshot\n  return "${guard_rc}"'))
        self.assertLess(script.index("validate-receipt"), script.index("validate-state"))
        self.assertLess(script.index("validate-state"), script.index('kubectl apply -f "${manifest}"'))
        self.assertIn("installed config revision", script)

    def test_fault_migration_is_bound_to_primus_safe_resource(self):
        migration = self.text("deploy/standalone/prepare-node-agent-migration.sh")
        standalone = self.text("deploy/standalone/install.sh")
        integrated = self.text("deploy/integrated/install.sh")
        for script in (migration, standalone, integrated):
            self.assertIn("hack/fault_api.py", script)
            self.assertNotIn('spec.names.kind=="Fault"', script)
            self.assertNotIn("kubectl get faults -A", script)
        self.assertIn("Fault no longer has provable Node Agent ownership", migration)
        self.assertIn("kubectl_delete_uid.py", migration)
        self.assertIn('--resource-version "${current_rv}"', migration)
        self.assertIn('--api-version "${fault_version}" --kind Fault', migration)
        self.assertNotIn('kubectl delete "${fault_resource}"', migration)

    def test_migration_quiescence_detects_renamed_writers_and_consumers(self):
        migration = self.text("deploy/standalone/prepare-node-agent-migration.sh")

        # Node Agent identity must stay aligned with cleanup/release, rather
        # than trusting only the canonical DaemonSet or ServiceAccount name.
        self.assertIn('select(.name=="DEPLOYMENT_MODE"', migration)
        self.assertIn('test("(^|[/_-])node-agent([:@_-]|$)")', migration)
        self.assertIn('contains("/opt/primus-safe/node-agent")', migration)
        self.assertIn('"primus-node-agent-standalone"', migration)
        self.assertIn('"primus-node-agent-integrated"', migration)

        # Resource-manager Pods are found from the owned Deployment/ReplicaSet
        # chain and from direct container identity, including orphaned copies.
        self.assertIn("kubectl get replicasets.apps -A", migration)
        self.assertIn(".metadata.ownerReferences", migration)
        self.assertIn('"primus-safe-app-name"', migration)
        self.assertIn('"meta.helm.sh/release-name"', migration)
        self.assertIn('contains("/opt/primus-safe/resource-manager")', migration)
        self.assertIn('resource[-_]manager', migration)
        self.assertNotIn('.metadata.name|test("resource-manager")', migration)
        self.assertIn("cannot inventory every possible resource-manager consumer", migration)

    def test_integrated_image_pull_secret_is_checked_before_mutation_and_rollout(self):
        script = self.text("deploy/integrated/install.sh")
        validation = script[
            script.index("validate_image_pull_secret()") : script.index(
                'kubectl get namespace "${NAMESPACE}"', script.index("validate_image_pull_secret()")
            )
        ]
        self.assertIn('kubectl get secret "${IMAGE_PULL_SECRET}"', validation)
        self.assertIn(".metadata.deletionTimestamp==null", validation)

        for command in ("prepare-policy)", "node-agent-only)", "install)"):
            start = script.index(command)
            block = script[start : script.index(";;", start)]
            self.assertLess(
                block.index("validate_image_pull_secret"),
                block.index("acquire_mode_lock"),
            )

        rollout = script[
            script.index("rollout_agent()") : script.index(
                '[[ -d "${STATE_ROOT}"', script.index("rollout_agent()")
            )
        ]
        self.assertLess(
            rollout.index("validate_image_pull_secret"),
            rollout.index("helm upgrade --install"),
        )

    def test_integrated_receipt_bridges_quiesce_and_rollout(self):
        script = self.text("deploy/integrated/install.sh")
        intent = script.index("write_managed_upgrade_receipt intent")
        quiesce = script.index("quiesce_agent", intent)
        migrate = script.index("prepare_config_transition_state", quiesce)
        policy = script.index("apply_policy_only", migrate)
        write = script.index("write_managed_upgrade_receipt ready", policy)
        self.assertLess(intent, quiesce)
        self.assertLess(quiesce, migrate)
        self.assertLess(migrate, policy)
        self.assertLess(policy, write)
        rollout = script.index("rollout_agent", script.index("node-agent-only)"))
        consume = script.index("consume_managed_upgrade_receipt", rollout)
        self.assertLess(rollout, consume)
        self.assertIn("integrated_upgrade_guard.py", script)

    def test_integrated_parent_dependencies_are_rechecked_after_lock(self):
        script = self.text("deploy/integrated/install.sh")
        for command in ("node-agent-only)", "install)"):
            start = script.index(command)
            end = script.index(";;", start)
            block = script[start:end]
            lock = block.index("acquire_mode_lock")
            self.assertGreater(block.index("verify_live_policy", lock), lock)
            self.assertGreater(block.index("verify_resource_manager", lock), lock)
        node_start = script.index("node-agent-only)")
        node_end = script.index(";;", node_start)
        node_block = script[node_start:node_end]
        lock = node_block.index("acquire_mode_lock")
        self.assertGreater(node_block.index("validate_rollout_inputs", lock), lock)

    def test_integrated_config_migration_cannot_be_bypassed(self):
        script = self.text("deploy/integrated/install.sh")
        prepare = script[script.index("prepare-policy)"):script.index(";;", script.index("prepare-policy)"))]
        self.assertIn("--maintenance --confirm", prepare)
        self.assertLess(prepare.index("write_managed_upgrade_receipt intent"), prepare.index("quiesce_agent"))
        self.assertLess(prepare.index("quiesce_agent"), prepare.index("prepare_config_transition_state"))
        for command in ("node-agent-only)", "install)"):
            start = script.index(command)
            block = script[start:script.index(";;", start)]
            self.assertIn("validate_config_state_for_rollout", block)
        chart = self.text("charts/node-agent/templates/config.yaml")
        self.assertIn("config-transition-id", chart)

    def test_pending_observation_gate_is_wired_into_every_config_path(self):
        standalone_install = self.text("deploy/standalone/install.sh")
        standalone_update = self.text("deploy/standalone/update-config.sh")
        integrated = self.text("deploy/integrated/install.sh")
        migration = self.text("hack/config_state_migration.py")
        guard = self.text("hack/config_transition_guard.py")
        self.assertIn("config_transition_guard.py", standalone_install)
        self.assertIn("assert_config_state_gate", standalone_update)
        self.assertLess(standalone_update.index("assert_config_state_gate"), standalone_update.index('kubectl apply -f "${new_cm}"'))
        self.assertIn("config_state_migration.py\" plan", integrated)
        self.assertIn("validate_config_state_for_rollout", integrated)
        self.assertGreaterEqual(migration.count("_assert_no_pending_observations(state_root)"), 2)
        self.assertIn("pending-observation", guard)

    def test_lock_release_detects_renamed_workloads(self):
        for relative in (
            "deploy/standalone/release-mode-lock.sh",
            "deploy/integrated/release-mode-lock.sh",
        ):
            script = self.text(relative)
            self.assertIn('select(.name=="DEPLOYMENT_MODE"', script)
            self.assertIn('test("(^|[/_-])node-agent([:@_-]|$)")', script)
            self.assertIn("Terminating", script)

    def test_offline_image_is_simple_and_rollout_node_set_is_locked(self):
        common = self.text("deploy/standalone/lib/common.sh")
        install = self.text("deploy/standalone/install.sh")
        integrated = self.text("deploy/integrated/install.sh")
        loader = self.text("deploy/standalone/load-image.sh")
        self.assertIn("IMAGE must be an exact, nonempty image reference", common)
        self.assertNotIn(":sha256-[0-9a-f]", common)
        self.assertIn("actual_node_names", install)
        self.assertIn('"${actual_node_names}" == "${target_names}"', install)
        self.assertIn('docker load -i "${TAR}"', loader)
        self.assertIn('nerdctl --namespace k8s.io load -i "${TAR}"', loader)
        self.assertNotIn("attestation", install.lower())
        self.assertNotIn("attestation", integrated.lower())
        self.assertNotIn("--inventory", loader)

    def test_destructive_daemonset_deletes_use_api_uid_preconditions(self):
        uninstall = self.text("deploy/standalone/uninstall.sh")
        integrated = self.text("deploy/integrated/install.sh")
        recovery = self.text("deploy/standalone/recover-mode-lock.sh")
        for script in (uninstall, integrated, recovery):
            self.assertIn("kubectl_delete_uid.py", script)
            self.assertIn("--resource-version", script)
        self.assertNotIn('kubectl delete daemonset.apps "${RESOURCE_NAME}"', uninstall)
        self.assertIn('--resource-version "${expected_rv}"', uninstall)
        quiesce_start = integrated.index("quiesce_agent()")
        quiesce_end = integrated.index("write_managed_upgrade_receipt()", quiesce_start)
        quiesce = integrated[quiesce_start:quiesce_end]
        self.assertNotIn("kubectl delete daemonset", quiesce)
        self.assertIn('--resource-version "${daemonset_rv}"', quiesce)

    def test_manual_image_identity_fields_are_not_required(self):
        common = self.text("deploy/standalone/lib/common.sh")
        standalone = self.text("deploy/standalone/install.sh")
        integrated = self.text("deploy/integrated/install.sh")
        self.assertIn("registry mode requires IfNotPresent or Always", common)
        for forbidden in ("BUILD_DIGEST", "IMAGE_ID", "IMAGE_TAR_SHA256", "IMAGE_ATTESTATION_DIR"):
            self.assertNotIn(forbidden, common)
            self.assertNotIn(forbidden, standalone)
            self.assertNotIn(forbidden, integrated)
        wrapper = self.text("../bootstrap/node-agent-upgrade.sh")
        self.assertIn("registry node-agent image pull policy must be IfNotPresent or Always", wrapper)
        self.assertIn("offline node-agent image pull policy must be IfNotPresent or Never", wrapper)
        for relative in ("../bootstrap/install.sh", "../bootstrap/upgrade.sh",
                         "../bootstrap/cd-deploy.sh", "../bootstrap/node-agent-upgrade.sh",
                         "../addons/install-builtin.sh"):
            for forbidden in ("build_digest", "image_id", "image_tar_sha256", "image_attestation_dir"):
                self.assertNotIn(f"node_agent_{forbidden}", self.text(relative))

    def test_build_publishes_only_one_image_tar(self):
        build = self.text("deploy/standalone/build-bundle.sh")
        self.assertIn("Built offline image tar", build)
        for forbidden in (
            ".tar.sha256",
            ".inventory.json",
            ".cdx.json",
            ".source-manifest.tsv",
            ".apt-lock.txt",
            ".go-buildinfo.txt",
            '"${tar_path%.tar}.env"',
        ):
            self.assertNotIn(forbidden, build)

    def test_build_is_cluster_agnostic_and_resolves_local_image_identity(self):
        build = self.text("deploy/standalone/build-bundle.sh")
        example = self.text("deploy/standalone/build.env.example")
        readme = self.text("deploy/standalone/README.md")
        for text in (build, example):
            self.assertNotIn("REQUIRED_BUILD_HOST", text)
            self.assertNotIn("m09r2n11", text)
            self.assertNotIn("/public/home/zhaoyu", text)
            self.assertNotIn("8bbd14091f2c61916134fa6aeb8f76b18693fcb29a39ec6d8be9242c0a7e9260", text)
            self.assertNotIn("3b06811b2afd352be909dd088a004166d665dc76d38b13eada33522a9d915c6f", text)
        self.assertNotIn("--required-host", build)
        self.assertIn('BUILDER_IMAGE=${BUILDER_IMAGE:-golang:1.25.5}', build)
        self.assertIn('RUNTIME_IMAGE=${RUNTIME_IMAGE:-ubuntu:22.04}', build)
        self.assertIn('APT_MIRROR=${APT_MIRROR:-http://mirrors.aliyun.com/ubuntu/}', build)
        self.assertIn('GOPROXY=${GOPROXY:-https://goproxy.cn,direct}', build)
        self.assertIn('OUTPUT_DIR=${OUTPUT_DIR:-${MODULE_DIR}/build-output}', build)
        self.assertIn('docker pull "${ref}"', build)
        self.assertIn('builderImage:{requestedRef:$builderImageRef,imageId:$builderImageId}', build)
        self.assertIn('runtimeImage:{requestedRef:$runtimeImageRef,imageId:$runtimeImageId}', build)
        self.assertIn('builder image must provide Go 1.25.5', build)
        self.assertIn('runtime image must be Ubuntu 22.04', build)
        self.assertIn("脚本不限制构建节点、集群名称或项目绝对路径", readme)

    def test_status_displays_beijing_time_and_preserves_utc(self):
        status = self.text("deploy/standalone/status.sh")
        self.assertIn('strftime("%Y-%m-%dT%H:%M:%S+08:00")', status)
        self.assertNotIn("lastTransitionTimeUTC", status)
        self.assertIn("+ 28800", status)
        self.assertIn('%Y-%m-%dT%H:%M:%S+08:00', status)

    def test_webhook_outbox_limit_is_wired_end_to_end(self):
        common = self.text("deploy/standalone/lib/common.sh")
        install = self.text("deploy/standalone/install.sh")
        example = self.text("deploy/standalone/webhook.env.example")
        for text in (common, install, example):
            self.assertIn("WEBHOOK_OUTBOX_MAX_BYTES", text)
        self.assertIn("1073741824", common)

    def test_feishu_execution_error_test_keys_reach_secret(self):
        common = self.text("deploy/standalone/lib/common.sh")
        install = self.text("deploy/standalone/install.sh")
        example = self.text("deploy/standalone/webhook.env.example")
        for key in (
            "WEBHOOK_PROVIDER",
            "WEBHOOK_NOTIFY_UNKNOWN_NODE",
            "WEBHOOK_NOTIFY_UNKNOWN_MONITOR_ID",
        ):
            for text in (common, install, example):
                self.assertIn(key, text)

    def test_feishu_optional_token_is_normalized_before_secret_rendering(self):
        common = self.text("deploy/standalone/lib/common.sh")
        install = self.text("deploy/standalone/install.sh")
        self.assertIn(': "${WEBHOOK_TOKEN:=}"', common)
        self.assertLess(common.index(': "${WEBHOOK_TOKEN:=}"'), common.index('WEBHOOK_PROVIDER}" == generic'))
        self.assertIn('printf \'WEBHOOK_TOKEN=%s\\n\' "${WEBHOOK_TOKEN}"', install)

    def test_standalone_webhook_requires_explicit_install_flag(self):
        install = self.text("deploy/standalone/install.sh")
        readme = self.text("deploy/standalone/README.md")
        self.assertIn("WEBHOOK_ENV_FILE=''", install)
        self.assertNotIn('WEBHOOK_ENV_FILE="${HERE}/webhook.env"', install)
        self.assertIn('if [[ -n "${WEBHOOK_ENV_FILE}" ]]; then', install)
        self.assertIn('validate_webhook_env "${WEBHOOK_ENV_FILE}" required', install)
        self.assertIn("Webhook delivery is disabled unless --webhook-env PATH is explicitly supplied.", install)
        self.assertIn('未传 `--webhook-env` 时', readme)

    def test_standalone_confirm_guidance_is_chinese(self):
        scripts = {
            "deploy/standalone/uninstall.sh": "预览完成，尚未执行卸载",
            "deploy/standalone/cleanup-state.sh": "预览完成，尚未清理任何状态",
            "deploy/standalone/release-mode-lock.sh": "预览完成，尚未释放锁",
            "deploy/standalone/replay-webhook.sh": "预览完成，尚未重放告警",
            "deploy/standalone/recover-mode-lock.sh": "预览完成，尚未执行恢复",
            "deploy/standalone/prepare-node-agent-migration.sh": "当前仅完成预览，未执行修改",
            "deploy/standalone/update-config.sh": "维护更新需要再次执行并填写",
            "deploy/standalone/install.sh": "使用 --maintenance-receipt 时必须再次执行并填写",
        }
        forbidden = (
            "dry-run complete. Rerun",
            "To uninstall exactly",
            "--confirm requires UID",
            "--confirm requires the kube-system UID",
        )
        for relative, expected in scripts.items():
            text = self.text(relative)
            self.assertIn(expected, text, relative)
            for phrase in forbidden:
                self.assertNotIn(phrase, text, relative)
        common = self.text("deploy/standalone/lib/common.sh")
        self.assertIn("该操作需要再次执行并填写：--confirm", common)
        self.assertIn("集群 UID 不匹配", common)

    def test_mode_lock_release_is_linearized_and_planned_patch_is_recoverable(self):
        library = self.text("deploy/lib/mode-lock.sh")
        self.assertIn('MODE_LOCK_ANN_ANCHOR_PHASE', library)
        self.assertIn('.phase==null', library)
        self.assertIn('$entry.phase=="planned"', library)
        self.assertIn('.phase=="applied" or .phase=="failed"', library)
        for relative in (
            "deploy/standalone/release-mode-lock.sh",
            "deploy/integrated/release-mode-lock.sh",
        ):
            script = self.text(relative)
            mark = script.index('value:"releasing"')
            remove_local = script.index('while IFS= read -r record', mark)
            remove_anchor = script.index('value:"releasing"', remove_local)
            self.assertLess(mark, remove_local)
            self.assertLess(remove_local, remove_anchor)

    def test_standalone_release_requires_explicit_absent_state_confirmation(self):
        script = self.text("deploy/standalone/release-mode-lock.sh")
        self.assertIn("--confirm-absent-state-root", script)
        self.assertIn('CONFIRM_ABSENT_STATE_ROOT}" == "${HOST_STATE_ROOT}', script)
        self.assertIn("os.lstat(path)", script)
        self.assertIn("the confirmed-absent state root now exists", script)
        # The same lstat gate must run both during preflight and immediately
        # before the anchor enters the releasing phase.
        self.assertGreaterEqual(script.count("assert_confirmed_absent_state_root"), 3)
        self.assertLess(
            script.rindex("assert_confirmed_absent_state_root"),
            script.index("# Linearization point"),
        )

    def test_resource_manager_canary_uses_cluster_scoped_hygon_faults(self):
        script = self.text("deploy/integrated/prove-resource-manager.sh")
        self.assertIn("faults.hygon.com", script)
        self.assertIn("fault.hygon.com", script)
        self.assertEqual({"faults.hygon.com", "fault.hygon.com"}, set(re.findall(r"\bfaults?\.[a-z0-9.-]+", script)))
        self.assertNotIn('fault.hygon.com "${fault_name}" -n', script)

    def test_integrated_rollout_binds_the_actual_rm_canary_receipt(self):
        script = self.text("deploy/integrated/install.sh")
        self.assertIn("--canary-receipt FILE", script)
        self.assertIn('sha256sum "${CANARY_RECEIPT}"', script)
        self.assertIn('resourceManager.uid==$rmUID', script)
        self.assertIn('.conditionRecovered==true', script)
        self.assertIn('.faultRecovered==true', script)
        # Once before the mode lock and once after resource-manager is
        # refreshed under that lock for each mutating rollout command.
        self.assertGreaterEqual(script.count("validate_rollout_inputs"), 5)

    def test_integrated_install_generates_and_cleans_runtime_proof_automatically(self):
        script = self.text("deploy/integrated/install.sh")
        self.assertIn("prepare_runtime_proof()", script)
        self.assertIn('"${HERE}/prove-runtime-image.sh"', script)
        self.assertIn('--image "${IMAGE}"', script)
        self.assertIn('--image-pull-policy "${IMAGE_PULL_POLICY}"', script)
        self.assertNotIn('IMAGE=${immutable}', script)
        self.assertIn('.lookupImage==$image or .immutableImage==$image', script)
        self.assertIn('rm -f -- "${AUTO_RUNTIME_PROOF}"', script)
        self.assertGreaterEqual(script.count("prepare_runtime_proof"), 3)

        for command in ("node-agent-only)", "install)"):
            block = script[script.index(command) :]
            proof = block.index("prepare_runtime_proof")
            lock = block.index("acquire_mode_lock")
            self.assertLess(proof, lock)

    def test_integrated_runtime_removes_consumer_gate_but_keeps_mode_lock(self):
        daemon = self.text("pkg/daemon/daemon.go")
        monitor = self.text("pkg/monitors/monitor.go")
        node = self.text("pkg/node/node.go")
        chart = self.text("charts/node-agent/templates/daemon-set.yaml")
        schema = self.text("charts/node-agent/values.schema.json")
        script = self.text("deploy/integrated/install.sh")

        for forbidden in (
            "NewRuntimeGate",
            "SetExecutionGate",
            "SetExternalMutationGate",
            "integrationGate",
        ):
            self.assertNotIn(forbidden, daemon + monitor + node)
        for forbidden in (
            "INTEGRATED_CONSUMER_READY_PATH",
            "INTEGRATED_GATE_CONFIGMAP",
            "EXPECTED_RESOURCE_MANAGER_UID",
            "integrated-consumer-gate",
            "integrated-fault-policy",
        ):
            self.assertNotIn(forbidden, chart)
        self.assertNotIn("resource_manager_uid", schema)
        self.assertNotIn("resource_manager_generation", schema)
        self.assertNotIn("primus-safe-node-agent-consumer-ready", script)
        self.assertNotIn("write_consumer_gate", script)
        self.assertNotIn("verify_consumer_gate", script)

        self.assertIn("acquire_mode_lock", script)
        self.assertIn("assert_no_conflicting_fences", script)
        self.assertIn("validateNodeFence", node)
        self.assertIn("FenceModeAnnotation", node)
        self.assertIn("AnchorModeAnnotation", node)

    def test_second_freshness_sample_waits_for_transactional_quiescence(self):
        script = self.text("deploy/integrated/install.sh")
        start = script.index("second_deadline=$((SECONDS+300))")
        stop = script.index("log 'integrated rollout completed", start)
        section = script[start:stop]
        self.assertIn("while :; do", section)
        self.assertIn("current_projection", section)
        self.assertIn('[[ "${current_projection}" == "${sealed_projection}" ]]', section)
        self.assertIn("--since \"${first_time}\" 2>/dev/null", section)
        self.assertIn("SECONDS < second_deadline", section)
        self.assertIn("transactionally quiescent", section)

    def test_cd_node_agent_overrides_reach_local_upgrade(self):
        cd = self.text("../bootstrap/cd-deploy.sh")
        upgrade = self.text("../bootstrap/upgrade.sh")
        self.assertIn("export PRIMUS_SAFE_CD_NODE_AGENT_OVERRIDE=1", cd)
        self.assertIn("export PRIMUS_SAFE_CD_NODE_AGENT_TAGS=", cd)
        self.assertIn("export PRIMUS_SAFE_CD_NODE_AGENT_IMAGE=", cd)
        source = upgrade.index("source .env")
        build = upgrade.index("build_node_agent_wrapper_args", source)
        prepare = upgrade.index("node_agent_prepare_policy", build)
        parent = upgrade.index('install_or_upgrade_helm_chart "$chart_name"', prepare)
        rollout = upgrade.index("node_agent_rollout_integrated", parent)
        self.assertLess(source, build)
        self.assertLess(prepare, parent)
        self.assertLess(parent, rollout)
        self.assertNotIn("upgrade -i node-agent", cd)

        # Model the persisted values and a CD request that changes the target
        # image and intentionally clears an existing pull secret.
        live = {"node_agent": {
            "node_selector": {"hygon.com/hcu": True},
            "image_reference": "site/node-agent:sha256-0123456789ab",
            "image_mode": "offline", "image_pull_policy": "IfNotPresent",
            "image_pull_secret": "old-secret", "rdma_name": "rdma/hca",
            "state_root": "/public/demo/node-agent/state",
            "journal_root": "/public/demo/node-agent/journal",
        }}
        helper = ROOT.parent / "bootstrap" / "node-agent-upgrade.sh"
        env = {**os.environ, "AGENT_LIVE_VALUES": json.dumps(live),
               "PRIMUS_SAFE_CD_NODE_AGENT_OVERRIDE": "1",
               "PRIMUS_SAFE_CD_NODE_AGENT_TAGS": "image_pull_secret=;node_selector=role=trainer",
               "PRIMUS_SAFE_CD_NODE_AGENT_IMAGE": "site/node-agent:sha256-abcdef012345"}
        script = r'''source "$1"
NAMESPACE=primus-safe
helm() { printf '%s' "$AGENT_LIVE_VALUES"; }
build_node_agent_wrapper_args "$2/values.json" "$2/options"
printf '%s\0' "${NODE_AGENT_WRAPPER_ARGS[@]}"
'''
        with tempfile.TemporaryDirectory() as tmp:
            result = subprocess.run(["bash", "-ec", script, "bash", str(helper), tmp],
                                    env=env, check=True, capture_output=True)
        argv = result.stdout.decode().split("\0")[:-1]
        for flag, expected in (("--image", env["PRIMUS_SAFE_CD_NODE_AGENT_IMAGE"]),
                               ("--image-pull-secret", ""), ("--selector", "role=trainer"),
                               ("--rdma-name", "rdma/hca")):
            self.assertEqual(argv[argv.index(flag) + 1], expected)

    def test_parent_installer_does_not_echo_secret_values(self):
        install = self.text("../bootstrap/install.sh")
        for value in (
            '$s3_access_key',
            '$s3_secret_key',
            '$sso_client_secret',
            '$opensearch_secret',
        ):
            leaking_lines = [
                line
                for line in install.splitlines()
                if "echo " in line and value in line
            ]
            self.assertEqual([], leaking_lines, f"secret leaked by: {leaking_lines}")


if __name__ == "__main__":
    unittest.main()
