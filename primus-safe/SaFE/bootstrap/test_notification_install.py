"""Check notification catalog values without contacting a cluster."""
import json
import os
from pathlib import Path
import re
import subprocess
import unittest


class NotificationCatalogTests(unittest.TestCase):
    def values(self, web_url="", **overrides):
        source = Path(__file__).with_name("install.sh").read_text(encoding="utf-8")
        function = re.search(r"(?ms)^prepare_catalog_args\(\) \{.*?^}\n", source).group(0)
        env = dict(os.environ, SELECTOR="primus-safe.install.cluster=k8s",
                   AGENT_RUNTIME_ROOT="/public/runtime/node-agent", AGENT_IMAGE="agent:test",
                   ANALYSIS_IMAGE="analysis:release", NOTIFICATION_IMAGE="notification:release",
                   PUBLIC_IP="10.0.0.1", NOTIFICATION_WEB_BASE_URL=web_url, **overrides)
        script = "set -Eeuo pipefail\n" + function + '\nprepare_catalog_args\nprintf "%s\\n" "${CATALOG_HELM_ARGS[@]}"\n'
        result = subprocess.run(["bash", "-c", script], env=env, capture_output=True, text=True, timeout=15)
        if result.returncode:
            return result, None
        entries = result.stdout.splitlines()
        values = {}
        for i in range(0, len(entries), 2):
            self.assertEqual("--set-json", entries[i])
            name, raw = entries[i + 1].split("=", 1)
            values[name] = json.loads(raw)
        return result, values

    def test_default_uses_resolved_platform_host(self):
        result, values = self.values()
        self.assertEqual(0, result.returncode, result.stderr)
        self.assertEqual("http://10.0.0.1:32494", values["trainingNotification"]["webBaseURL"])
        self.assertEqual({"primus-safe.install.cluster": "k8s"}, values["trainingNotification"]["nodeSelector"])

    def test_external_site_port_and_path_are_preserved(self):
        result, values = self.values("http://42.228.13.157:40937/platform/")
        self.assertEqual(0, result.returncode, result.stderr)
        self.assertEqual("http://42.228.13.157:40937/platform", values["trainingNotification"]["webBaseURL"])
        self.assertEqual("release", values["trainingNotification"]["image"]["tag"])
        self.assertEqual("analysis", values["trainingAnalysis"]["image"]["repository"])

    def test_invalid_site_is_rejected_before_rendering(self):
        for raw in ["javascript:alert(1)", "http://user:pass@example.com", "https://example.com?token=x", "http://example.com:bad", "http://bad host"]:
            with self.subTest(raw=raw):
                result, values = self.values(raw)
                self.assertNotEqual(0, result.returncode)
                self.assertIsNone(values)


if __name__ == "__main__":
    unittest.main()
