import json
from pathlib import Path
import re
import shutil
import subprocess
import unittest


ROOT = Path(__file__).resolve().parents[1]
SCRIPT = ROOT / "deploy" / "integrated" / "prove-runtime-image.sh"


class RuntimeProofManifestTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls) -> None:
        source = SCRIPT.read_text(encoding="utf-8")
        match = re.search(
            r'manifest=\$\(jq -cn .*?--arg pullSecret "\$\{IMAGE_PULL_SECRET\}" \'(.*?)\'\)',
            source,
            re.DOTALL,
        )
        if match is None:
            raise AssertionError("runtime proof Pod jq program was not found")
        cls.program = match.group(1)

    def render(self, pull_secret: str) -> dict:
        if shutil.which("jq") is None:
            self.skipTest("jq is unavailable")
        command = ["jq", "-cn"]
        values = {
            "namespace": "primus-safe",
            "name": "proof-test",
            "node": "node-a",
            "image": "primus-safe/node-agent:sha256-123456789abc",
            "pullPolicy": "IfNotPresent",
            "pullSecret": pull_secret,
        }
        for key, value in values.items():
            command.extend(["--arg", key, value])
        completed = subprocess.run(
            command + [self.program],
            check=True,
            text=True,
            capture_output=True,
        )
        return json.loads(completed.stdout)

    def test_manifest_without_pull_secret_is_valid(self) -> None:
        manifest = self.render("")
        self.assertEqual("Pod", manifest["kind"])
        self.assertEqual("node-a", manifest["spec"]["nodeName"])
        self.assertNotIn("imagePullSecrets", manifest["spec"])

    def test_manifest_with_pull_secret_is_valid(self) -> None:
        manifest = self.render("registry-auth")
        self.assertEqual(
            [{"name": "registry-auth"}],
            manifest["spec"]["imagePullSecrets"],
        )


if __name__ == "__main__":
    unittest.main()
