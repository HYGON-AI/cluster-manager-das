"""Regression coverage for HTTP 503 classification through the parser engine."""
import unittest
from parser.rules import RuleEngine


class ServiceUnavailableTests(unittest.TestCase):
    def test_http_error_and_worker_error_are_recognized(self):
        messages = [
            "\x1b[36m(RolloutManager pid=3542)\x1b[0m [2026-09-28 13:55:36] http_utils.py:185 - Error: Server error '503 Service Unavailable' for url 'http://10.211.9.29:4077/generate'",
            "503 service unavailable",
            "503   Service\tUnavailable",
            "no_available_workers",
        ]
        for multiline in (True, False):
            for message in messages:
                with self.subTest(multiline=multiline, message=message):
                    events = RuleEngine(multiline_enabled=multiline).analyze({"message": message})
                    matched = [e for e in events if e["rule"] == "service-unavailable"]
                    self.assertEqual(len(matched), 1)
                    self.assertEqual(matched[0]["category"], "ServiceUnavailable")
                    self.assertEqual(matched[0]["severity"], "Error")

    def test_normal_numbers_do_not_emit_faults(self):
        messages = [
            "[2026-10-23 11:25:25.270937] iteration 503/ 20000 | consumed samples: 16096 | elapsed time per iteration (ms): 1401.8 | throughput per GPU (TFLOP/s/GPU): 70.4 | learning rate: 2.515000E-05 | global batch size: 32 | lm loss: 5.941450E+00 | load_balancing_loss: 1.099116E+00 | loss scale: 1.0 | grad norm: 4.328 | number of skipped iterations: 0 | number of nan iterations: 0 |",
            "elapsed time: 503 ms", "lm loss: 5.503", "status 503", "1503 Service Unavailable",
        ]
        for multiline in (True, False):
            for message in messages:
                with self.subTest(multiline=multiline, message=message):
                    events = RuleEngine(multiline_enabled=multiline).analyze({"message": message})
                    self.assertFalse(any(e["rule"] == "service-unavailable" for e in events))
                    if "iteration 503/" in message:
                        self.assertTrue(any(e["rule"] == "training-metrics" for e in events))


if __name__ == "__main__":
    unittest.main()
