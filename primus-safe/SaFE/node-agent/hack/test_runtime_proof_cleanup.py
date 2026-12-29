from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[1]
SCRIPT = ROOT / "deploy" / "integrated" / "prove-runtime-image.sh"


class RuntimeProofCleanupTest(unittest.TestCase):
    def test_proof_uses_the_requested_image_on_each_node_without_local_docker(self) -> None:
        text = SCRIPT.read_text(encoding="utf-8")

        self.assertNotIn("command_name in kubectl jq docker", text)
        self.assertNotIn("docker image inspect", text)
        self.assertIn('--arg image "${IMAGE}"', text)
        self.assertIn('--arg pullPolicy "${IMAGE_PULL_POLICY}"', text)
        self.assertIn('imagePullPolicy:$pullPolicy', text)
        self.assertIn('--arg pullSecret "${IMAGE_PULL_SECRET}"', text)
        self.assertIn('.spec.imagePullSecrets=[{name:$pullSecret}]', text)
        self.assertIn('target Nodes resolved IMAGE to different runtime image IDs', text)

    def test_missing_offline_image_fails_with_the_target_node(self) -> None:
        text = SCRIPT.read_text(encoding="utf-8")

        for reason in ("ErrImageNeverPull", "ImagePullBackOff", "InvalidImageName"):
            self.assertIn(reason, text)
        self.assertIn('preload it for offline mode or fix registry access', text)

    def test_cleanup_uses_live_resource_version_after_pod_completion(self) -> None:
        text = SCRIPT.read_text(encoding="utf-8")
        cleanup = text[text.index("cleanup() {") : text.index("trap cleanup EXIT")]

        self.assertIn('live=$(kubectl get pod "${name}"', cleanup)
        self.assertIn('live_uid=$(jq -er', cleanup)
        self.assertIn('[[ "${live_uid}" != "${uid}" ]]', cleanup)
        self.assertIn('live_rv=$(jq -er', cleanup)
        self.assertIn('--resource-version "${live_rv}"', cleanup)
        self.assertNotIn('--resource-version "${rv}"', cleanup)

    def test_cleanup_revalidates_the_narrow_smoke_pod_contract(self) -> None:
        text = SCRIPT.read_text(encoding="utf-8")
        cleanup = text[text.index("cleanup() {") : text.index("trap cleanup EXIT")]

        for required in (
            'app.kubernetes.io/name"] == "primus-node-agent-image-smoke"',
            '((.metadata.ownerReferences // []) | length) == 0',
            '.spec.restartPolicy == "Never"',
            '.spec.automountServiceAccountToken == false',
            '.command == ["/opt/primus-safe/node-agent/node_agent", "--version"]',
        ):
            self.assertIn(required, cleanup)

    def test_build_and_source_identity_come_from_every_running_binary(self) -> None:
        text = SCRIPT.read_text(encoding="utf-8")

        self.assertIn("sourceDigest=sha256:", text)
        self.assertIn("buildDigest=sha256:", text)
        self.assertIn("stateCompatibility=utf8-wal-v1", text)
        self.assertIn("target Nodes reported different binary capabilities", text)
        self.assertIn("target Nodes reported different source digests", text)
        self.assertIn("target Nodes reported different build digests", text)


if __name__ == "__main__":
    unittest.main()
