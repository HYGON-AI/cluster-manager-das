import datetime as dt
import importlib.util
import pathlib
import unittest


MODULE_PATH = pathlib.Path(__file__).with_name("monitor_freshness.py")
SPEC = importlib.util.spec_from_file_location("monitor_freshness", MODULE_PATH)
MODULE = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
SPEC.loader.exec_module(MODULE)


class MonitorFreshnessTimeTest(unittest.TestCase):
    def test_parses_go_rfc3339_nano_with_beijing_offset(self):
        value = MODULE.parse_time("2026-08-13T13:00:14.261593415+08:00")
        self.assertEqual(value, dt.datetime(2026, 8, 13, 5, 0, 14, 261593, tzinfo=dt.timezone.utc))

    def test_parses_go_rfc3339_nano_utc(self):
        value = MODULE.parse_time("2026-08-13T05:00:14.123456789Z")
        self.assertEqual(value, dt.datetime(2026, 8, 13, 5, 0, 14, 123456, tzinfo=dt.timezone.utc))

    def test_rejects_timestamp_without_timezone(self):
        with self.assertRaises(ValueError):
            MODULE.parse_time("2026-08-13T13:00:14.123456789")


if __name__ == "__main__":
    unittest.main()
