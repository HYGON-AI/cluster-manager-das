from __future__ import annotations

import argparse
import os
import tempfile
import unittest
from unittest import mock
from pathlib import Path

from primusbench.hcu import entrypoint


class EntrypointV2Test(unittest.TestCase):
    def test_attempt_id_uses_dispatch_count(self) -> None:
        old_attempt = os.environ.pop("PRIMUSBENCH_ATTEMPT_ID", None)
        old_dispatch = os.environ.get("DISPATCH_COUNT")
        try:
            os.environ["DISPATCH_COUNT"] = "7"
            self.assertEqual(entrypoint._attempt_id(), "attempt-7")
        finally:
            if old_attempt is not None:
                os.environ["PRIMUSBENCH_ATTEMPT_ID"] = old_attempt
            if old_dispatch is None:
                os.environ.pop("DISPATCH_COUNT", None)
            else:
                os.environ["DISPATCH_COUNT"] = old_dispatch

    def test_collect_rejects_stale_attempt(self) -> None:
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            node = root / "nodes" / "rank-0.json"
            node.parent.mkdir()
            node.write_text('{"nodeRank":0,"executionAttemptID":"old","configFingerprint":"fp"}', encoding="utf-8")
            reports = entrypoint._collect_nodes(root, 1, "new", "epoch-new", "fp")
            self.assertEqual(reports[0]["status"], "FAILED")

    def test_controller_attempt_uses_immutable_run_directory(self) -> None:
        with tempfile.TemporaryDirectory() as directory, mock.patch.dict(
            os.environ, {"PRIMUSBENCH_ATTEMPT_ID": "attempt-abc"}, clear=False
        ):
            root = Path(directory) / "attempt-abc"
            output, epoch = entrypoint._execution_output(root, 0)
            self.assertIsNotNone(epoch)
            self.assertEqual(output, root / "runs" / epoch)
            self.assertEqual((root / "current-run").read_text().strip(), epoch)
            self.assertEqual((root / "current-run").stat().st_mode & 0o777, 0o644)

    def test_legacy_attempt_keeps_existing_layout(self) -> None:
        with tempfile.TemporaryDirectory() as directory, mock.patch.dict(
            os.environ, {}, clear=False
        ):
            os.environ.pop("PRIMUSBENCH_ATTEMPT_ID", None)
            root = Path(directory) / "attempt-1"
            output, epoch = entrypoint._execution_output(root, 0)
            self.assertEqual(output, root)
            self.assertIsNone(epoch)


if __name__ == "__main__":
    unittest.main()
