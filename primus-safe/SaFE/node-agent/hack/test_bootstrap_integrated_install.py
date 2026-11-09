from pathlib import Path
import unittest


NODE_AGENT_ROOT = Path(__file__).resolve().parents[1]
SAFE_ROOT = NODE_AGENT_ROOT.parent
BOOTSTRAP = SAFE_ROOT / "bootstrap" / "install.sh"
INTEGRATED_INSTALL = NODE_AGENT_ROOT / "deploy" / "integrated" / "install.sh"
VALUES = NODE_AGENT_ROOT / "charts" / "node-agent" / "values.yaml"


class BootstrapIntegratedInstallTest(unittest.TestCase):
    def test_bootstrap_uses_values_and_supported_integrated_entrypoint(self) -> None:
        text = BOOTSTRAP.read_text(encoding="utf-8")
        step = text[text.index('if should_run_step 7') :]

        self.assertIn('load_integrated_node_agent_values "$NODE_AGENT_VALUES"', step)
        self.assertIn('image_reference must be configured', text)
        self.assertIn('yaml.safe_load', text)
        self.assertNotIn('install_or_upgrade_helm_chart "node-agent"', step)
        self.assertIn('deploy/integrated/install.sh', step)
        self.assertIn('"${integrated_args[@]}"', step)
        self.assertIn('--attempt-id "$NODE_AGENT_ATTEMPT"', step)
        self.assertNotIn('--gate-attempt-id', step)

    def test_bootstrap_orders_policy_canary_before_integrated_install(self) -> None:
        text = BOOTSTRAP.read_text(encoding="utf-8")
        step = text[text.index('if should_run_step 7') :]

        parent = step.index('deploy/integrated/prepare-parent-release.sh')
        canary = step.index('deploy/integrated/prove-resource-manager.sh')
        install = step.index('deploy/integrated/install.sh')
        self.assertLess(parent, canary)
        self.assertLess(canary, install)
        self.assertIn('--canary-receipt "$CANARY_RECEIPT"', step)
        self.assertIn('--canary-receipt-digest "$CANARY_DIGEST"', step)

    def test_runtime_identity_is_not_read_from_user_values(self) -> None:
        text = BOOTSTRAP.read_text(encoding="utf-8")
        parser = text[text.index('load_integrated_node_agent_values()') : text.index('ensure_opensearch_secret()')]
        for generated in (
            "deployment_mode",
            "expected_cluster_uid",
            "lock_token",
            "anchor_name",
            "anchor_uid",
            "script_policy_digest",
        ):
            self.assertNotIn(f'value.get("{generated}")', parser)

    def test_generated_attempt_ids_remove_the_positive_timezone_sign(self) -> None:
        bootstrap = BOOTSTRAP.read_text(encoding="utf-8")
        step = bootstrap[bootstrap.index('if should_run_step 7') :]
        integrated = INTEGRATED_INSTALL.read_text(encoding="utf-8")

        self.assertIn(
            'NODE_AGENT_ATTEMPT_TIMESTAMP=${NODE_AGENT_ATTEMPT_TIMESTAMP/+/-}',
            step,
        )
        self.assertIn(
            'NODE_AGENT_ATTEMPT="bootstrap-integrated-${NODE_AGENT_ATTEMPT_TIMESTAMP}-$RANDOM"',
            step,
        )
        self.assertIn('ATTEMPT_TIMESTAMP=${ATTEMPT_TIMESTAMP/+/-}', integrated)
        self.assertIn('ATTEMPT_ID="integrated-${ATTEMPT_TIMESTAMP}-$RANDOM"', integrated)

        generated = "bootstrap-integrated-20260813T203102+0800-31511".replace(
            "+", "-", 1
        )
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
        self.assertIn("historical `monitor:` values were not consumed", text)


if __name__ == "__main__":
    unittest.main()
