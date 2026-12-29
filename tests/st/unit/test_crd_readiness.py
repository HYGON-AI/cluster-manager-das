# Copyright (c) 2026 Hygon Information Technology Co., Ltd.
# SPDX-License-Identifier: Apache-2.0
"""Exercise the recovery script's CRD wait loop without accessing a cluster."""
import ast
from pathlib import Path
from types import SimpleNamespace
import unittest
from unittest.mock import Mock, call


SCRIPT = Path(__file__).resolve().parents[3] / ".github/ci/k8s/run_recovery.py"
READY = {"status": {"conditions": [{"type": "Established", "status": "True"}]}}


class TestCRDReadiness(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        # Importing this executable script would create resources. Execute only
        # its actual wait loop, with the API and sleep replaced by mocks.
        tree = ast.parse(SCRIPT.read_text(encoding="utf-8"))
        wait_loop = next(
            node for node in ast.walk(tree)
            if isinstance(node, ast.For) and any(
                isinstance(statement, ast.Assign) and any(
                    isinstance(target, ast.Name) and target.id == "current_crd"
                    for target in statement.targets
                ) for statement in node.body
            )
        )
        cls.wait_code = compile(ast.Module(body=[wait_loop], type_ignores=[]), str(SCRIPT), "exec")

    def run_wait(self, request, sleep):
        exec(self.wait_code, {
            "request": request,
            "crd_path": "/test/crd",
            "time": SimpleNamespace(sleep=sleep),
        })

    def test_missing_null_and_pending_conditions_are_retried(self):
        pending_states = [
            {}, {"status": None}, {"status": {}},
            {"status": {"conditions": None}}, {"status": {"conditions": []}},
            {"status": {"conditions": [{}]}},
            {"status": {"conditions": [{"type": "NamesAccepted", "status": "True"}]}},
            {"status": {"conditions": [{"type": "Established", "status": "False"}]}},
            {"status": {"conditions": [{"type": "Established", "status": True}]}},
        ]
        for pending in pending_states:
            with self.subTest(pending=pending):
                request = Mock(side_effect=[pending, READY])
                sleep = Mock()
                self.run_wait(request, sleep)
                self.assertEqual(request.call_args_list, [call("GET", "/test/crd")] * 2)
                sleep.assert_called_once_with(1)

    def test_established_crd_proceeds_without_sleeping(self):
        request = Mock(return_value=READY)
        sleep = Mock()
        self.run_wait(request, sleep)
        request.assert_called_once_with("GET", "/test/crd")
        sleep.assert_not_called()

    def test_null_conditions_still_fail_after_retry_limit(self):
        request = Mock(return_value={"status": {"conditions": None}})
        sleep = Mock()
        with self.assertRaisesRegex(RuntimeError, "FaultEvent CRD was not established"):
            self.run_wait(request, sleep)
        self.assertEqual(request.call_count, 30)
        self.assertEqual(sleep.call_args_list, [call(1)] * 30)


if __name__ == "__main__":
    unittest.main()
