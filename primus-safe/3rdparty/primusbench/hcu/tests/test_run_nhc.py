from __future__ import annotations

import json
import os
import tempfile
import unittest
from pathlib import Path
from unittest import mock

from primusbench.hcu import runner
from primusbench.hcu.protocol import Status


class RunNHCResultTest(unittest.TestCase):
    def _artifact(self, root: Path, output: str, **changes: object) -> None:
        encoded = output.encode()
        (root / "run_nhc.log").write_bytes(encoded)
        metadata: dict[str, object] = {
            "schemaVersion": "primusbench.nhc/v1",
            "startedAt": "2026-09-01T00:00:00+00:00",
            "finishedAt": "2026-09-01T00:00:01+00:00",
            "exitCode": 0,
            "outcome": "completed",
            "capturedBytes": len(encoded),
            "totalBytes": len(encoded),
            "truncated": False,
        }
        metadata.update(changes)
        (root / "result.json").write_text(json.dumps(metadata), encoding="utf-8")

    def test_passed_marker_is_healthy_and_copied_0644(self) -> None:
        with tempfile.TemporaryDirectory() as exchange, tempfile.TemporaryDirectory() as logs:
            root = Path(exchange)
            self._artifact(root, "details\n[CHECK RESULT]: PASSED\n")
            with mock.patch.object(runner, "NHC_EXCHANGE_DIR", root):
                result = runner._run_nhc_result(log_dir=Path(logs))
            self.assertEqual(result.status, Status.HEALTHY)
            copied = Path(logs) / "run_nhc.log"
            if os.name != "nt":
                self.assertEqual(copied.stat().st_mode & 0o777, 0o644)

    def test_fault_marker_is_failed(self) -> None:
        with tempfile.TemporaryDirectory() as exchange, tempfile.TemporaryDirectory() as logs:
            root = Path(exchange)
            self._artifact(root, "[CHECK RESULT]: PCIE link degraded\n")
            with mock.patch.object(runner, "NHC_EXCHANGE_DIR", root):
                result = runner._run_nhc_result(log_dir=Path(logs))
            self.assertEqual(result.status, Status.FAILED)
            self.assertIn("PCIE link degraded", result.summary)

    def test_execution_failures_are_unrated(self) -> None:
        for outcome in ("missing", "identity_mismatch", "locked", "timeout", "nonzero", "wrapper_error"):
            with self.subTest(outcome=outcome), tempfile.TemporaryDirectory() as exchange, tempfile.TemporaryDirectory() as logs:
                root = Path(exchange)
                self._artifact(root, "diagnostic\n", outcome=outcome, exitCode=124 if outcome == "timeout" else 1)
                with mock.patch.object(runner, "NHC_EXCHANGE_DIR", root):
                    result = runner._run_nhc_result(log_dir=Path(logs))
                self.assertEqual(result.status, Status.UNRATED)

    def test_malformed_ambiguous_and_truncated_are_unrated(self) -> None:
        cases = (
            ("no marker\n", {}),
            ("[CHECK RESULT]: PASSED\n[CHECK RESULT]: FAILED\n", {}),
            ("[CHECK RESULT]: PASSED\n", {"totalBytes": 99, "truncated": True}),
        )
        for output, changes in cases:
            with self.subTest(output=output), tempfile.TemporaryDirectory() as exchange, tempfile.TemporaryDirectory() as logs:
                root = Path(exchange)
                if changes.get("truncated"):
                    changes["capturedBytes"] = len(output.encode())
                    changes["totalBytes"] = len(output.encode()) + 1
                self._artifact(root, output, **changes)
                with mock.patch.object(runner, "NHC_EXCHANGE_DIR", root):
                    result = runner._run_nhc_result(log_dir=Path(logs))
                self.assertEqual(result.status, Status.UNRATED)

    def test_run_health_keeps_original_checks_after_nhc(self) -> None:
        nhc = runner.CheckResult("health.run_nhc", "health", Status.UNRATED, "unavailable")
        completed = mock.Mock(returncode=0, stdout="", stderr="")
        with tempfile.TemporaryDirectory() as logs, mock.patch.dict(
            os.environ, {"PRIMUSBENCH_NHC_ENABLED": "1"}, clear=False
        ), mock.patch.object(runner, "_run_nhc_result", return_value=nhc), mock.patch.object(
            runner, "_command", return_value=completed
        ), mock.patch.object(runner.Path, "glob", return_value=iter(())):
            results = runner.run_health(log_dir=Path(logs))
        self.assertIs(results[0], nhc)
        self.assertGreater(len(results), 2)
        self.assertEqual(results[-1].name, "rdma.driver-family")


if __name__ == "__main__":
    unittest.main()
