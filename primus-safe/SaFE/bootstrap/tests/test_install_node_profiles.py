import importlib.util
from pathlib import Path
import unittest

PATH = Path(__file__).resolve().parents[1] / "install-manifests.py"
SPEC = importlib.util.spec_from_file_location("install_manifests", PATH)
M = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(M)


def node(i, hcu="8", ready="True"):
    return {"metadata": {"name": f"worker-{i}"}, "status": {
        "conditions": [{"type": "Ready", "status": ready}],
        "addresses": [{"type": "InternalIP", "address": f"10.0.0.{i + 1}"}],
        "nodeInfo": {"containerRuntimeVersion": "containerd://1.7"},
        "capacity": {"cpu": "96", "memory": "512Gi", "hygon.com/hcu": hcu},
        "allocatable": {"ephemeral-storage": "200Gi"},
    }}


class NodeProfileTests(unittest.TestCase):
    def test_selected_node_counts(self):
        for count in (1, 2, 100):
            with self.subTest(count=count):
                docs = {"items": [node(i) for i in range(count)]}
                result = M.node_profile(docs, True)
                self.assertEqual(len(result["nodes"]), count)
                self.assertEqual(result["profile"]["hcu"], "8")

    def test_explicit_device_install_allows_initial_missing_hcu(self):
        self.assertEqual(M.node_profile(node(0, "0"), False)["profile"]["hcu"], "0")

    def test_preflight_rejects_unsuitable_nodes(self):
        with self.assertRaisesRegex(ValueError, "device plugin"):
            M.node_profile(node(0, "0"), True)
        with self.assertRaisesRegex(ValueError, "Ready and schedulable"):
            M.node_profile(node(0, ready="False"), True)
        with self.assertRaisesRegex(ValueError, "different CPU, memory or HCU"):
            M.node_profile({"items": [node(0), node(1, "4")]}, True)
