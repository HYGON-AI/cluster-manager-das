import json
import os
import subprocess
import sys
import unittest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, ROOT)

from rules import RuleEngine


def record(message, evidence="doc-1"):
    return {
        "evidenceId": evidence,
        "eventTime": "2026-08-27T02:05:35Z",
        "message": message,
        "pod": "train-worker-0",
        "podUid": "pod-uid-1",
        "container": "pytorch",
        "containerId": "0123456789abcdef",
        "sessionScope": "ta-session-1",
        "stream": "stderr",
        "node": "node-a",
        "role": "worker",
    }


class RuleGoldenTests(unittest.TestCase):
    def setUp(self):
        self.engine = RuleEngine()

    def rules(self, text):
        return {item["rule"] for item in self.engine.analyze(record(text))}

    def test_torchrun_exit_positive_and_negative(self):
        self.assertIn("torchrun-exit", self.rules("Root Cause (first observed failure):\nexitcode : 1"))
        self.assertNotIn("torchrun-exit", self.rules("worker started with exitcode policy"))

    def test_nccl_timeout_positive_and_configuration_negative(self):
        self.assertIn("nccl-timeout", self.rules("Watchdog caught collective operation timeout: WorkNCCL(SeqNum=8, Timeout(ms)=600000)"))
        self.assertNotIn("nccl-timeout", self.rules("ProcessGroupNCCL initialization options: TIMEOUT(ms): 600000 TORCH_NCCL_DUMP_ON_TIMEOUT=1"))
        self.assertNotIn("nccl-timeout", self.rules("Collective WorkNCCL(SeqNum=28, Timeout(ms)=600000) raised the following async exception: NCCL error: remote process exited"))

    def test_transport_positive_and_negative(self):
        self.assertIn("transport-closed", self.rules("RuntimeError: Connection closed by peer [10.0.0.1]:1234"))
        self.assertNotIn("transport-closed", self.rules("connection closed cleanly after checkpoint"))

    def test_ib_completion_positive_and_negative(self):
        self.assertIn("ib-completion-error", self.rules("mlx5_0:1 send completion with error: Work Request Flushed Error"))
        self.assertNotIn("ib-completion-error", self.rules("mlx5 link active; send completion successful"))

    def test_traceback_multiline_and_normal_stack_text(self):
        self.assertEqual("python-traceback", self.engine.analyze(record("Traceback (most recent call last):", "a"))[0]["rule"])
        result = self.engine.analyze(record("  File \"train.py\", line 2\nValueError: bad dataset path", "b"))
        self.assertEqual([], result)  # The header already produced the generic event.
        self.assertEqual({}, self.engine.export_state())
        self.assertNotIn("python-traceback", self.rules("printing stack depth without an exception"))

    def test_traceback_state_bounds_new_lines_by_utf8_bytes(self):
        start = ("x" * 5000) + " | Traceback (most recent call last):"
        continuation = "界" * 2000

        self.assertEqual(1, len(self.engine.analyze(record(start, "long-start"))))
        self.assertEqual([], self.engine.analyze(record(continuation, "long-continuation")))

        state = self.engine.export_state()
        self.assertEqual(1, len(state))
        frame = next(iter(state.values()))
        self.assertEqual(2, frame["lineCount"])
        self.assertLessEqual(len(frame["summary"].encode("utf-8")), 8192)
        self.assertNotIn("lines", frame)

    def test_traceback_state_bounds_loaded_and_exported_lines(self):
        key = "uuid\x1f0\x1fpod-uid-1\x1f0123456789abcdef\x1fstderr\x1f"
        self.engine.load_state({key: {"state": "collecting", "podUid": "pod-uid-1", "containerId": "0123456789abcdef", "summary": "界" * 4000, "lineCount": 1, "byteCount": 12000}})

        state = self.engine.export_state()
        frame = state[key]
        self.assertLessEqual(len(frame["summary"].encode("utf-8")), 8192)
        self.assertEqual("界", frame["summary"][-1])


    def test_nan_inf_positive_and_zero_count_negative(self):
        self.assertIn("explicit-nan-inf", self.rules("lm loss: NaN | grad norm: 1.0"))
        self.assertNotIn("explicit-nan-inf", self.rules("number of nan iterations: 0 | lm loss: 7.9"))

    def test_specific_fault_categories(self):
        cases = {
            "found Inf in local grad norm": "numerical-inf",
            "Unexpected result inf": "numerical-inf",
            "local grad norm: Inf": "numerical-inf",
            "RCCL error: collective failed": "nccl-error",
            "CUDA collective failure": "nccl-error",
            "503 Service Unavailable": "service-unavailable",
            "no_available_workers": "service-unavailable",
            "Failed to send typed request": "transport-error",
            "All connection attempts failed": "transport-error",
            "ActorDiedError: owner died": "ray-actor-failure",
            "RayTaskError(worker)": "ray-actor-failure",
            "Raylet is terminated": "ray-node-failure",
            "node marked dead": "ray-node-failure",
            "The node with id abc has been marked dead": "ray-node-failure",
            "CUDA out of memory": "memory-failure",
            "memory capacity is unbalanced": "memory-failure",
            "Device or resource busy": "compiler-resource-failure",
            "Server process terminated unexpectedly": "server-process-failure",
        }
        for message, expected in cases.items():
            with self.subTest(message=message):
                self.assertIn(expected, self.rules(message))

    def test_traceback_strips_ansi_and_ray_process_prefixes(self):
        self.engine.analyze(record("\x1b[36m(RolloutManager pid=123)\x1b[0m Traceback (most recent call last):", "prefix-start"))
        result = self.engine.analyze(record("\x1b[36m(RolloutManager pid=123)\x1b[0m RuntimeError: NCCL error: remote process exited", "prefix-end"))
        self.assertEqual({"nccl-error"}, {item["rule"] for item in result})

    def test_specific_traceback_replaces_generic_fallback(self):
        self.engine.analyze(record("[rank0]: Traceback (most recent call last):", "specific-start"))
        self.engine.analyze(record("[rank0]:   File \"train.py\", line 2", "specific-file"))
        result = self.engine.analyze(record("[rank0]: RuntimeError: Unexpected result inf", "specific-end"))
        rules = {item["rule"] for item in result}
        self.assertEqual({"numerical-inf"}, rules)

    def test_rank_tracebacks_are_independent_and_classified(self):
        self.engine.analyze(record("[rank0]: Traceback (most recent call last):", "rank0-start"))
        self.engine.analyze(record("[rank1]: Traceback (most recent call last):", "rank1-start"))
        self.engine.analyze(record("[rank0]: RuntimeError: found Inf", "rank0-end"))
        result = self.engine.analyze(record("[rank1]: RuntimeError: NCCL error: remote process exited", "rank1-end"))
        self.assertEqual({"nccl-error"}, {item["rule"] for item in result})

    def test_checkpoint_success_and_start_negative(self):
        self.assertIn("checkpoint-saved", self.rules("checkpoint saved successfully to /ckpt/iter_100"))
        self.assertNotIn("checkpoint-saved", self.rules("saving checkpoint at iteration 100 to /ckpt"))

    def test_training_metrics(self):
        result = self.engine.analyze(record("iteration 68/50000 | consumed samples: 2176 | elapsed time per iteration (ms): 1007.8 | throughput per HCU (TFLOP/s/HCU): 97.9 | lm loss: 7.78 | grad norm: 1.762"))
        metric = next(item for item in result if item["rule"] == "training-metrics")
        self.assertEqual(68.0, metric["metrics"]["iteration"])
        self.assertEqual(50000.0, metric["metrics"]["totalIterations"])
        self.assertEqual(2176.0, metric["metrics"]["consumedSamples"])
        self.assertEqual(7.78, metric["metrics"]["loss"])
        self.assertEqual(1.762, metric["metrics"]["grad"])
        self.assertEqual(1007.8, metric["metrics"]["stepTimeMs"])
        self.assertEqual(97.9, metric["metrics"]["tflops"])

    def test_training_metrics_keep_only_fields_on_the_current_line(self):
        first = self.engine.analyze(record("iteration 1/10 | lm loss: 4.2"))
        second = self.engine.analyze(record("iteration 2/10 | grad norm: 0.5"))
        first_metric = next(item for item in first if item["rule"] == "training-metrics")
        second_metric = next(item for item in second if item["rule"] == "training-metrics")
        self.assertEqual(4.2, first_metric["metrics"]["loss"])
        self.assertNotIn("loss", second_metric["metrics"])
        self.assertEqual(0.5, second_metric["metrics"]["grad"])

    def test_isolated_metric_without_progress_anchor_is_ignored(self):
        self.assertNotIn("training-metrics", self.rules("lm loss: 7.9 | grad norm: 1.2"))

    def test_invalid_and_unsafe_numbers_do_not_break_parser(self):
        unsafe = str(1 << 53)
        self.assertNotIn("training-metrics", self.rules(f"iteration {unsafe}/50000 | consumed samples: 2"))
        result = self.engine.analyze(record(
            f"iteration 3/10 | consumed samples: {unsafe} | lm loss: 1e9999 | grad norm: 1.5"
        ))
        metric = next(item for item in result if item["rule"] == "training-metrics")
        self.assertNotIn("consumedSamples", metric["metrics"])
        self.assertNotIn("loss", metric["metrics"])
        self.assertEqual(1.5, metric["metrics"]["grad"])

    def test_malformed_fairseq_epoch_does_not_break_parser(self):
        self.assertNotIn("training-metrics", self.rules("epoch 1..2 | loss 2.75"))

    def test_fairseq_training_metrics(self):
        result = self.engine.analyze(record(
            "epoch 3 | loss 2.75 | gnorm 0.91 | wps 128000 | ups 4.5 | lr 1.25e-4"
        ))
        metric = next(item for item in result if item["rule"] == "training-metrics")
        self.assertEqual(3.0, metric["metrics"]["epoch"])
        self.assertEqual(2.75, metric["metrics"]["loss"])
        self.assertEqual(0.91, metric["metrics"]["gnorm"])
        self.assertEqual(128000.0, metric["metrics"]["wps"])
        self.assertEqual(4.5, metric["metrics"]["ups"])
        self.assertEqual(1.25e-4, metric["metrics"]["lr"])

    def test_traceback_header_still_detected_without_source_order(self):
        engine = RuleEngine(multiline_enabled=False)
        self.assertEqual("python-traceback", engine.analyze(record("Traceback (most recent call last):", "disabled-a"))[0]["rule"])
        self.assertEqual([], engine.analyze(record('  File "train.py", line 2\nValueError: bad data', "disabled-b")))
        self.assertEqual({}, engine.export_state())

    def test_worker_protocol(self):
        proc = subprocess.Popen(
            [sys.executable, os.path.join(ROOT, "worker.py")],
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
        )
        ready = json.loads(proc.stdout.readline())
        self.assertEqual("ready", ready["type"])
        proc.stdin.write(json.dumps({"type": "batch", "id": "1", "sessionScope": "ta-session-1", "parserState": {}, "records": [record("number of nan iterations: 1")]}) + "\n")
        proc.stdin.flush()
        response = json.loads(proc.stdout.readline())
        self.assertEqual("1", response["id"])
        self.assertEqual("explicit-nan-inf", response["observations"][0]["rule"])
        self.assertEqual({}, response["nextState"])
        proc.stdin.close()
        self.assertEqual(0, proc.wait(timeout=5))
        proc.stdout.close()
        proc.stderr.close()

    def test_state_is_explicit_and_restorable(self):
        first = RuleEngine()
        first.analyze(record("Traceback (most recent call last):", "old-a"))
        state = first.export_state()
        self.assertEqual(1, len(state))
        resumed = RuleEngine()
        resumed.load_state(state)
        result = resumed.analyze(record('  File "train.py", line 2\nValueError: old dispatch', "old-b"))
        self.assertEqual([], result)  # Persisted emitted flag prevents a duplicate.
        self.assertEqual({}, resumed.export_state())

    def test_rank_prefixed_and_backend_traceback_terminals(self):
        result = self.engine.analyze(record("[rank3]: Traceback (most recent call last):", "rank-a"))
        self.assertEqual(3, result[0]["rank"])
        result = self.engine.analyze(record("[rank3]:   File \"train.py\", line 2\n[rank3]: torch.distributed.DistBackendError: NCCL failed", "rank-b"))
        self.assertEqual([], result)
        self.assertEqual({}, self.engine.export_state())

    def test_attribute_error_and_fatal_python_error(self):
        self.engine.analyze(record("Traceback (most recent call last):", "attr-a"))
        self.assertEqual([], self.engine.analyze(record("AttributeError: missing field", "attr-b")))
        self.assertIn("python-traceback", self.rules("Fatal Python error: Segmentation fault"))

    def test_new_traceback_emits_unclosed_previous_frame(self):
        self.engine.analyze(record("Traceback (most recent call last):", "first-a"))
        result = self.engine.analyze(record("Traceback (most recent call last):", "second-a"))
        self.assertIn("python-traceback", {item["rule"] for item in result})
        self.assertEqual(1, len(self.engine.export_state()))


if __name__ == "__main__":
    unittest.main()
