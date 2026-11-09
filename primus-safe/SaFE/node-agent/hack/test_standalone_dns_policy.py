#!/usr/bin/env python3

import unittest
from pathlib import Path

import yaml


ROOT = Path(__file__).resolve().parents[1]


class StandaloneDNSPolicyTest(unittest.TestCase):
    def daemonset(self, path: Path):
        documents = yaml.safe_load_all(path.read_text(encoding="utf-8"))
        return next(value for value in documents if isinstance(value, dict) and value.get("kind") == "DaemonSet")

    def test_standalone_uses_host_dns(self):
        standalone = self.daemonset(ROOT / "deploy" / "standalone" / "node-agent.yaml")
        self.assertEqual(standalone["spec"]["template"]["spec"].get("dnsPolicy"), "Default")


if __name__ == "__main__":
    unittest.main()
