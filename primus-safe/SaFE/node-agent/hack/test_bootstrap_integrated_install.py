from pathlib import Path
import unittest


NODE_AGENT_ROOT = Path(__file__).resolve().parents[1]
SAFE_ROOT = NODE_AGENT_ROOT.parent
BOOTSTRAP = SAFE_ROOT / "bootstrap" / "install.sh"
PAGE_INSTALLER = SAFE_ROOT / "addons" / "install-builtin.sh"
INTEGRATED_INSTALL = NODE_AGENT_ROOT / "deploy" / "integrated" / "install.sh"
VALUES = NODE_AGENT_ROOT / "charts" / "node-agent" / "values.yaml"


class BootstrapIntegratedInstallTest(unittest.TestCase):
    def test_bootstrap_uses_values_and_supported_integrated_entrypoint(self) -> None:
        bootstrap = BOOTSTRAP.read_text(encoding="utf-8")
        installer = PAGE_INSTALLER.read_text(encoding="utf-8")
        self.assertIn("'nodeAgent':{'node_agent':", bootstrap)
        self.assertIn("'image_reference':agent", bootstrap)
        self.assertIn("'runtimeRoot':root", bootstrap)
        self.assertNotIn('install_or_upgrade_helm_chart "node-agent"', bootstrap)
        self.assertIn("AGENT_COMMAND=node-agent-only", installer)
        self.assertIn("AGENT_COMMAND=verify-existing", installer)
        self.assertIn('deploy/integrated/install.sh" "$AGENT_COMMAND"', installer)
        self.assertIn('--values /input/values.yaml', installer)
        self.assertNotIn('--gate-attempt-id', installer)

    def test_bootstrap_orders_policy_canary_before_integrated_install(self) -> None:
        bootstrap = BOOTSTRAP.read_text(encoding="utf-8")
        safe = bootstrap.index('ensure_release primus-safe primus-safe ')
        rbac = bootstrap.index('  ensure_node_agent_canary_rbac', safe)
        self.assertLess(safe, rbac)
        installer = PAGE_INSTALLER.read_text(encoding="utf-8")
        canary = installer.index('deploy/integrated/prove-resource-manager.sh')
        install = installer.index('deploy/integrated/install.sh')
        self.assertLess(canary, install)
        self.assertIn('--canary-receipt "$RECEIPT"', installer[install:])
        self.assertIn('--canary-receipt-digest "$RECEIPT_SHA"', installer[install:])

    def test_runtime_identity_is_not_read_from_user_values(self) -> None:
        installer = PAGE_INSTALLER.read_text(encoding="utf-8")
        parser = installer[installer.index("values=[a.get(") : installer.index("for value in values:")]
        for generated in (
            "deployment_mode",
            "expected_cluster_uid",
            "lock_token",
            "anchor_name",
            "anchor_uid",
            "script_policy_digest",
        ):
            self.assertNotIn(generated, parser)
        self.assertIn("kubectl get namespace kube-system", installer)
        self.assertIn('sha256sum "$RECEIPT"', installer)

    def test_generated_attempt_ids_remove_the_positive_timezone_sign(self) -> None:
        integrated = INTEGRATED_INSTALL.read_text(encoding="utf-8")
        start = integrated.index('if [[ -z "${ATTEMPT_ID}" ]]')
        stop = integrated.index("|| die '--attempt-id is invalid'", start)
        generation = integrated[start:stop]
        self.assertIn('ATTEMPT_TIMESTAMP=${ATTEMPT_TIMESTAMP/+/-}', generation)
        self.assertIn('ATTEMPT_ID="integrated-${ATTEMPT_TIMESTAMP}-$RANDOM"', generation)
        installer = PAGE_INSTALLER.read_text(encoding="utf-8")
        self.assertNotIn("--attempt-id", installer)
        generated = "integrated-20260813T203102+0800-31511".replace("+", "-", 1)
        self.assertRegex(generated, r"^[A-Za-z0-9][A-Za-z0-9._-]{7,127}$")

    def test_attempt_id_is_validated_before_runtime_image_proof(self) -> None:
        integrated = INTEGRATED_INSTALL.read_text(encoding="utf-8")
        validation = integrated.index("|| die '--attempt-id is invalid'")
        proof = integrated.index("prepare_runtime_proof()")
        self.assertLess(validation, proof)

    def test_values_expose_real_bootstrap_deployment_settings_only(self) -> None:
        text = VALUES.read_text(encoding="utf-8")

        for key in (
            "image_reference:",
            "image_mode:",
            "image_pull_policy:",
            "node_selector:",
            "state_root:",
            "journal_root:",
        ):
            self.assertIn(key, text)
        self.assertNotIn("\nmonitor:", text)
        self.assertIn("config_transition_id: ''", text)
        self.assertNotIn("lock_token:", text)
        self.assertNotIn("expected_cluster_uid:", text)


if __name__ == "__main__":
    unittest.main()
