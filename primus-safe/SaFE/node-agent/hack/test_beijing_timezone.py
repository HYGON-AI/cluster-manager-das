#!/usr/bin/env python3

import unittest
from pathlib import Path


MODULE_ROOT = Path(__file__).resolve().parents[1]


class BeijingTimezoneContractTests(unittest.TestCase):
    def test_persisted_runtime_times_do_not_force_utc(self) -> None:
        forbidden = ("time.Now().UTC()", "at.UTC()")
        files = list((MODULE_ROOT / "internal").rglob("*.go"))
        files += list((MODULE_ROOT / "pkg").rglob("*.go"))
        for path in files:
            if path.name.endswith("_test.go"):
                continue
            text = path.read_text(encoding="utf-8")
            for marker in forbidden:
                self.assertNotIn(marker, text, f"{path} forces persisted time to UTC")

    def test_lifecycle_audit_times_use_beijing_timezone(self) -> None:
        for path in (MODULE_ROOT / "deploy").rglob("*.sh"):
            text = path.read_text(encoding="utf-8")
            self.assertNotIn("date -u", text, f"{path} writes a UTC audit timestamp")
            self.assertNotIn("TZ=UTC", text, f"{path} forces UTC")

    def test_runtime_timezone_is_explicit_in_both_deployment_forms(self) -> None:
        dockerfile = (MODULE_ROOT / "installer" / "Dockerfile").read_text(encoding="utf-8")
        run_sh = (MODULE_ROOT / "installer" / "run.sh").read_text(encoding="utf-8")
        standalone = (MODULE_ROOT / "deploy" / "standalone" / "node-agent.yaml").read_text(encoding="utf-8")
        integrated = (MODULE_ROOT / "charts" / "node-agent" / "templates" / "daemon-set.yaml").read_text(encoding="utf-8")
        self.assertIn("ENV TZ=Asia/Shanghai", dockerfile)
        self.assertIn("export TZ=Asia/Shanghai", run_sh)
        for manifest in (standalone, integrated):
            self.assertIn("name: TZ", manifest)
            self.assertIn("value: Asia/Shanghai", manifest)

    def test_status_exposes_only_beijing_condition_time(self) -> None:
        status = (MODULE_ROOT / "deploy" / "standalone" / "status.sh").read_text(encoding="utf-8")
        self.assertIn("%Y-%m-%dT%H:%M:%S+08:00", status)
        self.assertNotIn("lastTransitionTimeUTC", status)


if __name__ == "__main__":
    unittest.main()
