"""Helm installs hooks independently of the post-rendered release manifests."""
import shutil
import subprocess
import unittest
from pathlib import Path

import yaml


ROOT = Path(__file__).resolve().parents[3]
CHART = ROOT / "SaFE/charts/primus-safe"
HOOK_JOBS = {
    "copy-opensearch-secret",
    "create-db-table",
    "delete-db-cluster",
    "delete-preinstall-rbac",
    "generate-crypto-secret",
    "generate-ssh-secret",
    "wait-for-webhooks-ready",
}


@unittest.skipUnless(shutil.which("helm"), "Helm is required to render the chart")
class HookNodeScopeTests(unittest.TestCase):
    def render(self, selector):
        manifest = subprocess.check_output(
            [
                "helm", "template", "primus-safe", str(CHART), "-n", "primus-safe",
                "--set-string", f"global.installation_selector={selector}",
                "--set", "ssh.enable=true", "--set", "ssh.generate_secret=true",
            ],
            text=True,
        )
        return {
            resource["metadata"]["name"]: resource
            for resource in yaml.safe_load_all(manifest)
            if resource and "helm.sh/hook" in resource["metadata"].get("annotations", {})
            and resource["kind"] in {"Job", "PostgresCluster"}
        }

    def test_hook_workloads_use_installation_selector(self):
        resources = self.render("example.com/install=only09")
        self.assertEqual(
            {name for name, resource in resources.items() if resource["kind"] == "Job"},
            HOOK_JOBS,
        )
        for name in HOOK_JOBS:
            with self.subTest(name=name):
                self.assertEqual(
                    resources[name]["spec"]["template"]["spec"]["nodeSelector"],
                    {"example.com/install": "only09"},
                )
        postgres = resources["primus-safe"]["spec"]
        pgbackrest = postgres["backups"]["pgbackrest"]
        for pod in [*postgres["instances"], pgbackrest["repoHost"], pgbackrest["jobs"]]:
            required = pod["affinity"]["nodeAffinity"]["requiredDuringSchedulingIgnoredDuringExecution"]
            self.assertEqual(
                required["nodeSelectorTerms"],
                [{"matchExpressions": [{"key": "example.com/install", "operator": "In", "values": ["only09"]}]}],
            )

    def test_standalone_helm_without_installation_selector(self):
        resources = self.render("")
        for name in HOOK_JOBS:
            with self.subTest(name=name):
                self.assertNotIn("nodeSelector", resources[name]["spec"]["template"]["spec"])
        postgres = resources["primus-safe"]["spec"]
        self.assertNotIn("nodeAffinity", postgres["instances"][0]["affinity"])
        self.assertNotIn("repoHost", postgres["backups"]["pgbackrest"])
