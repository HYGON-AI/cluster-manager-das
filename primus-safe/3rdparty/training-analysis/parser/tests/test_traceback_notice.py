import json
import unittest

from test_rules import record
from rules import RuleEngine


class TracebackNoticeTests(unittest.TestCase):
    def test_headers_report_without_waiting_for_terminal_line(self):
        prefixes = [
            "", "    ", "(Worker pid=123) ", "[rank0]: ",
            "[2026-11-19 09:20:18] ",
            "ERROR 11-19 09:20:18 [multiproc_executor.py:944] ",
            "2026-11-19T09:20:18.123+08:00 ERROR [engine.py:10] ",
            "2026-11-19 09:20:18,123 - engine - ERROR - ",
            "worker failed: ",
            "\x1b[36m(Worker pid=123)\x1b[0m ERROR 11-19 09:20:18 [x.py:10] ",
        ]
        for prefix in prefixes:
            for enabled in (True, False):
                for colon in (":", ""):
                    with self.subTest(prefix=prefix, enabled=enabled, colon=colon):
                        engine = RuleEngine(multiline_enabled=enabled)
                        item = record(prefix + "Traceback (most recent call last)" + colon, "header-id")
                        item.update(index="logs-20261119", indexUuid="index-uid", seqNo=42, documentId="doc-header")
                        result = engine.analyze(item)
                        self.assertEqual(1, len(result))
                        self.assertEqual("python-traceback", result[0]["rule"])
                        self.assertEqual("header-id", result[0]["evidenceId"])
                        self.assertEqual("pod-uid-1", result[0]["podUid"])
                        self.assertEqual(item["eventTime"], result[0]["eventTime"])
                        self.assertEqual("doc-header", result[0]["locator"]["documentId"])
                        if not enabled:
                            self.assertEqual({}, engine.export_state())

    def test_logged_terminal_closes_frame_without_duplicate_after_restore(self):
        prefix = "(Worker pid=123) ERROR 11-19 09:20:18 [multiproc_executor.py:944] "
        first = RuleEngine()
        self.assertEqual(1, len(first.analyze(record(prefix + "Traceback (most recent call last):", "first"))))
        resumed = RuleEngine()
        resumed.load_state(json.loads(json.dumps(first.export_state())))
        self.assertEqual([], resumed.analyze(record(prefix + "ValueError: Free memory on device is less than desired GPU memory utilization", "last")))
        self.assertEqual({}, resumed.export_state())

    def test_header_on_later_line_and_interleaved_headers_keep_their_evidence(self):
        engine = RuleEngine()
        one = engine.analyze(record("ordinary line\n(Worker pid=1) Traceback (most recent call last):", "one"))
        two = engine.analyze(record("(Worker pid=2) Traceback (most recent call last):", "two"))
        self.assertEqual(["one", "two"], [one[0]["evidenceId"], two[0]["evidenceId"]])
        self.assertEqual(1, len(one))
        self.assertEqual(1, len(two))

    def test_ray_repeated_suffix_from_actual_vllm_failure(self):
        prefix = "\x1b[36m(vLLMHttpServer pid=11361)\x1b[0m (Worker pid=13692) ERROR 11-19 09:20:18 [multiproc_executor.py:944] "
        suffix = "\x1b[32m [repeated 3x across cluster]\x1b[0m"
        engine = RuleEngine()
        result = engine.analyze(record(prefix + "Traceback (most recent call last):" + suffix, "ray-header"))
        self.assertEqual(["python-traceback"], [item["rule"] for item in result])
        self.assertEqual([], engine.analyze(record(prefix + "ValueError: Free memory on device is less than desired GPU memory utilization" + suffix, "ray-terminal")))
        self.assertEqual({}, engine.export_state())

    def test_quoted_examples_and_incomplete_phrases_do_not_trigger(self):
        for text in [
            'print("Traceback (most recent call last):")',
            'expected "Traceback (most recent call last):" in output',
            "Traceback (most recent call last) is a Python header",
            "traceback is enabled", "Traceback", "most recent call last",
        ]:
            with self.subTest(text=text):
                self.assertEqual([], RuleEngine().analyze(record(text)))

    def test_prefix_cleanup_does_not_hide_existing_specific_faults(self):
        for enabled in (True, False):
            result = RuleEngine(multiline_enabled=enabled).analyze(record("[CUDA out of memory] allocator failed"))
            self.assertEqual("memory-failure", result[0]["rule"])
            self.assertIn("out of memory", result[0]["message"])

    def test_legacy_unreported_frame_still_emits_on_terminal(self):
        engine = RuleEngine()
        engine.analyze(record("Traceback (most recent call last):"))
        state = engine.export_state()
        for frame in state.values():
            frame.pop("emitted")
        engine.load_state(state)
        result = engine.analyze(record("ValueError: bad input", "legacy-end"))
        self.assertEqual("python-traceback", result[0]["rule"])


if __name__ == "__main__":
    unittest.main()
