import argparse
import base64
import contextlib
import io
import json
import os
import tempfile
import unittest
from pathlib import Path
from unittest import mock
from primusbench.hcu import entrypoint as ep

class ExecutionIdentityTest(unittest.TestCase):
    def node(self, root, **changes):
        value = {"nodeRank": 0, "attemptID": "attempt-abc", "executionAttemptID": "epoch", "configFingerprint": "fp", "status": "SUCCEEDED", "results": [{"name": "health.test", "suite": "health", "status": "SUCCEEDED", "summary": "ok"}]}
        value.update(changes)
        ep.write_json_0644(root / "nodes/rank-0.json", value, ep.MAX_NODE_BYTES)
        return value

    def test_current_node_accepted_and_wrong_config_rejected(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            expected = self.node(root)
            self.assertEqual(ep._collect_nodes(root, 1, "attempt-abc", "epoch", "fp"), [expected])
            self.assertEqual(ep._collect_nodes(root, 1, "attempt-abc", "epoch", "different")[0]["status"], "FAILED")

    def test_missing_and_malformed_results_fail_closed(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            self.assertEqual(ep._collect_nodes(root, 1, "a", "e", "fp")[0]["status"], "TIMEOUT")
            self.node(root, results=[])
            self.assertEqual(ep._collect_nodes(root, 1, "attempt-abc", "epoch", "fp")[0]["status"], "FAILED")
            (root / "nodes/rank-0.json").write_text("{broken")
            self.assertEqual(ep._collect_nodes(root, 1, "a", "e", "fp")[0]["status"], "FAILED")

    def test_legacy_node_does_not_require_new_identity_fields(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            self.node(root, executionAttemptID=None, configFingerprint=None)
            self.assertEqual(ep._collect_nodes(root, 1, "attempt-abc", None, "fp")[0]["status"], "SUCCEEDED")

    def test_repeated_runs_are_distinct_and_worker_uses_current_marker(self):
        with tempfile.TemporaryDirectory() as directory, mock.patch.dict(os.environ, {"PRIMUSBENCH_ATTEMPT_ID": "attempt-abc"}):
            root = Path(directory)
            first, old = ep._execution_output(root, 0)
            second, new = ep._execution_output(root, 0)
            self.assertNotEqual(old, new)
            self.assertTrue(first.is_dir())
            self.assertEqual(ep._execution_output(root, 1), (second, new))

    def test_main_preserves_flat_report_and_archives_run(self):
        with tempfile.TemporaryDirectory() as directory, mock.patch.dict(os.environ, {"PRIMUSBENCH_ATTEMPT_ID": "attempt-abc", "NNODES": "1", "NODE_RANK": "0"}):
            result = ep.CheckResult("health.test", "health", ep.Status.SUCCEEDED, "ok")
            stdout = io.StringIO()
            with mock.patch.object(ep, "run_stage", return_value=[result]), contextlib.redirect_stdout(stdout):
                self.assertEqual(ep.main(["--workspace", "ws", "--job-uid", "job", "--result-root", directory]), 0)
            root = Path(directory) / "ws/job/attempt-abc"
            epoch = (root / "current-run").read_text().strip()
            self.assertEqual(json.loads((root / "report.json").read_text()), json.loads((root / "runs" / epoch / "report.json").read_text()))
            sentinel = stdout.getvalue().split("PRIMUSBENCH_RESULT=")[1].strip()
            self.assertEqual(json.loads(base64.urlsafe_b64decode(sentinel))["reportPath"], str(root / "report.json"))
            node = json.loads((root / "nodes/rank-0.json").read_text())
            self.assertEqual(node["executionAttemptID"], epoch)

    def test_missing_worker_cannot_report_success(self):
        with tempfile.TemporaryDirectory() as directory, mock.patch.dict(os.environ, {"PRIMUSBENCH_ATTEMPT_ID": "attempt-abc", "NNODES": "2", "NODE_RANK": "0", "PRIMUSBENCH_RESULT_WAIT_SECONDS": "1"}):
            result = ep.CheckResult("health.test", "health", ep.Status.SUCCEEDED, "ok")
            with mock.patch.object(ep, "run_stage", return_value=[result]), mock.patch.object(ep.time, "sleep"), contextlib.redirect_stdout(io.StringIO()):
                self.assertEqual(ep.main(["--workspace", "ws", "--job-uid", "job", "--result-root", directory]), 1)
            report = json.loads((Path(directory) / "ws/job/attempt-abc/report.json").read_text())
            self.assertEqual(report["stages"][0]["status"], "TIMEOUT")
            self.assertEqual(report["nodes"][1]["status"], "TIMEOUT")
