#!/usr/bin/env python3

import os
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]
SCRIPT = ROOT / "pkg" / "monitors" / "scripts" / "sys_iommu_202.sh"
HAS_BASH = os.name != "nt" and bool(shutil.which("bash"))


@unittest.skipUnless(HAS_BASH, "bash is required")
class SysIommu202Test(unittest.TestCase):
    def fake_command(self, directory: Path, name: str, body: str) -> None:
        path = directory / name
        path.write_text("#!/usr/bin/env bash\n" + body, encoding="utf-8")
        path.chmod(0o755)

    def run_script(self, journal_body: str, dmesg_body: str):
        with tempfile.TemporaryDirectory() as temporary:
            fake_bin = Path(temporary)
            self.fake_command(fake_bin, "journalctl", journal_body)
            self.fake_command(fake_bin, "dmesg", dmesg_body)
            env = os.environ.copy()
            env["PATH"] = f"{fake_bin}{os.pathsep}{env.get('PATH', '')}"
            env["PRIMUS_SAFE_HOST_CONTEXT"] = "1"
            return subprocess.run(
                ["bash", str(SCRIPT)],
                cwd=ROOT,
                env=env,
                text=True,
                capture_output=True,
                check=False,
            )

    def test_journal_success_without_match_continues_to_matching_dmesg(self):
        result = self.run_script(
            "printf '%s\\n' '-- No entries --'\nexit 0\n",
            "printf '%s\\n' 'iommu: Default domain type: Passthrough (set via kernel command line)'\nexit 0\n",
        )
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        self.assertIn("来源 dmesg", result.stdout)

    def test_matching_journal_does_not_require_dmesg(self):
        result = self.run_script(
            "printf '%s\\n' 'iommu: Default domain type: Passthrough'\nexit 0\n",
            "printf '%s\\n' 'dmesg must not run' >&2\nexit 99\n",
        )
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        self.assertIn("来源 journalctl", result.stdout)

    def test_two_successful_nonmatching_sources_are_a_fault(self):
        result = self.run_script(
            "printf '%s\\n' '-- No entries --'\nexit 0\n",
            "printf '%s\\n' 'kernel booted normally'\nexit 0\n",
        )
        self.assertEqual(1, result.returncode, result.stdout + result.stderr)
        self.assertIn("journalctl 与 dmesg 均未包含", result.stdout)

    def test_nonmatching_journal_and_unreadable_dmesg_are_execution_error(self):
        result = self.run_script(
            "printf '%s\\n' '-- No entries --'\nexit 0\n",
            "printf '%s\\n' 'permission denied' >&2\nexit 1\n",
        )
        self.assertEqual(2, result.returncode, result.stdout + result.stderr)
        self.assertIn("无法读取 dmesg", result.stdout)


if __name__ == "__main__":
    unittest.main()
