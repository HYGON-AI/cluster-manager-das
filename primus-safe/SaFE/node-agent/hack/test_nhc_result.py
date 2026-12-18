import importlib.util
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest
from unittest.mock import patch


MONITORS = Path(__file__).resolve().parents[1] / "pkg/monitors"
SPEC = importlib.util.spec_from_file_location("nhc_result", MONITORS / "nhc_result.py")
nhc = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(nhc)
FAULT = (
    b"[CHECK RESULT]: dcu_vbios_version_error[DCU0],dcu_xid_81[DCU0],"
    b"ib_firmware_version_error[HCA0][HCA1],bmc_network_unavailable\n"
    b"[CONTENT LIST]:\nboard details should stay in the raw log\n"
)


class NHCResultTests(unittest.TestCase):
    def test_success_uses_the_explicit_pass_marker(self):
        self.assertEqual(nhc.report_result(b"[CHECK RESULT]: PASSED\n")[0], 0)

    def test_filter_keeps_other_devices_and_preserves_original_findings(self):
        original = nhc.parse_findings(FAULT.decode())
        with patch.object(nhc, "IGNORE_CODES", {"hcu_vbios_version_error"}), patch.object(
            nhc, "IGNORE_DEVICES", {"ib_firmware_version_error": {"HCA0"}}
        ):
            kept = nhc.filter_findings(original)
            code, message = nhc.report_result(FAULT)
        self.assertEqual(code, 1)
        self.assertEqual(kept[1]["devices"], ["HCA1"])
        self.assertEqual(original[0]["code"], "dcu_vbios_version_error")
        self.assertEqual(original[0]["devices"], ["DCU0"])
        self.assertEqual(original[2]["devices"], ["HCA0", "HCA1"])
        self.assertNotIn("hcu_vbios_version_error", message)
        self.assertNotIn("HCA0", message)
        self.assertNotIn("board details", message)
        self.assertIn("hcu_xid_81[HCU0]", message)
        self.assertNotIn("[DCU0]", message)

    def test_default_filters_legacy_and_current_hcu_error_codes(self):
        for prefix, device in [("dcu", "DCU0"), ("hcu", "HCU0")]:
            with self.subTest(prefix=prefix):
                raw = f"[CHECK RESULT]: {prefix}_driver_version_error[{device}]\n".encode()
                self.assertEqual(nhc.report_result(raw), (3, nhc.FILTERED_MESSAGE))

    def test_legacy_rules_still_apply_to_current_hcu_results(self):
        raw = b"[CHECK RESULT]: hcu_xid_81[HCU0][HCU1],some_other_fault[GPU0]\n"
        with patch.object(nhc, "KEEP_CODES", {"dcu_xid_81"}), patch.object(
            nhc, "IGNORE_CODES", set()
        ), patch.object(nhc, "IGNORE_DEVICES", {"dcu_xid_81": {"DCU0"}}):
            self.assertEqual(nhc.report_result(raw), (1, "1，检查失败，具体原因：run_nhc hcu_xid_81[HCU1]"))

    def test_allowlist_can_filter_everything_without_reported_recovery(self):
        with patch.object(nhc, "KEEP_CODES", {"other_fault"}):
            self.assertEqual(nhc.report_result(FAULT), (3, nhc.FILTERED_MESSAGE))

    def test_incomplete_run_cannot_report_hardware_fault(self):
        for exit_code, truncated in [(1, False), (124, False), (0, True)]:
            with self.subTest(exit_code=exit_code, truncated=truncated):
                self.assertEqual(nhc.report_result(FAULT, exit_code, truncated)[0], 2)

    def test_missing_duplicate_and_malformed_markers(self):
        for output in [b"no result\n", FAULT + FAULT, b"[CHECK RESULT]: dcu_xid_81[DCU0\n"]:
            with self.subTest(output=output):
                self.assertEqual(nhc.report_result(output)[0], 2)

    def test_monitor_invokes_helper_without_user_arguments(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "scripts").mkdir()
            script = root / "scripts/sys_run_nhc_211.sh"
            shutil.copy2(MONITORS / "scripts/sys_run_nhc_211.sh", script)
            (root / "nhc_result.py").write_text(
                "import sys\nassert sys.argv[1:] == ['--run']\n"
                "print('0，检查通过：run_nhc PASSED')\n", encoding="utf-8"
            )
            result = subprocess.run(["bash", str(script)], capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr + result.stdout)

    def test_python_error_is_not_a_node_fault(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "scripts").mkdir()
            script = root / "scripts/sys_run_nhc_211.sh"
            shutil.copy2(MONITORS / "scripts/sys_run_nhc_211.sh", script)
            (root / "nhc_result.py").write_text("raise RuntimeError('parser failed')\n")
            result = subprocess.run(
                ["bash", str(script)], capture_output=True, text=True, check=False
            )
            self.assertEqual(result.returncode, 2)
            self.assertIn("NHC", result.stdout)
