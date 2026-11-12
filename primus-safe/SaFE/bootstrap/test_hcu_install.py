"""HCU installation contract tests; all kubectl calls use a temporary mock."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest


class HCUInstallTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.root = Path(self.temp.name)
        self.log = self.root / 'calls.jsonl'
        self.bin = self.root / 'bin'
        self.bin.mkdir()
        mock = self.bin / 'kubectl'
        mock.write_text('''#!/usr/bin/env python3
import json, os, sys
a=sys.argv[1:]
with open(os.environ['HCU_TEST_LOG'],'a') as f: f.write(json.dumps(a)+'\\n')
if 'get' in a and 'daemonset' in a:
    name=a[a.index('daemonset')+1]
    if os.environ.get('HCU_TEST_LEGACY') == 'query-error': sys.exit(1)
    if name==os.environ.get('HCU_TEST_LEGACY'): print('daemonset.apps/'+name)
''')
        mock.chmod(0o755)
        chart = self.root / 'robust/deploy'
        chart.mkdir(parents=True)
        (chart / 'hygon-devices.yaml').write_text('apiVersion: v1\nkind: List\nitems: []\n')
        self.env = dict(os.environ, PATH=str(self.bin)+':'+os.environ['PATH'],
                        HCU_TEST_LOG=str(self.log), ROBUST_SRC=str(chart.parent))
        source = (Path(__file__).parent / 'install.sh').read_text(encoding='utf-8-sig')
        self.prefix = source.split('\npreflight\n', 1)[0]
        self.assertNotEqual(self.prefix, source, 'preflight boundary missing')

    def tearDown(self):
        self.temp.cleanup()

    def invoke(self, command, legacy=''):
        driver = self.root / 'driver.sh'
        driver.write_text(self.prefix + '''
CONTEXT=test-context
INSTALL_NODES=(node-a node-b)
SELECTOR=primus-safe.install.cluster=test
python3() { cat; }
''' + command + '\n')
        return subprocess.run(['bash', str(driver)], env=dict(self.env, HCU_TEST_LEGACY=legacy),
                              capture_output=True, text=True, timeout=15)

    def calls(self):
        return [json.loads(line) for line in self.log.read_text().splitlines()] if self.log.exists() else []

    def test_optional_devices_are_skipped(self):
        p = self.invoke('SKIP_DEVICES=true; devices')
        self.assertEqual(p.returncode, 0, p.stderr)
        self.assertEqual(self.calls(), [])

    def test_legacy_components_block_install_before_any_apply(self):
        for legacy in ['dcu-device-plugin', 'dcu-exporter', 'dcu-label-node']:
            with self.subTest(legacy=legacy):
                p = self.invoke('SKIP_DEVICES=false; devices', legacy)
                self.assertNotEqual(p.returncode, 0)
                self.assertIn('Legacy device component still exists in kube-system', p.stderr)
                self.assertIn('migrate it before installing HCU components', p.stderr)
        self.assertFalse(any('apply' in call or 'delete' in call for call in self.calls()))

    def test_device_inventory_error_blocks_install(self):
        p = self.invoke('SKIP_DEVICES=false; devices', 'query-error')
        self.assertNotEqual(p.returncode, 0)
        self.assertIn('Cannot verify legacy device DaemonSets', p.stderr)
        self.assertFalse(any('apply' in call for call in self.calls()))

    def test_install_waits_for_hcu_label_plugin_exporter_and_rdma(self):
        p = self.invoke('SKIP_DEVICES=false; devices')
        self.assertEqual(p.returncode, 0, p.stderr)
        self.assertEqual(sum('apply' in c for c in self.calls()), 1)
        waited = [c[c.index('status')+1] for c in self.calls() if 'rollout' in c]
        self.assertEqual(waited, ['daemonset/hcu-device-plugin', 'daemonset/hcu-exporter',
                                  'daemonset/hcu-label-node', 'daemonset/rdma-shared-dp-ds'])

    def test_selected_nodes_receive_hcu_selector(self):
        p = self.invoke('nodes')
        self.assertEqual(p.returncode, 0, p.stderr)
        self.assertEqual(len(self.calls()), 1)
        self.assertIn('hygon.com/hcu=true', self.calls()[0])
        self.assertIn('node-a', self.calls()[0])
        self.assertNotIn('hygon.com/dcu=true', self.calls()[0])


if __name__ == '__main__':
    unittest.main(verbosity=2)
