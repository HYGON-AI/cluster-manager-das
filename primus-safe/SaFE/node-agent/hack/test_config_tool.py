#!/usr/bin/env python3

import copy
import importlib.util
import sys
import unittest
from pathlib import Path


MODULE_ROOT = Path(__file__).resolve().parents[1]
SPEC = importlib.util.spec_from_file_location(
    "config_tool", MODULE_ROOT / "hack" / "config_tool.py"
)
assert SPEC and SPEC.loader
CONFIG_TOOL = importlib.util.module_from_spec(SPEC)
sys.modules[SPEC.name] = CONFIG_TOOL
SPEC.loader.exec_module(CONFIG_TOOL)


class ConfigToolTest(unittest.TestCase):
    def test_canonical_bundle(self):
        monitors, policies = CONFIG_TOOL.validate_bundle(MODULE_ROOT)
        self.assertEqual(59, len(monitors["monitors"]))
        self.assertEqual(59, len(policies["policies"]))

    def test_policy_change_invalidates_digest(self):
        monitors, policies = CONFIG_TOOL.validate_bundle(MODULE_ROOT)
        changed = copy.deepcopy(policies)
        changed["policies"]["gpu_hy_smi_001"]["action"] = ""
        self.assertNotEqual(
            policies["scriptPolicyDigest"],
            CONFIG_TOOL.sha256(changed["policies"]),
        )

    def test_render_is_deterministic(self):
        monitors, policies = CONFIG_TOOL.validate_bundle(MODULE_ROOT)
        self.assertEqual(
            CONFIG_TOOL.render_monitor_data(monitors),
            CONFIG_TOOL.render_monitor_data(monitors),
        )
        self.assertEqual(
            CONFIG_TOOL.render_policy_data(policies),
            CONFIG_TOOL.render_policy_data(policies),
        )
        self.assertIn(
            policies["scriptPolicyDigest"],
            CONFIG_TOOL.render_parent_fault_template(policies),
        )


if __name__ == "__main__":
    unittest.main()
